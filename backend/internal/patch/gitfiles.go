package patch

import (
	"context"
	"fmt"
	"sort"

	"timemachine/backend/internal/repository"
)

// GitFiles is the base commit read from a git repository.
type GitFiles struct {
	dir, sha string
	entries  map[string]repository.Entry
	paths    []string
}

// FromRepository lists the commit's tree once (repository.Tree, which refuses anything but a full
// SHA) and reads files lazily (repository.ReadFile). The git mode of every entry comes from the
// tree, so a symlink or a submodule is known before any edit is applied.
func FromRepository(ctx context.Context, dir, sha string) (*GitFiles, error) {
	entries, err := repository.Tree(ctx, dir, sha)
	if err != nil {
		return nil, fmt.Errorf("patch: list the base commit: %w", err)
	}
	g := &GitFiles{dir: dir, sha: sha, entries: make(map[string]repository.Entry, len(entries))}
	for _, e := range entries {
		g.entries[e.Path] = e
		g.paths = append(g.paths, e.Path)
	}
	sort.Strings(g.paths)
	return g, nil
}

// Stat implements Files.
func (g *GitFiles) Stat(path string) (string, bool) {
	e, ok := g.entries[path]
	return e.Mode, ok
}

// Read implements Files.
func (g *GitFiles) Read(ctx context.Context, path string) ([]byte, error) {
	if _, ok := g.entries[path]; !ok {
		return nil, fmt.Errorf("patch: %s is not in the base commit", path)
	}
	return repository.ReadFile(ctx, g.dir, g.sha, path)
}

// Paths implements Files.
func (g *GitFiles) Paths() []string { return append([]string(nil), g.paths...) }
