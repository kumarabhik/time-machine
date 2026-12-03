package evaluation

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/testdb"
)

// The statements match scripts/eval/stats.py (CC1) exactly, so the dashboard and
// docs/EVALUATION.md print the same text for the same counts.
func TestRateStatementMatchesTheEvaluationHarness(t *testing.T) {
	for _, tc := range []struct {
		k, n int
		want string
	}{
		{22, 23, "22 of 23 (96%, 95% CI 78.1% to 99.9%)"},
		{0, 23, "0 of 23 (0%, 95% CI 0.0% to 14.8%)"},
		{0, 4, "0 of 4 (0%, 95% CI 0.0% to 60.2%)"},
		{12, 12, "12 of 12 (100%, 95% CI 73.5% to 100.0%)"},
		{81, 83, "81 of 83 (98%, 95% CI 91.6% to 99.7%)"},
		{1, 2, "1 of 2 (50%, 95% CI 1.3% to 98.7%)"},
	} {
		r := RateOf("repair_success_rate", "replay", tc.k, tc.n)
		if r.Statement != tc.want || r.K != tc.k || r.N != tc.n || r.Rate == nil || r.CILow == nil || r.CIHigh == nil {
			t.Errorf("%d of %d: %+v, want %q", tc.k, tc.n, r, tc.want)
		}
		if *r.CILow > *r.Rate || *r.Rate > *r.CIHigh {
			t.Errorf("%d of %d: interval %v..%v does not hold %v", tc.k, tc.n, *r.CILow, *r.CIHigh, *r.Rate)
		}
	}
}

// No data is never a rate: no number, no interval.
func TestRateWithNoData(t *testing.T) {
	r := RateOf("reproduction_rate", "all", 0, 0)
	if r.Rate != nil || r.CILow != nil || r.CIHigh != nil || r.Statement != "no data (0 of 0)" {
		t.Fatalf("%+v", r)
	}
}

func TestDistribution(t *testing.T) {
	if d := DistributionOf("investigation_duration", "replay", "seconds", nil); d.N != 0 || d.Median != nil || d.Min != nil || d.Statement != "no data (n = 0)" {
		t.Errorf("empty: %+v", d)
	}
	d := DistributionOf("investigation_duration", "replay", "seconds", []float64{200, 90.1, 110.4})
	if d.Statement != "n = 3, median 110.4 s, min 90.1 s, max 200.0 s" || *d.Median != 110.4 || d.P95 != nil {
		t.Errorf("odd: %+v", d)
	}
	if d := DistributionOf("provider_requests_per_investigation", "live", "requests", []float64{8, 4, 6, 12}); *d.Median != 7 || d.Statement != "n = 4, median 7.0 requests, min 4.0 requests, max 12.0 requests" {
		t.Errorf("even: %+v", d)
	}
	// p95 only from 20 values (the honesty rule of CC1 and DEC-055): 19 values give none.
	nineteen := make([]float64, 19)
	for i := range nineteen {
		nineteen[i] = float64(i + 1)
	}
	if d := DistributionOf("investigation_duration", "replay", "seconds", nineteen); d.P95 != nil || strings.Contains(d.Statement, "p95") {
		t.Errorf("19 values: %+v", d)
	}
	twenty := append(nineteen, 20)
	if d := DistributionOf("investigation_duration", "replay", "seconds", twenty); d.P95 == nil || *d.P95 != 19 || !strings.Contains(d.Statement, "p95 19.0 s") {
		t.Errorf("20 values: %+v", d) // nearest rank: ceil(0.95 * 20) = 19th value
	}
}

