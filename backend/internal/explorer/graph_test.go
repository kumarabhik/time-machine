package explorer

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/project"
	"timemachine/backend/internal/testdb"
)

func registrations() []project.Registration {
	var r project.Registration
	r.Service = "payment-service"
	r.Routes = []project.Route{{Route: "POST /api/refunds"}, {Route: "POST /api/payments"}}
	r.Dependencies = []project.Dependency{
		{Name: "payment_gateway", Operations: map[string]string{"charge": "POST /v1/charges", "refund": "POST /v1/refunds"}},
		{Name: "ledger_api", Operations: map[string]string{"post": "POST /v1/entries"}},
	}
	return []project.Registration{r}
}

// seedRuns makes projects prj_1 (services payment-service, registered, and orders, not registered)
// and prj_2, each with one investigation, and sandbox runs carrying recorded mock calls.
func seedRuns(t *testing.T) *pgxpool.Pool {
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
	for _, s := range []struct{ id, project, name string }{
		{"svc_pay", "prj_1", "payment-service"}, {"svc_ord", "prj_1", "orders"}, {"svc_pay2", "prj_2", "payment-service"},
	} {
		exec(`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ($1, $2, 'local', $1, 'x')`, "rep_"+s.id, s.project)
		exec(`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ($1, $2, $3, $4, 'go', '{}', 'h')`,
			s.id, s.project, "rep_"+s.id, s.name)
	}
	for _, v := range []struct{ inv, project, svc string }{{"inv_1", "prj_1", "svc_pay"}, {"inv_2", "prj_2", "svc_pay2"}} {
		exec(`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
			VALUES ($1, $2, $3, 'p', $1, 'http_request_failed', 1, 'production', now(), '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000')`, "evt_"+v.inv, v.project, v.svc)
		exec(`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
			VALUES ($1, $2, $3, 'production', $1, 1, 'e', 'high', now(), now())`, "inc_"+v.inv, v.project, v.svc)
		exec(`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
			VALUES ($1, $2, 'usr_1', 'reproduce_only', 'replay', $3, 'v1', $1, 'h')`, v.inv, "inc_"+v.inv, "evt_"+v.inv)
		exec(`INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
			VALUES ($1, $2, 1, '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000', 'APPROXIMATE', '{}')`, "man_"+v.inv, v.inv)
	}
	for _, r := range []struct{ id, manifest, outcome string }{
		{"run_1", "man_inv_1", `{"mock_calls": {"counts": {"payment_gateway.charge": 1, "payment_gateway.refund": 0}, "ok": true}}`},
		{"run_2", "man_inv_1", `{"mock_calls": {"counts": {"payment_gateway.charge": 2, "ledger_api.post": 1}, "ok": true}}`},
		{"run_3", "man_inv_1", `{"duration_ms": 10}`}, // no recording: not an observed run
		{"run_4", "man_inv_1", `{"mock_calls": {"counts": {"fraud_api.check": 1}, "ok": false}}`},
		{"run_x", "man_inv_2", `{"mock_calls": {"counts": {"payment_gateway.charge": 100}, "ok": true}}`},
	} {
		exec(`INSERT INTO sandbox_runs (id, manifest_id, run_type, status, commit_sha, outcome) VALUES ($1, $2, 'BASELINE', 'COMPLETED', 'c1', $3)`, r.id, r.manifest, r.outcome)
	}
	return pool
}

func TestGraphFromRegistrationsAndRecordedCalls(t *testing.T) {
	g, err := (&Service{Pool: seedRuns(t), Regs: registrations()}).Graph(context.Background(), "prj_1")
	if err != nil {
		t.Fatal(err)
	}
	if g.ProjectID != "prj_1" || g.ObservedRuns != 3 || len(g.Services) != 2 || len(g.Notes) == 0 {
		t.Fatalf("graph %+v", g)
	}
	// Services sorted by name: orders has no registration, so no routes or dependencies.
	if o := g.Services[0]; o.Service != "orders" || len(o.Routes) != 0 || len(o.Dependencies) != 0 {
		t.Errorf("orders %+v", o)
	}
	pay := g.Services[1]
	if pay.Service != "payment-service" || len(pay.Routes) != 2 || pay.Routes[0] != "POST /api/payments" {
		t.Fatalf("payment-service %+v", pay)
	}
	deps := map[string]DependencyNode{}
	for _, d := range pay.Dependencies {
		deps[d.Name] = d
	}
	if len(deps) != 3 {
		t.Fatalf("dependencies %+v", pay.Dependencies)
	}
	gw := deps["payment_gateway"]
	if gw.ObservedCalls != 3 || len(gw.Operations) != 2 {
		t.Fatalf("gateway %+v", gw)
	}
	if op := gw.Operations[0]; op.Operation != "charge" || op.Endpoint != "POST /v1/charges" || !op.Declared || op.ObservedCalls != 3 {
		t.Errorf("charge %+v", op)
	}
	if op := gw.Operations[1]; op.Operation != "refund" || !op.Declared || op.ObservedCalls != 0 {
		t.Errorf("refund %+v", op) // declared and never called: shown with 0
	}
	if l := deps["ledger_api"]; l.ObservedCalls != 1 {
		t.Errorf("ledger %+v", l)
	}
	// A call to an undeclared dependency is shown, marked undeclared, never hidden.
	f := deps["fraud_api"]
	if f.ObservedCalls != 1 || len(f.Operations) != 1 || f.Operations[0].Declared || f.Operations[0].Endpoint != "" {
		t.Errorf("undeclared %+v", f)
	}
}

func TestGraphOfAnEmptyProject(t *testing.T) {
	pool := testdb.New(t)
	if _, err := pool.Exec(context.Background(), `INSERT INTO projects (id, name) VALUES ('prj_e', 'empty')`); err != nil {
		t.Fatal(err)
	}
	g, err := (&Service{Pool: pool, Regs: registrations()}).Graph(context.Background(), "prj_e")
	if err != nil || g.ObservedRuns != 0 || len(g.Services) != 0 || g.Services == nil {
		t.Fatalf("%+v %v", g, err)
	}
}
