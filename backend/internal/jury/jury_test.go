package jury

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/testdb"
)

// seed makes project prj_1 (and an empty prj_2) with one investigation inv_1 in status, whose
// latest verdict (attempt 2) is verdict; attempt 1 was GUILTY. verdict "" means no verdict row.
func seed(t *testing.T, status, verdict string) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
			t.Fatalf("%s: %v", sql[:min(len(sql), 60)], err)
		}
	}
	exec(`INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'a@x.test', 'A', 'admin')`)
	exec(`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo'), ('prj_2', 'other')`)
	exec(`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'r', 'x')`)
	exec(`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 'svc', 'go', '{}', 'h')`)
	exec(`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
		VALUES ('evt_1', 'prj_1', 'svc_1', 'p', 'e', 'http_request_failed', 1, 'production', now(), '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000')`)
	exec(`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		VALUES ('inc_1', 'prj_1', 'svc_1', 'production', 'fp', 1, 'e', 'high', now(), now())`)
	candidate := verdict
	if candidate == "" {
		candidate = "NOT_EVALUATED"
	}
	exec(`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash, status, reproduction_status, candidate_verdict)
		VALUES ('inv_1', 'inc_1', 'usr_1', 'reproduce_and_repair', 'replay', 'evt_1', 'v1', 'k', 'h', $1, 'MATCHED', $2)`, status, candidate)
	if verdict == "" {
		return pool
	}
	exec(`INSERT INTO verification_policies (id, name, version, contract_hash, required_checks) VALUES ('pol_1', 'full', 'v1', 'sha256:c', '[]')`)
	for _, v := range []struct {
		id, verdict string
		attempt     int
	}{{"vrd_1", "GUILTY", 1}, {"vrd_2", verdict, 2}} {
		exec(`INSERT INTO verdicts (id, investigation_id, attempt_number, verdict, policy_id, checks_json, manifest_hash, test_set_hash, document)
			VALUES ($1, 'inv_1', $2, $3, 'pol_1', '{"holdout_suite": {"State": "PASS"}, "business_contract": {"State": "PASS"}}', 'sha256:m', 'sha256:t',
			jsonb_build_object('verdict', $3::text, 'certificate', jsonb_build_object('verdict', $3::text, 'human_decision', 'PENDING')))`, v.id, v.attempt, v.verdict)
	}
	return pool
}