// seed makes project prj_1 with investigations of every kind the summary distinguishes, and
// project prj_2 with one investigation that must never be counted in prj_1.
func seed(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql[:min(len(sql), 70)], err)
		}
	}
	exec(`INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'a@x.test', 'A', 'admin')`)
	exec(`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo'), ('prj_2', 'other')`)
	exec(`INSERT INTO verification_policies (id, name, version, contract_hash, required_checks) VALUES ('pol_1', 'full', 'v1', 'sha256:c', '[]')`)
	for _, p := range []string{"prj_1", "prj_2"} {
		exec(`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ($1, $2, 'local', 'r', 'x')`, "rep_"+p, p)
		exec(`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ($1, $2, $3, 'svc', 'go', '{}', 'h')`, "svc_"+p, p, "rep_"+p)
		exec(`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
			VALUES ($1, $2, $3, 'p', $1, 'http_request_failed', 1, 'production', now(), '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000')`, "evt_"+p, p, "svc_"+p)
		exec(`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
			VALUES ($1, $2, $3, 'production', $1, 1, 'e', 'high', now(), now())`, "inc_"+p, p, "svc_"+p)
	}
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	// id, project, mode, status, reproduction, duration (s, 0 = not finished), verdicts (attempt:verdict:patch?)
	type inv struct {
		id, project, mode, status, repro string
		seconds                          int
		verdicts                         []string
		requests                         []int
	}
	for i, v := range []inv{
		{"inv_a", "prj_1", "replay", "COMPLETED", "MATCHED", 300, []string{"1:GUILTY:p", "2:PROVEN:p"}, []int{4}},
		{"inv_b", "prj_1", "replay", "COMPLETED", "MATCHED", 400, []string{"1:PROVEN:p"}, nil},
		{"inv_c", "prj_1", "replay", "UNRESOLVED", "MATCHED", 500, []string{"1:GUILTY:p", "2:GUILTY:p"}, nil},
		{"inv_d", "prj_1", "live", "COMPLETED", "MATCHED", 380, []string{"1:GUILTY:p", "2:PROVEN:p"}, []int{6, 2}},
		{"inv_e", "prj_1", "live", "COMPLETED", "MATCHED", 600, []string{"1:UNPROVEN:p"}, []int{5}},
		{"inv_f", "prj_1", "replay", "INCONCLUSIVE", "MISMATCHED", 120, []string{"0:UNPROVEN:-"}, nil}, // no patch: not a repair attempt
		{"inv_g", "prj_1", "replay", "WAITING_FOR_CONTEXT", "NOT_ATTEMPTED", 0, nil, nil},
		{"inv_h", "prj_1", "replay", "COMPLETED", "AMBIGUOUS", 200, nil, nil},
		{"inv_x", "prj_2", "replay", "COMPLETED", "MISMATCHED", 9999, []string{"1:GUILTY:p"}, []int{99}},
	} {
		var completed any
		if v.seconds > 0 {
			completed = t0.Add(time.Duration(v.seconds) * time.Second)
		}
		exec(`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash,
				status, reproduction_status, started_at, completed_at)
			VALUES ($1, $2, 'usr_1', 'reproduce_and_repair', $3, $4, 'v1', $1, 'h', $5, $6, $7, $8)`,
			v.id, "inc_"+v.project, v.mode, "evt_"+v.project, v.status, v.repro, t0, completed)
		for _, spec := range v.verdicts {
			parts := strings.Split(spec, ":")
			var patch any
			if parts[2] == "p" {
				patch = "pat_" + v.id + "_" + parts[0]
				exec(`INSERT INTO patches (id, investigation_id, attempt_number, base_commit, edits, tree_hash, patch_hash, status, policy_violations, literal_warnings, provenance)
					VALUES ($1, $2, $3::int, 'c1', '[]', 'sha256:t', 'sha256:p', 'VERIFIED', '[]', '[]', 'LIVE')`, patch, v.id, parts[0])
			}
			exec(`INSERT INTO verdicts (id, investigation_id, patch_id, attempt_number, verdict, policy_id, checks_json, manifest_hash, test_set_hash, document)
				VALUES ($1, $2, $3, $4::int, $5, 'pol_1', '{}', 'sha256:m', 'sha256:t', '{}')`, "vrd_"+v.id+"_"+parts[0], v.id, patch, parts[0], parts[1])
		}
		for j, n := range v.requests {
			exec(`INSERT INTO budget_reservations (id, investigation_id, scope, scope_key, resource, amount, state)
				VALUES ($1, $2, 'investigation', $2, 'provider_requests', $3, 'used')`, "bud_"+v.id+string(rune('0'+j)), v.id, n)
		}
		// A released reservation was never spent: it never counts.
		if i == 0 {
			exec(`INSERT INTO budget_reservations (id, investigation_id, scope, scope_key, resource, amount, state)
				VALUES ('bud_released', 'inv_a', 'investigation', 'inv_a', 'provider_requests', 50, 'released')`)
		}
	}
	return pool
}

