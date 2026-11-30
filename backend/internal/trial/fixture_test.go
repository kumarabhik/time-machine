package trial

// The fixture of the J05 tests: a real database, a small business contract, a protected suite and
// sealed holdouts in a temporary repo root, a fake agent service and a fake case runner. The route
// is POST /api/things: n must be an integer from 1 to 100.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/agentclient"
	"timemachine/backend/internal/inspector"
	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/mockrec"
	"timemachine/backend/internal/patch"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/replayengine"
	"timemachine/backend/internal/runnerapi"
	"timemachine/backend/internal/sandbox"
	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/testdb"
	"timemachine/backend/internal/worker"
)

const thingsContract = `route: POST /api/things
contract_version: 1
description: a tiny contract for the trial tests
input_schema:
  type: object
  required: [n]
  properties:
    n: { type: integer, minimum: 1, maximum: 100 }
field_order: [n]
inspected_tables: [things]
rules:
  - id: malformed_json
    description: not JSON
    when: { malformed_json: true }
    expect:
      allowed_status: [400]
      error_code: MALFORMED_JSON
      row_effects: { things: { unchanged: true } }
      outbound_calls: {}
  - id: invalid_n
    description: n is not an integer from 1 to 100
    when: { field_invalid: n }
    expect:
      allowed_status: [400, 422]
      error_code: INVALID_N
      row_effects: { things: { unchanged: true } }
      outbound_calls: {}
  - id: valid_thing
    description: a thing is created
    when: { otherwise: true }
    expect:
      allowed_status: [201]
      row_effects: { things: { inserted: 1 } }
      outbound_calls: {}
      response_fields: [thing_id]
invariants: []
`

const (
	baseCommit  = "0123456789abcdef0123456789abcdef01234567"
	handlerGo   = "package svc\n\nfunc Handle(n int) int {\n\treturn n\n}\n"
	goodReplace = "return n + 1"
	badReplace  = "return n * 0 // BUGGY_ALL"
)

var fixedNow = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

func thingCase(id, rule string, body any, expect obj) obj {
	return obj{"case_id": id, "intent": "intent of " + id, "contract_rule": rule,
		"steps":  []any{obj{"request": obj{"method": "POST", "path": "/api/things", "body": body}}},
		"expect": expect}
}

func validThing(id string, n int) obj {
	return thingCase(id, "valid_thing", obj{"n": n}, obj{"allowed_status": []int{201}, "no_panic": true,
		"row_effects": obj{"things": "insert_one"}, "outbound_calls": 0, "required_fields": []string{"thing_id"}})
}

func invalidThing(id string, n any) obj {
	return thingCase(id, "invalid_n", obj{"n": n}, obj{"allowed_status": []int{400, 422}, "error_code": "INVALID_N", "no_panic": true,
		"row_effects": obj{"things": "unchanged"}, "outbound_calls": 0})
}

// prosecutorSet is three cases on each branch, all different from the captured request (n = 0).
func prosecutorSet() []obj {
	return []obj{validThing("P1", 3), validThing("P2", 7), validThing("P3", 50), invalidThing("P4", -1), invalidThing("P5", 1000), invalidThing("P6", "x")}
}

func suiteFile(visibility string, cases ...obj) []byte {
	return js(obj{"suite": visibility + "-suite", "route": "POST /api/things", "visibility": visibility, "contract_version": 1, "cases": cases})
}

func humanThing(id, rule string, body any, expect obj) obj {
	c := thingCase(id, rule, body, expect)
	return c
}

// ---- fake agents --------------------------------------------------------------------------

type agentCall struct {
	Role      string
	Attempt   int
	Fields    map[string]any
	Candidate string
	Evidence  int
	Allowance int    // meta.max_provider_requests (J09)
	Mode      string // meta.llm_mode (DEC-062)
}

