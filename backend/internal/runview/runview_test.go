package runview

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"timemachine/backend/internal/inspector"
	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/runnerapi"
)

func outcome() replayengine.ScenarioOutcome {
	diff := inspector.Diff{Tables: []inspector.TableDiff{
		{Table: "accounts", PrimaryKey: []string{"id"}, Updated: []inspector.RowChange{{
			Table: "accounts", Key: "acc_1", Kind: inspector.Updated,
			Columns: []inspector.ColumnChange{{Column: "balance", Before: json.Number("9007199254740993"), After: json.Number("9007199254741493")}},
		}}},
		{Table: "payments", PrimaryKey: []string{"id"}, Inserted: []inspector.RowChange{{
			Table: "payments", Key: "pay_1", Kind: inspector.Inserted, After: inspector.Row{"id": "pay_1", "amount": json.Number("500")},
		}}},
		{Table: "customers", PrimaryKey: []string{"id"}},
	}}
	return replayengine.ScenarioOutcome{
		Steps: []replayengine.StepOutcome{
			{ID: "pay", Observation: runnerapi.Observation{Transport: "response", Status: 201, LatencyMS: 40}},
			{ID: "refund", Observation: runnerapi.Observation{Transport: "response", Status: 201, LatencyMS: 30},
				DB: &replayengine.DBObservation{Diff: diff}},
		},
		Mocks:    &mockrec.Recording{Counts: map[string]int{"payment_gateway.charge": 1, "payment_gateway.refund": 2}},
		Duration: 1500 * time.Millisecond,
	}
}

func TestOf_StoresTrustedStepsChangesAndCalls(t *testing.T) {
	e := Of(outcome(), false)
	if len(e.Steps) != 2 || e.Steps[1].ID != "refund" || e.Steps[1].Status != 201 || e.Steps[1].Transport != "response" {
		t.Errorf("steps = %+v", e.Steps)
	}
	if e.DurationMS != 1500 {
		t.Errorf("duration = %d", e.DurationMS)
	}
	if e.DBChanges == nil || len(*e.DBChanges) != 2 {
		t.Fatalf("db changes = %v: the last step's updated and inserted rows, unchanged tables left out", e.DBChanges)
	}
	up := (*e.DBChanges)[0]
	if up.Table != "accounts" || up.Key != "acc_1" || up.Kind != "updated" || len(up.Columns) != 1 || up.Columns[0].Column != "balance" {
		t.Errorf("update = %+v", up)
	}
	if ins := (*e.DBChanges)[1]; ins.Kind != "inserted" || ins.Key != "pay_1" || ins.Columns != nil {
		t.Errorf("insert = %+v (an inserted row lists no column changes)", ins)
	}
	if e.MockCalls == nil || e.MockCalls.Counts["payment_gateway.refund"] != 2 || !e.MockCalls.OK {
		t.Errorf("mock calls = %+v", e.MockCalls)
	}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "9007199254741493") {
		t.Errorf("numbers must keep their exact text: %s", b)
	}
	var back Evidence
	if err := json.Unmarshal(b, &back); err != nil || back.DBChanges == nil || len(*back.DBChanges) != 2 || back.MockCalls == nil {
		t.Errorf("round trip = %+v, %v", back, err)
	}
}

// A holdout run is sealed (R8.5): its stored evidence never carries row values, only what the
// runner and the mock recorder counted.
func TestOf_ASealedRunCarriesNoRowValues(t *testing.T) {
	e := Of(outcome(), true)
	if e.DBChanges != nil {
		t.Errorf("a sealed run stored db changes: %+v", *e.DBChanges)
	}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"9007199254740993", "acc_1", "pay_1", "balance"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("sealed evidence contains %q: %s", leak, b)
		}
	}
	if e.MockCalls == nil || e.MockCalls.Counts["payment_gateway.charge"] != 1 {
		t.Errorf("mock counts are counts, not inputs, and stay: %+v", e.MockCalls)
	}
}

func TestOf_MissingObservationsStayMissing(t *testing.T) {
	o := outcome()
	o.Steps[1].DB = nil
	o.Mocks = nil
	e := Of(o, false)
	if e.DBChanges != nil || e.MockCalls != nil {
		t.Errorf("no observation must stay absent, never an empty success: %+v %+v", e.DBChanges, e.MockCalls)
	}
	if e := Of(replayengine.ScenarioOutcome{}, false); len(e.Steps) != 0 || e.DBChanges != nil {
		t.Errorf("a run with no step = %+v", e)
	}
	o = outcome()
	o.Mocks.Unconsumed = []mockrec.Unconsumed{{}}
	if e := Of(o, false); e.MockCalls == nil || e.MockCalls.OK {
		t.Errorf("an unconsumed fixture makes the recording not OK: %+v", e.MockCalls)
	}
}
