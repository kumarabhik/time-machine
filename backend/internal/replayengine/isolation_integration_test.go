package replayengine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"timemachine/backend/internal/sandbox"
)

// S02/S03: a run's database role reaches only its own clone, and the run network has no route out.
func TestIsolationRoleOnlyReachesOwnClone(t *testing.T) {
	e, _, _, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := e.Cloner.Harden(ctx); err != nil {
		t.Fatal(err)
	}

	a, err := e.Cloner.New(ctx, newRunID(t))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Cloner.Drop(context.Background(), a)
	b, err := e.Cloner.New(ctx, newRunID(t))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Cloner.Drop(context.Background(), b)

	host := pool.Config().ConnConfig.Host
	port := pool.Config().ConnConfig.Port
	connect := func(cl sandbox.Clone, db string) error {
		c, err := pgx.Connect(ctx, fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable", cl.Role, cl.Password, host, port, db))
		if err == nil {
			c.Close(ctx)
		}
		return err
	}
	if err := connect(a, a.Database); err != nil {
		t.Fatalf("own clone must be reachable: %v", err)
	}
	// a database that disappears between the listing and the attempt (ERR-040) is listed here
	// and dropped before the loop, so that branch runs on every test run
	gone, err := e.Cloner.New(ctx, newRunID(t))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, "SELECT datname FROM pg_database WHERE datname <> $1 AND datname <> 'template0'", a.Database)
	if err != nil {
		t.Fatal(err)
	}
	others, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(others, gone.Database) {
		t.Fatalf("the listing must include %s", gone.Database)
	}
	if err := e.Cloner.Drop(ctx, gone); err != nil {
		t.Fatal(err)
	}
	exists := func(db string) bool {
		var n int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM pg_database WHERE datname = $1", db).Scan(&n); err != nil {
			t.Fatalf("re-check %s: %v", db, err)
		}
		return n > 0
	}
	for _, db := range others {
		err := connect(a, db)
		switch {
		case err == nil:
			t.Errorf("run role %s connected to %s", a.Role, db)
		case strings.Contains(err.Error(), "permission denied") || strings.Contains(err.Error(), "not currently accepting connections"):
			// Denied either by privilege or by datallowconn=false (fixture templates).
		case strings.Contains(err.Error(), "(SQLSTATE 3D000)") && !exists(db):
			// Dropped between the listing and the attempt by a test of another package running
			// at the same time (ERR-040): a database that no longer exists cannot be reached.
		default:
			// anything else (e.g. a network error) would not prove isolation
			t.Errorf("%s: unexpected error %v", db, err)
		}
	}
}

func TestIsolationNetworkHasNoEgress(t *testing.T) {
	e, _, _, _ := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runID := newRunID(t)
	netName := "tm-net-" + runID
	if _, err := e.Docker.Run(ctx, nil, "network", "create", "--internal", "--label", sandbox.LabelRun+"="+runID, "--label", sandbox.LabelGeneration+"=1", netName); err != nil {
		t.Fatal(err)
	}
	defer e.Docker.CleanupRun(context.Background(), runID, 1, "")
	out, err := e.Docker.Run(ctx, nil, "run", "--rm", "--network", netName, "--label", sandbox.LabelRun+"="+runID, "--label", sandbox.LabelGeneration+"=1",
		"--entrypoint", "wget", "tm-runner", "-T", "3", "-q", "-O-", "http://1.1.1.1/")
	if err == nil {
		t.Fatalf("egress from an --internal network succeeded: %s", out)
	}
}