type fakeAgents struct {
	mu         sync.Mutex
	Calls      []agentCall
	Edits      func(attempt int) []patch.Edit // the Defense's edits
	Cases      func() []obj                   // the Prosecutor's cases
	Provenance string
	Err        map[string]error // role -> error
	NoCount    bool             // answers without meta.provider_requests
}

func (a *fakeAgents) Do(_ context.Context, call agentclient.Call) (agentclient.Response, error) {
	a.mu.Lock()
	a.Calls = append(a.Calls, agentCall{Role: call.Role, Attempt: call.Attempt, Fields: call.Fields, Candidate: call.CandidateHash, Evidence: len(call.Evidence), Allowance: call.MaxProviderRequests, Mode: call.LLMMode})
	a.mu.Unlock()
	if err := a.Err[call.Role]; err != nil {
		return agentclient.Response{}, err
	}
	prov := a.Provenance
	if prov == "" {
		prov = "LIVE"
	}
	resp := agentclient.Response{Role: call.Role, ReplayKey: "sha256:" + strings.Repeat("a", 64), Provenance: prov}
	// the service reports its count (C16): 0 for a replay hit, 1 for one live request; NoCount
	// leaves it out, so the budget charges the whole allowance (DEC-052)
	if !a.NoCount {
		n := 1
		if prov == "REPLAY" {
			n = 0
		}
		resp.ProviderRequests = &n
	}
	if prov == "REPLAY" {
		resp.Recording = js(obj{"origin": "live-recorded", "model": "m", "recorded_at": "2026-11-26T00:00:00Z", "prompt_hash": "sha256:" + strings.Repeat("b", 64)})
	}
	switch call.Role {
	case "defense":
		resp.Body = js(obj{"role": "defense", "edits": a.Edits(call.Attempt), "rationale_evidence": []string{"E001"}, "summary": "fix"})
	case "prosecutor":
		resp.Body = js(obj{"role": "prosecutor", "cases": a.Cases()})
	}
	return resp, nil
}

func (a *fakeAgents) callsOf(role string) []agentCall {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []agentCall
	for _, c := range a.Calls {
		if c.Role == role {
			out = append(out, c)
		}
	}
	return out
}

// ---- fake case runner ---------------------------------------------------------------------

// fakeRunner stands in for J03: it behaves like a service for POST /api/things and returns three
// repeats of every case. The overlay decides the defect: BUGGY_ALL makes every case answer 500,
// BUGGY_HOLDOUT only the holdouts, BUGGY_ADV only the Prosecutor's cases.
type fakeRunner struct {
	mu    sync.Mutex
	Reqs  []RunRequest
	Err   error
	Tweak func(c judge.Case, repeat int, o *replayengine.ScenarioOutcome)
}

func (r *fakeRunner) Run(_ context.Context, req RunRequest) ([]judge.Run, error) {
	r.mu.Lock()
	r.Reqs = append(r.Reqs, req)
	r.mu.Unlock()
	if r.Err != nil {
		return nil, r.Err
	}
	src := string(req.Overlay["svc/handler.go"])
	var runs []judge.Run
	for _, c := range req.Cases {
		for rep := 1; rep <= 3; rep++ {
			o := behave(c, src)
			if r.Tweak != nil {
				r.Tweak(c, rep, &o)
			}
			runs = append(runs, judge.Run{Suite: c.Suite, CaseID: c.CaseID, Repeat: rep, Outcome: o})
		}
	}
	return runs, nil
}

func things(rows ...string) inspector.TableSnapshot {
	ts := inspector.TableSnapshot{Table: "things", PrimaryKey: []string{"id"}, Rows: map[string]inspector.Row{}}
	for _, id := range rows {
		ts.Rows[id] = inspector.Row{"id": id}
	}
	return ts
}

