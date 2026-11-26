package investigation_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/artifact"
	"timemachine/backend/internal/investigation"
	"timemachine/backend/internal/testdb"
)

var fixedNow = func() time.Time { return time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC) }

const sha40 = "08aef5cc0c7220df95e10a6ae545a56c65da8fc1"

func seedIncident(t *testing.T) (*pgxpool.Pool, *artifact.Store) {
	t.Helper()
	pool := testdb.New(t)
	digest := func(c string) string { return "sha256:" + repeat(c, 64) }
	for _, s := range []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'a@x.test', 'A', 'admin'), ('usr_2', 'b@x.test', 'B', 'admin')`,
		`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo'), ('prj_2', 'other')`,
		`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'r', 'x')`,
		`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 's', 'go', '{}', 'h')`,
		`INSERT INTO deployments (id, project_id, service_id, external_id, commit_sha, environment, deployed_at)
		 VALUES ('dep_1', 'prj_1', 'svc_1', 'deploy_101', '` + sha40 + `', 'production', '2026-11-24T10:00:00Z')`,
		`INSERT INTO events (id, project_id, service_id, deployment_id, producer_id, source_event_id, event_type, schema_version, environment, trace_id, occurred_at, payload, payload_digest) VALUES
		 ('evt_old', 'prj_1', 'svc_1', 'dep_1', 'p', 'e1', 'http_request_failed', 1, 'production', 'tr_old', '2026-11-24T11:00:00Z', '{}', '` + digest("a") + `'),
		 ('evt_new', 'prj_1', 'svc_1', 'dep_1', 'p', 'e2', 'http_request_failed', 1, 'production', 'tr_new', '2026-11-24T11:20:00Z', '{}', '` + digest("b") + `'),
		 ('evt_other', 'prj_1', 'svc_1', 'dep_1', 'p', 'e3', 'http_request_failed', 1, 'production', 'tr_x', '2026-11-24T11:30:00Z', '{}', '` + digest("c") + `')`,
		`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, route_template, severity, first_seen, last_seen, occurrence_count) VALUES
		 ('inc_1', 'prj_1', 'svc_1', 'production', 'fp1', 1, 'runtime.Error', 'POST /api/payments', 'high', '2026-11-24T11:00:00Z', '2026-11-24T11:20:00Z', 2),
		 ('inc_2', 'prj_1', 'svc_1', 'production', 'fp2', 1, 'other', NULL, 'low', '2026-11-24T11:30:00Z', '2026-11-24T11:30:00Z', 1)`,
		`INSERT INTO incident_events (incident_id, event_id) VALUES ('inc_1', 'evt_old'), ('inc_1', 'evt_new'), ('inc_2', 'evt_other')`,
	} {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatalf("%s: %v", s[:40], err)
		}
	}
	return pool, &artifact.Store{Pool: pool, Dir: t.TempDir()}
}

func repeat(c string, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = c[0]
	}
	return string(b)
}

func req(key string) investigation.StartRequest {
	return investigation.StartRequest{
		ProjectID: "prj_1", IncidentID: "inc_1", RequestedBy: "usr_1", IdempotencyKey: key,
		Mode: "reproduce_and_repair", LLMMode: "replay", PolicyVersion: "v1",
	}
}

