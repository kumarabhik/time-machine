// Package caserun is the production trial.CaseRunner (roadmap S09, design §35.2, DEC-038,
// DEC-048): it executes every case of a candidate three times and returns what the trusted
// observers saw. Each of the slots starts one sandbox per repeat and runs its share of the cases
// on it, swapping in a never-used database clone before every case; a candidate that may keep
// state in memory, or a service that declares no idle re-check, runs restart per case instead.
package caserun

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/repository"
	"timemachine/backend/internal/runnerapi"
	"timemachine/backend/internal/trial"
)

// Repeats is the only repeat count v1 runs (design §33.5, R4.1).
const Repeats = 3

// DefaultSlots is the per-investigation sandbox cap (§33.15, sandbox.Admission).
const DefaultSlots = 2

type slot interface {
	Run(ctx context.Context, sc replayengine.Scenario) (replayengine.ScenarioOutcome, error)
	Close(ctx context.Context) error
}

type engine interface {
	OpenSlot(spec replayengine.SlotSpec) (slot, error)
	ReplayScenario(ctx context.Context, reg project.Registration, commit string, overlay map[string][]byte, runID string, generation int, sc replayengine.Scenario) (replayengine.ScenarioOutcome, error)
}

type realEngine struct{ e *replayengine.Engine }

func (r realEngine) OpenSlot(spec replayengine.SlotSpec) (slot, error) { return r.e.OpenSlot(spec) }
func (r realEngine) ReplayScenario(ctx context.Context, reg project.Registration, commit string, overlay map[string][]byte, runID string, generation int, sc replayengine.Scenario) (replayengine.ScenarioOutcome, error) {
	return r.e.ReplayScenario(ctx, reg, commit, overlay, runID, generation, sc)
}

// Runner executes cases. Build it with New.
type Runner struct {
	engine engine
	// Plans loads the manifest's strict mock fixtures, digest-checked (stages.Deps.MockPlan).
	Plans func(manifest.Manifest) (*mockrec.Plan, error)
	// Base reads a patched file at the base commit (absent for a new file), for the stateful check.
	Base  func(ctx context.Context, req trial.RunRequest, path string) ([]byte, bool, error)
	Slots int
}

// New returns the production runner on e. plans is stages.Deps.MockPlan.
func New(e *replayengine.Engine, plans func(manifest.Manifest) (*mockrec.Plan, error)) *Runner {
	return &Runner{engine: realEngine{e}, Plans: plans, Base: repoBase(e.RepoRoot), Slots: DefaultSlots}
}

// repoBase reads files of the base commit from the registered repository.
func repoBase(root string) func(context.Context, trial.RunRequest, string) ([]byte, bool, error) {
	return func(ctx context.Context, req trial.RunRequest, path string) ([]byte, bool, error) {
		dir := filepath.Join(root, filepath.FromSlash(req.Reg.Repository.LocalPath))
		tree, err := repository.Tree(ctx, dir, req.Commit)
		if err != nil {
			return nil, false, err
		}
		for _, entry := range tree {
			if entry.Path == path {
				b, err := repository.ReadFile(ctx, dir, req.Commit, path)
				return b, err == nil, err
			}
		}
		return nil, false, nil
	}
}

// ShuffleSeed is the seed of repeat 3's case order for an investigation (§35.2 rule 3). It
// depends only on the investigation, so a retried job runs the same order; the certificate can
// state it.
func ShuffleSeed(investigationID string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(investigationID))
	return h.Sum64()
}

// Mode says how a candidate's cases will run: "slot" (sandbox reuse) or "restart" (a fresh
// sandbox per run), and why, for the report.
func (r *Runner) Mode(ctx context.Context, req trial.RunRequest) (mode, why string, err error) {
	if req.Reg.Database.IdleRecheckMS <= 0 {
		return "restart", "the service declares no database idle_recheck_ms (DEC-048)", nil
	}
	if len(req.Overlay) == 0 {
		return "slot", "", nil
	}
	base := map[string][]byte{}
	for p := range req.Overlay {
		b, ok, err := r.Base(ctx, req, p)
		if err != nil {
			return "", "", fmt.Errorf("caserun: read %s at the base commit: %w", p, err)
		}
		if ok {
			base[p] = b
		}
	}
	if stateful, why := Stateful(base, req.Overlay); stateful {
		return "restart", why, nil
	}
	return "slot", "", nil
}

type key struct{ index, repeat int }

// Run implements trial.CaseRunner.
func (r *Runner) Run(ctx context.Context, req trial.RunRequest) ([]judge.Run, error) {
	runs, _, err := r.RunReported(ctx, req)
	return runs, err
}

