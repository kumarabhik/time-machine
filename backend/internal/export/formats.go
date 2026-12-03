package export

// P2-07 (design §28.7): the regression test in pytest, Jest (TypeScript) or GoogleTest (C++17).
// Each format reuses the Go export (L01) for its checks and its scenario data, so the scenario
// file is byte-for-byte the Go one and a captured value can never become code in any language.
// Only a PROVEN verdict exports in these formats, and every evidence digest must be present.

import (
	_ "embed"
	"errors"
	"fmt"
	"strings"
)

var (
	//go:embed regression_test.py.tmpl
	pytestTemplate string
	//go:embed regression.test.ts.tmpl
	jestTemplate string
	//go:embed regression_test.cc.tmpl
	gtestTemplate string
	//go:embed CMakeLists.txt.tmpl
	cmakeTemplate string
)

var (
	ErrUnknownFormat   = errors.New("export: unknown format")
	ErrNotProven       = errors.New("export: only a PROVEN verdict exports in this format")
	ErrMissingEvidence = errors.New("export: an evidence digest is missing")
)

// Evidence is what the verdict says about the attempt being exported.
type Evidence struct {
	Verdict   string // the attempt's verdict as the Judge stored it
	PatchHash string // the patch the verdict judged
}

// Build makes the bundle for format. "go" is exactly the L01 export (any validated scenario);
// the other formats also need a PROVEN verdict and every evidence digest.
func Build(format string, in Input, ev Evidence) (Bundle, error) {
	if format == "go" {
		return Go(in)
	}
	gen, ok := map[string]func(Input, File, string) []File{"pytest": pytestFiles, "jest": jestFiles, "gtest": gtestFiles}[format]
	if !ok {
		return Bundle{}, fmt.Errorf("%w %q", ErrUnknownFormat, format)
	}
	if ev.Verdict != "PROVEN" {
		return Bundle{}, fmt.Errorf("%w (the verdict is %q)", ErrNotProven, ev.Verdict)
	}
	for _, d := range []struct{ name, value string }{{"patch", ev.PatchHash}, {"contract", in.ContractHash}} {
		if !digest(d.value) {
			return Bundle{}, fmt.Errorf("%w: %s digest %q", ErrMissingEvidence, d.name, d.value)
		}
	}
	if in.FixtureRef != "" && !digest(in.FixtureDigest) {
		return Bundle{}, fmt.Errorf("%w: fixture %s has no digest", ErrMissingEvidence, in.FixtureRef)
	}

	g, err := Go(in)
	if err != nil {
		return Bundle{}, err
	}
	var scenario File
	for _, f := range g.Files {
		if strings.HasSuffix(f.Path, ".scenario.json") {
			scenario = f
		}
	}
	if scenario.Path == "" {
		return Bundle{}, errors.New("export: the Go bundle has no scenario file")
	}
	assumptions := append(append([]string{}, g.Assumptions...),
		fmt.Sprintf("Exported in %s only because the Judge's verdict on patch %s is PROVEN.", format, ev.PatchHash),
		"Redirects are not followed: a redirect is judged as the answer it is.")
	stem := ident(in.Service) + "_" + ident(in.InvestigationID)
	files := gen(in, scenario, stem)
	files = append(files, scenario, File{Path: "regression/README.md", Content: formatReadme(format, in, assumptions)})
	return Bundle{Format: format, Files: files, Assumptions: assumptions}, nil
}

// digest reports whether s names a digest: an algorithm prefix and a value.
func digest(s string) bool {
	return strings.HasPrefix(s, "sha256:") && len(s) > len("sha256:") && !strings.ContainsAny(s, " \t\r\n")
}

func fill(template string, pairs ...string) string {
	return strings.NewReplacer(pairs...).Replace(template)
}

func scenarioName(f File) string { return strings.TrimPrefix(f.Path, "regression/testdata/") }

func pytestFiles(in Input, scenario File, stem string) []File {
	src := fill(pytestTemplate, "{{SCENARIO_FILE}}", scenarioName(scenario), "{{TEST_NAME}}", "test_regression_"+stem)
	return []File{{Path: "regression/test_" + stem + ".py", Content: src}}
}

func jestFiles(in Input, scenario File, stem string) []File {
	src := fill(jestTemplate, "{{SCENARIO_FILE}}", scenarioName(scenario), "{{TEST_NAME}}", "regression "+strings.ReplaceAll(stem, "_", " "))
	return []File{{Path: "regression/" + stem + ".test.ts", Content: src}}
}

func gtestFiles(in Input, scenario File, stem string) []File {
	test := stem + "_test.cc"
	src := fill(gtestTemplate, "{{SCENARIO_FILE}}", scenarioName(scenario), "{{TEST_NAME}}", camel(stem))
	return []File{
		{Path: "regression/" + test, Content: src},
		{Path: "regression/CMakeLists.txt", Content: fill(cmakeTemplate, "{{TEST_FILE}}", test)},
	}
}

// camel turns an identifier fragment (lowercase, underscores) into a GoogleTest name, which may
// not contain underscores: payment_service_inv_1 -> PaymentServiceInv1.
func camel(s string) string {
	var b strings.Builder
	for _, part := range strings.Split(s, "_") {
		if part != "" {
			b.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return b.String()
}

var runSteps = map[string]string{
	"pytest": "2. `TM_REGRESSION_BASE_URL=http://127.0.0.1:<port> python -m pytest regression/` (Python 3.8+ and pytest; standard library otherwise)\n",
	"jest":   "2. `TM_REGRESSION_BASE_URL=http://127.0.0.1:<port> npx jest regression/` (Node 18+, with jest and ts-jest)\n",
	"gtest": "2. `cmake -S regression -B build && cmake --build build` (CMake 3.20+, a C++17 compiler and libcurl; GoogleTest and nlohmann/json are fetched)\n" +
		"3. `TM_REGRESSION_BASE_URL=http://127.0.0.1:<port> ctest --test-dir build --output-on-failure`\n",
}

func formatReadme(format string, in Input, assumptions []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Regression test for %s (%s), %s\n\n", in.Service, in.Route, format)
	b.WriteString("Generated by Time Machine (roadmap P2-07, design §28.7) from a PROVEN verdict. It replays the production\n")
	b.WriteString("incident's scenario against a running service and expects what the business contract expects.\n")
	b.WriteString("The scenario is data in `testdata/`, the same file the Go export (L01) uses.\n\n")
	b.WriteString("## Run it\n\n")
	b.WriteString("1. Start the service with the database fixture, environment and strict mocks listed below.\n")
	b.WriteString(runSteps[format])
	b.WriteString("\nWithout `TM_REGRESSION_BASE_URL` the test is skipped, never passed.\n\n")
	b.WriteString("## Assumptions\n\n")
	for _, a := range assumptions {
		b.WriteString("- " + a + "\n")
	}
	return b.String()
}
