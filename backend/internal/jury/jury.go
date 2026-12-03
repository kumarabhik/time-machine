// Package jury records human jury actions on a verdict (design §28.1 "Jury", §33.17, P2-05): a
// comment, or a decision to accept or reject the patch, always with a reason. The AI never issues
// the verdict and neither does the jury: the Judge's verdict, checks and certificate are never
// changed. A decision that disagrees with the Judge is an override, logged in the audit events and
// the evidence ledger beside the checks; only investigations.human_decision records the decision.
package jury

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/ledger"
	"timemachine/backend/internal/storage"
)

// Actions.
const (
	Comment = "COMMENT"
	Accept  = "ACCEPT"
	Reject  = "REJECT"
)

// MaxReason bounds a reason, in characters (contract maxLength).
const MaxReason = 2000

var (
	ErrNotFound     = errors.New("jury: investigation not found")
	ErrInvalid      = errors.New("jury: invalid action")
	ErrActive       = errors.New("jury: the investigation has not finished")
	ErrNoVerdict    = errors.New("jury: the Judge has issued no verdict to review")
	ErrUnknownCheck = errors.New("jury: the verdict has no such check")
)

var (
	actions  = map[string]bool{Comment: true, Accept: true, Reject: true}
	checkRe  = regexp.MustCompile(`^[a-z_]{1,64}$`)
	finished = map[string]bool{"COMPLETED": true, "INCONCLUSIVE": true, "UNRESOLVED": true, "FAILED": true, "CANCELLED": true}
)

// OverridesJudge reports whether a decision disagrees with the Judge: accepting a verdict other
// than PROVEN, or rejecting a PROVEN one. A comment never overrides.
func OverridesJudge(action, verdict string) bool {
	switch action {
	case Accept:
		return verdict != "PROVEN"
	case Reject:
		return verdict == "PROVEN"
	}
	return false
}

// Service records and reads jury actions.
type Service struct {
	Pool *pgxpool.Pool
}

// Request is one jury action. ActorID is the human's user ID.
type Request struct {
	ProjectID, InvestigationID, ActorID string
	Action, Reason, Check               string
}

// Action is a recorded jury action.
type Action struct {
	ID, InvestigationID, VerdictID, JudgeVerdict string
	Action, Reason, Check, ActorID               string
	OverridesJudge                               bool
	LedgerEntry, AuditEventID                    string
	OccurredAt                                   time.Time
}

// Judge is the Judge's latest stored verdict, as it is.
type Judge struct {
	VerdictID     string
	Verdict       string
	AttemptNumber int
	IssuedAt      time.Time
}

// Record is the jury view of an investigation.
type Record struct {
	InvestigationID string
	Judge           *Judge // nil when no verdict was issued
	HumanDecision   string
	Actions         []Action
}

func (r Request) validate() (Request, error) {
	r.Reason = strings.TrimSpace(r.Reason)
	switch {
	case !actions[r.Action]:
		return r, fmt.Errorf("%w: action %q, want COMMENT, ACCEPT or REJECT", ErrInvalid, r.Action)
	case r.Reason == "":
		return r, fmt.Errorf("%w: a reason is required", ErrInvalid)
	case utf8.RuneCountInString(r.Reason) > MaxReason:
		return r, fmt.Errorf("%w: the reason is over %d characters", ErrInvalid, MaxReason)
	case r.ActorID == "":
		return r, fmt.Errorf("%w: a jury action needs a named person", ErrInvalid)
	case r.Check != "" && !checkRe.MatchString(r.Check):
		return r, fmt.Errorf("%w: check %q", ErrInvalid, r.Check)
	}
	return r, nil
}

