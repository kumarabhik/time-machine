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
	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/patch"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/worker"
)

type hypothesisJSON struct {
	ID            string          `json:"id"`
	Hypothesis    string          `json:"hypothesis"`
	Observation   string          `json:"observation"`
	Evidence      []string        `json:"evidence"`
	Contradicting []string        `json:"contradicting_evidence"`
	Experiment    json.RawMessage `json:"experiment"`
	Status        string          `json:"status"`
	Rank          *int            `json:"rank,omitempty"`
}

type editableFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// defenseHypotheses are the hypotheses the Defense sees (R6.12): by rank, never a REJECTED one.
// The contract's status enum has only SUSPECTED and SUPPORTED, so an experimentally supported
// hypothesis is sent as SUPPORTED.
func defenseHypotheses(e *env) []hypothesisJSON {
	var out []hypothesisJSON
	for _, h := range e.hyps {
		status := h.Status
		switch status {
		case "REJECTED":
			continue
		case "EXPERIMENTALLY_SUPPORTED":
			status = "SUPPORTED"
		}
		contra := h.Contradicting
		if contra == nil {
			contra = []string{}
		}
		out = append(out, hypothesisJSON{ID: h.Key, Hypothesis: h.Description, Observation: h.Observation,
			Evidence: h.Evidence, Contradicting: contra, Experiment: h.Experiment, Status: status, Rank: h.Rank})
	}
	return out
}

// previousFeedback is the sanitized feedback of the latest verdict (empty on attempt 1).
func (d *Deps) previousFeedback(ctx context.Context, id string) ([]string, error) {
	var raw []byte
	err := d.cfg.Pool.QueryRow(ctx, `SELECT COALESCE(document->'feedback_for_defense', '[]'::jsonb) FROM verdicts
		WHERE investigation_id = $1 ORDER BY attempt_number DESC LIMIT 1`, id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("trial: previous feedback: %w", err)
	}
	out := []string{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("trial: previous feedback: %w", err)
	}
	return out, nil
}

type latestPatch struct {
	ID      string
	Attempt int
	Status  string
}

func (d *Deps) latestPatch(ctx context.Context, id string) (latestPatch, error) {
	var p latestPatch
	err := d.cfg.Pool.QueryRow(ctx, `SELECT id, attempt_number, status FROM patches WHERE investigation_id = $1
		ORDER BY attempt_number DESC LIMIT 1`, id).Scan(&p.ID, &p.Attempt, &p.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return latestPatch{}, nil
	}
	return p, err
}

func capturedBody(m manifest.Manifest) []byte {
	if r, err := CapturedRequest(m); err == nil {
		return r.Body
	}
	return nil
}