func TestStartPinsLatestOccurrenceAndSnapshot(t *testing.T) {
	pool, store := seedIncident(t)
	ctx := context.Background()
	s, err := investigation.Start(ctx, pool, store, req("k1"), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if s.Status != investigation.Queued || s.Replayed || s.SnapshotRef == "" {
		t.Fatalf("started = %+v", s)
	}
	var pinned, ref, status string
	if err := pool.QueryRow(ctx, `SELECT pinned_occurrence_id, evidence_snapshot_ref, status FROM investigations WHERE id = $1`, s.InvestigationID).
		Scan(&pinned, &ref, &status); err != nil {
		t.Fatal(err)
	}
	if pinned != "evt_new" || ref != s.SnapshotRef || status != "QUEUED" {
		t.Fatalf("row: pinned=%s ref=%s status=%s", pinned, ref, status)
	}

	_, body, err := store.Get(ctx, "prj_1", ref)
	if err != nil {
		t.Fatal(err)
	}
	var snap investigation.Snapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Occurrence.EventID != "evt_new" || snap.Occurrence.TraceID != "tr_new" || snap.Deployment.CommitSHA != sha40 ||
		snap.Deployment.ExternalID != "deploy_101" || snap.Incident.OccurrenceCount != 2 || !snap.TakenAt.Equal(fixedNow()) {
		t.Fatalf("snapshot = %+v", snap)
	}

	// The snapshot is pinned to the investigation and cannot expire.
	if err := store.Expire(ctx, "prj_1", ref); err == nil {
		t.Fatal("pinned snapshot expired")
	}
	var jobs int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE investigation_id = $1 AND job_type = 'investigate' AND status = 'QUEUED'`, s.InvestigationID).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if jobs != 1 {
		t.Fatalf("queued jobs = %d", jobs)
	}

	// New evidence after the start never changes the pinned facts (§33.10).
	if _, err := pool.Exec(ctx, `UPDATE incidents SET occurrence_count = 50, last_seen = '2026-11-25T00:00:00Z' WHERE id = 'inc_1'`); err != nil {
		t.Fatal(err)
	}
	_, again, err := store.Get(ctx, "prj_1", ref)
	if err != nil || string(again) != string(body) {
		t.Fatalf("snapshot changed after new evidence: %v", err)
	}
}

func TestStartExplicitOccurrence(t *testing.T) {
	pool, store := seedIncident(t)
	r := req("k1")
	r.OccurrenceID = "evt_old"
	s, err := investigation.Start(context.Background(), pool, store, r, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	var pinned string
	_ = pool.QueryRow(context.Background(), `SELECT pinned_occurrence_id FROM investigations WHERE id = $1`, s.InvestigationID).Scan(&pinned)
	if pinned != "evt_old" {
		t.Fatalf("pinned = %s", pinned)
	}
}

func TestStartFailurePaths(t *testing.T) {
	pool, store := seedIncident(t)
	ctx := context.Background()
	cases := map[string]struct {
		mut  func(*investigation.StartRequest)
		want error
	}{
		"occurrence of another incident": {func(r *investigation.StartRequest) { r.OccurrenceID = "evt_other" }, investigation.ErrOccurrenceNotFound},
		"unknown occurrence":             {func(r *investigation.StartRequest) { r.OccurrenceID = "evt_nope" }, investigation.ErrOccurrenceNotFound},
		"unknown incident":               {func(r *investigation.StartRequest) { r.IncidentID = "inc_nope" }, investigation.ErrIncidentNotFound},
		"incident of another project":    {func(r *investigation.StartRequest) { r.ProjectID = "prj_2" }, investigation.ErrIncidentNotFound},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := req("k_" + name)
			c.mut(&r)
			if _, err := investigation.Start(ctx, pool, store, r, fixedNow); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
	for name, mut := range map[string]func(*investigation.StartRequest){
		"bad mode":     func(r *investigation.StartRequest) { r.Mode = "fix_everything" },
		"attempts > 3": func(r *investigation.StartRequest) { r.MaxPatchAttempts = 4 },
	} {
		t.Run(name, func(t *testing.T) {
			r := req("k_" + name)
			mut(&r)
			if _, err := investigation.Start(ctx, pool, store, r, fixedNow); err == nil {
				t.Fatal("invalid request accepted")
			}
		})
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM investigations`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d investigations created by failing requests", n)
	}
}

func TestStartIdempotency(t *testing.T) {
	pool, store := seedIncident(t)
	ctx := context.Background()
	first, err := investigation.Start(ctx, pool, store, req("same"), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	again, err := investigation.Start(ctx, pool, store, req("same"), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if again.InvestigationID != first.InvestigationID || !again.Replayed {
		t.Fatalf("replay = %+v, want %s", again, first.InvestigationID)
	}
	changed := req("same")
	changed.Mode = "reproduce_only"
	if _, err := investigation.Start(ctx, pool, store, changed, fixedNow); !errors.Is(err, investigation.ErrIdempotencyMismatch) {
		t.Fatalf("changed body: err = %v", err)
	}
	// Keys are scoped to the actor: another user's identical key is a separate request.
	other := req("same")
	other.RequestedBy = "usr_2"
	var active *investigation.ActiveExistsError
	if _, err := investigation.Start(ctx, pool, store, other, fixedNow); !errors.As(err, &active) || active.ExistingID != first.InvestigationID {
		t.Fatalf("other actor: err = %v", err)
	}
}

// T04: one active investigation per incident, also under a race.
func TestStartOneActivePerIncident(t *testing.T) {
	pool, store := seedIncident(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	results := make([]investigation.Started, 8)
	errs := make([]error, 8)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = investigation.Start(ctx, pool, store, req("race_"+string(rune('a'+i))), fixedNow)
		}()
	}
	wg.Wait()
	winner := ""
	for i, err := range errs {
		if err == nil {
			if winner != "" {
				t.Fatalf("two investigations started: %s and %s", winner, results[i].InvestigationID)
			}
			winner = results[i].InvestigationID
		}
	}
	if winner == "" {
		t.Fatalf("no investigation started: %v", errs)
	}
	for _, err := range errs {
		var active *investigation.ActiveExistsError
		if err != nil && (!errors.As(err, &active) || active.ExistingID != winner) {
			t.Fatalf("loser err = %v, want ActiveExistsError(%s)", err, winner)
		}
	}

	// Once the active one ends, a new investigation may start; other incidents are unaffected.
	if _, err := pool.Exec(ctx, `UPDATE investigations SET status = 'FAILED' WHERE id = $1`, winner); err != nil {
		t.Fatal(err)
	}
	if _, err := investigation.Start(ctx, pool, store, req("after"), fixedNow); err != nil {
		t.Fatalf("start after terminal: %v", err)
	}
	r := req("inc2")
	r.IncidentID = "inc_2"
	if _, err := investigation.Start(ctx, pool, store, r, fixedNow); err != nil {
		t.Fatalf("other incident: %v", err)
	}
}
