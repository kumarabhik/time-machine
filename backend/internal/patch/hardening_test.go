package patch

// Conditions the user set when confirming K-DEC-008: the standard-library list must contain what
// real fixes import, and a base file that does not parse must be handled fail-closed.

import (
	"context"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"testing"
)

func importEdit(imp string) Edit {
	return edit("payment/service.go", "package payment\n", "package payment\n\nimport _ \""+imp+"\"\n")
}

// What real Go fixes import. Each is a standard-library package that no vendor list names.
func TestStdlibList_ContainsWhatRealFixesImport(t *testing.T) {
	for _, imp := range []string{
		"errors", "fmt", "strconv", "math", "strings", "sort", "time", // the user's minimum
		"bytes", "context", "encoding/json", "io", "log", "math/big", "net/http", "net/url", "os", "regexp",
		"slices", "maps", "sync", "sync/atomic", "unicode", "unicode/utf8", "bufio", "database/sql", "crypto/sha256",
		"path/filepath", "text/template", "html", "math/rand", "cmp", "iter",
	} {
		t.Run(imp, func(t *testing.T) {
			r := apply(t, baseFiles(), importEdit(imp), goodEdit)
			wantAccepted(t, r)
		})
	}
}

// The list is checked against the toolchain that runs the tests: every top-level directory of
// `go list std` must be accepted, and nothing the toolchain does not have may be accepted. A
// missing entry would reject a correct fix; an invented entry would let a third-party import
// through as "standard library".
func TestStdlibList_MatchesTheInstalledGoToolchain(t *testing.T) {
	out, err := exec.CommandContext(context.Background(), "go", "list", "std").Output()
	if err != nil {
		t.Skipf("go list std is not available: %v", err) // reported as skipped, never as passed
	}
	real := map[string]bool{}
	for _, pkg := range strings.Fields(string(out)) {
		root, _, _ := strings.Cut(pkg, "/")
		if root == "vendor" || root == "internal" || root == "cmd" {
			continue // not importable by a service
		}
		real[root] = true
	}
	if len(real) < 30 {
		t.Fatalf("go list std gave only %d top-level directories: %v", len(real), real)
	}
	var missing, invented []string
	for root := range real {
		if !stdlibRoots[root] {
			missing = append(missing, root)
		}
	}
	for root := range stdlibRoots {
		if !real[root] {
			invented = append(invented, root)
		}
	}
	sort.Strings(missing)
	sort.Strings(invented)
	if len(missing) > 0 {
		t.Errorf("standard-library roots missing from the list (a correct fix importing them would be rejected): %v", missing)
	}
	if len(invented) > 0 {
		t.Errorf("roots in the list that this Go toolchain does not have (an import of them would pass as standard library): %v", invented)
	}
}

// ---- a base file that does not parse ------------------------------------------------------

const brokenBase = "package payment\n\nimport _ \"github.com/old/unvendored\"\n\nfunc Broken( {\n"

func brokenFiles() MemFiles {
	m := baseFiles()
	m["payment/broken.go"] = MemFile{Content: []byte(brokenBase)}
	return m
}

func TestApply_BaseFileThatDoesNotParse_FailClosed(t *testing.T) {
	t.Run("an edit that leaves it unparseable is rejected as a syntax error", func(t *testing.T) {
		r := apply(t, brokenFiles(), edit("payment/broken.go", "func Broken( {", "func Broken( {{"))
		wantRejected(t, r, "syntax")
	})
	t.Run("a comment-only edit is rejected, because the result still does not parse", func(t *testing.T) {
		r := apply(t, brokenFiles(), edit("payment/broken.go", "package payment\n", "// Package payment.\npackage payment\n"))
		wantRejected(t, r, "syntax")
	})
	t.Run("a fix that parses still faces every import of the file as new, so an unvendored one is rejected", func(t *testing.T) {
		r := apply(t, brokenFiles(), edit("payment/broken.go", "func Broken( {\n", "func Broken() {}\n"))
		wantRejected(t, r, "github.com/old/unvendored")
	})
	t.Run("a fix that parses and drops the unvendored import is accepted as a real change", func(t *testing.T) {
		r := apply(t, brokenFiles(),
			edit("payment/broken.go", "import _ \"github.com/old/unvendored\"\n\nfunc Broken( {\n", "import \"errors\"\n\nvar ErrBroken = errors.New(\"broken\")\n"))
		wantAccepted(t, r)
		if len(r.Overlay) != 1 {
			t.Errorf("overlay = %d files", len(r.Overlay))
		}
	})
	t.Run("the other files are not affected by one broken file", func(t *testing.T) {
		wantAccepted(t, apply(t, brokenFiles(), goodEdit))
	})
	t.Run("the base is never modified, whatever the outcome", func(t *testing.T) {
		files := brokenFiles()
		before := snapshot(files)
		apply(t, files, edit("payment/broken.go", "func Broken( {", "func Broken( {{"))
		apply(t, files, edit("payment/broken.go", "func Broken( {\n", "func Broken() {}\n"))
		if !equalSnapshots(before, snapshot(files)) {
			t.Error("the base tree changed")
		}
	})
}

func TestStdlibRootsHaveNoDuplicatesOrBlanks(t *testing.T) {
	roots := make([]string, 0, len(stdlibRoots))
	for r := range stdlibRoots {
		roots = append(roots, r)
	}
	slices.Sort(roots)
	for _, r := range roots {
		if r == "" || strings.Contains(r, "/") || strings.Contains(r, ".") {
			t.Errorf("bad root %q: a root is one path element without a dot", r)
		}
	}
}
