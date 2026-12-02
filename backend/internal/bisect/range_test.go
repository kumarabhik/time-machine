package bisect

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// history is a throwaway Git repository for tests. Dates are fixed, so SHAs are stable.
type history struct {
	t   *testing.T
	dir string
	n   int
}

func newHistory(t *testing.T) *history {
	t.Helper()
	return newHistoryAt(t, t.TempDir())
}

// newHistoryAt makes the repository in dir (created if missing).
func newHistoryAt(t *testing.T, dir string) *history {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h := &history{t: t, dir: dir}
	h.git("init", "--quiet", "--initial-branch=main")
	h.git("config", "user.email", "t@example.test")
	h.git("config", "user.name", "t")
	h.git("config", "commit.gpgsign", "false")
	return h
}

func (h *history) git(args ...string) string {
	h.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", h.dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE=2026-12-01T10:00:00Z", "GIT_COMMITTER_DATE=2026-12-01T10:00:00Z")
	out, err := cmd.CombinedOutput()
	if err != nil {
		h.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes files (path -> content) and commits them; it returns the SHA.
func (h *history) commit(files map[string]string) string {
	h.t.Helper()
	h.n++
	for p, c := range files {
		full := filepath.Join(h.dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			h.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			h.t.Fatal(err)
		}
	}
	h.git("add", "-A")
	h.git("commit", "--quiet", "--allow-empty", "-m", "c"+strings.Repeat("i", h.n))
	return h.git("rev-parse", "HEAD")
}

// linear makes n commits; file app.go holds the commit number, migrations/001.sql stays the same.
func (h *history) linear(n int) []string {
	h.t.Helper()
	var shas []string
	for i := 0; i < n; i++ {
		files := map[string]string{"app.go": strings.Repeat("x", i+1)}
		if i == 0 {
			files["migrations/001.sql"] = "CREATE TABLE t (id int);"
		}
		shas = append(shas, h.commit(files))
	}
	return shas
}

func TestRangeIsTheFirstParentHistoryOldestFirst(t *testing.T) {
	h := newHistory(t)
	c := h.linear(5)
	got, err := Range(context.Background(), h.dir, c[1], c[4])
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, c[1:]) {
		t.Fatalf("got %v, want %v", got, c[1:])
	}
	got, err = Range(context.Background(), h.dir, c[3], c[4])
	if err != nil || !slices.Equal(got, c[3:]) {
		t.Fatalf("adjacent: %v %v", got, err)
	}
}

// A merge brings in a side branch: only the first-parent line is in the range, so the side
// branch's commits are not tested one by one (an assumption the result states).
func TestRangeFollowsTheFirstParentThroughAMerge(t *testing.T) {
	h := newHistory(t)
	c := h.linear(2)
	h.git("checkout", "--quiet", "-b", "side")
	side := h.commit(map[string]string{"side.go": "s"})
	h.git("checkout", "--quiet", "main")
	m1 := h.commit(map[string]string{"app.go": "m1"})
	h.git("merge", "--quiet", "--no-ff", "--no-edit", "side")
	merge := h.git("rev-parse", "HEAD")
	got, err := Range(context.Background(), h.dir, c[0], merge)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{c[0], c[1], m1, merge}
	if !slices.Equal(got, want) || slices.Contains(got, side) {
		t.Fatalf("got %v, want %v (side %s excluded)", got, want, side)
	}
	// The side commit is an ancestor, but not on the first-parent line: refused.
	if _, err := Range(context.Background(), h.dir, side, merge); !errors.Is(err, ErrNotOnHistory) {
		t.Fatalf("side commit: %v", err)
	}
}

func TestRangeRefusals(t *testing.T) {
	h := newHistory(t)
	c := h.linear(3)
	ctx := context.Background()
	for _, tc := range []struct {
		name      string
		good, bad string
		want      error
	}{
		{"the same commit", c[2], c[2], ErrNotOnHistory},
		{"newer than the incident", c[2], c[1], ErrNotOnHistory},
		{"unknown commit", strings.Repeat("a", 40), c[2], ErrNotOnHistory},
		{"short SHA", c[0][:12], c[2], ErrBadCommit},
		{"uppercase SHA", strings.ToUpper(c[0]), c[2], ErrBadCommit},
		{"an option, not a SHA", "--all", c[2], ErrBadCommit},
		{"bad incident SHA", c[0], "HEAD", ErrBadCommit},
	} {
		if _, err := Range(ctx, h.dir, tc.good, tc.bad); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
}

// The largest range is accepted; one commit more is refused, with the limit in the message.
func TestRangeLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("makes 258 commits")
	}
	h := newHistory(t)
	c := h.linear(MaxRange + 1)
	got, err := Range(context.Background(), h.dir, c[1], c[MaxRange])
	if err != nil || len(got) != MaxRange {
		t.Fatalf("%d commits: %v", len(got), err)
	}
	_, err = Range(context.Background(), h.dir, c[0], c[MaxRange])
	if !errors.Is(err, ErrNotOnHistory) || !strings.Contains(err.Error(), "256") {
		t.Fatalf("one over: %v", err)
	}
}

func TestMigrationsDigestTellsChangedMigrations(t *testing.T) {
	h := newHistory(t)
	c := h.linear(2)
	changed := h.commit(map[string]string{"migrations/002.sql": "ALTER TABLE t ADD c int;"})
	ctx := context.Background()
	same, err := SameMigrations(ctx, h.dir, "migrations", c[0], c[1])
	if err != nil || !same {
		t.Fatalf("unchanged: %v %v", same, err)
	}
	same, err = SameMigrations(ctx, h.dir, "migrations", c[1], changed)
	if err != nil || same {
		t.Fatalf("changed: %v %v", same, err)
	}
}