func behave(c judge.Case, src string) replayengine.ScenarioOutcome {
	step := c.Steps[len(c.Steps)-1].Request
	status, body, insert := 201, `{"thing_id":"t1"}`, true
	var raw []byte
	if step.RawBody != nil {
		raw = []byte(*step.RawBody)
	} else {
		raw = step.Body
	}
	var doc struct {
		N any `json:"n"`
	}
	switch {
	case !json.Valid(raw):
		status, body, insert = 400, `{"error":{"code":"MALFORMED_JSON"}}`, false
	default:
		_ = json.Unmarshal(raw, &doc)
		n, ok := doc.N.(float64)
		if !ok || n != float64(int(n)) || n < 1 || n > 100 {
			status, body, insert = 422, `{"error":{"code":"INVALID_N"}}`, false
		}
	}
	switch {
	case strings.Contains(src, "BUGGY_ALL"),
		strings.Contains(src, "BUGGY_HOLDOUT") && c.Suite == judge.SuiteHoldout,
		strings.Contains(src, "BUGGY_ADV") && c.Suite == judge.SuiteAdversarial:
		status, body, insert = 500, `{"error":"panic"}`, false
	}
	before := inspector.Snapshot{Tables: []inspector.TableSnapshot{things("t0")}}
	after := inspector.Snapshot{Tables: []inspector.TableSnapshot{things("t0")}}
	if insert {
		after = inspector.Snapshot{Tables: []inspector.TableSnapshot{things("t0", "t1")}}
	}
	diff, err := inspector.Compare(before, after)
	if err != nil {
		panic(err)
	}
	rec := &mockrec.Recording{MockVersion: mockrec.Version, Calls: []mockrec.Call{}, Counts: map[string]int{}, Unconsumed: []mockrec.Unconsumed{}}
	req := runnerapi.RequestSpec{Method: step.Method, Path: step.Path, Body: step.Body, RawBody: step.RawBody}
	st := replayengine.StepOutcome{
		ID: "s1", Request: req,
		Observation: runnerapi.Observation{Transport: "response", Status: status, Body: body},
		DB:          &replayengine.DBObservation{Before: before, After: after, Diff: diff}, Mocks: rec,
	}
	return replayengine.ScenarioOutcome{
		Image: sandbox.Image{Tag: "tm-candidate:test"}, Steps: []replayengine.StepOutcome{st},
		AppState: sandbox.ContainerState{Running: true, Status: "running"}, Mocks: rec,
		Host: sandbox.HostReport{Running: true, Samples: 6, Status: "running"},
	}
}

// ---- the fixture --------------------------------------------------------------------------

type fixture struct {
	t      *testing.T
	pool   *pgxpool.Pool
	root   string
	agents *fakeAgents
	runner *fakeRunner
	files  patch.MemFiles
	now    time.Time
	deps   *Deps
	m      manifest.Manifest
	mHash  string
	reg    project.Registration
	cfg    Config
}

