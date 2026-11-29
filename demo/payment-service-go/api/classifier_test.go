package api_test

// X08 (design F-10): the same request bodies the Judge classifies, run through the real HTTP stack.
// The Judge's side is backend/internal/judge/classifier_test.go. Both read
// tests/classifier/payments-create-inputs.json.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestClassifier_AppAnswersTheErrorCodeTheSharedTableNames(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "tests", "classifier", "payments-create-inputs.json"))
	if err != nil {
		t.Fatalf("read shared table: %v", err)
	}
	var f struct {
		Cases []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Body      string `json:"body"`
			ErrorCode string `json:"error_code"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("parse shared table: %v", err)
	}
	if len(f.Cases) < 20 {
		t.Fatalf("shared table has %d rows, want at least 20", len(f.Cases))
	}
	for _, row := range f.Cases {
		t.Run(row.ID+" "+row.Name, func(t *testing.T) {
			e := newEnv(t)
			before := e.snap()
			r := e.post("/api/payments", row.Body)
			if !slices.Contains([]int{400, 422}, r.status) {
				t.Errorf("status %d, want 400 or 422 (body %v)", r.status, r.body)
			}
			if r.errorCode() != row.ErrorCode {
				t.Errorf("app answers %q, the shared table says %q", r.errorCode(), row.ErrorCode)
			}
			e.assertNothingChanged(before)
			e.assertInvariants()
		})
	}
}
