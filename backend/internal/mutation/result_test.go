package mutation_test

import (
	"strings"
	"testing"

	"timemachine/backend/internal/mutation"
)

func killed(id string, by ...string) mutation.MutantResult {
	return mutation.MutantResult{ID: id, Outcome: mutation.OutcomeKilled, KilledBy: by}
}

func other(id, outcome string) mutation.MutantResult {
	return mutation.MutantResult{ID: id, Outcome: outcome}
}

func TestSummarize_CountsWhoKilledWhatAndNeverCountsWhatWasNotEvaluated(t *testing.T) {
	s := mutation.Summarize(true, []mutation.MutantResult{
		killed("M1", "protected"), killed("M2", "adversarial"), killed("M3", "protected", "adversarial"),
		killed("M4", "replay"), other("M5", mutation.OutcomeSurvived), other("M6", mutation.OutcomeBuildError),
	})
	if s.Mutants != 6 || s.Evaluated != 5 || s.Killed != 4 || s.Survived != 1 || s.BuildErrors != 1 || s.Inconclusive != 0 || s.NotRun != 0 {
		t.Fatalf("counts %+v", s)
	}
	if s.KilledWithoutProsecutor != 3 || s.KilledByProsecutor != 2 || s.KilledOnlyByProsecutor != 1 {
		t.Errorf("who killed: without %d, prosecutor %d, only prosecutor %d", s.KilledWithoutProsecutor, s.KilledByProsecutor, s.KilledOnlyByProsecutor)
	}
	if s.Rate == nil || s.Rate.Killed != 4 || s.Rate.Evaluated != 5 || s.Rate.Lower <= 0 || s.Rate.Upper >= 1 || s.Rate.Lower >= s.Rate.Upper || s.Rate.Confidence != 0.95 {
		t.Errorf("rate %+v", s.Rate)
	}
	if s.RateWithoutProsecutor == nil || s.RateWithoutProsecutor.Killed != 3 || s.RateWithoutProsecutor.Evaluated != 5 {
		t.Errorf("rate without the Prosecutor %+v", s.RateWithoutProsecutor)
	}
	for _, want := range []string{"4 of 5", "95%", "3 of 5", "survived", "equivalent", "holdout"} {
		if !strings.Contains(strings.ToLower(s.Statement), strings.ToLower(want)) {
			t.Errorf("statement lacks %q: %s", want, s.Statement)
		}
	}
}

func TestSummarize_InconclusiveAndNotRunAreNeitherKilledNorSurvived(t *testing.T) {
	s := mutation.Summarize(true, []mutation.MutantResult{
		killed("M1", "protected"), other("M2", mutation.OutcomeInconclusive), other("M3", mutation.OutcomeNotRun), other("M4", mutation.OutcomeSurvived),
	})
	if s.Evaluated != 2 || s.Killed != 1 || s.Survived != 1 || s.Inconclusive != 1 || s.NotRun != 1 {
		t.Fatalf("%+v", s)
	}
}

func TestSummarize_WithNothingEvaluatedThereIsNoRate(t *testing.T) {
	for name, ms := range map[string][]mutation.MutantResult{
		"no mutants":       nil,
		"only build error": {other("M1", mutation.OutcomeBuildError)},
	} {
		s := mutation.Summarize(true, ms)
		if s.Rate != nil || s.RateWithoutProsecutor != nil || s.Evaluated != 0 {
			t.Errorf("%s: %+v", name, s)
		}
		if !strings.Contains(s.Statement, "No mutant") {
			t.Errorf("%s: statement %q", name, s.Statement)
		}
	}
}

func TestSummarize_AFailingBaselineMakesEveryKillMeaningless(t *testing.T) {
	s := mutation.Summarize(false, []mutation.MutantResult{other("M1", mutation.OutcomeNotRun)})
	if s.Rate != nil || !strings.Contains(s.Statement, "itself failed") {
		t.Fatalf("%+v", s)
	}
}

func TestSummarize_ASurvivorIsNeverCalledAWeakTest(t *testing.T) {
	s := mutation.Summarize(true, []mutation.MutantResult{other("M1", mutation.OutcomeSurvived)})
	if s.Killed != 0 || s.Rate == nil || s.Rate.Killed != 0 || s.Rate.Evaluated != 1 {
		t.Fatalf("%+v", s)
	}
	if strings.Contains(strings.ToLower(s.Statement), "weak") || !strings.Contains(s.Statement, "equivalent") {
		t.Errorf("statement %q", s.Statement)
	}
}
