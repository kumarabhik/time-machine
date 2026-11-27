// Package trial runs a candidate patch through the trial (design doc §28.2, §32.8, §33.3 to
// §33.5, roadmap J02 to J09). This file is case validation: the Prosecutor's declarative cases
// are checked against the schema and against the human-written business contract, never against
// the baseline.
package trial

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
)

// MaxCases is the most Prosecutor cases one investigation accepts (design §33.15).
const MaxCases = 8

// Validator checks Prosecutor cases and human suites against their JSON schemas.
type Validator struct {
	prosecutorCase *jsonschema.Schema // agent-io.schema.json#/$defs/ProsecutorCase
	caseSuite      *jsonschema.Schema // case-suite.schema.json
}

func compile(schemaJSON []byte, url, fragment string) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", url, err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource(url, doc); err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	s, err := c.Compile(url + fragment)
	if err != nil {
		return nil, fmt.Errorf("compile %s%s: %w", url, fragment, err)
	}
	return s, nil
}

// NewValidator compiles agent-io.schema.json (ProsecutorCase) and case-suite.schema.json
// (CaseSuite) from their bytes, so no file is read here.
func NewValidator(agentIOSchema, caseSuiteSchema []byte) (*Validator, error) {
	pc, err := compile(agentIOSchema, "agent-io.schema.json", "#/$defs/ProsecutorCase")
	if err != nil {
		return nil, fmt.Errorf("trial: %w", err)
	}
	cs, err := compile(caseSuiteSchema, "case-suite.schema.json", "")
	if err != nil {
		return nil, fmt.Errorf("trial: %w", err)
	}
	return &Validator{prosecutorCase: pc, caseSuite: cs}, nil
}

// schemaProblem validates raw against s and returns a one-line reason, or "".
func schemaProblem(s *jsonschema.Schema, raw []byte) string {
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return "not valid JSON"
	}
	if err := s.Validate(inst); err != nil {
		msg := strings.Join(strings.Fields(strings.ReplaceAll(err.Error(), "\n", "; ")), " ")
		return "schema: " + msg
	}
	return ""
}

// CaseVerdict is the decision on one Prosecutor case.
type CaseVerdict struct {
	CaseID       string
	ContractRule string
	Accepted     bool
	RejectReason string          // set exactly when the case is rejected
	Valid        bool            // valid branch: every allowed status of the rule is 2xx
	Varied       bool            // the trial's own decision, never the agent's claim
	Case         judge.Case      // parsed; zero when the case was rejected before parsing
	Stored       json.RawMessage // what is persisted: the case with the trial's varies_from_capture
}

// Validated is the result of ValidateCases.
type Validated struct {
	Cases    []CaseVerdict
	Adequacy judge.Adequacy
}

// Accepted returns the accepted cases, with their suite set, in the order received.
func (v Validated) Accepted() []judge.Case {
	var out []judge.Case
	for _, c := range v.Cases {
		if c.Accepted {
			out = append(out, c.Case)
		}
	}
	return out
}

// CapturedRequest returns the request of the manifest's failing step.
func CapturedRequest(m manifest.Manifest) (manifest.HTTPRequest, error) {
	steps := m.Scenario.Steps
	if len(steps) == 0 {
		return manifest.HTTPRequest{}, errors.New("trial: the manifest has no scenario step")
	}
	if m.Scenario.FailingStep == "" {
		return steps[len(steps)-1].Request, nil
	}
	for _, s := range steps {
		if s.StepID == m.Scenario.FailingStep {
			return s.Request, nil
		}
	}
	return manifest.HTTPRequest{}, fmt.Errorf("trial: failing step %q is not in the scenario", m.Scenario.FailingStep)
}

// ValidateCases checks raw Prosecutor cases against the schema, the contract and the captured
// request, then keeps at most MaxCases of those that passed, branch-balanced (DEC-043, design
// §35.7), and counts adequacy (R3.1 to R3.6, R3.10 to R3.16).
func (v *Validator) ValidateCases(c *judge.Contract, captured manifest.HTTPRequest, raws []json.RawMessage) Validated {
	var out Validated
	seen := map[string]int{}
	for i, raw := range raws {
		out.Cases = append(out.Cases, v.validateOne(c, captured, raw, i, seen))
	}
	selectBalanced(out.Cases, raws)
	for _, cv := range out.Cases {
		switch {
		case !cv.Accepted:
			out.Adequacy.Rejected++
		default:
			out.Adequacy.Accepted++
			if cv.Valid {
				out.Adequacy.Valid++
			} else {
				out.Adequacy.Invalid++
			}
			if cv.Varied {
				out.Adequacy.Varied++
			}
		}
	}
	return out
}

// overCap is the stored reason of a case that passed validation but was not picked (DEC-043).
const overCap = "over_cap"

