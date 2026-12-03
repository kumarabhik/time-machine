package reprotrial_test

import (
	"math"
	"strings"
	"testing"
	"testing/quick"

	"timemachine/backend/internal/reprotrial"
)

// Two-sided 95% Clopper-Pearson bounds. The zero-event rows are design §35.4's table; the others
// are the textbook values (Beta quantiles), to 4 decimals.
func TestClopperPearsonKnownValues(t *testing.T) {
	cases := []struct {
		k, n         int
		lower, upper float64
	}{
		{0, 7, 0, 0.4096},
		{0, 10, 0, 0.3085},
		{0, 15, 0, 0.2180},
		{7, 10, 0.3475, 0.9333},
		{1, 3, 0.0084, 0.9057},
		{10, 10, 0.6915, 1},
		{5, 5, 0.4782, 1},
	}
	for _, c := range cases {
		lo, hi := reprotrial.ClopperPearson(c.k, c.n)
		if math.Abs(lo-c.lower) > 0.0001 || math.Abs(hi-c.upper) > 0.0001 {
			t.Errorf("%d of %d: [%.4f, %.4f], want [%.4f, %.4f]", c.k, c.n, lo, hi, c.lower, c.upper)
		}
	}
}

// The interval always contains the observed rate, stays in [0, 1], and k and n-k mirror each other.
func TestClopperPearsonProperties(t *testing.T) {
	prop := func(a, b uint8) bool {
		n := int(a%20) + 1
		k := int(b) % (n + 1)
		lo, hi := reprotrial.ClopperPearson(k, n)
		mlo, mhi := reprotrial.ClopperPearson(n-k, n)
		p := float64(k) / float64(n)
		return lo >= 0 && hi <= 1 && lo <= p && p <= hi && math.Abs(lo-(1-mhi)) < 1e-9 && math.Abs(hi-(1-mlo)) < 1e-9
	}
	if err := quick.Check(prop, &quick.Config{MaxCount: 500}); err != nil {
		t.Fatal(err)
	}
}

func TestSummarize(t *testing.T) {
	m, mm, a, e := reprotrial.Matched, reprotrial.Mismatched, reprotrial.Ambiguous, reprotrial.Errored
	cases := []struct {
		name           string
		runs           []reprotrial.RunStatus
		class          reprotrial.Classification
		k, n, errs     int
		statement      []string // substrings
		noRate         bool
		roundedOutward bool
	}{
		{"every run", []reprotrial.RunStatus{m, m, m, m, m}, reprotrial.EveryRun, 5, 5, 0,
			[]string{"Reproduced 5 of 5 runs", "47.8% to 100%", "Rarer non-reproduction can be missed"}, false, true},
		{"intermittent", []reprotrial.RunStatus{m, mm, m, m, m, m, mm, m, mm, m}, reprotrial.Intermittent, 7, 10, 0,
			[]string{"Reproduced 7 of 10 runs", "34.7% to 93.4%", "intermittent"}, false, true},
		{"never", []reprotrial.RunStatus{mm, mm, mm}, reprotrial.NotReproduced, 0, 3, 0,
			[]string{"Reproduced 0 of 3 runs", "0% to 70.8%"}, false, true},
		// An ambiguous run is not a reproduction (fail closed), but it was observed, so it counts.
		{"ambiguous counts as observed, not reproduced", []reprotrial.RunStatus{m, a}, reprotrial.Intermittent, 1, 2, 0,
			[]string{"Reproduced 1 of 2 runs", "1 run was ambiguous"}, false, true},
		// An infrastructure error is not evidence about the failure: it is left out of n and named.
		{"errors are left out and named", []reprotrial.RunStatus{m, e, m}, reprotrial.EveryRun, 2, 2, 1,
			[]string{"Reproduced 2 of 2 runs", "1 run could not run (infrastructure) and is not counted"}, false, true},
		{"nothing observed", []reprotrial.RunStatus{e, e}, reprotrial.Undetermined, 0, 0, 2,
			[]string{"No run produced an observation", "2 runs could not run"}, true, false},
	}
	for _, c := range cases {
		s := reprotrial.Summarize(c.runs)
		if s.Classification != c.class || s.Errors != c.errs {
			t.Errorf("%s: %s with %d errors, want %s and %d", c.name, s.Classification, s.Errors, c.class, c.errs)
		}
		if c.noRate != (s.Rate == nil) {
			t.Errorf("%s: rate %+v", c.name, s.Rate)
		}
		if s.Rate != nil {
			if s.Rate.Reproduced != c.k || s.Rate.Observed != c.n || s.Rate.Confidence != 0.95 || s.Rate.Method != "clopper-pearson" {
				t.Errorf("%s: rate %+v, want %d of %d", c.name, s.Rate, c.k, c.n)
			}
			// Stored bounds are rounded outward, so the interval never claims more than it knows.
			lo, hi := reprotrial.ClopperPearson(c.k, c.n)
			if s.Rate.Lower > lo || s.Rate.Upper < hi || hi-lo > s.Rate.Upper-s.Rate.Lower+0.002 {
				t.Errorf("%s: stored [%v, %v] does not contain [%v, %v] to 3 decimals", c.name, s.Rate.Lower, s.Rate.Upper, lo, hi)
			}
		}
		for _, want := range c.statement {
			if !strings.Contains(s.Statement, want) {
				t.Errorf("%s: statement %q lacks %q", c.name, s.Statement, want)
			}
		}
	}
}
