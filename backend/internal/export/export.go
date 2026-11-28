// Package export turns an investigation into a portable regression test bundle (roadmap L01,
// design §24.3, §28.7): the captured scenario, the contract rule the Judge held it to, and the
// environment it needs. The generated Go test sends the scenario to a running service and expects
// what that rule expects, so it fails on the known bad revision and passes on the validated fix.
//
// Captured values are untrusted (§33.14): they go only into the JSON test data, never into Go
// source or a comment, so no captured byte can become code.
package export

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
)

//go:embed regression_test.go.tmpl
var goTemplate string

// Input is everything one export states. Steps carry the redacted capture from the manifest.
type Input struct {
	InvestigationID string
	Service         string
	Route           string
	Steps           []manifest.Step
	Rule            judge.Rule // the rule the Judge held the original scenario to
	ContractVersion int
	ContractHash    string
	FixtureRef      string
	FixtureDigest   string
	Env             map[string]string // the replay environment (FROZEN_TIME, RNG_SEED, ...)
	Mocks           []string          // dependencies that must be strict mocks
	Baseline        string            // what the bad revision did, as observed
	Fix             string            // what the validated candidate did, as observed
}

// File is one file of the bundle.
type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// Bundle is the API's ExportBundle.
type Bundle struct {
	Format      string   `json:"format"`
	Files       []File   `json:"files"`
	Assumptions []string `json:"assumptions"`
}

var (
	methodRe = regexp.MustCompile(`^[A-Z]{1,16}$`)
	unsafeRe = regexp.MustCompile(`[^a-z0-9]+`)
)

// ident makes a lowercase identifier fragment of s: letters and digits, runs of anything else
// become one underscore.
func ident(s string) string {
	return strings.Trim(unsafeRe.ReplaceAllString(strings.ToLower(s), "_"), "_")
}

