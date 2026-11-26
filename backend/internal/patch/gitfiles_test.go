package patch

import (
	"bytes"
	"context"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// gitIn runs git in dir with a fixed identity and dates and returns trimmed stdout. No network.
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

// gitRepo commits the files of baseFiles() with plumbing, so a symlink and a submodule entry
// exist without any OS symlink permission (Windows).
func gitRepo(t *testing.T) (dir, sha string) {
	t.Helper()
	dir = t.TempDir()
	gitIn(t, dir, "", "init", "-q")
	for path, f := range baseFiles() {
		mode := f.Mode
		if mode == "" {
			mode = "100644"
		}
		if mode == "160000" {
			gitIn(t, dir, "", "update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("a", 40)+","+path)
			continue
		}
		blob := gitIn(t, dir, string(f.Content), "hash-object", "-w", "--stdin")
		gitIn(t, dir, "", "update-index", "--add", "--cacheinfo", mode+","+blob+","+path)
	}
	tree := gitIn(t, dir, "", "write-tree")
	sha = gitIn(t, dir, "", "commit-tree", tree, "-m", "base")
	return dir, sha
}

// 3.8: the base commit read from git, with repository.Tree refusing symlinks.
func TestGitFiles_TheBaseCommitFromARealRepository(t *testing.T) {
	dir, sha := gitRepo(t)
	ctx := context.Background()
	files, err := FromRepository(ctx, dir, sha)
	if err != nil {
		t.Fatalf("FromRepository: %v", err)
	}
	if mode, ok := files.Stat("payment/installment.go"); !ok || mode != "100644" {
		t.Errorf("Stat(installment.go) = %q, %v", mode, ok)
	}
	if mode, ok := files.Stat("payment/link.go"); !ok || mode != "120000" {
		t.Errorf("Stat(link.go) = %q, %v, want the symlink mode", mode, ok)
	}
	if _, ok := files.Stat("payment/nope.go"); ok {
		t.Error("Stat reports a file that is not in the commit")
	}
	got, err := files.Read(ctx, "payment/installment.go")
	if err != nil || string(got) != installmentGo {
		t.Errorf("Read = %q, %v", got, err)
	}
	if _, err := files.Read(ctx, "payment/nope.go"); err == nil {
		t.Error("reading a file that is not in the commit must fail")
	}
	if !slices.Contains(files.Paths(), "payment/installment.go") || !slices.Contains(files.Paths(), "vendor/modules.txt") {
		t.Errorf("Paths = %q", files.Paths())
	}
	if want := []string{"payment/installment.go", "payment/service.go", "refund/service.go"}; !slices.Equal(EditableFiles(files, demoPolicy), want) {
		t.Errorf("EditableFiles = %q, want %q", EditableFiles(files, demoPolicy), want)
	}

	t.Run("a good patch applies against the real commit", func(t *testing.T) {
		r, err := Apply(ctx, sha, demoPolicy, files, []Edit{goodEdit}, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantAccepted(t, r)
	})
	t.Run("a symlink is refused using the real git mode", func(t *testing.T) {
		r, err := Apply(ctx, sha, demoPolicy, files, []Edit{edit("payment/link.go", "go.mod", "x")}, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantRejected(t, r, "symlink")
	})
	t.Run("a submodule is refused", func(t *testing.T) {
		r, err := Apply(ctx, sha, demoPolicy, files, []Edit{edit("refund/vendored", "a", "b")}, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantRejected(t, r, "not a regular file")
	})
}

func TestGitFiles_RefusesAnythingButAFullSHA(t *testing.T) {
	dir, sha := gitRepo(t)
	if _, err := FromRepository(context.Background(), dir, sha); err != nil { // positive control
		t.Fatalf("a full SHA of an existing commit must be accepted: %v", err)
	}
	for _, rev := range []string{"HEAD", "main", "", "abc123", "--all"} {
		if _, err := FromRepository(context.Background(), dir, rev); err == nil {
			t.Errorf("FromRepository accepted the revision %q", rev)
		}
	}
	if _, err := FromRepository(context.Background(), dir, strings.Repeat("0", 40)); err == nil {
		t.Error("FromRepository accepted a commit that does not exist")
	}
}
