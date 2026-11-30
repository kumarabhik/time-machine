package demo_test

// L02 guest demo (design §32.13, DEC-063). Every rule is tested through investigation.Start with
// the Admit hook, so the limits are checked in the same transaction as the insert.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/artifact"
	"timemachine/backend/internal/demo"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/testdb"
)

const incidents = 25

var fixedNow = func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) }

type fx struct {
	t     *testing.T
	pool  *pgxpool.Pool
	store *artifact.Store
	svc   *demo.Service
	n     int
	mu    sync.Mutex
}

// seed creates one project, a guest and an admin user, and `incidents` incidents with one event each.
func seed(t *testing.T, cfg demo.Config) *fx {
	t.Helper()
	pool := testdb.New(t)
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_admin', 'a@x.test', 'A', 'admin'), ('usr_guest', 'g@x.test', 'G', 'guest')`,
		`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo')`,
		`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'r', 'x')`,
		`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 's', 'go', '{}', 'h')`,
		`INSERT INTO deployments (id, project_id, service_id, external_id, commit_sha, environment, deployed_at)
		 VALUES ('dep_1', 'prj_1', 'svc_1', 'deploy_1', '08aef5cc0c7220df95e10a6ae545a56c65da8fc1', 'production', '2026-11-24T10:00:00Z')`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s[:30], err)
		}
	}
	for i := range incidents {
		if _, err := pool.Exec(ctx, fmt.Sprintf(`INSERT INTO events (id, project_id, service_id, deployment_id, producer_id, source_event_id, event_type, schema_version, environment, trace_id, occurred_at, payload, payload_digest)
			VALUES ('evt_%[1]d', 'prj_1', 'svc_1', 'dep_1', 'p', 'e%[1]d', 'http_request_failed', 1, 'production', 'tr_%[1]d', '2026-11-24T11:00:00Z', '{}', 'sha256:%064[1]d')`, i)); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, fmt.Sprintf(`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen, occurrence_count)
			VALUES ('inc_%[1]d', 'prj_1', 'svc_1', 'production', 'fp%[1]d', 1, 'e', 'high', '2026-11-24T11:00:00Z', '2026-11-24T11:00:00Z', 1)`, i)); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, fmt.Sprintf(`INSERT INTO incident_events (incident_id, event_id) VALUES ('inc_%[1]d', 'evt_%[1]d')`, i)); err != nil {
			t.Fatal(err)
		}
	}
	return &fx{t: t, pool: pool, store: &artifact.Store{Pool: pool, Dir: t.TempDir()}, svc: &demo.Service{Pool: pool, Config: cfg}}
}

func defaults() demo.Config {
	return demo.Config{GuestMode: true, Mode: "replay", RunsPerHour: 3, GlobalRunsPerHour: 12, MaxActiveRuns: 100}
}

// start starts an investigation of the next unused incident for session (empty: an admin).
func (f *fx) start(session string) (investigation.Started, error) {
	f.mu.Lock()
	inc := f.n
	f.n++
	f.mu.Unlock()
	if inc >= incidents {
		f.t.Fatal("out of incidents")
	}
	r := investigation.StartRequest{
		ProjectID: "prj_1", IncidentID: fmt.Sprintf("inc_%d", inc), RequestedBy: "usr_admin",
		IdempotencyKey: fmt.Sprintf("k%d", inc), Mode: "reproduce_only", LLMMode: "replay", PolicyVersion: "v1",
	}
	if session != "" {
		r.RequestedBy, r.SessionID, r.Admit = "usr_guest", session, f.svc.Admit(session)
	}
	return investigation.Start(context.Background(), f.pool, f.store, r, fixedNow)
}

func (f *fx) newSession() string {
	f.t.Helper()
	id, created, err := f.svc.Session(context.Background(), "")
	if err != nil || !created {
		f.t.Fatalf("Session: %q %v %v", id, created, err)
	}
	return id
}

func (f *fx) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