func copyFile(t *testing.T, to string, elems ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, repoFile(t, elems...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (fx *fixture) write(name string, data []byte) {
	fx.t.Helper()
	if err := os.WriteFile(filepath.Join(fx.root, name), data, 0o644); err != nil {
		fx.t.Fatal(err)
	}
}

// newFixture seeds inv_1 in GENERATING_PATCH with a manifest, three hypotheses and the files.
func newFixture(t *testing.T) *fixture { return newFixtureWith(t, nil) }

// newFixtureWith is newFixture after tweak changed the manifest, before it is sealed and stored.
func newFixtureWith(t *testing.T, tweak func(*manifest.Manifest)) *fixture {
	t.Helper()
	fx := &fixture{t: t, pool: testdb.New(t), root: t.TempDir(), now: fixedNow}
	for _, f := range []string{"agent-io.schema.json", "case-suite.schema.json", "verdict.schema.json"} {
		copyFile(t, filepath.Join(fx.root, "contracts", f), "contracts", f)
	}
	protected := suiteFile("protected",
		humanThing("PT1", "valid_thing", obj{"n": 5}, obj{"allowed_status": []int{201}, "no_panic": true, "row_effects": obj{"things": "insert_one"}, "outbound_calls": 0, "required_fields": []string{"thing_id"}}),
		humanThing("PT2", "invalid_n", obj{"n": 0}, obj{"allowed_status": []int{400, 422}, "error_code": "INVALID_N", "no_panic": true, "row_effects": obj{"things": "unchanged"}, "outbound_calls": 0}))
	holdouts := suiteFile("holdout",
		humanThing("H1", "valid_thing", obj{"n": 100}, obj{"allowed_status": []int{201}, "no_panic": true, "row_effects": obj{"things": "insert_one"}, "outbound_calls": 0}),
		humanThing("H2", "invalid_n", obj{"n": 101}, obj{"allowed_status": []int{400, 422}, "error_code": "INVALID_N", "no_panic": true, "row_effects": obj{"things": "unchanged"}, "outbound_calls": 0}),
		humanThing("H3", "invalid_n", obj{"n": -5}, obj{"allowed_status": []int{400, 422}, "error_code": "INVALID_N", "no_panic": true, "row_effects": obj{"things": "unchanged"}, "outbound_calls": 0}))
	fx.write("things.contract.yaml", []byte(thingsContract))
	fx.write("things.protected.json", protected)
	fx.write("things.holdout.json", holdouts)
	fx.write("fixture.sql", []byte("-- fixture\n"))

	holdoutHash := storage.Digest(holdouts)
	fx.m = manifest.Manifest{
		SchemaVersion: 1, ManifestVersion: 1, InvestigationID: "inv_1", IncidentID: "inc_1", PinnedOccurrenceID: "evt_1",
		Source:   manifest.Source{Repository: "things", CommitSHA: baseCommit, EditablePaths: []string{"svc/*.go"}},
		Database: manifest.Database{FixtureRef: "fixture.sql", FixtureDigest: storage.Digest([]byte("-- fixture\n"))},
		Scenario: manifest.Scenario{ScenarioID: "s", FailingStep: "s1", Steps: []manifest.Step{{StepID: "s1",
			Request: manifest.HTTPRequest{Method: "POST", Path: "/api/things", Body: json.RawMessage(`{"n":0}`)}}}},
		Contract: manifest.ContractRef{Route: "POST /api/things", ContractVersion: 1, ContractHash: storage.Digest([]byte(thingsContract))},
		TestSets: manifest.TestSets{ProtectedSuiteHash: storage.Digest(protected), HoldoutHash: &holdoutHash},
		Fidelity: "HIGH", ExecutionPolicy: manifest.ExecutionPolicy{RepeatsPerCase: 3},
	}
	if tweak != nil {
		tweak(&fx.m)
	}
	var err error
	if fx.mHash, err = manifest.Hash(fx.m); err != nil {
		t.Fatal(err)
	}
	fx.reg = project.Registration{Service: "things-service", EditablePaths: []string{"svc/*.go"}, AlwaysBlocked: []string{"**/*_test.go", "go.mod"},
		Routes: []project.Route{{Route: "POST /api/things", Contract: "things.contract.yaml", ProtectedSuite: "things.protected.json", Holdouts: "things.holdout.json"}}}
	fx.reg.Repository.LocalPath = "var/repos/things"
	fx.files = patch.NewMemFiles(map[string]string{
		"svc/handler.go": handlerGo, "svc/other.go": "package svc\n\nfunc Other() {}\n",
		"svc/handler_test.go": "package svc\n", "go.mod": "module example.test/things\n\ngo 1.26\n",
	})
	fx.seed()

	fx.agents = &fakeAgents{
		Edits: func(int) []patch.Edit {
			return []patch.Edit{{Path: "svc/handler.go", Search: "return n", Replace: goodReplace}}
		},
		Cases: func() []obj { return prosecutorSet() },
	}
	fx.runner = &fakeRunner{}
	fx.cfg = Config{
		Pool: fx.pool, Regs: []project.Registration{fx.reg}, RepoRoot: fx.root, Agents: fx.agents, Runner: fx.runner,
		Agent: AgentConfig{LLMMode: "replay", PromptVersions: map[string]string{"defense": "defense/v1", "prosecutor": "prosecutor/v1"}, PolicyVersion: "policy/v1", Deadline: 60 * time.Second},
		Files: func(context.Context, string, string) (patch.Files, error) { return fx.files, nil },
		Clock: func() time.Time { return fx.now },
		NewID: storage.NewID,
		// The deadline and estimate tests are written against a 480 s cap; pinned here so they do
		// not depend on the production default (DEC-061).
		Caps: Caps{Investigation: 480 * time.Second},
	}
	fx.build()
	return fx
}

// build (re)creates the stage set from fx.cfg, after a test changed it.
func (fx *fixture) build() {
	fx.t.Helper()
	d, err := New(fx.cfg)
	if err != nil {
		fx.t.Fatalf("New: %v", err)
	}
	fx.deps = d
}

func (fx *fixture) seed() {
	t := fx.t
	content, _ := json.Marshal(fx.m)
	stmts := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'a@x.test', 'A', 'admin')`, nil},
		{`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo')`, nil},
		{`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'r', 'x')`, nil},
		{`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 'things-service', 'go', '{}', 'h')`, nil},
		{`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
		  VALUES ('evt_1', 'prj_1', 'svc_1', 'p', 'e', 'http_request_failed', 1, 'production', now(), '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000')`, nil},
		{`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		  VALUES ('inc_1', 'prj_1', 'svc_1', 'production', 'fp', 1, 'e', 'high', now(), now())`, nil},
		{`INSERT INTO investigations (id, incident_id, requested_by, status, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash,
		    reproduction_status, replay_fidelity, started_at)
		  VALUES ('inv_1', 'inc_1', 'usr_1', 'GENERATING_PATCH', 'reproduce_and_repair', 'replay', 'evt_1', 'v1', 'k', 'h', 'MATCHED', 'HIGH', $1)`, []any{fx.now.Add(-10 * time.Second)}},
		{`INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
		  VALUES ('man_1', 'inv_1', 1, $1, $2, 'HIGH', '{}')`, []any{content, fx.mHash}},
		{`INSERT INTO hypotheses (id, investigation_id, hypothesis_key, description, observation, evidence_refs, experiment, status, rank, provenance)
		  VALUES ('hyp_1', 'inv_1', 'H1', 'n is not validated', 'n=0 reaches the handler', '["E001"]', '{"change":"validate n","predicted_outcome":"422"}', 'EXPERIMENTALLY_SUPPORTED', 1, 'REPLAY')`, nil},
		{`INSERT INTO hypotheses (id, investigation_id, hypothesis_key, description, observation, evidence_refs, experiment, status, rank, provenance)
		  VALUES ('hyp_2', 'inv_1', 'H2', 'division by n', 'panic in Split', '["E001"]', '{"change":"guard","predicted_outcome":"no panic"}', 'SUSPECTED', 2, 'REPLAY')`, nil},
		{`INSERT INTO hypotheses (id, investigation_id, hypothesis_key, description, observation, evidence_refs, experiment, status, rank, provenance)
		  VALUES ('hyp_3', 'inv_1', 'H3', 'the gateway', 'ruled out', '["E001"]', '{"change":"mock","predicted_outcome":"same"}', 'REJECTED', 3, 'REPLAY')`, nil},
	}
	for _, s := range stmts {
		if _, err := fx.pool.Exec(context.Background(), s.sql, s.args...); err != nil {
			t.Fatalf("seed: %v\n%s", err, s.sql)
		}
	}
}

