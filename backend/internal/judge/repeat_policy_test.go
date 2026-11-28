package judge

// J10 (design §35.3, DEC-039): the certificate states what the repeats can detect, and the verdict
// details carry the same sentence. Repeat 3's case-order seed (§35.2 rule 3) is recorded too.

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestRepeatPolicy_TheRateIsTheSmallestThatThreeRepeatsDetectAt95Percent(t *testing.T) {
	p := RepeatPolicyOf(nil)
	if p.Repeats != RepeatsPerCase || p.Confidence != 0.95 || !p.IndependenceAssumed || p.CaseOrder != "rotated per repeat" {
		t.Errorf("policy = %+v", p)
	}
	detects := func(rate float64) float64 { return 1 - math.Pow(1-rate, float64(p.Repeats)) }
	if got := detects(p.DetectsFailureRateAtLeast); got < p.Confidence {
		t.Errorf("a failure rate of %v is detected with probability %v, below %v: the stated rate is too low", p.DetectsFailureRateAtLeast, got, p.Confidence)
	}
	if got := detects(p.DetectsFailureRateAtLeast - 0.001); got >= p.Confidence {
		t.Errorf("%v already reaches %v: the stated rate is not the smallest at 3 decimals", p.DetectsFailureRateAtLeast-0.001, got)
	}
	if p.DetectsFailureRateAtLeast != 0.632 {
		t.Errorf("rate = %v, want 0.632 (1 - 0.05^(1/3) = 0.6316, rounded up)", p.DetectsFailureRateAtLeast)
	}
	const want = "3 repeats detect a failure that happens in at least 63.2% of runs, at 95% confidence. Rarer flakes can be missed."
	if p.Statement != want || RepeatStatement != want {
		t.Errorf("statement = %q", p.Statement)
	}
}

func TestRepeatPolicy_TheSeedIsAnExactDecimalString(t *testing.T) {
	seed := uint64(math.MaxUint64)
	p := RepeatPolicyOf(&seed)
	if p.ShuffleSeed != "18446744073709551615" {
		t.Errorf("shuffle_seed = %q", p.ShuffleSeed)
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"shuffle_seed":"18446744073709551615"`) {
		t.Errorf("the seed must be a JSON string, never a lossy number: %s", b)
	}
	b, err = json.Marshal(RepeatPolicyOf(nil))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "shuffle_seed") {
		t.Errorf("an unknown seed is left out, never invented: %s", b)
	}
}

func TestCertificate_CarriesTheRepeatPolicyOnlyWhenCasesRan(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), nil)
	seed := uint64(42)
	p := RepeatPolicyOf(&seed)
	c := CertificateOf(r.Verdict, "payment-service", "POST /api/payments", &p)
	validCertificate(t, c)
	if c.RepeatPolicy == nil || c.RepeatPolicy.ShuffleSeed != "42" {
		t.Errorf("repeat_policy = %+v", c.RepeatPolicy)
	}

	none := CertificateOf(r.Verdict, "payment-service", "POST /api/payments", nil)
	validCertificate(t, none)
	b, err := json.Marshal(none)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "repeat_policy") {
		t.Errorf("a certificate of an attempt where nothing ran claims no repeat policy: %s", b)
	}
}

func TestVerdictDetails_ThePassingRepeatCheckStatesWhatItCannotDetect(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), nil)
	c := r.Verdict.Checks[DeterministicRepeats]
	if c.State != Pass || !strings.Contains(c.Detail, RepeatStatement) {
		t.Errorf("deterministic_repeats = %s %q, want PASS with the §35.3 sentence", c.State, c.Detail)
	}
	missing := evaluateWorld(t, createWorld(t, 422), func(in *Input) { in.Runs = nil }).Verdict.Checks[DeterministicRepeats]
	if missing.State != Missing || strings.Contains(missing.Detail, RepeatStatement) {
		t.Errorf("with no runs the check is MISSING and claims nothing about detection: %s %q", missing.State, missing.Detail)
	}
}
