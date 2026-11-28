package export

// L01 (design §24.3, §28.7): the incident becomes a portable Go regression test. It sends the
// captured (redacted) scenario to a running service and expects what the contract rule the Judge
// held it to expects. It must fail on the known bad revision and pass on the validated fix.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
)

// hostile is untrusted captured data: quotes, a backtick, a newline and Go code. It must reach
// the service byte for byte and never become code (§33.14).
const hostile = "x\"`\n}; os.Exit(0) //"

func zeroInstallments() Input {
	body, _ := json.Marshal(map[string]any{"customer_id": "cus_p1", "amount": 1000, "currency": "USD", "installments": 0, "note": hostile})
	return Input{
		InvestigationID: "inv_3aedb100ce35ab2d", Service: "payment-service", Route: "POST /api/payments",
		Steps: []manifest.Step{{StepID: "request", Request: manifest.HTTPRequest{
			Method: "POST", Path: "/api/payments", Headers: map[string]string{"Content-Type": "application/json"}, Body: body,
		}}},
		Rule: judge.Rule{ID: "invalid_installments", Expect: judge.RuleExpect{
			AllowedStatus: []int{400, 422}, ErrorCode: "INVALID_INSTALLMENTS",
			RowEffects:    map[string]judge.RowEffect{"payments": {Unchanged: true}},
			OutboundCalls: map[string]int{"payment_gateway.charge": 0},
		}},
		ContractVersion: 1, ContractHash: "sha256:" + strings.Repeat("c", 64),
		FixtureRef: "demo/fixtures/payment-pre-state-v1.sql", FixtureDigest: "sha256:" + strings.Repeat("f", 64),
		Env:      map[string]string{"FROZEN_TIME": "2026-11-24T11:20:00Z", "RNG_SEED": "42"},
		Mocks:    []string{"payment_gateway"},
		Baseline: "commit f7f87e9402521c19d7f340bf946f9e32b740cef5 answered HTTP_500_RECOVERED (baseline MATCHED)",
		Fix:      "attempt 2, patch sha256:" + strings.Repeat("a", 64) + ", verdict UNPROVEN; the original scenario passed 3 of 3 repeats",
	}
}

func TestGo_TheBundleHoldsTheTestTheRequestsAndTheAssumptions(t *testing.T) {
	b, err := Go(zeroInstallments())
	if err != nil {
		t.Fatal(err)
	}
	if b.Format != "go" || len(b.Files) != 3 {
		t.Fatalf("bundle = %s with %d files", b.Format, len(b.Files))
	}
	paths := map[string]string{}
	for _, f := range b.Files {
		paths[f.Path] = f.Content
	}
	for _, p := range []string{"regression/payment_service_inv_3aedb100ce35ab2d_test.go", "regression/testdata/inv_3aedb100ce35ab2d.scenario.json", "regression/README.md"} {
		if _, ok := paths[p]; !ok {
			t.Errorf("bundle lacks %s (has %v)", p, keys(paths))
		}
	}
	all := strings.Join(b.Assumptions, "\n")
	for _, want := range []string{"demo/fixtures/payment-pre-state-v1.sql", "sha256:ffff", "FROZEN_TIME=2026-11-24T11:20:00Z", "RNG_SEED=42",
		"payment_gateway", "invalid_installments", "not asserted", "HTTP_500_RECOVERED", "verdict UNPROVEN"} {
		if !strings.Contains(all, want) {
			t.Errorf("assumptions do not state %q:\n%s", want, all)
		}
	}
	if !strings.Contains(paths["regression/README.md"], "TM_REGRESSION_BASE_URL") {
		t.Error("the README does not say how to run it")
	}
}

func TestGo_TheSameInvestigationGivesTheSameBundle(t *testing.T) {
	a, err := Go(zeroInstallments())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Go(zeroInstallments())
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if !bytes.Equal(ja, jb) {
		t.Error("two exports of one investigation differ")
	}
}

func TestGo_RefusesWhatItCannotStateHonestly(t *testing.T) {
	for name, mut := range map[string]func(*Input){
		"no steps":                 func(in *Input) { in.Steps = nil },
		"no rule":                  func(in *Input) { in.Rule = judge.Rule{} },
		"a rule with no status":    func(in *Input) { in.Rule.Expect.AllowedStatus = nil },
		"a status outside HTTP":    func(in *Input) { in.Rule.Expect.AllowedStatus = []int{422, 99} },
		"a status above HTTP":      func(in *Input) { in.Rule.Expect.AllowedStatus = []int{422, 600} },
		"a relative path":          func(in *Input) { in.Steps[0].Request.Path = "api/payments" },
		"no service":               func(in *Input) { in.Service = "" },
		"a body that is not JSON":  func(in *Input) { in.Steps[0].Request.Body = []byte("{") },
		"no investigation":         func(in *Input) { in.InvestigationID = "" },
		"a method that is not one": func(in *Input) { in.Steps[0].Request.Method = "GET /x" },
	} {
		t.Run(name, func(t *testing.T) {
			in := zeroInstallments()
			mut(&in)
			if _, err := Go(in); err == nil {
				t.Error("exported")
			}
		})
	}
}

