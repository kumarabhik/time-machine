package stages_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/artifact"
	"timemachine/backend/internal/collector"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/stages"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/testdb"
	"timemachine/backend/internal/worker"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	r, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func demoSHAs(t *testing.T) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "var", "repos", "payment-service.commits.json"))
	if err != nil {
		t.Skipf("demo history missing (scripts/build_demo_history.py): %v", err)
	}
	var c map[string]struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for k, v := range c {
		out[k] = v.SHA
	}
	return out
}

// zeroInstallmentsPayload is the stored, redacted SDK event of the demo's case 1. The in-app
// frames are the full list the real SDK reports for this panic (observed in the G2 replay,
// RES-022); the strict signature compares all of them (§33.4).
func zeroInstallmentsPayload() []byte {
	b, _ := json.Marshal(map[string]any{
		"event_type": "http_request_failed",
		"request": map[string]any{
			"method": "POST", "path": "/api/payments", "route_template": "POST /api/payments",
			"headers": map[string]any{"Content-Type": "application/json"},
			"body":    map[string]any{"customer_id": "cus_p1", "amount": 1000, "currency": "USD", "installments": 0},
		},
		"response": map[string]any{"status": 500, "outcome_class": "HTTP_500_RECOVERED"},
		"error": map[string]any{
			"type": "runtime.Error: integer divide by zero",
			"frames": []any{
				map[string]any{"function": "payment.CalculateInstallment", "file": "payment/installment.go", "line": 12, "in_app": true},
				map[string]any{"function": "payment.(*Service).Create.func1", "file": "payment/service.go", "line": 0, "in_app": true},
				map[string]any{"function": "store.(*Postgres).InTx.func1", "file": "store/postgres.go", "line": 0, "in_app": true},
				map[string]any{"function": "store.(*Postgres).InTx", "file": "store/postgres.go", "line": 0, "in_app": true},
				map[string]any{"function": "payment.(*Service).Create", "file": "payment/service.go", "line": 0, "in_app": true},
				map[string]any{"function": "api.(*Handler).createPayment", "file": "api/handler.go", "line": 0, "in_app": true},
				map[string]any{"function": "net/http.HandlerFunc.ServeHTTP", "file": "net/http/server.go", "line": 2220, "in_app": false},
			},
		},
	})
	return b
}

type caseOpts struct {
	commit           string // demo commit key, default c1
	withDeployment   bool
	allowApproximate bool
	completeness     string
}

func (o caseOpts) commitKey() string {
	if o.commit == "" {
		return "c1"
	}
	return o.commit
}

// seedCase creates a queued investigation of the zero-installments incident and its job.
func seedCase(t *testing.T, o caseOpts) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql[:40], err)
		}
	}
	exec(`INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'a@x.test', 'A', 'admin')`)
	exec(`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo')`)
	exec(`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'payment-service', 'x')`)
	exec(`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 'payment-service', 'go', '{}', 'h')`)
	dep := any(nil)
	if o.withDeployment {
		exec(`INSERT INTO deployments (id, project_id, service_id, external_id, commit_sha, environment, deployed_at)
			VALUES ('dep_1', 'prj_1', 'svc_1', 'deploy_102', $1, 'production', '2026-11-24T11:20:00Z')`, demoSHAs(t)[o.commitKey()])
		dep = "dep_1"
	}
	if o.completeness == "" {
		o.completeness = `{"request_body":"CAPTURED"}`
	}
	payload := zeroInstallmentsPayload()
	exec(`INSERT INTO events (id, project_id, service_id, deployment_id, producer_id, source_event_id, event_type, schema_version,
			environment, route_template, error_type, occurred_at, payload, payload_digest, capture_completeness)
		VALUES ('evt_1', 'prj_1', 'svc_1', $1, 'p', 'e', 'http_request_failed', 1, 'production', 'POST /api/payments',
			'runtime.Error: integer divide by zero', '2026-11-24T11:32:04Z', $2, $3, $4)`, dep, payload, storage.Digest(payload), o.completeness)
	exec(`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		VALUES ('inc_1', 'prj_1', 'svc_1', 'production', 'fp', 1, 'e', 'high', now(), now())`)
	exec(`INSERT INTO incident_events (incident_id, event_id) VALUES ('inc_1', 'evt_1')`)
	exec(`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, allow_approximate, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		VALUES ('inv_1', 'inc_1', 'usr_1', 'reproduce_only', 'replay', $1, 'evt_1', 'v3.1', 'k', 'h')`, o.allowApproximate)
	if _, err := queue.Enqueue(ctx, pool, queue.NewJob{InvestigationID: "inv_1", Type: stages.JobInvestigate, IdempotencyKey: "investigate:inv_1"}); err != nil {
		t.Fatal(err)
	}
	return pool
}

