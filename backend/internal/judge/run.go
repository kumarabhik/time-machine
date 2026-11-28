package judge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"

	"timemachine/backend/internal/inspector"
	"timemachine/backend/internal/replayengine"
)

// AppEvent is the part of an SDK IngestEvent the Judge reads (DEC-036, replacing the provisional
// K-DEC-005 placeholder). App data can only add a FAIL: it never makes a check PASS and never
// fills in MISSING evidence (AGENTS.md Rule 5.3). Every other field is ignored.
type AppEvent struct {
	EventType string `json:"event_type"`
	Response  struct {
		OutcomeClass string `json:"outcome_class"`
	} `json:"response"`
}

// isPanic is true exactly for http_request_failed with HTTP_500_RECOVERED (a panic before the
// response) or PARTIAL_RESPONSE (a panic after it). Everything else, an unknown type and invalid
// JSON included, is ignored without an error (DEC-036).
func (e AppEvent) isPanic() bool {
	return e.EventType == "http_request_failed" &&
		(e.Response.OutcomeClass == "HTTP_500_RECOVERED" || e.Response.OutcomeClass == "PARTIAL_RESPONSE")
}

func hasPanicEvent(events []json.RawMessage) bool {
	for _, raw := range events {
		var ev AppEvent
		if json.Unmarshal(raw, &ev) == nil && ev.isPanic() {
			return true
		}
	}
	return false
}

// ClassOf is the outcome class of a run, from trusted fields only (never from app events).
func ClassOf(o replayengine.ScenarioOutcome) string {
	step, ok := o.Last()
	switch {
	case !ok:
		return "NO_RESPONSE"
	case step.Observation.Transport == "timeout":
		return "TIMEOUT"
	case o.Host.OOMKilled || o.AppState.OOMKilled:
		return "RESOURCE_KILLED"
	case !o.AppState.Running:
		return "PROCESS_CRASH"
	case step.Observation.Transport != "response":
		return "TRANSPORT_FAILURE"
	}
	return "HTTP_" + strconv.Itoa(step.Observation.Status)
}

// runEval is the Judge's reading of one run.
type runEval struct {
	state   CheckState
	fails   []Failure
	class   string
	rule    string // the contract rule the request selected; "" when none could be selected
	timeout bool
	trusted bool // every trusted observation is present
	healthy bool // the host monitor saw a healthy app container
}

func failure(kind, format string, args ...any) Failure {
	return Failure{Kind: kind, Detail: fmt.Sprintf(format, args...)}
}

// earlierStepEnd says how an earlier step of a multi-step case ended when that makes the case
// ERROR: a panic (DEC-036 event), a transport failure or a timeout. Any other status is "".
func earlierStepEnd(s replayengine.StepOutcome) string {
	switch {
	case s.Observation.Transport == "timeout":
		return "a timeout"
	case s.Observation.Transport == "transport_failure":
		return "a transport failure"
	case hasPanicEvent(s.Observation.AppEvents):
		return "a panic"
	}
	return ""
}

