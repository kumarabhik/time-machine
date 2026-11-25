package manifest

import (
	"fmt"
	"sort"
	"strings"
)

// Input statuses (§33.11).
const (
	StatusCaptured  = "CAPTURED"
	StatusInferred  = "INFERRED"
	StatusSynthetic = "SYNTHETIC"
	StatusRedacted  = "REDACTED"
	StatusMissing   = "MISSING"
)

// Fidelity levels (§2.2).
const (
	FidelityHigh        = "HIGH"
	FidelityApproximate = "APPROXIMATE"
	FidelityForensic    = "FORENSIC"
)

// InputRecord is one manifest input and how trustworthy it is.
type InputRecord struct {
	Status   string `json:"status"`
	Required bool   `json:"required"`
	// OnCodePath means the failing code path reads this input, so a non-captured value can change
	// behavior. Required inputs are always treated as on the code path.
	OnCodePath bool `json:"on_code_path,omitempty"`
	// BehaviorPreserved applies to REDACTED inputs: true when redaction kept the properties the code
	// depends on (consistent pseudonyms, same type and range, §33.13). Not serialized: it is folded
	// into the status rules below and listed under redacted_fields.
	BehaviorPreserved bool   `json:"-"`
	Source            string `json:"source,omitempty"`
}

// Reason explains one input's effect on fidelity.
type Reason struct {
	Input  string `json:"input"`
	Status string `json:"status"`
	Effect string `json:"effect"` // "blocks replay" | "lowers fidelity"
}

func (r InputRecord) onPath() bool { return r.Required || r.OnCodePath }

// Assess derives fidelity from input statuses (rules: SYSTEMS.md DEC-016).
//
//   - A required input that is MISSING → FORENSIC (no replay-validation claim is possible).
//   - Any on-code-path input that is INFERRED, SYNTHETIC, MISSING, or REDACTED without preserved
//     behavior → APPROXIMATE (failure reproduced in an approximate environment, assumptions disclosed).
//   - Otherwise → HIGH. Inputs off the code path never lower fidelity.
func Assess(inputs map[string]InputRecord) (string, []Reason) {
	names := make([]string, 0, len(inputs))
	for n := range inputs {
		names = append(names, n)
	}
	sort.Strings(names)

	fidelity := FidelityHigh
	var reasons []Reason
	for _, n := range names {
		in := inputs[n]
		switch {
		case in.Required && in.Status == StatusMissing:
			fidelity = FidelityForensic
			reasons = append(reasons, Reason{Input: n, Status: in.Status, Effect: "blocks replay"})
		case in.onPath() && lowers(in):
			if fidelity == FidelityHigh {
				fidelity = FidelityApproximate
			}
			reasons = append(reasons, Reason{Input: n, Status: in.Status, Effect: "lowers fidelity"})
		}
	}
	return fidelity, reasons
}

func lowers(in InputRecord) bool {
	switch in.Status {
	case StatusInferred, StatusSynthetic, StatusMissing:
		return true
	case StatusRedacted:
		return !in.BehaviorPreserved
	default:
		return false
	}
}

// Feasibility is the pre-sandbox report (§33.11, contracts FeasibilityReport).
type Feasibility struct {
	Fidelity             string   `json:"fidelity"`
	CanReplay            bool     `json:"can_replay"`
	RequiresConfirmation bool     `json:"requires_confirmation"`
	Message              string   `json:"message"`
	Reasons              []Reason `json:"reasons"`
}

// Analyze builds the feasibility report shown before any sandbox starts. APPROXIMATE replays need
// an explicit "proceed" (allow_approximate_replay or a context submission); FORENSIC cannot replay.
func Analyze(inputs map[string]InputRecord) Feasibility {
	fidelity, reasons := Assess(inputs)
	f := Feasibility{Fidelity: fidelity, CanReplay: fidelity != FidelityForensic, Reasons: reasons}
	f.RequiresConfirmation = fidelity == FidelityApproximate
	switch fidelity {
	case FidelityHigh:
		f.Message = "HIGH: all inputs on the failing code path were captured"
	case FidelityApproximate:
		f.Message = fmt.Sprintf("APPROXIMATE: %s; provide them or proceed explicitly", describe(reasons, "lowers fidelity"))
	default:
		f.Message = fmt.Sprintf("FORENSIC: %s; provide them to replay (forensic report only until then)", describe(reasons, "blocks replay"))
	}
	return f
}

func describe(reasons []Reason, effect string) string {
	var parts []string
	for _, r := range reasons {
		if r.Effect == effect {
			parts = append(parts, fmt.Sprintf("%s is %s", r.Input, r.Status))
		}
	}
	return strings.Join(parts, ", ")
}