// finishAll marks every investigation terminal, so only the hourly limits apply.
func (f *fx) finishAll() {
	f.exec(`UPDATE investigations SET status = 'COMPLETED', completed_at = now() WHERE completed_at IS NULL`)
}

func limitCode(t *testing.T, err error) (string, time.Duration) {
	t.Helper()
	var le *demo.LimitError
	if !errors.As(err, &le) {
		t.Fatalf("err = %v, want a *demo.LimitError", err)
	}
	return le.Code, le.RetryAfter
}

// ---- sessions ------------------------------------------------------------------------------

func TestSession_IsIssuedByTheServerNeverTakenFromTheClient(t *testing.T) {
	f := seed(t, defaults())
	ctx := context.Background()
	a := f.newSession()
	if !demo.ValidSessionID(a) || len(a) != len("ses_")+32 {
		t.Fatalf("session id %q is not ses_ + 128 random bits", a)
	}
	if got, created, err := f.svc.Session(ctx, a); err != nil || created || got != a {
		t.Errorf("a known session must be kept: %q %v %v", got, created, err)
	}
	forged := "ses_" + strings.Repeat("ab", 16) // well-formed, never issued
	for _, cookie := range []string{forged, "ses_short", "x", strings.Repeat("a", 4096), "ses_" + strings.Repeat("AB", 16)} {
		got, created, err := f.svc.Session(ctx, cookie)
		if err != nil || !created || got == cookie || !demo.ValidSessionID(got) {
			t.Errorf("cookie %.20q: got %q created=%v err=%v; an unknown or malformed id gets a new server id", cookie, got, created, err)
		}
	}
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM demo_sessions WHERE id = $1`, forged).Scan(&n); err != nil || n != 0 {
		t.Errorf("a client-chosen id was stored (%d, %v): session fixation", n, err)
	}
}

// ---- per-session hourly limit ----------------------------------------------------------------

func TestAdmit_ASessionStartsAtMostRunsPerHour(t *testing.T) {
	f := seed(t, defaults())
	s := f.newSession()
	for i := range 3 {
		if _, err := f.start(s); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
		f.finishAll()
	}
	_, err := f.start(s)
	code, retry := limitCode(t, err)
	if code != "RUNS_PER_HOUR_LIMIT" || retry <= 0 || retry > time.Hour {
		t.Errorf("code %s retry %s", code, retry)
	}
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM investigations`).Scan(&n); err != nil || n != 3 {
		t.Errorf("%d investigations, want 3: a refused start inserts nothing (%v)", n, err)
	}
	if _, err := f.start(f.newSession()); err != nil {
		t.Errorf("another session is not limited by this one: %v", err)
	}
}

func TestAdmit_TheHourIsRolling(t *testing.T) {
	f := seed(t, defaults())
	s := f.newSession()
	for range 3 {
		if _, err := f.start(s); err != nil {
			t.Fatal(err)
		}
	}
	f.finishAll()
	f.exec(`UPDATE investigations SET created_at = now() - interval '61 minutes' WHERE idempotency_key = 'k0'`)
	f.exec(`UPDATE investigations SET created_at = now() - interval '59 minutes' WHERE idempotency_key = 'k1'`)
	if _, err := f.start(s); err != nil {
		t.Fatalf("a start 61 minutes ago no longer counts: %v", err)
	}
	f.finishAll()
	_, err := f.start(s)
	code, retry := limitCode(t, err)
	if code != "RUNS_PER_HOUR_LIMIT" || retry < 50*time.Second || retry > 2*time.Minute {
		t.Errorf("code %s retry %s, want about 60 s (the 59-minute start leaves the window first)", code, retry)
	}
}

// ---- global limits -----------------------------------------------------------------------------