func (e *evaluator) evalRun(cs Case, run Run) runEval {
	o := run.Outcome
	re := runEval{class: ClassOf(o)}
	step, ok := o.Last()
	re.trusted = ok && o.Incomplete == "" && step.DB != nil && step.Mocks != nil && o.Host.Samples > 0
	re.healthy = o.Host.Samples > 0 && o.Host.Running && !o.Host.OOMKilled && !o.AppState.OOMKilled && o.AppState.Running

	var fails, errs, miss []Failure
	finish := func() runEval {
		switch {
		case len(fails) > 0:
			re.state = Fail
		case len(errs) > 0:
			re.state = Errored
		case len(miss) > 0:
			re.state = Missing
		default:
			re.state = Pass
		}
		re.fails = slices.Concat(fails, errs, miss)
		return re
	}
	if !ok {
		miss = append(miss, failure("evidence", "no step ran"))
		return finish()
	}
	if o.Incomplete != "" {
		miss = append(miss, failure("evidence", "the scenario stopped early: %s", o.Incomplete))
		return finish()
	}
	obs := step.Observation
	// An earlier step that panicked, got no answer or timed out means the state the last step
	// ran on was never established: ERROR, never PASS, and nothing else is judged (K-DEC-007).
	for i, prev := range o.Steps[:len(o.Steps)-1] {
		if end := earlierStepEnd(prev); end != "" {
			errs = append(errs, failure("precondition", "step %d (%s) ended in %s, so the state for the last step was not established", i+1, prev.ID, end))
		}
	}
	if len(errs) > 0 {
		return finish()
	}
	if obs.Transport == "timeout" {
		re.timeout = true // decided per case across the repeats (K-DEC-004)
		return finish()
	}
	if o.Host.Samples == 0 {
		miss = append(miss, failure("evidence", "the host monitor took no samples"))
	}
	if step.DB == nil {
		miss = append(miss, failure("evidence", "no DB observation"))
	}
	if step.Mocks == nil {
		miss = append(miss, failure("evidence", "no mock recording"))
	}

	// no_panic, from trusted data (R5.9)
	switch {
	case obs.Transport != "response":
		fails = append(fails, failure("no_panic", "transport %s", obs.Transport))
	case obs.Status >= 500:
		fails = append(fails, failure("no_panic", "server error %d", obs.Status))
	}
	if !o.AppState.Running {
		fails = append(fails, failure("no_panic", "the app container is not running"))
	}
	if o.Host.OOMKilled || o.AppState.OOMKilled {
		fails = append(fails, failure("no_panic", "the app container was OOM-killed"))
	}
	if hasPanicEvent(obs.AppEvents) {
		fails = append(fails, failure("no_panic", "the app reported a panic"))
	}

	ctx := newReqCtx(e.contract, step)
	rule, err := e.ruleFor(ctx)
	if err == nil {
		re.rule = rule.ID
	}
	switch {
	case errors.Is(err, errNeedsState):
		miss = append(miss, failure("evidence", "cannot select the contract rule: %v", err))
	case err != nil:
		errs = append(errs, failure("precondition", "%v", err))
	case rule.ID != cs.ContractRule && !(cs.Suite == SuiteReplay && cs.ContractRule == ""):
		// The replay case is the captured request, written by nobody, so it makes no claim; every
		// other case must name the rule the request selects (R5.1).
		errs = append(errs, failure("precondition", "the case names rule %q but the request selects %q", cs.ContractRule, rule.ID))
	default:
		f, er, mi := e.checkRule(cs, rule, ctx, step)
		fails, errs, miss = append(fails, f...), append(errs, er...), append(miss, mi...)
	}
	if step.DB != nil {
		f, er := e.invariants(ctx, step)
		fails, errs = append(fails, f...), append(errs, er...)
	}
	return finish()
}

func (e *evaluator) checkRule(cs Case, rule *Rule, ctx *reqCtx, step replayengine.StepOutcome) (fails, errs, miss []Failure) {
	obs := step.Observation
	exp := rule.Expect

	// status: exact membership, never the class (design §32.10)
	if !slices.Contains(exp.AllowedStatus, obs.Status) {
		fails = append(fails, failure("status", "status %d is not allowed by rule %s (allowed %v)", obs.Status, rule.ID, exp.AllowedStatus))
	} else if len(cs.Expect.AllowedStatus) > 0 && !slices.Contains(cs.Expect.AllowedStatus, obs.Status) {
		fails = append(fails, failure("status", "status %d is not in the case's own expectation %v", obs.Status, cs.Expect.AllowedStatus))
	}

	var body map[string]any
	dec := json.NewDecoder(bytes.NewReader([]byte(obs.Body)))
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		body = nil
	}
	if code := exp.ErrorCode; code != "" {
		got := errorCode(body)
		if got != code {
			fails = append(fails, failure("error_code", "error code %q, want %q", got, code))
		}
	}
	if cs.Expect.ErrorCode != "" && errorCode(body) != cs.Expect.ErrorCode {
		fails = append(fails, failure("error_code", "error code %q, the case wants %q", errorCode(body), cs.Expect.ErrorCode))
	}
	for _, f := range slices.Concat(exp.ResponseFields, cs.Expect.RequiredFields) {
		if _, ok := body[f]; !ok {
			fails = append(fails, failure("required_field", "response field %q is absent", f))
		}
	}

	if step.DB == nil {
		return fails, errs, miss
	}
	f, er, mi := e.rowEffects(rule, ctx, step, cs)
	fails, errs, miss = append(fails, f...), append(errs, er...), append(miss, mi...)

	if step.Mocks == nil {
		return fails, errs, miss
	}
	rec := *step.Mocks
	total := 0
	keys := map[string]bool{}
	for k := range exp.OutboundCalls {
		keys[k] = true
	}
	for k := range rec.Counts {
		keys[k] = true
	}
	for _, k := range sortedKeys(keys) {
		total += rec.Counts[k]
		if rec.Counts[k] != exp.OutboundCalls[k] {
			fails = append(fails, failure("outbound_calls", "%s called %d times, want %d", k, rec.Counts[k], exp.OutboundCalls[k]))
		}
	}
	if !rec.OK() {
		fails = append(fails, failure("outbound_calls", "the strict mock saw an unexpected call or an unconsumed fixture"))
	}
	if cs.Expect.OutboundCalls != nil && total != *cs.Expect.OutboundCalls {
		fails = append(fails, failure("outbound_calls", "%d outbound calls, the case wants %d", total, *cs.Expect.OutboundCalls))
	}
	return fails, errs, miss
}