// selectBalanced keeps at most MaxCases of the cases that passed validation and turns the others
// into rejected cases with the reason over_cap. It picks alternately from the invalid and the
// valid branch, an invalid case first; when a branch has nothing left the other one goes on.
// Within a branch it rotates across the rules, in the order each rule first appeared, taking the
// cases of a rule in the order received. cases is in received order and stays so.
func selectBalanced(cases []CaseVerdict, raws []json.RawMessage) {
	var invalid, valid []int
	for _, branch := range []struct {
		isValid bool
		out     *[]int
	}{{false, &invalid}, {true, &valid}} {
		var ruleOrder []string
		byRule := map[string][]int{}
		for i, cv := range cases {
			if !cv.Accepted || cv.Valid != branch.isValid {
				continue
			}
			if _, ok := byRule[cv.ContractRule]; !ok {
				ruleOrder = append(ruleOrder, cv.ContractRule)
			}
			byRule[cv.ContractRule] = append(byRule[cv.ContractRule], i)
		}
		for round := 0; ; round++ {
			progressed := false
			for _, rule := range ruleOrder {
				if round < len(byRule[rule]) {
					*branch.out = append(*branch.out, byRule[rule][round])
					progressed = true
				}
			}
			if !progressed {
				break
			}
		}
	}
	picked := map[int]bool{}
	for ii, vi := 0, 0; len(picked) < MaxCases && (ii < len(invalid) || vi < len(valid)); {
		if ii < len(invalid) {
			picked[invalid[ii]] = true
			ii++
		}
		if vi < len(valid) && len(picked) < MaxCases {
			picked[valid[vi]] = true
			vi++
		}
	}
	for i := range cases {
		if cases[i].Accepted && !picked[i] {
			cases[i] = reject(CaseVerdict{CaseID: cases[i].CaseID, ContractRule: cases[i].ContractRule}, raws[i], "%s", overCap)
		}
	}
}

func reject(cv CaseVerdict, raw json.RawMessage, format string, args ...any) CaseVerdict {
	cv.Accepted, cv.RejectReason = false, fmt.Sprintf(format, args...)
	cv.Stored = append(json.RawMessage(nil), raw...)
	return cv
}

func (v *Validator) validateOne(c *judge.Contract, captured manifest.HTTPRequest, raw json.RawMessage, index int, seen map[string]int) CaseVerdict {
	cv := CaseVerdict{CaseID: fmt.Sprintf("unparsed_%d", index+1)}
	var head struct {
		CaseID       string `json:"case_id"`
		ContractRule string `json:"contract_rule"`
	}
	_ = json.Unmarshal(raw, &head) // a raw that is not an object leaves both empty
	if head.CaseID != "" {
		cv.CaseID = head.CaseID
	}
	cv.ContractRule = head.ContractRule

	// a duplicate id keeps the first case and stores the second under a distinct row id
	seen[cv.CaseID]++
	dup := seen[cv.CaseID] > 1
	if dup {
		cv.CaseID = fmt.Sprintf("%s~dup%d", cv.CaseID, seen[cv.CaseID])
	}

	if why := schemaProblem(v.prosecutorCase, raw); why != "" {
		return reject(cv, raw, "%s", why)
	}
	if dup {
		return reject(cv, raw, "duplicate case id in this batch")
	}
	var jc judge.Case
	if err := json.Unmarshal(raw, &jc); err != nil {
		return reject(cv, raw, "case cannot be read: %v", err)
	}
	jc.Suite = judge.SuiteAdversarial
	cv.Case = jc

	why, valid := contractProblem(c, jc)
	if why != "" {
		cv.Case = judge.Case{}
		return reject(cv, raw, "%s", why)
	}
	cv.Valid = valid

	cv.Varied = varies(captured, jc.Steps[len(jc.Steps)-1].Request)
	stored, err := withVaries(raw, cv.Varied)
	if err != nil {
		cv.Case = judge.Case{}
		return reject(cv, raw, "case cannot be stored: %v", err)
	}
	cv.Accepted, cv.Stored = true, stored
	return cv
}

