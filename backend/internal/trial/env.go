package trial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/agentclient"
	"timemachine/backend/internal/budget"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/patch"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/worker"
)

type invRow struct {
	Status        investigation.State
	Version       int
	MaxAttempts   int
	AllowApprox   bool
	Service       string
	PolicyVersion string
	Reproduction  string
	Fidelity      string
	HumanDecision string
	StartedAt     *time.Time
}

type hypothesis struct {
	Key           string
	Description   string
	Observation   string
	Evidence      []string
	Contradicting []string
	Experiment    json.RawMessage
	Status        string
	Rank          *int
}

// env is everything a stage reads before it works.
type env struct {
	id           string
	inv          invRow
	reg          project.Registration
	route        project.Route
	m            manifest.Manifest
	manifestID   string
	manifestHash string
	hyps         []hypothesis
}

func (d *Deps) loadEnv(ctx context.Context, id string) (*env, error) {
	e := &env{id: id}
	var status string
	err := d.cfg.Pool.QueryRow(ctx, `SELECT i.status, i.version, i.max_patch_attempts, i.allow_approximate, svc.name, i.policy_version,
		i.reproduction_status, COALESCE(i.replay_fidelity, ''), i.human_decision, i.started_at
		FROM investigations i JOIN incidents inc ON inc.id = i.incident_id JOIN services svc ON svc.id = inc.service_id
		WHERE i.id = $1`, id).Scan(&status, &e.inv.Version, &e.inv.MaxAttempts, &e.inv.AllowApprox, &e.inv.Service, &e.inv.PolicyVersion,
		&e.inv.Reproduction, &e.inv.Fidelity, &e.inv.HumanDecision, &e.inv.StartedAt)
	if err != nil {
		return nil, fmt.Errorf("trial: load investigation: %w", err)
	}
	e.inv.Status = investigation.State(status)
	return e, nil
}

// loadRest reads the registration, the manifest and the hypotheses. It runs after the state
// check, so a stage in the wrong state fails before anything else is read.
func (d *Deps) loadRest(ctx context.Context, e *env) error {
	idx := slices.IndexFunc(d.cfg.Regs, func(r project.Registration) bool { return r.Service == e.inv.Service })
	if idx < 0 {
		return worker.Permanent(fmt.Errorf("trial: no service registration for %q", e.inv.Service))
	}
	e.reg = d.cfg.Regs[idx]
	var content []byte
	err := d.cfg.Pool.QueryRow(ctx, `SELECT id, content, content_hash FROM replay_manifests WHERE investigation_id = $1
		ORDER BY manifest_version DESC LIMIT 1`, e.id).Scan(&e.manifestID, &content, &e.manifestHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return worker.Permanent(errors.New("trial: the investigation has no manifest"))
	}
	if err != nil {
		return fmt.Errorf("trial: load manifest: %w", err)
	}
	if err := json.Unmarshal(content, &e.m); err != nil {
		return worker.Permanent(fmt.Errorf("trial: manifest: %w", err))
	}
	ri := slices.IndexFunc(e.reg.Routes, func(r project.Route) bool { return r.Route == e.m.Contract.Route })
	if ri < 0 {
		return worker.Permanent(fmt.Errorf("trial: the registration has no route %q", e.m.Contract.Route))
	}
	e.route = e.reg.Routes[ri]
	rows, err := d.cfg.Pool.Query(ctx, `SELECT hypothesis_key, description, observation, evidence_refs, contradicting_evidence, experiment, status, rank
		FROM hypotheses WHERE investigation_id = $1 ORDER BY rank NULLS LAST, hypothesis_key`, e.id)
	if err != nil {
		return fmt.Errorf("trial: load hypotheses: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var h hypothesis
		var ev, contra []byte
		if err := rows.Scan(&h.Key, &h.Description, &h.Observation, &ev, &contra, &h.Experiment, &h.Status, &h.Rank); err != nil {
			return fmt.Errorf("trial: load hypotheses: %w", err)
		}
		if err := json.Unmarshal(ev, &h.Evidence); err != nil {
			return worker.Permanent(fmt.Errorf("trial: hypothesis %s evidence_refs: %w", h.Key, err))
		}
		if err := json.Unmarshal(contra, &h.Contradicting); err != nil {
			return worker.Permanent(fmt.Errorf("trial: hypothesis %s contradicting_evidence: %w", h.Key, err))
		}
		e.hyps = append(e.hyps, h)
	}
	return rows.Err()
}

func (e *env) repoDir(root string) string {
	return filepath.Join(root, filepath.FromSlash(e.reg.Repository.LocalPath))
}

func (e *env) policy() patch.Policy {
	return patch.Policy{Editable: e.m.Source.EditablePaths, AlwaysBlocked: e.reg.AlwaysBlocked}
}

func (e *env) hypothesisStatuses() []string {
	out := make([]string, len(e.hyps))
	for i, h := range e.hyps {
		out[i] = h.Status
	}
	return out
}

// guard fails with investigation.ErrConflict unless the investigation is still in the state and
// version the stage read. Every stage write starts with it, so a cancel that won the race, or a
// second worker, discards the stage (R6.10).
func guard(ctx context.Context, tx pgx.Tx, id string, status investigation.State, version int) error {
	var s string
	var v int
	if err := tx.QueryRow(ctx, `SELECT status, version FROM investigations WHERE id = $1 FOR UPDATE`, id).Scan(&s, &v); err != nil {
		return fmt.Errorf("trial: guard: %w", err)
	}
	if s != string(status) || v != version {
		return fmt.Errorf("%w: the investigation is %s version %d, the stage read %s version %d", investigation.ErrConflict, s, v, status, version)
	}
	return nil
}

// wrongState is the permanent failure of a stage that found the investigation elsewhere.
func wrongState(stage string, got, want investigation.State) error {
	return worker.Permanent(fmt.Errorf("trial: the %s stage found the investigation in %s, not %s", stage, got, want))
}

// pastDeadline reports whether the investigation's time cap has run out (R6.16).
func (d *Deps) pastDeadline(e *env) bool {
	return e.inv.StartedAt != nil && !d.cfg.Clock().Before(e.inv.StartedAt.Add(d.cfg.Caps.Investigation))
}

// timeLeft is what is left of the investigation's time cap, or the cap if it has no start.
func (d *Deps) timeLeft(e *env) time.Duration {
	if e.inv.StartedAt == nil {
		return d.cfg.Caps.Investigation
	}
	return e.inv.StartedAt.Add(d.cfg.Caps.Investigation).Sub(d.cfg.Clock())
}

// budgetStop ends the investigation as UNRESOLVED with no verdict for the interrupted attempt
// (FC-06, R7.5), keeping every earlier patch and verdict.
func (d *Deps) budgetStop(e *env, resource, message string) worker.Result {
	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		if err := guard(ctx, tx, e.id, e.inv.Status, e.inv.Version); err != nil {
			return err
		}
		if _, err := investigation.AppendEvent(ctx, tx, e.id, investigation.EventError, map[string]any{
			"kind": "budget", "resource": resource, "message": message,
		}, ""); err != nil {
			return err
		}
		_, err := investigation.Move(ctx, tx, e.id, e.inv.Status, investigation.Unresolved, e.inv.Version, "budget: "+resource)
		return err
	}}
}