// S06: cleanup targets an exact run ID + generation. A stale worker cleaning generation 1 must
// not remove generation 2 of the same run, nor another run.
func TestCleanupTargetsExactGeneration(t *testing.T) {
	e, _, _, _ := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runID, otherRun := newRunID(t), newRunID(t)
	mk := func(run string, gen int) string {
		name := fmt.Sprintf("tm-net-%s-g%d", run, gen)
		if _, err := e.Docker.Run(ctx, nil, "network", "create", "--internal",
			"--label", sandbox.LabelRun+"="+run, "--label", fmt.Sprintf("%s=%d", sandbox.LabelGeneration, gen), name); err != nil {
			t.Fatal(err)
		}
		return name
	}
	g1, g2, other := mk(runID, 1), mk(runID, 2), mk(otherRun, 1)
	defer e.Docker.CleanupRun(context.Background(), runID, 2, "")
	defer e.Docker.CleanupRun(context.Background(), otherRun, 1, "")

	if err := e.Docker.CleanupRun(ctx, runID, 1, ""); err != nil {
		t.Fatal(err)
	}
	if e.Docker.Exists(ctx, "network", g1) {
		t.Error("generation 1 survived its own cleanup")
	}
	if !e.Docker.Exists(ctx, "network", g2) {
		t.Error("cleanup of generation 1 removed generation 2")
	}
	if !e.Docker.Exists(ctx, "network", other) {
		t.Error("cleanup removed another run's network")
	}
}

