package repository_test

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"testing"

	"timemachine/backend/internal/repository"
)

// gitIn runs git in dir with fixed identity and dates, and returns trimmed stdout.
func gitIn(t *testing.T, dir, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(cmd.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test",
		"GIT_AUTHOR_DATE=2026-11-26T00:00:00Z", "GIT_COMMITTER_DATE=2026-11-26T00:00:00Z")
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, errb.String())
	}
	return strings.TrimSpace(out.String())
}

// treeRepo builds a commit with a regular file, an executable, a symlink and a file whose name
// has a space and a non-ASCII letter. The index is written with plumbing, so no OS symlink
// permission is needed (Windows).
func treeRepo(t *testing.T) (dir, sha string) {
	t.Helper()
	dir = t.TempDir()
	gitIn(t, dir, "", "init", "-q")
	blob := func(content string) string { return gitIn(t, dir, content, "hash-object", "-w", "--stdin") }
	add := func(mode, content, path string) {
		gitIn(t, dir, "", "update-index", "--add", "--cacheinfo", mode+","+blob(content)+","+path)
	}
	add("100644", "package payment\n", "payment/installment.go")
	add("100755", "#!/bin/sh\necho hi\n", "scripts/run.sh")
	add("120000", "../contracts/business/payments-create.yaml", "payment/contract.yaml")
	add("100644", "x", "payment/notes é.txt")
	tree := gitIn(t, dir, "", "write-tree")
	sha = gitIn(t, dir, "", "commit-tree", tree, "-m", "tree fixture")
	return dir, sha
}

// RQ-4 (Kiro): the patch applier must refuse symlinks (§32.5) and list editable files with
// their mode and size; ReadFile returns content only.
func TestTreeListsModesAndSizes(t *testing.T) {
	dir, sha := treeRepo(t)
	entries, err := repository.Tree(context.Background(), dir, sha)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]repository.Entry{}
	for _, e := range entries {
		got[e.Path] = e
	}
	if len(got) != 4 {
		t.Fatalf("got %d entries, want 4: %+v", len(got), entries)
	}
	for path, want := range map[string]struct {
		mode    string
		size    int64
		symlink bool
		regular bool
	}{
		"payment/installment.go": {"100644", 16, false, true},
		"scripts/run.sh":         {"100755", 18, false, true},
		"payment/contract.yaml":  {"120000", 42, true, false},
		"payment/notes é.txt":    {"100644", 1, false, true},
	} {
		e, ok := got[path]
		if !ok {
			t.Errorf("%q missing (paths must be verbatim, not quoted)", path)
			continue
		}
		if e.Mode != want.mode || e.Size != want.size || e.Type != "blob" || e.IsSymlink() != want.symlink || e.IsRegular() != want.regular {
			t.Errorf("%q = %+v, want mode %s size %d symlink %v regular %v", path, e, want.mode, want.size, want.symlink, want.regular)
		}
	}
	for i := 1; i < len(entries); i++ {
		if entries[i-1].Path >= entries[i].Path {
			t.Fatalf("entries not sorted by path: %q before %q", entries[i-1].Path, entries[i].Path)
		}
	}
}

func TestTreeRefusesSymbolicRevisions(t *testing.T) {
	dir, _ := treeRepo(t)
	for _, rev := range []string{"HEAD", "main", "", "1234567"} {
		if _, err := repository.Tree(context.Background(), dir, rev); err == nil {
			t.Errorf("revision %q accepted; only full SHAs are allowed", rev)
		}
	}
}

// The demo repo at c0: sizes agree with ReadFile, and nothing in it is a symlink.
func TestTreeOfDemoCommit(t *testing.T) {
	dir, shas := demoRepo(t)
	ctx := context.Background()
	entries, err := repository.Tree(ctx, dir, shas["c0"])
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if e.IsSymlink() {
			t.Errorf("unexpected symlink %q in the demo repo", e.Path)
		}
		if e.Path == "payment/installment.go" {
			found = true
			src, err := repository.ReadFile(ctx, dir, shas["c0"], e.Path)
			if err != nil || int64(len(src)) != e.Size {
				t.Fatalf("size %d, ReadFile %d bytes (%v)", e.Size, len(src), err)
			}
		}
	}
	if !found {
		t.Fatal("payment/installment.go not listed at c0")
	}
}
