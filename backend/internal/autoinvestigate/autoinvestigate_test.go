package autoinvestigate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/artifact"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/testdb"
)

var now = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

func TestConfigFromEnv(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	c, err := ConfigFromEnv(env(nil))
	if err != nil || c.Enabled {
		t.Fatalf("default: %+v %v (off by default)", c, err)
	}
	c, err = ConfigFromEnv(env(map[string]string{"TM_AUTO_INVESTIGATE": "on", "TM_AUTO_INVESTIGATE_USER": "usr_auto"}))
	if err != nil || !c.Enabled || c.Mode != "reproduce_only" || c.MaxPerHour != DefaultMaxPerHour || c.Lookback != DefaultLookback || c.UserID != "usr_auto" {
		t.Fatalf("on: %+v %v", c, err)
	}
	for _, n := range []string{"1", "100"} {
		if _, err := ConfigFromEnv(env(map[string]string{"TM_AUTO_INVESTIGATE": "on", "TM_AUTO_INVESTIGATE_USER": "u", "TM_AUTO_INVESTIGATE_MAX_PER_HOUR": n})); err != nil {
			t.Errorf("max %s: %v", n, err)
		}
	}
	for name, m := range map[string]map[string]string{
		"no user":              {"TM_AUTO_INVESTIGATE": "on"},
		"max 0":                {"TM_AUTO_INVESTIGATE": "on", "TM_AUTO_INVESTIGATE_USER": "u", "TM_AUTO_INVESTIGATE_MAX_PER_HOUR": "0"},
		"max -1":               {"TM_AUTO_INVESTIGATE": "on", "TM_AUTO_INVESTIGATE_USER": "u", "TM_AUTO_INVESTIGATE_MAX_PER_HOUR": "-1"},
		"max 101":              {"TM_AUTO_INVESTIGATE": "on", "TM_AUTO_INVESTIGATE_USER": "u", "TM_AUTO_INVESTIGATE_MAX_PER_HOUR": "101"},
		"max not a number":     {"TM_AUTO_INVESTIGATE": "on", "TM_AUTO_INVESTIGATE_USER": "u", "TM_AUTO_INVESTIGATE_MAX_PER_HOUR": "lots"},
		"unknown mode":         {"TM_AUTO_INVESTIGATE": "on", "TM_AUTO_INVESTIGATE_USER": "u", "TM_AUTO_INVESTIGATE_MODE": "fix_everything"},
		"lookback 0":           {"TM_AUTO_INVESTIGATE": "on", "TM_AUTO_INVESTIGATE_USER": "u", "TM_AUTO_INVESTIGATE_LOOKBACK_HOURS": "0"},
		"lookback over a week": {"TM_AUTO_INVESTIGATE": "on", "TM_AUTO_INVESTIGATE_USER": "u", "TM_AUTO_INVESTIGATE_LOOKBACK_HOURS": "169"},
		"switch misspelled":    {"TM_AUTO_INVESTIGATE": "yes please"},
	} {
		if _, err := ConfigFromEnv(env(m)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if c, err := ConfigFromEnv(env(map[string]string{"TM_AUTO_INVESTIGATE": "on", "TM_AUTO_INVESTIGATE_USER": "u", "TM_AUTO_INVESTIGATE_MODE": "reproduce_and_repair"})); err != nil || c.Mode != "reproduce_and_repair" {
		t.Errorf("repair mode: %+v %v", c, err)
	}
}

// seed makes project prj_1 in org_default with users usr_auto (developer) and usr_view (viewer),
// and incidents: three fresh ones never investigated (new1 oldest), one stale, one already
// investigated, one resolved.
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
	exec(`INSERT INTO users (id, email, name, role) VALUES ('usr_auto', 'auto@x.test', 'Auto', 'viewer'), ('usr_view', 'v@x.test', 'V', 'viewer')`)
	exec(`INSERT INTO memberships (organization_id, user_id, role) VALUES ('org_default', 'usr_auto', 'developer'), ('org_default', 'usr_view', 'viewer')`)
	exec(`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo')`)
	exec(`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'r', 'x')`)
	exec(`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 'svc', 'go', '{}', 'h')`)
	for i, inc := range []struct {
		id, status string
		lastSeen   time.Duration // before now
	}{
		{"inc_new1", "OPEN", 3 * time.Hour}, {"inc_new2", "REOPENED", 2 * time.Hour}, {"inc_new3", "OPEN", time.Hour},
		{"inc_stale", "OPEN", 72 * time.Hour}, {"inc_done", "OPEN", time.Hour}, {"inc_resolved", "RESOLVED", time.Hour},
	} {
		seen := now.Add(-inc.lastSeen)
		exec(`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
			VALUES ($1, 'prj_1', 'svc_1', 'p', $1, 'http_request_failed', 1, 'production', $2, '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000')`, "evt_"+inc.id, seen)
		exec(`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen, status)
			VALUES ($1, 'prj_1', 'svc_1', 'production', $1, 1, 'e', 'high', $2, $3, $4)`, inc.id, seen.Add(-time.Duration(i)*time.Minute), seen, inc.status)
		exec(`INSERT INTO incident_events (incident_id, event_id) VALUES ($1, $2)`, inc.id, "evt_"+inc.id)
	}
	exec(`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash, status)
		VALUES ('inv_old', 'inc_done', 'usr_view', 'reproduce_only', 'replay', 'evt_inc_done', 'v1', 'manual', 'h', 'COMPLETED')`)
	return pool
}

func monitor(t *testing.T, pool *pgxpool.Pool, c Config) *Monitor {
	t.Helper()
	starter := &investigation.Starter{Pool: pool, Store: &artifact.Store{Pool: pool, Dir: t.TempDir()}, Now: func() time.Time { return now },
		PolicyVersion: "v3.1", LLMMode: "replay"}
	return &Monitor{Pool: pool, Starter: starter, Config: c, Now: func() time.Time { return now }, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func on(max int) Config {
	return Config{Enabled: true, Mode: "reproduce_only", MaxPerHour: max, Lookback: DefaultLookback, UserID: "usr_auto"}
}

func count(t *testing.T, pool *pgxpool.Pool, sql string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestOffStartsNothing(t *testing.T) {
	pool := seed(t)
	n, err := monitor(t, pool, Config{}).Sweep(context.Background())
	if err != nil || n != 0 || count(t, pool, `SELECT count(*) FROM investigations`) != 1 {
		t.Fatalf("started %d: %v", n, err)
	}
}

func TestSweepStartsFreshIncidentsWithinQuota(t *testing.T) {
	pool := seed(t)
	m := monitor(t, pool, on(2))
	n, err := m.Sweep(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("first sweep started %d: %v", n, err)
	}
	// Oldest first; reproduce_only; as the configured user; one key per incident.
	rows, err := pool.Query(context.Background(), `SELECT incident_id, mode, requested_by, idempotency_key FROM investigations WHERE id <> 'inv_old' ORDER BY incident_id`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var inc, mode, by, key string
		if err := rows.Scan(&inc, &mode, &by, &key); err != nil {
			t.Fatal(err)
		}
		got = append(got, strings.Join([]string{inc, mode, by, key}, " "))
	}
	rows.Close()
	want := []string{"inc_new1 reproduce_only usr_auto auto:inc_new1", "inc_new2 reproduce_only usr_auto auto:inc_new2"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v, want %v", got, want)
	}
	if a := count(t, pool, `SELECT count(*) FROM audit_events WHERE action = 'investigation.auto_start' AND actor_id = 'usr_auto'`); a != 2 {
		t.Fatalf("%d audit rows", a)
	}
	// The quota is used up for this hour: nothing more.
	if n, err := m.Sweep(context.Background()); err != nil || n != 0 {
		t.Fatalf("second sweep started %d: %v", n, err)
	}
	// An hour later the third fresh incident starts; the stale, investigated and resolved ones never do.
	m.Now = func() time.Time { return now.Add(61 * time.Minute) }
	if n, err := m.Sweep(context.Background()); err != nil || n != 1 {
		t.Fatalf("later sweep started %d: %v", n, err)
	}
	for _, inc := range []string{"inc_stale", "inc_done", "inc_resolved"} {
		if c := count(t, pool, `SELECT count(*) FROM investigations WHERE incident_id = '`+inc+`' AND idempotency_key LIKE 'auto:%'`); c != 0 {
			t.Errorf("%s was auto-investigated", inc)
		}
	}
}

// Concurrent sweeps (several API processes) never pass the quota: the check runs under a lock
// inside the starter's own transaction.
func TestConcurrentSweepsKeepTheQuota(t *testing.T) {
	pool := seed(t)
	var wg sync.WaitGroup
	total := make([]int, 6)
	for i := range total {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := monitor(t, pool, on(2)).Sweep(context.Background())
			if err != nil {
				t.Error(err)
			}
			total[i] = n
		}()
	}
	wg.Wait()
	if c := count(t, pool, `SELECT count(*) FROM investigations WHERE idempotency_key LIKE 'auto:%'`); c != 2 {
		t.Fatalf("%d auto investigations, want 2 (sweeps reported %v)", c, total)
	}
}

// Fail closed: a user who may not start investigations (or does not exist) starts nothing.
func TestTheUserMustHoldStartInvestigation(t *testing.T) {
	for _, user := range []string{"usr_view", "usr_missing"} {
		pool := seed(t)
		c := on(5)
		c.UserID = user
		n, err := monitor(t, pool, c).Sweep(context.Background())
		if !errors.Is(err, ErrNotPermitted) || n != 0 {
			t.Errorf("%s: started %d: %v", user, n, err)
		}
		if c := count(t, pool, `SELECT count(*) FROM investigations`) + count(t, pool, `SELECT count(*) FROM audit_events`); c != 1 {
			t.Errorf("%s: wrote %d rows", user, c-1)
		}
	}
}

func TestStatus(t *testing.T) {
	pool := seed(t)
	m := monitor(t, pool, on(2))
	if _, err := m.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	s, err := m.Status(context.Background(), "prj_1")
	if err != nil || !s.Enabled || s.Mode != "reproduce_only" || s.MaxPerHour != 2 || s.StartedLastHour != 2 || s.LookbackHours != 24 {
		t.Fatalf("%+v %v", s, err)
	}
	off, err := monitor(t, pool, Config{}).Status(context.Background(), "prj_1")
	if err != nil || off.Enabled || off.StartedLastHour != 2 {
		t.Fatalf("off: %+v %v", off, err)
	}
}

// The race that matters: different incidents started at the same moment. Without the lock inside
// the starter's transaction, each would count the same committed starts and all would pass.
func TestConcurrentStartsOfDifferentIncidentsKeepTheQuota(t *testing.T) {
	pool := seed(t)
	ctx := context.Background()
	var ids []string
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("inc_race%d", i)
		ids = append(ids, id)
		if _, err := pool.Exec(ctx, `INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
			VALUES ($1, 'prj_1', 'svc_1', 'p', $1, 'http_request_failed', 1, 'production', $2, '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000')`, "evt_"+id, now); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
			VALUES ($1, 'prj_1', 'svc_1', 'production', $1, 1, 'e', 'high', $2, $2)`, id, now); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO incident_events (incident_id, event_id) VALUES ($1, $2)`, id, "evt_"+id); err != nil {
			t.Fatal(err)
		}
	}
	m := monitor(t, pool, on(2))
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := m.startOne(ctx, candidate{incident: id, project: "prj_1", org: "org_default"}, now); err != nil && !errors.Is(err, errQuota) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if c := count(t, pool, `SELECT count(*) FROM investigations WHERE idempotency_key LIKE 'auto:%'`); c != 2 {
		t.Fatalf("%d automatic investigations started at once, want the quota of 2", c)
	}
}