func deps(t *testing.T, pool *pgxpool.Pool) *stages.Deps {
	t.Helper()
	root := repoRoot(t)
	regs, err := project.LoadRegistrations(root)
	if err != nil {
		t.Fatal(err)
	}
	return &stages.Deps{
		Pool: pool, Store: &artifact.Store{Pool: pool, Dir: t.TempDir()}, Regs: regs, RepoRoot: root,
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Collector: collector.Env{RepoRoot: root, CompilerVersion: "golang:1.26-bookworm", OS: "linux", Arch: "amd64", RNGSeed: 42},
	}
}

func runOne(t *testing.T, pool *pgxpool.Pool, d *stages.Deps) error {
	t.Helper()
	w := &worker.Worker{Queue: &queue.Queue{Pool: pool}, ID: "w1", Lease: 10 * time.Second, Handlers: d.Handlers(),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	did, err := w.RunOnce(context.Background())
	if !did {
		t.Fatal("no job to run")
	}
	return err
}

func status(t *testing.T, pool *pgxpool.Pool) (string, *string) {
	t.Helper()
	var s string
	var fid *string
	if err := pool.QueryRow(context.Background(), `SELECT status, replay_fidelity FROM investigations WHERE id = 'inv_1'`).Scan(&s, &fid); err != nil {
		t.Fatal(err)
	}
	return s, fid
}

func events(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT event_type || ':' || COALESCE(payload->>'to', payload->'feasibility'->>'fidelity', payload->>'stage', '')
		FROM investigation_events WHERE investigation_id = 'inv_1' ORDER BY sequence`)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func jobs(t *testing.T, pool *pgxpool.Pool, jobType string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM jobs WHERE investigation_id = 'inv_1' AND job_type = $1 AND status = 'QUEUED'`, jobType).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// W2: the demo case builds a manifest; the fidelity decides between waiting and reproducing.
func TestManifestStage(t *testing.T) {
	pool := seedCase(t, caseOpts{withDeployment: true})
	if err := runOne(t, pool, deps(t, pool)); err != nil {
		t.Fatal(err)
	}
	st, fid := status(t, pool)
	if fid == nil {
		t.Fatal("no fidelity recorded")
	}
	t.Logf("demo case: fidelity %s, state %s, events %v", *fid, st, events(t, pool))
	var versions int
	_ = pool.QueryRow(context.Background(), `SELECT count(*) FROM replay_manifests WHERE investigation_id = 'inv_1'`).Scan(&versions)
	if versions != 1 {
		t.Fatalf("manifests stored = %d", versions)
	}
	// The demo evidence is APPROXIMATE (DB pre-state and gateway responses are not captured), and
	// APPROXIMATE without an explicit approval must wait (§33.11).
	if *fid != "APPROXIMATE" || st != "WAITING_FOR_CONTEXT" || jobs(t, pool, stages.JobReproduce) != 0 {
		t.Fatalf("fidelity %s state %s: want APPROXIMATE, WAITING_FOR_CONTEXT, no reproduce job", *fid, st)
	}
	want := []string{"status:COLLECTING_EVIDENCE", "status:BUILDING_MANIFEST", "feasibility:" + *fid}
	got := events(t, pool)
	for i, w := range want {
		if i >= len(got) || got[i] != w {
			t.Fatalf("events = %v, want prefix %v", got, want)
		}
	}
}

// An approved approximate replay goes straight to reproduction.
func TestManifestStageApprovedApproximate(t *testing.T) {
	pool := seedCase(t, caseOpts{withDeployment: true, allowApproximate: true})
	if err := runOne(t, pool, deps(t, pool)); err != nil {
		t.Fatal(err)
	}
	st, fid := status(t, pool)
	if st != "REPRODUCING" || jobs(t, pool, stages.JobReproduce) != 1 {
		t.Fatalf("state %s (fidelity %s), want REPRODUCING with a queued reproduce job", st, *fid)
	}
}

// Without a registered deployment the commit is unknown: INCONCLUSIVE with the reason, no manifest.
func TestManifestStageUnknownDeploymentIsInconclusive(t *testing.T) {
	pool := seedCase(t, caseOpts{withDeployment: false})
	if err := runOne(t, pool, deps(t, pool)); err != nil {
		t.Fatal(err)
	}
	st, _ := status(t, pool)
	got := events(t, pool)
	if st != "INCONCLUSIVE" || len(got) == 0 || got[len(got)-1] != "status:INCONCLUSIVE" {
		t.Fatalf("state %s, events %v", st, got)
	}
}

// After context arrives, the next manifest version chains onto the first and marks the supplied
// input INFERRED from human context.
func TestManifestStageBuildsNextVersionWithContext(t *testing.T) {
	pool := seedCase(t, caseOpts{withDeployment: true, completeness: `{}`})
	d := deps(t, pool)
	ctx := context.Background()
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	if st, _ := status(t, pool); st != "WAITING_FOR_CONTEXT" {
		t.Fatalf("state %s, want WAITING_FOR_CONTEXT", st)
	}
	var statusJSON []byte
	_ = pool.QueryRow(ctx, `SELECT input_status_json FROM replay_manifests WHERE investigation_id = 'inv_1' AND manifest_version = 1`).Scan(&statusJSON)
	var inputs map[string]struct{ Status string }
	_ = json.Unmarshal(statusJSON, &inputs)
	answer := ""
	for name, rec := range inputs {
		if rec.Status == "MISSING" || rec.Status == "INFERRED" || rec.Status == "SYNTHETIC" {
			answer = name
			break
		}
	}
	if answer == "" {
		t.Fatalf("waiting with nothing to answer: %s", statusJSON)
	}
	starter := &investigation.Starter{Pool: pool, Store: d.Store}
	if err := starter.SubmitContext(ctx, investigation.ContextSubmission{ProjectID: "prj_1", InvestigationID: "inv_1", SubmittedBy: "usr_1",
		Inputs: []investigation.ContextInput{{Name: answer, Value: "supplied"}}, ProceedApproximate: true}); err != nil {
		t.Fatal(err)
	}
	if err := runOne(t, pool, d); err != nil {
		t.Fatal(err)
	}
	var v2 []byte
	var parent string
	var v1hash string
	if err := pool.QueryRow(ctx, `SELECT input_status_json, content->>'parent_manifest_hash' FROM replay_manifests WHERE investigation_id = 'inv_1' AND manifest_version = 2`).Scan(&v2, &parent); err != nil {
		t.Fatalf("no manifest v2: %v", err)
	}
	_ = pool.QueryRow(ctx, `SELECT content_hash FROM replay_manifests WHERE investigation_id = 'inv_1' AND manifest_version = 1`).Scan(&v1hash)
	var in2 map[string]struct{ Status, Source string }
	_ = json.Unmarshal(v2, &in2)
	if parent != v1hash || in2[answer].Status != "INFERRED" || in2[answer].Source != "human_context" {
		t.Fatalf("v2 parent=%s (v1 %s) %s=%+v", parent, v1hash, answer, in2[answer])
	}
	st, fid := status(t, pool)
	t.Logf("after context: %s, fidelity %s", st, *fid)
	if st != "REPRODUCING" || *fid != "APPROXIMATE" || jobs(t, pool, stages.JobReproduce) != 1 {
		t.Fatalf("approved context: state %s fidelity %s, want REPRODUCING, APPROXIMATE, one reproduce job", st, *fid)
	}
}