func errorCode(body map[string]any) string {
	if m, ok := body["error"].(map[string]any); ok {
		if s, ok := m["code"].(string); ok {
			return s
		}
	}
	return ""
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (e *evaluator) rowEffects(rule *Rule, ctx *reqCtx, step replayengine.StepOutcome, cs Case) (fails, errs, miss []Failure) {
	diff := step.DB.Diff
	tables := map[string]bool{}
	for _, t := range e.contract.InspectedTables {
		tables[t] = true
	}
	for t := range rule.Expect.RowEffects {
		tables[t] = true
	}
	for _, name := range sortedKeys(tables) {
		td, ok := diff.Table(name)
		if !ok {
			miss = append(miss, failure("evidence", "table %s was not inspected", name))
			continue
		}
		eff, listed := rule.Expect.RowEffects[name]
		if !listed {
			eff = RowEffect{Unchanged: true} // an unlisted table must not change
		}
		f, er := checkEffect(ctx, name, eff, td)
		fails, errs = append(fails, f...), append(errs, er...)
		switch cs.Expect.RowEffects[name] {
		case "", "per_contract":
		case "unchanged":
			if !td.Unchanged() {
				fails = append(fails, failure("row_effects", "%s changed, the case expects no change", name))
			}
		case "no_insert":
			if len(td.Inserted) > 0 {
				fails = append(fails, failure("row_effects", "%s got %d inserted rows, the case expects none", name, len(td.Inserted)))
			}
		case "insert_one":
			if len(td.Inserted) != 1 {
				fails = append(fails, failure("row_effects", "%s got %d inserted rows, the case expects one", name, len(td.Inserted)))
			}
		default:
			errs = append(errs, failure("precondition", "unknown case row effect %q", cs.Expect.RowEffects[name]))
		}
	}
	return fails, errs, miss
}

func checkEffect(ctx *reqCtx, table string, eff RowEffect, td inspector.TableDiff) (fails, errs []Failure) {
	if eff.Unchanged {
		if !td.Unchanged() {
			fails = append(fails, failure("row_effects", "%s must not change, but %d rows were inserted, %d updated, %d deleted",
				table, len(td.Inserted), len(td.Updated), len(td.Deleted)))
		}
		return fails, nil
	}
	want := func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	}
	counts := []struct {
		name      string
		got, want int
	}{
		{"inserted", len(td.Inserted), want(eff.Inserted)},
		{"updated", len(td.Updated), want(eff.Updated)},
		{"deleted", len(td.Deleted), want(eff.Deleted)},
	}
	countsOK := true
	for _, c := range counts {
		if c.got != c.want {
			countsOK = false
			fails = append(fails, failure("row_effects", "%s: %d rows %s, want %d", table, c.got, c.name, c.want))
		}
	}
	if !countsOK {
		return fails, nil
	}
	for _, row := range td.Updated {
		for _, col := range sortedKeys(eff.Where) {
			want, err := ctx.resolve(eff.Where[col])
			if err != nil {
				errs = append(errs, failure("precondition", "%s where %s: %v", table, col, err))
			} else if norm(row.After[col]) != norm(want) {
				fails = append(fails, failure("row_effects", "%s row %s: %s is %v, want %v", table, row.Key, col, norm(row.After[col]), norm(want)))
			}
		}
		for _, col := range sortedKeys(eff.Delta) {
			want, err := ctx.resolveDelta(eff.Delta[col])
			if err != nil {
				errs = append(errs, failure("precondition", "%s delta %s: %v", table, col, err))
				continue
			}
			got, found := int64(0), false
			for _, ch := range row.Columns {
				if ch.Column == col {
					got, found = ch.IntDelta()
				}
			}
			if !found || got != want {
				fails = append(fails, failure("row_effects", "%s row %s: %s changed by %d, want %d", table, row.Key, col, got, want))
			}
		}
	}
	for _, row := range td.Inserted {
		for _, col := range sortedKeys(eff.Values) {
			want, err := ctx.resolve(eff.Values[col])
			if err != nil {
				errs = append(errs, failure("precondition", "%s values %s: %v", table, col, err))
			} else if norm(row.After[col]) != norm(want) {
				fails = append(fails, failure("row_effects", "%s row %s: %s is %v, want %v", table, row.Key, col, norm(row.After[col]), norm(want)))
			}
		}
	}
	return fails, errs
}

