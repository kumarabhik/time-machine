package replay

import (
	"strings"
	"testing"
)

// The demo case 1 signature (manifest example, design doc §9.1 / §33.4).
func case1() Signature {
	return Signature{
		CommitSHA:    "4f4f358406dea39b48cf50bb4fd7799c871a3ee4",
		OutcomeClass: OutcomeHTTP500Recovered,
		ErrorType:    "runtime.Error: integer divide by zero",
		AppFrames:    []string{"payment.CalculateInstallment", "payment.(*Service).Create.func1", "payment.(*Service).Create", "api.(*Handler).createPayment"},
		Location:     Location{File: "payment/installment.go", Line: 12},
		Operation:    "POST /api/payments",
		ObservableEffects: map[string]string{
			"accounts": "unchanged",
			"payments": "unchanged",
		},
	}
}

func TestMatch_IdenticalIsMatched(t *testing.T) {
	r := Match(case1(), case1())
	if r.Status != Matched || len(r.Differences) != 0 {
		t.Fatalf("got %+v", r)
	}
}

func TestMatch_EachFieldMustAgree(t *testing.T) {
	cases := map[string]func(*Signature){
		"different commit":        func(s *Signature) { s.CommitSHA = "251dd419db523f33535073c8cb3f78f9b9796d11" },
		"different operation":     func(s *Signature) { s.Operation = "POST /api/payments/{id}/refund" },
		"different outcome class": func(s *Signature) { s.OutcomeClass = OutcomeTransportFailure },
		// J18: same route and outcome but a different defect (nil pointer, not divide by zero).
		"different error type": func(s *Signature) {
			s.ErrorType = "runtime.Error: invalid memory address or nil pointer dereference"
		},
		"different frames": func(s *Signature) {
			s.AppFrames = []string{"payment.(*Service).Create.func1", "payment.(*Service).Create"}
		},
		"different location": func(s *Signature) { s.Location.Line = 60 },
		"different file":     func(s *Signature) { s.Location.File = "payment/service.go" },
		"effects differ":     func(s *Signature) { s.ObservableEffects["accounts"] = "debited" },
		"effect missing":     func(s *Signature) { delete(s.ObservableEffects, "payments") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			obs := case1()
			obs.AppFrames = append([]string(nil), obs.AppFrames...)
			obs.ObservableEffects = map[string]string{"accounts": "unchanged", "payments": "unchanged"}
			mutate(&obs)
			r := Match(case1(), obs)
			if r.Status != Mismatched || len(r.Differences) == 0 {
				t.Fatalf("got %+v, want MISMATCHED with differences", r)
			}
		})
	}
}

// §33.4: "If evidence cannot tell two failures apart, reproduction is AMBIGUOUS."
func TestMatch_MissingStackEvidenceIsAmbiguous(t *testing.T) {
	for name, strip := range map[string]func(*Signature){
		"no error type": func(s *Signature) { s.ErrorType = "" },
		"no frames":     func(s *Signature) { s.AppFrames = nil },
		"no location":   func(s *Signature) { s.Location = Location{} },
	} {
		t.Run("observed "+name, func(t *testing.T) {
			obs := case1()
			strip(&obs)
			if r := Match(case1(), obs); r.Status != Ambiguous {
				t.Fatalf("got %+v, want AMBIGUOUS", r)
			}
		})
		t.Run("expected "+name, func(t *testing.T) {
			exp := case1()
			strip(&exp)
			if r := Match(exp, case1()); r.Status != Ambiguous {
				t.Fatalf("got %+v, want AMBIGUOUS", r)
			}
		})
	}
	// A process crash with no recovered stack, same class on both sides: still AMBIGUOUS.
	crash := Signature{CommitSHA: "c", OutcomeClass: OutcomeProcessCrash, Operation: "POST /x"}
	if r := Match(crash, crash); r.Status != Ambiguous {
		t.Fatalf("stackless crash vs itself: %+v, want AMBIGUOUS", r)
	}
}

// A coarse mismatch is reported before ambiguity: different executions are not "maybe the same".
func TestMatch_CoarseMismatchWinsOverAmbiguity(t *testing.T) {
	obs := Signature{CommitSHA: case1().CommitSHA, OutcomeClass: OutcomeTimeout, Operation: case1().Operation}
	r := Match(case1(), obs)
	if r.Status != Mismatched || !strings.Contains(strings.Join(r.Differences, ";"), "outcome_class") {
		t.Fatalf("got %+v", r)
	}
}

func TestMatch_ExtraObservedEffectsAreIgnored(t *testing.T) {
	obs := case1()
	obs.ObservableEffects = map[string]string{"accounts": "unchanged", "payments": "unchanged", "refunds": "unchanged"}
	if r := Match(case1(), obs); r.Status != Matched {
		t.Fatalf("got %+v: only expected effects are compared", r)
	}
}
