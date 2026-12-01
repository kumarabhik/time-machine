package httpapi_test

// L02 guest demo through the real router (design §32.13, DEC-063): the session cookie, the limits
// as 429 with Retry-After, the kill switch as 503, replay only for guests, a guest acting only on
// its own investigations, and a reset that starts a new session.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"testing"

	"timemachine/backend/internal/demo"
	"timemachine/backend/internal/httpapi"
	"timemachine/backend/internal/project"
)

const guestToken = "test-guest-token"

// browser is one visitor: its own cookie jar.
type browser struct {
	t      *testing.T
	ts     *httptest.Server
	client *http.Client
	token  string
}

type demoResp struct {
	status  int
	body    map[string]any
	header  http.Header
	cookies []*http.Cookie
}

func (r demoResp) code() string { c, _ := r.body["code"].(string); return c }

func newBrowser(t *testing.T, ts *httptest.Server, token string) *browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &browser{t: t, ts: ts, client: &http.Client{Jar: jar}, token: token}
}

func (b *browser) do(method, path, key, body string) demoResp {
	b.t.Helper()
	req, _ := http.NewRequest(method, b.ts.URL+path, bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+b.token)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	r, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer r.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(r.Body).Decode(&m)
	return demoResp{status: r.StatusCode, body: m, header: r.Header, cookies: r.Cookies()}
}

func (b *browser) session() string {
	b.t.Helper()
	u, _ := http.NewRequest(http.MethodGet, b.ts.URL+"/api/v1/demo/status", nil)
	for _, c := range b.client.Jar.Cookies(u.URL) {
		if c.Name == httpapi.DemoSessionCookie {
			return c.Value
		}
	}
	return ""
}

func (b *browser) start(incident, key string) demoResp {
	return b.do(http.MethodPost, "/api/v1/incidents/"+incident+"/investigations", key, `{"mode":"reproduce_only"}`)
}

// demoAPI is newAPIWith a guest token and the demo policy cfg (nil: no demo service at all).
func demoAPI(t *testing.T, cfg *demo.Config) (*httptest.Server, string) {
	t.Helper()
	var svc *demo.Service
	ts := newAPIWith(t, func(s *httpapi.Server) {
		if cfg != nil {
			svc = &demo.Service{Pool: s.Investigations.Pool, Config: *cfg}
			s.Demo = svc
			s.LLMMode = cfg.Mode
		}
	})
	pool := poolFor(t, ts)
	if err := project.Bootstrap(context.Background(), pool, project.Config{
		AdminToken: adminToken, IngestToken: ingestToken, GuestToken: guestToken,
	}, nil); err != nil {
		t.Fatal(err)
	}
	call(t, ts, http.MethodPost, "/api/v1/ingest/deployments", ingestToken, deploymentBody("deploy_102", "4f4f358406dea39b48cf50bb4fd7799c871a3ee4"))
	if r := call(t, ts, http.MethodPost, "/api/v1/ingest/events", ingestToken, batch(event("a1", nil))); r.status != 202 {
		t.Fatalf("ingest = %d %v", r.status, r.body)
	}
	r := call(t, ts, http.MethodGet, "/api/v1/projects/prj_demo/incidents", adminToken, nil)
	items, _ := r.body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("incidents = %v", r.body)
	}
	return ts, items[0].(map[string]any)["id"].(string)
}

func guestDefaults() *demo.Config {
	return &demo.Config{GuestMode: true, Mode: "replay", RunsPerHour: 3, GlobalRunsPerHour: 12, MaxActiveRuns: 2}
}

func finishAll(t *testing.T, ts *httptest.Server) {
	t.Helper()
	if _, err := poolFor(t, ts).Exec(context.Background(),
		`UPDATE investigations SET status = 'COMPLETED', completed_at = now() WHERE completed_at IS NULL`); err != nil {
		t.Fatal(err)
	}
}

