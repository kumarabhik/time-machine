// Package patch is the patch applier (design doc §32.5, §33.8, roadmap J01). It applies the
// Defense's search/replace edits to the files of a base commit in memory, checks every edit
// against the editable-path allowlist and the always-blocked list, and either returns the changed
// files (the shape sandbox.BuildSpec.Overlay takes) or rejects the whole patch. It never touches
// disk, the network or a clock.
package patch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"sort"
	"strings"

	"timemachine/backend/internal/sandbox"
)

// Edit is one search/replace edit (agent-io.schema.json#/$defs/Edit).
type Edit struct {
	Path    string `json:"path"`
	Search  string `json:"search"`
	Replace string `json:"replace"`
}

// Policy is the path policy of a service registration: the globs the Defense may edit, and the
// globs that stay denied even if an editable glob matches (always_blocked).
type Policy struct {
	Editable      []string
	AlwaysBlocked []string
}

// Files is the base commit as the applier sees it. In production it is built from
// repository.Tree and repository.ReadFile (FromRepository); tests use MemFiles.
type Files interface {
	// Stat returns the git mode of a file ("100644", "100755", "120000" symlink, "160000"
	// submodule) and whether the path exists in the base commit.
	Stat(path string) (mode string, ok bool)
	// Read returns the content of a file of the base commit.
	Read(ctx context.Context, path string) ([]byte, error)
	// Paths lists every file of the base commit.
	Paths() []string
}

// Result is the outcome of Apply. When Violations is not empty the patch is rejected as a whole:
// Overlay is nil, both hashes are empty and no sandbox may start.
type Result struct {
	Overlay        map[string][]byte // path -> new content, only the changed files
	TreeHash       string            // sha256 over the base commit and the sorted (path, sha256) pairs
	PatchHash      string            // "sha256:" + sandbox.PatchHash(Overlay)
	Violations     []string          // policy violations, one per problem: "<path>: <reason>"
	ForbiddenEdits []string          // paths of the edits that broke the path policy
	Warnings       []string          // literal warnings, never a verdict (R2.9)
}

func isRegular(mode string) bool { return mode == "100644" || mode == "100755" }

func (p Policy) blocked(file string) (string, bool) {
	for _, g := range p.AlwaysBlocked {
		if Match(g, file) {
			return g, true
		}
	}
	return "", false
}

func (p Policy) editable(file string) bool {
	for _, g := range p.Editable {
		if Match(g, file) {
			return true
		}
	}
	return false
}

