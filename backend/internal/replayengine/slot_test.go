package replayengine

import (
	"errors"
	"testing"
	"time"
)

// DEC-048: a service that does not declare its driver's idle re-check cannot be reused safely
// after a database swap (ERR-038); it must run restart per case instead.
func TestOpenSlotRefusesUndeclaredIdleRecheck(t *testing.T) {
	reg := gatewayRegistration()
	reg.Database.IdleRecheckMS = 0
	if _, err := (&Engine{}).OpenSlot(SlotSpec{Reg: reg, Commit: "c", RunID: "r", Generation: 1}); !errors.Is(err, ErrSlotUnsupported) {
		t.Fatalf("OpenSlot = %v, want ErrSlotUnsupported", err)
	}
}

// The quiet period counts from the start of the swap: the swap terminates every connection, so
// none can have been used later. It is the declared re-check plus a fixed margin.
func TestSlotQuietPeriod(t *testing.T) {
	reg := gatewayRegistration()
	reg.Database.IdleRecheckMS = 1000
	s, err := (&Engine{}).OpenSlot(SlotSpec{Reg: reg, Commit: "c", RunID: "r", Generation: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.quiet(); got != 1500*time.Millisecond {
		t.Fatalf("quiet = %s, want 1.5s (1000 ms declared + 500 ms margin)", got)
	}
}

// ERR-038: the first request of a case may go out only once the quiet period since the swap's
// start has passed. On this machine the observation work alone usually takes longer, so the
// end-to-end test cannot show the wait; this pins the rule itself.
func TestQuietLeftCountsFromTheSwapStart(t *testing.T) {
	t0 := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	q := 1500 * time.Millisecond
	for _, c := range []struct {
		elapsed, want time.Duration
	}{
		{0, q},
		{250 * time.Millisecond, 1250 * time.Millisecond},
		{q - time.Millisecond, time.Millisecond},
		{q, 0},
		{3 * time.Second, 0},
	} {
		if got := quietLeft(t0, t0.Add(c.elapsed), q); got != c.want {
			t.Errorf("after %s: wait %s, want %s", c.elapsed, got, c.want)
		}
	}
}
