package replayengine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/sandbox"
)

// A Slot is one sandbox reused for many independent cases (S09, design §35.2, DEC-038, DEC-048).
// The app and the runner start once; before every case after the first, only the database (a
// never-used clone swapped in under the slot's fixed name) and the mock plan change. The clock
// and the RNG seed are the slot's, fixed for all its cases.
//
// After a swap the next case waits out the app driver's idle re-check (ERR-038): the app's pool
// may still hold connections the swap killed, and the driver checks one before reuse only once
// it has been idle that long.
type Slot struct {
	e    *Engine
	spec SlotSpec

	sb       *sandbox.Sandbox
	clone    sandbox.Clone
	teardown []func(context.Context) error
	cases    int
	dead     bool
	closed   bool

	swapped   bool      // the next case's database is already in place
	swapStart time.Time // when that swap began: the quiet period counts from here

	drops    sync.WaitGroup // background drops of retired databases
	dropMu   sync.Mutex
	dropErrs []error
}

// SlotSpec is what stays fixed for every case of a slot.
type SlotSpec struct {
	Reg           project.Registration
	Commit        string
	Overlay       map[string][]byte // the candidate patch; nil for the commit as it is
	RunID         string            // the slot's run: its containers, network and database carry it
	Generation    int               // the job's fencing token
	ReplayEnv     map[string]string // FROZEN_TIME, RNG_SEED from the manifest
	Investigation string            // admission: required when Engine.Admission is set
}

var (
	// ErrSlotUnsupported: the service declares no idle re-check, so reuse after a swap is not
	// safe; run its cases restart per case (fresh ReplayScenario each) instead (DEC-048).
	ErrSlotUnsupported = errors.New("replayengine: the service declares no database idle_recheck_ms, so its sandbox cannot be reused")
	// ErrSlotDead: the app stopped during an earlier case (crash, OOM kill). The slot runs nothing
	// more, so the failure is never charged to a later case; open a new slot.
	ErrSlotDead = errors.New("replayengine: the app of this slot is no longer running")
)

// quietMargin is added to the declared re-check: measured safe at 1.1 s for a 1 s re-check
// (ERR-038), so 1.5 s keeps a margin without a measurement per service.
const quietMargin = 500 * time.Millisecond

// OpenSlot prepares a slot. Nothing starts until the first case: the first case's mock plan is
// loaded before the app becomes ready, exactly as a fresh sandbox does.
func (e *Engine) OpenSlot(spec SlotSpec) (*Slot, error) {
	if spec.Reg.Database.IdleRecheckMS <= 0 {
		return nil, ErrSlotUnsupported
	}
	if spec.RunID == "" || spec.Commit == "" {
		return nil, errors.New("replayengine: a slot needs a run ID and a commit")
	}
	return &Slot{e: e, spec: spec}, nil
}

func (s *Slot) quiet() time.Duration {
	return time.Duration(s.spec.Reg.Database.IdleRecheckMS)*time.Millisecond + quietMargin
}

// Cases is how many cases ran on this slot.
func (s *Slot) Cases() int { return s.cases }

// Run executes one case on the slot. sc.ReplayEnv is ignored: the slot's environment applies to
// every case. A case without mocks still gets a strict mock with no fixtures, so any dependency
// call is recorded as unexpected (fail closed).
func (s *Slot) Run(ctx context.Context, sc Scenario) (out ScenarioOutcome, err error) {
	switch {
	case s.closed:
		return out, errors.New("replayengine: the slot is closed")
	case s.dead:
		return out, ErrSlotDead
	}
	failing, err := sc.validate()
	if err != nil {
		return out, err
	}
	var given mockrec.Plan
	if sc.Mocks != nil {
		given = *sc.Mocks
	}
	plan, err := trustedPlan(s.spec.Reg, given)
	if err != nil {
		return out, err
	}

	start := time.Now()
	last := start
	mark := func(name string) {
		now := time.Now()
		out.Timings = append(out.Timings, Phase{name, now.Sub(last)})
		last = now
	}
	if s.sb == nil {
		if err := s.start(ctx, plan, &out, mark); err != nil {
			return out, err
		}
	} else if err := s.next(ctx, plan, &out, mark); err != nil {
		return out, err
	}
	s.cases++
	if err := s.e.observe(ctx, s.sb, s.clone, s.spec.Commit, sc, failing, s.spec.Reg.Database.InspectedTables, true, &out, mark, s.swapNext); err != nil {
		return out, err
	}
	if !out.AppState.Running || out.Host.OOMKilled {
		s.dead = true
	}
	out.Duration = time.Since(start)
	return out, nil
}

