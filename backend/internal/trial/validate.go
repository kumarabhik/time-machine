// Package trial runs a candidate patch through the trial (design doc §28.2, §32.8, §33.3 to
// §33.5, roadmap J02 to J09). This file is case validation: the Prosecutor's declarative cases
// are checked against the schema and against the human-written business contract, never against
// the baseline.
//
// Spec task 4 (K5) is written test first: the bodies here are stubs until the tests exist.
package trial

import (
	"encoding/json"
	"errors"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
)

// MaxCases is the most Prosecutor cases one investigation accepts (design §33.15).
const MaxCases = 8

// Validator checks Prosecutor cases and human suites against their JSON schemas.
type Validator struct{}

// NewValidator compiles agent-io.schema.json (ProsecutorCase) and case-suite.schema.json
// (CaseSuite) from their bytes, so no file is read here.
func NewValidator(agentIOSchema, caseSuiteSchema []byte) (*Validator, error) {
	return nil, errors.New("trial: NewValidator not implemented")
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
func (v Validated) Accepted() []judge.Case { return nil }

// CapturedRequest returns the request of the manifest's failing step.
func CapturedRequest(m manifest.Manifest) (manifest.HTTPRequest, error) {
	return manifest.HTTPRequest{}, errors.New("trial: CapturedRequest not implemented")
}

// ValidateCases checks raw Prosecutor cases against the schema, the contract and the captured
// request, and counts adequacy (R3.1 to R3.6, R3.10 to R3.13, R3.16).
func (v *Validator) ValidateCases(c *judge.Contract, captured manifest.HTTPRequest, raws []json.RawMessage) Validated {
	return Validated{}
}
