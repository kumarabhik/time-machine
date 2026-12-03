package export

// P2-07 (design §28.7): the same validated scenario as the Go export (L01), as a pytest, Jest or
// GoogleTest test. Only a PROVEN verdict exports in these formats, and a missing evidence digest
// refuses the export (fail closed). The scenario stays data; no captured byte becomes code.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
)

var newFormats = []string{"pytest", "jest", "gtest"}

func proven() Evidence {
	return Evidence{Verdict: "PROVEN", PatchHash: "sha256:" + strings.Repeat("a", 64)}
}

func files(b Bundle) map[string]string {
	out := map[string]string{}
	for _, f := range b.Files {
		out[f.Path] = f.Content
	}
	return out
}

func TestBuild_GoIsExactlyTheL01Bundle(t *testing.T) {
	want, err := Go(zeroInstallments())
	if err != nil {
		t.Fatal(err)
	}
	// The verdict does not matter for go: L01 exports any validated scenario, unchanged.
	got, err := Build("go", zeroInstallments(), Evidence{Verdict: "UNPROVEN"})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("format=go changed:\n%v\n%v", got, want)
	}
}

func TestBuild_EachFormatCarriesTheSameScenarioAsData(t *testing.T) {
	g, err := Go(zeroInstallments())
	if err != nil {
		t.Fatal(err)
	}
	scenario := files(g)["regression/testdata/inv_3aedb100ce35ab2d.scenario.json"]
	want := map[string][]string{
		"pytest": {"regression/test_payment_service_inv_3aedb100ce35ab2d.py"},
		"jest":   {"regression/payment_service_inv_3aedb100ce35ab2d.test.ts"},
		"gtest":  {"regression/payment_service_inv_3aedb100ce35ab2d_test.cc", "regression/CMakeLists.txt"},
	}
	for _, format := range newFormats {
		b, err := Build(format, zeroInstallments(), proven())
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		fs := files(b)
		if b.Format != format || fs["regression/testdata/inv_3aedb100ce35ab2d.scenario.json"] != scenario {
			t.Errorf("%s: format %s, scenario differs from the Go export's", format, b.Format)
		}
		readme := fs["regression/README.md"]
		if !strings.Contains(readme, "TM_REGRESSION_BASE_URL") || !strings.Contains(readme, "PROVEN") {
			t.Errorf("%s README:\n%s", format, readme)
		}
		for _, p := range want[format] {
			if fs[p] == "" {
				t.Errorf("%s: no %s (files %v)", format, p, keysOf(fs))
			}
		}
		if len(fs) != len(want[format])+2 {
			t.Errorf("%s: %d files %v", format, len(fs), keysOf(fs))
		}
		// Captured values are untrusted (§33.14): only the JSON test data may hold them.
		for p, c := range fs {
			if strings.HasSuffix(p, ".scenario.json") {
				continue
			}
			if strings.Contains(c, "os.Exit") || strings.Contains(c, "cus_p1") {
				t.Errorf("%s: %s holds captured data", format, p)
			}
		}
		joined := strings.Join(b.Assumptions, "\n")
		for _, s := range []string{"PROVEN", proven().PatchHash, "sha256:" + strings.Repeat("c", 64), "sha256:" + strings.Repeat("f", 64), "not followed"} {
			if !strings.Contains(joined, s) {
				t.Errorf("%s: assumptions lack %q", format, s)
			}
		}
	}
}

func TestBuild_TheSameInputGivesTheSameBundle(t *testing.T) {
	for _, format := range newFormats {
		a, _ := Build(format, zeroInstallments(), proven())
		b, _ := Build(format, zeroInstallments(), proven())
		if fmt.Sprint(a) != fmt.Sprint(b) {
			t.Errorf("%s is not deterministic", format)
		}
	}
}

