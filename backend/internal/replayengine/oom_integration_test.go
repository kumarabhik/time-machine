package replayengine

import (
	"context"
	"testing"
	"time"

	"timemachine/backend/internal/replay"
)

// memoryHog replaces payment/installment.go (an editable path) with a version that allocates and
// touches 1 GiB on the request path: past the 512 MiB memory limit, with swap disabled (S02).
const memoryHog = `package payment

import "errors"

// ErrInvalidInstallments is returned when the installment count cannot form a valid plan.
var ErrInvalidInstallments = errors.New("invalid installment count")

var sink [][]byte

// CalculateInstallment allocates far past the sandbox memory limit before computing.
func CalculateInstallment(amount, installments int64) (installment, first int64, err error) {
	for i := 0; i < 64; i++ {
		b := make([]byte, 16<<20)
		for j := 0; j < len(b); j += 4096 {
			b[j] = 1
		}
		sink = append(sink, b)
	}
	installment = amount / installments
	first = amount - installment*(installments-1)
	return installment, first, nil
}
`

// R03b: a patch that exhausts memory is killed by the kernel, and the trusted observers (the
// runner and the host monitor) say so, without trusting anything from inside the guest.
func TestOOMIsObservedFromOutside(t *testing.T) {
	e, reg, shas, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	runID := newRunID(t)
	c := zeroInstallments("req_oom_" + runID)
	c.Request.Body = []byte(`{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":2}`)
	c.Request.TimeoutMS = 30000
	out, err := e.Replay(ctx, reg, shas["c1"], map[string][]byte{"payment/installment.go": []byte(memoryHog)}, runID, 1, c)
	if err != nil {
		t.Fatal(err)
	}
	assertNothingLeft(t, e, pool, runID)
	t.Logf("transport=%s status=%d class=%s state=%+v host=%+v", out.Observation.Transport, out.Observation.Status,
		out.Signature.OutcomeClass, out.AppState, out.Host)
	if out.Signature.OutcomeClass != replay.OutcomeResourceKilled {
		t.Errorf("outcome class = %s, want %s", out.Signature.OutcomeClass, replay.OutcomeResourceKilled)
	}
	if !out.Host.OOMKilled || out.Host.MemoryLimit != 512<<20 {
		t.Errorf("host report = %+v, want OOMKilled with a 512 MiB limit", out.Host)
	}
}