// EditableFiles lists the regular files of the base commit that the policy lets the Defense edit,
// sorted (DefenseRequest.editable_files).
func EditableFiles(files Files, p Policy) []string {
	var out []string
	for _, f := range files.Paths() {
		mode, ok := files.Stat(f)
		if !ok || !isRegular(mode) {
			continue
		}
		if _, blocked := p.blocked(f); !blocked && p.editable(f) {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

// pathProblem returns why a path can never be edited, or "". The order is: unsafe shape, blocked,
// existence and file type, editable glob. A blocked path stays blocked even if an editable glob
// matches it.
func pathProblem(p Policy, files Files, file string) string {
	switch {
	case file == "":
		return "empty path"
	case strings.ContainsFunc(file, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return "control character in path"
	case strings.Contains(file, `\`):
		return "backslash in path"
	case strings.HasPrefix(file, "/"):
		return "absolute path"
	case strings.Contains(file, ":"):
		return "drive or scheme in path"
	}
	for _, seg := range strings.Split(file, "/") {
		if seg == ".." {
			return "path contains .."
		}
	}
	if path.Clean(file) != file {
		return "not a clean relative path"
	}
	if g, ok := p.blocked(file); ok {
		return fmt.Sprintf("blocked path (matches %s)", g)
	}
	mode, ok := files.Stat(file)
	switch {
	case !ok:
		return "does not exist in the base commit"
	case mode == "120000":
		return "is a symlink"
	case !isRegular(mode):
		return "is not a regular file"
	case !p.editable(file):
		return "not an editable path"
	}
	return ""
}

func reject(r *Result) Result {
	return Result{Violations: r.Violations, ForbiddenEdits: r.ForbiddenEdits}
}

// Apply applies edits to the base commit's files. captured is the JSON body of the captured
// failing request, used only for the literal warning. An error means infrastructure (a file could
// not be read), never a policy violation.
func Apply(ctx context.Context, base string, p Policy, files Files, edits []Edit, captured []byte) (Result, error) {
	var res Result
	violate := func(file, format string, args ...any) {
		res.Violations = append(res.Violations, file+": "+fmt.Sprintf(format, args...))
	}
	if len(edits) == 0 {
		res.Violations = []string{"patch: no edits"}
		return reject(&res), nil
	}

	// 1. the path policy, for every edit, before any content is looked at
	seen := map[string]bool{}
	for _, e := range edits {
		if why := pathProblem(p, files, e.Path); why != "" {
			violate(e.Path, "%s", why)
			if !seen[e.Path] {
				seen[e.Path] = true
				res.ForbiddenEdits = append(res.ForbiddenEdits, e.Path)
			}
		}
	}
	if len(res.Violations) > 0 {
		return reject(&res), nil
	}

	// 2. the edits, in order, on an in-memory copy; the base is never modified
	orig := map[string][]byte{}
	work := map[string][]byte{}
	for idx, e := range edits {
		if _, ok := orig[e.Path]; !ok {
			b, err := files.Read(ctx, e.Path)
			if err != nil {
				return Result{}, fmt.Errorf("patch: read %s: %w", e.Path, err)
			}
			orig[e.Path], work[e.Path] = b, b
		}
		cur := work[e.Path]
		if e.Search == "" {
			violate(e.Path, "empty search text")
			continue
		}
		i, n := indexOnce(cur, e.Search)
		switch {
		case n == 0:
			violate(e.Path, "edit %d of %d: search text not found (searched for %s). Copy a single line from the file exactly, including its indentation and tabs", idx+1, len(edits), shorten(e.Search))
		case n > 1:
			violate(e.Path, "edit %d of %d: search text occurs more than once (searched for %s). Search for a longer, unique piece", idx+1, len(edits), shorten(e.Search))
		default:
			var b bytes.Buffer
			b.Write(cur[:i])
			b.WriteString(e.Replace)
			b.Write(cur[i+len(e.Search):])
			work[e.Path] = b.Bytes()
		}
	}
	if len(res.Violations) > 0 {
		return reject(&res), nil
	}
	var changed []string
	for f, b := range work {
		if !bytes.Equal(b, orig[f]) {
			changed = append(changed, f)
		}
	}
	sort.Strings(changed)
	if len(changed) == 0 {
		res.Violations = []string{"patch: the edits make no change to any file"}
		return reject(&res), nil
	}

	// 3. Go files: syntax, new imports, and whether anything but comments changed
	imp, err := newImportChecker(ctx, files)
	if err != nil {
		return Result{}, err
	}
	codeChanged := false
	for _, f := range changed {
		if !strings.HasSuffix(f, ".go") {
			codeChanged = true
			continue
		}
		a, err := analyze(f, orig[f], work[f])
		if err != nil {
			violate(f, "syntax error: %v", err)
			continue
		}
		codeChanged = codeChanged || a.codeChanged
		for _, ip := range a.newImports {
			if why := imp.problem(ip); why != "" {
				violate(f, "import %q %s", ip, why)
			}
		}
	}
	if len(res.Violations) == 0 && !codeChanged {
		res.Violations = []string{"patch: only comments or formatting changed"}
	}
	if len(res.Violations) > 0 {
		return reject(&res), nil
	}

	// 4. the result
	res.Overlay = make(map[string][]byte, len(changed))
	for _, f := range changed {
		res.Overlay[f] = work[f]
	}
	res.TreeHash = treeHash(base, changed, work)
	res.PatchHash = "sha256:" + sandbox.PatchHash(res.Overlay)
	res.Warnings = literalWarnings(changed, orig, work, captured)
	return res, nil
}

// indexOnce returns the index of the only occurrence of sub, and how many there are (counting
// overlapping ones, so "aa" in "aaa" is two).
func indexOnce(b []byte, sub string) (first, count int) {
	first = -1
	for off := 0; off <= len(b)-len(sub); {
		i := bytes.Index(b[off:], []byte(sub))
		if i < 0 {
			break
		}
		if count == 0 {
			first = off + i
		}
		count++
		off += i + 1
	}
	return first, count
}

func treeHash(base string, changed []string, content map[string][]byte) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n", base)
	for _, f := range changed { // sorted by the caller
		sum := sha256.Sum256(content[f])
		fmt.Fprintf(h, "%s %s\n", f, hex.EncodeToString(sum[:]))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// shorten quotes a search text for a violation message with whitespace made visible (%q), cut to
// 80 bytes, so the Defense can see which edit failed and why without the file being echoed back.
func shorten(search string) string {
	const limit = 80
	if len(search) <= limit {
		return fmt.Sprintf("%q", search)
	}
	return fmt.Sprintf("%q", search[:limit]) + "..."
}
