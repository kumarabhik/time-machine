package collector_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/collector"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/testdb"
)

func root(t *testing.T) string {
	t.Helper()
	r, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func registration(t *testing.T) project.Registration {
	t.Helper()
	regs, err := project.LoadRegistrations(root(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range regs {
		if r.Service == "payment-service" {
			return r
		}
	}
	t.Fatal("payment-service not registered")
	return project.Registration{}
}

func c1SHA(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root(t), "var", "repos", "payment-service.commits.json"))
	if err != nil {
		t.Skipf("demo history missing (scripts/build_demo_history.py): %v", err)
	}
	var c map[string]struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c["c1"].SHA
}

// failurePayload is the zero-installments occurrence as the SDK reports and ingest stores it.
func failurePayload(mut func(map[string]any)) []byte {
	p := map[string]any{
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
				map[string]any{"function": "payment.(*Service).Create.func1", "file": "payment/service.go", "line": 50, "in_app": true},
				map[string]any{"function": "net/http.HandlerFunc.ServeHTTP", "file": "net/http/server.go", "line": 2220, "in_app": false},
			},
		},
	}
	if mut != nil {
		mut(p)
	}
	b, _ := json.Marshal(p)
	return b
}

type seedOpts struct {
	withDeployment bool
	payload        []byte
	completeness   string
	routeTemplate  string // events.route_template; default POST /api/payments
}

