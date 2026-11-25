package tmsdk

import (
	"runtime"
	"testing"
)

// F-1: the in-app file path must be the same with or without -trimpath, on any OS or checkout.
func TestModuleRelativeFile_IndependentOfBuildFlagsAndOS(t *testing.T) {
	const app = "paymentservice/"
	cases := []struct{ fn, file, want string }{
		{"paymentservice/payment.CalculateInstallment", "paymentservice/payment/installment.go", "payment/installment.go"},          // -trimpath
		{"paymentservice/payment.CalculateInstallment", "/src/payment-service-go/payment/installment.go", "payment/installment.go"}, // plain Linux build
		{"paymentservice/payment.CalculateInstallment", "C:/Users/dev/payment-service-go/payment/installment.go", "payment/installment.go"},
		{"paymentservice/payment.CalculateInstallment", `C:\Users\dev\payment-service-go\payment\installment.go`, "payment/installment.go"},
		{"paymentservice/payment.(*Service).Create.func1", "/tmp/x/payment/service.go", "payment/service.go"},
		{"paymentservice/internal/money.Split[...]", "/w/internal/money/split.go", "internal/money/split.go"},
		{"paymentservice.run", "/w/main.go", "main.go"}, // module root package
	}
	for _, c := range cases {
		if got := moduleRelativeFile(c.fn, c.file, app); got != c.want {
			t.Errorf("moduleRelativeFile(%q, %q) = %q, want %q", c.fn, c.file, got, c.want)
		}
	}
}

// Runtime function names escape dots in the last path element as %2e ("gopkg.in/yaml%2ev3.Unmarshal"),
// so splitting at the first dot after the last slash yields the exact package path.
func TestPackagePath(t *testing.T) {
	for fn, want := range map[string]string{
		"paymentservice/payment.(*Service).Create.func1": "paymentservice/payment",
		"paymentservice/payment.CalculateInstallment":    "paymentservice/payment",
		"main.run":                     "main",
		"github.com/a/b/c.(*T).M":      "github.com/a/b/c",
		"gopkg.in/yaml%2ev3.Unmarshal": "gopkg.in/yaml%2ev3",
		"nodots":                       "nodots",
	} {
		if got := packagePath(fn); got != want {
			t.Errorf("packagePath(%q) = %q, want %q", fn, got, want)
		}
	}
}

// Confirms the %2e escaping assumption against the real runtime, not just a string table.
func TestPackagePath_RealRuntimeName(t *testing.T) {
	pc, _, _, _ := runtime.Caller(0)
	fn := runtime.FuncForPC(pc).Name()
	if got := packagePath(fn); got != "timemachine/sdk" {
		t.Fatalf("packagePath(%q) = %q, want timemachine/sdk", fn, got)
	}
}