// contractProblem checks a schema-valid case against the business contract (R3.2, R3.3,
// R3.10 to R3.13, R3.16, K-DEC-009). It also returns the branch of the case's rule.
func contractProblem(c *judge.Contract, jc judge.Case) (reason string, valid bool) {
	var rule *judge.Rule
	for i := range c.Rules {
		if c.Rules[i].ID == jc.ContractRule {
			rule = &c.Rules[i]
		}
	}
	if rule == nil {
		return fmt.Sprintf("unknown contract rule %q", jc.ContractRule), false
	}
	valid = isValidBranch(rule.Expect.AllowedStatus)
	last := jc.Steps[len(jc.Steps)-1].Request
	if !routeMatches(c.Route, last.Method, last.Path) {
		return fmt.Sprintf("the last step targets %s %s, not the contract's route %s", last.Method, last.Path, c.Route), valid
	}
	exp := jc.Expect
	for _, s := range exp.AllowedStatus {
		if !slices.Contains(rule.Expect.AllowedStatus, s) {
			return fmt.Sprintf("allowed_status %v is not within the rule's %v", exp.AllowedStatus, rule.Expect.AllowedStatus), valid
		}
	}
	if exp.ErrorCode != "" && exp.ErrorCode != rule.Expect.ErrorCode {
		return fmt.Sprintf("error_code %q differs from the rule's %q", exp.ErrorCode, rule.Expect.ErrorCode), valid
	}
	if exp.OutboundCalls != nil {
		want := 0
		for _, n := range rule.Expect.OutboundCalls {
			want += n
		}
		if *exp.OutboundCalls != want {
			return fmt.Sprintf("outbound_calls %d differs from the rule's %d", *exp.OutboundCalls, want), valid
		}
	}
	if why := rowEffectProblem(c, rule, exp.RowEffects); why != "" {
		return why, valid
	}
	for _, f := range exp.RequiredFields {
		if !slices.Contains(rule.Expect.ResponseFields, f) {
			return fmt.Sprintf("required_fields: %q is not a response field of rule %s", f, rule.ID), valid
		}
	}
	if why := judge.StatelessConflict(c, rule.ID, last); why != "" {
		return fmt.Sprintf("the request cannot trigger rule %s: %s", rule.ID, why), valid
	}
	return "", valid
}

func isValidBranch(statuses []int) bool {
	for _, s := range statuses {
		if s < 200 || s > 299 {
			return false
		}
	}
	return len(statuses) > 0
}

// routeMatches compares "METHOD /path/{param}" with a request; a {param} matches any one segment.
func routeMatches(route, method, path string) bool {
	m, tmpl, ok := strings.Cut(route, " ")
	if !ok || !strings.EqualFold(m, method) {
		return false
	}
	path, _, _ = strings.Cut(path, "?")
	tp, rp := strings.Split(tmpl, "/"), strings.Split(path, "/")
	if len(tp) != len(rp) {
		return false
	}
	for i, seg := range tp {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			if rp[i] == "" {
				return false
			}
			continue
		}
		if seg != rp[i] {
			return false
		}
	}
	return true
}

// rowEffectProblem checks each row effect of a case against the rule's effect on that table.
// A table the rule does not list must not change.
func rowEffectProblem(c *judge.Contract, rule *judge.Rule, effects map[string]string) string {
	tables := make([]string, 0, len(effects))
	for t := range effects {
		tables = append(tables, t)
	}
	slices.Sort(tables)
	for _, table := range tables {
		kind := effects[table]
		eff, listed := rule.Expect.RowEffects[table]
		if !listed {
			if !slices.Contains(c.InspectedTables, table) {
				return fmt.Sprintf("row_effects: table %q is not inspected by the contract", table)
			}
			eff = judge.RowEffect{Unchanged: true}
		}
		inserted, changes := count(eff.Inserted), count(eff.Inserted)+count(eff.Updated)+count(eff.Deleted)
		if eff.Unchanged {
			inserted, changes = 0, 0
		}
		ok := true
		switch kind {
		case "unchanged":
			ok = changes == 0
		case "no_insert":
			ok = inserted == 0
		case "insert_one":
			ok = inserted == 1
		case "per_contract":
		default:
			return fmt.Sprintf("row_effects: unknown effect %q", kind)
		}
		if !ok {
			return fmt.Sprintf("row_effects: %q for table %s contradicts rule %s", kind, table, rule.ID)
		}
	}
	return ""
}

func count(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// varies reports whether the case's last request differs from the captured one: method, path
// or canonical body. A raw body that is not JSON always differs.
func varies(captured manifest.HTTPRequest, last judge.CaseRequest) bool {
	if !strings.EqualFold(captured.Method, last.Method) || captured.Path != last.Path {
		return true
	}
	body := last.Body
	if last.RawBody != nil {
		if !json.Valid([]byte(*last.RawBody)) {
			return true
		}
		body = json.RawMessage(*last.RawBody)
	}
	a, errA := canonicalBody(captured.Body)
	b, errB := canonicalBody(body)
	return errA != nil || errB != nil || !bytes.Equal(a, b)
}

func canonicalBody(b json.RawMessage) ([]byte, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	return manifest.Canonical(b)
}

// withVaries returns the case with varies_from_capture set to the trial's decision.
func withVaries(raw json.RawMessage, varied bool) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	m["varies_from_capture"] = varied
	return json.Marshal(m)
}
