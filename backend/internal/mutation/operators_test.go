package mutation_test

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"timemachine/backend/internal/mutation"
)

func src(body string) map[string][]byte {
	return map[string][]byte{"svc/handler.go": []byte("package svc\n\n" + body)}
}

func find(ms []mutation.Mutant, op, orig, repl string) *mutation.Mutant {
	for i := range ms {
		if ms[i].Operator == op && ms[i].Original == orig && ms[i].Replacement == repl {
			return &ms[i]
		}
	}
	return nil
}

func TestGenerate_EveryOperatorProducesAMutantThatParsesAndDiffersInOneSpot(t *testing.T) {
	code := `func Handle(n, m int, ok bool) int {
	if n <= 0 || m >= 5 {
		return -1
	}
	if n == m && ok {
		return n + m
	}
	if n != 3 {
		return n * 2
	}
	return n - 1 + m*2 + btoi(n < m, n > m)
}

func btoi(a, b bool) int { return 0 }
`
	got := mutation.Candidates(src(code), nil)
	want := []struct{ op, orig, repl string }{
		{"ARITHMETIC", "+", "-"}, {"ARITHMETIC", "-", "+"},
		{"BOUNDARY", "<=", "<"}, {"BOUNDARY", ">=", ">"}, {"BOUNDARY", "<", "<="}, {"BOUNDARY", ">", ">="},
		{"EQUALITY", "==", "!="}, {"EQUALITY", "!=", "=="},
		{"LOGICAL", "&&", "||"}, {"LOGICAL", "||", "&&"},
	}
	for _, w := range want {
		if find(got, w.op, w.orig, w.repl) == nil {
			t.Errorf("no %s mutant %s -> %s in %d mutants", w.op, w.orig, w.repl, len(got))
		}
	}
	var negations int
	for _, m := range got {
		if m.Operator == "NEGATE_CONDITION" {
			negations++
			if !strings.HasPrefix(m.Replacement, "!(") || !strings.HasSuffix(m.Replacement, ")") {
				t.Errorf("negation %q", m.Replacement)
			}
		}
		if _, err := parser.ParseFile(token.NewFileSet(), m.Path, m.Content, 0); err != nil {
			t.Errorf("%s %s -> %s does not parse: %v", m.ID, m.Original, m.Replacement, err)
		}
		if string(m.Content) == code || m.Line < 1 {
			t.Errorf("%s: content unchanged or line %d", m.ID, m.Line)
		}
	}
	if negations != 3 {
		t.Errorf("%d negations, want one per if statement (3)", negations)
	}
}

func TestGenerate_AMutantChangesOnlyItsOwnSpan(t *testing.T) {
	orig := "func f(n int) int {\n\treturn n + 1\n}\n"
	ms := mutation.Generate(src(orig), nil, 10)
	if len(ms) != 1 {
		t.Fatalf("%d mutants", len(ms))
	}
	m := ms[0]
	if want := "package svc\n\nfunc f(n int) int {\n\treturn n - 1\n}\n"; string(m.Content) != want {
		t.Errorf("content = %q", m.Content)
	}
	if m.Line != 4 || m.Path != "svc/handler.go" || m.ID != "M1" {
		t.Errorf("mutant = %+v", m)
	}
}

func TestGenerate_WhatIsNotMutated(t *testing.T) {
	cases := map[string]map[string][]byte{
		"a string concatenation with a literal": src("func f(s string) string { return \"a\" + s }\n"),
		"a package-level declaration":           src("var limit = 10 + 5\nconst c = 1 + 2\n"),
		"a test file":                           {"svc/handler_test.go": []byte("package svc\n\nfunc f(n int) int { return n + 1 }\n")},
		"a file that is not Go":                 {"svc/handler.py": []byte("def f(n): return n + 1\n")},
		"a file that does not parse":            {"svc/handler.go": []byte("package svc\n\nfunc f( {")},
	}
	for name, files := range cases {
		if ms := mutation.Generate(files, nil, 10); len(ms) != 0 {
			t.Errorf("%s: %d mutants, first %+v", name, len(ms), ms[0])
		}
	}
}

func TestGenerate_IsDeterministicAndBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("func f(n int) int {\n")
	for i := 0; i < 40; i++ {
		b.WriteString("\tn = n + 1\n")
	}
	b.WriteString("\treturn n\n}\n")
	files := src(b.String())

	a1, a2 := mutation.Generate(files, nil, 6), mutation.Generate(files, nil, 6)
	if len(a1) != 6 || len(a2) != 6 {
		t.Fatalf("%d and %d mutants, want 6", len(a1), len(a2))
	}
	lines := map[int]bool{}
	for i := range a1 {
		if a1[i].ID != a2[i].ID || a1[i].Line != a2[i].Line || string(a1[i].Content) != string(a2[i].Content) {
			t.Errorf("run to run difference at %d", i)
		}
		lines[a1[i].Line] = true
	}
	if len(lines) != 6 {
		t.Errorf("the 6 mutants are on %d distinct lines, want them spread over the file", len(lines))
	}
	if n := len(mutation.Generate(files, nil, 1000)); n != mutation.MaxMutants {
		t.Errorf("a request for 1000 gave %d, the cap is %d", n, mutation.MaxMutants)
	}
	for _, n := range []int{0, -1} {
		if ms := mutation.Generate(files, nil, n); len(ms) != 0 {
			t.Errorf("max %d gave %d mutants", n, len(ms))
		}
	}
}

func TestGenerate_FilesTheStoredPatchChangedComeFirst(t *testing.T) {
	files := map[string][]byte{
		"svc/a.go": []byte("package svc\n\nfunc a(n int) int { return n + 1 }\n"),
		"svc/b.go": []byte("package svc\n\nfunc b(n int) int { return n + 2 }\n"),
	}
	ms := mutation.Generate(files, map[string]bool{"svc/b.go": true}, 6)
	if len(ms) != 1 || ms[0].Path != "svc/b.go" {
		t.Fatalf("mutants %+v: only the changed file should be mutated when it has candidates", ms)
	}
	if ms := mutation.Generate(files, map[string]bool{"svc/none.go": true}, 6); len(ms) != 2 {
		t.Errorf("with no candidate in the changed files all files are used, got %d", len(ms))
	}
}
