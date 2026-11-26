package judge

import (
	"fmt"

	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/runnerapi"
)

// statelessPredicates are the predicates that depend on the request alone. Every other predicate
// reads the fixture state before the request.
var statelessPredicates = map[string]bool{"malformed_json": true, "field_invalid": true, "installments_exceed_amount": true}

// StatelessConflict says why a request cannot trigger the named contract rule, using only the
// request (no fixture state). It returns "" when nothing in the request rules the rule out:
//   - an earlier rule with a stateless predicate (malformed body, an invalid field, more
//     installments than minor units) matches the request, so it would apply first; or
//   - the named rule has a stateless predicate and the request does not match it.
//
// A rule whose predicate reads the fixture (closed customer, insufficient funds, idempotency, a
// missing entity, an already refunded payment) cannot be checked here, so it is accepted on the
// request alone, and `otherwise` likewise. A nil contract or an unknown rule is always a conflict.
func StatelessConflict(c *Contract, ruleID string, req CaseRequest) string {
	if c == nil {
		return "there is no contract"
	}
	claimed := -1
	for i, r := range c.Rules {
		if r.ID == ruleID {
			claimed = i
			break
		}
	}
	if claimed < 0 {
		return fmt.Sprintf("the contract has no rule %q", ruleID)
	}
	step := replayengine.StepOutcome{Request: runnerapi.RequestSpec{Method: req.Method, Path: req.Path, Body: req.Body, RawBody: req.RawBody}}
	ctx := newReqCtx(c, step)
	ev := newEvaluator(c)
	for i := 0; i <= claimed; i++ {
		rule := c.Rules[i]
		for name, arg := range rule.When {
			if !statelessPredicates[name] {
				continue // reads the fixture: cannot be decided from the request
			}
			ok, err := ev.matches(ctx, name, arg)
			switch {
			case err != nil:
				return fmt.Sprintf("rule %s cannot be evaluated: %v", rule.ID, err)
			case i < claimed && ok:
				return fmt.Sprintf("rule %s applies to this request first", rule.ID)
			case i == claimed && !ok:
				return fmt.Sprintf("the request does not match the predicate of rule %s", rule.ID)
			}
		}
	}
	return ""
}

// AdequacyState is the adequacy rule of design §33.5 and assumption A-2: PASS only with at least
// 3 accepted cases on each branch, at least 6 and at most 8 in total, branch counts that add up
// to the total, and at least half of the cases varied from the captured request. Anything else
// is MISSING (never a vacuous pass).
func AdequacyState(a Adequacy) CheckState {
	if a.Accepted >= 6 && a.Accepted <= 8 && a.Valid >= 3 && a.Invalid >= 3 &&
		a.Valid+a.Invalid == a.Accepted && 2*a.Varied >= a.Accepted {
		return Pass
	}
	return Missing
}
