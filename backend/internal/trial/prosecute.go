package trial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/budget"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/patch"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/worker"
)

// candidateDiff shows each edit as the lines it removes and the lines it adds, under its path. It
// is deterministic, because it is part of the Prosecutor's replay key.
func candidateDiff(edits []patch.Edit) string {
	var b strings.Builder
	for _, ed := range edits {
		fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", ed.Path, ed.Path)
		for _, line := range strings.Split(ed.Search, "\n") {
			b.WriteString("-" + line + "\n")
		}
		for _, line := range strings.Split(ed.Replace, "\n") {
			b.WriteString("+" + line + "\n")
		}
	}
	return b.String()
}

func baselineSummary(e *env) string {
	sig := e.m.ExpectedFailure.StrictSignature
	parts := []string{"the baseline reproduced the production failure"}
	for _, p := range []struct{ label, v string }{{"outcome", sig.OutcomeClass}, {"operation", sig.Operation}, {"error", sig.ErrorType}} {
		if p.v != "" {
			parts = append(parts, p.label+" "+p.v)
		}
	}
	return strings.Join(parts, ", ")
}

// prosecute runs the second stage of the first attempt: the Prosecutor writes declarative cases
// from the contract and the candidate's diff; the trial validates them against the contract and
// freezes them (R3). Later attempts reuse the frozen set and never call the Prosecutor again.
func (d *Deps) prosecute(ctx context.Context, l *queue.Lease) (worker.Result, error) {
	e, err := d.loadEnv(ctx, l.InvestigationID)
	if err != nil {
		return worker.Result{}, err
	}
	if e.inv.Status != investigation.GeneratingPatch {
		return worker.Result{}, wrongState(StageProsecute, e.inv.Status, investigation.GeneratingPatch)
	}
	if err := d.loadRest(ctx, e); err != nil {
		return worker.Result{}, err
	}
	if d.pastDeadline(e) {
		return d.budgetStop(e, "investigation_deadline", "the investigation's time cap ran out before the prosecute stage"), nil
	}
	var patchID, tree string
	var rawEdits []byte
	var attempt int
	err = d.cfg.Pool.QueryRow(ctx, `SELECT id, attempt_number, COALESCE(tree_hash, ''), edits FROM patches
		WHERE investigation_id = $1 AND status = 'APPLIED' ORDER BY attempt_number DESC LIMIT 1`, e.id).Scan(&patchID, &attempt, &tree, &rawEdits)
	if err != nil {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: the prosecute stage needs an applied patch: %w", err))
	}

	finish := func(ctx context.Context, tx pgx.Tx, n int) error {
		if _, err := investigation.Move(ctx, tx, e.id, investigation.GeneratingPatch, investigation.Validating, e.inv.Version, "the case set is frozen"); err != nil {
			return err
		}
		return d.enqueue(ctx, tx, e.id, StageVerify, n)
	}

	if _, ok, err := LoadFrozen(ctx, d.cfg.Pool, e.id); err != nil {
		return worker.Result{}, err
	} else if ok { // reuse: the case set is frozen once per investigation (R3.7)
		return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
			if err := guard(ctx, tx, e.id, e.inv.Status, e.inv.Version); err != nil {
				return err
			}
			return finish(ctx, tx, attempt)
		}}, nil
	}

	in := d.loadInputs(e)
	if !in.pins.Contract {
		return worker.Result{}, worker.Permanent(errors.New("trial: the business contract is not the one pinned in the manifest; no case can be validated against it"))
	}
	captured, err := CapturedRequest(e.m)
	if err != nil {
		return worker.Result{}, worker.Permanent(err)
	}
	var edits []patch.Edit
	if err := json.Unmarshal(rawEdits, &edits); err != nil {
		return worker.Result{}, worker.Permanent(err)
	}
	request := map[string]any{"method": captured.Method, "path": captured.Path}
	if len(captured.Body) > 0 {
		request["body"] = captured.Body
	}
	fields := map[string]any{
		"contract_yaml": string(in.contractText), "captured_request": request,
		"baseline_summary": baselineSummary(e), "candidate_diff": candidateDiff(edits), "max_cases": MaxCases,
	}
	if setup := RouteSetupOf(e.m); setup != nil { // absent, not null, so routes without setup keep their replay keys
		fields["route_setup"] = setup
	}
	resp, err := d.callAgent(ctx, l, e, "prosecutor", 0, tree, fields)
	if errors.Is(err, budget.ErrBudget) {
		return d.budgetStop(e, string(budget.ProviderRequests), err.Error()), nil
	}
	if err != nil {
		return worker.Result{}, err
	}
	var out struct {
		Cases []json.RawMessage `json:"cases"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: prosecutor response: %w", err))
	}
	validated := d.val.ValidateCases(in.contract, captured, out.Cases)
	rec, err := recording(resp.Recording)
	if err != nil {
		return worker.Result{}, worker.Permanent(err)
	}

	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		if err := guard(ctx, tx, e.id, e.inv.Status, e.inv.Version); err != nil {
			return err
		}
		frozen, err := FreezeTx(ctx, tx, e.id, validated)
		if err != nil {
			return err
		}
		var rejected []map[string]string
		for _, c := range validated.Cases {
			if !c.Accepted {
				rejected = append(rejected, map[string]string{"case_id": c.CaseID, "reason": c.RejectReason})
			}
		}
		if _, err := investigation.AppendEvent(ctx, tx, e.id, "agent_message", map[string]any{
			"role": "prosecutor", "accepted": validated.Adequacy.Accepted, "rejected": validated.Adequacy.Rejected,
			"valid_branch": validated.Adequacy.Valid, "invalid_branch": validated.Adequacy.Invalid, "varied": validated.Adequacy.Varied,
			"rejected_cases": rejected, "test_set_hash": frozen.Hash, "replay_key": resp.ReplayKey, "recording": rec,
		}, resp.Provenance); err != nil {
			return err
		}
		return finish(ctx, tx, attempt)
	}}, nil
}
