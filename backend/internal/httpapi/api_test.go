package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	tmsdk "timemachine/sdk"

	"timemachine/backend/internal/access"
	"timemachine/backend/internal/artifact"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/branch"
	"timemachine/backend/internal/deployment"
	"timemachine/backend/internal/httpapi"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/reprotrial"
	"timemachine/backend/internal/telemetry"
	"timemachine/backend/internal/testdb"
	"timemachine/backend/internal/timeline"
)

const (
	adminToken  = "test-admin-token"
	ingestToken = "test-ingest-token"
)

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

var now = time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)

func newAPI(t *testing.T) *httptest.Server {
	t.Helper()
	return newAPIWith(t, nil)
}

// newAPIWith is newAPI with a hook to adjust the server before the router is built.
func newAPIWith(t *testing.T, configure func(*httpapi.Server)) *httptest.Server {
	t.Helper()
	pool := testdb.New(t)
	root, _ := filepath.Abs("../../..")
	regs, err := project.LoadRegistrations(root)
	if err != nil {
		t.Fatalf("registrations: %v", err)
	}
	if err := project.Bootstrap(context.Background(), pool, project.Config{
		RepoRoot: root, AdminToken: adminToken, IngestToken: ingestToken,
	}, regs); err != nil {
		t.Fatal(err)
	}
	// Bootstrap is idempotent.
	if err := project.Bootstrap(context.Background(), pool, project.Config{
		RepoRoot: root, AdminToken: adminToken, IngestToken: ingestToken,
	}, regs); err != nil {
		t.Fatalf("second bootstrap: %v", err)
	}
	srv := &httpapi.Server{
		Deployments: &deployment.Service{Pool: pool},
		Telemetry: &telemetry.Service{Pool: pool, Clock: fixedClock{now},
			Redactor: telemetry.PseudonymRedactor{Key: []byte("test-key")}},
		Timeline: &timeline.Service{Pool: pool},
		Investigations: &investigation.Starter{
			Pool: pool, Store: &artifact.Store{Pool: pool, Dir: t.TempDir()},
			Now: func() time.Time { return now }, PolicyVersion: "v3.1", LLMMode: "replay",
			Redactor: telemetry.PseudonymRedactor{Key: []byte("test-key")},
		},
		LLMMode:            "replay",
		Access:             &access.Service{Pool: pool},
		Branches:           &branch.Service{Pool: pool},
		ReproductionTrials: &reprotrial.Service{Pool: pool},
		RepoRoot:           root, Regs: regs,
		EventPoll: 20 * time.Millisecond, Heartbeat: 150 * time.Millisecond, StreamMax: 5 * time.Second,
	}
	if configure != nil {
		configure(srv)
	}
	h, err := httpapi.NewRouter(srv, &auth.Resolver{Pool: pool}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	poolsMu.Lock()
	pools[ts] = pool
	poolsMu.Unlock()
	return ts
}

var (
	poolsMu sync.Mutex
	pools   = map[*httptest.Server]*pgxpool.Pool{}
)

// poolFor returns the database behind a test server, for arranging state directly.
func poolFor(t *testing.T, ts *httptest.Server) *pgxpool.Pool {
	t.Helper()
	poolsMu.Lock()
	defer poolsMu.Unlock()
	return pools[ts]
}

type resp struct {
	status int
	body   map[string]any
}

func (r resp) code() string { c, _ := r.body["code"].(string); return c }

func call(t *testing.T, ts *httptest.Server, method, path, token string, body []byte) resp {
	t.Helper()
	req, _ := http.NewRequest(method, ts.URL+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(r.Body).Decode(&m)
	return resp{status: r.StatusCode, body: m}
}

func event(id string, mutate func(map[string]any)) map[string]any {
	e := map[string]any{
		"event_id": id, "producer_id": "pay-1/deploy_102", "event_type": "http_request_failed",
		"schema_version": 1, "service": "payment-service", "environment": "production",
		"deployment_id": "deploy_102", "occurred_at": "2026-11-24T11:32:04Z",
		"request":  map[string]any{"method": "POST", "path": "/api/payments", "route_template": "/api/payments", "body": map[string]any{"amount": 1000, "installments": 0}},
		"response": map[string]any{"status": 500, "outcome_class": "HTTP_500_RECOVERED"},
		"error": map[string]any{"type": "runtime.Error: integer divide by zero", "frames": []any{
			map[string]any{"function": "payment.CalculateInstallment", "file": "payment/installment.go", "line": 12, "in_app": true},
		}},
	}
	if mutate != nil {
		mutate(e)
	}
	return e
}

func batch(events ...map[string]any) []byte {
	b, _ := json.Marshal(map[string]any{"events": events})
	return b
}

func TestHealth_NoAuthNeeded(t *testing.T) {
	ts := newAPI(t)
	r := call(t, ts, http.MethodGet, "/api/v1/healthz", "", nil)
	if r.status != 200 || r.body["status"] != "ok" || r.body["llm_mode"] != "replay" {
		t.Fatalf("healthz = %d %v", r.status, r.body)
	}
}

func TestIngest_AuthIsEnforcedByContractSecurity(t *testing.T) {
	ts := newAPI(t)
	body := batch(event("e1", nil))
	for _, tc := range []struct{ name, token string }{{"no token", ""}, {"wrong token", "nope"}, {"admin token on ingest route", adminToken}} {
		r := call(t, ts, http.MethodPost, "/api/v1/ingest/events", tc.token, body)
		if r.status != http.StatusUnauthorized || r.code() != "UNAUTHORIZED" || r.body["request_id"] == "" {
			t.Errorf("%s: got %d %v", tc.name, r.status, r.body)
		}
	}
}

func TestIngest_ErrorCodes(t *testing.T) {
	ts := newAPI(t)
	cases := []struct {
		name   string
		body   []byte
		status int
		code   string
	}{
		{"malformed JSON (400)", []byte(`{"events": [`), 400, "MALFORMED_JSON"},
		{"payload over 256 KB (413)", batch(event("big", func(e map[string]any) {
			e["request"].(map[string]any)["body"] = strings.Repeat("x", 300<<10)
		})), 413, "PAYLOAD_TOO_LARGE"},
		{"unknown schema_version (422)", batch(event("v2", func(e map[string]any) { e["schema_version"] = 2 })), 422, "UNSUPPORTED_SCHEMA_VERSION"},
		{"missing required field (422)", batch(event("nofield", func(e map[string]any) { delete(e, "producer_id") })), 422, "VALIDATION_FAILED"},
		{"bad environment (422)", batch(event("env", func(e map[string]any) { e["environment"] = "prod" })), 422, "VALIDATION_FAILED"},
		{"empty batch (422)", []byte(`{"events": []}`), 422, "VALIDATION_FAILED"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, tc.body)
			if r.status != tc.status || r.code() != tc.code {
				t.Fatalf("got %d %q (%v), want %d %q", r.status, r.code(), r.body["message"], tc.status, tc.code)
			}
		})
	}
}

