package bisect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"timemachine/backend/internal/repository"
)

var (
	// ErrBadCommit means a commit was not a full 40-character lowercase SHA.
	ErrBadCommit = errors.New("bisect: a commit must be a full 40-character lowercase SHA")
	// ErrNotOnHistory means the good commit is not an older commit on the incident commit's
	// first-parent history within MaxRange commits.
	ErrNotOnHistory = errors.New("bisect: the good commit is not on the failing commit's first-parent history")
)

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Range returns the first-parent commits from good to bad, both included, oldest first. Merges are
// followed by their first parent only, so a side branch's commits are not in the range.
func Range(ctx context.Context, repoDir, good, bad string) ([]string, error) {
	if !shaRe.MatchString(good) || !shaRe.MatchString(bad) {
		return nil, ErrBadCommit
	}
	out, err := gitOutput(ctx, repoDir, "rev-list", "--first-parent", fmt.Sprintf("--max-count=%d", MaxRange), bad, "--")
	if err != nil {
		return nil, err
	}
	newestFirst := strings.Fields(string(out))
	i := slices.Index(newestFirst, good)
	if good == bad || i < 0 {
		return nil, fmt.Errorf("%w: %s is not one of the %d first-parent commits before %s (the range limit is %d commits)",
			ErrNotOnHistory, good[:12], MaxRange-1, bad[:12], MaxRange)
	}
	commits := newestFirst[:i+1]
	slices.Reverse(commits)
	return commits, nil
}

// SameMigrations reports whether two commits have identical files under dir. The fixture database
// is built for the incident's migrations, so a commit with other migrations cannot be compared on it.
func SameMigrations(ctx context.Context, repoDir, dir, a, b string) (bool, error) {
	da, err := repository.TreeDigest(ctx, repoDir, a, dir)
	if err != nil {
		return false, err
	}
	db, err := repository.TreeDigest(ctx, repoDir, b, dir)
	if err != nil {
		return false, err
	}
	return da == db, nil
}

func gitOutput(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.quotepath=off"}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