func TestSummaryFromStoredInvestigations(t *testing.T) {
	pool := seed(t)
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	s, err := (&Service{Pool: pool, Now: func() time.Time { return now }}).Summary(context.Background(), "prj_1")
	if err != nil {
		t.Fatal(err)
	}
	if s.ProjectID != "prj_1" || !s.GeneratedAt.Equal(now) || s.Investigations != 8 {
		t.Fatalf("header %+v", s)
	}
	rates := map[string]Rate{}
	for _, r := range s.Rates {
		rates[r.Metric+"/"+r.Mode] = r
	}
	// Reproduction: MATCHED 5 of the 7 attempted (MISMATCHED and AMBIGUOUS count, NOT_ATTEMPTED does not).
	if r := rates["reproduction_rate/all"]; r.K != 5 || r.N != 7 {
		t.Errorf("reproduction %+v", r)
	}
	// Repair: investigations with a patch-backed verdict; PROVEN by the latest attempt. Never pooled.
	if r := rates["repair_success_rate/replay"]; r.K != 2 || r.N != 3 {
		t.Errorf("replay repair %+v", r)
	}
	if r := rates["repair_success_rate/live"]; r.K != 1 || r.N != 2 {
		t.Errorf("live repair %+v", r)
	}
	if _, pooled := rates["repair_success_rate/all"]; pooled {
		t.Error("replay and live repairs were pooled")
	}
	dists := map[string]Distribution{}
	for _, d := range s.Distributions {
		dists[d.Metric+"/"+d.Mode] = d
	}
	// Duration: finished investigations only, by mode.
	if d := dists["investigation_duration/replay"]; d.N != 5 || *d.Median != 300 || *d.Min != 120 || *d.Max != 500 {
		t.Errorf("replay duration %+v", d)
	}
	if d := dists["investigation_duration/live"]; d.N != 2 || *d.Median != 490 {
		t.Errorf("live duration %+v", d)
	}
	// Provider requests: spent (used or uncertain) only, per investigation that spent any.
	if d := dists["provider_requests_per_investigation/replay"]; d.N != 1 || *d.Max != 4 {
		t.Errorf("replay requests %+v", d)
	}
	if d := dists["provider_requests_per_investigation/live"]; d.N != 2 || *d.Min != 5 || *d.Max != 8 {
		t.Errorf("live requests %+v", d)
	}
	gaps := map[string]string{}
	for _, g := range s.NotMeasured {
		gaps[g.Metric] = g.Reason
	}
	for _, m := range []string{"false_validation_rate", "root_cause_accuracy", "sandbox_startup", "cost_usd", "cleanup_reliability", "capture_overhead"} {
		if gaps[m] == "" {
			t.Errorf("%s is not listed as not measured", m)
		}
	}
	if len(s.Caveats) < 2 {
		t.Errorf("caveats %v", s.Caveats)
	}
}

func TestSummaryOfAnEmptyProject(t *testing.T) {
	pool := testdb.New(t)
	if _, err := pool.Exec(context.Background(), `INSERT INTO projects (id, name) VALUES ('prj_e', 'empty')`); err != nil {
		t.Fatal(err)
	}
	s, err := (&Service{Pool: pool}).Summary(context.Background(), "prj_e")
	if err != nil {
		t.Fatal(err)
	}
	if s.Investigations != 0 || s.GeneratedAt.IsZero() {
		t.Fatalf("%+v", s)
	}
	for _, r := range s.Rates {
		if r.N != 0 || r.Rate != nil {
			t.Errorf("empty project rate %+v", r)
		}
	}
	for _, d := range s.Distributions {
		if d.N != 0 || d.Median != nil {
			t.Errorf("empty project distribution %+v", d)
		}
	}
}
