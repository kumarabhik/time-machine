package storage_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/storage"
	"timemachine/backend/internal/testdb"
	"timemachine/backend/migrations"
)

func TestMigrate_AppliesOnceAndIsIdempotent(t *testing.T) {
	pool, _ := testdb.NewEmpty(t)
	ctx := context.Background()
	ms, err := storage.LoadMigrations(migrations.FS)
	if err != nil || len(ms) == 0 {
		t.Fatalf("load: %v (%d files)", err, len(ms))
	}
	done, err := storage.Migrate(ctx, pool, ms)
	if err != nil || len(done) != len(ms) {
		t.Fatalf("first run applied %v, err %v", done, err)
	}
	again, err := storage.Migrate(ctx, pool, ms)
	if err != nil || len(again) != 0 {
		t.Fatalf("second run applied %v, err %v; want nothing", again, err)
	}
}

func TestMigrate_DetectsEditedMigration(t *testing.T) {
	pool, _ := testdb.NewEmpty(t)
	ctx := context.Background()
	v1 := fstest.MapFS{"0001_x.sql": {Data: []byte("CREATE TABLE x (id int);")}}
	ms, _ := storage.LoadMigrations(v1)
	if _, err := storage.Migrate(ctx, pool, ms); err != nil {
		t.Fatal(err)
	}
	edited := fstest.MapFS{"0001_x.sql": {Data: []byte("CREATE TABLE x (id bigint);")}}
	ms2, _ := storage.LoadMigrations(edited)
	if _, err := storage.Migrate(ctx, pool, ms2); !errors.Is(err, storage.ErrMigrationChanged) {
		t.Fatalf("err = %v, want ErrMigrationChanged", err)
	}
}

func TestMigrate_FailedMigrationIsRolledBack(t *testing.T) {
	pool, _ := testdb.NewEmpty(t)
	ctx := context.Background()
	bad := fstest.MapFS{"0001_bad.sql": {Data: []byte("CREATE TABLE y (id int); SELECT * FROM does_not_exist;")}}
	ms, _ := storage.LoadMigrations(bad)
	if _, err := storage.Migrate(ctx, pool, ms); err == nil {
		t.Fatal("expected failure")
	}
	var exists bool
	_ = pool.QueryRow(ctx, `SELECT to_regclass('public.y') IS NOT NULL`).Scan(&exists)
	if exists {
		t.Fatal("partial migration left table y behind")
	}
}

func TestSetChecksum_StableAndOrderSensitive(t *testing.T) {
	ms, _ := storage.LoadMigrations(migrations.FS)
	a, b := storage.SetChecksum(ms), storage.SetChecksum(ms)
	if a != b || !strings.HasPrefix(a, "sha256:") {
		t.Fatalf("checksum not stable: %s vs %s", a, b)
	}
	if len(ms) > 1 {
		swapped := append([]storage.Migration{ms[1], ms[0]}, ms[2:]...)
		if storage.SetChecksum(swapped) == a {
			t.Fatal("checksum ignores order")
		}
	}
}

// ---------- schema invariants enforced by the database itself ----------

func seed(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	stmts := []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'admin@example.test', 'Admin', 'admin')`,
		`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo')`,
		`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'payment-service', 'var/repos/payment-service')`,
		`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 'payment-service', 'go', '{}', 'h')`,
		`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
		 VALUES ('evt_1', 'prj_1', 'svc_1', 'prod-a', 'e1', 'http_request_failed', 1, 'production', now(), '{}', 'sha256:` + strings.Repeat("0", 64) + `')`,
		`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		 VALUES ('inc_1', 'prj_1', 'svc_1', 'production', 'fp', 1, 'runtime.Error', 'high', now(), now())`,
	}
	for _, s := range stmts {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatalf("seed: %v\n%s", err, s)
		}
	}
}

func insertInvestigation(pool *pgxpool.Pool, id, status, key string) error {
	_, err := pool.Exec(context.Background(), `INSERT INTO investigations
		(id, incident_id, requested_by, status, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		VALUES ($1, 'inc_1', 'usr_1', $2, 'reproduce_and_repair', 'replay', 'evt_1', 'v1', $3, 'h')`, id, status, key)
	return err
}

func pgCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func TestSchema_OneActiveInvestigationPerIncident(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool)
	if err := insertInvestigation(pool, "inv_1", "QUEUED", "k1"); err != nil {
		t.Fatal(err)
	}
	err := insertInvestigation(pool, "inv_2", "REPRODUCING", "k2")
	if pgCode(err) != "23505" {
		t.Fatalf("second active investigation: err %v, want unique violation 23505", err)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE investigations SET status = 'COMPLETED' WHERE id = 'inv_1'`); err != nil {
		t.Fatal(err)
	}
	if err := insertInvestigation(pool, "inv_3", "QUEUED", "k3"); err != nil {
		t.Fatalf("new investigation after the first completed: %v", err)
	}
}

func TestSchema_EvidenceLedgerIsAppendOnly(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool)
	if err := insertInvestigation(pool, "inv_1", "QUEUED", "k1"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO evidence_ledger (id, investigation_id, entry_key, source, result) VALUES ('led_1', 'inv_1', 'E001', 'commit_digest', 'INFO')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE evidence_ledger SET result = 'PASS' WHERE id = 'led_1'`); pgCode(err) != "23001" {
		t.Fatalf("UPDATE ledger: err %v, want restrict_violation", err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM evidence_ledger WHERE id = 'led_1'`); pgCode(err) != "23001" {
		t.Fatalf("DELETE ledger: err %v, want restrict_violation", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO evidence_ledger (id, investigation_id, entry_key, source, result) VALUES ('led_2', 'inv_1', 'X1', 's', 'INFO')`); pgCode(err) != "23514" {
		t.Fatalf("bad entry key: err %v, want check violation", err)
	}
}

func TestSchema_ManifestsAreImmutable(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool)
	if err := insertInvestigation(pool, "inv_1", "QUEUED", "k1"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	hash := "sha256:" + strings.Repeat("a", 64)
	if _, err := pool.Exec(ctx, `INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
		VALUES ('man_1', 'inv_1', 1, '{}', $1, 'HIGH', '{}')`, hash); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE replay_manifests SET fidelity = 'FORENSIC'`); pgCode(err) != "23001" {
		t.Fatalf("UPDATE manifest: err %v, want restrict_violation", err)
	}
	// A changed plan is a new version, not an edit.
	if _, err := pool.Exec(ctx, `INSERT INTO replay_manifests (id, investigation_id, manifest_version, content, content_hash, fidelity, input_status_json)
		VALUES ('man_2', 'inv_1', 2, '{}', $1, 'APPROXIMATE', '{}')`, hash); err != nil {
		t.Fatalf("version 2: %v", err)
	}
}

func TestSchema_DedupeIsPerProducer(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool)
	ctx := context.Background()
	digest := "sha256:" + strings.Repeat("0", 64)
	insert := func(id, producer string) error {
		_, err := pool.Exec(ctx, `INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
			VALUES ($1, 'prj_1', 'svc_1', $2, 'e1', 'http_request_failed', 1, 'production', now(), '{}', $3)`, id, producer, digest)
		return err
	}
	if err := insert("evt_2", "prod-a"); pgCode(err) != "23505" {
		t.Fatalf("same producer + event id: err %v, want unique violation", err)
	}
	if err := insert("evt_3", "prod-b"); err != nil {
		t.Fatalf("different producer, same event id (S03) must be accepted: %v", err)
	}
}

func TestSchema_RejectsUnknownStatesAndShortSHAs(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool)
	ctx := context.Background()
	if err := insertInvestigation(pool, "inv_x", "DONE_ISH", "kx"); pgCode(err) != "23514" {
		t.Fatalf("unknown investigation status: err %v, want check violation", err)
	}
	_, err := pool.Exec(ctx, `INSERT INTO deployments (id, project_id, service_id, external_id, commit_sha, environment, deployed_at)
		VALUES ('dep_1', 'prj_1', 'svc_1', 'deploy_1', 'b7f293c', 'production', now())`)
	if pgCode(err) != "23514" {
		t.Fatalf("short commit sha: err %v, want check violation", err)
	}
}
