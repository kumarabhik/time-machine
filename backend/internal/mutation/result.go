package mutation

import (
	"fmt"
	"slices"

	"timemachine/backend/internal/reprotrial"
)

// Outcomes of one mutant (contract MutationOutcome).
const (
	OutcomeKilled       = "KILLED"       // at least one visible case failed on the mutant
	OutcomeSurvived     = "SURVIVED"     // every visible case passed on the mutant
	OutcomeBuildError   = "BUILD_ERROR"  // the mutant does not compile; it says nothing about the tests
	OutcomeInconclusive = "INCONCLUSIVE" // a case ended ERROR, MISSING or nondeterministic and none failed cleanly
	OutcomeNotRun       = "NOT_RUN"      // the time budget or the sandbox admission stopped the run first
)

// Suites that can kill a mutant. The sealed holdouts are never run for a mutation report.
const (
	SuiteReplay      = "replay"
	SuiteProtected   = "protected"
	SuiteAdversarial = "adversarial" // the Prosecutor's cases
)

// MutantResult is one mutant and what happened to it.
type MutantResult struct {
	ID          string   `json:"id"`
	Path        string   `json:"path"`
	Line        int      `json:"line"`
	Operator    string   `json:"operator"`
	Original    string   `json:"original"`
	Replacement string   `json:"replacement"`
	Outcome     string   `json:"outcome"`
	KilledBy    []string `json:"killed_by"`    // suites with a failing case
	FailedCases []string `json:"failed_cases"` // visible case IDs that failed, at most 10
	Detail      string   `json:"detail,omitempty"`
}

// Rate is k of n with its exact 95% interval.
type Rate struct {
	Killed     int     `json:"killed"`
	Evaluated  int     `json:"evaluated"`
	Lower      float64 `json:"lower"`
	Upper      float64 `json:"upper"`
	Confidence float64 `json:"confidence"`
	Method     string  `json:"method"`
}

// Summary is the report's headline. It describes the tests; it is never a verdict.
type Summary struct {
	Mutants      int `json:"mutants"`
	Evaluated    int `json:"evaluated"` // killed + survived
	Killed       int `json:"killed"`
	Survived     int `json:"survived"`
	BuildErrors  int `json:"build_errors"`
	Inconclusive int `json:"inconclusive"`
	NotRun       int `json:"not_run"`
	// KilledWithoutProsecutor counts mutants the replay or protected suite failed.
	KilledWithoutProsecutor int `json:"killed_without_prosecutor"`
	// KilledByProsecutor counts mutants at least one Prosecutor case failed; KilledOnlyByProsecutor
	// the ones no other suite failed.
	KilledByProsecutor     int      `json:"killed_by_prosecutor"`
	KilledOnlyByProsecutor int      `json:"killed_only_by_prosecutor"`
	Rate                   *Rate    `json:"rate"`
	RateWithoutProsecutor  *Rate    `json:"rate_without_prosecutor"`
	Statement              string   `json:"statement"`
	Assumptions            []string `json:"assumptions"`
}

func rate(k, n int) *Rate {
	if n == 0 {
		return nil
	}
	lo, hi := reprotrial.ClopperPearson(k, n)
	return &Rate{Killed: k, Evaluated: n, Lower: lo, Upper: hi, Confidence: 0.95, Method: "clopper-pearson"}
}

func pct(v float64) string { return fmt.Sprintf("%.0f%%", v*100) }

// Summarize counts the mutants. baselineOK says the proven patch itself passed every visible case:
// without it no kill means anything, so no rate is reported.
func Summarize(baselineOK bool, ms []MutantResult) Summary {
	s := Summary{Mutants: len(ms), Assumptions: []string{
		"A mutant that survives may behave exactly like the original code (an equivalent mutant); a survivor is a lead to read, not proof that a test is weak.",
		"Only the visible cases ran: the replay case, the protected suite and the Prosecutor's accepted cases. The sealed holdouts were not used.",
		"The mutants are a small, fixed-order sample of simple faults in the files the Defense may edit, not all possible faults.",
		"This report describes the tests. It never changes a verdict, and the Judge did not use it.",
	}}
	for _, m := range ms {
		switch m.Outcome {
		case OutcomeKilled:
			s.Killed++
			existing := slices.Contains(m.KilledBy, SuiteReplay) || slices.Contains(m.KilledBy, SuiteProtected)
			pros := slices.Contains(m.KilledBy, SuiteAdversarial)
			if existing {
				s.KilledWithoutProsecutor++
			}
			if pros {
				s.KilledByProsecutor++
				if !existing {
					s.KilledOnlyByProsecutor++
				}
			}
		case OutcomeSurvived:
			s.Survived++
		case OutcomeBuildError:
			s.BuildErrors++
		case OutcomeInconclusive:
			s.Inconclusive++
		case OutcomeNotRun:
			s.NotRun++
		}
	}
	s.Evaluated = s.Killed + s.Survived
	switch {
	case !baselineOK:
		s.Killed, s.Survived, s.Evaluated = 0, 0, 0
		s.KilledWithoutProsecutor, s.KilledByProsecutor, s.KilledOnlyByProsecutor = 0, 0, 0
		s.Statement = "The patched code itself failed a visible case, so no mutant result means anything and none is reported."
	case s.Evaluated == 0:
		s.Statement = "No mutant could be evaluated (build errors, inconclusive runs or runs that did not start), so there is no kill rate."
	default:
		s.Rate = rate(s.Killed, s.Evaluated)
		s.RateWithoutProsecutor = rate(s.KilledWithoutProsecutor, s.Evaluated)
		s.Statement = fmt.Sprintf("%d of %d evaluated mutants were failed by at least one visible case (95%% exact interval %s to %s). "+
			"The replay and protected suites alone failed %d of %d; the Prosecutor's cases failed %d, and %d of those no other suite failed. "+
			"%d survived. A survivor may be an equivalent mutant; the sealed holdouts were not run.",
			s.Killed, s.Evaluated, pct(s.Rate.Lower), pct(s.Rate.Upper),
			s.KilledWithoutProsecutor, s.Evaluated, s.KilledByProsecutor, s.KilledOnlyByProsecutor, s.Survived)
	}
	return s
}
