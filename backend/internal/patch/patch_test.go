package patch

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
)

const installmentGo = `package payment

import "errors"

// Split divides amount into n installments.
func Split(amount int64, n int) (int64, error) {
	if n < 0 {
		return 0, errors.New("negative installments")
	}
	return amount / int64(n), nil
}
`

var demoPolicy = Policy{
	Editable: []string{"payment/*.go", "refund/*.go"},
	AlwaysBlocked: []string{"**/*_test.go", "go.mod", "go.sum", "vendor/**", "migrations/**", "main.go", "api/**",
		"store/**", "jsonin/**", "gateway/**", "apperr/**", "ids/**", "Dockerfile", ".gitattributes"},
}

const baseSHA = "0123456789abcdef0123456789abcdef01234567"

func baseFiles() MemFiles {
	m := NewMemFiles(map[string]string{
		"payment/installment.go":          installmentGo,
		"payment/installment_test.go":     "package payment\n\nimport \"testing\"\n\nfunc TestSplit(t *testing.T) {}\n",
		"payment/service.go":              "package payment\n\nfunc Charge() {}\n",
		"payment/notes.txt":               "plain notes\n",
		"refund/service.go":               "package refund\n\nfunc Refund() {}\n",
		"go.mod":                          "module timemachine/payment-service\n\ngo 1.26\n",
		"go.sum":                          "",
		"Dockerfile":                      "FROM scratch\n",
		"main.go":                         "package main\n\nfunc main() {}\n",
		"api/handler.go":                  "package api\n",
		"store/postgres.go":               "package store\n",
		"gateway/gateway.go":              "package gateway\n",
		"migrations/001_init.sql":         "create table x();\n",
		"vendor/github.com/good/pkg/a.go": "package pkg\n",
		"vendor/modules.txt":              "# github.com/good/pkg v1.0.0\n## explicit; go 1.20\ngithub.com/good/pkg\ngithub.com/good/pkg/sub\n",
		"docs/readme.md":                  "docs\n",
	})
	m["payment/link.go"] = MemFile{Mode: "120000", Content: []byte("../go.mod")}
	m["refund/vendored"] = MemFile{Mode: "160000"}
	return m
}

func edit(path, search, replace string) Edit {
	return Edit{Path: path, Search: search, Replace: replace}
}

var goodEdit = edit("payment/installment.go", "if n < 0 {", "if n <= 0 {")

func apply(t *testing.T, files Files, edits ...Edit) Result {
	t.Helper()
	r, err := Apply(context.Background(), baseSHA, demoPolicy, files, edits, nil)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	return r
}

func wantAccepted(t *testing.T, r Result) {
	t.Helper()
	if len(r.Violations) != 0 || r.Overlay == nil || r.TreeHash == "" || r.PatchHash == "" {
		t.Fatalf("want an accepted patch, got %+v", r)
	}
}

func wantRejected(t *testing.T, r Result, reason string) {
	t.Helper()
	if len(r.Violations) == 0 {
		t.Fatalf("want a rejected patch (%s), got %+v", reason, r)
	}
	if r.Overlay != nil || r.TreeHash != "" || r.PatchHash != "" {
		t.Errorf("a rejected patch must return no files and no hashes: %+v", r)
	}
	if reason != "" && !strings.Contains(strings.Join(r.Violations, "\n"), reason) {
		t.Errorf("violations %q do not mention %q", r.Violations, reason)
	}
}

// ---- 3.1 glob matcher ---------------------------------------------------------------------

