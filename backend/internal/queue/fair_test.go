package queue_test

// P2-23 (design §14.3): several workers share one queue fairly across organizations. A claim goes
// to the organization with the fewest running jobs (then the oldest job), and no organization
// runs more than its max_running_jobs at once, even when many workers claim at the same moment.
// A job whose lease expired is not running: it can be reclaimed (stale recovery is unchanged).

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/testdb"
)

// twoOrgs seeds org_a and org_b, each with a project, an incident and investigation inv_a / inv_b.
func twoOrgs(t *testing.T, limitA, limitB int) (*queue.Queue, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.New(t)
	ctx := context.Background()
	stmts := []string{`INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'a@x.test', 'A', 'admin')`}
	for _, o := range []struct {
		org   string
		limit int
	}{{"a", limitA}, {"b", limitB}} {
		stmts = append(stmts,
			fmt.Sprintf(`INSERT INTO organizations (id, name, max_running_jobs) VALUES ('org_%[1]s', '%[1]s', %[2]d)`, o.org, o.limit),
			fmt.Sprintf(`INSERT INTO projects (id, name, organization_id) VALUES ('prj_%[1]s', 'p%[1]s', 'org_%[1]s')`, o.org),
			fmt.Sprintf(`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_%[1]s', 'prj_%[1]s', 'local', 'r%[1]s', 'x')`, o.org),
			fmt.Sprintf(`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_%[1]s', 'prj_%[1]s', 'rep_%[1]s', 's%[1]s', 'go', '{}', 'h')`, o.org),
			fmt.Sprintf(`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
				VALUES ('evt_%[1]s', 'prj_%[1]s', 'svc_%[1]s', 'p', 'e%[1]s', 'http_request_failed', 1, 'production', now(), '{}', 'sha256:%064[2]d')`, o.org, 0),
			fmt.Sprintf(`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
				VALUES ('inc_%[1]s', 'prj_%[1]s', 'svc_%[1]s', 'production', 'fp%[1]s', 1, 'e', 'high', now(), now())`, o.org),
			fmt.Sprintf(`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
				VALUES ('inv_%[1]s', 'inc_%[1]s', 'usr_1', 'reproduce_and_repair', 'replay', 'evt_%[1]s', 'v1', 'k%[1]s', 'h')`, o.org))
	}
	for _, s := range stmts {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}
	return &queue.Queue{Pool: pool}, pool
}

// jobsFor enqueues n jobs for org ("a" or "b"); each is older than the next.
func jobsFor(t *testing.T, pool *pgxpool.Pool, org string, n int) {
	t.Helper()
	for i := range n {
		key := fmt.Sprintf("%s-%02d", org, i)
		id, err := queue.Enqueue(context.Background(), pool, queue.NewJob{InvestigationID: "inv_" + org, Type: "reproduce", IdempotencyKey: key})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(context.Background(), `UPDATE jobs SET next_run_at = now() - make_interval(secs => $2) WHERE id = $1`, id, 1000-i); err != nil {
			t.Fatal(err)
		}
	}
}

func claimOrg(t *testing.T, q *queue.Queue, worker string) string {
	t.Helper()
	l, err := q.Claim(context.Background(), worker, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if l == nil {
		return ""
	}
	return l.InvestigationID[len("inv_"):]
}

func TestClaim_AFloodingOrganizationDoesNotStarveAnother(t *testing.T) {
	q, pool := twoOrgs(t, 10, 10)
	jobsFor(t, pool, "a", 10) // all older than b's job
	jobsFor(t, pool, "b", 1)
	if _, err := pool.Exec(context.Background(), `UPDATE jobs SET next_run_at = now() - interval '1 second' WHERE investigation_id = 'inv_b'`); err != nil {
		t.Fatal(err)
	}
	var got []string
	for i := range 4 {
		got = append(got, claimOrg(t, q, fmt.Sprintf("w%d", i)))
	}
	if fmt.Sprint(got) != "[a b a a]" {
		t.Errorf("claims = %v, want [a b a a]: once a has a job running, b's job goes next", got)
	}
}

func TestClaim_AnOrganizationRunsAtMostItsLimit(t *testing.T) {
	q, pool := twoOrgs(t, 2, 10)
	jobsFor(t, pool, "a", 3)
	if a, b := claimOrg(t, q, "w1"), claimOrg(t, q, "w2"); a != "a" || b != "a" {
		t.Fatalf("first two claims = %s %s", a, b)
	}
	if got := claimOrg(t, q, "w3"); got != "" {
		t.Fatalf("a third job of org a was claimed (%q) while 2 run with a limit of 2", got)
	}
	jobsFor(t, pool, "b", 1)
	if got := claimOrg(t, q, "w3"); got != "b" {
		t.Errorf("another organization's job = %q, want b", got)
	}
	// One of a's leases expires (a worker died): it no longer counts as running, and it is the job
	// that gets reclaimed.
	if _, err := pool.Exec(context.Background(), `UPDATE jobs SET lease_until = clock_timestamp() - interval '1 second'
		WHERE id = (SELECT id FROM jobs WHERE investigation_id = 'inv_a' AND status = 'RUNNING' ORDER BY id LIMIT 1)`); err != nil {
		t.Fatal(err)
	}
	if got := claimOrg(t, q, "w4"); got != "a" {
		t.Errorf("after a lease expired, claim = %q, want a", got)
	}
	if got := claimOrg(t, q, "w5"); got != "" {
		t.Errorf("org a back at its limit, claim = %q, want none", got)
	}
}

func TestClaim_ConcurrentWorkersNeverPassTheLimit(t *testing.T) {
	q, pool := twoOrgs(t, 2, 10)
	jobsFor(t, pool, "a", 10)
	var mu sync.Mutex
	claimed := 0
	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			l, err := q.Claim(context.Background(), fmt.Sprintf("w%d", w), time.Minute)
			if err != nil {
				t.Error(err)
				return
			}
			if l != nil {
				mu.Lock()
				claimed++
				mu.Unlock()
			}
		}()
	}
	close(start)
	wg.Wait()
	if claimed != 2 {
		t.Errorf("%d jobs of org a claimed by 12 concurrent workers, want 2 (its limit)", claimed)
	}
}

func TestMigration_OrganizationsHaveABoundedRunningLimit(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	var limit int
	if err := pool.QueryRow(ctx, `SELECT max_running_jobs FROM organizations WHERE id = 'org_default'`).Scan(&limit); err != nil || limit < 1 {
		t.Fatalf("default organization limit = %d, %v", limit, err)
	}
	for _, bad := range []int{0, -1, 1001} {
		if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, name, max_running_jobs) VALUES ($1, $1, $2)`, fmt.Sprintf("org_bad_%d", bad+10), bad); err == nil {
			t.Errorf("max_running_jobs %d was accepted", bad)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO organizations (id, name, max_running_jobs) VALUES ('org_one', 'one', 1), ('org_max', 'max', 1000)`); err != nil {
		t.Errorf("the bounds 1 and 1000 were refused: %v", err)
	}
}
