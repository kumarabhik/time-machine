package api_test

// X05 (design §33.19, property invariants): "invalid input never creates a charge" and "ledger
// obeys the contract". Seeded generators, so a failure reproduces; each test also checks that its
// generator really produced a spread of outcomes, so it cannot pass by always sending the same thing.

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"sort"
	"testing"
)

const propertySeed = 20261128

var invalidValues = map[string][]any{
	"customer_id":     {"", "bob", 7, nil, true, []any{}, map[string]any{}},
	"amount":          {0, -1, -9223372036854775808, 9223372036854775807, "5", nil, 1.5, true, []any{}, map[string]any{}},
	"currency":        {"GBP", "", 5, nil, "EURO", true},
	"installments":    {0, -1, 25, 1.5, "2", nil, true, -9223372036854775808, 9223372036854775807, []any{}},
	"idempotency_key": {""},
}

func baseBody() map[string]any {
	return map[string]any{"customer_id": "cus_p1", "amount": 1000, "currency": "USD", "installments": 2}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// A request that is invalid by construction: one field replaced by a value the contract refuses,
// one required field removed, or the JSON cut short.
func invalidRequest(rng *rand.Rand) (string, string) {
	body := baseBody()
	fields := sortedKeys(invalidValues)
	switch rng.Intn(3) {
	case 0:
		field := fields[rng.Intn(len(fields))]
		pool := invalidValues[field]
		v := pool[rng.Intn(len(pool))]
		body[field] = v
		raw, _ := json.Marshal(body)
		return string(raw), fmt.Sprintf("%s=%v", field, v)
	case 1:
		required := []string{"customer_id", "amount", "currency", "installments"}
		field := required[rng.Intn(len(required))]
		delete(body, field)
		raw, _ := json.Marshal(body)
		return string(raw), "missing " + field
	default:
		raw, _ := json.Marshal(body)
		cut := 1 + rng.Intn(len(raw)-1)
		return string(raw[:cut]), fmt.Sprintf("cut at %d", cut)
	}
}

func TestProperty_InvalidInputNeverCreatesACharge(t *testing.T) {
	rng := rand.New(rand.NewSource(propertySeed))
	e := newEnv(t)
	codes := map[string]int{}
	for i := 0; i < 600; i++ {
		body, what := invalidRequest(rng)
		before := e.snap()
		r := e.post("/api/payments", body)
		if r.status < 400 || r.status >= 500 {
			t.Fatalf("request %d (%s) %s: status %d, want 4xx", i, what, body, r.status)
		}
		e.assertNothingChanged(before)
		if t.Failed() {
			t.Fatalf("request %d (%s) changed state: %s", i, what, body)
		}
		codes[r.errorCode()]++
	}
	e.assertInvariants()
	for _, want := range []string{"MALFORMED_JSON", "INVALID_CUSTOMER_ID", "INVALID_AMOUNT", "INVALID_CURRENCY", "INVALID_INSTALLMENTS"} {
		if codes[want] == 0 {
			t.Errorf("the generator never produced %s (codes seen: %v)", want, codes)
		}
	}
}

// The same property for refunds: a refund the contract refuses never moves money.
func TestProperty_InvalidRefundNeverCreditsAnyone(t *testing.T) {
	rng := rand.New(rand.NewSource(propertySeed + 1))
	e := newEnv(t)
	pid := e.pay(1000)
	bad := []string{`{`, `{}`, `{"amount":0}`, `{"amount":-3}`, `{"amount":"5"}`, `{"amount":null}`, `{"amount":1.5}`, `{"amount":1001}`, `[]`, `{"amount":9223372036854775807}`}
	paths := []string{"/api/payments/" + pid + "/refund", "/api/payments/pay_missing/refund"}
	for i := 0; i < 300; i++ {
		before := e.snap()
		r := e.post(paths[rng.Intn(len(paths))], bad[rng.Intn(len(bad))])
		if r.status < 400 || r.status >= 500 {
			t.Fatalf("refund %d: status %d, want 4xx", i, r.status)
		}
		e.assertNothingChanged(before)
	}
	e.assertInvariants()
}

// Random sequences of payments and refunds, valid and invalid: after every step the contract's
// invariants hold (ledger balanced, no negative balance, plan sums to the amount, refunds never
// exceed the payment).
func TestProperty_RandomOperationsKeepTheLedgerBalanced(t *testing.T) {
	rng := rand.New(rand.NewSource(propertySeed + 2))
	statuses := map[int]int{}
	for run := 0; run < 25; run++ {
		e := newEnv(t)
		type paidRec struct {
			id     string
			amount int
		}
		var paid []paidRec
		for step := 0; step < 40; step++ {
			switch rng.Intn(3) {
			case 0:
				amount := 1 + rng.Intn(60_000)
				inst := 1 + rng.Intn(6)
				r := e.post("/api/payments", fmt.Sprintf(`{"customer_id":"cus_p%d","amount":%d,"currency":"USD","installments":%d}`, 1+rng.Intn(2), amount, inst))
				statuses[r.status]++
				if id, ok := r.body["payment_id"].(string); ok && r.status == http.StatusCreated {
					paid = append(paid, paidRec{id: id, amount: amount})
				}
			case 1:
				if len(paid) == 0 {
					continue
				}
				p := paid[rng.Intn(len(paid))]
				amount := p.amount // a full refund; repeating it is the duplicate refund (409)
				if rng.Intn(3) == 0 {
					amount = 1 + rng.Intn(p.amount+p.amount/2) // partial, or above the payment
				}
				r := e.post("/api/payments/"+p.id+"/refund", fmt.Sprintf(`{"amount":%d}`, amount))
				statuses[r.status]++
			default:
				body, _ := invalidRequest(rng)
				r := e.post("/api/payments", body)
				statuses[r.status]++
			}
			e.assertInvariants()
			if t.Failed() {
				t.Fatalf("run %d step %d broke an invariant", run, step)
			}
		}
	}
	for _, want := range []int{http.StatusCreated, http.StatusConflict} {
		if statuses[want] == 0 {
			t.Errorf("the generator never produced status %d (seen: %v)", want, statuses)
		}
	}
	if !hasClientError(statuses) {
		t.Errorf("the generator never produced a 4xx other than 409 (seen: %v)", statuses)
	}
}

func hasClientError(statuses map[int]int) bool {
	for s := range statuses {
		if s >= 400 && s < 500 && s != http.StatusConflict {
			return true
		}
	}
	return false
}
