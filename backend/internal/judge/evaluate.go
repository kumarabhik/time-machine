package judge

import (
	"fmt"
	"slices"
	"strings"
)

// RepeatsPerCase is the number of fresh-clone repeats every case needs (§33.5, R4.1).
const RepeatsPerCase = 3

// Effective maps the zero value to MISSING and any unknown value to ERROR (FC-08).
func (s CheckState) Effective() CheckState {
	switch s {
	case Pass, Fail, Missing, Errored:
		return s
	case "":
		return Missing
	}
	return Errored
}

// PolicyFor returns the policy for a route. The required checks are fixed by the policy name and
// never supplied by a caller (FC-13). cause_experimentally_supported is never required.
func PolicyFor(holdoutsAvailable bool, id, version string) Policy {
	p := Policy{PolicyID: id, Version: version, Name: "full", RequiredChecks: []CheckName{
		BaselineMatched, ContextSufficient, PatchPolicy, BusinessContract, ProtectedSuite,
		AdversarialSufficient, AdversarialSuite, HoldoutSuite, ObservationsTrusted,
		InfrastructureHealthy, DeterministicRepeats,
	}}
	if !holdoutsAvailable {
		p.Name = "visible-only"
		p.RequiredChecks = slices.DeleteFunc(p.RequiredChecks, func(c CheckName) bool { return c == HoldoutSuite })
	}
	return p
}

// CanProve is the fail-closed guard of design §33.2: true only when every required check is
// present and PASS. An empty requirement list proves nothing.
func CanProve(checks map[CheckName]Check, required []CheckName) bool {
	if len(required) == 0 {
		return false
	}
	for _, name := range required {
		c, ok := checks[name]
		if !ok || c.State.Effective() != Pass {
			return false
		}
	}
	return true
}

func worst(states []CheckState) CheckState {
	has := map[CheckState]bool{}
	for _, s := range states {
		has[s.Effective()] = true
	}
	switch {
	case has[Fail]:
		return Fail
	case has[Errored]:
		return Errored
	case has[Missing]:
		return Missing
	}
	return Pass
}

