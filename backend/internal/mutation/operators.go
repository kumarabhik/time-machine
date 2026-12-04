// Package mutation measures how strong the Prosecutor's tests are (design A28.4, roadmap P2-09).
// It derives small, known faults ("mutants") from the proven patch's source with Go syntax-tree
// operators; the trial then runs the frozen visible cases against each mutant, and a mutant that no
// case fails "survived". The result is a report about the tests. It never feeds the Judge and never
// changes a verdict.
package mutation

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"sort"
	"strings"
)

// MaxMutants bounds one run: each mutant costs a build and every visible case three times.
const MaxMutants = 6

// Operator names (contract MutationOperator).
const (
	Arithmetic      = "ARITHMETIC"
	Boundary        = "BOUNDARY"
	Equality        = "EQUALITY"
	Logical         = "LOGICAL"
	NegateCondition = "NEGATE_CONDITION"
)

// Mutant is one fault. Content is the whole mutated file; only the span named by Original and
// Replacement differs from the proven patch's file.
type Mutant struct {
	ID          string // M1, M2, ... in selection order
	Path        string
	Line        int
	Operator    string
	Original    string
	Replacement string
	Content     []byte
}

// swaps maps a binary operator to the operator that replaces it and the family it belongs to.
var swaps = map[token.Token]struct {
	to     token.Token
	family string
}{
	token.ADD: {token.SUB, Arithmetic}, token.SUB: {token.ADD, Arithmetic},
	token.LSS: {token.LEQ, Boundary}, token.LEQ: {token.LSS, Boundary},
	token.GTR: {token.GEQ, Boundary}, token.GEQ: {token.GTR, Boundary},
	token.EQL: {token.NEQ, Equality}, token.NEQ: {token.EQL, Equality},
	token.LAND: {token.LOR, Logical}, token.LOR: {token.LAND, Logical},
}

type candidate struct {
	path   string
	offset int
	Mutant
}

// Generate derives mutants from the Go files (path -> content): comparison and arithmetic
// operators swapped, && and || exchanged, and every if condition negated, inside function bodies
// only. Test files, other languages and files that do not parse are ignored. When changed names
// files the proven patch edited and any of them has candidates, only those files are used. At
// most max mutants (never more than MaxMutants) are returned, spread evenly over the candidates in
// a fixed order, so the same input always gives the same mutants.
func Generate(files map[string][]byte, changed map[string]bool, max int) []Mutant {
	if max > MaxMutants {
		max = MaxMutants
	}
	if max <= 0 {
		return nil
	}
	pool := Candidates(files, changed)
	picked := pool
	if len(pool) > max {
		picked = make([]Mutant, 0, max)
		for i := 0; i < max; i++ {
			picked = append(picked, pool[i*len(pool)/max])
		}
	}
	out := make([]Mutant, 0, len(picked))
	for i, m := range picked {
		m.ID = fmt.Sprintf("M%d", i+1)
		out = append(out, m)
	}
	return out
}

// Candidates lists every mutant Generate chooses from, in file and source order, without IDs.
func Candidates(files map[string][]byte, changed map[string]bool) []Mutant {
	var all, inChanged []candidate
	for _, p := range sortedPaths(files) {
		cs := candidates(p, files[p])
		all = append(all, cs...)
		if changed[p] {
			inChanged = append(inChanged, cs...)
		}
	}
	pool := all
	if len(inChanged) > 0 {
		pool = inChanged
	}
	out := make([]Mutant, 0, len(pool))
	for _, c := range pool {
		out = append(out, c.Mutant)
	}
	return out
}
func sortedPaths(files map[string][]byte) []string {
	out := make([]string, 0, len(files))
	for p := range files {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func candidates(file string, src []byte) []candidate {
	if path.Ext(file) != ".go" || strings.HasSuffix(file, "_test.go") {
		return nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	var out []candidate
	add := func(pos token.Pos, op, orig, repl string, content []byte) {
		if _, err := parser.ParseFile(token.NewFileSet(), file, content, parser.SkipObjectResolution); err != nil {
			return
		}
		p := fset.Position(pos)
		out = append(out, candidate{path: file, offset: p.Offset, Mutant: Mutant{
			Path: file, Line: p.Line, Operator: op, Original: orig, Replacement: repl, Content: content}})
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BinaryExpr:
				s, ok := swaps[n.Op]
				if !ok || (n.Op == token.ADD && (isString(n.X) || isString(n.Y))) {
					return true
				}
				at := fset.Position(n.OpPos).Offset
				content := splice(src, at, at+len(n.Op.String()), s.to.String())
				add(n.OpPos, s.family, n.Op.String(), s.to.String(), content)
			case *ast.IfStmt:
				start, end := fset.Position(n.Cond.Pos()).Offset, fset.Position(n.Cond.End()).Offset
				cond := string(src[start:end])
				content := splice(src, start, end, "!("+cond+")")
				add(n.Cond.Pos(), NegateCondition, shorten(cond), "!("+shorten(cond)+")", content)
			}
			return true
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].offset < out[j].offset })
	return out
}

func isString(e ast.Expr) bool {
	l, ok := e.(*ast.BasicLit)
	return ok && l.Kind == token.STRING
}

func splice(src []byte, from, to int, with string) []byte {
	var b bytes.Buffer
	b.Grow(len(src) + len(with))
	b.Write(src[:from])
	b.WriteString(with)
	b.Write(src[to:])
	return b.Bytes()
}

func shorten(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 60 {
		return s[:57] + "..."
	}
	return s
}
