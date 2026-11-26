// Package ledger is the append-only evidence ledger (design doc §33.17, roadmap J08). Every
// fact a verdict may rest on is an entry: source, expected, observed, run, digest, result.
// Verdicts link to these entries, never to agent narrative. Rows can't be changed or deleted
// (trigger evidence_ledger_append_only); a correction is a new entry.
package ledger

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/storage"
)

// Results an entry can have. INFO records a fact that is not a check.
const (
	Pass    = "PASS"
	Fail    = "FAIL"
	Missing = "MISSING"
	Error   = "ERROR"
	Info    = "INFO"
)

var results = map[string]bool{Pass: true, Fail: true, Missing: true, Error: true, Info: true}

// Entry is one ledger line. Key (E001, E002, ...) is assigned by Append.
type Entry struct {
	Key       string    `json:"id"`
	Source    string    `json:"source"`
	Expected  string    `json:"expected,omitempty"`
	Observed  string    `json:"observed,omitempty"`
	RunID     string    `json:"run_id,omitempty"` // a sandbox_runs id
	Digest    string    `json:"digest,omitempty"`
	Result    string    `json:"result"`
	CreatedAt time.Time `json:"created_at"`
}

// Append adds entries in order inside tx, numbering them after the last key. It locks the
// investigation row, so concurrent writers never collide on a key.
func Append(ctx context.Context, tx pgx.Tx, investigationID string, entries ...Entry) ([]string, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM investigations WHERE id = $1 FOR UPDATE`, investigationID); err != nil {
		return nil, fmt.Errorf("ledger: lock investigation: %w", err)
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(max(substring(entry_key from 2)::int), 0) FROM evidence_ledger WHERE investigation_id = $1`,
		investigationID).Scan(&n); err != nil {
		return nil, fmt.Errorf("ledger: last key: %w", err)
	}
	keys := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Source == "" || !results[e.Result] {
			return nil, fmt.Errorf("ledger: invalid entry %+v", e)
		}
		n++
		key := fmt.Sprintf("E%03d", n)
		if _, err := tx.Exec(ctx, `INSERT INTO evidence_ledger (id, investigation_id, entry_key, source, expected, observed, run_id, digest, result)
			VALUES ($1, $2, $3, $4, NULLIF($5, ''), NULLIF($6, ''), NULLIF($7, ''), NULLIF($8, ''), $9)`,
			storage.NewID("led"), investigationID, key, e.Source, e.Expected, e.Observed, e.RunID, e.Digest, e.Result); err != nil {
			return nil, fmt.Errorf("ledger: append %s: %w", key, err)
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// ErrNotFound means the investigation is not in the project.
var ErrNotFound = errors.New("ledger: investigation not found")

// List returns a project's investigation ledger in key order.
func List(ctx context.Context, pool *pgxpool.Pool, projectID, investigationID string) ([]Entry, error) {
	var ok bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM investigations i JOIN incidents inc ON inc.id = i.incident_id
		WHERE i.id = $1 AND inc.project_id = $2)`, investigationID, projectID).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotFound
	}
	rows, err := pool.Query(ctx, `SELECT entry_key, source, COALESCE(expected, ''), COALESCE(observed, ''), COALESCE(run_id, ''),
		COALESCE(digest, ''), result, created_at FROM evidence_ledger WHERE investigation_id = $1
		ORDER BY substring(entry_key from 2)::int`, investigationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.Key, &e.Source, &e.Expected, &e.Observed, &e.RunID, &e.Digest, &e.Result, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
