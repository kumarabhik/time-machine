package judge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"timemachine/backend/internal/inspector"
	"timemachine/backend/internal/replayengine"
)

var knownPredicates = map[string]bool{
	"malformed_json": true, "field_invalid": true, "installments_exceed_amount": true, "entity_missing": true,
	"customer_closed": true, "currency_mismatch": true, "insufficient_funds": true, "idempotency_replay": true,
	"idempotency_conflict": true, "already_fully_refunded": true, "refund_exceeds_remaining": true, "otherwise": true,
}

var knownInvariants = map[string]bool{
	"ledger_balanced": true, "no_foreign_rows_changed": true, "no_negative_balance": true,
	"installment_plan_sums_to_amount": true, "refunds_not_exceeding_payment": true,
}

func (c *Contract) validate() error {
	if len(c.Rules) == 0 {
		return errors.New("judge: contract has no rules")
	}
	for _, r := range c.Rules {
		if len(r.When) != 1 {
			return fmt.Errorf("judge: rule %s: exactly one predicate is required", r.ID)
		}
		for name := range r.When {
			if !knownPredicates[name] {
				return fmt.Errorf("judge: rule %s: unknown predicate %q", r.ID, name)
			}
		}
	}
	if _, ok := c.Rules[len(c.Rules)-1].When["otherwise"]; !ok {
		return errors.New("judge: the last contract rule must be the 'otherwise' rule")
	}
	for _, inv := range c.Invariants {
		if !knownInvariants[inv] {
			return fmt.Errorf("judge: unknown invariant %q", inv)
		}
	}
	return nil
}

// reqCtx is what the trusted runner saw of the request, plus the fixture state before it.
type reqCtx struct {
	body      map[string]any // nil unless the body is a JSON object
	malformed bool
	params    map[string]string
	before    *inspector.Snapshot
	saved     map[string]string
}

func newReqCtx(c *Contract, step replayengine.StepOutcome) *reqCtx {
	ctx := &reqCtx{saved: step.Saved, params: map[string]string{}}
	if step.DB != nil {
		ctx.before = &step.DB.Before
	}
	var raw []byte
	if step.Request.RawBody != nil {
		raw = []byte(*step.Request.RawBody)
	} else {
		raw = step.Request.Body
	}
	if !json.Valid(raw) {
		ctx.malformed = true
	} else {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var doc any
		if err := dec.Decode(&doc); err == nil {
			if m, ok := doc.(map[string]any); ok {
				ctx.body = m
			}
		}
	}
	_, tmpl, _ := strings.Cut(c.Route, " ")
	tp, rp := strings.Split(tmpl, "/"), strings.Split(strings.SplitN(step.Request.Path, "?", 2)[0], "/")
	if len(tp) == len(rp) {
		for i, seg := range tp {
			if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
				ctx.params[seg[1:len(seg)-1]] = rp[i]
			}
		}
	}
	return ctx
}

func (ctx *reqCtx) table(name string) map[string]inspector.Row {
	if ctx.before == nil {
		return nil
	}
	t, ok := ctx.before.Table(name)
	if !ok {
		return nil
	}
	return t.Rows
}

func (ctx *reqCtx) bodyString(field string) (string, bool) {
	s, ok := ctx.body[field].(string)
	return s, ok
}

func (ctx *reqCtx) bodyInt(field string) (int64, bool) { return intOf(ctx.body[field]) }

func (ctx *reqCtx) payment() (inspector.Row, bool) {
	id, ok := ctx.params["id"]
	if !ok {
		return nil, false
	}
	r, ok := ctx.table("payments")[id]
	return r, ok
}

func (ctx *reqCtx) payer() string {
	if s, ok := ctx.bodyString("customer_id"); ok {
		return s
	}
	if p, ok := ctx.payment(); ok {
		if s, ok := p["customer_id"].(string); ok {
			return s
		}
	}
	return ""
}

