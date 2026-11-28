package judge

// L01 needs to know which contract rule the Judge held the original scenario to, so the exported
// regression test expects what the contract expects. Every run the Judge read names the rule its
// request selected; a run whose rule could not be selected names none. Nothing here changes a
// check or the verdict.

import "testing"

func TestRunResults_NameTheRuleTheRequestSelected(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), nil)
	wantVerdict(t, r, Proven)
	byCase := map[string]string{}
	for _, run := range r.Runs {
		if run.Rule == "" {
			t.Errorf("%s/%s repeat %d names no rule", run.Suite, run.CaseID, run.Repeat)
		}
		if prev, ok := byCase[run.CaseID]; ok && prev != run.Rule {
			t.Errorf("%s: repeats name rules %q and %q", run.CaseID, prev, run.Rule)
		}
		byCase[run.CaseID] = run.Rule
	}
	if byCase["R0"] != "invalid_installments" {
		t.Errorf("R0 rule = %q, want invalid_installments", byCase["R0"])
	}
}

func TestRunResults_ARunWhoseRuleCannotBeSelectedNamesNone(t *testing.T) {
	r := evaluateWorld(t, createWorld(t, 422), func(in *Input) {
		patchRuns(in, inCase("R0"), func(o *O) { o.Steps[len(o.Steps)-1].DB = nil })
	})
	for _, run := range r.Runs {
		if run.CaseID == "R0" && run.Rule != "" && run.State == Pass {
			t.Errorf("R0 repeat %d passed with rule %q and no DB observation", run.Repeat, run.Rule)
		}
	}
}
