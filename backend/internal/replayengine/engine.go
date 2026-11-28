// Package replayengine replays a recorded request against a historical commit in an isolated
// sandbox and derives the strict replay signature (design doc §32.2, §33.4, roadmap R06, G2).
package replayengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strconv"
	"time"

	tmsdk "timemachine/sdk"

	"timemachine/backend/internal/inspector"
	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/runnerapi"
	"timemachine/backend/internal/sandbox"
)

// Engine wires the sandbox pieces together.
type Engine struct {
	Docker      sandbox.Docker
	Cloner      *sandbox.Cloner
	DBContainer string // sandbox database server container
	RunnerImage string // tm-runner
	RuntimeImg  string // tm-runtime
	RepoRoot    string // Time Machine repo root (registration paths are relative to it)
	// Inspector reads the clone's declared tables with the read-only inspector role (R02).
	// Nil means no DB observation: Outcome.DB stays nil and the Judge reports MISSING.
	Inspector *inspector.Inspector
	// Admission caps concurrent sandboxes globally and per investigation (S07). Nil disables it
	// (unit and gate tests); the worker always sets it.
	Admission *sandbox.Admission
	// Pool hands out pre-warmed clones (S08). Nil means each replay clones on demand.
	Pool *sandbox.ClonePool
	// Background, when set, runs teardown (containers, network, clone, then the admission slot)
	// after the outcome is returned (S08b). Nil tears down before returning. Either way the
	// slot is released only after cleanup, and the reaper is the backstop for a crash.
	Background *Background
	// Owner names this Time Machine instance (label tm.owner, clone-name tag) so its reaper
	// never touches another instance's runs (ERR-028). "" for tests and tools.
	Owner string
	// Builds lets one build per image tag run at a time, so two slots never compile the same
	// candidate image at once (ERR-045).
	Builds sandbox.BuildLocks
}

// ensureImage builds or reuses the image for spec, one build per tag at a time (ERR-045): a
// caller that waited finds the image the first one built.
func (e *Engine) ensureImage(ctx context.Context, spec sandbox.BuildSpec) (sandbox.Image, error) {
	unlockBuilder, err := e.Builds.Lock(ctx, sandbox.BuilderTag(spec))
	if err != nil {
		return sandbox.Image{}, fmt.Errorf("replayengine: wait for the builder: %w", err)
	}
	_, err = e.Docker.EnsureBuilder(ctx, spec)
	unlockBuilder()
	if err != nil {
		return sandbox.Image{}, err
	}
	unlock, err := e.Builds.Lock(ctx, sandbox.ImageTag(spec))
	if err != nil {
		return sandbox.Image{}, fmt.Errorf("replayengine: wait for the image build: %w", err)
	}
	defer unlock()
	return e.Docker.EnsureImage(ctx, spec)
}

// Prepare must run once before the first replay: it revokes default database access so each
// run role reaches only its own clone (S03).
func (e *Engine) Prepare(ctx context.Context) error {
	return e.Cloner.Harden(ctx)
}

// Case is one replay request.
type Case struct {
	Operation string // e.g. "POST /api/payments"
	Request   runnerapi.RequestSpec
	// ReplayEnv carries the determinism inputs from the manifest (FROZEN_TIME, RNG_SEED).
	ReplayEnv map[string]string
	// Mocks are the strict dependency fixtures (S04). Only dependency names and fixtures are
	// taken from here; operations always come from the service registration. Nil means every
	// dependency is unreachable (fail closed) and Outcome.Mocks stays nil.
	Mocks *mockrec.Plan
	// Investigation owns the sandbox for admission control; required when Engine.Admission is set.
	Investigation string
}

// Outcome is the result of one replay.
type Outcome struct {
	Image       sandbox.Image
	Observation runnerapi.Observation
	AppState    sandbox.ContainerState
	Signature   replay.Signature
	DB          *DBObservation     // nil when no inspector or no inspected tables
	Mocks       *mockrec.Recording // nil when the case has no mock plan
	Host        sandbox.HostReport // host monitor (R03): state, peaks, log size
	WarmClone   bool               // the clone came ready from the pool
	Timings     []Phase            // wall time per phase, in order (S08); cleanup is not included
	Duration    time.Duration
}

// DBObservation is what the trusted DB inspector saw around one step (§33.7).
type DBObservation struct {
	Before inspector.Snapshot
	After  inspector.Snapshot
	Diff   inspector.Diff
}

