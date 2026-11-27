package trial

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
)

// repoFile reads a file of the repository; the paths are built from separate elements and only
// ever read.
func repoFile(t testing.TB, elems ...string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(append([]string{"..", "..", ".."}, elems...)...))
	if err != nil {
		t.Fatalf("read %v: %v", elems, err)
	}
	return b
}

func newValidator(t testing.TB) *Validator {
	t.Helper()
	v, err := NewValidator(repoFile(t, "contracts", "agent-io.schema.json"), repoFile(t, "contracts", "case-suite.schema.json"))
	if err != nil {
		t.Fatalf("NewValidator: %v", err)
	}
	return v
}

func contractOf(t testing.TB, name string) *judge.Contract {
	t.Helper()
	c, err := judge.ParseContract(repoFile(t, "contracts", "business", name))
	if err != nil {
		t.Fatalf("contract %s: %v", name, err)
	}
	return c
}

// captured is the failing request of the demo incident: installments 0.
var captured = manifest.HTTPRequest{
	Method: "POST", Path: "/api/payments",
	Body: json.RawMessage(`{"customer_id":"cus_a","amount":1000,"currency":"USD","installments":0}`),
}

type obj = map[string]any

func js(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func payment(cus string, amount int, cur string, inst any) obj {
	return obj{"customer_id": cus, "amount": amount, "currency": cur, "installments": inst}
}

// pcase builds a Prosecutor case (agent-io ProsecutorCase) for the create route.
func pcase(id, rule string, body any, expect obj) obj {
	return obj{
		"case_id": id, "intent": "intent of " + id, "contract_rule": rule, "varies_from_capture": true,
		"steps":  []any{obj{"request": obj{"method": "POST", "path": "/api/payments", "body": body}}},
		"expect": expect,
	}
}

func expectOf(status []int, code string, rows obj, calls int, fields ...string) obj {
	e := obj{"allowed_status": status, "no_panic": true, "row_effects": rows, "outbound_calls": calls}
	if code != "" {
		e["error_code"] = code
	}
	if len(fields) > 0 {
		e["required_fields"] = fields
	}
	return e
}

var (
	rowsCreated   = obj{"accounts": "per_contract", "payments": "insert_one", "ledger_entries": "per_contract"}
	rowsUntouched = obj{"accounts": "unchanged", "payments": "no_insert"}
)

func validCase(id string, amount, inst int) obj {
	return pcase(id, "valid_payment", payment("cus_a", amount, "USD", inst), expectOf([]int{201}, "", rowsCreated, 1, "payment_id"))
}

func invalidInstallments(id string, inst any) obj {
	return pcase(id, "invalid_installments", payment("cus_a", 1000, "USD", inst), expectOf([]int{400, 422}, "INVALID_INSTALLMENTS", rowsUntouched, 0))
}

func invalidAmount(id string, amount int) obj {
	return pcase(id, "invalid_amount", payment("cus_a", amount, "USD", 2), expectOf([]int{400, 422}, "INVALID_AMOUNT", rowsUntouched, 0))
}

func malformed(id string) obj {
	c := pcase(id, "malformed_json", nil, expectOf([]int{400}, "MALFORMED_JSON", rowsUntouched, 0))
	c["steps"] = []any{obj{"request": obj{"method": "POST", "path": "/api/payments", "raw_body": "{bad"}}}
	return c
}

// goodSet is three cases on each branch, all different from the captured request.
func goodSet() []obj {
	return []obj{
		validCase("P1", 5000, 3), validCase("P2", 9000, 3), validCase("P3", 100, 1),
		invalidInstallments("P4", -1), invalidAmount("P5", 0), malformed("P6"),
	}
}

func raws(cases ...obj) []json.RawMessage {
	out := make([]json.RawMessage, len(cases))
	for i, c := range cases {
		out[i] = js(c)
	}
	return out
}

// clone makes a deep copy through JSON, so a test can change one case without touching a shared one.
func clone(c obj) obj {
	var out obj
	if err := json.Unmarshal(js(c), &out); err != nil {
		panic(err)
	}
	return out
}

func expectMap(c obj) obj   { return c["expect"].(obj) }
func lastStep(c obj) obj    { s := c["steps"].([]any); return s[len(s)-1].(obj) }
func lastRequest(c obj) obj { return lastStep(c)["request"].(obj) }