// invariants holds on every case, whatever branch applied (R5.6).
func (e *evaluator) invariants(ctx *reqCtx, step replayengine.StepOutcome) (fails, errs []Failure) {
	db := step.DB
	for _, name := range e.contract.Invariants {
		var bad []string
		switch name {
		case "ledger_balanced":
			sums := map[string]int64{}
			if t, ok := db.After.Table("ledger_entries"); ok {
				for _, r := range t.Rows {
					a, ok := intOf(r["amount"])
					if !ok {
						errs = append(errs, failure("invariant", "ledger entry amount is not an integer"))
						continue
					}
					sums[norm(r["ref_type"])+"/"+norm(r["ref_id"])] += a
				}
			}
			for _, k := range sortedKeys(sums) {
				if sums[k] != 0 {
					bad = append(bad, fmt.Sprintf("ledger entries of %s sum to %d", k, sums[k]))
				}
			}
		case "no_negative_balance":
			if t, ok := db.After.Table("accounts"); ok {
				for _, k := range sortedKeys(t.Rows) {
					if b, ok := intOf(t.Rows[k]["balance"]); ok && b < 0 {
						bad = append(bad, fmt.Sprintf("account %s has balance %d", k, b))
					}
				}
			}
		case "installment_plan_sums_to_amount":
			if td, ok := db.Diff.Table("payments"); ok {
				for _, ch := range td.Inserted {
					amt, a := intOf(ch.After["amount"])
					n, b := intOf(ch.After["installments"])
					ia, c := intOf(ch.After["installment_amount"])
					first, d := intOf(ch.After["first_installment_amount"])
					switch {
					case !a || !b || !c || !d:
						errs = append(errs, failure("invariant", "payment %s: installment columns are not integers", ch.Key))
					case n < 1 || ia*(n-1)+first != amt:
						bad = append(bad, fmt.Sprintf("payment %s: the plan sums to %d, not %d", ch.Key, ia*(n-1)+first, amt))
					}
				}
			}
		case "refunds_not_exceeding_payment":
			paid, refs := map[string]int64{}, map[string]int64{}
			if t, ok := db.After.Table("payments"); ok {
				for k, r := range t.Rows {
					paid[k], _ = intOf(r["amount"])
				}
			}
			if t, ok := db.After.Table("refunds"); ok {
				for _, r := range t.Rows {
					a, _ := intOf(r["amount"])
					refs[norm(r["payment_id"])] += a
				}
			}
			for _, k := range sortedKeys(refs) {
				if p, ok := paid[k]; !ok || refs[k] > p {
					bad = append(bad, fmt.Sprintf("refunds of payment %s total %d, payment is %d", k, refs[k], paid[k]))
				}
			}
		case "no_foreign_rows_changed":
			bad = foreignRows(ctx, db)
		default:
			errs = append(errs, failure("invariant", "unknown invariant %q", name))
		}
		for _, b := range bad {
			fails = append(fails, failure("invariant", "%s: %s", name, b))
		}
	}
	return fails, errs
}

func foreignRows(ctx *reqCtx, db *replayengine.DBObservation) []string {
	payer := ctx.payer()
	owner := func(table string, row inspector.Row) string {
		if table != "refunds" {
			return norm(row["customer_id"])
		}
		for _, snap := range []inspector.Snapshot{db.After, db.Before} {
			if t, ok := snap.Table("payments"); ok {
				if p, ok := t.Rows[norm(row["payment_id"])]; ok {
					return norm(p["customer_id"])
				}
			}
		}
		return ""
	}
	var bad []string
	for _, table := range []string{"accounts", "payments", "refunds"} {
		td, ok := db.Diff.Table(table)
		if !ok {
			continue
		}
		for _, list := range [][]inspector.RowChange{td.Inserted, td.Updated, td.Deleted} {
			for _, ch := range list {
				row := ch.After
				if row == nil {
					row = ch.Before
				}
				if o := owner(table, row); payer == "" || o != payer {
					bad = append(bad, fmt.Sprintf("%s row %s belongs to %q, not the payer %q", table, ch.Key, o, payer))
				}
			}
		}
	}
	return bad
}