// writeModule writes the bundle into a fresh Go module and returns its directory.
func writeModule(t *testing.T, b Bundle) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range b.Files {
		p := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f.Content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.test/svc\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func goTest(t *testing.T, dir, baseURL string) (string, error) {
	t.Helper()
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "test", "-count=1", "-v", "./regression/")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TM_REGRESSION_BASE_URL="+baseURL, "GOFLAGS=-mod=mod", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestGo_TheGeneratedTestFailsOnTheBadRevisionAndPassesOnTheFix(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go tool")
	}
	in := zeroInstallments()
	b, err := Go(in)
	if err != nil {
		t.Fatal(err)
	}
	dir := writeModule(t, b)
	vet := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "vet", "./regression/")
	vet.Dir = dir
	vet.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOTOOLCHAIN=local", "GOWORK=off")
	if out, err := vet.CombinedOutput(); err != nil {
		t.Errorf("go vet on the generated test: %v\n%s", err, out)
	}
	fmtCheck := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "gofmt"), "-l", "regression")
	fmtCheck.Dir = dir
	if out, err := fmtCheck.CombinedOutput(); err != nil || len(bytes.TrimSpace(out)) > 0 {
		t.Errorf("the generated test is not gofmt-clean: %v %s", err, out)
	}
	service := func(status int, body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || r.URL.Path != "/api/payments" || !bytes.Equal(got, in.Steps[0].Request.Body) || r.Header.Get("Content-Type") != "application/json" {
				t.Errorf("the service got %s %s %q", r.Method, r.URL.Path, got)
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}))
	}
	bad := service(500, `{"error":{"code":"INTERNAL"}}`)
	defer bad.Close()
	if out, err := goTest(t, dir, bad.URL); err == nil {
		t.Errorf("the regression test passed on the bad revision:\n%s", out)
	}
	wrongCode := service(422, `{"error":{"code":"INVALID_AMOUNT"}}`)
	defer wrongCode.Close()
	if out, err := goTest(t, dir, wrongCode.URL); err == nil {
		t.Errorf("the regression test accepted the wrong error code:\n%s", out)
	}
	good := service(422, `{"error":{"code":"INVALID_INSTALLMENTS","message":"installments must be at least 1"}}`)
	defer good.Close()
	if out, err := goTest(t, dir, good.URL); err != nil {
		t.Errorf("the regression test failed on the fix: %v\n%s", err, out)
	}
	if out, err := goTest(t, dir, ""); err != nil || !strings.Contains(out, "SKIP") {
		t.Errorf("without a base URL the test must skip, not fail: %v\n%s", err, out)
	}
}

func TestGo_AMultiStepScenarioCarriesSavedValuesForward(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go tool")
	}
	in := zeroInstallments()
	in.Steps = []manifest.Step{
		{StepID: "create", Request: manifest.HTTPRequest{Method: "POST", Path: "/api/payments", Body: []byte(`{"amount":3000}`)}, Save: map[string]string{"pay": "/id"}},
		{StepID: "refund", Request: manifest.HTTPRequest{Method: "POST", Path: "/api/payments/${pay}/refund", Query: map[string]string{"b": "2", "a": "1"}, Body: []byte(`{"payment":"${pay}"}`)}},
	}
	in.Rule = judge.Rule{ID: "already_fully_refunded", Expect: judge.RuleExpect{AllowedStatus: []int{409}, ErrorCode: "ALREADY_REFUNDED"}}
	b, err := Go(in)
	if err != nil {
		t.Fatal(err)
	}
	dir := writeModule(t, b)
	var refundPath, refundQuery, refundBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/api/payments" {
			w.WriteHeader(201)
			_, _ = io.WriteString(w, `{"id":"pay/9 x"}`)
			return
		}
		refundPath, refundQuery, refundBody = r.URL.EscapedPath(), r.URL.RawQuery, string(got)
		w.WriteHeader(409)
		_, _ = io.WriteString(w, `{"error":{"code":"ALREADY_REFUNDED"}}`)
	}))
	defer srv.Close()
	if out, err := goTest(t, dir, srv.URL); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if refundPath != "/api/payments/pay%2F9%20x/refund" || refundQuery != "a=1&b=2" || refundBody != `{"payment":"pay/9 x"}` {
		t.Errorf("refund request = %s ? %s body %s: a saved value is path-escaped in the path and JSON-escaped in the body", refundPath, refundQuery, refundBody)
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