func TestIngest_DedupeConflictUnknownServiceAndClockSkew(t *testing.T) {
	ts := newAPI(t)
	first := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("e1", nil)))
	if first.status != 202 || first.body["accepted"] != 1.0 {
		t.Fatalf("first ingest = %d %v", first.status, first.body)
	}
	// S01: an identical resend is counted once.
	again := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("e1", nil)))
	if again.body["accepted"] != 0.0 || again.body["duplicates"] != 1.0 {
		t.Fatalf("resend = %v", again.body)
	}
	// S02: same id, changed payload -> conflict, never an overwrite.
	changed := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("e1", func(e map[string]any) {
		e["request"].(map[string]any)["body"] = map[string]any{"amount": 1, "installments": 0}
	})))
	rej, _ := changed.body["rejected"].([]any)
	if len(rej) != 1 || rej[0].(map[string]any)["code"] != telemetry.CodeEventPayloadConflict {
		t.Fatalf("changed payload = %v", changed.body)
	}
	// S03: another producer may reuse the same event id.
	other := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("e1", func(e map[string]any) { e["producer_id"] = "pay-2/deploy_102" })))
	if other.body["accepted"] != 1.0 {
		t.Fatalf("other producer = %v", other.body)
	}
	// Unknown service is rejected per event; the rest of the batch still lands.
	mixed := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(
		event("e2", func(e map[string]any) { e["service"] = "ghost-service" }),
		event("e3", nil),
	))
	rej, _ = mixed.body["rejected"].([]any)
	if mixed.body["accepted"] != 1.0 || len(rej) != 1 || rej[0].(map[string]any)["code"] != telemetry.CodeUnknownService {
		t.Fatalf("mixed batch = %v", mixed.body)
	}
	// Clock skew > 5 min is accepted and flagged.
	skewed := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("e4", func(e map[string]any) {
		e["occurred_at"] = now.Add(10 * time.Minute).Format(time.RFC3339)
	})))
	flagged, _ := skewed.body["clock_skew_flagged"].([]any)
	if skewed.body["accepted"] != 1.0 || len(flagged) != 1 || flagged[0] != "e4" {
		t.Fatalf("skewed = %v", skewed.body)
	}
}