func seed(t *testing.T, o seedOpts) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	ctx := context.Background()
	sha := c1SHA(t)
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
			VALUES ('dep_1', 'prj_1', 'svc_1', 'deploy_102', $1, 'production', '2026-11-24T11:20:00Z')`, sha)
		dep = "dep_1"
	}
	if o.payload == nil {
		o.payload = failurePayload(nil)
	}
	if o.completeness == "" {
		o.completeness = `{"request_body":"CAPTURED"}`
	}
	if o.routeTemplate == "" {
		o.routeTemplate = "POST /api/payments"
	}
	exec(`INSERT INTO events (id, project_id, service_id, deployment_id, producer_id, source_event_id, event_type, schema_version,
			environment, route_template, error_type, occurred_at, payload, payload_digest, capture_completeness)
		VALUES ('evt_1', 'prj_1', 'svc_1', $1, 'p', 'e', 'http_request_failed', 1, 'production', $5,
			'runtime.Error: integer divide by zero', '2026-11-24T11:32:04Z', $2, $3, $4)`,
		dep, o.payload, storage.Digest(o.payload), o.completeness, o.routeTemplate)
	exec(`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		VALUES ('inc_1', 'prj_1', 'svc_1', 'production', 'fp', 1, 'e', 'high', now(), now())`)
	exec(`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		VALUES ('inv_1', 'inc_1', 'usr_1', 'reproduce_and_repair', 'replay', 'evt_1', 'v1', 'k', 'h')`)
	return pool
}

func env(t *testing.T) collector.Env {
	return collector.Env{RepoRoot: root(t), CompilerVersion: "go1.26", OS: "linux", Arch: "amd64", RNGSeed: 42}
}

func validator(t *testing.T) *manifest.Validator {
	t.Helper()
	v, err := manifest.NewValidator(root(t))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

var digestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func TestCollect_ZeroInstallmentsOccurrence(t *testing.T) {
	pool := seed(t, seedOpts{withDeployment: true})
	s, err := collector.Collect(context.Background(), pool, "inv_1", registration(t), env(t), validator(t))
	if err != nil {
		t.Fatal(err)
	}
	m := s.Manifest
	if m.Source.CommitSHA != c1SHA(t) || m.Source.DeploymentID != "deploy_102" || m.PinnedOccurrenceID != "evt_1" {
		t.Fatalf("source: %+v", m.Source)
	}
	// The DB pre-state is a synthetic fixture: honest fidelity is APPROXIMATE, never HIGH.
	if m.Fidelity != manifest.FidelityApproximate {
		t.Fatalf("fidelity %s, want APPROXIMATE; inputs %+v", m.Fidelity, m.InputStatus)
	}
	sig := m.ExpectedFailure.StrictSignature
	if sig.OutcomeClass != "HTTP_500_RECOVERED" || sig.Location.File != "payment/installment.go" || sig.Location.Line != 12 ||
		len(sig.AppFrames) != 2 || sig.Operation != "POST /api/payments" || sig.CommitSHA != m.Source.CommitSHA {
		t.Fatalf("expected signature: %+v", sig)
	}
	for name, d := range map[string]string{"migration": m.Database.MigrationChecksum, "fixture": m.Database.FixtureDigest,
		"contract": m.Contract.ContractHash, "suite": m.TestSets.ProtectedSuiteHash} {
		if !digestRe.MatchString(d) {
			t.Errorf("%s digest %q", name, d)
		}
	}
	if m.TestSets.HoldoutHash == nil || m.Contract.ContractVersion != 1 {
		t.Fatalf("contract/holdout pins: %+v %+v", m.Contract, m.TestSets)
	}
	// RQ-2 (DEC-034): the registered gateway fixture is linked as a strict mock. It was written by
	// hand, not recorded in production, so its input status is SYNTHETIC, never CAPTURED.
	if m.InputStatus["rng_seed"].Status != manifest.StatusInferred || m.InputStatus["payment_gateway_responses"].Status != manifest.StatusSynthetic {
		t.Fatalf("honest statuses: %+v", m.InputStatus)
	}
	if len(m.Dependencies) != 1 {
		t.Fatalf("dependencies %+v, want the payment_gateway strict mock", m.Dependencies)
	}
	dep := m.Dependencies[0]
	if dep.Name != "payment_gateway" || dep.Mode != "strict-mock" || dep.FixtureRef != "demo/fixtures/mocks/payment_gateway-ok-v1.json" ||
		!digestRe.MatchString(dep.FixtureDigest) || dep.MockVersion == "" {
		t.Fatalf("dependency %+v", dep)
	}
	if string(m.Scenario.Steps[0].Request.Body) != `{"amount":1000,"currency":"USD","customer_id":"cus_p1","installments":0}` {
		t.Fatalf("body %s", m.Scenario.Steps[0].Request.Body)
	}

	// Same evidence → same hash (the manifest is a pure function of its inputs).
	again, err := collector.Collect(context.Background(), pool, "inv_1", registration(t), env(t), validator(t))
	if err != nil || again.ContentHash != s.ContentHash {
		t.Fatalf("hash not stable: %s vs %s (%v)", s.ContentHash, again.ContentHash, err)
	}
}

// RQ-2: a dependency without a registered fixture stays MISSING with no mock (calls fail
// closed), and a registered fixture that can't be read stops the build.
func TestCollect_DependencyFixtureRules(t *testing.T) {
	pool := seed(t, seedOpts{withDeployment: true})
	reg := registration(t)
	reg.Dependencies = append([]project.Dependency(nil), reg.Dependencies...)
	reg.Dependencies[0].Fixture = ""
	s, err := collector.Collect(context.Background(), pool, "inv_1", reg, env(t), validator(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Manifest.Dependencies) != 0 || s.Manifest.InputStatus["payment_gateway_responses"].Status != manifest.StatusMissing {
		t.Fatalf("no fixture: deps %+v status %+v", s.Manifest.Dependencies, s.Manifest.InputStatus["payment_gateway_responses"])
	}
	for _, bad := range []string{"demo/fixtures/mocks/nope.json", "../outside.json", "/etc/passwd"} {
		reg.Dependencies[0].Fixture = bad
		if _, err := collector.Collect(context.Background(), pool, "inv_1", reg, env(t), validator(t)); err == nil {
			t.Errorf("fixture %q accepted", bad)
		}
	}
}

func TestCollect_FailsWithoutRegisteredDeployment(t *testing.T) {
	pool := seed(t, seedOpts{withDeployment: false})
	_, err := collector.Collect(context.Background(), pool, "inv_1", registration(t), env(t), validator(t))
	if !errors.Is(err, collector.ErrUnknownDeployment) {
		t.Fatalf("got %v, want ErrUnknownDeployment", err)
	}
}

func TestCollect_MissingBodyIsForensic(t *testing.T) {
	pool := seed(t, seedOpts{withDeployment: true, completeness: `{"request_body":"MISSING"}`,
		payload: failurePayload(func(p map[string]any) { delete(p["request"].(map[string]any), "body") })})
	s, err := collector.Collect(context.Background(), pool, "inv_1", registration(t), env(t), validator(t))
	if err != nil {
		t.Fatal(err)
	}
	if s.Manifest.Fidelity != manifest.FidelityForensic || s.Feasibility.CanReplay {
		t.Fatalf("missing required body must be FORENSIC and not replayable: %s %+v", s.Manifest.Fidelity, s.Feasibility)
	}
}

func TestCollect_RedactedBodyFieldIsRecorded(t *testing.T) {
	pool := seed(t, seedOpts{withDeployment: true, payload: failurePayload(func(p map[string]any) {
		p["redacted_fields"] = []any{"/request/body/customer_id", "/request/headers/Authorization"}
	})})
	s, err := collector.Collect(context.Background(), pool, "inv_1", registration(t), env(t), validator(t))
	if err != nil {
		t.Fatal(err)
	}
	if s.Manifest.InputStatus["request_body"].Status != manifest.StatusRedacted {
		t.Fatalf("body status %+v", s.Manifest.InputStatus["request_body"])
	}
	rf := s.Manifest.RedactedFields
	if len(rf) != 1 || rf[0].Path != "/scenario/steps/0/request/body/customer_id" || !rf[0].BehaviorPreserved {
		t.Fatalf("redacted fields %+v", rf)
	}
}

func TestCollect_UnregisteredRouteHasNoContract(t *testing.T) {
	pool := seed(t, seedOpts{withDeployment: true})
	if _, err := pool.Exec(context.Background(), `UPDATE events SET route_template = 'GET /api/unknown'`); err != nil {
		t.Fatal(err)
	}
	_, err := collector.Collect(context.Background(), pool, "inv_1", registration(t), env(t), validator(t))
	if !errors.Is(err, collector.ErrNoContract) {
		t.Fatalf("got %v, want ErrNoContract", err)
	}
}

func TestStore_ImmutableVersionChain(t *testing.T) {
	pool := seed(t, seedOpts{withDeployment: true})
	ctx := context.Background()
	v := validator(t)
	s, err := collector.Collect(ctx, pool, "inv_1", registration(t), env(t), v)
	if err != nil {
		t.Fatal(err)
	}
	id, err := collector.Store(ctx, pool, s)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := collector.Store(ctx, pool, s); err != nil || again != id {
		t.Fatalf("identical re-store must be idempotent: %s %v", again, err)
	}

	// The stored row cannot be changed in place.
	if _, err := pool.Exec(ctx, `UPDATE replay_manifests SET fidelity = 'HIGH' WHERE id = $1`, id); err == nil {
		t.Fatal("UPDATE of a stored manifest must be refused")
	}

	// Version 2 must chain onto version 1.
	m2 := s.Manifest
	m2.ManifestVersion = 2
	m2.Assumptions = append(append([]string{}, m2.Assumptions...), "User supplied auth context")
	m2.ParentManifestHash = "sha256:" + "0000000000000000000000000000000000000000000000000000000000000000"
	bad, err := manifest.Seal(m2, s.Manifest.InputStatus, v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := collector.Store(ctx, pool, bad); !errors.Is(err, collector.ErrParentMismatch) {
		t.Fatalf("wrong parent: got %v", err)
	}
	m2.ParentManifestHash = s.ContentHash
	good, err := manifest.Seal(m2, s.Manifest.InputStatus, v)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := collector.Store(ctx, pool, good)
	if err != nil || id2 == id {
		t.Fatalf("version 2: %s %v", id2, err)
	}

	// A different version 1 for the same investigation is refused.
	s.Manifest.Assumptions = append(s.Manifest.Assumptions, "tampered")
	tampered, err := manifest.Seal(s.Manifest, s.Manifest.InputStatus, v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := collector.Store(ctx, pool, tampered); err == nil {
		t.Fatal("rewriting version 1 must fail")
	}
}

// DEC-058 (ERR-047, design §33.11): a route's human-written setup runs before the captured
// request, which is bound to the values the setup saved. The setup is SYNTHETIC: it was not
// captured, so fidelity is never HIGH, and the manifest says so.
func refundSetup() *project.RouteSetup {
	return &project.RouteSetup{
		Steps: []project.SetupStep{
			{StepID: "setup_pay", Request: project.SetupRequest{Method: "POST", Path: "/api/payments", Headers: map[string]string{"Content-Type": "application/json"},
				Body: map[string]any{"customer_id": "cus_p1", "amount": 1000, "currency": "USD", "installments": 1}}, Save: map[string]string{"payment_id": "/payment_id"}},
			{StepID: "setup_refund", Request: project.SetupRequest{Method: "POST", Path: "/api/payments/${payment_id}/refund", Headers: map[string]string{"Content-Type": "application/json"},
				Body: map[string]any{"amount": 1000}}},
		},
		PathParams: map[string]string{"id": "payment_id"},
	}
}

func refundPayload(path string) []byte {
	return failurePayload(func(p map[string]any) {
		p["request"] = map[string]any{
			"method": "POST", "path": path, "route_template": "POST /api/payments/{id}/refund",
			"headers": map[string]any{"Content-Type": "application/json"}, "body": map[string]any{"amount": 500},
		}
		p["error"] = map[string]any{"type": "runtime.Error: integer divide by zero", "frames": []any{
			map[string]any{"function": "refund.(*Service).Refund.func1", "file": "refund/service.go", "line": 76, "in_app": true}}}
	})
}

func withRefundSetup(t *testing.T, setup *project.RouteSetup) project.Registration {
	t.Helper()
	reg := registration(t)
	reg.Routes = append([]project.Route(nil), reg.Routes...)
	for i := range reg.Routes {
		if reg.Routes[i].Route == "POST /api/payments/{id}/refund" {
			reg.Routes[i].Setup = setup
		}
	}
	return reg
}

func TestCollect_ARouteSetupRunsBeforeTheCapturedRequestAndIsSynthetic(t *testing.T) {
	pool := seed(t, seedOpts{withDeployment: true, routeTemplate: "POST /api/payments/{id}/refund", payload: refundPayload("/api/payments/pay_prod_77/refund")})
	s, err := collector.Collect(context.Background(), pool, "inv_1", withRefundSetup(t, refundSetup()), env(t), validator(t))
	if err != nil {
		t.Fatal(err)
	}
	m := s.Manifest
	var ids []string
	for _, st := range m.Scenario.Steps {
		ids = append(ids, st.StepID)
	}
	if strings.Join(ids, ",") != "setup_pay,setup_refund,s1" || m.Scenario.FailingStep != "s1" {
		t.Fatalf("steps = %v, failing %s", ids, m.Scenario.FailingStep)
	}
	pay, refund, captured := m.Scenario.Steps[0], m.Scenario.Steps[1], m.Scenario.Steps[2]
	if pay.Save["payment_id"] != "/payment_id" || string(pay.Request.Body) != `{"amount":1000,"currency":"USD","customer_id":"cus_p1","installments":1}` {
		t.Errorf("setup_pay = %+v body %s", pay, pay.Request.Body)
	}
	if refund.Request.Path != "/api/payments/${payment_id}/refund" {
		t.Errorf("setup_refund path = %s", refund.Request.Path)
	}
	if captured.Request.Path != "/api/payments/${payment_id}/refund" || string(captured.Request.Body) != `{"amount":500}` {
		t.Errorf("the captured request must keep its body and refund the payment the setup made: %s %s", captured.Request.Path, captured.Request.Body)
	}
	rec := m.InputStatus["scenario_setup"]
	if rec.Status != manifest.StatusSynthetic || !rec.Required || !rec.OnCodePath {
		t.Errorf("scenario_setup input = %+v, want SYNTHETIC, required, on the code path", rec)
	}
	if m.Fidelity == manifest.FidelityHigh {
		t.Errorf("fidelity HIGH with synthetic setup steps")
	}
	found := false
	for _, a := range m.Assumptions {
		if strings.Contains(a, "setup_pay") && strings.Contains(a, "not captured") {
			found = true
		}
	}
	if !found {
		t.Errorf("assumptions do not name the synthetic setup: %v", m.Assumptions)
	}
	if m.ExpectedFailure.StrictSignature.Operation != "POST /api/payments/{id}/refund" {
		t.Errorf("signature operation = %s", m.ExpectedFailure.StrictSignature.Operation)
	}
}

func TestCollect_ARouteSetupThatCannotBindFailsClosed(t *testing.T) {
	for name, tc := range map[string]struct {
		path  string
		setup func(*project.RouteSetup)
	}{
		"the captured path does not match the route":      {"/api/payments/pay_1/extra/refund", nil},
		"a bound parameter that the route lacks":          {"/api/payments/pay_1/refund", func(s *project.RouteSetup) { s.PathParams = map[string]string{"nope": "payment_id"} }},
		"a bound variable no setup step saves":            {"/api/payments/pay_1/refund", func(s *project.RouteSetup) { s.PathParams = map[string]string{"id": "never_saved"} }},
		"a setup step that uses a variable not saved yet": {"/api/payments/pay_1/refund", func(s *project.RouteSetup) { s.Steps[0].Request.Path = "/api/x/${payment_id}" }},
	} {
		t.Run(name, func(t *testing.T) {
			setup := refundSetup()
			if tc.setup != nil {
				tc.setup(setup)
			}
			pool := seed(t, seedOpts{withDeployment: true, routeTemplate: "POST /api/payments/{id}/refund", payload: refundPayload(tc.path)})
			if _, err := collector.Collect(context.Background(), pool, "inv_1", withRefundSetup(t, setup), env(t), validator(t)); err == nil {
				t.Error("a setup that cannot bind was accepted")
			}
		})
	}
}
