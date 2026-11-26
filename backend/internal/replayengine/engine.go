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

// DBObservation is what the trusted DB inspector saw around the request (§33.7).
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

// Replay builds commit (cached), starts a fresh sandbox with a fresh database clone, sends the
// request through the trusted runner, derives the signature and always cleans up.
func (e *Engine) Replay(ctx context.Context, reg project.Registration, commitSHA string, overlay map[string][]byte, runID string, generation int, c Case) (out Outcome, err error) {
	start := time.Now()
	last := start
	mark := func(name string) {
		now := time.Now()
		out.Timings = append(out.Timings, Phase{name, now.Sub(last)})
		last = now
	}
	// Admission before any build or per-run resource; released last, after cleanup.
	if e.Admission != nil {
		release, err := e.Admission.Acquire(ctx, c.Investigation)
		if err != nil {
			return out, err
		}
		defer release()
	}
	mark("admission")
	img, err := e.Docker.EnsureImage(ctx, sandbox.BuildSpec{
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
		clone, err = e.Cloner.New(ctx, runID+"_g"+strconv.Itoa(generation))
	}
	if err != nil {
		return out, err
	}
	mark("clone")
	defer func() {
		if derr := e.Cloner.Drop(context.WithoutCancel(ctx), clone); derr != nil {
			err = errors.Join(err, fmt.Errorf("drop clone: %w", derr))
		}
	}()

	env := maps.Clone(reg.Env)
	if env == nil {
		env = map[string]string{}
	}
	for _, dep := range reg.Dependencies {
		env[dep.EnvVar] = UnreachableHost
	}
	var plan *mockrec.Plan
	if c.Mocks != nil {
		p, err := trustedPlan(reg, *c.Mocks)
		if err != nil {
			return out, err
		}
		plan = &p
		for _, dep := range reg.Dependencies {
			env[dep.EnvVar] = sandbox.MockBaseURL(dep.Name)
		}
	}
	maps.Copy(env, c.ReplayEnv)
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
	})
	if err != nil {
		return out, err
	}
	defer func() {
		if cerr := sb.Cleanup(context.WithoutCancel(ctx)); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()

	mark("start")
	sampler, err := e.Docker.StartMonitor(ctx, sb.App)
	if err != nil {
		return out, err
	}
	tables := reg.Database.InspectedTables
	observeDB := e.Inspector != nil && len(tables) > 0
	var before inspector.Snapshot
	if observeDB {
		if before, err = e.Inspector.Snapshot(ctx, clone.Database, tables); err != nil {
			return out, err
		}
	}
	mark("snapshot_before")
	obs, err := sb.Request(ctx, c.Request)
	mark("request")
	sampled, serr := sampler.Stop()
	mark("monitor_stop")
	if err != nil {
		return out, err
	}
	if serr != nil {
		return out, serr
	}
	if observeDB {
		after, err := e.Inspector.Snapshot(ctx, clone.Database, tables)
		if err != nil {
			return out, err
		}
		diff, err := inspector.Compare(before, after)
		if err != nil {
			return out, err
		}
		out.DB = &DBObservation{Before: before, After: after, Diff: diff}
	}
	mark("snapshot_after")
	state, err := sb.AppState(ctx)
	if err != nil {
		return out, err
	}
	if out.Host, err = sb.HostReport(ctx, sampled); err != nil {
		return out, err
	}
	mark("observe")
	if plan != nil {
		rec, err := sb.MockRecording(ctx, 0)
		if err != nil {
			return out, err
		}
		out.Mocks = &rec
	}
	out.Observation, out.AppState = obs, state
	out.Signature = ObservedSignature(commitSHA, c.Operation, obs, state)
	out.Duration = time.Since(start)
	return out, nil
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