// RunReported implements trial.ReportingRunner: it runs every case and says which mode ran and
// why, including a fall back to restart per case during the run (§35.2 rule 4).
func (r *Runner) RunReported(ctx context.Context, req trial.RunRequest) ([]judge.Run, trial.RunReport, error) {
	if n := req.Manifest.ExecutionPolicy.RepeatsPerCase; n != Repeats {
		return nil, trial.RunReport{}, fmt.Errorf("caserun: the manifest asks for %d repeats per case; v1 runs exactly %d", n, Repeats)
	}
	if req.Lease == nil || len(req.Cases) == 0 {
		return nil, trial.RunReport{}, errors.New("caserun: a run needs a lease and at least one case")
	}
	plan, err := r.Plans(req.Manifest)
	if err != nil {
		return nil, trial.RunReport{}, fmt.Errorf("caserun: mock plan: %w", err)
	}
	mode, why, err := r.Mode(ctx, req)
	if err != nil {
		return nil, trial.RunReport{}, err
	}
	if mode == "slot" {
		why = "one sandbox per slot per repeat, the database swapped before every case"
	}
	slots := r.Slots
	if slots <= 0 {
		slots = DefaultSlots
	}
	results := map[key]replayengine.ScenarioOutcome{}
	var mu sync.Mutex
	for rep := 1; rep <= Repeats; rep++ {
		order := r.order(req, rep)
		if mode == "slot" {
			err = r.repeatOnSlots(ctx, req, plan, rep, order, slots, results, &mu)
			if errors.Is(err, replayengine.ErrSlotUnsupported) {
				mode, why = "restart", fmt.Sprintf("the engine refused sandbox reuse in repeat %d (%v); a fresh sandbox per run from then on", rep, err)
				err = r.repeatFresh(ctx, req, plan, rep, order, slots, results, &mu)
			}
		} else {
			err = r.repeatFresh(ctx, req, plan, rep, order, slots, results, &mu)
		}
		if err != nil {
			return nil, trial.RunReport{}, err
		}
	}
	runs := make([]judge.Run, 0, len(req.Cases)*Repeats)
	for i, c := range req.Cases {
		for rep := 1; rep <= Repeats; rep++ {
			runs = append(runs, judge.Run{Suite: c.Suite, CaseID: c.CaseID, Repeat: rep, Outcome: results[key{i, rep}]})
		}
	}
	return runs, trial.RunReport{Mode: mode, Reason: why}, nil
}

// order is the case order of a repeat: given, reversed, then a shuffle seeded by the
// investigation (§35.2 rule 3), so state leaking between cases shows up as disagreement.
func (r *Runner) order(req trial.RunRequest, rep int) []int {
	idx := make([]int, len(req.Cases))
	for i := range idx {
		idx[i] = i
	}
	switch rep {
	case 2:
		for i, j := 0, len(idx)-1; i < j; i, j = i+1, j-1 {
			idx[i], idx[j] = idx[j], idx[i]
		}
	case 3:
		seed := r.ShuffleSeed(req.Lease.InvestigationID)
		rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)).Shuffle(len(idx), func(i, j int) { idx[i], idx[j] = idx[j], idx[i] })
	}
	return idx
}

// ShuffleSeed implements trial.SeedReporter: the seed repeat 3 of the investigation is ordered
// with, which the certificate records (J10).
func (r *Runner) ShuffleSeed(investigationID string) uint64 { return ShuffleSeed(investigationID) }

// repeatOnSlots runs one repeat: slot k takes every slots-th case of the order and runs them on
// one sandbox. A slot whose app died is replaced, and the case is run on the new one.
func (r *Runner) repeatOnSlots(ctx context.Context, req trial.RunRequest, plan *mockrec.Plan, rep int, order []int, slots int, results map[key]replayengine.ScenarioOutcome, mu *sync.Mutex) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make([]error, slots)
	var wg sync.WaitGroup
	for k := 0; k < slots; k++ {
		var share []int
		for i := k; i < len(order); i += slots {
			share = append(share, order[i])
		}
		if len(share) == 0 {
			continue
		}
		wg.Add(1)
		go func(k int, share []int) {
			defer wg.Done()
			if err := r.runSlot(ctx, req, plan, rep, k+1, share, results, mu); err != nil {
				errs[k] = err
				cancel()
			}
		}(k, share)
	}
	wg.Wait()
	return firstError(errs)
}

