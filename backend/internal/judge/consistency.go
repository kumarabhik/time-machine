package judge

// StatelessConflict says why a request cannot trigger the named contract rule, using only the
// request (no fixture state). It returns "" when nothing in the request rules the rule out:
//   - an earlier rule with a stateless predicate (malformed body, an invalid field, more
//     installments than minor units) matches the request, so it would apply first; or
//   - the named rule has a stateless predicate and the request does not match it.
//
// A rule whose predicate reads the fixture (closed customer, insufficient funds, idempotency, a
// missing entity, an already refunded payment) cannot be checked here, so it is accepted on the
// request alone, and `otherwise` likewise.
func StatelessConflict(c *Contract, ruleID string, req CaseRequest) string { return "stub" }

// AdequacyState is the adequacy rule of design §33.5 and assumption A-2: PASS only with at least
// 3 accepted cases on each branch, at least 6 and at most 8 in total, and at least half of them
// varied from the captured request. Anything else is MISSING (never a vacuous pass).
func AdequacyState(a Adequacy) CheckState { return "" }
