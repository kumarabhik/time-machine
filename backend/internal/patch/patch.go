// Package patch is the patch applier (design doc §32.5, §33.8, roadmap J01). It applies the
// Defense's search/replace edits to the files of a base commit in memory, checks every edit
// against the editable-path allowlist and the always-blocked list, and either returns the changed
// files (the shape sandbox.BuildSpec.Overlay takes) or rejects the whole patch. It never touches
// disk, the network or a clock.
//
// Task 3 of the patch-court-trial spec is written test first: this file is the stub the tests
// compile against, and fails them until the applier exists.
package patch

import (
	"context"
	"errors"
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
// repository.Tree and repository.ReadFile; tests use MemFiles.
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

// Match reports whether a glob matches a repo-relative, slash-separated path. "*" matches within
// one path segment, "**" matches across segments.
func Match(pattern, path string) bool { return true }

// EditableFiles lists the regular files of the base commit that the policy lets the Defense edit,
// sorted (DefenseRequest.editable_files).
func EditableFiles(files Files, p Policy) []string { return nil }

// Apply applies edits to the base commit's files. captured is the JSON body of the captured
// failing request, used only for the literal warning. An error means infrastructure (a file could
// not be read), never a policy violation.
func Apply(ctx context.Context, base string, p Policy, files Files, edits []Edit, captured []byte) (Result, error) {
	return Result{}, errors.New("patch: Apply not implemented")
}