// Fail closed: no PROVEN verdict, no evidence digest, an unknown format or an input the Go
// export refuses gives no bundle at all.
func TestBuild_Refusals(t *testing.T) {
	for _, format := range newFormats {
		for _, tc := range []struct {
			name string
			in   func(*Input)
			ev   func(*Evidence)
			want error
		}{
			{"UNPROVEN", nil, func(e *Evidence) { e.Verdict = "UNPROVEN" }, ErrNotProven},
			{"GUILTY", nil, func(e *Evidence) { e.Verdict = "GUILTY" }, ErrNotProven},
			{"MITIGATED", nil, func(e *Evidence) { e.Verdict = "MITIGATED" }, ErrNotProven},
			{"no verdict", nil, func(e *Evidence) { e.Verdict = "" }, ErrNotProven},
			{"lowercase proven", nil, func(e *Evidence) { e.Verdict = "proven" }, ErrNotProven},
			{"no patch digest", nil, func(e *Evidence) { e.PatchHash = "" }, ErrMissingEvidence},
			{"patch digest without algorithm", nil, func(e *Evidence) { e.PatchHash = strings.Repeat("a", 64) }, ErrMissingEvidence},
			{"no contract digest", func(in *Input) { in.ContractHash = "" }, nil, ErrMissingEvidence},
			{"empty contract digest", func(in *Input) { in.ContractHash = "sha256:" }, nil, ErrMissingEvidence},
			{"a fixture without its digest", func(in *Input) { in.FixtureDigest = "" }, nil, ErrMissingEvidence},
		} {
			in, ev := zeroInstallments(), proven()
			if tc.in != nil {
				tc.in(&in)
			}
			if tc.ev != nil {
				tc.ev(&ev)
			}
			b, err := Build(format, in, ev)
			if !errors.Is(err, tc.want) || len(b.Files) != 0 {
				t.Errorf("%s %s: %v (%d files), want %v", format, tc.name, err, len(b.Files), tc.want)
			}
		}
		in := zeroInstallments()
		in.Steps = nil
		if b, err := Build(format, in, proven()); err == nil || len(b.Files) != 0 {
			t.Errorf("%s: an input the Go export refuses was exported", format)
		}
	}
	// No fixture at all needs no fixture digest.
	in := zeroInstallments()
	in.FixtureRef, in.FixtureDigest = "", ""
	if _, err := Build("pytest", in, proven()); err != nil {
		t.Errorf("no fixture: %v", err)
	}
	for _, f := range []string{"", "GO", "java", "pytest ", "../go"} {
		if b, err := Build(f, zeroInstallments(), proven()); !errors.Is(err, ErrUnknownFormat) || len(b.Files) != 0 {
			t.Errorf("format %q: %v", f, err)
		}
	}
}

func writeBundle(t *testing.T, dir string, b Bundle) {
	t.Helper()
	for _, f := range b.Files {
		p := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f.Content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// service answers the zero-installments request with status and body, and checks it arrived byte
// for byte (the hostile note included).
func service(t *testing.T, in Input, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.URL.Path != "/api/payments" || string(got) != string(in.Steps[0].Request.Body) || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("the service got %s %s %q", r.Method, r.URL.Path, got)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

type runner func(t *testing.T, dir, baseURL string) (string, error)

// checkRuns holds a generated test to what L01 holds the Go one to: it fails on the bad revision
// and on a wrong error code, passes on the fix, and skips (never passes) without a service.
func checkRuns(t *testing.T, format string, run runner, skipped string) {
	t.Helper()
	in := zeroInstallments()
	b, err := Build(format, in, proven())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeBundle(t, dir, b)
	if out, err := run(t, dir, service(t, in, 500, `{"error":{"code":"INTERNAL"}}`).URL); err == nil {
		t.Errorf("%s passed on the bad revision:\n%s", format, out)
	}
	if out, err := run(t, dir, service(t, in, 422, `{"error":{"code":"INVALID_AMOUNT"}}`).URL); err == nil {
		t.Errorf("%s accepted the wrong error code:\n%s", format, out)
	}
	if out, err := run(t, dir, service(t, in, 422, `{"error":{"code":"INVALID_INSTALLMENTS"}}`).URL); err != nil {
		t.Errorf("%s failed on the fix: %v\n%s", format, err, out)
	}
	if out, err := run(t, dir, ""); err != nil || !strings.Contains(out, skipped) {
		t.Errorf("%s without a base URL must skip, not fail: %v\n%s", format, err, out)
	}
}

// checkSaved runs a two-step scenario: a saved value is path-escaped in the path, JSON-escaped in
// the body, and the query is sent sorted.
func checkSaved(t *testing.T, format string, run runner) {
	t.Helper()
	in := zeroInstallments()
	in.Steps = []manifest.Step{
		{StepID: "create", Request: manifest.HTTPRequest{Method: "POST", Path: "/api/payments", Body: []byte(`{"amount":3000}`)}, Save: map[string]string{"pay": "/id"}},
		{StepID: "refund", Request: manifest.HTTPRequest{Method: "POST", Path: "/api/payments/${pay}/refund", Query: map[string]string{"b": "2", "a": "1"}, Body: []byte(`{"payment":"${pay}"}`)}},
	}
	in.Rule = judge.Rule{ID: "already_fully_refunded", Expect: judge.RuleExpect{AllowedStatus: []int{409}, ErrorCode: "ALREADY_REFUNDED"}}
	b, err := Build(format, in, proven())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeBundle(t, dir, b)
	var path, query, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/api/payments" {
			w.WriteHeader(201)
			_, _ = io.WriteString(w, `{"id":"pay/9 x"}`)
			return
		}
		path, query, body = r.URL.EscapedPath(), r.URL.RawQuery, string(got)
		w.WriteHeader(409)
		_, _ = io.WriteString(w, `{"error":{"code":"ALREADY_REFUNDED"}}`)
	}))
	defer srv.Close()
	if out, err := run(t, dir, srv.URL); err != nil {
		t.Fatalf("%s: %v\n%s", format, err, out)
	}
	if path != "/api/payments/pay%2F9%20x/refund" || query != "a=1&b=2" || body != `{"payment":"pay/9 x"}` {
		t.Errorf("%s refund request = %s ? %s body %s", format, path, query, body)
	}
}