// S02: the running app container carries every hardening flag (read back from the host).
func TestAppContainerIsHardened(t *testing.T) {
	e, reg, shas, _ := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	img, err := e.Docker.EnsureImage(ctx, sandbox.BuildSpec{
		RepoDir: e.RepoRoot + "/" + reg.Repository.LocalPath, CommitSHA: shas["c1"],
		Recipe: sandbox.Recipe{BuilderImage: reg.Build.BuilderImage, RuntimeImage: e.RuntimeImg, Flags: reg.Build.Flags, MainPackage: reg.Build.MainPackage, Env: reg.Build.Env},
	})
	if err != nil {
		t.Fatal(err)
	}
	runID := newRunID(t)
	clone, err := e.Cloner.New(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Cloner.Drop(context.Background(), clone)
	sb, err := e.Docker.Start(ctx, sandbox.RunSpec{
		RunID: runID, Generation: 1, AppImage: img.Tag, RunnerImage: e.RunnerImage, DBContainer: e.DBContainer,
		Clone: clone, DBEnvVar: reg.Database.AppEnvVar, AppPort: reg.Runtime.Port, ReadinessPath: reg.Runtime.ReadinessPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sb.Cleanup(context.Background())

	out, err := e.Docker.Run(ctx, nil, "inspect", "--format",
		"{{.HostConfig.LogConfig.Config}}|{{.HostConfig.ReadonlyRootfs}}|{{.HostConfig.Memory}}|{{.HostConfig.MemorySwap}}|{{.HostConfig.PidsLimit}}|{{.HostConfig.CapDrop}}|{{.HostConfig.SecurityOpt}}|{{.Config.User}}|{{.HostConfig.Privileged}}", sb.App)
	if err != nil {
		t.Fatal(err)
	}
	want := "map[max-file:1 max-size:1m]|true|536870912|536870912|128|[ALL]|[no-new-privileges]|65534:65534|false"
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("app container flags\n got  %s\n want %s", got, want)
	}
	internal, err := e.Docker.Run(ctx, nil, "network", "inspect", "--format", "{{.Internal}}", sb.Network)
	if err != nil || strings.TrimSpace(string(internal)) != "true" {
		t.Fatalf("run network must be --internal: %q %v", internal, err)
	}
}

// S06 reaper: orphans of inactive generations are removed; active ones are left alone.
func TestReaperRemovesOnlyInactive(t *testing.T) {
	e, _, _, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	owner, other := "test-"+newRunID(t), "other-"+newRunID(t)
	dead, live, foreign := newRunID(t), newRunID(t), newRunID(t)
	clone := func(o, run string) string {
		return "run_" + sandbox.OwnerTag(o) + "_" + run + "_g1"
	}
	for _, r := range []struct{ owner, run string }{{owner, dead}, {owner, live}, {other, foreign}} {
		if _, err := e.Docker.Run(ctx, nil, "network", "create", "--internal",
			"--label", sandbox.LabelRun+"="+r.run, "--label", sandbox.LabelGeneration+"=1",
			"--label", sandbox.LabelOwner+"="+r.owner, "tm-net-"+r.run+"-g1"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Cloner.New(ctx, sandbox.OwnerTag(r.owner)+"_"+r.run+"_g1"); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []struct{ owner, run string }{{owner, live}, {other, foreign}} {
		defer e.Docker.CleanupRun(context.Background(), r.run, 1, "")
		defer e.Cloner.Drop(context.Background(), sandbox.Clone{Database: clone(r.owner, r.run), Role: clone(r.owner, r.run)})
	}

	// Our owner's reaper judges only our runs. The foreign run is inactive too, but it belongs
	// to another instance and must survive (ERR-028).
	rep, err := e.Docker.Reap(ctx, e.Cloner, e.DBContainer, owner, func(r sandbox.RunRef) bool { return r.RunID == live })
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Runs) != 1 || rep.Runs[0].RunID != dead || len(rep.Databases) != 1 || rep.Databases[0] != clone(owner, dead) {
		t.Fatalf("report %+v", rep)
	}
	if e.Docker.Exists(ctx, "network", "tm-net-"+dead+"-g1") || !e.Docker.Exists(ctx, "network", "tm-net-"+live+"-g1") ||
		!e.Docker.Exists(ctx, "network", "tm-net-"+foreign+"-g1") {
		t.Fatal("reaper touched the wrong network")
	}
	for _, name := range []string{clone(owner, live), clone(other, foreign)} {
		var n int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM pg_database WHERE datname = $1", name).Scan(&n); err != nil || n != 1 {
			t.Fatalf("%s must survive: n=%d err=%v", name, n, err)
		}
	}
	if _, err := e.Docker.Reap(ctx, e.Cloner, e.DBContainer, "", func(sandbox.RunRef) bool { return false }); err == nil {
		t.Fatal("a reaper without an owner must refuse to run")
	}
}

// X04 S10 (design §33.19): a worker dies while it restores a run's database. Whatever the restore
// left behind (a role whose database was never created, or a whole unused clone) is removed by
// the reaper once that generation is inactive, and the retry's next generation restores cleanly.
func TestAWorkerCrashDuringRestoreIsCleanedUpAndTheRetryRestores(t *testing.T) {
	e, _, _, pool := g2Engine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	owner := "test-" + newRunID(t)
	tag := sandbox.OwnerTag(owner)
	roleOnly, wholeClone := newRunID(t), newRunID(t)
	name := func(run string, gen int) string { return fmt.Sprintf("run_%s_%s_g%d", tag, run, gen) }

	// Crash after CREATE ROLE, before CREATE DATABASE.
	if _, err := pool.Exec(ctx, fmt.Sprintf(`CREATE ROLE %q LOGIN IN ROLE app`, name(roleOnly, 1))); err != nil {
		t.Fatal(err)
	}
	// Crash after the clone was made, before it was used or dropped.
	if _, err := e.Cloner.New(ctx, tag+"_"+wholeClone+"_g1"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, n := range []string{name(roleOnly, 1), name(wholeClone, 1), name(roleOnly, 2)} {
			_ = e.Cloner.Drop(context.Background(), sandbox.Clone{Database: n, Role: n})
		}
	}()

	if _, err := e.Docker.Reap(ctx, e.Cloner, e.DBContainer, owner, func(sandbox.RunRef) bool { return false }); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{name(roleOnly, 1), name(wholeClone, 1)} {
		var dbs, roles int
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM pg_database WHERE datname = $1), (SELECT count(*) FROM pg_roles WHERE rolname = $1)`, n).Scan(&dbs, &roles); err != nil {
			t.Fatal(err)
		}
		if dbs != 0 || roles != 0 {
			t.Errorf("%s after the reaper: %d databases, %d roles; a crashed restore must leave nothing", n, dbs, roles)
		}
	}
	retry, err := e.Cloner.New(ctx, tag+"_"+roleOnly+"_g2")
	if err != nil {
		t.Fatalf("the retry's restore failed: %v", err)
	}
	if retry.Database != name(roleOnly, 2) {
		t.Errorf("retry clone = %s", retry.Database)
	}
}