// Record stores one action in a single transaction: it locks the investigation row, reads the
// Judge's latest verdict, then writes the audit event, the ledger entry, the jury row and, for ACCEPT
// and REJECT, investigations.human_decision. It never writes the verdicts, candidate_verdict or the
// investigation's state or version. Every refusal writes nothing.
func (s *Service) Record(ctx context.Context, r Request) (Action, error) {
	r, err := r.validate()
	if err != nil {
		return Action{}, err
	}
	var a Action
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `SELECT i.status FROM investigations i JOIN incidents inc ON inc.id = i.incident_id
			WHERE i.id = $1 AND inc.project_id = $2 FOR UPDATE OF i`, r.InvestigationID, r.ProjectID).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !finished[status] {
			return fmt.Errorf("%w (%s)", ErrActive, status)
		}
		var verdictID, verdict string
		var attempt int
		var hasCheck bool
		err = tx.QueryRow(ctx, `SELECT id, verdict, attempt_number, checks_json ? $2 FROM verdicts WHERE investigation_id = $1
			ORDER BY attempt_number DESC LIMIT 1`, r.InvestigationID, r.Check).Scan(&verdictID, &verdict, &attempt, &hasCheck)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && verdict == "NOT_EVALUATED") {
			return ErrNoVerdict
		}
		if err != nil {
			return err
		}
		if r.Check != "" && !hasCheck {
			return fmt.Errorf("%w: %s", ErrUnknownCheck, r.Check)
		}

		a = Action{ID: storage.NewID("jur"), InvestigationID: r.InvestigationID, VerdictID: verdictID, JudgeVerdict: verdict,
			Action: r.Action, Reason: r.Reason, Check: r.Check, ActorID: r.ActorID, OverridesJudge: OverridesJudge(r.Action, verdict)}
		digest, err := storage.CanonicalDigest(map[string]any{"id": a.ID, "investigation_id": a.InvestigationID, "verdict_id": verdictID,
			"judge_verdict": verdict, "action": a.Action, "check": a.Check, "reason": a.Reason, "actor_id": a.ActorID})
		if err != nil {
			return err
		}

		auditAction := map[string]string{Comment: "jury.comment", Accept: "jury.decision", Reject: "jury.decision"}[a.Action]
		if a.OverridesJudge {
			auditAction = "jury.override"
		}
		meta, err := json.Marshal(map[string]any{"investigation_id": a.InvestigationID, "jury_action_id": a.ID, "verdict_id": verdictID,
			"judge_verdict": verdict, "action": a.Action, "check": a.Check, "overrides_judge": a.OverridesJudge, "digest": digest})
		if err != nil {
			return err
		}
		a.AuditEventID = storage.NewID("aud")
		if _, err := tx.Exec(ctx, `INSERT INTO audit_events (id, project_id, actor_id, action, resource_type, resource_id, metadata)
			VALUES ($1, $2, $3, $4, 'investigation', $5, $6)`, a.AuditEventID, r.ProjectID, a.ActorID, auditAction, a.InvestigationID, meta); err != nil {
			return fmt.Errorf("jury: audit: %w", err)
		}

		keys, err := ledger.Append(ctx, tx, a.InvestigationID, ledger.Entry{
			Source:   "jury",
			Expected: fmt.Sprintf("the Judge's verdict %s (attempt %d) stands unchanged; a human decision never changes it", verdict, attempt),
			Observed: observed(a, attempt),
			Digest:   digest,
			Result:   ledger.Info,
		})
		if err != nil {
			return err
		}
		a.LedgerEntry = keys[0]

		if err := tx.QueryRow(ctx, `INSERT INTO jury_actions (id, investigation_id, verdict_id, judge_verdict, actor_id, action, check_name,
				reason, overrides_judge, ledger_entry, audit_event_id)
			VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), $8, $9, $10, $11) RETURNING occurred_at`,
			a.ID, a.InvestigationID, verdictID, verdict, a.ActorID, a.Action, a.Check, a.Reason, a.OverridesJudge, a.LedgerEntry, a.AuditEventID).Scan(&a.OccurredAt); err != nil {
			return fmt.Errorf("jury: store the action: %w", err)
		}
		if decision := map[string]string{Accept: "ACCEPTED", Reject: "REJECTED"}[a.Action]; decision != "" {
			if _, err := tx.Exec(ctx, `UPDATE investigations SET human_decision = $2 WHERE id = $1`, a.InvestigationID, decision); err != nil {
				return fmt.Errorf("jury: human decision: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return Action{}, err
	}
	return a, nil
}

// observed is the ledger line: who did what against which verdict, and why (shortened; the full
// reason is in jury_actions and covered by the digest).
func observed(a Action, attempt int) string {
	reason := a.Reason
	if utf8.RuneCountInString(reason) > 300 {
		reason = string([]rune(reason)[:300]) + "..."
	}
	on := ""
	if a.Check != "" {
		on = " on check " + a.Check
	}
	switch {
	case a.Action == Comment:
		return fmt.Sprintf("%s commented%s (Judge: %s, attempt %d): %s", a.ActorID, on, a.JudgeVerdict, attempt, reason)
	case a.OverridesJudge:
		return fmt.Sprintf("OVERRIDE: %s %sED%s the Judge's %s (attempt %d): %s", a.ActorID, a.Action, on, a.JudgeVerdict, attempt, reason)
	default:
		return fmt.Sprintf("%s %sED%s, agreeing with the Judge's %s (attempt %d): %s", a.ActorID, a.Action, on, a.JudgeVerdict, attempt, reason)
	}
}

// Get returns the Judge's latest verdict as stored, the human decision and every action, oldest
// first. Another project's investigation is ErrNotFound.
func (s *Service) Get(ctx context.Context, projectID, investigationID string) (Record, error) {
	rec := Record{InvestigationID: investigationID, Actions: []Action{}}
	err := s.Pool.QueryRow(ctx, `SELECT i.human_decision FROM investigations i JOIN incidents inc ON inc.id = i.incident_id
		WHERE i.id = $1 AND inc.project_id = $2`, investigationID, projectID).Scan(&rec.HumanDecision)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, err
	}
	var j Judge
	err = s.Pool.QueryRow(ctx, `SELECT id, verdict, attempt_number, issued_at FROM verdicts WHERE investigation_id = $1
		ORDER BY attempt_number DESC LIMIT 1`, investigationID).Scan(&j.VerdictID, &j.Verdict, &j.AttemptNumber, &j.IssuedAt)
	switch {
	case err == nil:
		rec.Judge = &j
	case !errors.Is(err, pgx.ErrNoRows):
		return Record{}, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, verdict_id, judge_verdict, action, reason, COALESCE(check_name, ''), actor_id,
			overrides_judge, ledger_entry, audit_event_id, occurred_at
		FROM jury_actions WHERE investigation_id = $1 ORDER BY seq`, investigationID)
	if err != nil {
		return Record{}, err
	}
	defer rows.Close()
	for rows.Next() {
		a := Action{InvestigationID: investigationID}
		if err := rows.Scan(&a.ID, &a.VerdictID, &a.JudgeVerdict, &a.Action, &a.Reason, &a.Check, &a.ActorID,
			&a.OverridesJudge, &a.LedgerEntry, &a.AuditEventID, &a.OccurredAt); err != nil {
			return Record{}, err
		}
		rec.Actions = append(rec.Actions, a)
	}
	return rec, rows.Err()
}
