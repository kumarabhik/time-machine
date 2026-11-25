package incident

import (
	"strings"
	"testing"
)

func base() FingerprintInput {
	return FingerprintInput{
		ProjectID: "prj_demo", ServiceID: "svc_payment-service", Environment: "production",
		ErrorType:     "runtime.Error: integer divide by zero",
		Functions:     []string{"payment.CalculateInstallment", "payment.(*Service).Create.func1", "api.(*Handler).createPayment"},
		RouteTemplate: "/api/payments",
	}
}

func TestFingerprint_StableAndVersioned(t *testing.T) {
	a, b := Fingerprint(base()), Fingerprint(base())
	if a != b || !strings.HasPrefix(a, "fp1:") || len(a) != 4+64 {
		t.Fatalf("fingerprint %q / %q", a, b)
	}
}

func TestFingerprint_IgnoresVolatileDetails(t *testing.T) {
	ref := Fingerprint(base())

	closure := base()
	closure.Functions[1] = "payment.(*Service).Create.func3" // closure renumbered by an unrelated edit
	if Fingerprint(closure) != ref {
		t.Error("closure numbering changed the fingerprint")
	}

	in := base()
	in.ErrorType = "runtime.Error: index out of range [5] with length 3"
	other := base()
	other.ErrorType = "runtime.Error: index out of range [9] with length 12"
	if Fingerprint(in) != Fingerprint(other) {
		t.Error("numbers inside the error message changed the fingerprint")
	}

	addr := base()
	addr.ErrorType = "panic at 0xc000123456"
	addr2 := base()
	addr2.ErrorType = "panic at 0xc000999999"
	if Fingerprint(addr) != Fingerprint(addr2) {
		t.Error("pointer address changed the fingerprint")
	}

	generic := base()
	generic.Functions[0] = "payment.Sum[int]"
	generic2 := base()
	generic2.Functions[0] = "payment.Sum[int64]"
	if Fingerprint(generic) != Fingerprint(generic2) {
		t.Error("generic type arguments changed the fingerprint")
	}
}

// S05: the same error in staging and production are separate incidents.
func TestFingerprint_SeparatesWhatMustBeSeparate(t *testing.T) {
	ref := Fingerprint(base())
	mutations := map[string]func(*FingerprintInput){
		"environment": func(f *FingerprintInput) { f.Environment = "staging" },
		"service":     func(f *FingerprintInput) { f.ServiceID = "svc_other" },
		"project":     func(f *FingerprintInput) { f.ProjectID = "prj_other" },
		"error type": func(f *FingerprintInput) {
			f.ErrorType = "runtime.Error: invalid memory address or nil pointer dereference"
		},
		"top frame": func(f *FingerprintInput) { f.Functions[0] = "payment.Validate" },
		"route":     func(f *FingerprintInput) { f.RouteTemplate = "/api/payments/{id}/refund" },
	}
	for name, mutate := range mutations {
		in := base()
		in.Functions = append([]string(nil), in.Functions...)
		mutate(&in)
		if Fingerprint(in) == ref {
			t.Errorf("changing %s did not change the fingerprint", name)
		}
	}
}

// Canonical encoding: shifting characters between adjacent fields must not collide.
func TestFingerprint_NoConcatenationCollisions(t *testing.T) {
	a := base()
	a.ServiceID, a.Environment = "svc_ab", "c"
	b := base()
	b.ServiceID, b.Environment = "svc_a", "bc"
	if Fingerprint(a) == Fingerprint(b) {
		t.Fatal("adjacent fields collide")
	}
}

func TestFingerprint_DeepStacksAreBounded(t *testing.T) {
	deep := base()
	for range 50 {
		deep.Functions = append(deep.Functions, "runtimeish.helper")
	}
	deeper := base()
	deeper.Functions = append(deeper.Functions, deep.Functions[3:]...)
	deeper.Functions = append(deeper.Functions, "more.frames")
	if Fingerprint(deep) != Fingerprint(deeper) {
		t.Error("frames beyond the bound changed the fingerprint")
	}
}