// Phase is one timed step of a replay.
type Phase struct {
	Name     string
	Duration time.Duration
}

// UnreachableHost is what every declared dependency resolves to in a sandbox: the run network
// is --internal and has no such host, so outbound calls fail closed (§10.3). A mock recorder
// replaces this when the case has recorded mocks (M02).
const UnreachableHost = "http://dependency.invalid:9"

// Replay runs c as a one-step scenario.
func (e *Engine) Replay(ctx context.Context, reg project.Registration, commitSHA string, overlay map[string][]byte, runID string, generation int, c Case) (Outcome, error) {
	so, err := e.ReplayScenario(ctx, reg, commitSHA, overlay, runID, generation, Scenario{
		ID:            "single",
		Steps:         []Step{{ID: "request", Operation: c.Operation, Request: c.Request}},
		ReplayEnv:     c.ReplayEnv,
		Mocks:         c.Mocks,
		Investigation: c.Investigation,
	})
	out := Outcome{
		Image: so.Image, AppState: so.AppState, Signature: so.Signature, Host: so.Host,
		WarmClone: so.WarmClone, Timings: so.Timings, Duration: so.Duration,
	}
	if len(so.Steps) == 1 {
		st := so.Steps[0]
		out.Observation, out.DB, out.Mocks = st.Observation, st.DB, st.Mocks
	}
	return out, err
}

// ReplayScenario builds commit (cached), starts one fresh sandbox with one fresh database clone,
// runs the steps in order through the trusted runner (sequential steps share the environment on
// purpose, section 33.6), observes each step, derives the signature at the failing step and
// always cleans up.
func (e *Engine) ReplayScenario(ctx context.Context, reg project.Registration, commitSHA string, overlay map[string][]byte, runID string, generation int, sc Scenario) (out ScenarioOutcome, err error) {
	failing, err := sc.validate()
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
	// Teardown steps run in reverse order of creation, inline or in the background.
	var teardown []func(context.Context) error
	defer func() {
		if len(teardown) == 0 {
			return
		}
		run := func() error {
			tctx := context.WithoutCancel(ctx)
			var errs []error
			for i := len(teardown) - 1; i >= 0; i-- {
				errs = append(errs, teardown[i](tctx))
			}
			return errors.Join(errs...)
		}
		if e.Background != nil && err == nil {
			e.Background.Go(run)
			return
		}
		err = errors.Join(err, run())
	}()
	// Admission before any build or per-run resource; released last, after cleanup.
	if e.Admission != nil {
		release, err := e.Admission.Acquire(ctx, sc.Investigation)
		if err != nil {
			return out, err
		}
		teardown = append(teardown, func(context.Context) error { release(); return nil })
	}
	mark("admission")
	img, err := e.ensureImage(ctx, sandbox.BuildSpec{
		RepoDir:   filepath.Join(e.RepoRoot, filepath.FromSlash(reg.Repository.LocalPath)),
		CommitSHA: commitSHA,
		Overlay:   overlay,
		Recipe: sandbox.Recipe{
			BuilderImage: reg.Build.BuilderImage,
			RuntimeImage: e.RuntimeImg,
			Flags:        reg.Build.Flags,
			MainPackage:  reg.Build.MainPackage,
			Env:          reg.Build.Env,
		},
	})
	if err != nil {
		return out, err
	}
	out.Image = img
	mark("build")

	var clone sandbox.Clone
	if e.Pool != nil {
		clone, out.WarmClone, err = e.Pool.Get(ctx)
	} else {
		key := runID + "_g" + strconv.Itoa(generation)
		if tag := sandbox.OwnerTag(e.Owner); tag != "" {
			key = tag + "_" + key
		}
		clone, err = e.Cloner.New(ctx, key)
	}
	if err != nil {
		return out, err
	}
	mark("clone")
	teardown = append(teardown, func(tctx context.Context) error {
		if derr := e.Cloner.Drop(tctx, clone); derr != nil {
			return fmt.Errorf("drop clone: %w", derr)
		}
		return nil
	})

	env := maps.Clone(reg.Env)
	if env == nil {
		env = map[string]string{}
	}
	for _, dep := range reg.Dependencies {
		env[dep.EnvVar] = UnreachableHost
	}
	var plan *mockrec.Plan
	if sc.Mocks != nil {
		p, err := trustedPlan(reg, *sc.Mocks)
		if err != nil {
			return out, err
		}
		plan = &p
		for _, dep := range reg.Dependencies {
			env[dep.EnvVar] = sandbox.MockBaseURL(dep.Name)
		}
	}
	maps.Copy(env, sc.ReplayEnv)
	sb, err := e.Docker.Start(ctx, sandbox.RunSpec{
		RunID:         runID,
		Generation:    generation,
		AppImage:      img.Tag,
		RunnerImage:   e.RunnerImage,
		DBContainer:   e.DBContainer,
		Clone:         clone,
		DBEnvVar:      reg.Database.AppEnvVar,
		AppPort:       reg.Runtime.Port,
		ReadinessPath: reg.Runtime.ReadinessPath,
		Env:           env,
		MockPlan:      plan,
		Owner:         e.Owner,
	})
	if err != nil {
		return out, err
	}
	teardown = append(teardown, sb.Cleanup)
	mark("start")

	if err := e.observe(ctx, sb, clone, commitSHA, sc, failing, reg.Database.InspectedTables, plan != nil, &out, mark, nil); err != nil {
		return out, err
	}
	out.Duration = time.Since(start)
	return out, nil
}

