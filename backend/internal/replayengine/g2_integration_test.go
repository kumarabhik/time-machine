package replayengine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/inspector"
	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/runnerapi"
	"timemachine/backend/internal/sandbox"
)

// Gate G2 (PLAN_10_DAYS.md Day 4): the zero-installments case replays from a clean sandbox on
// its commit with a MATCHED strict signature, twice, and the correct commit does not match.
//
// Needs Docker, the tm-runtime/tm-runner images (scripts/build_images.sh), the demo history
// (scripts/build_demo_history.py) and the fixture template (scripts/build_fixture_template.sh).
// Set TM_SANDBOX_DATABASE_URL to the sandbox server's superuser URL; skipped otherwise.

func g2Engine(t *testing.T) (*Engine, project.Registration, map[string]string, *pgxpool.Pool) {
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
	if reg.Service == "" {
		t.Fatal("payment-service registration not found")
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
	dbContainer := os.Getenv("TM_SANDBOX_DB_CONTAINER")
	if dbContainer == "" {
		dbContainer = "time-machine-sandbox-db-1"
	}
	e := &Engine{
		Docker:      sandbox.Docker{},
		Cloner:      &sandbox.Cloner{Admin: pool, Template: "payments_tpl_v1"},
		DBContainer: dbContainer,
		RunnerImage: "tm-runner",
		RuntimeImg:  "tm-runtime",
		RepoRoot:    root,
		Inspector:   &inspector.Inspector{BaseURL: inspectorURL()},
	}
	if err := e.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	return e, reg, shas, pool
}

func inspectorURL() string {
	if u := os.Getenv("TM_INSPECTOR_DATABASE_URL"); u != "" {
		return u
	}
	return "postgres://inspector:inspector@127.0.0.1:55433/sandbox?sslmode=disable"
}

// assertNoRowChanges checks the trusted inspector saw the request and saw nothing written.
func assertNoRowChanges(t *testing.T, out Outcome) {
	t.Helper()
	if out.DB == nil {
		t.Fatal("no DB observation: the inspector did not run")
	}
	for _, td := range out.DB.Diff.Tables {
		if !td.Unchanged() {
			t.Errorf("%s changed: %+v", td.Table, td)
		}
	}
}

func zeroInstallments(requestID string) Case {
	return Case{
		Operation: "POST /api/payments",
		Request: runnerapi.RequestSpec{
			Method:      "POST",
			Path:        "/api/payments",
			Headers:     map[string]string{"Content-Type": "application/json"},
			Body:        json.RawMessage(`{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":0}`),
			TimeoutMS:   5000,
			RequestID:   requestID,
			WaitEventMS: 3000,
		},
		ReplayEnv: map[string]string{"FROZEN_TIME": "2026-11-24T11:20:00Z", "RNG_SEED": "42"},
	}
}

func newRunID(t *testing.T) string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "g2_" + hex.EncodeToString(b)
}

// assertNothingLeft proves cleanup by run ID: no container, network or database survives.
func assertNothingLeft(t *testing.T, e *Engine, pool *pgxpool.Pool, runID string) {
	t.Helper()
	ctx := context.Background()
	for _, kind := range [][]string{{"ps", "-aq"}, {"network", "ls", "-q"}} {
		out, err := e.Docker.Run(ctx, nil, append(kind, "--filter", "label="+sandbox.LabelRun+"="+runID)...)
		if err != nil {
			t.Fatal(err)
		}
		if s := strings.TrimSpace(string(out)); s != "" {
			t.Errorf("%v left behind for %s: %s", kind, runID, s)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pg_database WHERE datname LIKE $1", "run_"+runID+"%").Scan(&n); err != nil {
		t.Fatal(err)
	}
	var r int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pg_roles WHERE rolname LIKE $1", "run_"+runID+"%").Scan(&r); err != nil {
		t.Fatal(err)
	}
	if n != 0 || r != 0 {
		t.Errorf("databases=%d roles=%d left behind for %s", n, r, runID)
	}
}

func TestG2ZeroInstallmentsReplaysMatched(t *testing.T) {
	e, reg, shas, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	var sigs []replay.Signature
	for i := 1; i <= 2; i++ {
		runID := newRunID(t)
		out, err := e.Replay(ctx, reg, shas["c1"], nil, runID, 1, zeroInstallments("req_g2_"+runID))
		if err != nil {
			t.Fatalf("replay %d: %v", i, err)
		}
		t.Logf("replay %d: image=%s cached=%v status=%d class=%s type=%q loc=%s:%d frames=%v in %s",
			i, out.Image.Tag, out.Image.Cached, out.Observation.Status, out.Signature.OutcomeClass,
			out.Signature.ErrorType, out.Signature.Location.File, out.Signature.Location.Line, out.Signature.AppFrames, out.Duration)
		assertNothingLeft(t, e, pool, runID)
		assertNoRowChanges(t, out)
		sigs = append(sigs, out.Signature)
	}

	got := sigs[0]
	if got.OutcomeClass != replay.OutcomeHTTP500Recovered ||
		got.ErrorType != "runtime.Error: integer divide by zero" ||
		got.Location != (replay.Location{File: "payment/installment.go", Line: 12}) ||
		len(got.AppFrames) == 0 || got.AppFrames[0] != "payment.CalculateInstallment" {
		t.Fatalf("unexpected c1 signature: %+v", got)
	}
	if r := replay.Match(sigs[0], sigs[1]); r.Status != replay.Matched {
		t.Fatalf("two independent replays of c1 must MATCH: %+v", r)
	}

	// The correct commit, same request: a validation 422, not the divide-by-zero.
	runID := newRunID(t)
	out, err := e.Replay(ctx, reg, shas["c0"], nil, runID, 1, zeroInstallments("req_g2_"+runID))
	if err != nil {
		t.Fatalf("replay c0: %v", err)
	}
	assertNothingLeft(t, e, pool, runID)
	assertNoRowChanges(t, out)
	if out.Signature.OutcomeClass != "HTTP_422" {
		t.Fatalf("c0 should reject zero installments with 422, got %+v (body %s)", out.Signature, out.Observation.Body)
	}
	expectedOnC0 := got
	expectedOnC0.CommitSHA = shas["c0"]
	if r := replay.Match(expectedOnC0, out.Signature); r.Status != replay.Mismatched {
		t.Fatalf("c0 must be MISMATCHED, got %+v", r)
	}
	if r := replay.Match(got, out.Signature); r.Status != replay.Mismatched {
		t.Fatalf("different commit must be MISMATCHED, got %+v", r)
	}
}

