package investigation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// View is an investigation as the API shows it.
type View struct {
	ID, IncidentID, Status, Mode, LLMMode, PinnedOccurrenceID, PolicyVersion string
	Version                                                                  int
	ReproductionStatus, CandidateVerdict, CausalConfidence                   string
	InfrastructureStatus, HumanDecision                                      string
	ReplayFidelity                                                           *string
	CreatedAt                                                                time.Time
	StartedAt, CompletedAt                                                   *time.Time
	FailureReason                                                            *string
}

// Get reads one investigation of the project.
func Get(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, projectID, id string) (View, error) {
	var v View
	err := db.QueryRow(ctx, `SELECT i.id, i.incident_id, i.status, i.mode, i.llm_mode, i.pinned_occurrence_id, i.policy_version,
		i.version, i.reproduction_status, i.candidate_verdict, i.causal_confidence, i.infrastructure_status,
		i.human_decision, i.replay_fidelity, i.created_at, i.started_at, i.completed_at, i.failure_reason
		FROM investigations i JOIN incidents inc ON inc.id = i.incident_id
		WHERE i.id = $1 AND inc.project_id = $2`, id, projectID).Scan(
		&v.ID, &v.IncidentID, &v.Status, &v.Mode, &v.LLMMode, &v.PinnedOccurrenceID, &v.PolicyVersion,
		&v.Version, &v.ReproductionStatus, &v.CandidateVerdict, &v.CausalConfidence, &v.InfrastructureStatus,
		&v.HumanDecision, &v.ReplayFidelity, &v.CreatedAt, &v.StartedAt, &v.CompletedAt, &v.FailureReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	if err != nil {
		return v, fmt.Errorf("get investigation: %w", err)
	}
	return v, nil
}
