package investigation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/manifest"
)

// ErrNoManifestYet means the investigation exists but has no manifest version yet.
var ErrNoManifestYet = errors.New("investigation: no manifest yet")

// ManifestRow is one stored manifest version.
type ManifestRow struct {
	ID, Hash, Fidelity string
	Version            int
	Content            map[string]any
	Inputs             map[string]manifest.InputRecord
	CreatedAt          time.Time
}

func exists(ctx context.Context, pool *pgxpool.Pool, projectID, id string) error {
	var ok bool
	err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM investigations i JOIN incidents inc ON inc.id = i.incident_id
		WHERE i.id = $1 AND inc.project_id = $2)`, id, projectID).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// LatestManifest returns the newest manifest version of a project's investigation.
func LatestManifest(ctx context.Context, pool *pgxpool.Pool, projectID, id string) (ManifestRow, error) {
	if err := exists(ctx, pool, projectID, id); err != nil {
		return ManifestRow{}, err
	}
	var m ManifestRow
	var content, inputs []byte
	err := pool.QueryRow(ctx, `SELECT id, manifest_version, content_hash, fidelity, content, input_status_json, created_at
		FROM replay_manifests WHERE investigation_id = $1 ORDER BY manifest_version DESC LIMIT 1`, id).
		Scan(&m.ID, &m.Version, &m.Hash, &m.Fidelity, &content, &inputs, &m.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNoManifestYet
	}
	if err != nil {
		return m, fmt.Errorf("load manifest: %w", err)
	}
	if err := json.Unmarshal(content, &m.Content); err != nil {
		return m, fmt.Errorf("manifest content: %w", err)
	}
	if err := json.Unmarshal(inputs, &m.Inputs); err != nil {
		return m, fmt.Errorf("manifest inputs: %w", err)
	}
	return m, nil
}

// FeasibilityInput is one input line of the feasibility report.
type FeasibilityInput struct {
	Name, Status, Note   string
	Required, OnCodePath bool
}

// FeasibilityReport is the pre-sandbox report (§33.11) for the latest manifest.
type FeasibilityReport struct {
	manifest.Feasibility
	Inputs []FeasibilityInput
}

// Feasibility recomputes the report from the latest manifest's stored input statuses, with the
// same rules that sealed it (manifest.Analyze), inputs sorted by name.
func Feasibility(ctx context.Context, pool *pgxpool.Pool, projectID, id string) (FeasibilityReport, error) {
	m, err := LatestManifest(ctx, pool, projectID, id)
	if err != nil {
		return FeasibilityReport{}, err
	}
	r := FeasibilityReport{Feasibility: manifest.Analyze(m.Inputs)}
	notes := map[string]string{}
	for _, reason := range r.Reasons {
		notes[reason.Input] = reason.Effect
	}
	for name, rec := range m.Inputs {
		note := notes[name]
		if rec.Source != "" {
			if note != "" {
				note += "; "
			}
			note += "source: " + rec.Source
		}
		r.Inputs = append(r.Inputs, FeasibilityInput{Name: name, Status: rec.Status, Required: rec.Required,
			OnCodePath: rec.Required || rec.OnCodePath, Note: note})
	}
	sort.Slice(r.Inputs, func(i, j int) bool { return r.Inputs[i].Name < r.Inputs[j].Name })
	return r, nil
}

// EventRow is one stored progress event.
type EventRow struct {
	Sequence   int64
	Type       string
	Payload    map[string]any
	Provenance string
	CreatedAt  time.Time
}

// MaxEventsPerPage bounds one polling response.
const MaxEventsPerPage = 500

// Events returns events with sequence > after, oldest first.
func Events(ctx context.Context, pool *pgxpool.Pool, projectID, id string, after int64) ([]EventRow, error) {
	if err := exists(ctx, pool, projectID, id); err != nil {
		return nil, err
	}
	rows, err := pool.Query(ctx, `SELECT sequence, event_type, payload, COALESCE(provenance, ''), created_at
		FROM investigation_events WHERE investigation_id = $1 AND sequence > $2 ORDER BY sequence LIMIT $3`, id, after, MaxEventsPerPage)
	if err != nil {
		return nil, fmt.Errorf("events: %w", err)
	}
	defer rows.Close()
	var out []EventRow
	for rows.Next() {
		var e EventRow
		var payload []byte
		if err := rows.Scan(&e.Sequence, &e.Type, &payload, &e.Provenance, &e.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(payload, &e.Payload); err != nil {
			return nil, fmt.Errorf("event %d payload: %w", e.Sequence, err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
