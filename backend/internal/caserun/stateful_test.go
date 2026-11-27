package caserun

import (
	"strings"
	"testing"
)

const baseInstallment = `package payment

import "errors"

// ErrInvalidInstallments is returned when the installment count cannot form a valid plan.
var ErrInvalidInstallments = errors.New("invalid installment count")

func CalculateInstallment(amount, installments int64) (installment, first int64, err error) {
	installment = amount / installments
	first = amount - installment*(installments-1)
	return installment, first, nil
}
`

func patched(t *testing.T, old, new string) string {
	t.Helper()
	if !strings.Contains(baseInstallment, old) {
		t.Fatalf("test bug: %q not in base", old)
	}
	return strings.Replace(baseInstallment, old, new, 1)
}

// Design §35.2 rule 4 (DEC-038): a candidate that adds or changes package-level state, sync
// values, init() or a goroutine runs restart per case; anything else may reuse a sandbox.
func TestStatefulPatchDetection(t *testing.T) {
	const body = "\tinstallment = amount / installments\n"
	fix := patched(t, body, "\tif installments <= 0 {\n\t\treturn 0, 0, ErrInvalidInstallments\n\t}\n"+body)
	cases := []struct {
		name     string
		path     string
		base     string
		patch    string
		stateful bool
	}{
		{"a real fix that keeps the existing var", "payment/installment.go", baseInstallment, fix, false},
		{"adds a package-level map", "payment/installment.go", baseInstallment, patched(t, "func Calc", "var seen = map[int64]bool{}\n\nfunc Calc"), true},
		{"changes an existing var", "payment/installment.go", baseInstallment, patched(t, `"invalid installment count"`, `"bad count"`), true},
		{"adds init()", "payment/installment.go", baseInstallment, patched(t, "func Calc", "func init() {}\n\nfunc Calc"), true},
		{"adds a go statement", "payment/installment.go", baseInstallment, patched(t, body, "\tgo func() {}()\n"+body), true},
		{"adds a sync value", "payment/installment.go", baseInstallment, patched(t, body, "\tvar mu sync.Mutex\n\tmu.Lock()\n"+body), true},
		{"does not parse", "payment/installment.go", baseInstallment, "package payment\nfunc {", true},
		{"a new file with a const only", "payment/limits.go", "", "package payment\n\nconst maxInstallments = 24\n", false},
		{"a new file with a var", "payment/limits.go", "", "package payment\n\nvar counter int\n", true},
		{"not Go", "payment/README.md", "a", "var x = 1", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base := map[string][]byte{}
			if c.base != "" {
				base[c.path] = []byte(c.base)
			}
			got, why := Stateful(base, map[string][]byte{c.path: []byte(c.patch)})
			if got != c.stateful {
				t.Fatalf("Stateful = %v (%s), want %v", got, why, c.stateful)
			}
			if got && why == "" {
				t.Error("a stateful verdict must say why, for the report")
			}
		})
	}
}
