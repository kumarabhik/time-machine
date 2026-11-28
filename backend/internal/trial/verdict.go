package trial

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/storage"
)

// attemptFacts is what one attempt contributes to the Judge's input.
type attemptFacts struct {
	attempt     int
	patchID     string
	patch       judge.PatchFacts
	cases       []judge.Case
	adequacy    judge.Adequacy
	runs        []judge.Run
	testSetHash string // the frozen set's hash, or the empty set's when none is frozen yet
	retried     bool
}

// judgeInput assembles the Judge's input from the investigation, the manifest, the pinned inputs
// and the attempt. Every field is a plain value measured by the trusted observers (R9.1).
func (d *Deps) judgeInput(e *env, in inputs, f attemptFacts) judge.Input {
	pol := judge.PolicyFor(e.m.TestSets.HoldoutHash != nil, "", e.inv.PolicyVersion)
	pol.PolicyID = storage.StableID("pol", pol.Name, pol.Version, e.m.Contract.ContractHash)
	image := ""
	if len(f.runs) > 0 {
		image = f.runs[0].Outcome.Image.Tag
	}
	return judge.Input{
		InvestigationID: e.id, AttemptNumber: f.attempt, PatchID: f.patchID,
		VerdictID: d.cfg.NewID("ver"), IssuedAt: d.cfg.Clock().UTC(),
		Policy:       pol,
		Reproduction: e.inv.Reproduction, Fidelity: e.inv.Fidelity, AllowApproximate: e.inv.AllowApprox,
		Pins: in.pins, Contract: in.contract,
		Cases: f.cases, Adequacy: f.adequacy, Runs: f.runs,
		Patch: f.patch, Hypotheses: e.hypothesisStatuses(),
		HumanDecision: e.inv.HumanDecision, Retried: f.retried,
		Hashes: judge.Hashes{Manifest: e.manifestHash, Contract: e.m.Contract.ContractHash, TestSet: f.testSetHash, ImageDigest: image},
	}
}

// emptySetHash is the hash of a case set with no case: the verdict of a patch rejected before the
// Prosecutor ran names it.
func emptySetHash() (string, error) {
	h, err := SetHash(nil)
	if err != nil {
		return "", fmt.Errorf("trial: hash of the empty case set: %w", err)
	}
	return h, nil
}

