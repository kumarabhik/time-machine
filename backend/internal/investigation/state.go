// Package investigation owns the investigation lifecycle (design doc §14.2, §33.9, roadmap Q02).
package investigation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// State is an investigation lifecycle state (contracts InvestigationState).
type State string

// States (§14.2).
const (
	Queued             State = "QUEUED"
	CollectingEvidence State = "COLLECTING_EVIDENCE"
	BuildingManifest   State = "BUILDING_MANIFEST"
	WaitingForContext  State = "WAITING_FOR_CONTEXT"
	Reproducing        State = "REPRODUCING"
	Analyzing          State = "ANALYZING"
	GeneratingPatch    State = "GENERATING_PATCH"
	Validating         State = "VALIDATING"
	Cancelling         State = "CANCELLING"
	Completed          State = "COMPLETED"
	Inconclusive       State = "INCONCLUSIVE"
	Unresolved         State = "UNRESOLVED"
	Failed             State = "FAILED"
	Cancelled          State = "CANCELLED"
)

// All lists every state.
var All = []State{Queued, CollectingEvidence, BuildingManifest, WaitingForContext, Reproducing, Analyzing,
	GeneratingPatch, Validating, Cancelling, Completed, Inconclusive, Unresolved, Failed, Cancelled}

// transitions is the full legal graph. It follows the §14.2 diagram, plus:
//   - Cancellation from every active state (§14.2 "only representative edges are drawn"): states that
//     hold no sandbox (QUEUED, WAITING_FOR_CONTEXT) cancel directly; the rest go through CANCELLING
//     so cleanup is recorded first.
//   - REPRODUCING → COMPLETED for mode reproduce_only.
//   - ANALYZING / GENERATING_PATCH → UNRESOLVED when the global budget runs out there (§33.15).
//   - FAILED from every working state (infrastructure or classified errors).
//
// (SYSTEMS.md DEC-017.)
var transitions = map[State][]State{
	Queued:             {CollectingEvidence, Cancelled, Failed},
	CollectingEvidence: {BuildingManifest, Failed, Cancelling},
	BuildingManifest:   {WaitingForContext, Reproducing, Inconclusive, Failed, Cancelling},
	WaitingForContext:  {BuildingManifest, Cancelled, Failed},
	Reproducing:        {Analyzing, Completed, Inconclusive, Failed, Cancelling},
	Analyzing:          {GeneratingPatch, Unresolved, Failed, Cancelling},
	GeneratingPatch:    {Validating, Unresolved, Failed, Cancelling},
	Validating:         {GeneratingPatch, Completed, Unresolved, Failed, Cancelling},
	Cancelling:         {Cancelled, Failed},
}

// IsTerminal reports whether no transition can leave s.
func IsTerminal(s State) bool {
	switch s {
	case Completed, Inconclusive, Unresolved, Failed, Cancelled:
		return true
	default:
		return false
	}
}

// IsValid reports whether s is a known state.
func IsValid(s State) bool {
	for _, x := range All {
		if x == s {
			return true
		}
	}
	return false
}

// CanTransition reports whether from → to is legal.
func CanTransition(from, to State) bool {
	for _, next := range transitions[from] {
		if next == to {
			return true
		}
	}
	return false
}

// Next lists the legal successors of s.
func Next(s State) []State { return append([]State(nil), transitions[s]...) }

// InvestigationStatus maps a lifecycle state to the coarse investigation_status dimension (§33.2).
func InvestigationStatus(s State) string {
	switch s {
	case Completed, Inconclusive:
		return "COMPLETED" // an inconclusive investigation completed; reproduction_status says why
	case Unresolved:
		return "UNRESOLVED"
	case Failed:
		return "FAILED"
	case Cancelled:
		return "CANCELLED"
	default:
		return "RUNNING"
	}
}

// Errors from Transition.
var (
	ErrIllegalTransition = errors.New("investigation: illegal state transition")
	ErrConflict          = errors.New("investigation: concurrent update (state or version changed)")
)

// Transition moves an investigation from → to inside tx, guarded by the expected state and
// optimistic version (§8.4, §33.9). Exactly one of two racing writers (e.g. cancel vs complete)
// wins; the loser gets ErrConflict. Returns the new version.
func Transition(ctx context.Context, tx pgx.Tx, id string, from, to State, version int, reason string) (int, error) {
	if !CanTransition(from, to) {
		return 0, fmt.Errorf("%w: %s -> %s", ErrIllegalTransition, from, to)
	}
	var newVersion int
	err := tx.QueryRow(ctx, `UPDATE investigations SET
		    status = $3, version = version + 1,
		    started_at = CASE WHEN started_at IS NULL AND $3 <> 'CANCELLED' THEN now() ELSE started_at END,
		    completed_at = CASE WHEN $5 THEN now() ELSE completed_at END,
		    failure_reason = CASE WHEN $3 = 'FAILED' THEN NULLIF($6, '') ELSE failure_reason END
		WHERE id = $1 AND status = $2 AND version = $4
		RETURNING version`, id, string(from), string(to), version, IsTerminal(to), reason).Scan(&newVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrConflict
	}
	if err != nil {
		return 0, fmt.Errorf("transition: %w", err)
	}
	return newVersion, nil
}
