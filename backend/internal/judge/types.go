// Package judge is the deterministic Judge (design doc §28.3, §33.2, roadmap J04). It is the only
// component allowed to issue a verdict. It is pure: no I/O, no clock, no randomness, no LLM.
// Every input is a plain value measured by the trusted observers (design §33.7).
//
// Task 1 of the patch-court-trial spec (X01) only creates this API as a stub, so that the golden
// tests compile and fail. The behavior arrives in task 2.
package judge

import (
	"errors"
	"time"

	"timemachine/backend/internal/replayengine"
)

// CheckState is the state of one check. The zero value is read as MISSING and an unknown value
// as ERROR, so a check that was never filled in can never count as success (§33.2).
type CheckState string

// The four check states of design §33.2.
const (
	Pass    CheckState = "PASS"
	Fail    CheckState = "FAIL"
	Missing CheckState = "MISSING"
	Errored CheckState = "ERROR"
)

// Effective maps the zero value to MISSING and any unknown value to ERROR.
func (CheckState) Effective() CheckState { return "" }

// CheckName is one of the 12 values of verdict.schema.json#/$defs/CheckName.
type CheckName string

// The 12 check names.
const (
	BaselineMatched              CheckName = "baseline_matched"
	ContextSufficient            CheckName = "context_sufficient"
	PatchPolicy                  CheckName = "patch_policy"
	BusinessContract             CheckName = "business_contract"
	ProtectedSuite               CheckName = "protected_suite"
	AdversarialSufficient        CheckName = "adversarial_sufficient"
	AdversarialSuite             CheckName = "adversarial_suite"
	HoldoutSuite                 CheckName = "holdout_suite"
	ObservationsTrusted          CheckName = "observations_trusted"
	InfrastructureHealthy        CheckName = "infrastructure_healthy"
	DeterministicRepeats         CheckName = "deterministic_repeats"
	CauseExperimentallySupported CheckName = "cause_experimentally_supported"
)

// Check is the result of one check.
type Check struct {
	State       CheckState
	Detail      string
	EvidenceIDs []string
}

// VerdictValue is verdict.schema.json#/$defs/VerdictValue.
type VerdictValue string

// The verdict values.
const (
	Proven       VerdictValue = "PROVEN"
	Mitigated    VerdictValue = "MITIGATED"
	Guilty       VerdictValue = "GUILTY"
	Unproven     VerdictValue = "UNPROVEN"
	NotEvaluated VerdictValue = "NOT_EVALUATED"
)

// Policy is the verification policy a verdict was issued under (FC-10, FC-13).
type Policy struct {
	PolicyID       string      `json:"policy_id"`
	Version        string      `json:"version"`
	Name           string      `json:"name"` // "full" or "visible-only"
	RequiredChecks []CheckName `json:"required_checks"`
}

// PolicyFor returns the policy for a route. The required checks are fixed by the policy name and
// never supplied by a caller.
func PolicyFor(holdoutsAvailable bool, id, version string) Policy { return Policy{} }

// CanProve is the fail-closed guard of design §33.2: true only when every required check is
// present and PASS.
func CanProve(checks map[CheckName]Check, required []CheckName) bool { return true }

// Suite is test_executions.suite.
type Suite string

// The suites.
const (
	SuiteReplay      Suite = "replay" // the original failing scenario
	SuiteProtected   Suite = "protected"
	SuiteAdversarial Suite = "adversarial"
	SuiteHoldout     Suite = "holdout"
)

// Run is one execution of one case on one fresh database clone.
type Run struct {
	Suite   Suite
	CaseID  string
	Repeat  int
	Outcome replayengine.ScenarioOutcome
}

// Adequacy is the trial's count of accepted Prosecutor cases (R3.6, assumption A-2).
type Adequacy struct {
	Accepted int // accepted cases in total
	Valid    int // accepted cases on the valid branch (contract rule with only 2xx statuses)
	Invalid  int // accepted cases on the invalid branch (every other rule)
	Varied   int // accepted cases whose request differs from the captured one
	Rejected int
}

// Pins says whether a file's SHA-256 digest equals the digest pinned in the manifest. The zero
// value is "not verified" (ERROR), never "verified".
type Pins struct {
	Contract  bool
	Protected bool
	Holdout   bool
	Fixture   bool
}

// PatchFacts is what the patch applier and the trusted build report.
type PatchFacts struct {
	Violations      []string // policy violations; any entry makes patch_policy FAIL
	ForbiddenEdits  []string // paths of the rejected edits (verdict forbidden_edits)
	LiteralWarnings []string // never a verdict
	BuildError      string   // set only once a typed build error exists (RQ-3, assumption A-5)
	TreeHash        string
	PatchHash       string
}

// Hashes are the hashes recorded in a verdict.
type Hashes struct {
	Manifest    string
	Contract    string
	TestSet     string
	ImageDigest string
}

// Input is everything the Judge decides from. Every field is a plain value.
type Input struct {
	InvestigationID string
	AttemptNumber   int
	PatchID         string
	VerdictID       string    // injected, so Evaluate stays pure
	IssuedAt        time.Time // injected

	Policy Policy

	Reproduction     string // MATCHED, MISMATCHED, AMBIGUOUS or NOT_ATTEMPTED
	Fidelity         string // HIGH, APPROXIMATE or FORENSIC
	AllowApproximate bool

	Pins     Pins
	Contract *Contract // nil: no business contract (FC-12)

	Cases    []Case
	Adequacy Adequacy
	Runs     []Run

	Patch      PatchFacts
	Hypotheses []string // hypotheses.status values

	StopReason    string // "", "BUDGET" or "DEADLINE" (FC-06)
	HumanDecision string // PENDING, ACCEPTED or REJECTED; copied, never decisive (FC-07)
	InfraFailed   bool
	Retried       bool

	Hashes Hashes
}

// CaseResult is the Judge's result for one case, aggregated over its repeats.
type CaseResult struct {
	Suite            Suite
	CaseID           string
	State            CheckState
	Repeats          int
	Nondeterministic bool
	OutcomeClass     string
	Failures         []Failure
}

// Failure is one reason a case did not pass. Kind is one of: status, error_code, required_field,
// row_effects, outbound_calls, invariant, no_panic, timeout, precondition, evidence.
type Failure struct {
	Kind   string
	Detail string
}

// Result is the Judge's decision.
type Result struct {
	Verdict               Verdict
	Checks                map[CheckName]Check
	Cases                 []CaseResult
	Feedback              []string
	NondeterministicCases []string
}

// Evaluate decides a verdict from the trusted observations. Pure.
func Evaluate(in Input) Result { return Result{} }

// DocumentValidator validates verdict documents against contracts/verdict.schema.json. It is
// built from the schema's bytes so the Judge itself does no I/O.
type DocumentValidator struct{}

// NewDocumentValidator compiles the verdict schema.
func NewDocumentValidator(schemaJSON []byte) (*DocumentValidator, error) {
	return nil, errors.New("judge: NewDocumentValidator not implemented")
}

// Marshal returns the verdict document as JSON after validating it against the schema (FC-11).
func (d *DocumentValidator) Marshal(v Verdict) ([]byte, error) {
	return nil, errors.New("judge: Marshal not implemented")
}