func (r *Runner) runSlot(ctx context.Context, req trial.RunRequest, plan *mockrec.Plan, rep, k int, share []int, results map[key]replayengine.ScenarioOutcome, mu *sync.Mutex) (err error) {
	base := fmt.Sprintf("%s_s%dr%d", req.Lease.JobID, k, rep)
	open := func(n int) (slot, string, error) {
		runID := base
		if n > 0 {
			runID += string(rune('a' + n))
		}
		s, err := r.engine.OpenSlot(replayengine.SlotSpec{
			Reg: req.Reg, Commit: req.Commit, Overlay: req.Overlay, RunID: runID, Generation: int(req.Lease.Token),
			ReplayEnv: replayEnv(req.Manifest), Investigation: req.Lease.InvestigationID,
		})
		return s, runID, err
	}
	reopened := 0
	s, runID, err := open(reopened)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.Close(context.WithoutCancel(ctx))) }()
	for _, i := range share {
		sc := scenario(req, plan, i, rep, runID)
		out, err := s.Run(ctx, sc)
		if errors.Is(err, replayengine.ErrSlotDead) {
			if cerr := s.Close(context.WithoutCancel(ctx)); cerr != nil {
				return cerr
			}
			reopened++
			if s, runID, err = open(reopened); err != nil {
				s = noSlot{}
				return err
			}
			out, err = s.Run(ctx, scenario(req, plan, i, rep, runID))
		}
		if err != nil {
			return err
		}
		mu.Lock()
		results[key{i, rep}] = out
		mu.Unlock()
	}
	return nil
}

// noSlot stands in after a replacement slot failed to open, so the deferred Close is a no-op.
type noSlot struct{}

func (noSlot) Run(context.Context, replayengine.Scenario) (replayengine.ScenarioOutcome, error) {
	return replayengine.ScenarioOutcome{}, replayengine.ErrSlotDead
}
func (noSlot) Close(context.Context) error { return nil }

// repeatFresh runs one repeat restart per case: every run gets its own sandbox and clone, at most
// slots at once (the admission cap holds them anyway).
func (r *Runner) repeatFresh(ctx context.Context, req trial.RunRequest, plan *mockrec.Plan, rep int, order []int, slots int, results map[key]replayengine.ScenarioOutcome, mu *sync.Mutex) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sem := make(chan struct{}, slots)
	errs := make([]error, len(order))
	var wg sync.WaitGroup
	for n, i := range order {
		wg.Add(1)
		go func(n, i int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				errs[n] = ctx.Err()
				return
			}
			defer func() { <-sem }()
			runID := fmt.Sprintf("%s_%sr%d", req.Lease.JobID, strings.ToLower(req.Cases[i].CaseID), rep)
			out, err := r.engine.ReplayScenario(ctx, req.Reg, req.Commit, req.Overlay, runID, int(req.Lease.Token), scenario(req, plan, i, rep, runID))
			if err != nil {
				errs[n] = err
				cancel()
				return
			}
			mu.Lock()
			results[key{i, rep}] = out
			mu.Unlock()
		}(n, i)
	}
	wg.Wait()
	return firstError(errs)
}

// firstError prefers a real error over the cancellations it caused in the other goroutines.
func firstError(errs []error) error {
	var cancelled error
	for _, err := range errs {
		switch {
		case err == nil:
		case errors.Is(err, context.Canceled):
			cancelled = err
		default:
			return err
		}
	}
	return cancelled
}

func replayEnv(m manifest.Manifest) map[string]string {
	return map[string]string{"FROZEN_TIME": m.Determinism.FrozenTime, "RNG_SEED": strconv.FormatInt(m.Determinism.RNGSeed, 10)}
}

// scenario turns case i into the engine's scenario for one repeat. Request IDs derive from the
// run, so a retried job reuses them.
func scenario(req trial.RunRequest, plan *mockrec.Plan, i, rep int, runID string) replayengine.Scenario {
	c := req.Cases[i]
	id := c.CaseID + "r" + strconv.Itoa(rep)
	sc := replayengine.Scenario{ID: id, ReplayEnv: replayEnv(req.Manifest), Mocks: plan, Investigation: req.Lease.InvestigationID}
	for n, st := range c.Steps {
		path, _, _ := strings.Cut(st.Request.Path, "?")
		sc.Steps = append(sc.Steps, replayengine.Step{
			ID: "s" + strconv.Itoa(n+1), Operation: st.Request.Method + " " + path, Save: st.Save,
			Request: runnerapi.RequestSpec{
				Method: st.Request.Method, Path: st.Request.Path, Headers: st.Request.Headers, Body: st.Request.Body, RawBody: st.Request.RawBody,
				TimeoutMS: 10000, WaitEventMS: 3000,
				RequestID: fmt.Sprintf("req_%s_%s_%d", runID, strings.ToLower(id), n+1),
			},
		})
	}
	return sc
}

// Compile-time check: the trial accepts this runner.
var _ trial.CaseRunner = (*Runner)(nil)
