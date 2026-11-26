package investigation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/storage"
)

// Event types (contracts InvestigationEvent.event_type).
const (
	EventStatus       = "status"
	EventFeasibility  = "feasibility"
	EventReplayResult = "replay_result"
	EventError        = "error"
)

// AppendEvent adds one progress event inside tx with the next sequence number. It locks the
// investigation row first, so concurrent writers (worker, cancel) get distinct sequences.
// provenance is "" or one of LIVE, REPLAY, RECORDED, FRESH.
func AppendEvent(ctx context.Context, tx pgx.Tx, investigationID, eventType string, payload any, provenance string) (int64, error) {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM investigations WHERE id = $1 FOR UPDATE`, investigationID); err != nil {
		return 0, fmt.Errorf("lock investigation: %w", err)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("event payload: %w", err)
	}
	var seq int64
	err = tx.QueryRow(ctx, `INSERT INTO investigation_events (id, investigation_id, sequence, event_type, payload, provenance)
		VALUES ($1, $2, (SELECT COALESCE(max(sequence), 0) + 1 FROM investigation_events WHERE investigation_id = $2), $3, $4, NULLIF($5, ''))
		RETURNING sequence`, storage.NewID("iev"), investigationID, eventType, body, provenance).Scan(&seq)
	if err != nil {
		return 0, fmt.Errorf("append event: %w", err)
	}
	return seq, nil
}

// Move transitions the investigation and records a status event in the same transaction.
func Move(ctx context.Context, tx pgx.Tx, id string, from, to State, version int, reason string) (int, error) {
	v, err := Transition(ctx, tx, id, from, to, version, reason)
	if err != nil {
		return 0, err
	}
	payload := map[string]any{"from": from, "to": to, "investigation_status": InvestigationStatus(to)}
	if reason != "" {
		payload["reason"] = reason
	}
	if _, err := AppendEvent(ctx, tx, id, EventStatus, payload, ""); err != nil {
		return 0, err
	}
	return v, nil
}