type step struct {
	StepID  string            `json:"step_id"`
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   map[string]string `json:"query,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    *string           `json:"body,omitempty"` // the exact bytes, kept as text so nothing re-formats them
	Save    map[string]string `json:"save,omitempty"`
}

// Go builds the Go bundle. It refuses an input it cannot state honestly.
func Go(in Input) (Bundle, error) {
	inv, svc := ident(in.InvestigationID), ident(in.Service)
	switch {
	case inv == "":
		return Bundle{}, errors.New("export: no investigation")
	case svc == "":
		return Bundle{}, errors.New("export: no service")
	case len(in.Steps) == 0:
		return Bundle{}, errors.New("export: the scenario has no steps")
	case in.Rule.ID == "":
		return Bundle{}, errors.New("export: no contract rule; the original scenario was never judged against one")
	case len(in.Rule.Expect.AllowedStatus) == 0:
		return Bundle{}, fmt.Errorf("export: contract rule %s allows no status", in.Rule.ID)
	}
	for _, s := range in.Rule.Expect.AllowedStatus {
		if s < 100 || s > 599 {
			return Bundle{}, fmt.Errorf("export: contract rule %s allows status %d, which is not an HTTP status", in.Rule.ID, s)
		}
	}
	steps := make([]step, 0, len(in.Steps))
	for _, s := range in.Steps {
		r := s.Request
		if !methodRe.MatchString(r.Method) {
			return Bundle{}, fmt.Errorf("export: step %s has method %q", s.StepID, r.Method)
		}
		if !strings.HasPrefix(r.Path, "/") {
			return Bundle{}, fmt.Errorf("export: step %s path %q is not absolute", s.StepID, r.Path)
		}
		st := step{StepID: s.StepID, Method: r.Method, Path: r.Path, Query: r.Query, Headers: r.Headers, Save: s.Save}
		if len(r.Body) > 0 {
			if !json.Valid(r.Body) {
				return Bundle{}, fmt.Errorf("export: step %s body is not JSON", s.StepID)
			}
			b := string(r.Body)
			st.Body = &b
		}
		steps = append(steps, st)
	}

	scenario := struct {
		Generated string `json:"generated_by"`
		Steps     []step `json:"steps"`
		Expect    struct {
			Rule          string `json:"rule"`
			AllowedStatus []int  `json:"allowed_status"`
			ErrorCode     string `json:"error_code,omitempty"`
		} `json:"expect"`
	}{Generated: "Time Machine L01 from investigation " + in.InvestigationID, Steps: steps}
	scenario.Expect.Rule = in.Rule.ID
	scenario.Expect.AllowedStatus = in.Rule.Expect.AllowedStatus
	scenario.Expect.ErrorCode = in.Rule.Expect.ErrorCode
	data, err := json.MarshalIndent(scenario, "", "  ")
	if err != nil {
		return Bundle{}, fmt.Errorf("export: scenario: %w", err)
	}

	scenarioFile := inv + ".scenario.json"
	src := strings.NewReplacer("{{TEST_NAME}}", "TestRegression_"+svc+"_"+inv, "{{SCENARIO_FILE}}", scenarioFile).Replace(goTemplate)
	assumptions := assumptionsOf(in)
	return Bundle{
		Format: "go",
		Files: []File{
			{Path: "regression/" + svc + "_" + inv + "_test.go", Content: src},
			{Path: "regression/testdata/" + scenarioFile, Content: string(data) + "\n"},
			{Path: "regression/README.md", Content: readme(in, assumptions)},
		},
		Assumptions: assumptions,
	}, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func rowEffect(e judge.RowEffect) string {
	var parts []string
	if e.Unchanged {
		parts = append(parts, "unchanged")
	}
	for _, c := range []struct {
		name string
		n    *int
	}{{"inserted", e.Inserted}, {"updated", e.Updated}, {"deleted", e.Deleted}} {
		if c.n != nil {
			parts = append(parts, fmt.Sprintf("%s %d", c.name, *c.n))
		}
	}
	for _, k := range sortedKeys(e.Delta) {
		parts = append(parts, fmt.Sprintf("%s changes by %s", k, e.Delta[k]))
	}
	if len(parts) == 0 {
		return "as the contract states"
	}
	return strings.Join(parts, ", ")
}

func assumptionsOf(in Input) []string {
	exp := in.Rule.Expect
	out := []string{
		fmt.Sprintf("Generated from investigation %s for service %s, route %s (contract v%d, %s).", in.InvestigationID, in.Service, in.Route, in.ContractVersion, in.ContractHash),
	}
	code := "no error code"
	if exp.ErrorCode != "" {
		code = "error code " + exp.ErrorCode
	}
	out = append(out, fmt.Sprintf("Expected behaviour is contract rule %s on the last step: HTTP one of %v, %s.", in.Rule.ID, exp.AllowedStatus, code))
	var effects []string
	for _, t := range sortedKeys(exp.RowEffects) {
		effects = append(effects, t+": "+rowEffect(exp.RowEffects[t]))
	}
	for _, op := range sortedKeys(exp.OutboundCalls) {
		effects = append(effects, fmt.Sprintf("%s calls: %d", op, exp.OutboundCalls[op]))
	}
	if len(effects) > 0 {
		out = append(out, "The rule's row effects and outbound calls ("+strings.Join(effects, "; ")+") are not asserted by this HTTP-level test; Time Machine's trusted DB inspector and mock recorder checked them during the trial.")
	}
	if in.FixtureRef != "" {
		out = append(out, fmt.Sprintf("Database state: fixture %s (%s) is loaded before the first step.", in.FixtureRef, in.FixtureDigest))
	}
	if len(in.Env) > 0 {
		var env []string
		for _, k := range sortedKeys(in.Env) {
			env = append(env, k+"="+in.Env[k])
		}
		out = append(out, "Environment: "+strings.Join(env, ", ")+".")
	}
	if len(in.Mocks) > 0 {
		mocks := append([]string{}, in.Mocks...)
		sort.Strings(mocks)
		out = append(out, "Dependencies "+strings.Join(mocks, ", ")+" must be strict mocks, never the real service.")
	}
	out = append(out, "Request values are the redacted capture from the replay manifest, never raw production data (§33.13).")
	if in.Baseline != "" {
		out = append(out, "Observed on the bad revision: "+in.Baseline+".")
	}
	if in.Fix != "" {
		out = append(out, "Observed on the validated candidate: "+in.Fix+".")
	}
	return out
}

func readme(in Input, assumptions []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Regression test for %s (%s)\n\n", in.Service, in.Route)
	b.WriteString("Generated by Time Machine (roadmap L01, design §24.3). It replays the production incident's scenario\n")
	b.WriteString("against a running service and expects what the business contract expects.\n\n")
	b.WriteString("## Run it\n\n")
	b.WriteString("1. Start the service with the database fixture, environment and strict mocks listed below.\n")
	b.WriteString("2. `TM_REGRESSION_BASE_URL=http://127.0.0.1:<port> go test ./regression/`\n\n")
	b.WriteString("Without `TM_REGRESSION_BASE_URL` the test is skipped, never passed.\n\n")
	b.WriteString("## Assumptions\n\n")
	for _, a := range assumptions {
		b.WriteString("- " + a + "\n")
	}
	return b.String()
}