// Evaluate decides a verdict from the trusted observations. Pure.
//
// Order (assumption A-1, FC-14): a baseline or context problem first, then any FAIL, then any
// MISSING or ERROR, then PROVEN or MITIGATED.
func Evaluate(in Input) Result {
	ev := newEvaluator(in.Contract)
	policy := PolicyFor(in.Policy.Name != "visible-only", in.Policy.PolicyID, in.Policy.Version)

	var results []CaseResult
	var evals [][]runEval
	for _, cs := range in.Cases {
		r, runs := ev.evalCase(in, cs)
		results = append(results, r)
		evals = append(evals, runs)
	}

	checks := map[CheckName]Check{}
	set := func(n CheckName, s CheckState, format string, args ...any) {
		checks[n] = Check{State: s, Detail: fmt.Sprintf(format, args...)}
	}
	suiteState := func(s Suite) (CheckState, int) {
		var states []CheckState
		for _, r := range results {
			if r.Suite == s {
				states = append(states, r.State)
			}
		}
		if len(states) == 0 {
			return Missing, 0
		}
		return worst(states), len(states)
	}

	// baseline and context
	switch in.Reproduction {
	case "MATCHED":
		set(BaselineMatched, Pass, "the baseline reproduction matched the production failure")
	case "MISMATCHED":
		set(BaselineMatched, Fail, "the baseline reproduced a different failure")
	case "AMBIGUOUS", "NOT_ATTEMPTED", "":
		set(BaselineMatched, Missing, "reproduction status %q", in.Reproduction)
	default:
		set(BaselineMatched, Errored, "unknown reproduction status %q", in.Reproduction)
	}
	switch {
	case !in.Pins.Fixture:
		set(ContextSufficient, Errored, "the fixture digest differs from the manifest")
	case in.Fidelity == "HIGH", in.Fidelity == "APPROXIMATE" && in.AllowApproximate:
		set(ContextSufficient, Pass, "fidelity %s", in.Fidelity)
	case in.Fidelity == "APPROXIMATE", in.Fidelity == "FORENSIC", in.Fidelity == "":
		set(ContextSufficient, Missing, "fidelity %q is not enough", in.Fidelity)
	default:
		set(ContextSufficient, Errored, "unknown fidelity %q", in.Fidelity)
	}

	// patch
	switch {
	case len(in.Patch.Violations) > 0:
		set(PatchPolicy, Fail, "%s", strings.Join(in.Patch.Violations, "; "))
	case in.Patch.PatchHash == "":
		set(PatchPolicy, Missing, "no patch facts")
	default:
		set(PatchPolicy, Pass, "no policy violation")
	}

	// business contract: the original failing scenario against the contract
	switch {
	case in.Patch.BuildError != "":
		set(BusinessContract, Fail, "the candidate does not compile: %s", in.Patch.BuildError)
	case in.Contract == nil:
		set(BusinessContract, Missing, "no business contract for the route")
	case !in.Pins.Contract:
		set(BusinessContract, Errored, "the contract digest differs from the manifest")
	default:
		s, _ := suiteState(SuiteReplay)
		set(BusinessContract, s, "the original failing scenario")
	}
	protected, _ := suiteState(SuiteProtected)
	if !in.Pins.Protected {
		protected = Errored
	}
	set(ProtectedSuite, protected, "protected suite")
	adversarial, _ := suiteState(SuiteAdversarial)
	set(AdversarialSuite, adversarial, "accepted Prosecutor cases")
	holdout, _ := suiteState(SuiteHoldout)
	if !in.Pins.Holdout {
		holdout = Errored
	}
	set(HoldoutSuite, holdout, "sealed holdouts")

	a := in.Adequacy
	if AdequacyState(a) == Pass {
		set(AdversarialSufficient, Pass, "%d accepted cases (%d valid, %d invalid, %d varied)", a.Accepted, a.Valid, a.Invalid, a.Varied)
	} else {
		set(AdversarialSufficient, Missing, "%d accepted cases (%d valid, %d invalid, %d varied) is not adequate", a.Accepted, a.Valid, a.Invalid, a.Varied)
	}

	// observations, infrastructure, repeats
	trusted, anyRun := true, false
	for _, runs := range evals {
		for _, r := range runs {
			anyRun = true
			trusted = trusted && r.trusted
		}
	}
	if anyRun && trusted {
		set(ObservationsTrusted, Pass, "every run has its DB diff, mock recording and host samples")
	} else {
		set(ObservationsTrusted, Missing, "some trusted observation is absent")
	}
	if in.InfraFailed {
		set(InfrastructureHealthy, Errored, "an infrastructure error was raised")
	} else {
		set(InfrastructureHealthy, Pass, "no infrastructure error")
	}
	var nondeterministic []string
	for _, r := range results {
		if r.Nondeterministic {
			nondeterministic = append(nondeterministic, r.CaseID)
		}
	}
	switch {
	case len(nondeterministic) > 0:
		set(DeterministicRepeats, Errored, "the repeats disagree for %s", strings.Join(nondeterministic, ", "))
	case !anyRun:
		set(DeterministicRepeats, Missing, "no repeats ran")
	default:
		set(DeterministicRepeats, Pass, "every case gave one state in every repeat. %s", RepeatStatement)
	}
	if slices.Contains(in.Hypotheses, "EXPERIMENTALLY_SUPPORTED") {
		set(CauseExperimentallySupported, Pass, "a hypothesis is experimentally supported")
	} else {
		set(CauseExperimentallySupported, Missing, "no hypothesis is experimentally supported")
	}

	verdict := decide(in.StopReason, checks, policy.RequiredChecks)
	res := Result{Checks: checks, Cases: results, NondeterministicCases: nondeterministic}
	res.Runs = runResults(in, results, evals)
	res.Feedback = feedback(in, results)
	res.Verdict = buildDocument(in, policy, verdict, checks, results, evals, nondeterministic, res.Feedback)
	return res
}

// runResults reports every input run in input order (J03). A run of an evaluated case carries the
// Judge's reading of that run; a run of a case that could not be judged carries the case's state;
// a run that belongs to no listed case is MISSING. Nothing here feeds a check or the verdict.
func runResults(in Input, results []CaseResult, evals [][]runEval) []RunResult {
	type key struct {
		suite Suite
		id    string
	}
	first := map[key]int{}
	for i, cs := range in.Cases {
		k := key{cs.Suite, cs.CaseID}
		if _, ok := first[k]; !ok {
			first[k] = i
		}
	}
	pos := map[key]int{}
	out := make([]RunResult, 0, len(in.Runs))
	for _, r := range in.Runs {
		k := key{r.Suite, r.CaseID}
		rr := RunResult{Suite: r.Suite, CaseID: r.CaseID, Repeat: r.Repeat, OutcomeClass: ClassOf(r.Outcome)}
		ci, listed := first[k]
		switch {
		case !listed:
			rr.State, rr.Failures = Missing, []Failure{failure("evidence", "the run belongs to no listed case")}
		case pos[k] >= len(evals[ci]): // the case was not judged run by run
			rr.State, rr.Failures = results[ci].State.Effective(), slices.Clone(results[ci].Failures)
		default:
			ev := evals[ci][pos[k]]
			rr.State, rr.OutcomeClass, rr.Failures, rr.Rule = ev.state.Effective(), ev.class, slices.Clone(ev.fails), ev.rule
		}
		if listed {
			pos[k]++
		}
		out = append(out, rr)
	}
	return out
}

