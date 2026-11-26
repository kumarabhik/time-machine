package patch

import (
	"context"
	"errors"
)

// GitFiles is the base commit read from a git repository (stub, task 3.8).
type GitFiles struct{}

// FromRepository lists the commit's tree once (repository.Tree) and reads files lazily
// (repository.ReadFile).
func FromRepository(ctx context.Context, dir, sha string) (*GitFiles, error) {
	return nil, errors.New("patch: FromRepository not implemented")
}

// Stat implements Files.
func (g *GitFiles) Stat(path string) (string, bool) { return "", false }

// Read implements Files.
func (g *GitFiles) Read(ctx context.Context, path string) ([]byte, error) {
	return nil, errors.New("patch: not implemented")
}

// Paths implements Files.
func (g *GitFiles) Paths() []string { return nil }
