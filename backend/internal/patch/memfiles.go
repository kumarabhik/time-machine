package patch

import (
	"context"
	"fmt"
	"sort"
)

// MemFile is one file of an in-memory base commit.
type MemFile struct {
	Mode    string // git mode; empty means "100644"
	Content []byte
}

// MemFiles is an in-memory base commit, for tests of the applier and of the trial.
type MemFiles map[string]MemFile

// NewMemFiles builds regular files from path -> content.
func NewMemFiles(files map[string]string) MemFiles {
	m := MemFiles{}
	for p, c := range files {
		m[p] = MemFile{Content: []byte(c)}
	}
	return m
}

// Stat implements Files.
func (m MemFiles) Stat(path string) (string, bool) {
	f, ok := m[path]
	if !ok {
		return "", false
	}
	if f.Mode == "" {
		return "100644", true
	}
	return f.Mode, true
}

// Read implements Files.
func (m MemFiles) Read(_ context.Context, path string) ([]byte, error) {
	f, ok := m[path]
	if !ok {
		return nil, fmt.Errorf("patch: %s is not in the base commit", path)
	}
	return append([]byte(nil), f.Content...), nil
}

// Paths implements Files.
func (m MemFiles) Paths() []string {
	out := make([]string, 0, len(m))
	for p := range m {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