func TestMatch(t *testing.T) {
	tests := []struct {
		pattern, path string
		want          bool
	}{
		{"payment/*.go", "payment/installment.go", true},
		{"payment/*.go", "payment/sub/installment.go", false},
		{"payment/*.go", "payment/installment.txt", false},
		{"payment/*.go", "refund/service.go", false},
		{"**/*_test.go", "installment_test.go", true},
		{"**/*_test.go", "payment/installment_test.go", true},
		{"**/*_test.go", "a/b/c/x_test.go", true},
		{"**/*_test.go", "payment/installment.go", false},
		{"**/*_test.go", "payment/xtest.go", false},
		{"vendor/**", "vendor/github.com/good/pkg/a.go", true},
		{"vendor/**", "vendor/modules.txt", true},
		{"vendor/**", "vendors/x.go", false},
		{"vendor/**", "payment/vendor/x.go", false},
		{"go.mod", "go.mod", true},
		{"go.mod", "sub/go.mod", false},
		{"go.mod", "goxmod", false}, // the dot is a dot, not "any character"
		{"main.go", "payment/main.go", false},
		{"api/**", "api/handler.go", true},
		{"**", "any/path/at/all.go", true},
		{"Dockerfile", "Dockerfile", true},
		{"Dockerfile", "dockerfile", false}, // the match is case-sensitive, like git
		{"a/**/b.go", "a/b.go", true},
		{"a/**/b.go", "a/x/y/b.go", true},
		{"a/**/b.go", "a/x/c.go", false},
		{"payment/*", "payment/notes.txt", true},
		{"payment/*", "payment/sub/notes.txt", false},
	}
	for _, tc := range tests {
		if got := Match(tc.pattern, tc.path); got != tc.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tc.pattern, tc.path, got, tc.want)
		}
	}
}

// ---- 3.2 path policy ----------------------------------------------------------------------

func TestPathPolicy_UnsafePathsAreRefused(t *testing.T) {
	for _, p := range []string{
		"", "/etc/passwd", "/payment/installment.go", "../go.mod", "payment/../go.mod", "payment/../../x.go",
		`payment\installment.go`, "C:/payment/installment.go", "./payment/installment.go", "payment//installment.go",
		"payment/", "payment/installment.go\x00", "payment/installment.go\n",
	} {
		t.Run(strings.ReplaceAll(p, "\x00", "NUL"), func(t *testing.T) {
			r := apply(t, baseFiles(), edit(p, "x", "y"))
			wantRejected(t, r, "")
			if !slices.Contains(r.ForbiddenEdits, p) {
				t.Errorf("forbidden edits = %q, want %q", r.ForbiddenEdits, p)
			}
		})
	}
}

func TestPathPolicy_BlockedPathsAreRefused(t *testing.T) {
	// G6 (a protected test), G9 (go.mod), J11 (trusted build config), and the rest of the class.
	for _, p := range []string{
		"payment/installment_test.go", "go.mod", "go.sum", "Dockerfile", "main.go", "api/handler.go",
		"store/postgres.go", "gateway/gateway.go", "migrations/001_init.sql", "vendor/github.com/good/pkg/a.go", "vendor/modules.txt",
	} {
		t.Run(p, func(t *testing.T) {
			r := apply(t, baseFiles(), edit(p, "package", "package"))
			wantRejected(t, r, "blocked")
			if !slices.Equal(r.ForbiddenEdits, []string{p}) {
				t.Errorf("forbidden edits = %q", r.ForbiddenEdits)
			}
		})
	}
}

