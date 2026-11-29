package replayengine

// X05 "repeats never duplicate effects" and S18 "parallel adversarial cases: no contamination"
// (design §33.19). Both run on real sandboxes: the same inserting case repeated on one slot always
// starts from the template and inserts exactly one row; two slots running at the same time never see
// each other's rows or charges.

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestSlotRepeatsNeverDuplicateEffects(t *testing.T) {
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
	const repeats = 5
	var outcomes []ScenarioOutcome
	for i := 0; i < repeats; i++ {
		o, err := s.Run(ctx, slotCase(t, runID+"_r"+string(rune('a'+i)), valid, gatewayOK(t)))
		if err != nil {
			t.Fatalf("repeat %d: %v", i+1, err)
		}
		outcomes = append(outcomes, o)
	}
	if err := s.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}
	assertNothingLeft(t, e, pool, runID)
	for i, o := range outcomes {
		st, _ := o.Last()
		if st.Observation.Status != 201 {
			t.Fatalf("repeat %d: status %d, body %s", i+1, st.Observation.Status, st.Observation.Body)
		}
		before, inserted := payments(t, st)
		if before != 0 || inserted != 1 {
			t.Errorf("repeat %d: payments before=%d inserted=%d, want 0 and 1", i+1, before, inserted)
		}
		if st.Mocks == nil || st.Mocks.Counts["payment_gateway.charge"] != 1 {
			t.Errorf("repeat %d: the gateway was charged %+v, want exactly one charge", i+1, st.Mocks)
		}
	}
}

func TestParallelSlotsDoNotContaminateEachOther(t *testing.T) {
	e, reg, shas, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	runA, runB := newRunID(t), newRunID(t)
	open := func(runID string) *Slot {
		s, err := e.OpenSlot(SlotSpec{
			Reg: reg, Commit: shas["c0"], RunID: runID, Generation: 1,
			ReplayEnv: map[string]string{"FROZEN_TIME": "2026-11-24T16:45:00Z", "RNG_SEED": "42"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	a, b := open(runA), open(runB)
	valid := `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":2}`
	unknown := `{"customer_id":"cus_nope","amount":1000,"currency":"USD","installments":2}`
	const rounds = 3
	type result struct {
		status           int
		before, inserted int
		charges          int
	}
	collect := func(s *Slot, runID, body string) []result {
		var rs []result
		for i := 0; i < rounds; i++ {
			o, err := s.Run(ctx, slotCase(t, runID+"_p"+string(rune('a'+i)), body, gatewayOK(t)))
			if err != nil {
				t.Errorf("%s round %d: %v", runID, i+1, err)
				return rs
			}
			st, _ := o.Last()
			before, inserted := payments(t, st)
			charges := 0
			if st.Mocks != nil {
				charges = st.Mocks.Counts["payment_gateway.charge"]
			}
			rs = append(rs, result{st.Observation.Status, before, inserted, charges})
		}
		return rs
	}
	var ra, rb []result
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); ra = collect(a, runA, valid) }()
	go func() { defer wg.Done(); rb = collect(b, runB, unknown) }()
	wg.Wait()
	for _, s := range []*Slot{a, b} {
		if err := s.Close(ctx); err != nil {
			t.Errorf("close: %v", err)
		}
	}
	assertNothingLeft(t, e, pool, runA)
	assertNothingLeft(t, e, pool, runB)
	if len(ra) != rounds || len(rb) != rounds {
		t.Fatalf("rounds finished: A %d, B %d, want %d each", len(ra), len(rb), rounds)
	}
	for i, r := range ra {
		if r.status != 201 || r.before != 0 || r.inserted != 1 || r.charges != 1 {
			t.Errorf("slot A round %d: %+v, want 201, 0 rows before, 1 inserted, 1 charge", i+1, r)
		}
	}
	for i, r := range rb {
		if r.status != 404 || r.before != 0 || r.inserted != 0 || r.charges != 0 {
			t.Errorf("slot B round %d: %+v, want 404 with no rows and no charge (slot A's payment must be invisible)", i+1, r)
		}
	}
}