// observe runs sc's steps in order on a started sandbox through the trusted runner and fills out
// with what the trusted observers saw: each step's response, row diff and mock calls, the
// signature at the failing step, the app state and the host report. One code path for a fresh
// sandbox (ReplayScenario) and a reused one (Slot). doneWithDB, when set, runs once the
// database is no longer needed (after the last step's after-snapshot), while the observations
// that do not read it (mock calls, app state, host report) are still to come.
func (e *Engine) observe(ctx context.Context, sb *sandbox.Sandbox, clone sandbox.Clone, commitSHA string, sc Scenario, failing int, tables []string, hasPlan bool, out *ScenarioOutcome, mark func(string), doneWithDB func(context.Context) error) error {
	released := false
	release := func() error {
		if released || doneWithDB == nil {
			return nil
		}
		released = true
		return doneWithDB(ctx)
	}
	sampler, err := e.Docker.StartMonitor(ctx, sb.App)
	if err != nil {
		return err
	}
	stopped := false
	defer func() {
		if !stopped {
			_, _ = sampler.Stop()
		}
	}()
	observeDB := e.Inspector != nil && len(tables) > 0
	vars := map[string]string{}
	mockSeen := 0
	// When the failing step is the last one, its app state comes from the host report's
	// docker inspect, taken a moment later (never earlier), instead of a second inspect.
	var lateSig *Step
	var lateObs runnerapi.Observation
	for i, step := range sc.Steps {
		so := StepOutcome{ID: step.ID}
		if so.Request, err = resolve(step.Request, vars); err != nil {
			out.Incomplete = fmt.Sprintf("step %s: %v", step.ID, err)
			break
		}
		var before inspector.Snapshot
		if observeDB {
			if before, err = e.Inspector.Snapshot(ctx, clone.Database, tables); err != nil {
				return err
			}
		}
		var rec mockrec.Recording
		if hasPlan {
			// One exec for the request and the recording read right after it (S09 timing).
			if so.Observation, rec, err = sb.RequestWithMocks(ctx, so.Request); err != nil {
				return err
			}
		} else if so.Observation, err = sb.Request(ctx, so.Request); err != nil {
			return err
		}
		if observeDB {
			after, err := e.Inspector.Snapshot(ctx, clone.Database, tables)
			if err != nil {
				return err
			}
			diff, err := inspector.Compare(before, after)
			if err != nil {
				return err
			}
			so.DB = &DBObservation{Before: before, After: after, Diff: diff}
		}
		if i == len(sc.Steps)-1 {
			if err := release(); err != nil {
				return err
			}
		}
		if hasPlan {
			stepRec := rec.Since(mockSeen)
			mockSeen = len(rec.Calls)
			so.Mocks = &stepRec
			out.Mocks = &rec
		}
		if i == failing && i == len(sc.Steps)-1 {
			lateSig, lateObs = &sc.Steps[i], so.Observation
		} else if i == failing {
			state, err := sb.AppState(ctx)
			if err != nil {
				return err
			}
			out.AppState = state
			out.Signature = ObservedSignature(commitSHA, step.Operation, so.Observation, state)
		}
		mark("step:" + step.ID)
		saved, serr := save(so.Observation, step.Save)
		so.Saved = saved
		out.Steps = append(out.Steps, so)
		if serr != nil && i < len(sc.Steps)-1 {
			out.Incomplete = fmt.Sprintf("step %s: %v", step.ID, serr)
			break
		}
		maps.Copy(vars, saved)
	}

	if err := release(); err != nil { // the scenario stopped early
		return err
	}
	sampled, err := sampler.Stop()
	stopped = true
	if err != nil {
		return err
	}
	if len(out.Steps) <= failing {
		// The failing step was never reached: there is no signature; read the state now.
		if out.AppState, err = sb.AppState(ctx); err != nil {
			return err
		}
	}
	if out.Host, err = sb.HostReport(ctx, sampled); err != nil {
		return err
	}
	if lateSig != nil {
		h := out.Host
		out.AppState = sandbox.ContainerState{Running: h.Running, ExitCode: h.ExitCode, OOMKilled: h.OOMKilled, Status: h.Status}
		out.Signature = ObservedSignature(commitSHA, lateSig.Operation, lateObs, out.AppState)
	}
	mark("observe")
	return nil
}

