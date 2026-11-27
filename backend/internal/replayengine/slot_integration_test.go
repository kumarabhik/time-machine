package replayengine

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/runnerapi"
)

func slotCase(t *testing.T, id, body string, mocks *mockrec.Plan) Scenario {
	t.Helper()
	return Scenario{
		ID: id,
		Steps: []Step{{ID: "request", Operation: "POST /api/payments", Request: runnerapi.RequestSpec{
			Method: "POST", Path: "/api/payments", Body: json.RawMessage(body),
			Headers: map[string]string{"Content-Type": "application/json"}, TimeoutMS: 10000,
			RequestID: "req_" + id, WaitEventMS: 3000,
		}}},
		Mocks: mocks,
	}
}

func payments(t *testing.T, st StepOutcome) (before, inserted int) {
	t.Helper()
	if st.DB == nil {
		t.Fatal("no DB observation")
	}
	tb, ok := st.DB.Before.Table("payments")
	if !ok {
		t.Fatal("payments not inspected")
	}
	td, ok := st.DB.Diff.Table("payments")
	if !ok {
		t.Fatal("payments not in the diff")
	}
	return len(tb.Rows), len(td.Inserted)
}

// S09 (design §35.8 row 1, DEC-048, ERR-038): cases on one reused sandbox. Case A inserts a
// payment; case B, next on the same slot, starts from the template (the row is absent) and its
// mock recording starts empty. Cases C to E follow at once, each after a swap: the first request
// after a swap is judged normally (404 for an unknown customer, never a 500 from a connection the
// swap killed). Nothing is left behind.
func TestSlotNextCaseSeesTheTemplate(t *testing.T) {
	e, reg, shas, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	runID := newRunID(t)
	s, err := e.OpenSlot(SlotSpec{
		Reg: reg, Commit: shas["c0"], RunID: runID, Generation: 1,
		ReplayEnv: map[string]string{"FROZEN_TIME": "2026-11-24T16:45:00Z", "RNG_SEED": "42"},
	})
	if err != nil {
		t.Fatal(err)
	}
	valid := `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":2}`
	unknown := `{"customer_id":"cus_nope","amount":1000,"currency":"USD","installments":2}`

	a, err := s.Run(ctx, slotCase(t, runID+"_a", valid, gatewayOK(t)))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Run(ctx, slotCase(t, runID+"_b", valid, gatewayOK(t)))
	if err != nil {
		t.Fatal(err)
	}
	var later []ScenarioOutcome
	for _, id := range []string{"_c", "_d", "_e"} {
		o, err := s.Run(ctx, slotCase(t, runID+id, unknown, gatewayOK(t)))
		if err != nil {
			t.Fatal(err)
		}
		later = append(later, o)
	}
	if err := s.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}
	assertNothingLeft(t, e, pool, runID)

	for name, o := range map[string]ScenarioOutcome{"A": a, "B": b} {
		st, _ := o.Last()
		if st.Observation.Status != 201 {
			t.Fatalf("case %s: status %d, body %s", name, st.Observation.Status, st.Observation.Body)
		}
		before, inserted := payments(t, st)
		if before != 0 || inserted != 1 {
			t.Errorf("case %s: payments before=%d inserted=%d, want 0 and 1 (template state)", name, before, inserted)
		}
		if st.Mocks == nil || st.Mocks.Counts["payment_gateway.charge"] != 1 || o.Mocks == nil || len(o.Mocks.Calls) != 1 {
			t.Errorf("case %s: the recording must hold this case's one charge only: %+v", name, o.Mocks)
		}
		if o.Host.Samples == 0 || !o.AppState.Running {
			t.Errorf("case %s: host report %+v, app state %+v", name, o.Host, o.AppState)
		}
	}
	for i, o := range later {
		t.Logf("case %d phases: %v (total %s)", i+3, o.Timings, o.Duration)
		st, _ := o.Last()
		if st.Observation.Status != 404 {
			t.Errorf("case %d after a swap: status %d (transport %s), body %s; want 404", i+3, st.Observation.Status, st.Observation.Transport, st.Observation.Body)
		}
	}
	if s.Cases() != 5 {
		t.Errorf("cases = %d, want 5", s.Cases())
	}
}

// A case that kills the app leaves nothing to reuse: the slot refuses the next case, so a crash
// can never be charged to a later case; the caller opens a new slot.
func TestSlotRefusesACaseAfterTheAppDied(t *testing.T) {
	e, reg, shas, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	runID := newRunID(t)
	s, err := e.OpenSlot(SlotSpec{
		Reg: reg, Commit: shas["c1"], Overlay: map[string][]byte{"payment/installment.go": []byte(memoryHog)},
		RunID: runID, Generation: 1,
		ReplayEnv: map[string]string{"FROZEN_TIME": "2026-11-24T16:45:00Z", "RNG_SEED": "42"},
	})
	if err != nil {
		t.Fatal(err)
	}
	c := slotCase(t, runID+"_a", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":2}`, gatewayOK(t))
	c.Steps[0].Request.TimeoutMS = 30000
	o, err := s.Run(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if o.AppState.Running || !o.Host.OOMKilled {
		t.Fatalf("the memory hog should have been OOM-killed: state %+v host %+v", o.AppState, o.Host)
	}
	if _, err := s.Run(ctx, slotCase(t, runID+"_b", `{}`, gatewayOK(t))); !errors.Is(err, ErrSlotDead) {
		t.Fatalf("next case after the app died = %v, want ErrSlotDead", err)
	}
	if err := s.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}
	assertNothingLeft(t, e, pool, runID)
}
