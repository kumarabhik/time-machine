package stages

import (
	"encoding/json"
	"testing"
	"time"

	"timemachine/backend/internal/inspector"
	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/runnerapi"
)

// Every stored run outcome carries the runview fields (Q04, U05), plus the stage's own keys.
func TestRunOutcome_AddsTheObserversViewToTheStageKeys(t *testing.T) {
	out := replayengine.ScenarioOutcome{
		Steps: []replayengine.StepOutcome{{ID: "request", Observation: runnerapi.Observation{Transport: "response", Status: 500, LatencyMS: 12},
			DB: &replayengine.DBObservation{}}},
		Mocks:    &mockrec.Recording{Counts: map[string]int{"payment_gateway.charge": 0}},
		Duration: 2 * time.Second,
	}
	b, err := runOutcome(out, map[string]any{"match": "MATCHED", "image": "tm-app:x"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"steps", "duration_ms", "db_changes", "mock_calls", "match", "image"} {
		if _, ok := m[k]; !ok {
			t.Errorf("outcome has no %q: %s", k, b)
		}
	}
	if string(m["db_changes"]) != "[]" || string(m["duration_ms"]) != "2000" {
		t.Errorf("observed no change = %s, duration = %s", m["db_changes"], m["duration_ms"])
	}
	if _, err := runOutcome(out, map[string]any{"steps": 1}); err == nil {
		t.Error("a stage key may not overwrite an observer's field")
	}
	// a diff with a change is listed by key and column
	out.Steps[0].DB.Diff = inspector.Diff{Tables: []inspector.TableDiff{{Table: "accounts", Updated: []inspector.RowChange{{Table: "accounts", Key: "a", Kind: inspector.Updated}}}}}
	b, err = runOutcome(out, nil)
	if err != nil || !json.Valid(b) {
		t.Fatalf("%s %v", b, err)
	}
	if err := json.Unmarshal(b, &m); err != nil || string(m["db_changes"]) == "[]" {
		t.Errorf("db_changes = %s", m["db_changes"])
	}
}