func count(t *testing.T, pool *pgxpool.Pool, sql string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func req(action, reason string) Request {
	return Request{ProjectID: "prj_1", InvestigationID: "inv_1", ActorID: "usr_1", Action: action, Reason: reason}
}

// Which actions override the Judge: accepting anything but PROVEN, rejecting PROVEN. Nothing else.
func TestOverridesJudge(t *testing.T) {
	for _, tc := range []struct {
		action, verdict string
		want            bool
	}{
		{Accept, "PROVEN", false}, {Reject, "PROVEN", true},
		{Accept, "GUILTY", true}, {Reject, "GUILTY", false},
		{Accept, "UNPROVEN", true}, {Reject, "UNPROVEN", false},
		{Accept, "MITIGATED", true}, {Reject, "MITIGATED", false},
		{Comment, "PROVEN", false}, {Comment, "GUILTY", false},
	} {
		if got := OverridesJudge(tc.action, tc.verdict); got != tc.want {
			t.Errorf("%s of %s: %v, want %v", tc.action, tc.verdict, got, tc.want)
		}
	}
}

func TestRecordAnOverrideLogsItAndKeepsTheJudgesVerdict(t *testing.T) {
	pool := seed(t, "COMPLETED", "PROVEN")
	ctx := context.Background()
	var before string
	if err := pool.QueryRow(ctx, `SELECT jsonb_agg(to_jsonb(v) ORDER BY id)::text FROM verdicts v`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	s := &Service{Pool: pool}
	a, err := s.Record(ctx, req(Reject, "  the refund path still double-credits on retry  "))
	if err != nil {
		t.Fatal(err)
	}
	if !a.OverridesJudge || a.JudgeVerdict != "PROVEN" || a.VerdictID != "vrd_2" || a.Reason != "the refund path still double-credits on retry" ||
		a.ActorID != "usr_1" || !strings.HasPrefix(a.LedgerEntry, "E") || !strings.HasPrefix(a.AuditEventID, "aud_") || a.ID == "" {
		t.Fatalf("%+v", a)
	}

	// The Judge's verdict, checks and certificate are byte for byte what they were.
	var after string
	if err := pool.QueryRow(ctx, `SELECT jsonb_agg(to_jsonb(v) ORDER BY id)::text FROM verdicts v`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("the verdicts changed:\n%s\n%s", before, after)
	}
	var candidate, human, status string
	var version int
	if err := pool.QueryRow(ctx, `SELECT candidate_verdict, human_decision, status, version FROM investigations WHERE id = 'inv_1'`).Scan(&candidate, &human, &status, &version); err != nil {
		t.Fatal(err)
	}
	if candidate != "PROVEN" || human != "REJECTED" || status != "COMPLETED" || version != 1 {
		t.Fatalf("candidate %s human %s status %s version %d", candidate, human, status, version)
	}

	// Logged in the ledger (with the override named) and the audit events.
	var source, result, observed, expected, digest string
	if err := pool.QueryRow(ctx, `SELECT source, result, observed, expected, digest FROM evidence_ledger WHERE entry_key = $1 AND investigation_id = 'inv_1'`,
		a.LedgerEntry).Scan(&source, &result, &observed, &expected, &digest); err != nil {
		t.Fatal(err)
	}
	if source != "jury" || result != "INFO" || !strings.Contains(observed, "OVERRIDE") || !strings.Contains(observed, "REJECTED") ||
		!strings.Contains(observed, "double-credits") || !strings.Contains(expected, "PROVEN") || !strings.HasPrefix(digest, "sha256:") {
		t.Fatalf("ledger %s %s %q %q %s", source, result, observed, expected, digest)
	}
	var action, actor, resource, meta string
	if err := pool.QueryRow(ctx, `SELECT action, actor_id, resource_id, metadata::text FROM audit_events WHERE id = $1`, a.AuditEventID).Scan(&action, &actor, &resource, &meta); err != nil {
		t.Fatal(err)
	}
	if action != "jury.override" || actor != "usr_1" || resource != "inv_1" || !strings.Contains(meta, a.ID) {
		t.Fatalf("audit %s %s %s %s", action, actor, resource, meta)
	}

	// The jury row is append-only, like the ledger.
	if _, err := pool.Exec(ctx, `UPDATE jury_actions SET reason = 'x'`); err == nil {
		t.Fatal("a jury action was updated")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM jury_actions`); err == nil {
		t.Fatal("a jury action was deleted")
	}
}

func TestRecordAgreementAndCommentAreNotOverrides(t *testing.T) {
	pool := seed(t, "COMPLETED", "GUILTY")
	ctx := context.Background()
	s := &Service{Pool: pool}
	c, err := s.Record(ctx, Request{ProjectID: "prj_1", InvestigationID: "inv_1", ActorID: "usr_1", Action: Comment, Reason: "holdout 3 looks weak", Check: "holdout_suite"})
	if err != nil || c.OverridesJudge || c.Check != "holdout_suite" {
		t.Fatalf("comment %+v %v", c, err)
	}
	var human string
	_ = pool.QueryRow(ctx, `SELECT human_decision FROM investigations WHERE id = 'inv_1'`).Scan(&human)
	if human != "PENDING" {
		t.Fatalf("a comment changed the decision to %s", human)
	}
	r, err := s.Record(ctx, req(Reject, "agree with the Judge"))
	if err != nil || r.OverridesJudge {
		t.Fatalf("reject of GUILTY %+v %v", r, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE action = 'jury.override'`); n != 0 {
		t.Fatalf("%d override audits", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM audit_events WHERE action IN ('jury.comment', 'jury.decision')`); n != 2 {
		t.Fatalf("%d audits", n)
	}

	// The record shows the Judge's verdict beside the human decision and both actions, oldest first.
	rec, err := s.Get(ctx, "prj_1", "inv_1")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Judge == nil || rec.Judge.Verdict != "GUILTY" || rec.Judge.VerdictID != "vrd_2" || rec.Judge.AttemptNumber != 2 ||
		rec.HumanDecision != "REJECTED" || len(rec.Actions) != 2 || rec.Actions[0].Action != Comment || rec.Actions[1].Action != Reject {
		t.Fatalf("%+v", rec)
	}
}

// A later decision replaces the human decision; both stay in the record.
func TestALaterDecisionReplacesTheEarlierOne(t *testing.T) {
	pool := seed(t, "UNRESOLVED", "UNPROVEN")
	ctx := context.Background()
	s := &Service{Pool: pool}
	if _, err := s.Record(ctx, req(Accept, "the evidence gap is the missing holdout only")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Record(ctx, req(Reject, "on reflection, not without the holdout")); err != nil {
		t.Fatal(err)
	}
	rec, err := s.Get(ctx, "prj_1", "inv_1")
	if err != nil || rec.HumanDecision != "REJECTED" || len(rec.Actions) != 2 || !rec.Actions[0].OverridesJudge || rec.Actions[1].OverridesJudge {
		t.Fatalf("%+v %v", rec, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM evidence_ledger WHERE source = 'jury'`); n != 2 {
		t.Fatalf("%d ledger entries", n)
	}
}

// Fail closed: every refusal writes nothing at all.
func TestRecordRefusals(t *testing.T) {
	long := strings.Repeat("x", MaxReason+1)
	for _, tc := range []struct {
		name, status, verdict string
		r                     Request
		want                  error
	}{
		{"unknown investigation", "COMPLETED", "PROVEN", Request{InvestigationID: "inv_x"}, ErrNotFound},
		{"another project's investigation", "COMPLETED", "PROVEN", Request{ProjectID: "prj_2"}, ErrNotFound},
		{"still running", "VALIDATING", "PROVEN", Request{}, ErrActive},
		{"cancelling", "CANCELLING", "PROVEN", Request{}, ErrActive},
		{"no verdict issued", "COMPLETED", "", Request{}, ErrNoVerdict},
		{"latest verdict not evaluated", "COMPLETED", "NOT_EVALUATED", Request{}, ErrNoVerdict},
		{"unknown action", "COMPLETED", "PROVEN", Request{Action: "OVERRULE"}, ErrInvalid},
		{"empty action", "COMPLETED", "PROVEN", Request{Action: "-"}, ErrInvalid},
		{"empty reason", "COMPLETED", "PROVEN", Request{Reason: "-"}, ErrInvalid},
		{"whitespace reason", "COMPLETED", "PROVEN", Request{Reason: " \t\n "}, ErrInvalid},
		{"reason one over the limit", "COMPLETED", "PROVEN", Request{Reason: long}, ErrInvalid},
		{"no actor", "COMPLETED", "PROVEN", Request{ActorID: "-"}, ErrInvalid},
		{"a check the verdict does not have", "COMPLETED", "PROVEN", Request{Check: "made_up_check"}, ErrUnknownCheck},
		{"a malformed check", "COMPLETED", "PROVEN", Request{Check: "Holdout Suite"}, ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := seed(t, tc.status, tc.verdict)
			r := req(Reject, "a reason")
			if tc.r.ProjectID != "" {
				r.ProjectID = tc.r.ProjectID
			}
			if tc.r.InvestigationID != "" {
				r.InvestigationID = tc.r.InvestigationID
			}
			if tc.r.Action != "" {
				r.Action = strings.TrimPrefix(tc.r.Action, "-")
			}
			if tc.r.Reason != "" {
				r.Reason = strings.TrimPrefix(tc.r.Reason, "-")
			}
			if tc.r.ActorID == "-" {
				r.ActorID = ""
			}
			r.Check = tc.r.Check
			if _, err := (&Service{Pool: pool}).Record(context.Background(), r); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			n := count(t, pool, `SELECT count(*) FROM jury_actions`) + count(t, pool, `SELECT count(*) FROM evidence_ledger`) +
				count(t, pool, `SELECT count(*) FROM audit_events`) + count(t, pool, `SELECT count(*) FROM investigations WHERE human_decision <> 'PENDING'`)
			if n != 0 {
				t.Fatalf("a refusal wrote %d rows", n)
			}
		})
	}
}

// The reason is bounded at MaxReason characters (not bytes): exactly the limit is accepted.
func TestReasonLimitInCharacters(t *testing.T) {
	pool := seed(t, "COMPLETED", "PROVEN")
	reason := strings.Repeat("é", MaxReason)
	a, err := (&Service{Pool: pool}).Record(context.Background(), req(Comment, reason))
	if err != nil || a.Reason != reason {
		t.Fatalf("%v", err)
	}
}

// Concurrent decisions are serialized on the investigation row: every action gets its own ledger
// key and the final human decision is the last one recorded.
func TestConcurrentDecisions(t *testing.T) {
	pool := seed(t, "COMPLETED", "PROVEN")
	s := &Service{Pool: pool}
	var wg sync.WaitGroup
	errs := make([]error, 10)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			action := Accept
			if i%2 == 1 {
				action = Reject
			}
			_, errs[i] = s.Record(context.Background(), req(action, "reviewer "+string(rune('a'+i))))
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, pool, `SELECT count(DISTINCT ledger_entry) FROM jury_actions`); n != 10 {
		t.Fatalf("%d distinct ledger keys", n)
	}
	var last, human string
	if err := pool.QueryRow(context.Background(), `SELECT action FROM jury_actions ORDER BY seq DESC LIMIT 1`).Scan(&last); err != nil {
		t.Fatal(err)
	}
	_ = pool.QueryRow(context.Background(), `SELECT human_decision FROM investigations WHERE id = 'inv_1'`).Scan(&human)
	if want := map[string]string{Accept: "ACCEPTED", Reject: "REJECTED"}[last]; human != want {
		t.Fatalf("last action %s, decision %s", last, human)
	}
}

func TestGetRecord(t *testing.T) {
	ctx := context.Background()
	pool := seed(t, "COMPLETED", "")
	s := &Service{Pool: pool}
	rec, err := s.Get(ctx, "prj_1", "inv_1")
	if err != nil || rec.Judge != nil || rec.HumanDecision != "PENDING" || len(rec.Actions) != 0 {
		t.Fatalf("no verdict yet: %+v %v", rec, err)
	}
	if _, err := s.Get(ctx, "prj_2", "inv_1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other project: %v", err)
	}
	if _, err := s.Get(ctx, "prj_1", "inv_x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}
