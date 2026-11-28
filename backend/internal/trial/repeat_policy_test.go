package trial

// J10 (design §35.3, DEC-039): the stored certificate of an attempt whose cases ran states the
// repeat policy and the seed the case runner used for repeat 3 (§35.2 rule 3).

import (
	"encoding/json"
	"testing"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/patch"
)

// seededRunner is a case runner that reports the seed of repeat 3's order, as caserun.Runner does.
type seededRunner struct {
	*fakeRunner
	seeds map[string]uint64
}

func (r seededRunner) ShuffleSeed(investigationID string) uint64 { return r.seeds[investigationID] }

func storedRepeatPolicy(t *testing.T, fx *fixture, attempt string) map[string]any {
	t.Helper()
	doc := fx.scalar(`SELECT document FROM verdicts WHERE attempt_number = ` + attempt)
	validateVerdictDocument(t, []byte(doc))
	var m struct {
		Certificate map[string]json.RawMessage `json:"certificate"`
	}
	if err := json.Unmarshal([]byte(doc), &m); err != nil {
		t.Fatal(err)
	}
	raw, ok := m.Certificate["repeat_policy"]
	if !ok {
		return nil
	}
	var p map[string]any
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestVerify_TheCertificateStatesTheRepeatPolicyAndTheRunnersSeed(t *testing.T) {
	fx := newFixture(t)
	fx.cfg.Runner = seededRunner{fakeRunner: fx.runner, seeds: map[string]uint64{"inv_1": 18446744073709551615}}
	fx.build()
	fx.toVerify()
	fx.mustStage(StageVerify)

	p := storedRepeatPolicy(t, fx, "1")
	if p == nil {
		t.Fatal("the certificate has no repeat_policy")
	}
	if p["repeats"] != float64(3) || p["detects_failure_rate_at_least"] != 0.632 || p["confidence"] != 0.95 ||
		p["independence_assumed"] != true || p["case_order"] != "rotated per repeat" || p["statement"] != judge.RepeatStatement {
		t.Errorf("repeat_policy = %v", p)
	}
	if p["shuffle_seed"] != "18446744073709551615" {
		t.Errorf("shuffle_seed = %v, want the runner's seed as an exact decimal string", p["shuffle_seed"])
	}
}

func TestVerify_ARunnerThatReportsNoSeedGetsAPolicyWithoutOne(t *testing.T) {
	fx := newFixture(t)
	fx.toVerify()
	fx.mustStage(StageVerify)
	p := storedRepeatPolicy(t, fx, "1")
	if p == nil {
		t.Fatal("the certificate has no repeat_policy")
	}
	if _, ok := p["shuffle_seed"]; ok {
		t.Errorf("a seed the runner never reported is not invented: %v", p)
	}
}

func TestDefense_ARejectedPatchCertificateClaimsNoRepeatPolicy(t *testing.T) {
	fx := newFixture(t)
	fx.agents.Edits = func(int) []patch.Edit {
		return []patch.Edit{{Path: "svc/handler_test.go", Search: "package svc", Replace: "package svc // weakened"}}
	}
	fx.mustStage(StageDefense)
	if got := fx.scalar(`SELECT verdict FROM verdicts WHERE attempt_number = 1`); got != "GUILTY" {
		t.Fatalf("verdict = %q", got)
	}
	if p := storedRepeatPolicy(t, fx, "1"); p != nil {
		t.Errorf("nothing ran, so the certificate states no repeat policy: %v", p)
	}
	if n := len(fx.runner.Reqs); n != 0 {
		t.Errorf("%d runner calls", n)
	}
}
