package budget_test

// J09 (design §33.15, §35.5, DEC-041, spec task 6, R7): every budgeted resource is reserved
// atomically before it is used, under the job's lease, and never past its cap.

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/budget"
	"timemachine/backend/internal/queue"
	"timemachine/backend/internal/testdb"
)

func seed(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	for _, s := range []string{
		`INSERT INTO users (id, email, name, role) VALUES ('usr_1', 'a@x.test', 'A', 'admin')`,
		`INSERT INTO projects (id, name) VALUES ('prj_1', 'demo')`,
		`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_1', 'prj_1', 'local', 'r', 'x')`,
		`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_1', 'prj_1', 'rep_1', 's', 'go', '{}', 'h')`,
		`INSERT INTO events (id, project_id, service_id, producer_id, source_event_id, event_type, schema_version, environment, occurred_at, payload, payload_digest)
		 VALUES ('evt_1', 'prj_1', 'svc_1', 'p', 'e', 'http_request_failed', 1, 'production', now(), '{}', 'sha256:0000000000000000000000000000000000000000000000000000000000000000')`,
		`INSERT INTO incidents (id, project_id, service_id, environment, fingerprint, fingerprint_version, error_type, severity, first_seen, last_seen)
		 VALUES ('inc_1', 'prj_1', 'svc_1', 'production', 'fp', 1, 'e', 'high', now(), now())`,
		`INSERT INTO investigations (id, incident_id, requested_by, mode, llm_mode, pinned_occurrence_id, policy_version, idempotency_key, request_hash)
		 VALUES ('inv_1', 'inc_1', 'usr_1', 'reproduce_only', 'replay', 'evt_1', 'v1', 'k', 'h')`,
	} {
		if _, err := pool.Exec(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	return pool
}

// lease enqueues and claims a real job, so the lease predicate is the queue's own.
func lease(t *testing.T, pool *pgxpool.Pool, key string) *queue.Lease {
	t.Helper()
	ctx := context.Background()
	if _, err := queue.Enqueue(ctx, pool, queue.NewJob{InvestigationID: "inv_1", Type: "trial", IdempotencyKey: key}); err != nil {
		t.Fatal(err)
	}
	l, err := (&queue.Queue{Pool: pool}).Claim(ctx, "w1", time.Minute)
	if err != nil || l == nil {
		t.Fatalf("claim: %v %v", l, err)
	}
	return l
}

func used(t *testing.T, b *budget.Budget, res budget.Resource) int {
	t.Helper()
	n, err := b.Used(context.Background(), "inv_1", res)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestReserve_GivesUpToTheAskAndNeverPastTheCap(t *testing.T) {
	pool := seed(t)
	b := &budget.Budget{Pool: pool}
	l := lease(t, pool, "j1")
	ctx := context.Background()
	r1, err := b.Reserve(ctx, l, "inv_1", budget.ProviderRequests, 6, 12, "detective")
	if err != nil || r1.Amount != 6 {
		t.Fatalf("first reservation %+v %v, want 6", r1, err)
	}
	r2, err := b.Reserve(ctx, l, "inv_1", budget.ProviderRequests, 6, 12, "prosecutor")
	if err != nil || r2.Amount != 6 {
		t.Fatalf("second reservation %+v %v, want 6", r2, err)
	}
	_, err = b.Reserve(ctx, l, "inv_1", budget.ProviderRequests, 6, 12, "defense:1")
	var ex *budget.ExhaustedError
	if !errors.Is(err, budget.ErrBudget) || !errors.As(err, &ex) || ex.Resource != budget.ProviderRequests || ex.Cap != 12 {
		t.Fatalf("err = %v, want ErrBudget naming provider_requests and its cap", err)
	}
	// a refund frees what was not used: max(1, 0) is charged for a replay hit
	if err := b.Charge(ctx, l, r1, 0); err != nil {
		t.Fatal(err)
	}
	if n := used(t, b, budget.ProviderRequests); n != 7 {
		t.Fatalf("used = %d, want 1 + 6", n)
	}
	r3, err := b.Reserve(ctx, l, "inv_1", budget.ProviderRequests, 6, 12, "defense:1")
	if err != nil || r3.Amount != 5 {
		t.Fatalf("third reservation %+v %v, want the 5 that remain", r3, err)
	}
}

func TestReserve_ARetryOfTheSameCallReusesItsReservation(t *testing.T) {
	pool := seed(t)
	b := &budget.Budget{Pool: pool}
	l := lease(t, pool, "j1")
	ctx := context.Background()
	r1, err := b.Reserve(ctx, l, "inv_1", budget.ProviderRequests, 6, 12, "defense:1")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Uncertain(ctx, l, r1); err != nil {
		t.Fatal(err)
	}
	r2, err := b.Reserve(ctx, l, "inv_1", budget.ProviderRequests, 6, 12, "defense:1")
	if err != nil || r2.ID != r1.ID || r2.Amount != r1.Amount || !r2.Reused {
		t.Fatalf("retry = %+v %v, want the same row %s with the same allowance", r2, err, r1.ID)
	}
	if n := used(t, b, budget.ProviderRequests); n != 6 {
		t.Errorf("used = %d: a retry never reserves twice (R7.4)", n)
	}
	// After a charge the retry still gets the allowance it first sent: the agent service
	// hashes the whole request under one idempotency key, so a different allowance would be
	// refused as IDEMPOTENCY_KEY_REUSED.
	if err := b.Charge(ctx, l, r2, 1); err != nil {
		t.Fatal(err)
	}
	r3, err := b.Reserve(ctx, l, "inv_1", budget.ProviderRequests, 6, 12, "defense:1")
	if err != nil || r3.Amount != 6 || !r3.Reused {
		t.Fatalf("retry after a charge = %+v %v, want the original allowance 6", r3, err)
	}
	if n := used(t, b, budget.ProviderRequests); n != 1 {
		t.Errorf("used = %d: reusing a charged reservation does not re-reserve it", n)
	}
}

func TestCharge_KeepsWhatWasReallySentAndUncertainKeepsTheWholeAllowance(t *testing.T) {
	pool := seed(t)
	b := &budget.Budget{Pool: pool}
	l := lease(t, pool, "j1")
	ctx := context.Background()
	a, _ := b.Reserve(ctx, l, "inv_1", budget.ProviderRequests, 6, 12, "a")
	c, _ := b.Reserve(ctx, l, "inv_1", budget.ProviderRequests, 6, 12, "c")
	if err := b.Charge(ctx, l, a, 3); err != nil {
		t.Fatal(err)
	}
	if err := b.Uncertain(ctx, l, c); err != nil { // the response was lost after sending (§33.9)
		t.Fatal(err)
	}
	if n := used(t, b, budget.ProviderRequests); n != 9 {
		t.Errorf("used = %d, want 3 + 6", n)
	}
	d, err := b.Reserve(ctx, l, "inv_1", budget.ProviderRequests, 6, 12, "d")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Release(ctx, l, d); err != nil { // never sent
		t.Fatal(err)
	}
	if n := used(t, b, budget.ProviderRequests); n != 9 {
		t.Errorf("used = %d after a release, want 9", n)
	}
}

func TestReserve_RefusesAnAskOrCapThatIsNotPositive(t *testing.T) {
	pool := seed(t)
	b := &budget.Budget{Pool: pool}
	l := lease(t, pool, "j1")
	for _, tc := range []struct{ ask, cap int }{{0, 12}, {-1, 12}, {6, 0}, {6, -3}} {
		if _, err := b.Reserve(context.Background(), l, "inv_1", budget.ProviderRequests, tc.ask, tc.cap, "k"+strconv.Itoa(tc.ask)+"_"+strconv.Itoa(tc.cap)); err == nil || errors.Is(err, budget.ErrBudget) {
			t.Errorf("ask %d cap %d: err = %v, want a refusal that is not a budget stop", tc.ask, tc.cap, err)
		}
	}
	if n := used(t, b, budget.ProviderRequests); n != 0 {
		t.Errorf("used = %d", n)
	}
	r, _ := b.Reserve(context.Background(), l, "inv_1", budget.ProviderRequests, 2, 12, "ok")
	if err := b.Charge(context.Background(), l, r, -1); err == nil {
		t.Error("a negative count was charged")
	}
}

func TestReserve_TwentyConcurrentCallersNeverExceedTheCap(t *testing.T) {
	pool := seed(t)
	b := &budget.Budget{Pool: pool}
	l := lease(t, pool, "j1")
	var wg sync.WaitGroup
	var mu sync.Mutex
	got := 0
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := b.Reserve(context.Background(), l, "inv_1", budget.ProviderRequests, 1, 12, "c"+strconv.Itoa(i))
			if err == nil {
				mu.Lock()
				got += r.Amount
				mu.Unlock()
			} else if !errors.Is(err, budget.ErrBudget) {
				t.Errorf("caller %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
	if got != 12 || used(t, b, budget.ProviderRequests) != 12 {
		t.Fatalf("granted %d, stored %d, want exactly the cap of 12", got, used(t, b, budget.ProviderRequests))
	}
}

func TestReserve_AStaleOrExpiredLeaseReservesNothing(t *testing.T) {
	pool := seed(t)
	b := &budget.Budget{Pool: pool}
	ctx := context.Background()
	l := lease(t, pool, "j1")
	stale := *l
	stale.Token--
	if _, err := b.Reserve(ctx, &stale, "inv_1", budget.ProviderRequests, 6, 12, "s"); !errors.Is(err, queue.ErrLeaseLost) {
		t.Errorf("stale token: err = %v, want ErrLeaseLost", err)
	}
	other := *l
	other.WorkerID = "w2"
	if _, err := b.Reserve(ctx, &other, "inv_1", budget.ProviderRequests, 6, 12, "o"); !errors.Is(err, queue.ErrLeaseLost) {
		t.Errorf("other worker: err = %v, want ErrLeaseLost", err)
	}
	r, err := b.Reserve(ctx, l, "inv_1", budget.ProviderRequests, 6, 12, "e")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET lease_until = clock_timestamp() - interval '1 second' WHERE id = $1`, l.JobID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Reserve(ctx, l, "inv_1", budget.ProviderRequests, 6, 12, "x"); !errors.Is(err, queue.ErrLeaseLost) {
		t.Errorf("expired lease: err = %v, want ErrLeaseLost", err)
	}
	if err := b.Charge(ctx, l, r, 1); !errors.Is(err, queue.ErrLeaseLost) {
		t.Errorf("charge on an expired lease: err = %v, want ErrLeaseLost", err)
	}
	if n := used(t, b, budget.ProviderRequests); n != 6 {
		t.Errorf("used = %d: the refused charge leaves the whole allowance counted", n)
	}
}