// lease is a fresh lease for a stage of inv_1, backed by a RUNNING job row so the budget's lease
// predicate holds (J09).
func (fx *fixture) lease(stage string) *queue.Lease {
	l := &queue.Lease{JobID: "job_" + storage.NewID("x")[2:18], InvestigationID: "inv_1", Type: Job, StageID: stage, Attempts: 1, MaxAttempts: 3, Token: 1, WorkerID: "w1", LeaseUntil: fx.now.Add(time.Minute)}
	// job_type fixture_lease keeps these rows out of the trial jobs the tests count
	if _, err := fx.pool.Exec(context.Background(), `INSERT INTO jobs (id, investigation_id, job_type, stage_id, status, worker_id, attempts, fencing_token, lease_until, idempotency_key)
		VALUES ($1, 'inv_1', 'fixture_lease', NULLIF($2, ''), 'RUNNING', 'w1', 1, 1, clock_timestamp() + interval '10 minutes', $1)`, l.JobID, stage); err != nil {
		fx.t.Fatalf("lease job row: %v", err)
	}
	return l
}

// stage runs a stage handler and, when it succeeds, commits its writes in one transaction, as the
// worker does. It returns the handler's error and the commit's error.
func (fx *fixture) stage(name string) (handlerErr, commitErr error) {
	fx.t.Helper()
	return fx.stageWith(fx.lease(name))
}

