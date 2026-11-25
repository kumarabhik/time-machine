package telemetry

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func payload(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

var red = PseudonymRedactor{Key: []byte("test-key")}

func TestRedact_PreservesTypesAndKeepsIDs(t *testing.T) {
	in := payload(t, `{"request":{"body":{
		"customer_id":"cus_p1","amount":1000,"installments":0,"paid":true,"note":null,
		"email":"Alice@Corp.com","card_number":"4111 1111 1111 1111","password":"hunter2"}}}`)
	out, altered := red.Redact(in)
	body := out["request"].(map[string]any)["body"].(map[string]any)

	if body["customer_id"] != "cus_p1" {
		t.Errorf("internal id must be kept for replay, got %v", body["customer_id"])
	}
	if body["amount"] != 1000.0 || body["installments"] != 0.0 || body["paid"] != true || body["note"] != nil {
		t.Errorf("numbers/bools/null must keep exact values: %v", body)
	}
	email, _ := body["email"].(string)
	if !strings.HasPrefix(email, "user_") || !strings.HasSuffix(email, "@example.test") {
		t.Errorf("email = %q", email)
	}
	card, _ := body["card_number"].(string)
	if len(card) != 16 || !strings.HasSuffix(card, "1111") || card == "4111111111111111" {
		t.Errorf("card = %q, want same length, same last 4, different number", card)
	}
	if body["password"] != "[REDACTED]" {
		t.Errorf("password = %v", body["password"])
	}
	want := []string{"/request/body/card_number", "/request/body/email", "/request/body/password"}
	if !reflect.DeepEqual(altered, want) {
		t.Errorf("altered = %v, want %v", altered, want)
	}
	// The input is not mutated.
	if in["request"].(map[string]any)["body"].(map[string]any)["email"] != "Alice@Corp.com" {
		t.Error("Redact mutated its input")
	}
}

// §33.13: the same real value maps to the same pseudonym, so equality and idempotency behave.
func TestRedact_ConsistentWithinScope_DifferentAcrossScopes(t *testing.T) {
	a, _ := red.Redact(payload(t, `{"email":"bob@x.io","contact":{"email":"BOB@x.io"},"other":"carol@x.io"}`))
	if a["email"] != a["contact"].(map[string]any)["email"] {
		t.Error("same email (case-insensitive) got different pseudonyms")
	}
	if a["email"] == a["other"] {
		t.Error("different emails collided")
	}
	b, _ := PseudonymRedactor{Key: []byte("other-project")}.Redact(payload(t, `{"email":"bob@x.io"}`))
	if a["email"] == b["email"] {
		t.Error("pseudonyms must differ across scopes (keys)")
	}
}

func TestRedact_EmailAndCardDetectedByValueAnywhere(t *testing.T) {
	out, altered := red.Redact(payload(t, `{"memo":"dave@example.org","ref":"4242424242424242","order":"1234567890123456","items":["eve@y.net"]}`))
	if out["memo"] == "dave@example.org" || out["ref"] == "4242424242424242" {
		t.Errorf("value-based detection failed: %v", out)
	}
	if out["order"] != "1234567890123456" {
		t.Error("a non-Luhn number is not a card and must be kept")
	}
	if out["items"].([]any)[0] == "eve@y.net" {
		t.Error("emails inside arrays must be redacted")
	}
	if len(altered) != 3 {
		t.Errorf("altered = %v", altered)
	}
}

func TestRedact_HeadersAndPointerEscaping(t *testing.T) {
	out, altered := red.Redact(payload(t, `{"request":{"headers":{"Authorization":"Bearer abc","X-Api-Key":"k","a/b":"x@y.zz"}}}`))
	h := out["request"].(map[string]any)["headers"].(map[string]any)
	if h["Authorization"] != "[REDACTED]" || h["X-Api-Key"] != "[REDACTED]" {
		t.Errorf("headers = %v", h)
	}
	keep, _ := red.Redact(payload(t, `{"Idempotency-Key":"k-123","x-auth-token":"t","client_secret":"s"}`))
	if keep["Idempotency-Key"] != "k-123" {
		t.Error("idempotency keys drive replay behavior and must be kept")
	}
	if keep["x-auth-token"] != "[REDACTED]" || keep["client_secret"] != "[REDACTED]" {
		t.Errorf("prefixed secrets not redacted: %v", keep)
	}
	found := false
	for _, p := range altered {
		if p == "/request/headers/a~1b" {
			found = true
		}
	}
	if !found {
		t.Errorf("JSON pointer escaping wrong: %v", altered)
	}
}