// trustedPlan builds the mock plan with every registered dependency, operations taken from the
// registration. A registered dependency without fixtures still gets a mock, so any call to it is
// recorded as unexpected; a fixture set for an unregistered dependency is refused.
func trustedPlan(reg project.Registration, in mockrec.Plan) (mockrec.Plan, error) {
	given := map[string]mockrec.Dependency{}
	for _, d := range in.Dependencies {
		given[d.Name] = d
	}
	var out mockrec.Plan
	for _, rd := range reg.Dependencies {
		d := given[rd.Name]
		delete(given, rd.Name)
		out.Dependencies = append(out.Dependencies, mockrec.Dependency{
			Name: rd.Name, Operations: maps.Clone(rd.Operations), Ordered: d.Ordered, Fixtures: d.Fixtures,
		})
	}
	for name := range given {
		return mockrec.Plan{}, fmt.Errorf("replayengine: mock fixtures for unregistered dependency %q", name)
	}
	return out, nil
}

// ObservedSignature derives the strict signature. The outcome class is measured by the runner
// and the host (container state); error type, frames and location come from the replayed
// historical app's own failure event, which is acceptable for the baseline only (DEC-018).
func ObservedSignature(commitSHA, operation string, obs runnerapi.Observation, state sandbox.ContainerState) replay.Signature {
	sig := replay.Signature{CommitSHA: commitSHA, Operation: operation, AppFrames: []string{}}
	ev, hasEvent := failureEvent(obs)

	switch obs.Transport {
	case "timeout":
		sig.OutcomeClass = replay.OutcomeTimeout
		if state.OOMKilled {
			sig.OutcomeClass = replay.OutcomeResourceKilled
		}
	case "transport_failure":
		switch {
		case state.OOMKilled:
			sig.OutcomeClass = replay.OutcomeResourceKilled
		case !state.Running:
			sig.OutcomeClass = replay.OutcomeProcessCrash
		default:
			sig.OutcomeClass = replay.OutcomeTransportFailure
		}
	default:
		sig.OutcomeClass = fmt.Sprintf("HTTP_%d", obs.Status)
		// The app may only refine the class of a status the runner itself measured.
		if hasEvent && ev.Response != nil && ev.Response.Status == obs.Status {
			switch ev.Response.OutcomeClass {
			case tmsdk.OutcomeHTTP500Recovered:
				if obs.Status == 500 {
					sig.OutcomeClass = replay.OutcomeHTTP500Recovered
				}
			case tmsdk.OutcomePartialResponse:
				sig.OutcomeClass = replay.OutcomePartialResponse
			}
		}
	}

	if hasEvent && ev.Error != nil {
		sig.ErrorType = ev.Error.Type
		for _, f := range ev.Error.Frames {
			if !f.InApp {
				continue
			}
			if len(sig.AppFrames) == 0 {
				sig.Location = replay.Location{File: f.File, Line: f.Line}
			}
			sig.AppFrames = append(sig.AppFrames, f.Function)
		}
	}
	return sig
}

// failureEvent returns the first app event for this request that carries an error.
func failureEvent(obs runnerapi.Observation) (tmsdk.Event, bool) {
	for _, raw := range obs.AppEvents {
		var ev tmsdk.Event
		if err := json.Unmarshal(raw, &ev); err != nil {
			continue // malformed app output is ignored, never trusted
		}
		if ev.TraceID != "" && ev.TraceID != obs.RequestID {
			continue
		}
		if ev.Error != nil {
			return ev, true
		}
	}
	return tmsdk.Event{}, false
}
