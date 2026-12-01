package stages

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// recordCausalConfidence sets the investigation's causal-confidence dimension (§33.2) to the
// strongest status among its stored hypotheses, with the Judge's order (judge.causalConfidence):
// EXPERIMENTALLY_SUPPORTED, then SUPPORTED, then SUSPECTED, else NONE. It runs whenever the
// hypotheses change, so an investigation that stops before a verdict (the model is unavailable,
// X04 S24) still reports what its experiments showed.
func recordCausalConfidence(ctx context.Context, tx pgx.Tx, investigationID string) error {
	_, err := tx.Exec(ctx, `UPDATE investigations SET causal_confidence = COALESCE((
		SELECT s FROM unnest(ARRAY['EXPERIMENTALLY_SUPPORTED', 'SUPPORTED', 'SUSPECTED']) WITH ORDINALITY AS o(s, n)
		WHERE EXISTS (SELECT 1 FROM hypotheses h WHERE h.investigation_id = $1 AND h.status = o.s)
		ORDER BY n LIMIT 1), 'NONE')
		WHERE id = $1`, investigationID)
	if err != nil {
		return fmt.Errorf("record causal confidence: %w", err)
	}
	return nil
}