func (fx *fixture) stageWith(l *queue.Lease) (handlerErr, commitErr error) {
	fx.t.Helper()
	res, err := fx.deps.Handler()(context.Background(), l)
	if err != nil {
		return err, nil
	}
	if res.Write == nil {
		fx.t.Fatal("a successful stage returned no Write")
	}
	return nil, pgx.BeginFunc(context.Background(), fx.pool, func(tx pgx.Tx) error { return res.Write(context.Background(), tx) })
}

func (fx *fixture) mustStage(name string) {
	fx.t.Helper()
	if h, c := fx.stage(name); h != nil || c != nil {
		fx.t.Fatalf("stage %s: handler error %v, commit error %v", name, h, c)
	}
}

func (fx *fixture) status() string {
	var s string
	if err := fx.pool.QueryRow(context.Background(), `SELECT status FROM investigations WHERE id = 'inv_1'`).Scan(&s); err != nil {
		fx.t.Fatal(err)
	}
	return s
}

func (fx *fixture) scalar(sql string, args ...any) string {
	fx.t.Helper()
	var s *string
	if err := fx.pool.QueryRow(context.Background(), `SELECT (`+sql+`)::text`, args...).Scan(&s); err != nil {
		fx.t.Fatalf("%s: %v", sql, err)
	}
	if s == nil {
		return ""
	}
	return *s
}

func (fx *fixture) jobStages() []string {
	rows, err := fx.pool.Query(context.Background(), `SELECT COALESCE(stage_id, '') FROM jobs WHERE investigation_id = 'inv_1' AND job_type = 'trial' ORDER BY created_at, id`)
	if err != nil {
		fx.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

func (fx *fixture) events(eventType string) []map[string]any {
	rows, err := fx.pool.Query(context.Background(), `SELECT payload, COALESCE(provenance, '') FROM investigation_events WHERE investigation_id = 'inv_1' AND event_type = $1 ORDER BY sequence`, eventType)
	if err != nil {
		fx.t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var raw []byte
		var prov string
		if err := rows.Scan(&raw, &prov); err != nil {
			fx.t.Fatal(err)
		}
		m := map[string]any{}
		_ = json.Unmarshal(raw, &m)
		m["_provenance"] = prov
		out = append(out, m)
	}
	return out
}

func isPermanent(err error) bool {
	for e := err; e != nil; e = errors.Unwrap(e) {
		if fmt.Sprintf("%T", e) == "worker.permanentError" {
			return true
		}
	}
	return false
}

var _ = worker.Permanent

func mustRead(t *testing.T, root, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}
