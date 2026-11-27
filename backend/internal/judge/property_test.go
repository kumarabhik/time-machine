package judge

// Property tests with a fixed seed (design §32.10, §22.4, spec task 1.6). Each property starts
// from a positive control: the untouched world is PROVEN. Without it, a property over a stub that
// returns nothing would pass vacuously.

import (
	"math/rand"
	"testing"
	"testing/quick"
)

func quickConfig(seed int64) *quick.Config {
	return &quick.Config{MaxCount: 150, Rand: rand.New(rand.NewSource(seed))}
}

// knockouts each remove one piece of trusted evidence from an otherwise passing input.
var knockouts = []struct {
	name string
	f    func(in *Input, pick int)
}{
	{"drop every run of one case", func(in *Input, pick int) {
		id := in.Cases[pick%len(in.Cases)].CaseID
		var kept []Run
		for _, r := range in.Runs {
			if r.CaseID != id {
				kept = append(kept, r)
			}
		}
		in.Runs = kept
	}},
	{"drop one repeat", func(in *Input, pick int) {
		in.Runs = append(in.Runs[:pick%len(in.Runs)], in.Runs[pick%len(in.Runs)+1:]...)
	}},
	{"no DB observation", func(in *Input, pick int) { last(&in.Runs[pick%len(in.Runs)].Outcome).DB = nil }},
	{"no mock recording", func(in *Input, pick int) { last(&in.Runs[pick%len(in.Runs)].Outcome).Mocks = nil }},
	{"no host samples", func(in *Input, pick int) { in.Runs[pick%len(in.Runs)].Outcome.Host.Samples = 0 }},
	{"incomplete scenario", func(in *Input, pick int) { in.Runs[pick%len(in.Runs)].Outcome.Incomplete = "x" }},
	{"no step ran", func(in *Input, pick int) { in.Runs[pick%len(in.Runs)].Outcome.Steps = nil }},
	{"no contract", func(in *Input, _ int) { in.Contract = nil }},
	{"contract pin", func(in *Input, _ int) { in.Pins.Contract = false }},
	{"protected pin", func(in *Input, _ int) { in.Pins.Protected = false }},
	{"holdout pin", func(in *Input, _ int) { in.Pins.Holdout = false }},
	{"fixture pin", func(in *Input, _ int) { in.Pins.Fixture = false }},
	{"baseline not matched", func(in *Input, pick int) {
		in.Reproduction = []string{"MISMATCHED", "AMBIGUOUS", "NOT_ATTEMPTED", ""}[pick%4]
	}},
	{"context", func(in *Input, pick int) { in.Fidelity = []string{"FORENSIC", "APPROXIMATE", ""}[pick%3] }},
	{"no adequate cases", func(in *Input, _ int) { in.Adequacy = Adequacy{} }},
	{"no runs at all", func(in *Input, _ int) { in.Runs = nil }},
}

// Missing evidence never yields PROVEN (and never MITIGATED, which also needs every check).
func TestProperty_MissingEvidenceNeverYieldsProvenOrMitigated(t *testing.T) {
	wantVerdict(t, evaluateWorld(t, createWorld(t, 422), nil), Proven) // positive control
	w := createWorld(t, 422)
	prop := func(k, pick uint8) bool {
		in := w.input()
		knockouts[int(k)%len(knockouts)].f(&in, int(pick))
		v := verdictOf(Evaluate(in))
		return v != "" && v != Proven && v != Mitigated
	}
	if err := quick.Check(prop, quickConfig(1)); err != nil {
		t.Error(err)
	}
}

// A human decision never changes a verdict or a check.
func TestProperty_HumanDecisionNeverChangesTheVerdict(t *testing.T) {
	wantVerdict(t, evaluateWorld(t, createWorld(t, 422), nil), Proven) // positive control
	w := createWorld(t, 422)
	decisions := []string{"PENDING", "ACCEPTED", "REJECTED", ""}
	prop := func(k, pick, d uint8) bool {
		in := w.input()
		if k%2 == 0 { // half the time start from a defective input
			knockouts[int(k/2)%len(knockouts)].f(&in, int(pick))
		}
		a := Evaluate(in)
		in.HumanDecision = decisions[int(d)%len(decisions)]
		b := Evaluate(in)
		return verdictOf(a) != "" && verdictOf(a) == verdictOf(b) && checksEqual(a, b)
	}
	if err := quick.Check(prop, quickConfig(2)); err != nil {
		t.Error(err)
	}
}

// An unknown check state never passes, and only the exact string PASS does.
func TestProperty_UnknownCheckStateNeverPasses(t *testing.T) {
	if Pass.Effective() != Pass || CheckState("").Effective() != Missing { // control
		t.Fatal("known states must keep their meaning and the zero value must be MISSING")
	}
	prop := func(s string) bool {
		got := CheckState(s).Effective()
		if s == "PASS" {
			return got == Pass
		}
		return got != Pass
	}
	if err := quick.Check(prop, quickConfig(3)); err != nil {
		t.Error(err)
	}
	required := PolicyFor(true, "p", "1").RequiredChecks
	guard := func(s string, which uint8) bool {
		if s == "PASS" || len(required) == 0 {
			return true
		}
		checks := map[CheckName]Check{}
		for _, name := range required {
			checks[name] = Check{State: Pass}
		}
		checks[required[int(which)%len(required)]] = Check{State: CheckState(s)}
		return !CanProve(checks, required)
	}
	if len(required) == 0 {
		t.Fatal("the full policy has no required checks")
	}
	if err := quick.Check(guard, quickConfig(4)); err != nil {
		t.Error(err)
	}
}

// The same input always gives the same result.
func TestProperty_SameInputSameVerdict(t *testing.T) {
	wantVerdict(t, evaluateWorld(t, createWorld(t, 422), nil), Proven) // positive control
	w := createWorld(t, 422)
	prop := func(k, pick uint8) bool {
		in := w.input()
		knockouts[int(k)%len(knockouts)].f(&in, int(pick))
		a, b := Evaluate(in), Evaluate(in)
		return verdictOf(a) != "" && verdictOf(a) == verdictOf(b) && checksEqual(a, b) && len(a.Cases) == len(b.Cases)
	}
	if err := quick.Check(prop, quickConfig(5)); err != nil {
		t.Error(err)
	}
}
