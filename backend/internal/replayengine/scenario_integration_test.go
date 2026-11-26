package replayengine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/runnerapi"
)

// duplicateRefund is the design doc §33.11 scenario: pay, refund in full, refund again.
func duplicateRefund(t *testing.T, prefix string) Scenario {
	post := func(id, path, body string) runnerapi.RequestSpec {
		return runnerapi.RequestSpec{
			Method: "POST", Path: path, Body: json.RawMessage(body),
			Headers: map[string]string{"Content-Type": "application/json"}, TimeoutMS: 5000,
			RequestID: prefix + "_" + id, WaitEventMS: 3000,
		}
	}
	s1 := post("pay", "/api/payments", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":1}`)
	s2 := post("r1", "/api/payments/${pid}/refund", `{"amount":1000}`)
	s3 := post("r2", "/api/payments/${pid}/refund", `{"amount":1000}`)
	return Scenario{
		ID: "duplicate_refund",
		Steps: []Step{
			{ID: "pay", Operation: "POST /api/payments", Request: s1, Save: map[string]string{"pid": "/payment_id"}},
			{ID: "refund", Operation: "POST /api/payments/{id}/refund", Request: s2},
			{ID: "refund_again", Operation: "POST /api/payments/{id}/refund", Request: s3},
		},
		ReplayEnv: map[string]string{"FROZEN_TIME": "2026-11-24T16:45:00Z", "RNG_SEED": "42"},
		Mocks:     gatewayOK(t),
	}
}

func logSteps(t *testing.T, so ScenarioOutcome) {
	t.Helper()
	for _, st := range so.Steps {
		changes := ""
		if st.DB != nil {
			for _, td := range st.DB.Diff.Tables {
				if !td.Unchanged() {
					changes += fmt.Sprintf("%s(+%d ~%d -%d) ", td.Table, len(td.Inserted), len(td.Updated), len(td.Deleted))
				}
			}
		}
		counts := map[string]int{}
		if st.Mocks != nil {
			counts = st.Mocks.Counts
		}
		t.Logf("step %s: %s %s -> %d %s | rows: %s| calls: %v", st.ID, st.Request.Method, st.Request.Path, st.Observation.Status, st.Observation.Body, changes, counts)
	}
}

// M04: on the correct commit the duplicate refund is refused with 409 and moves no money.
func TestScenarioDuplicateRefundCorrectCommit(t *testing.T) {
	e, reg, shas, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	runID := newRunID(t)
	so, err := e.ReplayScenario(ctx, reg, shas["c0"], nil, runID, 1, duplicateRefund(t, "req_m04c0_"+runID))
	if err != nil {
		t.Fatal(err)
	}
	assertNothingLeft(t, e, pool, runID)
	logSteps(t, so)
	if so.Incomplete != "" || len(so.Steps) != 3 {
		t.Fatalf("incomplete: %q (%d steps)", so.Incomplete, len(so.Steps))
	}
	if so.Steps[0].Saved["pid"] == "" || !strings.Contains(so.Steps[1].Request.Path, so.Steps[0].Saved["pid"]) {
		t.Fatalf("payment id not carried into step 2: saved %v, path %s", so.Steps[0].Saved, so.Steps[1].Request.Path)
	}
	if so.Steps[1].Observation.Status != 201 {
		t.Fatalf("first refund = %d", so.Steps[1].Observation.Status)
	}
	last, _ := so.Last()
	if last.Observation.Status != 409 || !strings.Contains(last.Observation.Body, "ALREADY_REFUNDED") {
		t.Fatalf("second refund = %d %s, want 409 ALREADY_REFUNDED", last.Observation.Status, last.Observation.Body)
	}
	for _, td := range last.DB.Diff.Tables {
		if !td.Unchanged() {
			t.Errorf("second refund changed %s: %+v", td.Table, td)
		}
	}
	if last.Mocks.Counts["payment_gateway.refund"] != 0 {
		t.Errorf("second refund called the gateway: %v", last.Mocks.Counts)
	}
	// The first refund credited the account exactly once.
	acc, _ := so.Steps[1].DB.Diff.Table("accounts")
	if len(acc.Updated) != 1 {
		t.Fatalf("first refund account updates = %+v", acc.Updated)
	}
	if d, ok := acc.Updated[0].Columns[0].IntDelta(); !ok || d != 1000 {
		t.Errorf("first refund credit = %d, %v; want +1000", d, ok)
	}
	if so.Mocks == nil || !so.Mocks.OK() || so.Mocks.Counts["payment_gateway.charge"] != 1 || so.Mocks.Counts["payment_gateway.refund"] != 1 {
		t.Errorf("whole-scenario recording = %+v", so.Mocks)
	}
}

// M04: the buggy commit fails at the duplicate refund with a recovered divide-by-zero panic; the
// signature is taken at that step.
func TestScenarioDuplicateRefundBuggyCommit(t *testing.T) {
	e, reg, shas, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	runID := newRunID(t)
	so, err := e.ReplayScenario(ctx, reg, shas["c3"], nil, runID, 1, duplicateRefund(t, "req_m04c3_"+runID))
	if err != nil {
		t.Fatal(err)
	}
	assertNothingLeft(t, e, pool, runID)
	logSteps(t, so)
	t.Logf("signature: %+v", so.Signature)
	if so.Incomplete != "" || len(so.Steps) != 3 {
		t.Fatalf("incomplete: %q", so.Incomplete)
	}
	if so.Signature.OutcomeClass != replay.OutcomeHTTP500Recovered || !strings.Contains(so.Signature.ErrorType, "divide by zero") ||
		so.Signature.Operation != "POST /api/payments/{id}/refund" || so.Signature.Location.File == "" {
		t.Fatalf("signature = %+v", so.Signature)
	}
	if !so.AppState.Running {
		t.Error("app should survive a recovered panic")
	}
}

// M04 fail closed: a variable that can't be saved stops the scenario with a reason, keeping the
// steps that ran.
func TestScenarioIncompleteWhenSaveFails(t *testing.T) {
	e, reg, shas, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	runID := newRunID(t)
	sc := duplicateRefund(t, "req_m04x_"+runID)
	sc.Steps[0].Save = map[string]string{"pid": "/no_such_field"}
	so, err := e.ReplayScenario(ctx, reg, shas["c0"], nil, runID, 1, sc)
	if err != nil {
		t.Fatal(err)
	}
	assertNothingLeft(t, e, pool, runID)
	if so.Incomplete == "" || len(so.Steps) != 1 || so.Signature.OutcomeClass != "" {
		t.Fatalf("outcome = incomplete %q, %d steps, signature %+v", so.Incomplete, len(so.Steps), so.Signature)
	}
}