// start runs the first case's setup: admission, the cached build, the slot's own clone, and the
// sandbox with the case's plan loaded before readiness.
func (s *Slot) start(ctx context.Context, plan mockrec.Plan, out *ScenarioOutcome, mark func(string)) error {
	e, spec := s.e, s.spec
	if e.Admission != nil {
		release, err := e.Admission.Acquire(ctx, spec.Investigation)
		if err != nil {
			return err
		}
		s.teardown = append(s.teardown, func(context.Context) error { release(); return nil })
	}
	mark("admission")
	img, err := e.Docker.EnsureImage(ctx, sandbox.BuildSpec{
		RepoDir:   filepath.Join(e.RepoRoot, filepath.FromSlash(spec.Reg.Repository.LocalPath)),
		CommitSHA: spec.Commit,
		Overlay:   spec.Overlay,
		Recipe: sandbox.Recipe{
			BuilderImage: spec.Reg.Build.BuilderImage, RuntimeImage: e.RuntimeImg, Flags: spec.Reg.Build.Flags,
			MainPackage: spec.Reg.Build.MainPackage, Env: spec.Reg.Build.Env,
		},
	})
	if err != nil {
		return err
	}
	out.Image = img
	mark("build")
	// The slot's clone is created, never taken from the pool: its name is the slot's run, so the
	// reaper ties it to the slot's job and generation.
	if s.clone, err = e.Cloner.New(ctx, s.cloneKey("")); err != nil {
		return err
	}
	clone := s.clone
	s.teardown = append(s.teardown, func(tctx context.Context) error {
		if derr := e.Cloner.Drop(tctx, clone); derr != nil {
			return fmt.Errorf("drop clone: %w", derr)
		}
		return nil
	})
	mark("clone")
	env := maps.Clone(spec.Reg.Env)
	if env == nil {
		env = map[string]string{}
	}
	for _, dep := range spec.Reg.Dependencies {
		env[dep.EnvVar] = sandbox.MockBaseURL(dep.Name)
	}
	maps.Copy(env, spec.ReplayEnv)
	sb, err := e.Docker.Start(ctx, sandbox.RunSpec{
		RunID: spec.RunID, Generation: spec.Generation, AppImage: img.Tag, RunnerImage: e.RunnerImage,
		DBContainer: e.DBContainer, Clone: s.clone, DBEnvVar: spec.Reg.Database.AppEnvVar,
		AppPort: spec.Reg.Runtime.Port, ReadinessPath: spec.Reg.Runtime.ReadinessPath,
		Env: env, MockPlan: &plan, Owner: e.Owner,
	})
	if err != nil {
		return err
	}
	s.sb = sb
	s.teardown = append(s.teardown, sb.Cleanup)
	mark("start")
	return nil
}

// swapNext puts a never-used clone in place under the slot's name. It runs as soon as a case no
// longer needs its database (Engine.observe's doneWithDB), so the quiet period of the next case
// overlaps the rest of this case's observation. If no case follows, Close drops the clone.
func (s *Slot) swapNext(ctx context.Context) error {
	e := s.e
	var fresh sandbox.Clone
	var err error
	if e.Pool != nil {
		fresh, _, err = e.Pool.Get(ctx)
	} else {
		fresh, err = e.Cloner.New(ctx, s.cloneKey("c"+strconv.Itoa(s.cases)))
	}
	if err != nil {
		return err
	}
	start := time.Now()
	trash := "run_" + s.cloneKey("t"+strconv.Itoa(s.cases))
	if err := e.Cloner.Swap(ctx, s.clone, fresh, trash); err != nil {
		_ = e.Cloner.Drop(context.WithoutCancel(ctx), fresh)
		return err
	}
	s.swapped, s.swapStart = true, start
	// The previous case's database is unreachable now; drop it off the critical path. Close
	// waits for it, and the reaper removes it if the worker dies first (its name is the slot's run).
	s.drops.Add(1)
	go func() {
		defer s.drops.Done()
		if err := e.Cloner.DropDatabase(context.WithoutCancel(ctx), trash); err != nil {
			s.dropMu.Lock()
			s.dropErrs = append(s.dropErrs, fmt.Errorf("drop %s: %w", trash, err))
			s.dropMu.Unlock()
		}
	}()
	return nil
}

// next prepares a later case: its database is in place (swapped at the end of the previous
// case, or now), the runner starts a new mock case, and the case waits until the driver's idle
// re-check has passed since the swap began (DEC-048). Every failure is infrastructure: the case
// never runs on stale state.
func (s *Slot) next(ctx context.Context, plan mockrec.Plan, out *ScenarioOutcome, mark func(string)) error {
	if !s.swapped {
		if err := s.swapNext(ctx); err != nil {
			return err
		}
	}
	s.swapped = false
	mark("swap")
	if err := s.sb.NewMockCase(ctx, plan); err != nil {
		return err
	}
	if wait := quietLeft(s.swapStart, time.Now(), s.quiet()); wait > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	mark("quiet")
	return nil
}

// quietLeft is how long a case must still wait after a swap that began at swapStart: the swap
// terminated every connection, so none has been idle for less than now - swapStart.
func quietLeft(swapStart, now time.Time, quiet time.Duration) time.Duration {
	return max(0, swapStart.Add(quiet).Sub(now))
}

// cloneKey names a clone of this slot: run_<tag>_<runID><suffix>_g<generation>, the shape the
// reaper ties to the slot's job.
func (s *Slot) cloneKey(suffix string) string {
	key := s.spec.RunID + suffix + "_g" + strconv.Itoa(s.spec.Generation)
	if tag := sandbox.OwnerTag(s.e.Owner); tag != "" {
		key = tag + "_" + key
	}
	return key
}

// Close removes the slot's containers, network and database and releases its admission slot, in
// reverse order of creation. Idempotent.
func (s *Slot) Close(ctx context.Context) error {
	if s.closed {
		return nil
	}
	s.closed = true
	tctx := context.WithoutCancel(ctx)
	s.drops.Wait()
	errs := append([]error{}, s.dropErrs...)
	for i := len(s.teardown) - 1; i >= 0; i-- {
		errs = append(errs, s.teardown[i](tctx))
	}
	s.teardown = nil
	return errors.Join(errs...)
}