func TestDemo_AGuestGetsAServerIssuedSessionCookie(t *testing.T) {
	ts, _ := demoAPI(t, guestDefaults())
	g := newBrowser(t, ts, guestToken)
	r := g.do(http.MethodGet, "/api/v1/demo/status", "", "")
	if r.status != 200 {
		t.Fatalf("status = %d %v", r.status, r.body)
	}
	var c *http.Cookie
	for _, x := range r.cookies {
		if x.Name == httpapi.DemoSessionCookie {
			c = x
		}
	}
	if c == nil || !demo.ValidSessionID(c.Value) || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/api/v1" {
		t.Fatalf("cookie = %+v", c)
	}
	if r.body["guest"] != true || r.body["mode"] != "replay" || r.body["runs_per_hour"] != float64(3) ||
		r.body["runs_left_this_hour"] != float64(3) || r.body["kill_switch"] != false || r.body["max_active_runs"] != float64(2) {
		t.Errorf("body = %v", r.body)
	}
	if again := g.do(http.MethodGet, "/api/v1/demo/status", "", ""); len(again.cookies) != 0 {
		t.Errorf("a known session gets no new cookie: %v", again.cookies)
	}
	admin := newBrowser(t, ts, adminToken).do(http.MethodGet, "/api/v1/demo/status", "", "")
	if admin.status != 200 || admin.body["guest"] != false || len(admin.cookies) != 0 {
		t.Errorf("admin = %d %v cookies %v", admin.status, admin.body, admin.cookies)
	}
	if _, ok := admin.body["runs_left_this_hour"]; ok {
		t.Errorf("an admin has no runs_left_this_hour: %v", admin.body)
	}
}

func TestDemo_AGuestOverTheLimitGets429WithRetryAfter(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	g := newBrowser(t, ts, guestToken)
	for i := range 3 {
		if r := g.start(inc, "k"+strconv.Itoa(i)); r.status != http.StatusAccepted {
			t.Fatalf("run %d = %d %v", i+1, r.status, r.body)
		}
		finishAll(t, ts)
	}
	r := g.start(inc, "k3")
	retry, err := strconv.Atoi(r.header.Get("Retry-After"))
	if r.status != http.StatusTooManyRequests || r.code() != "RUNS_PER_HOUR_LIMIT" || err != nil || retry < 1 || retry > 3600 {
		t.Fatalf("4th start = %d %v Retry-After %q", r.status, r.body, r.header.Get("Retry-After"))
	}
	if st := g.do(http.MethodGet, "/api/v1/demo/status", "", ""); st.body["runs_left_this_hour"] != float64(0) {
		t.Errorf("runs left = %v", st.body["runs_left_this_hour"])
	}
	if a := newBrowser(t, ts, adminToken).start(inc, "admin1"); a.status != http.StatusAccepted {
		t.Errorf("an admin is not limited: %d %v", a.status, a.body)
	}
}

func TestDemo_TheKillSwitchStopsEveryStart(t *testing.T) {
	cfg := guestDefaults()
	cfg.KillSwitch = true
	ts, inc := demoAPI(t, cfg)
	for _, token := range []string{guestToken, adminToken} {
		if r := newBrowser(t, ts, token).start(inc, "k-"+token); r.status != http.StatusServiceUnavailable || r.code() != "DEMO_PAUSED" {
			t.Errorf("%s start = %d %v", token, r.status, r.body)
		}
	}
	if r := newBrowser(t, ts, guestToken).do(http.MethodGet, "/api/v1/demo/status", "", ""); r.status != 200 || r.body["kill_switch"] != true {
		t.Errorf("reads keep working and show the switch: %d %v", r.status, r.body)
	}
}

func TestDemo_GuestsRunReplayOnly(t *testing.T) {
	cfg := guestDefaults()
	cfg.Mode = "live"
	ts, inc := demoAPI(t, cfg)
	if r := newBrowser(t, ts, guestToken).start(inc, "k1"); r.status != http.StatusForbidden || r.code() != "GUEST_REPLAY_ONLY" {
		t.Errorf("guest start in live mode = %d %v", r.status, r.body)
	}
	var n int
	if err := poolFor(t, ts).QueryRow(context.Background(), `SELECT count(*) FROM investigations`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d investigations after a refused start (%v)", n, err)
	}
}

func TestDemo_AGuestActsOnlyOnItsOwnInvestigations(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	a, b := newBrowser(t, ts, guestToken), newBrowser(t, ts, guestToken)
	r := a.start(inc, "ka")
	if r.status != http.StatusAccepted {
		t.Fatalf("start = %d %v", r.status, r.body)
	}
	id := r.body["investigation_id"].(string)
	b.do(http.MethodGet, "/api/v1/demo/status", "", "") // b's first page load gives it its own session
	if a.session() == b.session() || b.session() == "" {
		t.Fatalf("two browsers share a session: %q %q", a.session(), b.session())
	}
	for _, path := range []string{"/cancel", "/context"} {
		if got := b.do(http.MethodPost, "/api/v1/investigations/"+id+path, "", `{"proceed_approximate":true}`); got.status != http.StatusForbidden || got.code() != "NOT_YOUR_INVESTIGATION" {
			t.Errorf("another browser %s = %d %v", path, got.status, got.body)
		}
	}
	if got := b.do(http.MethodGet, "/api/v1/investigations/"+id, "", ""); got.status != 200 {
		t.Errorf("reading another visitor's run is allowed (DEC-063): %d", got.status)
	}
	if got := a.do(http.MethodPost, "/api/v1/investigations/"+id+"/cancel", "", ""); got.status != http.StatusAccepted {
		t.Errorf("the owner cancels: %d %v", got.status, got.body)
	}
}

