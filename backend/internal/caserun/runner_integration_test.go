package caserun

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/inspector"
	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/sandbox"
	"timemachine/backend/internal/trial"
)

// Set TM_SANDBOX_DATABASE_URL to the sandbox server's superuser URL; skipped otherwise.
func realRunner(t *testing.T) (*Runner, project.Registration, map[string]string, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("TM_SANDBOX_DATABASE_URL")
	if url == "" {
		t.Skip("TM_SANDBOX_DATABASE_URL not set")
	}
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	regs, err := project.LoadRegistrations(root)
	if err != nil {
		t.Fatal(err)
	}
	var reg project.Registration
	for _, r := range regs {
		if r.Service == "payment-service" {
			reg = r
		}
	}
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(reg.Repository.CommitsFile)))
	if err != nil {
		t.Fatalf("demo history missing (run scripts/build_demo_history.py): %v", err)
	}
	var commits map[string]struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(b, &commits); err != nil {
		t.Fatal(err)
	}
	shas := map[string]string{}
	for k, v := range commits {
		shas[k] = v.SHA
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	insp := os.Getenv("TM_INSPECTOR_DATABASE_URL")
	if insp == "" {
		insp = "postgres://inspector:inspector@127.0.0.1:55433/sandbox?sslmode=disable"
	}
	e := &replayengine.Engine{
		Docker: sandbox.Docker{}, Cloner: &sandbox.Cloner{Admin: pool, Template: "payments_tpl_v1"},
		DBContainer: "time-machine-sandbox-db-1", RunnerImage: "tm-runner", RuntimeImg: "tm-runtime", RepoRoot: root,
		Inspector: &inspector.Inspector{BaseURL: insp}, Admission: sandbox.NewAdmission(4, sandbox.DefaultPerInvestigation),
	}
	if err := e.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join(root, "demo", "fixtures", "mocks", "payment_gateway-ok-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	plans := func(manifest.Manifest) (*mockrec.Plan, error) {
		var dep mockrec.Dependency
		if err := json.Unmarshal(fixture, &dep); err != nil {
			return nil, err
		}
		return &mockrec.Plan{Dependencies: []mockrec.Dependency{dep}}, nil
	}
	return New(e, plans), reg, shas, pool
}

func demoCase(suite judge.Suite, id, body string) judge.Case {
	return judge.Case{Suite: suite, CaseID: id, Steps: []judge.CaseStep{{Request: judge.CaseRequest{
		Method: "POST", Path: "/api/payments", Body: json.RawMessage(body),
	}}}}
}

func demoRequest(t *testing.T, reg project.Registration, commit, job string, overlay map[string][]byte) trial.RunRequest {
	t.Helper()
	var m manifest.Manifest
	m.ExecutionPolicy.RepeatsPerCase = 3
	m.Determinism.FrozenTime = "2026-11-24T16:45:00Z"
	m.Determinism.RNGSeed = 42
	return trial.RunRequest{
		Lease: &queue.Lease{JobID: job, InvestigationID: "inv_" + job[4:12], Token: 1},
		Reg:   reg, Manifest: m, Commit: commit, Overlay: overlay,
		Cases: []judge.Case{
			demoCase(judge.SuiteReplay, "R0", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":0}`),
			demoCase(judge.SuiteProtected, "PT1", `{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":3}`),
			demoCase(judge.SuiteAdversarial, "P1", `{"customer_id":"cus_nope","amount":1000,"currency":"USD","installments":2}`),
			demoCase(judge.SuiteAdversarial, "P2", `{"customer_id":"cus_p1","amount":500,"currency":"USD","installments":5}`),
			demoCase(judge.SuiteHoldout, "H1", `{"customer_id":"cus_p1","amount":250,"currency":"USD","installments":1}`),
		},
	}
}

func leftovers(t *testing.T, pool *pgxpool.Pool, job string) {
	t.Helper()
	out, err := sandbox.Docker{}.Run(context.Background(), nil, "ps", "-aq", "--filter", "name="+job)
	if err != nil {
		t.Fatal(err)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		t.Errorf("containers left for %s: %s", job, s)
	}
	var n int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM pg_database WHERE datname LIKE $1", "%"+job+"%").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d databases left for %s", n, job)
	}
}

