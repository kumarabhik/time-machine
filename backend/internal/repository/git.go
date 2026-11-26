// Package repository reads allowlisted Git repositories with the git CLI (design doc §3.1 FR02,
// roadmap I07). Repositories are local and allowlisted in v1; arbitrary URLs are never fetched.
package repository

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/storage"
)

// Commit is one commit. Message is untrusted text (may contain prompt injection, §33.14).
type Commit struct {
	SHA         string
	ParentSHA   string // first parent; empty for the root commit
	Author      string
	CommittedAt time.Time
	Message     string
}

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ErrBadRevision means a SHA was not a full 40-character hex commit id.
var ErrBadRevision = errors.New("repository: revision must be a full 40-character SHA")

const (
	fieldSep  = "\x1f"
	recordSep = "\x1e"
)

func git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.quotepath=off"}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// Log returns all commits reachable from HEAD, oldest first.
func Log(ctx context.Context, dir string) ([]Commit, error) {
	out, err := git(ctx, dir, "log", "--reverse", "--format=%H"+fieldSep+"%P"+fieldSep+"%an"+fieldSep+"%cI"+fieldSep+"%B"+recordSep)
	if err != nil {
		return nil, err
	}
	var commits []Commit
	for _, rec := range strings.Split(string(out), recordSep) {
		rec = strings.TrimLeft(rec, "\n")
		if rec == "" {
			continue
		}
		f := strings.SplitN(rec, fieldSep, 5)
		if len(f) != 5 {
			return nil, fmt.Errorf("git log: malformed record %q", rec)
		}
		t, err := time.Parse(time.RFC3339, f[3])
		if err != nil {
			return nil, fmt.Errorf("git log: commit time %q: %w", f[3], err)
		}
		parent := ""
		if ps := strings.Fields(f[1]); len(ps) > 0 {
			parent = ps[0]
		}
		commits = append(commits, Commit{SHA: f[0], ParentSHA: parent, Author: f[2], CommittedAt: t.UTC(),
			Message: strings.TrimRight(f[4], "\n")})
	}
	return commits, nil
}

// Diff returns the unified diff a commit introduced (against its first parent).
func Diff(ctx context.Context, dir, sha string) (string, error) {
	if !shaRe.MatchString(sha) {
		return "", ErrBadRevision
	}
	out, err := git(ctx, dir, "show", "--format=", "--no-color", "--unified=3", sha)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// Message returns a commit's full message. It is untrusted data: it can carry prompt-injection
// text (design doc §33.14, demo case D08).
func Message(ctx context.Context, dir, sha string) (string, error) {
	if !shaRe.MatchString(sha) {
		return "", ErrBadRevision
	}
	out, err := git(ctx, dir, "log", "-1", "--format=%B", sha)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// ReadFile returns a file's content at a commit. path must be repo-relative and must not escape.
func ReadFile(ctx context.Context, dir, sha, path string) ([]byte, error) {
	if !shaRe.MatchString(sha) {
		return nil, ErrBadRevision
	}
	if path == "" || strings.HasPrefix(path, "/") || strings.Contains(path, "..") || strings.ContainsAny(path, "\\:") {
		return nil, fmt.Errorf("repository: unsafe path %q", path)
	}
	return git(ctx, dir, "show", sha+":"+path)
}

// Entry is one file of a commit's tree, as git records it.
type Entry struct {
	Path string // repo-relative, slash-separated, verbatim (never quoted)
	Mode string // git mode: 100644 file, 100755 executable, 120000 symlink, 160000 submodule
	Type string // blob, or commit for a submodule
	Size int64  // bytes; for a symlink, the length of its target; -1 for a submodule
}

// IsSymlink reports a symbolic link. The patch applier refuses those (design §32.5).
func (e Entry) IsSymlink() bool { return e.Mode == "120000" }

// IsRegular reports an ordinary file, executable or not.
func (e Entry) IsRegular() bool { return e.Mode == "100644" || e.Mode == "100755" }

// Tree lists every file of the commit with its mode and size, sorted by path (Kiro RQ-4).
// It reads git objects only, so a symlink is reported, never followed.
func Tree(ctx context.Context, dir, sha string) ([]Entry, error) {
	if !shaRe.MatchString(sha) {
		return nil, ErrBadRevision
	}
	// -z: NUL-terminated records with verbatim paths. Each is "<mode> <type> <object> <size>\t<path>".
	out, err := git(ctx, dir, "ls-tree", "-r", "-l", "-z", "--full-tree", sha)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, rec := range strings.Split(string(out), "\x00") {
		if rec == "" {
			continue
		}
		meta, path, ok := strings.Cut(rec, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 4 || path == "" {
			return nil, fmt.Errorf("repository: unexpected ls-tree record %q", rec)
		}
		size := int64(-1)
		if fields[3] != "-" {
			if _, err := fmt.Sscan(fields[3], &size); err != nil || size < 0 {
				return nil, fmt.Errorf("repository: bad size in ls-tree record %q", rec)
			}
		}
		entries = append(entries, Entry{Path: path, Mode: fields[0], Type: fields[1], Size: size})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, nil
}

// TreeDigest hashes every file under dir (repo-relative, e.g. "migrations") at a commit: one
// line "<blob sha> <path>" per file, sorted by git. Two commits with identical files under dir
// give the same digest; an absent dir gives the digest of the empty listing.
func TreeDigest(ctx context.Context, repoDir, sha, dir string) (string, error) {
	if !shaRe.MatchString(sha) {
		return "", ErrBadRevision
	}
	if dir == "" || strings.HasPrefix(dir, "/") || strings.Contains(dir, "..") || strings.ContainsAny(dir, "\\:") {
		return "", fmt.Errorf("repository: unsafe path %q", dir)
	}
	out, err := git(ctx, repoDir, "ls-tree", "-r", "--format=%(objectname) %(path)", sha, "--", strings.TrimSuffix(dir, "/")+"/")
	if err != nil {
		return "", err
	}
	return storage.Digest(out), nil
}

// Import upserts every commit of the repository and links deployments that were registered
// before their commit was known. Returns the number of newly inserted commits.
func Import(ctx context.Context, pool *pgxpool.Pool, repositoryID, dir string) (int, error) {
	commits, err := Log(ctx, dir)
	if err != nil {
		return 0, err
	}
	inserted := 0
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for _, c := range commits {
			var parent any
			if c.ParentSHA != "" {
				parent = c.ParentSHA
			}
			tag, err := tx.Exec(ctx, `INSERT INTO commits (id, repository_id, sha, parent_sha, author, message, committed_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (repository_id, sha) DO NOTHING`,
				storage.NewID("cmt"), repositoryID, c.SHA, parent, c.Author, c.Message, c.CommittedAt)
			if err != nil {
				return fmt.Errorf("insert commit %s: %w", c.SHA, err)
			}
			inserted += int(tag.RowsAffected())
		}
		_, err := tx.Exec(ctx, `UPDATE deployments d SET commit_id = c.id
			FROM commits c JOIN services s ON s.repository_id = c.repository_id
			WHERE d.commit_id IS NULL AND d.service_id = s.id AND c.sha = d.commit_sha AND c.repository_id = $1`,
			repositoryID)
		return err
	})
	return inserted, err
}
