// Package bisect finds the first commit where an incident fails (design §24.1, P2-03): a binary
// search over the first-parent commits between a good commit and the incident's commit, replaying
// the investigation's pinned scenario on each tested commit. A commit that cannot be judged (it does
// not build, its migrations differ, it fails differently, or its repeats disagree) is skipped and
// reported, never guessed.
package bisect

import (
	"fmt"
	"strings"
)

// Outcome of one tested commit.
type Outcome string

const (
	Pass         Outcome = "PASS"          // the incident's failure is gone
	Fail         Outcome = "FAIL"          // the incident's strict signature, only the commit swapped
	OtherFailure Outcome = "OTHER_FAILURE" // fails, but not as the incident: cannot tell, skipped
	Incompatible Outcome = "INCOMPATIBLE"  // does not build, or its migrations differ: not judged, skipped
	Flaky        Outcome = "FLAKY"         // the repeats disagree: skipped
)

var outcomes = map[Outcome]bool{Pass: true, Fail: true, OtherFailure: true, Incompatible: true, Flaky: true}

// Bisect statuses.
const (
	StatusRunning      = "RUNNING"
	StatusFound        = "FOUND"        // LastGood and FirstBad are adjacent and both observed
	StatusInconclusive = "INCONCLUSIVE" // Candidates holds every commit that may be the first failing one
	StatusFailed       = "FAILED"       // infrastructure failure
)

// Limits. A range of MaxRange commits needs at most 1 + 8 steps without skips; MaxSteps leaves room
// for skips. Both are in the contract (range_size, step) and the migration.
const (
	MaxRange = 256
	MaxSteps = 16
)

// Decision is what the search does next. Positions index the range: 0 is the good commit, n-1 the
// incident's commit (FAIL by its MATCHED baseline, never tested again).
type Decision struct {
	Done       bool
	Test       int // the position to test next, when not Done
	Status     string
	LastGood   int   // FOUND
	FirstBad   int   // FOUND
	Candidates []int // INCONCLUSIVE, oldest first; empty when the good commit itself did not pass
	Reason     string
}

// Next decides the next step from the outcomes so far (position -> outcome) and the number of steps
// taken. The good commit is verified first. Then the boundary is the highest PASS below the lowest
// FAIL, and the next commit tested is the untested one nearest the middle of that boundary (the
// lower one on a tie). When nothing is left to test, adjacent ends are FOUND; otherwise the skipped
// commits keep the answer open and the bisect is INCONCLUSIVE.
func Next(n int, tested map[int]Outcome, steps, maxSteps int) (Decision, error) {
	if n < 2 || n > MaxRange {
		return Decision{}, fmt.Errorf("bisect: range of %d commits, want 2 to %d", n, MaxRange)
	}
	if steps < 0 || maxSteps < 1 {
		return Decision{}, fmt.Errorf("bisect: %d steps of at most %d", steps, maxSteps)
	}
	for p, o := range tested {
		if p < 0 || p >= n-1 {
			return Decision{}, fmt.Errorf("bisect: position %d is not testable in a range of %d", p, n)
		}
		if !outcomes[o] {
			return Decision{}, fmt.Errorf("bisect: unknown outcome %q", o)
		}
	}

	good, ok := tested[0]
	switch {
	case !ok && steps >= maxSteps:
		return Decision{Done: true, Status: StatusInconclusive, Reason: "the step limit was reached before the good commit was verified"}, nil
	case !ok:
		return Decision{Test: 0}, nil
	case good != Pass:
		return Decision{Done: true, Status: StatusInconclusive,
			Reason: fmt.Sprintf("the good commit does not pass (%s), so there is no known good boundary", good)}, nil
	}

	hi := n - 1
	for p, o := range tested {
		if o == Fail && p < hi {
			hi = p
		}
	}
	lo := 0
	for p, o := range tested {
		if o == Pass && p > lo && p < hi {
			lo = p
		}
	}
	mid := (lo + hi) / 2
	best := -1
	var skipped []string
	for p := lo + 1; p < hi; p++ {
		if o, done := tested[p]; done {
			skipped = append(skipped, fmt.Sprintf("position %d %s", p, o))
			continue
		}
		if best < 0 || abs(p-mid) < abs(best-mid) {
			best = p
		}
	}

	if best < 0 {
		if hi == lo+1 {
			return Decision{Done: true, Status: StatusFound, LastGood: lo, FirstBad: hi,
				Reason: fmt.Sprintf("position %d passes and position %d fails", lo, hi)}, nil
		}
		return Decision{Done: true, Status: StatusInconclusive, Candidates: span(lo+1, hi),
			Reason: "every commit between the last pass and the first failure was skipped: " + strings.Join(skipped, ", ")}, nil
	}
	if steps >= maxSteps {
		return Decision{Done: true, Status: StatusInconclusive, Candidates: span(lo+1, hi),
			Reason: fmt.Sprintf("the step limit (%d) was reached with commits still untested", maxSteps)}, nil
	}
	return Decision{Test: best}, nil
}

func span(from, to int) []int {
	out := make([]int, 0, to-from+1)
	for p := from; p <= to; p++ {
		out = append(out, p)
	}
	return out
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