func intOf(v any) (int64, bool) {
	switch x := v.(type) {
	case json.Number:
		i, err := x.Int64()
		return i, err == nil
	case int:
		return int64(x), true
	case int64:
		return x, true
	}
	return 0, false
}

func norm(v any) string {
	if n, ok := v.(json.Number); ok {
		return n.String()
	}
	return fmt.Sprint(v)
}

// evaluator caches the compiled input-schema fields of one contract for one Evaluate call.
type evaluator struct {
	contract *Contract
	fields   map[string]*jsonschema.Schema
}

func newEvaluator(c *Contract) *evaluator {
	return &evaluator{contract: c, fields: map[string]*jsonschema.Schema{}}
}

func (e *evaluator) fieldSchema(name string) (*jsonschema.Schema, error) {
	if s, ok := e.fields[name]; ok {
		return s, nil
	}
	props, _ := e.contract.InputSchema["properties"].(map[string]any)
	sub, ok := props[name]
	if !ok {
		e.fields[name] = nil
		return nil, nil
	}
	b, err := json.Marshal(sub)
	if err != nil {
		return nil, err
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	url := "field/" + name + ".json"
	if err := c.AddResource(url, doc); err != nil {
		return nil, err
	}
	s, err := c.Compile(url)
	if err != nil {
		return nil, err
	}
	e.fields[name] = s
	return s, nil
}

func (e *evaluator) required(field string) bool {
	list, _ := e.contract.InputSchema["required"].([]any)
	for _, r := range list {
		if r == field {
			return true
		}
	}
	return false
}

func (e *evaluator) fieldInvalid(ctx *reqCtx, field string) (bool, error) {
	v, present := ctx.body[field]
	if !present {
		return e.required(field), nil
	}
	s, err := e.fieldSchema(field)
	if err != nil || s == nil {
		return false, err
	}
	return s.Validate(v) != nil, nil
}

var errNeedsState = errors.New("rule selection needs the database state before the request")

// matches evaluates one named predicate. A predicate that needs the fixture state returns
// errNeedsState when the DB observation is absent.
func (e *evaluator) matches(ctx *reqCtx, name string, arg any) (bool, error) {
	switch name {
	case "otherwise":
		return true, nil
	case "malformed_json":
		return ctx.malformed, nil
	case "field_invalid":
		f, _ := arg.(string)
		if ctx.malformed {
			return false, nil
		}
		return e.fieldInvalid(ctx, f)
	case "installments_exceed_amount":
		inst, ok1 := ctx.bodyInt("installments")
		amt, ok2 := ctx.bodyInt("amount")
		return ok1 && ok2 && inst > amt, nil
	}
	if ctx.before == nil {
		return false, errNeedsState
	}
	switch name {
	case "entity_missing":
		return e.entityMissing(ctx, fmt.Sprint(arg)), nil
	case "customer_closed":
		cus, ok := ctx.bodyString("customer_id")
		r, found := ctx.table("customers")[cus]
		return ok && found && r["status"] == "closed", nil
	case "currency_mismatch":
		acc, ok := e.account(ctx)
		cur, cok := ctx.bodyString("currency")
		return ok && cok && acc["currency"] != cur, nil
	case "insufficient_funds":
		acc, ok := e.account(ctx)
		bal, bok := intOf(acc["balance"])
		amt, aok := ctx.bodyInt("amount")
		return ok && bok && aok && bal < amt, nil
	case "idempotency_conflict", "idempotency_replay":
		return e.idempotency(ctx, name == "idempotency_conflict"), nil
	case "already_fully_refunded", "refund_exceeds_remaining":
		p, ok := ctx.payment()
		total, tok := intOf(p["amount"])
		if !ok || !tok {
			return false, nil
		}
		remaining := total - refunded(ctx, p["id"])
		if name == "already_fully_refunded" {
			return remaining <= 0, nil
		}
		amt, aok := ctx.bodyInt("amount")
		return aok && amt > remaining, nil
	}
	return false, fmt.Errorf("unknown predicate %q", name)
}

func refunded(ctx *reqCtx, paymentID any) int64 {
	var sum int64
	for _, r := range ctx.table("refunds") {
		if r["payment_id"] == paymentID {
			a, _ := intOf(r["amount"])
			sum += a
		}
	}
	return sum
}

func (e *evaluator) entityMissing(ctx *reqCtx, kind string) bool {
	switch kind {
	case "customer":
		cus, ok := ctx.bodyString("customer_id")
		_, found := ctx.table("customers")[cus]
		return ok && !found
	case "account":
		cus, ok := ctx.bodyString("customer_id")
		_, found := e.account(ctx)
		return ok && cus != "" && !found
	case "payment":
		_, ok := ctx.payment()
		return !ok
	}
	return false
}

func (e *evaluator) account(ctx *reqCtx) (inspector.Row, bool) {
	cus, ok := ctx.bodyString("customer_id")
	if !ok {
		return nil, false
	}
	keys := make([]string, 0)
	for k, r := range ctx.table("accounts") {
		if r["customer_id"] == cus {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return nil, false
	}
	return ctx.table("accounts")[keys[0]], true
}

func (e *evaluator) idempotency(ctx *reqCtx, conflict bool) bool {
	key, ok := ctx.bodyString("idempotency_key")
	if !ok || key == "" {
		return false
	}
	for _, p := range ctx.table("payments") {
		if p["idempotency_key"] != key {
			continue
		}
		same := true
		for _, f := range []string{"customer_id", "amount", "currency", "installments"} {
			if norm(p[f]) != norm(ctx.body[f]) {
				same = false
			}
		}
		return same != conflict
	}
	return false
}

// ruleFor returns the first rule whose predicate matches (design: rules are checked in order).
func (e *evaluator) ruleFor(ctx *reqCtx) (*Rule, error) {
	for i := range e.contract.Rules {
		r := &e.contract.Rules[i]
		for name, arg := range r.When {
			ok, err := e.matches(ctx, name, arg)
			if err != nil {
				return nil, fmt.Errorf("rule %s: %w", r.ID, err)
			}
			if ok {
				return r, nil
			}
		}
	}
	return nil, errors.New("no contract rule matches")
}

// resolve evaluates a $ expression; anything else is a literal.
func (ctx *reqCtx) resolve(expr any) (any, error) {
	s, ok := expr.(string)
	if !ok || !strings.HasPrefix(s, "$") {
		return expr, nil
	}
	kind, name, ok := strings.Cut(s[1:], ".")
	if !ok {
		return nil, fmt.Errorf("unknown expression %q", s)
	}
	switch kind {
	case "request":
		if v, ok := ctx.body[name]; ok {
			return v, nil
		}
	case "path":
		if v, ok := ctx.params[name]; ok {
			return v, nil
		}
	case "payment":
		if p, ok := ctx.payment(); ok {
			if v, ok := p[name]; ok {
				return v, nil
			}
		}
	case "saved":
		if v, ok := ctx.saved[name]; ok {
			return v, nil
		}
	default:
		return nil, fmt.Errorf("unknown expression %q", s)
	}
	return nil, fmt.Errorf("cannot resolve %q", s)
}

func (ctx *reqCtx) resolveDelta(expr string) (int64, error) {
	s := strings.TrimSpace(expr)
	sign := int64(1)
	switch {
	case strings.HasPrefix(s, "+"):
		s = s[1:]
	case strings.HasPrefix(s, "-"):
		s, sign = s[1:], -1
	}
	v, err := ctx.resolve(s)
	if err != nil {
		return 0, err
	}
	if n, ok := intOf(v); ok {
		return sign * n, nil
	}
	if str, ok := v.(string); ok {
		n, err := strconv.ParseInt(str, 10, 64)
		if err == nil {
			return sign * n, nil
		}
	}
	return 0, fmt.Errorf("%q is not an integer", expr)
}