func deploymentBody(id, sha string) []byte {
	b, _ := json.Marshal(map[string]any{
		"deployment_id": id, "service": "payment-service", "environment": "production",
		"commit_sha": sha, "deployed_at": "2026-11-24T11:30:00Z", "config_version": "config_v3",
	})
	return b
}

func TestDeployments_IdempotentAndConflicting(t *testing.T) {
	ts := newAPI(t)
	sha := "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"
	r := call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", sha))
	if r.status != 201 || r.body["commit_sha"] != sha || r.body["id"] == "" {
		t.Fatalf("register = %d %v", r.status, r.body)
	}
	if again := call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", sha)); again.status != 200 || again.body["id"] != r.body["id"] {
		t.Fatalf("identical re-register = %d %v", again.status, again.body)
	}
	other := "251dd419db523f33535073c8cb3f78f9b9796d11"
	if c := call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", other)); c.status != 409 || c.code() != "DEPLOYMENT_CONFLICT" {
		t.Fatalf("conflicting re-register = %d %v", c.status, c.body)
	}
	if bad := call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_x", "b7f293c")); bad.status != 422 {
		t.Fatalf("short sha = %d %v", bad.status, bad.body)
	}
}

func TestNotYetBuiltEndpointsSay501(t *testing.T) {
	ts := newAPI(t)
	// /trial, then the Go export, then the guest-session reset were the example until Q04
	// (RES-072), L01 and L02 built them. A server without the demo service (DEC-063) still has
	// no /demo/status.
	r := call(t, ts, http.MethodGet, "/api/v1/demo/status", adminToken, nil)
	if r.status != http.StatusNotImplemented || r.code() != "NOT_IMPLEMENTED" {
		t.Fatalf("got %d %v", r.status, r.body)
	}
}

// End to end: the real SDK collector posts a real panic event to the real API.
func TestSDKToAPI_EndToEnd(t *testing.T) {
	ts := newAPI(t)
	collector := tmsdk.NewCollector(&tmsdk.HTTPSender{URL: ts.URL + "/api/v1/ingest/events", Token: ingestToken}, tmsdk.CollectorConfig{})
	app := tmsdk.Recover(tmsdk.Config{
		Service: "payment-service", Environment: "production", DeploymentID: "deploy_102",
		ProducerID: "e2e-producer", AppModulePrefix: "timemachine/backend/internal/httpapi_test.", Sink: collector,
		Clock: tmsdk.FixedClock{T: now.Add(-time.Minute)},
	})(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		var zero int
		_ = 1000 / zero
	}))
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/payments", strings.NewReader(`{"amount":1000,"installments":0}`)))
	if rec.Code != 500 {
		t.Fatalf("app status %d", rec.Code)
	}
	if err := collector.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	st := collector.Stats()
	if st.Sent != 1 || st.Failed != 0 {
		t.Fatalf("collector stats %+v: the API must accept the SDK's event", st)
	}
}
