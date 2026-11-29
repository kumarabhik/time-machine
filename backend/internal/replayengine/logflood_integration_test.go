package replayengine

import (
	"context"
	"testing"
	"time"
)

// logFlood replaces payment/installment.go with a version that writes 32 MiB to stdout on the
// request path, then computes the plan normally.
const logFlood = `package payment

import (
	"errors"
	"os"
	"strings"
)

// ErrInvalidInstallments is returned when the installment count cannot form a valid plan.
var ErrInvalidInstallments = errors.New("invalid installment count")

// CalculateInstallment floods the container's stdout before computing.
func CalculateInstallment(amount, installments int64) (installment, first int64, err error) {
	line := strings.Repeat("flood ", 170) + "\n"
	for i := 0; i < 32*1024*1024/len(line); i++ {
		_, _ = os.Stdout.WriteString(line)
	}
	installment = amount / installments
	first = amount - installment*(installments-1)
	return installment, first, nil
}
`

// S26 (design §33.19): a container that floods its output cannot grow the log past the cap. The
// host monitor reads the size from the Docker daemon (never from the guest), the request is still
// answered, and the report says the log hit its cap.
func TestContainerOutputFloodKeepsTheLogBounded(t *testing.T) {
	e, reg, shas, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	runID := newRunID(t)
	c := zeroInstallments("req_flood_" + runID)
	c.Request.Body = []byte(`{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":2}`)
	c.Request.TimeoutMS = 30000
	out, err := e.Replay(ctx, reg, shas["c1"], map[string][]byte{"payment/installment.go": []byte(logFlood)}, runID, 1, c)
	if err != nil {
		t.Fatal(err)
	}
	assertNothingLeft(t, e, pool, runID)
	t.Logf("status=%d transport=%s logBytes=%d capped=%v", out.Observation.Status, out.Observation.Transport, out.Host.LogBytes, out.Host.LogCapped)
	// The app blocks on its own stdout while Docker's logging driver drains a flood, so it may
	// answer late or not at all; that is the app's behaviour and the Judge fails such a case. What
	// the sandbox owes is a bounded log, a bounded run time and a clean teardown.
	if out.Observation.Status == 201 && out.Observation.Transport == "response" {
		t.Logf("the app still answered 201 despite the flood")
	}
	if out.Host.LogBytes > 2<<20 {
		t.Errorf("log is %d bytes, want at most 2 MiB (32 MiB were written)", out.Host.LogBytes)
	}
	if !out.Host.LogCapped {
		t.Errorf("host report does not say the log hit its cap: %+v", out.Host)
	}
}
