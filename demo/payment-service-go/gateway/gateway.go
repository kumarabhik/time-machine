// Package gateway talks to the external payment gateway. In replays the gateway is a strict
// mock that records every call (design doc §33.12).
package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
)

// Gateway charges and refunds through the external provider.
type Gateway interface {
	Charge(ctx context.Context, paymentID, customerID string, amount int64, currency string) error
	Refund(ctx context.Context, refundID, paymentID string, amount int64) error
}

// HTTP calls the gateway over HTTP: POST {BaseURL}/v1/charges and /v1/refunds.
type HTTP struct {
	BaseURL string
	Client  *http.Client
}

// Charge requests a charge.
func (g *HTTP) Charge(ctx context.Context, paymentID, customerID string, amount int64, currency string) error {
	return g.post(ctx, "/v1/charges", map[string]any{
		"payment_id": paymentID, "customer_id": customerID, "amount": amount, "currency": currency,
	})
}

// Refund requests a refund.
func (g *HTTP) Refund(ctx context.Context, refundID, paymentID string, amount int64) error {
	return g.post(ctx, "/v1/refunds", map[string]any{
		"refund_id": refundID, "payment_id": paymentID, "amount": amount,
	})
}

func (g *HTTP) post(ctx context.Context, path string, body map[string]any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.BaseURL+path, bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	client := g.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("gateway %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("gateway %s: HTTP %d", path, resp.StatusCode)
	}
	return nil
}

// Call is one recorded gateway call.
type Call struct {
	Op     string // "charge" | "refund"
	ID     string
	Amount int64
}

// Fake records calls and can be told to fail. For tests.
type Fake struct {
	mu    sync.Mutex
	Calls []Call
	Err   error
}

// Charge records a charge.
func (f *Fake) Charge(_ context.Context, paymentID, _ string, amount int64, _ string) error {
	return f.record(Call{Op: "charge", ID: paymentID, Amount: amount})
}

// Refund records a refund.
func (f *Fake) Refund(_ context.Context, refundID, _ string, amount int64) error {
	return f.record(Call{Op: "refund", ID: refundID, Amount: amount})
}

func (f *Fake) record(c Call) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return f.Err
	}
	f.Calls = append(f.Calls, c)
	return nil
}

// Count returns how many calls of op were recorded.
func (f *Fake) Count(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.Calls {
		if c.Op == op {
			n++
		}
	}
	return n
}
