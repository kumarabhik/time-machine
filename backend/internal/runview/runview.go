// Package runview is the stored, API-facing view of one sandbox run: what the trusted observers
// saw (design §33.7), in one shape for every run type, so the stages, the trial and the API
// agree on it (Q04, U05). A sealed run (a holdout, R8.5) never carries row values.
package runview

import (
	"strings"

	"timemachine/backend/internal/inspector"
	"timemachine/backend/internal/replayengine"
)

// Step is what the trusted runner observed for one step.
type Step struct {
	ID        string `json:"id,omitempty"`
	Status    int    `json:"status"`
	Transport string `json:"transport"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
}

// ColumnChange is one changed column of an updated row; values keep their exact JSON text.
type ColumnChange struct {
	Column string `json:"column"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

// RowChange is one row the DB inspector saw inserted, updated or deleted at the last step.
type RowChange struct {
	Table   string         `json:"table"`
	Key     string         `json:"key"`
	Kind    string         `json:"kind"` // inserted | updated | deleted
	Columns []ColumnChange `json:"columns,omitempty"`
}

// MockCalls is the strict mock recorder's count per dependency operation for the whole run.
type MockCalls struct {
	Counts map[string]int `json:"counts"`
	OK     bool           `json:"ok"`
}

// Evidence is the stored view of one run. A nil DBChanges or MockCalls means "not observed",
// never "nothing happened".
type Evidence struct {
	Steps      []Step       `json:"steps"`
	DurationMS int64        `json:"duration_ms"`
	DBChanges  *[]RowChange `json:"db_changes,omitempty"`
	MockCalls  *MockCalls   `json:"mock_calls,omitempty"`
}

// Of builds the view of one run. With sealed set the row changes are left out entirely.
func Of(o replayengine.ScenarioOutcome, sealed bool) Evidence {
	e := Evidence{Steps: make([]Step, 0, len(o.Steps)), DurationMS: o.Duration.Milliseconds()}
	for _, s := range o.Steps {
		e.Steps = append(e.Steps, Step{ID: s.ID, Status: s.Observation.Status, Transport: s.Observation.Transport, LatencyMS: s.Observation.LatencyMS})
	}
	if last, ok := o.Last(); ok && last.DB != nil && !sealed {
		changes := []RowChange{}
		for _, t := range last.DB.Diff.Tables {
			for _, group := range [][]inspector.RowChange{t.Inserted, t.Updated, t.Deleted} {
				for _, r := range group {
					changes = append(changes, rowChange(r))
				}
			}
		}
		e.DBChanges = &changes
	}
	if o.Mocks != nil {
		counts := make(map[string]int, len(o.Mocks.Counts))
		for k, v := range o.Mocks.Counts {
			counts[k] = v
		}
		e.MockCalls = &MockCalls{Counts: counts, OK: o.Mocks.OK()}
	}
	return e
}

func rowChange(r inspector.RowChange) RowChange {
	out := RowChange{Table: r.Table, Key: r.Key, Kind: strings.ToLower(string(r.Kind))}
	for _, c := range r.Columns {
		out.Columns = append(out.Columns, ColumnChange{Column: c.Column, Before: c.Before, After: c.After})
	}
	return out
}
