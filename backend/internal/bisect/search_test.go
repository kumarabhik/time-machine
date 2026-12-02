package bisect

import (
	"math/rand"
	"slices"
	"testing"
)

func next(t *testing.T, n int, tested map[int]Outcome, steps, maxSteps int) Decision {
	t.Helper()
	d, err := Next(n, tested, steps, maxSteps)
	if err != nil {
		t.Fatalf("Next(%d, %v): %v", n, tested, err)
	}
	return d
}

func TestNextWalksTheRange(t *testing.T) {
	cases := []struct {
		name   string
		n      int
		tested map[int]Outcome
		want   Decision
	}{
		{"the good commit is verified first", 4, nil, Decision{Test: 0}},
		{"adjacent range: only the good commit to verify", 2, nil, Decision{Test: 0}},
		{"adjacent range verified", 2, map[int]Outcome{0: Pass}, Decision{Done: true, Status: StatusFound, LastGood: 0, FirstBad: 1}},
		{"midpoint rounds down", 4, map[int]Outcome{0: Pass}, Decision{Test: 1}},
		{"fail at the midpoint ends it", 4, map[int]Outcome{0: Pass, 1: Fail}, Decision{Done: true, Status: StatusFound, LastGood: 0, FirstBad: 1}},
		{"pass at the midpoint moves up", 4, map[int]Outcome{0: Pass, 1: Pass}, Decision{Test: 2}},
		{"the incident commit is the first failing one", 4, map[int]Outcome{0: Pass, 1: Pass, 2: Pass}, Decision{Done: true, Status: StatusFound, LastGood: 2, FirstBad: 3}},
		{"a skipped midpoint: the nearest untested, lower on a tie", 5, map[int]Outcome{0: Pass, 2: Incompatible}, Decision{Test: 1}},
		{"skip then pass", 5, map[int]Outcome{0: Pass, 2: Incompatible, 1: Pass}, Decision{Test: 3}},
		{"a skip inside the final pair is inconclusive", 5, map[int]Outcome{0: Pass, 2: Incompatible, 1: Pass, 3: Fail},
			Decision{Done: true, Status: StatusInconclusive, Candidates: []int{2, 3}}},
		{"every commit between skipped", 3, map[int]Outcome{0: Pass, 1: Flaky},
			Decision{Done: true, Status: StatusInconclusive, Candidates: []int{1, 2}}},
		{"another failure is skipped too", 3, map[int]Outcome{0: Pass, 1: OtherFailure},
			Decision{Done: true, Status: StatusInconclusive, Candidates: []int{1, 2}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := next(t, c.n, c.tested, len(c.tested), MaxSteps)
			got.Reason = ""
			if !equal(got, c.want) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func equal(a, b Decision) bool {
	return a.Done == b.Done && a.Test == b.Test && a.Status == b.Status && a.LastGood == b.LastGood &&
		a.FirstBad == b.FirstBad && slices.Equal(a.Candidates, b.Candidates)
}

// The good commit is checked, never assumed: anything but PASS ends the bisect without a boundary.
func TestNextGoodCommitThatDoesNotPass(t *testing.T) {
	for _, o := range []Outcome{Fail, OtherFailure, Incompatible, Flaky} {
		d := next(t, 6, map[int]Outcome{0: o}, 1, MaxSteps)
		if !d.Done || d.Status != StatusInconclusive || len(d.Candidates) != 0 || d.Reason == "" {
			t.Fatalf("%s: %+v", o, d)
		}
	}
}

func TestNextStopsAtTheStepLimit(t *testing.T) {
	d := next(t, 10, map[int]Outcome{0: Pass, 4: Pass}, 2, 2)
	if !d.Done || d.Status != StatusInconclusive || !slices.Equal(d.Candidates, []int{5, 6, 7, 8, 9}) || d.Reason == "" {
		t.Fatalf("%+v", d)
	}
	// The limit does not stop a bisect that is already decided.
	d = next(t, 2, map[int]Outcome{0: Pass}, 1, 1)
	if d.Status != StatusFound {
		t.Fatalf("%+v", d)
	}
}

func TestNextRefusesBadInput(t *testing.T) {
	for _, c := range []struct {
		name   string
		n      int
		tested map[int]Outcome
		steps  int
		max    int
	}{
		{"one commit", 1, nil, 0, MaxSteps},
		{"zero commits", 0, nil, 0, MaxSteps},
		{"negative size", -1, nil, 0, MaxSteps},
		{"over the range limit", MaxRange + 1, nil, 0, MaxSteps},
		{"a position below the range", 4, map[int]Outcome{-1: Pass}, 1, MaxSteps},
		{"the incident commit tested", 4, map[int]Outcome{3: Fail}, 1, MaxSteps},
		{"a position past the range", 4, map[int]Outcome{4: Pass}, 1, MaxSteps},
		{"an unknown outcome", 4, map[int]Outcome{0: "MAYBE"}, 1, MaxSteps},
		{"negative steps", 4, nil, -1, MaxSteps},
		{"zero step limit", 4, nil, 0, 0},
	} {
		if _, err := Next(c.n, c.tested, c.steps, c.max); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
	if _, err := Next(MaxRange, nil, 0, MaxSteps); err != nil {
		t.Fatalf("the largest range: %v", err)
	}
}

// The search is a binary search: for every first failing commit in the largest range it finds that
// commit within 1 + ceil(log2(range)) steps, the first one verifying the good commit.
func TestNextFindsEveryBoundaryInLogarithmicSteps(t *testing.T) {
	n := MaxRange
	for first := 1; first < n; first++ {
		tested := map[int]Outcome{}
		steps := 0
		for {
			d := next(t, n, tested, steps, MaxSteps)
			if d.Done {
				if d.Status != StatusFound || d.FirstBad != first || d.LastGood != first-1 {
					t.Fatalf("first %d: %+v", first, d)
				}
				break
			}
			tested[d.Test] = truth(d.Test, first)
			steps++
		}
		if steps > 9 {
			t.Fatalf("first %d took %d steps", first, steps)
		}
	}
}

func truth(pos, first int) Outcome {
	if pos < first {
		return Pass
	}
	return Fail
}

// Property: with commits skipped at random (seeded), a FOUND bisect names the true boundary and an
// INCONCLUSIVE one lists the true first failing commit among its candidates. Never a wrong answer.
func TestNextNeverGuessesWithSkips(t *testing.T) {
	rng := rand.New(rand.NewSource(20261202))
	skips := []Outcome{OtherFailure, Incompatible, Flaky}
	for i := 0; i < 2000; i++ {
		n := 2 + rng.Intn(60)
		first := 1 + rng.Intn(n-1)
		skipped := map[int]Outcome{}
		for p := 1; p < n-1; p++ {
			if rng.Intn(4) == 0 {
				skipped[p] = skips[rng.Intn(len(skips))]
			}
		}
		tested := map[int]Outcome{}
		steps := 0
		var d Decision
		for {
			d = next(t, n, tested, steps, MaxSteps)
			if d.Done {
				break
			}
			if _, done := tested[d.Test]; done {
				t.Fatalf("position %d tested twice", d.Test)
			}
			if o, ok := skipped[d.Test]; ok {
				tested[d.Test] = o
			} else {
				tested[d.Test] = truth(d.Test, first)
			}
			steps++
		}
		switch d.Status {
		case StatusFound:
			if d.FirstBad != first || d.LastGood != first-1 {
				t.Fatalf("n %d first %d skipped %v: FOUND %+v", n, first, skipped, d)
			}
		case StatusInconclusive:
			if !slices.Contains(d.Candidates, first) {
				t.Fatalf("n %d first %d skipped %v: candidates %v miss the truth", n, first, skipped, d.Candidates)
			}
		default:
			t.Fatalf("status %q", d.Status)
		}
	}
}
