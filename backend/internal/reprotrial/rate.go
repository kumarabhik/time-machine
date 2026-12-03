// Package reprotrial holds flaky-failure repeated trials (design FR32, §35.3, §35.4, roadmap
// P2-08): the investigation's pinned baseline scenario is replayed n times, each in a fresh sandbox
// and database clone, and the result is how often the incident's strict failure signature
// occurred, as k of n with an exact 95% interval.
//
// A trial is a report. It never changes the investigation's state, reproduction status or verdict.
package reprotrial

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// RunStatus is one run's outcome against the strict signature, or Errored when the run produced no
// observation (an infrastructure failure).
type RunStatus string

// Run statuses (contract ReproductionTrialRun.status).
const (
	Queued     RunStatus = "QUEUED"
	Matched    RunStatus = "MATCHED"
	Mismatched RunStatus = "MISMATCHED"
	Ambiguous  RunStatus = "AMBIGUOUS"
	Errored    RunStatus = "ERROR"
)

// Classification sums a completed trial up (contract ReproductionTrial.classification).
type Classification string

// Classifications.
const (
	EveryRun      Classification = "REPRODUCED_EVERY_RUN"
	Intermittent  Classification = "INTERMITTENT"
	NotReproduced Classification = "NOT_REPRODUCED"
	Undetermined  Classification = "UNDETERMINED"
)

// Rate is k of n with its interval (contract ReproductionRate).
type Rate struct {
	Reproduced int     `json:"reproduced"`
	Observed   int     `json:"observed"`
	Lower      float64 `json:"lower"`
	Upper      float64 `json:"upper"`
	Confidence float64 `json:"confidence"`
	Method     string  `json:"method"`
}

// Summary is a completed trial's result.
type Summary struct {
	Classification Classification `json:"classification"`
	Rate           *Rate          `json:"rate,omitempty"`
	Errors         int            `json:"infrastructure_errors"`
	Statement      string         `json:"statement"`
}

const alpha = 0.05

// ClopperPearson returns the two-sided 95% exact interval for k successes in n trials (§35.4).
// The lower bound solves P(X >= k | p) = alpha/2 and the upper bound P(X <= k | p) = alpha/2; both
// tails are monotone in p, so bisection finds them to well under 1e-12.
func ClopperPearson(k, n int) (lower, upper float64) {
	if n <= 0 || k < 0 || k > n {
		return 0, 1
	}
	lower, upper = 0, 1
	if k > 0 {
		lower = solve(func(p float64) float64 { return 1 - cdf(k-1, n, p) }, true)
	}
	if k < n {
		upper = solve(func(p float64) float64 { return cdf(k, n, p) }, false)
	}
	return lower, upper
}

// solve finds p in [0, 1] with f(p) = alpha/2; f is increasing in p when increasing is true.
func solve(f func(float64) float64, increasing bool) float64 {
	lo, hi := 0.0, 1.0
	for range 200 {
		mid := (lo + hi) / 2
		if (f(mid) < alpha/2) == increasing {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2
}

// cdf is P(X <= k) for X ~ Binomial(n, p).
func cdf(k, n int, p float64) float64 {
	sum := 0.0
	for i := 0; i <= k; i++ {
		sum += math.Exp(lchoose(n, i) + float64(i)*math.Log(p) + float64(n-i)*math.Log1p(-p))
	}
	return min(sum, 1)
}

func lchoose(n, k int) float64 {
	a, _ := math.Lgamma(float64(n + 1))
	b, _ := math.Lgamma(float64(k + 1))
	c, _ := math.Lgamma(float64(n - k + 1))
	return a - b - c
}

// Summarize turns the runs of a completed trial into its result. Only MATCHED is a reproduction
// (fail closed: an ambiguous run is observed but not reproduced). An ERROR run produced no
// observation, so it is left out of n and named; it is never counted as "not reproduced".
func Summarize(runs []RunStatus) Summary {
	var k, observed, ambiguous, errs int
	for _, r := range runs {
		switch r {
		case Matched:
			k++
			observed++
		case Mismatched:
			observed++
		case Ambiguous:
			ambiguous++
			observed++
		default:
			errs++
		}
	}
	s := Summary{Errors: errs}
	var b strings.Builder
	if observed == 0 {
		s.Classification = Undetermined
		b.WriteString("No run produced an observation, so nothing can be said about how often the failure occurs.")
	} else {
		lo, hi := ClopperPearson(k, observed)
		s.Rate = &Rate{Reproduced: k, Observed: observed, Lower: math.Floor(lo*1000) / 1000, Upper: math.Ceil(hi*1000) / 1000,
			Confidence: 1 - alpha, Method: "clopper-pearson"}
		fmt.Fprintf(&b, "Reproduced %d of %d runs (95%% interval %s to %s).", k, observed, percent(s.Rate.Lower), percent(s.Rate.Upper))
		switch {
		case k == observed:
			s.Classification = EveryRun
			b.WriteString(" Rarer non-reproduction can be missed.")
		case k == 0:
			s.Classification = NotReproduced
		default:
			s.Classification = Intermittent
			b.WriteString(" The failure is intermittent: a single replay can miss it.")
		}
		if ambiguous > 0 {
			fmt.Fprintf(&b, " %s ambiguous and is counted as not reproduced.", runs1(ambiguous, "was", "were"))
		}
	}
	if errs > 0 {
		fmt.Fprintf(&b, " %s could not run (infrastructure) and %s not counted.", runs1(errs, "", ""), isAre(errs))
	}
	s.Statement = strings.ReplaceAll(b.String(), "  ", " ")
	return s
}

func runs1(n int, one, many string) string {
	word, verb := "runs", many
	if n == 1 {
		word, verb = "run", one
	}
	if verb == "" {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %s %s", n, word, verb)
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func percent(v float64) string {
	return strconv.FormatFloat(math.Round(v*1000)/10, 'f', -1, 64) + "%"
}