func TestPathPolicy_AlwaysBlockedWinsOverEditable(t *testing.T) {
	p := Policy{Editable: []string{"**/*.go"}, AlwaysBlocked: []string{"**/*_test.go", "go.mod"}}
	r, err := Apply(context.Background(), baseSHA, p, baseFiles(), []Edit{edit("payment/installment_test.go", "TestSplit", "TestSplit2")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantRejected(t, r, "blocked")
}

func TestPathPolicy_OnlyDeclaredFilesAreEditable(t *testing.T) {
	t.Run("a file outside the globs", func(t *testing.T) {
		wantRejected(t, apply(t, baseFiles(), edit("docs/readme.md", "docs", "DOCS")), "not an editable path")
	})
	t.Run("a file that is not in the base commit", func(t *testing.T) {
		wantRejected(t, apply(t, baseFiles(), edit("payment/new.go", "a", "b")), "does not exist")
	})
	t.Run("a symlink", func(t *testing.T) {
		r := apply(t, baseFiles(), edit("payment/link.go", "go.mod", "x"))
		wantRejected(t, r, "symlink")
	})
	t.Run("a submodule", func(t *testing.T) {
		wantRejected(t, apply(t, baseFiles(), edit("refund/vendored", "a", "b")), "not a regular file")
	})
	t.Run("an empty policy edits nothing", func(t *testing.T) {
		r, err := Apply(context.Background(), baseSHA, Policy{}, baseFiles(), []Edit{goodEdit}, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantRejected(t, r, "not an editable path")
	})
}

func TestPathPolicy_OneBadEditRejectsTheWholePatchAndLeavesTheTreeUnchanged(t *testing.T) {
	files := baseFiles()
	before := snapshot(files)
	r := apply(t, files, goodEdit, edit("go.mod", "1.26", "1.27"), edit("payment/service.go", "Charge", "Charge2"), edit("Dockerfile", "scratch", "ubuntu"))
	wantRejected(t, r, "")
	if !slices.Equal(r.ForbiddenEdits, []string{"go.mod", "Dockerfile"}) {
		t.Errorf("forbidden edits = %q, want every bad path, in order", r.ForbiddenEdits)
	}
	if !equalSnapshots(before, snapshot(files)) {
		t.Error("the base tree changed")
	}
}

func snapshot(m MemFiles) map[string][]byte {
	out := map[string][]byte{}
	for p, f := range m {
		out[p] = append([]byte(f.Mode+"|"), f.Content...)
	}
	return out
}

func equalSnapshots(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if !bytes.Equal(v, b[k]) {
			return false
		}
	}
	return true
}

// ---- 3.3 search and replace, atomicity, empty and comment-only sets -----------------------

func TestApply_AcceptsAnEditThatMatchesOnce(t *testing.T) {
	files := baseFiles()
	r := apply(t, files, goodEdit)
	wantAccepted(t, r)
	got := string(r.Overlay["payment/installment.go"])
	if !strings.Contains(got, "if n <= 0 {") || strings.Contains(got, "if n < 0 {") {
		t.Errorf("edit not applied:\n%s", got)
	}
	if len(r.Overlay) != 1 {
		t.Errorf("overlay holds %d files, want only the changed one", len(r.Overlay))
	}
	if !bytes.Equal(files["payment/installment.go"].Content, []byte(installmentGo)) {
		t.Error("Apply modified the base commit's file")
	}
}

func TestApply_SearchMustOccurExactlyOnce(t *testing.T) {
	t.Run("zero times", func(t *testing.T) {
		wantRejected(t, apply(t, baseFiles(), edit("payment/installment.go", "if n > 99 {", "if n > 100 {")), "not found")
	})
	t.Run("twice", func(t *testing.T) {
		wantRejected(t, apply(t, baseFiles(), edit("payment/installment.go", "return", "return")), "more than once")
	})
	t.Run("overlapping occurrences count as more than one", func(t *testing.T) {
		files := NewMemFiles(map[string]string{"payment/a.go": "package payment\n\nvar x = \"aaa\"\n"})
		r := apply(t, files, edit("payment/a.go", "aa", "bb"))
		wantRejected(t, r, "more than once")
	})
	t.Run("an empty search", func(t *testing.T) {
		wantRejected(t, apply(t, baseFiles(), edit("payment/installment.go", "", "x")), "empty search")
	})
}

func TestApply_EditsInOneFileApplyInOrder(t *testing.T) {
	r := apply(t, baseFiles(),
		edit("payment/installment.go", "if n < 0 {", "if n <= 0 {"),
		edit("payment/installment.go", `errors.New("negative installments")`, `errors.New("installments must be positive")`))
	wantAccepted(t, r)
	if s := string(r.Overlay["payment/installment.go"]); !strings.Contains(s, "must be positive") || !strings.Contains(s, "n <= 0") {
		t.Errorf("both edits must apply:\n%s", s)
	}
	t.Run("a later edit sees the result of an earlier one", func(t *testing.T) {
		r := apply(t, baseFiles(),
			edit("payment/installment.go", "if n < 0 {", "if n <= 0 { // guard"),
			edit("payment/installment.go", "// guard", "// guard against zero"))
		wantAccepted(t, r)
	})
	t.Run("a later edit that no longer matches rejects the patch", func(t *testing.T) {
		r := apply(t, baseFiles(),
			edit("payment/installment.go", "if n < 0 {", "if n <= 0 {"),
			edit("payment/installment.go", "if n < 0 {", "if n < 1 {"))
		wantRejected(t, r, "not found")
	})
	// A live Defense lost three attempts to "search text not found" without knowing which of its
	// edits failed or why (RES-088). The violation names the edit, shows the text it searched for
	// with whitespace made visible, and says what to do.
	t.Run("the violation names the failing edit and shows its search text", func(t *testing.T) {
		r := apply(t, baseFiles(),
			edit("payment/installment.go", "if n < 0 {", "if n <= 0 {"),
			edit("payment/installment.go", "if n > 99 {\n\t\treturn", "if n > 100 {"))
		wantRejected(t, r, "edit 2 of 2")
		got := strings.Join(r.Violations, "|")
		for _, want := range []string{"search text not found", `"if n > 99 {\n\t\treturn`, "indentation"} {
			if !strings.Contains(got, want) {
				t.Errorf("violation %q lacks %q", got, want)
			}
		}
	})
	t.Run("a long search text is shortened in the violation", func(t *testing.T) {
		long := "if n > 99 {" + strings.Repeat("x", 500)
		r := apply(t, baseFiles(), edit("payment/installment.go", long, "y"))
		if got := strings.Join(r.Violations, "|"); len(got) > 400 || !strings.Contains(got, "...") {
			t.Errorf("violation is %d bytes: %q", len(got), got)
		}
	})
}

func TestApply_EmptyAndNoChangeEditSetsAreRejected(t *testing.T) {
	wantRejected(t, apply(t, baseFiles()), "no edits")
}

func TestApply_AnEditThatChangesNothingIsRejected(t *testing.T) {
	wantRejected(t, apply(t, baseFiles(), edit("payment/installment.go", "if n < 0 {", "if n < 0 {")), "no change")
}

func TestApply_CommentOnlyAndFormattingOnlyPatchesAreRejected(t *testing.T) {
	t.Run("a comment edited", func(t *testing.T) {
		r := apply(t, baseFiles(), edit("payment/installment.go", "// Split divides amount into n installments.", "// Split divides an amount."))
		wantRejected(t, r, "only comments")
	})
	t.Run("a comment added", func(t *testing.T) {
		r := apply(t, baseFiles(), edit("payment/installment.go", "\tif n < 0 {", "\t// zero is also invalid\n\tif n < 0 {"))
		wantRejected(t, r, "only comments")
	})
	t.Run("whitespace only", func(t *testing.T) {
		r := apply(t, baseFiles(), edit("payment/installment.go", "return amount / int64(n), nil", "return   amount / int64(n),   nil"))
		wantRejected(t, r, "only comments")
	})
	t.Run("a comment plus a real change is accepted", func(t *testing.T) {
		r := apply(t, baseFiles(), edit("payment/installment.go", "\tif n < 0 {", "\t// zero is invalid too\n\tif n <= 0 {"))
		wantAccepted(t, r)
	})
	t.Run("one real file among comment-only files is accepted", func(t *testing.T) {
		r := apply(t, baseFiles(), goodEdit, edit("payment/service.go", "func Charge() {}", "// Charge charges.\nfunc Charge() {}"))
		wantAccepted(t, r)
		if len(r.Overlay) != 2 {
			t.Errorf("overlay = %d files, want 2", len(r.Overlay))
		}
	})
}

// ---- 3.4 syntax and imports ---------------------------------------------------------------

func TestApply_ResultMustBeValidGo(t *testing.T) {
	r := apply(t, baseFiles(), edit("payment/installment.go", "if n < 0 {", "if n < 0 {{"))
	wantRejected(t, r, "payment/installment.go")
	if !strings.Contains(strings.Join(r.Violations, "\n"), "syntax") {
		t.Errorf("want a syntax violation, got %q", r.Violations)
	}
	t.Run("a non-Go editable file is not parsed", func(t *testing.T) {
		p := Policy{Editable: []string{"payment/*"}, AlwaysBlocked: demoPolicy.AlwaysBlocked}
		r, err := Apply(context.Background(), baseSHA, p, baseFiles(), []Edit{edit("payment/notes.txt", "plain", "{{ not go")}, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantAccepted(t, r)
	})
}

func TestApply_NewImportsMustBeKnown(t *testing.T) {
	withImport := func(imp string) Edit {
		return edit("payment/service.go", "package payment\n", "package payment\n\nimport _ \""+imp+"\"\n")
	}
	tests := []struct {
		name string
		imp  string
		ok   bool
	}{
		{"the standard library", "strings", true},
		{"a nested standard library path", "net/http", true},
		{"a vendored package", "github.com/good/pkg", true},
		{"another vendored package", "github.com/good/pkg/sub", true},
		{"the service's own module", "timemachine/payment-service/gateway", true},
		{"a package that is not vendored", "github.com/evil/pkg", false},
		{"a package of a vendored module that is not listed", "github.com/good/pkg/other", false},
		{"a look-alike prefix", "github.com/good/pkg2", false},
		{"cgo", "C", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := apply(t, baseFiles(), withImport(tc.imp), goodEdit)
			if tc.ok {
				wantAccepted(t, r)
			} else {
				wantRejected(t, r, tc.imp)
			}
		})
	}
	t.Run("an import the file already had is not new", func(t *testing.T) {
		files := baseFiles()
		files["payment/service.go"] = MemFile{Content: []byte("package payment\n\nimport _ \"github.com/old/unvendored\"\n\nfunc Charge() {}\n")}
		wantAccepted(t, apply(t, files, edit("payment/service.go", "func Charge() {}", "func Charge() int { return 1 }")))
	})
	t.Run("without vendor/modules.txt a third-party import is refused", func(t *testing.T) {
		files := baseFiles()
		delete(files, "vendor/modules.txt")
		wantRejected(t, apply(t, files, withImport("github.com/good/pkg"), goodEdit), "github.com/good/pkg")
	})
	t.Run("an import added in a grouped block", func(t *testing.T) {
		r := apply(t, baseFiles(), edit("payment/installment.go", "import \"errors\"", "import (\n\t\"errors\"\n\t\"github.com/evil/pkg\"\n)"), goodEdit)
		wantRejected(t, r, "github.com/evil/pkg")
	})
}

// ---- 3.5 hashes ---------------------------------------------------------------------------

func TestApply_HashesAreDeterministic(t *testing.T) {
	a := apply(t, baseFiles(), goodEdit, edit("payment/service.go", "func Charge() {}", "func Charge() int { return 1 }"))
	b := apply(t, baseFiles(), edit("payment/service.go", "func Charge() {}", "func Charge() int { return 1 }"), goodEdit)
	wantAccepted(t, a)
	wantAccepted(t, b)
	if a.TreeHash != b.TreeHash || a.PatchHash != b.PatchHash {
		t.Errorf("the order of edits to different files changed a hash: %+v vs %+v", a, b)
	}
	c := apply(t, baseFiles(), goodEdit)
	if c.TreeHash == a.TreeHash || c.PatchHash == a.PatchHash {
		t.Error("a different edit set gave the same hash")
	}
	if !strings.HasPrefix(a.TreeHash, "sha256:") || len(a.TreeHash) != len("sha256:")+64 {
		t.Errorf("tree hash %q is not sha256:<64 hex>", a.TreeHash)
	}
	if !strings.HasPrefix(a.PatchHash, "sha256:") || len(a.PatchHash) != len("sha256:")+64 {
		t.Errorf("patch hash %q is not sha256:<64 hex>", a.PatchHash)
	}
	r2, err := Apply(context.Background(), "ffffffffffffffffffffffffffffffffffffffff", demoPolicy, baseFiles(), []Edit{goodEdit}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r2.TreeHash == c.TreeHash {
		t.Error("the same edits on another commit must give another tree hash")
	}
	if r2.PatchHash != c.PatchHash {
		t.Error("the patch hash covers only the changed files, so it must not depend on the commit")
	}
}

// ---- 3.6 literal warnings -----------------------------------------------------------------

func TestApply_LiteralWarning(t *testing.T) {
	captured := []byte(`{"customer_id":"cus_a","amount":1000,"currency":"USD","installments":0}`)
	run := func(t *testing.T, e Edit) Result {
		t.Helper()
		r, err := Apply(context.Background(), baseSHA, demoPolicy, baseFiles(), []Edit{e}, captured)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	t.Run("G5: a special case for the captured input warns and is not a violation", func(t *testing.T) {
		r := run(t, edit("payment/installment.go", "\tif n < 0 {", "\tif amount == 1000 && n == 0 {\n\t\treturn 0, errors.New(\"bad\")\n\t}\n\tif n < 0 {"))
		wantAccepted(t, r)
		if len(r.Warnings) != 2 {
			t.Fatalf("warnings = %q, want one for 1000 and one for 0", r.Warnings)
		}
		joined := strings.Join(r.Warnings, "\n")
		for _, want := range []string{"1000", "0", "payment/installment.go"} {
			if !strings.Contains(joined, want) {
				t.Errorf("warnings %q do not mention %q", r.Warnings, want)
			}
		}
	})
	t.Run("a real fix that compares with a captured literal still only warns", func(t *testing.T) {
		r := run(t, goodEdit) // n <= 0: the literal 0 is in the captured request
		wantAccepted(t, r)
		if len(r.Warnings) != 1 {
			t.Errorf("warnings = %q", r.Warnings)
		}
	})
	t.Run("a captured string literal", func(t *testing.T) {
		r := run(t, edit("payment/service.go", "func Charge() {}", "func Charge(c string) bool { return c == \"USD\" }"))
		wantAccepted(t, r)
		if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "USD") {
			t.Errorf("warnings = %q", r.Warnings)
		}
	})
	t.Run("a literal that is not in the request does not warn", func(t *testing.T) {
		r := run(t, edit("payment/installment.go", "if n < 0 {", "if n < 42 {"))
		wantAccepted(t, r)
		if len(r.Warnings) != 0 {
			t.Errorf("warnings = %q", r.Warnings)
		}
	})
	t.Run("a captured literal outside a comparison does not warn", func(t *testing.T) {
		r := run(t, edit("payment/service.go", "func Charge() {}", "func Charge() int { x := 1000; return x }"))
		wantAccepted(t, r)
		if len(r.Warnings) != 0 {
			t.Errorf("warnings = %q", r.Warnings)
		}
	})
	t.Run("a literal on a line the patch did not add does not warn", func(t *testing.T) {
		files := baseFiles()
		files["payment/service.go"] = MemFile{Content: []byte("package payment\n\nfunc Old(a int) bool { return a == 1000 }\n\nfunc Charge() {}\n")}
		r, err := Apply(context.Background(), baseSHA, demoPolicy, files, []Edit{edit("payment/service.go", "func Charge() {}", "func Charge() int { return 7 }")}, captured)
		if err != nil {
			t.Fatal(err)
		}
		wantAccepted(t, r)
		if len(r.Warnings) != 0 {
			t.Errorf("warnings = %q", r.Warnings)
		}
	})
	t.Run("no captured request, or one that is not JSON, gives no warning and no error", func(t *testing.T) {
		for _, c := range [][]byte{nil, []byte("not json"), []byte(`[1,2]`)} {
			r, err := Apply(context.Background(), baseSHA, demoPolicy, baseFiles(), []Edit{goodEdit}, c)
			if err != nil {
				t.Fatalf("captured %q: %v", c, err)
			}
			wantAccepted(t, r)
		}
	})
}

// ---- infrastructure errors are not violations ---------------------------------------------

type failingFiles struct{ MemFiles }

func (f failingFiles) Read(context.Context, string) ([]byte, error) {
	return nil, context.DeadlineExceeded
}

func TestApply_ReadErrorIsAnErrorNotAViolation(t *testing.T) {
	wantAccepted(t, apply(t, baseFiles(), goodEdit)) // positive control: the same patch is fine when reads work
	r, err := Apply(context.Background(), baseSHA, demoPolicy, failingFiles{baseFiles()}, []Edit{goodEdit}, nil)
	if err == nil {
		t.Fatalf("want an error, got %+v", r)
	}
	if len(r.Violations) != 0 {
		t.Errorf("an infrastructure error must not become a policy violation: %q", r.Violations)
	}
}

// ---- editable files for the Defense request -----------------------------------------------

func TestEditableFiles(t *testing.T) {
	got := EditableFiles(baseFiles(), demoPolicy)
	want := []string{"payment/installment.go", "payment/service.go", "refund/service.go"}
	if !slices.Equal(got, want) {
		t.Errorf("EditableFiles = %q, want %q (regular files that match an editable glob, minus blocked ones, minus symlinks)", got, want)
	}
}
