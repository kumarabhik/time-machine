// Package replay holds the rules for deciding whether a replay reproduced the original failure
// (design doc §32.2, §33.4) and for comparing responses (normalization).
package replay

import (
	"fmt"
	"slices"
)

// Reproduction statuses (§33.2).
const (
	Matched      = "MATCHED"
	Mismatched   = "MISMATCHED"
	Ambiguous    = "AMBIGUOUS"
	NotAttempted = "NOT_ATTEMPTED"
)

// Outcome classes recorded by the trusted runner (§33.4).
const (
	OutcomeHTTP500Recovered = "HTTP_500_RECOVERED"
	OutcomePartialResponse  = "PARTIAL_RESPONSE"
	OutcomeTransportFailure = "TRANSPORT_FAILURE"
	OutcomeProcessCrash     = "PROCESS_CRASH"
	OutcomeTimeout          = "TIMEOUT"
	OutcomeResourceKilled   = "RESOURCE_KILLED"
)

// Location is the failing source position on the replayed commit.
type Location struct {
	File string `json:"file"`
	Line int    `json:"line"`
}

// Signature is the strict replay signature (contracts/manifest.schema.json#/$defs/strictSignature).
//
// On one commit, file and line are stable, so they are compared; across commits they never are.
// The outcome class comes from the trusted runner; error type, frames and location come from the
// replayed (unpatched, historical) app's failure event. That is acceptable for deciding whether the
// baseline reproduced, because the baseline is not the accused patch. Verdict checks on candidate
// patches use trusted observers only (§33.7).
type Signature struct {
	CommitSHA         string            `json:"commit_sha"`
	OutcomeClass      string            `json:"outcome_class"`
	ErrorType         string            `json:"error_type"`
	AppFrames         []string          `json:"app_frames"`
	Location          Location          `json:"location"`
	Operation         string            `json:"operation"`
	ObservableEffects map[string]string `json:"observable_effects,omitempty"`
}

// Result explains a comparison. Differences lists every mismatching field.
type Result struct {
	Status      string   `json:"status"`
	Differences []string `json:"differences,omitempty"`
}

// hasStackEvidence reports whether a signature can tell defects apart beyond the outcome class.
func hasStackEvidence(s Signature) bool {
	return s.ErrorType != "" && len(s.AppFrames) > 0 && s.Location.File != "" && s.Location.Line > 0
}

// Match compares the observed baseline against the expected signature.
//
//   - Different commit, operation or outcome class: MISMATCHED (a different execution).
//   - Same commit/operation/outcome, but either side lacks the stack evidence needed to tell two
//     defects apart (e.g. a crash with no recovered stack): AMBIGUOUS, which blocks PROVEN.
//   - Otherwise every field must be equal: MATCHED, or MISMATCHED with the differing fields.
func Match(expected, observed Signature) Result {
	var diffs []string
	if expected.CommitSHA != observed.CommitSHA {
		diffs = append(diffs, fmt.Sprintf("commit: expected %s, observed %s", expected.CommitSHA, observed.CommitSHA))
	}
	if expected.Operation != observed.Operation {
		diffs = append(diffs, fmt.Sprintf("operation: expected %q, observed %q", expected.Operation, observed.Operation))
	}
	if expected.OutcomeClass != observed.OutcomeClass {
		diffs = append(diffs, fmt.Sprintf("outcome_class: expected %s, observed %s", expected.OutcomeClass, observed.OutcomeClass))
	}
	if len(diffs) > 0 {
		return Result{Status: Mismatched, Differences: diffs}
	}

	if !hasStackEvidence(expected) || !hasStackEvidence(observed) {
		return Result{Status: Ambiguous, Differences: []string{
			"same commit, operation and outcome class, but stack evidence is missing, so different defects cannot be told apart",
		}}
	}

	if expected.ErrorType != observed.ErrorType {
		diffs = append(diffs, fmt.Sprintf("error_type: expected %q, observed %q", expected.ErrorType, observed.ErrorType))
	}
	if !slices.Equal(expected.AppFrames, observed.AppFrames) {
		diffs = append(diffs, fmt.Sprintf("app_frames: expected %v, observed %v", expected.AppFrames, observed.AppFrames))
	}
	if expected.Location != observed.Location {
		diffs = append(diffs, fmt.Sprintf("location: expected %s:%d, observed %s:%d",
			expected.Location.File, expected.Location.Line, observed.Location.File, observed.Location.Line))
	}
	for table, want := range expected.ObservableEffects {
		if got, ok := observed.ObservableEffects[table]; !ok || got != want {
			diffs = append(diffs, fmt.Sprintf("effects[%s]: expected %q, observed %q", table, want, got))
		}
	}
	if len(diffs) > 0 {
		return Result{Status: Mismatched, Differences: diffs}
	}
	return Result{Status: Matched}
}
