package agentclient

// A09/J09 (design §35.5, DEC-041, DEC-052): the worker sends a provider-request allowance and
// reads back how many requests the service sent. Neither changes the replay key or the
// idempotency key: a retried call with the same allowance is the same call.

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDoSendsTheAllowanceAndReadsTheCount(t *testing.T) {
	c, _, reqs := fakeService(t, func(resp, _ map[string]any) {
		resp["meta"].(map[string]any)["provider_requests"] = 0
	})
	cl := call(t)
	cl.MaxProviderRequests = 4
	resp, err := c.Do(context.Background(), cl)
	if err != nil {
		t.Fatal(err)
	}
	meta := (*reqs)[0]["meta"].(map[string]any)
	if meta["max_provider_requests"] != float64(4) {
		t.Errorf("sent max_provider_requests = %v, want 4", meta["max_provider_requests"])
	}
	if resp.ProviderRequests == nil || *resp.ProviderRequests != 0 {
		t.Errorf("provider_requests = %v, want 0 (a replay hit)", resp.ProviderRequests)
	}

	plain := call(t)
	resp2, err := c.Do(context.Background(), plain)
	if err != nil {
		t.Fatal(err)
	}
	meta2 := (*reqs)[1]["meta"].(map[string]any)
	if _, sent := meta2["max_provider_requests"]; sent {
		t.Errorf("an unset allowance is omitted (DEC-052: absent means 6), sent %v", meta2["max_provider_requests"])
	}
	if meta2["replay_key"] != meta["replay_key"] || meta2["idempotency_key"] != meta["idempotency_key"] {
		t.Error("the allowance must not change the replay or idempotency key")
	}
	if resp2.ReplayKey != resp.ReplayKey {
		t.Error("same call, same replay key")
	}
}

func TestDoLeavesAMissingCountUnknown(t *testing.T) {
	c, _, _ := fakeService(t, nil)
	resp, err := c.Do(context.Background(), call(t))
	if err != nil {
		t.Fatal(err)
	}
	if resp.ProviderRequests != nil {
		t.Errorf("provider_requests = %d: an absent count is unknown, never 0 (DEC-052: charge the allowance)", *resp.ProviderRequests)
	}
}

func TestDoRefusesAnAllowanceOutsideTheContract(t *testing.T) {
	c, hits, _ := fakeService(t, nil)
	for _, n := range []int{-1, 7} {
		cl := call(t)
		cl.MaxProviderRequests = n
		if _, err := c.Do(context.Background(), cl); err == nil {
			t.Errorf("allowance %d was sent", n)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("%d requests reached the service", hits.Load())
	}
}

// J09: the budget releases a reservation only when the call was certainly never sent, so every
// refusal before sending says so, and nothing after sending does.
func TestDoSaysWhenNothingWasSent(t *testing.T) {
	c, hits, _ := fakeService(t, nil)
	bad := call(t)
	delete(bad.Fields, "incident_summary")
	if _, err := c.Do(context.Background(), bad); !errors.Is(err, ErrNotSent) {
		t.Errorf("invalid request: err = %v, want ErrNotSent", err)
	}
	over := call(t)
	over.MaxProviderRequests = 7
	if _, err := c.Do(context.Background(), over); !errors.Is(err, ErrNotSent) {
		t.Errorf("allowance 7: err = %v, want ErrNotSent", err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := c.Do(ctx, call(t)); !errors.Is(err, ErrNotSent) {
		t.Errorf("no time left: err = %v, want ErrNotSent", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("%d requests reached the service", hits.Load())
	}

	wrong, _, _ := fakeService(t, func(resp, _ map[string]any) { resp["role"] = "defense" })
	if _, err := wrong.Do(context.Background(), call(t)); err == nil || errors.Is(err, ErrNotSent) {
		t.Errorf("an answered call: err = %v; it was sent", err)
	}
}