// R02: a valid payment on the correct commit reaches the gateway step. Without a mock the gateway
// is unreachable (fail closed, DEC-023), the service answers 502 and the trusted inspector must
// see the transaction rolled back: no row changed. The success-path diff is tested with S04.
func TestReplayObservesRowDiff(t *testing.T) {
	e, reg, shas, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	runID := newRunID(t)
	c := zeroInstallments("req_r02_" + runID)
	c.Request.Body = json.RawMessage(`{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":2}`)
	out, err := e.Replay(ctx, reg, shas["c0"], nil, runID, 1, c)
	if err != nil {
		t.Fatal(err)
	}
	assertNothingLeft(t, e, pool, runID)
	if out.Observation.Status != 502 {
		t.Fatalf("status = %d, body %s; want 502 from the unreachable gateway", out.Observation.Status, out.Observation.Body)
	}
	assertNoRowChanges(t, out)
	if acc, ok := out.DB.After.Table("accounts"); !ok || len(acc.Rows) == 0 {
		t.Errorf("after-snapshot has no accounts: %+v", acc)
	}
}

func gatewayOK(t *testing.T) *mockrec.Plan {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, "demo", "fixtures", "mocks", "payment_gateway-ok-v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var dep mockrec.Dependency
	if err := json.Unmarshal(b, &dep); err != nil {
		t.Fatal(err)
	}
	return &mockrec.Plan{Dependencies: []mockrec.Dependency{dep}}
}

// S04 + R02: with the strict gateway mock a valid payment succeeds; the inspector sees the rows
// and the recorder sees exactly one charge and no refund.
func TestReplayWithStrictMockSuccess(t *testing.T) {
	e, reg, shas, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	runID := newRunID(t)
	c := zeroInstallments("req_s04_" + runID)
	c.Request.Body = json.RawMessage(`{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":2}`)
	c.Mocks = gatewayOK(t)
	out, err := e.Replay(ctx, reg, shas["c0"], nil, runID, 1, c)
	if err != nil {
		t.Fatal(err)
	}
	assertNothingLeft(t, e, pool, runID)
	if out.Observation.Status != 201 {
		t.Fatalf("status = %d, body %s", out.Observation.Status, out.Observation.Body)
	}
	if out.Mocks == nil || !out.Mocks.OK() {
		t.Fatalf("recording = %+v", out.Mocks)
	}
	h := out.Host
	t.Logf("host: %+v", h)
	if !h.Running || h.OOMKilled || h.Samples == 0 || h.MemoryPeakBytes <= 0 || h.MemoryLimit != 512<<20 || h.PIDsPeak <= 0 || h.LogBytes < 0 {
		t.Errorf("host report = %+v", h)
	}
	if out.Mocks.Counts["payment_gateway.charge"] != 1 || out.Mocks.Counts["payment_gateway.refund"] != 0 {
		t.Errorf("counts = %v", out.Mocks.Counts)
	}
	if out.DB == nil {
		t.Fatal("no DB observation")
	}
	pay, _ := out.DB.Diff.Table("payments")
	if len(pay.Inserted) != 1 || pay.Inserted[0].After["amount"] != json.Number("1000") {
		t.Errorf("payments inserted = %+v", pay.Inserted)
	}
	for _, td := range out.DB.Diff.Tables {
		t.Logf("%s: +%d ~%d -%d", td.Table, len(td.Inserted), len(td.Updated), len(td.Deleted))
	}
	if cus, _ := out.DB.Diff.Table("customers"); !cus.Unchanged() {
		t.Errorf("customers changed: %+v", cus)
	}
}

// S04 strictness: a plan with no gateway fixture makes the charge an unexpected call. The app sees
// a failing dependency, the recording is not OK, and nothing is written.
func TestReplayWithStrictMockUnexpectedCall(t *testing.T) {
	e, reg, shas, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	runID := newRunID(t)
	c := zeroInstallments("req_s04u_" + runID)
	c.Request.Body = json.RawMessage(`{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":2}`)
	c.Mocks = &mockrec.Plan{}
	out, err := e.Replay(ctx, reg, shas["c0"], nil, runID, 1, c)
	if err != nil {
		t.Fatal(err)
	}
	assertNothingLeft(t, e, pool, runID)
	if out.Mocks == nil || out.Mocks.OK() || len(out.Mocks.Calls) != 1 || !out.Mocks.Calls[0].Unexpected {
		t.Fatalf("recording = %+v", out.Mocks)
	}
	if out.Observation.Status == 201 {
		t.Fatalf("payment succeeded through an unexpected dependency call")
	}
	assertNoRowChanges(t, out)
}
