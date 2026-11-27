package judge

import (
	"bytes"
	"encoding/json"
	"fmt"

	"gopkg.in/yaml.v3"
)

// Contract is a business contract, mirroring contract.schema.json of the business-contract
// folder under contracts (DEC-007: hand-written mirror, validated against the schema in tests).
type Contract struct {
	Route           string         `yaml:"route"`
	ContractVersion int            `yaml:"contract_version"`
	Description     string         `yaml:"description"`
	InputSchema     map[string]any `yaml:"input_schema"`
	FieldOrder      []string       `yaml:"field_order"`
	InspectedTables []string       `yaml:"inspected_tables"`
	Rules           []Rule         `yaml:"rules"`
	Invariants      []string       `yaml:"invariants"`
}

// Rule is one contract rule. Rules are checked in order; the first whose When matches is the
// expected branch.
type Rule struct {
	ID          string     `yaml:"id"`
	Description string     `yaml:"description"`
	When        Predicate  `yaml:"when"`
	Expect      RuleExpect `yaml:"expect"`
}

// Predicate is exactly one named predicate (for example {field_invalid: amount}).
type Predicate map[string]any

// RuleExpect is what the trusted observers must see.
type RuleExpect struct {
	AllowedStatus  []int                `yaml:"allowed_status"`
	ErrorCode      string               `yaml:"error_code"`
	RowEffects     map[string]RowEffect `yaml:"row_effects"`
	OutboundCalls  map[string]int       `yaml:"outbound_calls"`
	ResponseFields []string             `yaml:"response_fields"`
}

// RowEffect is the expected effect on one table.
type RowEffect struct {
	Unchanged bool              `yaml:"unchanged"`
	Inserted  *int              `yaml:"inserted"`
	Updated   *int              `yaml:"updated"`
	Deleted   *int              `yaml:"deleted"`
	Where     map[string]any    `yaml:"where"`
	Delta     map[string]string `yaml:"delta"`
	Values    map[string]any    `yaml:"values"`
}

// ParseContract decodes a contract file with unknown fields refused, and rejects unknown
// predicates and a missing final "otherwise" rule (an unknown predicate must never be guessed).
func ParseContract(data []byte) (*Contract, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var c Contract
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("judge: parse contract: %w", err)
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Case is one declarative HTTP case, mirroring case-suite.schema.json (Case) and agent-io.schema.json
// (ProsecutorCase).
type Case struct {
	Suite        Suite      `json:"-"`
	CaseID       string     `json:"case_id"`
	Intent       string     `json:"intent"`
	ContractRule string     `json:"contract_rule"`
	Steps        []CaseStep `json:"steps"`
	Expect       Expect     `json:"expect"`
}

// CaseStep is one request of a case.
type CaseStep struct {
	Request CaseRequest       `json:"request"`
	Save    map[string]string `json:"save,omitempty"`
}

// CaseRequest is the request of a case step.
type CaseRequest struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    json.RawMessage   `json:"body,omitempty"`
	RawBody *string           `json:"raw_body,omitempty"`
}

// Expect is a case's own expectations on its last step. They may add to the contract and never
// relax it (R5.3).
type Expect struct {
	AllowedStatus  []int             `json:"allowed_status"`
	ErrorCode      string            `json:"error_code,omitempty"`
	NoPanic        bool              `json:"no_panic"`
	RowEffects     map[string]string `json:"row_effects,omitempty"`
	OutboundCalls  *int              `json:"outbound_calls,omitempty"`
	RequiredFields []string          `json:"required_fields,omitempty"`
}