func TestDemo_ResetStartsANewSession(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	g := newBrowser(t, ts, guestToken)
	if r := g.start(inc, "k1"); r.status != http.StatusAccepted {
		t.Fatalf("start = %d %v", r.status, r.body)
	}
	old := g.session()
	if r := g.do(http.MethodPost, "/api/v1/demo/session/reset", "", ""); r.status != http.StatusConflict || r.code() != "ACTIVE_INVESTIGATION" {
		t.Fatalf("reset with an active run = %d %v", r.status, r.body)
	}
	finishAll(t, ts)
	if r := g.do(http.MethodPost, "/api/v1/demo/session/reset", "", ""); r.status != http.StatusNoContent {
		t.Fatalf("reset = %d %v", r.status, r.body)
	}
	if fresh := g.session(); fresh == old || !demo.ValidSessionID(fresh) {
		t.Errorf("session after reset = %q (was %q)", fresh, old)
	}
	if st := g.do(http.MethodGet, "/api/v1/demo/status", "", ""); st.body["runs_left_this_hour"] != float64(3) {
		t.Errorf("a new session starts with every run: %v", st.body)
	}
	if r := newBrowser(t, ts, adminToken).do(http.MethodPost, "/api/v1/demo/session/reset", "", ""); r.status != http.StatusForbidden || r.code() != "GUEST_ONLY" {
		t.Errorf("admin reset = %d %v", r.status, r.body)
	}
}

func TestDemo_GuestTokensAreRefusedWhenGuestModeIsOffOrNotConfigured(t *testing.T) {
	off := guestDefaults()
	off.GuestMode = false
	for name, cfg := range map[string]*demo.Config{"guest mode off": off, "no demo service": nil} {
		t.Run(name, func(t *testing.T) {
			ts, inc := demoAPI(t, cfg)
			g := newBrowser(t, ts, guestToken)
			for _, r := range []demoResp{g.do(http.MethodGet, "/api/v1/demo/status", "", ""), g.start(inc, "k1"),
				g.do(http.MethodGet, "/api/v1/projects/prj_demo/incidents", "", "")} {
				if r.status != http.StatusUnauthorized {
					t.Errorf("guest = %d %v, want 401", r.status, r.body)
				}
			}
			if a := newBrowser(t, ts, adminToken).do(http.MethodGet, "/api/v1/projects/prj_demo/incidents", "", ""); a.status != 200 {
				t.Errorf("admin = %d", a.status)
			}
		})
	}
}

// X04 S28 (design §33.19, risk 25): a reset during another session's trial leaves that trial and
// that session untouched.
func TestDemo_AResetDuringAnotherSessionsTrialLeavesItUntouched(t *testing.T) {
	ts, inc := demoAPI(t, guestDefaults())
	a, b := newBrowser(t, ts, guestToken), newBrowser(t, ts, guestToken)
	r := a.start(inc, "ka")
	if r.status != http.StatusAccepted {
		t.Fatalf("start = %d %v", r.status, r.body)
	}
	id := r.body["investigation_id"].(string)
	sessionA := a.session()
	b.do(http.MethodGet, "/api/v1/demo/status", "", "")
	if got := b.do(http.MethodPost, "/api/v1/demo/session/reset", "", ""); got.status != http.StatusNoContent {
		t.Fatalf("b's reset = %d %v", got.status, got.body)
	}
	var status, session string
	var completed bool
	if err := poolFor(t, ts).QueryRow(context.Background(), `SELECT status, session_id, completed_at IS NOT NULL FROM investigations WHERE id = $1`, id).
		Scan(&status, &session, &completed); err != nil {
		t.Fatal(err)
	}
	if status != "QUEUED" || session != sessionA || completed {
		t.Errorf("a's trial after b's reset: status %s session %s completed %v", status, session, completed)
	}
	if st := a.do(http.MethodGet, "/api/v1/demo/status", "", ""); len(st.cookies) != 0 || a.session() != sessionA || st.body["runs_left_this_hour"] != float64(2) {
		t.Errorf("a's session changed: cookies %v, session %s, body %v", st.cookies, a.session(), st.body)
	}
	if got := a.do(http.MethodPost, "/api/v1/investigations/"+id+"/cancel", "", ""); got.status != http.StatusAccepted {
		t.Errorf("a still owns its trial: %d %v", got.status, got.body)
	}
}
