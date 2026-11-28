package trial

// Edge-case audit L2 (design assumption A-5, RQ-3): a candidate that does not compile is judged
// GUILTY, with the compiler's message as feedback for the next attempt. It is never retried as
// an infrastructure error and never ends the investigation FAILED.

import (
	"fmt"
	"strings"
	"testing"

	"timemachine/backend/internal/sandbox"
)

func TestVerify_ACandidateThatDoesNotCompileIsGuiltyAndTheDefenseIsTold(t *testing.T) {
	fx := newFixture(t)
	fx.toVerify()
	fx.runner.Err = fmt.Errorf("caserun: repeat 1 slot 1: %w", &sandbox.BuildError{Output: "svc/handler.go:7:9: undefined: nope"})
	if h, c := fx.stage(StageVerify); h != nil || c != nil {
		t.Fatalf("handler %v, commit %v: a compile error is a verdict, not a retried infrastructure error", h, c)
	}
	if got := fx.verdictList(); got != "1:GUILTY" {
		t.Fatalf("verdicts = %s, want 1:GUILTY", got)
	}
	checks := fx.scalar(`SELECT checks_json->'business_contract'->>'detail' FROM verdicts WHERE attempt_number = 1`)
	if !strings.Contains(checks, "does not compile") || !strings.Contains(checks, "undefined: nope") {
		t.Errorf("business_contract detail = %q", checks)
	}
	feedback := fx.scalar(`SELECT document->>'feedback_for_defense' FROM verdicts WHERE attempt_number = 1`)
	if !strings.Contains(feedback, "build failed") || !strings.Contains(feedback, "undefined: nope") {
		t.Errorf("feedback = %s", feedback)
	}
	if fx.status() != "GENERATING_PATCH" {
		t.Errorf("status = %s: with attempts left the Defense gets another try", fx.status())
	}
	if got := fx.scalar(`SELECT count(*) FROM test_executions`); got != "0" {
		t.Errorf("%s executions stored: nothing ran", got)
	}
	validateVerdictDocument(t, []byte(fx.scalar(`SELECT document FROM verdicts WHERE attempt_number = 1`)))
}
