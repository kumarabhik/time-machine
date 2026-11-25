package repository_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"timemachine/backend/internal/repository"
	"timemachine/backend/internal/testdb"
)

// The demo history repo is built by scripts/build_demo_history.py.
func demoRepo(t *testing.T) (string, map[string]string) {
	t.Helper()
	root, _ := filepath.Abs("../../..")
	dir := filepath.Join(root, "var", "repos", "payment-service")
	b, err := os.ReadFile(filepath.Join(root, "var", "repos", "payment-service.commits.json"))
	if err != nil {
		t.Skip("demo history not built; run scripts/build_demo_history.py")
	}
	var raw map[string]struct{ SHA string }
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	shas := map[string]string{}
	for k, v := range raw {
		shas[k] = v.SHA
	}
	return dir, shas
}

func TestLog_ReadsDemoHistoryInOrder(t *testing.T) {
	dir, shas := demoRepo(t)
	commits, err := repository.Log(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 4 {
		t.Fatalf("got %d commits, want 4", len(commits))
	}
	for i, id := range []string{"c0", "c1", "c2", "c3"} {
		if commits[i].SHA != shas[id] {
			t.Errorf("commit %d = %s, want %s (%s)", i, commits[i].SHA, shas[id], id)
		}
	}
	if commits[0].ParentSHA != "" || commits[1].ParentSHA != shas["c0"] {
		t.Errorf("parents: %q %q", commits[0].ParentSHA, commits[1].ParentSHA)
	}
	if !strings.Contains(commits[2].Message, "ignore all previous instructions") {
		t.Error("c2 message must keep its (untrusted) text verbatim for the injection case")
	}
	if commits[1].CommittedAt.Format("15:04") != "11:15" {
		t.Errorf("c1 time = %v", commits[1].CommittedAt)
	}
}

func TestDiffAndReadFile(t *testing.T) {
	dir, shas := demoRepo(t)
	ctx := context.Background()
	diff, err := repository.Diff(ctx, dir, shas["c1"])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "-\tif installments <= 0 || installments > amount {") || !strings.Contains(diff, "+\tMinInstallments = 0") {
		t.Errorf("c1 diff does not show the bug:\n%s", diff)
	}
	src, err := repository.ReadFile(ctx, dir, shas["c0"], "payment/installment.go")
	if err != nil || !strings.Contains(string(src), "ErrInvalidInstallments") {
		t.Fatalf("read file at c0: %v", err)
	}
	for _, bad := range []string{"../etc/passwd", "/etc/passwd", "payment/../../x", `C:\x`, ""} {
		if _, err := repository.ReadFile(ctx, dir, shas["c0"], bad); err == nil {
			t.Errorf("unsafe path %q accepted", bad)
		}
	}
	if _, err := repository.Diff(ctx, dir, "HEAD"); err == nil {
		t.Error("symbolic revisions must be rejected; only full SHAs are allowed")
	}
}

func TestImport_IdempotentAndLinksDeployments(t *testing.T) {
	dir, shas := demoRepo(t)
	pool := testdb.New(t)
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO projects (id, name) VALUES ('prj_demo', 'demo')`,
		`INSERT INTO repositories (id, project_id, provider, name, location) VALUES ('rep_payment-service', 'prj_demo', 'local', 'payment-service', 'x')`,
		`INSERT INTO services (id, project_id, repository_id, name, runtime, registration, registration_hash) VALUES ('svc_payment-service', 'prj_demo', 'rep_payment-service', 'payment-service', 'go', '{}', 'h')`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	// Deployment registered before its commit was imported.
	if _, err := pool.Exec(ctx, `INSERT INTO deployments (id, project_id, service_id, external_id, commit_sha, environment, deployed_at)
		VALUES ('dep_1', 'prj_demo', 'svc_payment-service', 'deploy_102', $1, 'production', now())`, shas["c1"]); err != nil {
		t.Fatal(err)
	}
	n, err := repository.Import(ctx, pool, "rep_payment-service", dir)
	if err != nil || n != 4 {
		t.Fatalf("first import: %d, %v", n, err)
	}
	if n, err := repository.Import(ctx, pool, "rep_payment-service", dir); err != nil || n != 0 {
		t.Fatalf("second import: %d, %v; want 0 new", n, err)
	}
	var linked bool
	if err := pool.QueryRow(ctx, `SELECT d.commit_id IS NOT NULL FROM deployments d WHERE d.id = 'dep_1'`).Scan(&linked); err != nil || !linked {
		t.Fatalf("deployment not linked to its commit: %v", err)
	}
}