// writeVerdict stores the Judge's verdict in the caller's transaction: the policy, the verdict
// document with `scope` and `certificate`, validated as a whole (R6.15, DEC-046), the
// investigation's dimensions, a ledger entry and the verdict event. repeats is the repeat policy
// of the cases that ran, nil when nothing ran (J10).
func (d *Deps) writeVerdict(ctx context.Context, tx pgx.Tx, e *env, res judge.Result, repeats *judge.RepeatPolicy, extra map[string]any) error {
	v := res.Verdict
	scope := judge.ScopeOf(v, e.inv.Service, e.m.Contract.Route)
	cert := judge.CertificateOf(v, e.inv.Service, e.m.Contract.Route, repeats)
	full, err := d.docs.MarshalStored(v, scope, cert)
	if err != nil {
		return fmt.Errorf("trial: the verdict document is invalid: %w", err)
	}
	required, err := json.Marshal(v.Policy.RequiredChecks)
	if err != nil {
		return fmt.Errorf("trial: required checks: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO verification_policies (id, name, version, contract_hash, required_checks)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (name, version, contract_hash) DO NOTHING`,
		v.Policy.PolicyID, v.Policy.Name, v.Policy.Version, v.Hashes.ContractHash, required); err != nil {
		return fmt.Errorf("trial: store the policy: %w", err)
	}
	checks, err := json.Marshal(v.Checks)
	if err != nil {
		return fmt.Errorf("trial: checks: %w", err)
	}
	obs, err := json.Marshal(v.Hashes.ObservationHashes)
	if err != nil {
		return fmt.Errorf("trial: observation hashes: %w", err)
	}
	var patchID any
	if v.PatchID != nil {
		patchID = *v.PatchID
	}
	if _, err := tx.Exec(ctx, `INSERT INTO verdicts (id, investigation_id, patch_id, attempt_number, verdict, policy_id, checks_json,
		manifest_hash, patch_hash, test_set_hash, observation_hashes, document, issued_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		v.VerdictID, e.id, patchID, v.AttemptNumber, string(v.Verdict), v.Policy.PolicyID, checks,
		v.Hashes.ManifestHash, v.Hashes.PatchHash, v.Hashes.TestSetHash, obs, full, v.IssuedAt); err != nil {
		return fmt.Errorf("trial: store the verdict: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE investigations SET candidate_verdict = $2, causal_confidence = $3, infrastructure_status = $4 WHERE id = $1`,
		e.id, string(v.Verdict), v.Dimensions.CausalConfidence, v.Dimensions.InfrastructureStatus); err != nil {
		return fmt.Errorf("trial: update the investigation: %w", err)
	}
	result := map[judge.VerdictValue]string{judge.Proven: ledger.Pass, judge.Mitigated: ledger.Pass, judge.Guilty: ledger.Fail}[v.Verdict]
	if result == "" {
		result = ledger.Missing
	}
	if _, err := ledger.Append(ctx, tx, e.id, ledger.Entry{
		Source: fmt.Sprintf("judge_verdict attempt %d", v.AttemptNumber), Expected: "every required check PASS",
		Observed: scope, Digest: v.Hashes.TestSetHash, Result: result,
	}); err != nil {
		return err
	}
	states := make(map[string]string, len(v.Checks))
	for name, c := range v.Checks {
		states[string(name)] = string(c.State)
	}
	payload := map[string]any{
		"verdict": v.Verdict, "attempt": v.AttemptNumber, "scope": scope, "policy": v.Policy.Name, "checks": states,
		"counts": v.Counts, "hashes": v.Hashes, "dimensions": v.Dimensions,
	}
	for k, val := range extra {
		if _, taken := payload[k]; !taken {
			payload[k] = val
		}
	}
	_, err = investigation.AppendEvent(ctx, tx, e.id, "verdict", payload, "FRESH")
	return err
}

// afterVerdict moves the investigation on and queues the next stage (R6.4 to R6.6): GUILTY with
// attempts left goes back to the Defense; GUILTY on the last attempt is UNRESOLVED; PROVEN,
// MITIGATED and UNPROVEN complete (a new patch does not supply missing evidence). version is the
// investigation's version after any earlier move of this stage.
func (d *Deps) afterVerdict(ctx context.Context, tx pgx.Tx, e *env, from investigation.State, version, attempt int, verdict judge.VerdictValue) error {
	switch {
	case verdict != judge.Guilty:
		_, err := investigation.Move(ctx, tx, e.id, from, investigation.Completed, version, "verdict "+string(verdict))
		return err
	case attempt >= e.inv.MaxAttempts:
		_, err := investigation.Move(ctx, tx, e.id, from, investigation.Unresolved, version, fmt.Sprintf("GUILTY on the last attempt (%d)", attempt))
		return err
	}
	if from != investigation.GeneratingPatch {
		if _, err := investigation.Move(ctx, tx, e.id, from, investigation.GeneratingPatch, version, fmt.Sprintf("attempt %d was GUILTY", attempt)); err != nil {
			return err
		}
	}
	return d.enqueue(ctx, tx, e.id, StageDefense, attempt+1)
}

// enqueue queues the next stage; the key makes a repeated enqueue the same job.
func (d *Deps) enqueue(ctx context.Context, tx pgx.Tx, id, stage string, attempt int) error {
	_, err := queue.Enqueue(ctx, tx, queue.NewJob{InvestigationID: id, Type: Job, StageID: stage,
		IdempotencyKey: fmt.Sprintf("%s:%s:%s:%d", Job, id, stage, attempt)})
	return err
}