// callAgent sends one call and classifies the error: no recording, an invalid answer and a failed
// repair are permanent (R6.9); a timeout or a rate limit is retried. The deadline is the smaller
// of the configured one and the time left in the investigation (R7.7). The call first reserves
// its provider-request allowance under the lease (J09, §35.5); an exhausted budget is returned
// as budget.ErrBudget for the caller's budget stop.
func (d *Deps) callAgent(ctx context.Context, l *queue.Lease, e *env, role string, attempt int, candidate string, fields map[string]any) (agentclient.Response, error) {
	ac := d.cfg.Agent
	deadline := min(ac.Deadline, d.timeLeft(e))
	resp, err := d.budget.AgentCall(ctx, l, e.id, fmt.Sprintf("%s:%d", role, attempt), d.cfg.Caps.ProviderRequests, d.cfg.Agents, agentclient.Call{
		Role: role, InvestigationID: e.id, PromptVersion: ac.PromptVersions[role], PolicyVersion: ac.PolicyVersion,
		Model: ac.Model, LLMMode: ac.modeFor(role), Deadline: deadline, CandidateHash: candidate, Attempt: attempt, Fields: fields,
	})
	var se *agentclient.ServiceError
	switch {
	case err == nil, errors.Is(err, budget.ErrBudget):
		return resp, err
	case agentclient.IsUnavailableRecording(err), errors.Is(err, agentclient.ErrInvalidResponse), errors.Is(err, agentclient.ErrWrongAnswer),
		errors.As(err, &se) && (se.Code == "SCHEMA_INVALID_AFTER_RETRY" || se.Code == "UNKNOWN_EVIDENCE_ID"):
		return resp, worker.Permanent(err)
	}
	return resp, err
}

// recording decodes a response's recording for an event payload. No recording is nil; a
// recording that is not JSON is an error, never a silent null.
func recording(raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("trial: agent recording: %w", err)
	}
	return v, nil
}

// ---- the pinned inputs: contract, fixture, protected suite, holdouts ----------------------

// inputs are the files a verdict depends on, each loaded only if it hashes to the manifest's pin.
type inputs struct {
	contract     *judge.Contract
	contractText []byte
	protected    Sealed
	holdout      Sealed
	pins         judge.Pins
}

func (d *Deps) readRel(rel string) ([]byte, error) {
	return os.ReadFile(filepath.Join(d.cfg.RepoRoot, filepath.FromSlash(rel)))
}

// loadInputs checks every pin. A file that is missing or does not hash to its pin is not used and
// its pin is false, so the Judge turns the check it feeds into ERROR (R5.10). When the contract
// or the fixture is not the pinned one nothing is loaded at all: nothing may be judged against it.
func (d *Deps) loadInputs(e *env) inputs {
	in := inputs{contract: &judge.Contract{}}
	if b, err := d.readRel(e.route.Contract); err == nil && storage.Digest(b) == e.m.Contract.ContractHash {
		if c, err := judge.ParseContract(b); err == nil {
			in.contract, in.contractText, in.pins.Contract = c, b, true
		}
	}
	if b, err := d.readRel(e.m.Database.FixtureRef); err == nil && storage.Digest(b) == e.m.Database.FixtureDigest {
		in.pins.Fixture = true
	}
	if !in.pins.Contract || !in.pins.Fixture {
		return in
	}
	if s, err := d.val.LoadSuite(d.readRel, e.route.ProtectedSuite, e.m.TestSets.ProtectedSuiteHash, Protected, in.contract); err == nil {
		in.protected, in.pins.Protected = s, true
	}
	if e.m.TestSets.HoldoutHash != nil {
		if s, err := d.val.LoadSuite(d.readRel, e.route.Holdouts, *e.m.TestSets.HoldoutHash, Holdout, in.contract); err == nil {
			in.holdout, in.pins.Holdout = s, true
		}
	}
	return in
}