func pytestRunner(python string) runner {
	return func(t *testing.T, dir, baseURL string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, python, "-m", "pytest", "-q", "-rs", "-p", "no:cacheprovider", "regression")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "TM_REGRESSION_BASE_URL="+baseURL)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
}

func findPytest(t *testing.T) string {
	t.Helper()
	for _, p := range []string{"python", "python3"} {
		if path, err := exec.LookPath(p); err == nil && exec.Command(path, "-c", "import pytest").Run() == nil {
			return path
		}
	}
	t.Skip("pytest is not installed")
	return ""
}

func TestPytest_TheGeneratedTestFailsOnTheBadRevisionAndPassesOnTheFix(t *testing.T) {
	if testing.Short() {
		t.Skip("runs pytest")
	}
	run := pytestRunner(findPytest(t))
	checkRuns(t, "pytest", run, "skipped")
	checkSaved(t, "pytest", run)
}

// jestDir is a directory with jest, ts-jest, typescript and @types/node installed (TM_JEST_DIR).
func jestRunner(jestDir string) runner {
	return func(t *testing.T, dir, baseURL string) (string, error) {
		// node runs the tsc and jest scripts itself (not through npx.cmd), so the time limit's kill
		// really ends them; WaitDelay stops a child that still holds the output pipe.
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("node is not installed")
		}
		bin := func(pkg, script string) string { return filepath.Join(jestDir, "node_modules", pkg, script) }
		// tsc first: the generated test must type-check strictly.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		tsc := exec.CommandContext(ctx, node, bin("typescript", "bin/tsc"), "--noEmit", "--strict", "--skipLibCheck", "--target", "es2022", "--module", "nodenext", "--moduleResolution", "nodenext",
			"--types", "node", "--typeRoots", filepath.Join(jestDir, "node_modules", "@types"), "--baseUrl", filepath.Join(jestDir, "node_modules"),
			filepath.Join(dir, "regression", "payment_service_inv_3aedb100ce35ab2d.test.ts"))
		tsc.Dir = jestDir
		tsc.WaitDelay = 10 * time.Second
		if out, err := tsc.CombinedOutput(); err != nil {
			return "tsc: " + string(out), err
		}
		// The bundle has no node_modules of its own: point Jest at the installed ts-jest and modules.
		// tsc above already type-checked strictly, so ts-jest only transpiles.
		modules := filepath.ToSlash(filepath.Join(jestDir, "node_modules"))
		config, err := json.Marshal(map[string]any{
			"rootDir": filepath.ToSlash(dir), "roots": []string{"<rootDir>/regression"}, "testEnvironment": "node",
			"modulePaths": []string{modules},
			"transform":   map[string]any{`^.+\.ts$`: []any{modules + "/ts-jest", map[string]any{"diagnostics": false, "isolatedModules": true}}},
		})
		if err != nil {
			return "", err
		}
		cmd := exec.CommandContext(ctx, node, bin("jest", "bin/jest.js"), "--config", string(config), "--verbose")
		cmd.WaitDelay = 10 * time.Second
		cmd.Dir = jestDir
		cmd.Env = append(os.Environ(), "TM_REGRESSION_BASE_URL="+baseURL)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
}

func TestJest_TheGeneratedTestFailsOnTheBadRevisionAndPassesOnTheFix(t *testing.T) {
	dir := os.Getenv("TM_JEST_DIR")
	if testing.Short() || dir == "" {
		t.Skip("set TM_JEST_DIR to a directory with jest, ts-jest, typescript and @types/node installed")
	}
	run := jestRunner(dir)
	checkRuns(t, "jest", run, "skipped")
	checkSaved(t, "jest", run)
}

// TestWriteSampleBundles writes every format's bundle for the zero-installments input to
// TM_EXPORT_SAMPLE_DIR, for checks with tools outside Go (the GoogleTest build).
func TestWriteSampleBundles(t *testing.T) {
	out := os.Getenv("TM_EXPORT_SAMPLE_DIR")
	if out == "" {
		t.Skip("set TM_EXPORT_SAMPLE_DIR to write the sample bundles")
	}
	for _, format := range newFormats {
		b, err := Build(format, zeroInstallments(), proven())
		if err != nil {
			t.Fatal(err)
		}
		writeBundle(t, filepath.Join(out, format), b)
	}
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