// defense runs the first stage of an attempt: it asks the Defense for edits, applies them with
// the patch applier and stores the patch. A rejected patch is judged GUILTY on the spot, without
// a sandbox (R6.13).
func (d *Deps) defense(ctx context.Context, l *queue.Lease) (worker.Result, error) {
	e, err := d.loadEnv(ctx, l.InvestigationID)
	if err != nil {
		return worker.Result{}, err
	}
	if e.inv.Status != investigation.GeneratingPatch {
		return worker.Result{}, wrongState(StageDefense, e.inv.Status, investigation.GeneratingPatch)
	}
	if err := d.loadRest(ctx, e); err != nil {
		return worker.Result{}, err
	}
	if d.pastDeadline(e) {
		return d.budgetStop(e, "investigation_deadline", "the investigation's time cap ran out before the defense stage"), nil
	}
	prev, err := d.latestPatch(ctx, e.id)
	if err != nil {
		return worker.Result{}, fmt.Errorf("trial: latest patch: %w", err)
	}
	attempt := prev.Attempt + 1
	if attempt > e.inv.MaxAttempts {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: attempt %d is over the cap of %d", attempt, e.inv.MaxAttempts))
	}
	if stop, why, err := d.attemptDoesNotFit(ctx, e, attempt); err != nil {
		return worker.Result{}, err
	} else if stop {
		return d.budgetStop(e, "attempt_estimate", why), nil
	}
	// the attempt itself is a budgeted resource (R7.1); a retry of this stage reuses its row
	pa, err := d.budget.Reserve(ctx, l, e.id, budget.PatchAttempts, 1, e.inv.MaxAttempts, fmt.Sprintf("attempt:%d", attempt))
	if errors.Is(err, budget.ErrBudget) {
		return d.budgetStop(e, string(budget.PatchAttempts), err.Error()), nil
	}
	if err != nil {
		return worker.Result{}, fmt.Errorf("trial: reserve the patch attempt: %w", err)
	}
	if err := d.budget.Charge(ctx, l, pa, 1); err != nil {
		return worker.Result{}, fmt.Errorf("trial: charge the patch attempt: %w", err)
	}
	hyps := defenseHypotheses(e)
	if len(hyps) == 0 {
		return worker.Result{}, worker.Permanent(errors.New("trial: there is no hypothesis to give the Defense"))
	}
	files, err := d.cfg.Files(ctx, e.repoDir(d.cfg.RepoRoot), e.m.Source.CommitSHA)
	if err != nil {
		return worker.Result{}, fmt.Errorf("trial: base commit: %w", err)
	}
	var editable []editableFile
	for _, path := range patch.EditableFiles(files, e.policy()) {
		b, err := files.Read(ctx, path)
		if err != nil {
			return worker.Result{}, fmt.Errorf("trial: read %s: %w", path, err)
		}
		editable = append(editable, editableFile{Path: path, Content: string(b)})
	}
	if len(editable) == 0 {
		return worker.Result{}, worker.Permanent(errors.New("trial: no editable file matches the service's allowlist"))
	}
	feedback, err := d.previousFeedback(ctx, e.id)
	if err != nil {
		return worker.Result{}, err
	}

	resp, err := d.callAgent(ctx, l, e, "defense", attempt, "", map[string]any{
		"hypotheses": hyps, "editable_files": editable, "feedback": feedback,
	})
	if errors.Is(err, budget.ErrBudget) {
		return d.budgetStop(e, string(budget.ProviderRequests), err.Error()), nil
	}
	if err != nil {
		return worker.Result{}, err
	}
	var out struct {
		Edits   []patch.Edit `json:"edits"`
		Summary string       `json:"summary"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return worker.Result{}, worker.Permanent(fmt.Errorf("trial: defense response: %w", err))
	}
	applied, err := patch.Apply(ctx, e.m.Source.CommitSHA, e.policy(), files, out.Edits, capturedBody(e.m))
	if err != nil {
		return worker.Result{}, fmt.Errorf("trial: apply the patch: %w", err)
	}
	patchID := d.cfg.NewID("pat")
	rejected := len(applied.Violations) > 0
	edits, err := json.Marshal(out.Edits)
	if err != nil {
		return worker.Result{}, fmt.Errorf("trial: patch edits: %w", err)
	}
	violations, err := json.Marshal(nonNilStrings(applied.Violations))
	if err != nil {
		return worker.Result{}, fmt.Errorf("trial: patch violations: %w", err)
	}
	warnings, err := json.Marshal(nonNilStrings(applied.Warnings))
	if err != nil {
		return worker.Result{}, fmt.Errorf("trial: patch warnings: %w", err)
	}
	rec, err := recording(resp.Recording)
	if err != nil {
		return worker.Result{}, worker.Permanent(err)
	}

	// the Judge's verdict for a rejected patch is computed outside the write, from plain values
	var rejectedResult judge.Result
	if rejected {
		in := d.loadInputs(e)
		frozen, ok, err := LoadFrozen(ctx, d.cfg.Pool, e.id)
		if err != nil {
			return worker.Result{}, err
		}
		empty, err := emptySetHash()
		if err != nil {
			return worker.Result{}, err
		}
		facts := attemptFacts{attempt: attempt, patchID: patchID, testSetHash: empty, retried: l.Attempts > 1,
			patch: judge.PatchFacts{Violations: applied.Violations, ForbiddenEdits: applied.ForbiddenEdits}}
		if ok {
			facts.testSetHash = frozen.Hash
			if v, err := frozen.Validated(in.contract); err == nil {
				facts.adequacy = v.Adequacy
			}
		}
		rejectedResult = judge.Evaluate(d.judgeInput(e, in, facts))
	}

	return worker.Result{Write: func(ctx context.Context, tx pgx.Tx) error {
		if err := guard(ctx, tx, e.id, e.inv.Status, e.inv.Version); err != nil {
			return err
		}
		status, tree, phash := "APPLIED", any(applied.TreeHash), any(applied.PatchHash)
		if rejected {
			status, tree, phash = "REJECTED_POLICY", nil, nil
		}
		var parent any
		if prev.ID != "" {
			parent = prev.ID
		}
		if _, err := tx.Exec(ctx, `INSERT INTO patches (id, investigation_id, attempt_number, parent_attempt_id, base_commit, edits, tree_hash, patch_hash,
			status, policy_violations, literal_warnings, provenance) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			patchID, e.id, attempt, parent, e.m.Source.CommitSHA, edits, tree, phash, status, violations, warnings, resp.Provenance); err != nil {
			return fmt.Errorf("trial: store the patch: %w", err)
		}
		if _, err := investigation.AppendEvent(ctx, tx, e.id, "agent_message", map[string]any{
			"role": "defense", "attempt": attempt, "summary": out.Summary, "edits": len(out.Edits),
			"replay_key": resp.ReplayKey, "recording": rec,
		}, resp.Provenance); err != nil {
			return err
		}
		if _, err := investigation.AppendEvent(ctx, tx, e.id, "patch", map[string]any{
			"attempt": attempt, "status": status, "tree_hash": applied.TreeHash, "violations": nonNilStrings(applied.Violations),
			"warnings": nonNilStrings(applied.Warnings), "forbidden_edits": nonNilStrings(applied.ForbiddenEdits),
		}, resp.Provenance); err != nil {
			return err
		}
		entry := ledger.Entry{Source: fmt.Sprintf("defense_patch attempt %d (%s)", attempt, resp.Provenance), Expected: "edits within the allowlist",
			Observed: status, Digest: applied.TreeHash, Result: ledger.Info}
		if rejected {
			entry.Observed, entry.Result = strings.Join(applied.Violations, "; "), ledger.Fail
		}
		if _, err := ledger.Append(ctx, tx, e.id, entry); err != nil {
			return err
		}

		if rejected {
			if err := d.writeVerdict(ctx, tx, e, rejectedResult, nil, nil); err != nil {
				return err
			}
			return d.afterVerdict(ctx, tx, e, investigation.GeneratingPatch, e.inv.Version, attempt, rejectedResult.Verdict.Verdict)
		}
		frozen, err := loadRows(ctx, tx, e.id)
		if err != nil {
			return err
		}
		if len(frozen) == 0 {
			return d.enqueue(ctx, tx, e.id, StageProsecute, 1)
		}
		if _, err := investigation.Move(ctx, tx, e.id, investigation.GeneratingPatch, investigation.Validating, e.inv.Version, "the case set is already frozen"); err != nil {
			return err
		}
		return d.enqueue(ctx, tx, e.id, StageVerify, attempt)
	}}, nil
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
