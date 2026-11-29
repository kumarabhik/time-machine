package judge

// X08 (design F-10, §34.4 rule 7): the Judge selects a contract rule for a request with the JSON
// Schema validator; the demo app has its own parser. A disagreement on a JSON edge case would
// convict a correct patch. Both read tests/classifier/payments-create-inputs.json: this test checks
// the Judge's side (the rule it selects, and that the rule's error code is the one the app must
// answer); demo/payment-service-go/api/classifier_test.go checks the app's side.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"timemachine/backend/internal/inspector"
)

type classifierRow struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Body      string `json:"body"`
	Rule      string `json:"rule"`
	ErrorCode string `json:"error_code"`
}

func loadClassifierRows(t *testing.T) []classifierRow {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "classifier", "payments-create-inputs.json"))
	if err != nil {
		t.Fatalf("read shared table: %v", err)
	}
	var f struct {
		Cases []classifierRow `json:"cases"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("parse shared table: %v", err)
	}
	if len(f.Cases) < 20 {
		t.Fatalf("shared table has %d rows, want at least 20", len(f.Cases))
	}
	return f.Cases
}

func TestClassifier_JudgeSelectsTheRuleTheSharedTableNames(t *testing.T) {
	c := contractFile(t, "payments-create.yaml")
	byID := map[string]Rule{}
	for _, r := range c.Rules {
		byID[r.ID] = r
	}
	for _, row := range loadClassifierRows(t) {
		t.Run(row.ID+" "+row.Name, func(t *testing.T) {
			step := stepFrom(db(nil), nil, "s1", "/api/payments", row.Body, 422, "{}", nil)
			step.DB = nil // none of these rows needs fixture state
			got, err := newEvaluator(c).ruleFor(newReqCtx(c, step))
			if err != nil {
				t.Fatalf("ruleFor: %v", err)
			}
			if got.ID != row.Rule {
				t.Fatalf("Judge selects rule %q, the shared table says %q", got.ID, row.Rule)
			}
			if want := byID[row.Rule].Expect.ErrorCode; want != row.ErrorCode {
				t.Errorf("contract rule %q expects error code %q, the shared table says %q", row.Rule, want, row.ErrorCode)
			}
		})
	}
}

// A row that the table does not list must not slip through as a valid payment: any body that fails
// the input schema is a field rule, never valid_payment.
func TestClassifier_NoInvalidRowIsEverSelectedAsAValidPayment(t *testing.T) {
	c := contractFile(t, "payments-create.yaml")
	for _, row := range loadClassifierRows(t) {
		step := stepFrom(inspector.Snapshot{}, nil, "s1", "/api/payments", row.Body, 422, "{}", nil)
		step.DB = nil
		got, err := newEvaluator(c).ruleFor(newReqCtx(c, step))
		if err != nil {
			t.Fatalf("%s: ruleFor: %v", row.ID, err)
		}
		if got.ID == "valid_payment" {
			t.Errorf("%s (%s) was classified valid_payment", row.ID, row.Name)
		}
	}
}