func TestAdmit_AllGuestsTogetherStartAtMostGlobalRunsPerHour(t *testing.T) {
	cfg := defaults()
	cfg.GlobalRunsPerHour = 4
	f := seed(t, cfg)
	for i := range 4 {
		if _, err := f.start(f.newSession()); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
	f.finishAll()
	code, _ := limitCode(t, func() error { _, err := f.start(f.newSession()); return err }())
	if code != "GLOBAL_RUNS_PER_HOUR_LIMIT" {
		t.Errorf("code = %s", code)
	}
	if _, err := f.start(""); err != nil {
		t.Errorf("an admin is never limited: %v", err)
	}
}

func TestAdmit_AtMostMaxActiveGuestRuns(t *testing.T) {
	cfg := defaults()
	cfg.MaxActiveRuns = 2
	f := seed(t, cfg)
	if _, err := f.start(""); err != nil { // an admin run does not count
		t.Fatal(err)
	}
	for range 2 {
		if _, err := f.start(f.newSession()); err != nil {
			t.Fatal(err)
		}
	}
	code, retry := limitCode(t, func() error { _, err := f.start(f.newSession()); return err }())
	if code != "ACTIVE_RUNS_LIMIT" || retry <= 0 {
		t.Errorf("code %s retry %s", code, retry)
	}
	f.finishAll()
	if _, err := f.start(f.newSession()); err != nil {
		t.Errorf("after the runs finish a new one starts: %v", err)
	}
}

// S29-style: concurrent starts never pass a limit (one transaction under an advisory lock).
func TestAdmit_ConcurrentStartsNeverPassTheLimit(t *testing.T) {
	f := seed(t, defaults())
	s := f.newSession()
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, limited := 0, 0
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.start(s)
			mu.Lock()
			defer mu.Unlock()
			var le *demo.LimitError
			switch {
			case err == nil:
				ok++
			case errors.As(err, &le):
				limited++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok != 3 || limited != 17 {
		t.Errorf("%d admitted, %d limited; want 3 and 17", ok, limited)
	}
}

func TestAdmit_AResetSessionStartsNothing(t *testing.T) {
	f := seed(t, defaults())
	s := f.newSession()
	if _, err := f.svc.Reset(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if _, err := f.start(s); !errors.Is(err, demo.ErrUnknownSession) {
		t.Errorf("err = %v, want ErrUnknownSession", err)
	}
}

// ---- before a start: kill switch, guest mode, replay only ----------------------------------------

func TestCheckStart(t *testing.T) {
	for _, tc := range []struct {
		name  string
		mod   func(*demo.Config)
		guest bool
		want  error
	}{
		{"guest, replay", func(*demo.Config) {}, true, nil},
		{"admin, live", func(c *demo.Config) { c.Mode = "live" }, false, nil},
		{"guest, live", func(c *demo.Config) { c.Mode = "live" }, true, demo.ErrGuestReplayOnly},
		{"kill switch stops a guest", func(c *demo.Config) { c.KillSwitch = true }, true, demo.ErrPaused},
		{"kill switch stops an admin", func(c *demo.Config) { c.KillSwitch = true }, false, demo.ErrPaused},
		{"guest mode off", func(c *demo.Config) { c.GuestMode = false }, true, demo.ErrGuestModeOff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := defaults()
			tc.mod(&cfg)
			svc := demo.Service{Config: cfg}
			if err := svc.CheckStart(tc.guest); !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestConfig_Validate(t *testing.T) {
	for _, tc := range []struct {
		name string
		mod  func(*demo.Config)
		ok   bool
	}{
		{"defaults", func(*demo.Config) {}, true},
		{"all limits 1", func(c *demo.Config) { c.RunsPerHour, c.GlobalRunsPerHour, c.MaxActiveRuns = 1, 1, 1 }, true},
		{"runs per hour 0", func(c *demo.Config) { c.RunsPerHour = 0 }, false},
		{"runs per hour -1", func(c *demo.Config) { c.RunsPerHour = -1 }, false},
		{"global 0", func(c *demo.Config) { c.GlobalRunsPerHour = 0 }, false},
		{"active 0", func(c *demo.Config) { c.MaxActiveRuns = 0 }, false},
		{"runs per hour above global", func(c *demo.Config) { c.RunsPerHour, c.GlobalRunsPerHour = 5, 4 }, false},
		{"runs per hour 10001", func(c *demo.Config) { c.RunsPerHour, c.GlobalRunsPerHour = 10001, 10001 }, false},
		{"unknown mode", func(c *demo.Config) { c.Mode = "recorded" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := defaults()
			tc.mod(&cfg)
			if err := cfg.Validate(); (err == nil) != tc.ok {
				t.Errorf("Validate() = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

// ---- reset, ownership, status ------------------------------------------------------------------

func TestReset_StartsANewSessionAndDeletesNothing(t *testing.T) {
	f := seed(t, defaults())
	ctx := context.Background()
	s := f.newSession()
	if _, err := f.start(s); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Reset(ctx, s); !errors.Is(err, demo.ErrActiveRun) {
		t.Fatalf("err = %v, want ErrActiveRun while the session's run is active", err)
	}
	f.finishAll()
	fresh, err := f.svc.Reset(ctx, s)
	if err != nil || fresh == s || !demo.ValidSessionID(fresh) {
		t.Fatalf("Reset = %q, %v", fresh, err)
	}
	if got, created, err := f.svc.Session(ctx, s); err != nil || !created || got == s {
		t.Errorf("the old session must not be accepted after a reset: %q %v %v", got, created, err)
	}
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM investigations WHERE session_id = $1`, s).Scan(&n); err != nil || n != 1 {
		t.Errorf("the old session's investigation must stay (%d, %v)", n, err)
	}
	if _, err := f.start(fresh); err != nil {
		t.Errorf("the new session starts runs: %v", err)
	}
	if _, err := f.svc.Reset(ctx, "ses_"+strings.Repeat("cd", 16)); !errors.Is(err, demo.ErrUnknownSession) {
		t.Errorf("resetting an unknown session: %v", err)
	}
}

func TestOwns(t *testing.T) {
	f := seed(t, defaults())
	ctx := context.Background()
	a, b := f.newSession(), f.newSession()
	mine, err := f.start(a)
	if err != nil {
		t.Fatal(err)
	}
	admins, err := f.start("")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		session, inv string
		want         bool
	}{
		{a, mine.InvestigationID, true},
		{b, mine.InvestigationID, false},
		{a, admins.InvestigationID, false},
		{a, "inv_missing", false},
	} {
		if got, err := f.svc.Owns(ctx, tc.session, tc.inv); err != nil || got != tc.want {
			t.Errorf("Owns(%s, %s) = %v, %v; want %v", tc.session, tc.inv, got, err, tc.want)
		}
	}
}

func TestStatus(t *testing.T) {
	f := seed(t, defaults())
	ctx := context.Background()
	s := f.newSession()
	if _, err := f.start(s); err != nil {
		t.Fatal(err)
	}
	if _, err := f.start(""); err != nil {
		t.Fatal(err)
	}
	st, err := f.svc.Status(ctx, s, true)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode != "replay" || !st.Guest || st.KillSwitch || st.RunsPerHour != 3 || st.RunsLeft == nil || *st.RunsLeft != 2 ||
		st.ActiveRuns != 1 || st.MaxActiveRuns != 100 {
		t.Errorf("guest status = %+v (runs left %v)", st, st.RunsLeft)
	}
	admin, err := f.svc.Status(ctx, "", false)
	if err != nil || admin.Guest || admin.RunsLeft != nil || admin.ActiveRuns != 1 {
		t.Errorf("admin status = %+v, %v", admin, err)
	}
	for range 3 {
		f.finishAll()
		_, _ = f.start(s)
	}
	if st, err = f.svc.Status(ctx, s, true); err != nil || st.RunsLeft == nil || *st.RunsLeft != 0 {
		t.Errorf("runs left after the limit = %v, %v; never negative", st.RunsLeft, err)
	}
}