// S09 end to end on the real engine: 5 demo cases x 3 repeats on 2 reused slots, on the correct
// commit c0. Every repeat of every case gives the contract's answer (no stale state, no stale
// connection): 422, 201, 404, 201, 201. Nothing is left behind.
func TestRunnerOnTheRealEngine(t *testing.T) {
	r, reg, shas, pool := realRunner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	job := "job_" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "") + "ab"
	req := demoRequest(t, reg, shas["c0"], job, nil)
	if mode, why, err := r.Mode(ctx, req); err != nil || mode != "slot" {
		t.Fatalf("mode = %s (%s, %v), want slot", mode, why, err)
	}
	start := time.Now()
	runs, err := r.Run(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("5 cases x 3 repeats on 2 slots: %s", time.Since(start))
	leftovers(t, pool, job)
	want := map[string]int{"R0": 422, "PT1": 201, "P1": 404, "P2": 201, "H1": 201}
	if len(runs) != 15 {
		t.Fatalf("runs = %d, want 15", len(runs))
	}
	for _, run := range runs {
		st, ok := run.Outcome.Last()
		if !ok || st.Observation.Status != want[run.CaseID] {
			t.Errorf("%s repeat %d: status %d (%s), want %d", run.CaseID, run.Repeat, st.Observation.Status, st.Observation.Body, want[run.CaseID])
			continue
		}
		if st.DB == nil || st.Mocks == nil || run.Outcome.Host.Samples == 0 {
			t.Errorf("%s repeat %d: missing trusted observations (db %v, mocks %v, samples %d)", run.CaseID, run.Repeat, st.DB != nil, st.Mocks != nil, run.Outcome.Host.Samples)
		}
		if tb, ok := st.DB.Before.Table("payments"); !ok || len(tb.Rows) != 0 {
			t.Errorf("%s repeat %d: payments before the case = %d, want the template's 0", run.CaseID, run.Repeat, len(tb.Rows))
		}
	}
}

// orderDependent passes the stateful check (no package variable, init, go statement or sync) but
// keeps state in the app container's /tmp: the first payment after the app starts is refused.
// On a reused slot the repeats run the cases in rotated orders, so some case's repeats disagree
// (design §35.8 row 3): the leak shows up, it is never hidden.
const orderDependent = `package payment

import (
	"errors"
	"os"
)

// ErrInvalidInstallments is returned when the installment count cannot form a valid plan.
var ErrInvalidInstallments = errors.New("invalid installment count")

// CalculateInstallment splits amount into installments.
func CalculateInstallment(amount, installments int64) (installment, first int64, err error) {
	if installments <= 0 {
		return 0, 0, ErrInvalidInstallments
	}
	if _, statErr := os.Stat("/tmp/tm_seen"); statErr != nil {
		_ = os.WriteFile("/tmp/tm_seen", []byte("1"), 0o600)
		return 0, 0, ErrInvalidInstallments
	}
	installment = amount / installments
	first = amount - installment*(installments-1)
	return installment, first, nil
}
`

func TestRunnerExposesAnOrderDependentCandidate(t *testing.T) {
	r, reg, shas, pool := realRunner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	job := "job_" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "") + "cd"
	req := demoRequest(t, reg, shas["c0"], job, map[string][]byte{"payment/installment.go": []byte(orderDependent)})
	if mode, why, err := r.Mode(ctx, req); err != nil || mode != "slot" {
		t.Fatalf("mode = %s (%s, %v); the /tmp leak is invisible to the AST check, so it must run on slots", mode, why, err)
	}
	runs, err := r.Run(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	leftovers(t, pool, job)
	statuses := map[string]map[int]bool{}
	for _, run := range runs {
		st, _ := run.Outcome.Last()
		if statuses[run.CaseID] == nil {
			statuses[run.CaseID] = map[int]bool{}
		}
		statuses[run.CaseID][st.Observation.Status] = true
	}
	disagree := []string{}
	for id, s := range statuses {
		if len(s) > 1 {
			disagree = append(disagree, id)
		}
	}
	t.Logf("statuses per case: %v", statuses)
	if len(disagree) == 0 {
		t.Fatal("an order-dependent candidate must make some case disagree across the rotated repeats")
	}
}
