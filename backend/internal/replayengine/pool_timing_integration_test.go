package replayengine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/sandbox"
)

func waitPoolReady(t *testing.T, pool *pgxpool.Pool, prefix string, n int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var got int
		if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM pg_database WHERE datname LIKE $1", "run_"+prefix+"%").Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pool filled %d of %d clones", got, n)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func countDBs(t *testing.T, pool *pgxpool.Pool, like string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM pg_database WHERE datname LIKE $1", like).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// S08: the pool hands out each warm clone once, the reaper leaves pool clones alone while the
// pool owns them, and Close drops what is left.
func TestClonePoolLifecycle(t *testing.T) {
	e, reg, shas, admin := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	owner := "test-" + newRunID(t)
	cp := sandbox.NewClonePool(e.Cloner, 2)
	cp.Tag = sandbox.OwnerTag(owner)
	cp.Start(ctx)
	probe := cp.Tag + "_" + cp.Prefix()
	waitPoolReady(t, admin, probe, 2)

	// The reaper with the pool as "active" keeps its clones.
	if _, err := e.Docker.Reap(ctx, e.Cloner, e.DBContainer, owner, cp.Owns); err != nil {
		t.Fatal(err)
	}
	if n := countDBs(t, admin, "run_"+probe+"%"); n < 2 {
		t.Fatalf("reaper removed live pool clones: %d left", n)
	}

	e.Pool = cp
	runID := newRunID(t)
	out, err := e.Replay(ctx, reg, shas["c1"], nil, runID, 1, zeroInstallments("req_pool_"+runID))
	if err != nil {
		t.Fatal(err)
	}
	if !out.WarmClone {
		t.Error("replay did not get a warm clone")
	}
	if out.Signature.OutcomeClass != "HTTP_500_RECOVERED" {
		t.Errorf("signature = %+v", out.Signature)
	}

	if err := cp.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := countDBs(t, admin, "run_"+probe+"%"); n != 0 {
		t.Fatalf("%d pool clones left after Close", n)
	}
}

// S08 measurement (review F-6). Opt-in: TM_MEASURE=<warm samples>. Prints p50/p95 for a cold
// attempt (image removed first) and for warm attempts (cached image, pooled clone).
func TestMeasureReplayTiming(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("TM_MEASURE"))
	if n <= 0 {
		t.Skip("set TM_MEASURE=<samples> to measure")
	}
	e, reg, shas, _ := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	c := zeroInstallments("")
	c.Request.Body = json.RawMessage(`{"customer_id":"cus_p1","amount":1000,"currency":"USD","installments":2}`)
	c.Mocks = gatewayOK(t)

	run := func() (time.Duration, Outcome) {
		runID := newRunID(t)
		c.Request.RequestID = "req_m_" + runID
		start := time.Now()
		out, err := e.Replay(ctx, reg, shas["c0"], nil, runID, 1, c)
		wall := time.Since(start) // includes cleanup
		if err != nil {
			t.Fatal(err)
		}
		if out.Observation.Status != 201 {
			t.Fatalf("status %d", out.Observation.Status)
		}
		return wall, out
	}

	// Cold: no cached image, no pool.
	tag := sandbox.ImageTag(sandbox.BuildSpec{CommitSHA: shas["c0"], Recipe: sandbox.Recipe{
		BuilderImage: reg.Build.BuilderImage, RuntimeImage: e.RuntimeImg, Flags: reg.Build.Flags,
		MainPackage: reg.Build.MainPackage, Env: reg.Build.Env,
	}})
	_, _ = e.Docker.Run(ctx, nil, "image", "rm", "-f", tag)
	cold, coldOut := run()
	t.Logf("cold: wall %s, phases %s", cold.Round(time.Millisecond), phases(coldOut))

	// Warm without the pool, with it, then with the pool and background teardown (S08b).
	for mode, pooled := range []bool{false, true, true} {
		background := mode == 2
		if background {
			e.Background = &Background{}
		}
		var cp *sandbox.ClonePool
		if pooled {
			cp = sandbox.NewClonePool(e.Cloner, 2)
			cp.Start(ctx)
			e.Pool = cp
			time.Sleep(2 * time.Second)
		}
		var walls []time.Duration
		sums := map[string]time.Duration{}
		for range n {
			w, out := run()
			walls = append(walls, w)
			for _, p := range out.Timings {
				sums[p.Name] += p.Duration
			}
		}
		sort.Slice(walls, func(i, j int) bool { return walls[i] < walls[j] })
		var mean []string
		for _, name := range []string{"admission", "build", "clone", "start", "step:request", "observe"} {
			mean = append(mean, fmt.Sprintf("%s=%s", name, (sums[name]/time.Duration(n)).Round(time.Millisecond)))
		}
		if background {
			if err := e.Background.Wait(); err != nil {
				t.Fatalf("background teardown: %v", err)
			}
			e.Background = nil
		}
		t.Logf("warm pooled=%v background=%v n=%d: p50 %s p95 %s min %s max %s; mean phases %v", pooled, background, n, pct(walls, 50), pct(walls, 95), walls[0].Round(time.Millisecond), walls[n-1].Round(time.Millisecond), mean)
		if cp != nil {
			if err := cp.Close(context.Background()); err != nil {
				t.Fatal(err)
			}
			e.Pool = nil
		}
	}
}

func pct(sorted []time.Duration, p int) time.Duration {
	i := (len(sorted)*p + 99) / 100
	return sorted[max(i-1, 0)].Round(time.Millisecond)
}

func phases(out Outcome) string {
	s := ""
	for _, p := range out.Timings {
		s += fmt.Sprintf("%s=%s ", p.Name, p.Duration.Round(time.Millisecond))
	}
	return s
}

// S08b: background teardown returns early but still removes everything and frees the slot.
func TestBackgroundTeardownCleansUp(t *testing.T) {
	e, reg, shas, admin := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	e.Background = &Background{}
	e.Admission = sandbox.NewAdmission(4, 1)
	runID := newRunID(t)
	c := zeroInstallments("req_bg_" + runID)
	c.Investigation = "inv_bg"
	out, err := e.Replay(ctx, reg, shas["c1"], nil, runID, 1, c)
	if err != nil {
		t.Fatal(err)
	}
	if out.Signature.OutcomeClass != "HTTP_500_RECOVERED" {
		t.Fatalf("signature = %+v", out.Signature)
	}
	if err := e.Background.Wait(); err != nil {
		t.Fatal(err)
	}
	assertNothingLeft(t, e, admin, runID)
	if g, per := e.Admission.InUse("inv_bg"); g != 0 || per != 0 {
		t.Fatalf("slot still held after teardown: %d/%d", g, per)
	}
}
