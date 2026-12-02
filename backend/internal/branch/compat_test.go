package branch_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"timemachine/backend/internal/branch"
)

// gitRepo builds a temporary repository; each step writes its files and commits. It returns the
// directory and the commit ids in order.
func gitRepo(t *testing.T, steps ...map[string]string) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@x.test", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	var shas []string
	for i, files := range steps {
		for name, content := range files {
			p := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		run("add", "-A")
		run("commit", "-q", "-m", "step "+string(rune('0'+i)))
		shas = append(shas, run("rev-parse", "HEAD"))
	}
	return dir, shas
}

// A branch on another commit changes one factor only when the database shape is the same: the
// fixture of the failing commit must apply to it (§33.16).
func TestCompatibility(t *testing.T) {
	dir, c := gitRepo(t,
		map[string]string{"migrations/001.sql": "create table a(x int);", "main.go": "package main // v1"},
		map[string]string{"main.go": "package main // v2"},
		map[string]string{"migrations/002.sql": "alter table a add y int;"},
	)
	ctx := context.Background()
	cases := []struct {
		name, candidate string
		wantReason      string // substring; "" means compatible
	}{
		{"only code differs", c[1], ""},
		{"migrations differ", c[2], "migrations"},
		{"the commit is not in the repository", strings.Repeat("a", 40), "not in the repository"},
	}
	for _, tc := range cases {
		reason, err := branch.Compatibility(ctx, dir, "migrations", c[0], tc.candidate)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if (tc.wantReason == "") != (reason == "") || !strings.Contains(reason, tc.wantReason) {
			t.Errorf("%s: reason %q, want it to contain %q", tc.name, reason, tc.wantReason)
		}
	}
	// An unusable repository is an error to retry, never a verdict on the branch.
	if _, err := branch.Compatibility(ctx, filepath.Join(dir, "nowhere"), "migrations", c[0], c[1]); err == nil {
		t.Error("a missing repository was reported as a comparison")
	}
}
