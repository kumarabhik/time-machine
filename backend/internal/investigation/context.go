package investigation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/storage"
)

// JobBuildManifest rebuilds the manifest after context arrives.
const JobBuildManifest = "build_manifest"

// Errors returned by SubmitContext.
var (
	ErrNotFound           = errors.New("investigation: not found")
	ErrNotWaiting         = errors.New("investigation: not waiting for context")
	ErrNoManifest         = errors.New("investigation: no manifest to supply context for")
	ErrInputNotAccepted   = errors.New("investigation: input is not missing or weak in the current manifest")
	ErrEmptySubmission    = errors.New("investigation: submit at least one input or proceed_approximate")
	ErrDuplicateInputName = errors.New("investigation: input supplied twice")
)

// ContextInput is one value a person supplies for a missing input.
type ContextInput struct {
	Name  string
	Value any
}

// ContextSubmission answers WAITING_FOR_CONTEXT (§14.2): supply inputs, or explicitly accept an
// approximate replay.
type ContextSubmission struct {
	ProjectID          string
	InvestigationID    string
	SubmittedBy        string
	Inputs             []ContextInput
	ProceedApproximate bool
}

// acceptsContext lists the input statuses a person may answer. CAPTURED and REDACTED inputs
// already have production evidence; a person can't overwrite it.
var acceptsContext = map[string]bool{
	manifest.StatusMissing:   true,
	manifest.StatusInferred:  true,
	manifest.StatusSynthetic: true,
}

// SubmitContext stores the context, moves WAITING_FOR_CONTEXT → BUILDING_MANIFEST and queues a
// manifest rebuild, all in one transaction (roadmap M06). The waiting investigation holds no
// worker or sandbox (§14.2), so nothing else needs releasing.
func (s *Starter) SubmitContext(ctx context.Context, sub ContextSubmission) error {
	if len(sub.Inputs) == 0 && !sub.ProceedApproximate {
		return ErrEmptySubmission
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	var status string
	var version int
	err = tx.QueryRow(ctx, `SELECT i.status, i.version FROM investigations i
		JOIN incidents inc ON inc.id = i.incident_id
		WHERE i.id = $1 AND inc.project_id = $2 FOR UPDATE OF i`, sub.InvestigationID, sub.ProjectID).Scan(&status, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load investigation: %w", err)
	}
	if State(status) != WaitingForContext {
		return fmt.Errorf("%w (state %s)", ErrNotWaiting, status)
	}

	var mv int
	var statusJSON []byte
	err = tx.QueryRow(ctx, `SELECT manifest_version, input_status_json FROM replay_manifests
		WHERE investigation_id = $1 ORDER BY manifest_version DESC LIMIT 1`, sub.InvestigationID).Scan(&mv, &statusJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoManifest
	}
	if err != nil {
		return fmt.Errorf("load manifest: %w", err)
	}
	var inputs map[string]manifest.InputRecord
	if err := json.Unmarshal(statusJSON, &inputs); err != nil {
		return fmt.Errorf("manifest input status: %w", err)
	}

	values := map[string]any{}
	for _, in := range sub.Inputs {
		rec, ok := inputs[in.Name]
		if !ok || !acceptsContext[rec.Status] {
			return fmt.Errorf("%w: %q", ErrInputNotAccepted, in.Name)
		}
		if _, dup := values[in.Name]; dup {
			return fmt.Errorf("%w: %q", ErrDuplicateInputName, in.Name)
		}
		values[in.Name] = in.Value
	}
	redacted, altered := values, []string{}
	if s.Redactor != nil && len(values) > 0 {
		redacted, altered = s.Redactor.Redact(values)
	}
	sort.Strings(altered)
	inputsJSON, err := json.Marshal(redacted)
	if err != nil {
		return fmt.Errorf("context inputs: %w", err)
	}
	alteredJSON, err := json.Marshal(altered)
	if err != nil {
		return err
	}

	var seq int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(max(sequence), 0) + 1 FROM investigation_context WHERE investigation_id = $1`,
		sub.InvestigationID).Scan(&seq); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO investigation_context
		(id, investigation_id, sequence, submitted_by, inputs, redacted_fields, proceed_approximate, manifest_version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		storage.NewID("ctx"), sub.InvestigationID, seq, sub.SubmittedBy, inputsJSON, alteredJSON, sub.ProceedApproximate, mv); err != nil {
		return fmt.Errorf("store context: %w", err)
	}
	if sub.ProceedApproximate {
		if _, err := tx.Exec(ctx, `UPDATE investigations SET allow_approximate = true WHERE id = $1`, sub.InvestigationID); err != nil {
			return err
		}
	}
	if _, err := Transition(ctx, tx, sub.InvestigationID, WaitingForContext, BuildingManifest, version, ""); err != nil {
		return err
	}
	if _, err := queue.Enqueue(ctx, tx, queue.NewJob{
		InvestigationID: sub.InvestigationID, Type: JobBuildManifest,
		IdempotencyKey: fmt.Sprintf("%s:%s:%d", JobBuildManifest, sub.InvestigationID, seq),
		Payload:        map[string]any{"context_sequence": seq, "answers_manifest_version": mv},
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