func decide(stop string, checks map[CheckName]Check, required []CheckName) VerdictValue {
	if stop != "" {
		return NotEvaluated // FC-06: an interrupted attempt gets no verdict
	}
	state := func(n CheckName) CheckState { return checks[n].State.Effective() }
	switch {
	case state(BaselineMatched) != Pass || state(ContextSufficient) != Pass:
		return Unproven // FC-01
	}
	for _, n := range required {
		if state(n) == Fail {
			return Guilty // FC-02
		}
	}
	if !CanProve(checks, required) {
		return Unproven // FC-03, FC-09
	}
	if state(CauseExperimentallySupported) == Pass {
		return Proven // FC-04
	}
	return Mitigated // FC-05
}

// evalCase aggregates the repeats of one case.
func (e *evaluator) evalCase(in Input, cs Case) (CaseResult, []runEval) {
	res := CaseResult{Suite: cs.Suite, CaseID: cs.CaseID}
	var runs []Run
	for _, r := range in.Runs {
		if r.CaseID == cs.CaseID && r.Suite == cs.Suite {
			runs = append(runs, r)
		}
	}
	res.Repeats = len(runs)

	unusable := func(s CheckState, why string) (CaseResult, []runEval) {
		res.State = s
		res.Failures = []Failure{failure("evidence", "%s", why)}
		return res, nil
	}
	switch {
	case in.Contract == nil:
		return unusable(Missing, "no business contract")
	case !in.Pins.Contract:
		return unusable(Errored, "the contract digest differs from the manifest; nothing was judged against it")
	case cs.Suite == SuiteProtected && !in.Pins.Protected:
		return unusable(Errored, "the protected suite digest differs from the manifest")
	case cs.Suite == SuiteHoldout && !in.Pins.Holdout:
		return unusable(Errored, "the holdout digest differs from the manifest")
	case len(runs) == 0:
		return unusable(Missing, "no run was executed for this case")
	}
	seen := map[int]bool{}
	for _, r := range runs {
		seen[r.Repeat] = true
	}
	if len(seen) != RepeatsPerCase || len(runs) != RepeatsPerCase {
		return unusable(Missing, fmt.Sprintf("%d runs with %d distinct repeats, %d required", len(runs), len(seen), RepeatsPerCase))
	}

	evals := make([]runEval, len(runs))
	timeouts, healthy := 0, true
	for i, r := range runs {
		evals[i] = e.evalRun(cs, r)
		if evals[i].timeout {
			timeouts++
			healthy = healthy && evals[i].healthy
		}
	}
	res.OutcomeClass = evals[0].class

	switch {
	case timeouts == len(evals): // K-DEC-004
		if healthy && !in.InfraFailed {
			res.State = Fail
			res.Failures = []Failure{failure("timeout", "every repeat timed out on a healthy host: the patch hangs a request")}
		} else {
			res.State = Errored
			res.Failures = []Failure{failure("evidence", "every repeat timed out, but the host shows an infrastructure problem")}
		}
		return res, evals
	case timeouts > 0:
		res.State, res.Nondeterministic = Errored, true
		res.Failures = []Failure{failure("evidence", "%d of %d repeats timed out", timeouts, len(evals))}
		return res, evals
	}
	for _, ev := range evals[1:] {
		if ev.state != evals[0].state {
			res.State, res.Nondeterministic = Errored, true
			res.Failures = []Failure{failure("evidence", "the repeats gave different states")}
			return res, evals
		}
	}
	res.State = evals[0].state
	seenFailure := map[Failure]bool{}
	for _, ev := range evals {
		for _, f := range ev.fails {
			if !seenFailure[f] {
				seenFailure[f] = true
				res.Failures = append(res.Failures, f)
			}
		}
	}
	return res, evals
}

// feedback is the sanitized text for the Defense (R8.2, R8.3). A holdout failure is the single
// string "holdout failed": no case id, request or expected value.
func feedback(in Input, results []CaseResult) []string {
	out := []string{}
	for _, v := range in.Patch.Violations {
		out = append(out, "patch rejected: "+v)
	}
	if in.Patch.BuildError != "" {
		out = append(out, "build failed: "+in.Patch.BuildError)
	}
	intent := map[string]string{}
	for _, c := range in.Cases {
		intent[c.CaseID] = c.Intent
	}
	holdoutFailed := false
	for _, r := range results {
		if r.State != Fail {
			continue
		}
		if r.Suite == SuiteHoldout {
			holdoutFailed = true
			continue
		}
		var parts []string
		for _, f := range r.Failures {
			parts = append(parts, f.Detail)
		}
		out = append(out, fmt.Sprintf("%s (%s): %s", r.CaseID, intent[r.CaseID], strings.Join(parts, "; ")))
	}
	if holdoutFailed {
		out = append(out, "holdout failed")
	}
	return out
}
