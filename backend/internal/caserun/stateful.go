package caserun

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"sort"
	"strings"
)

// Stateful reports whether a candidate patch may keep state in the app's memory between cases
// (design §35.2 rule 4, DEC-038): it adds or changes a package-level variable, adds an init()
// function, a go statement or a use of package sync. Such a candidate runs restart per case,
// which is slower and never less isolated. base holds each patched file's content at the base
// commit (absent for a new file). A file that does not parse counts as stateful (fail safe).
// The reason names the first finding, for the report.
func Stateful(base, patched map[string][]byte) (bool, string) {
	paths := make([]string, 0, len(patched))
	for p := range patched {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if !strings.HasSuffix(p, ".go") {
			continue
		}
		after, err := facts(patched[p])
		if err != nil {
			return true, fmt.Sprintf("%s does not parse", p)
		}
		before := stateFacts{vars: map[string]string{}}
		if b, ok := base[p]; ok {
			if before, err = facts(b); err != nil {
				return true, fmt.Sprintf("%s does not parse at the base commit", p)
			}
		}
		names := make([]string, 0, len(after.vars))
		for n := range after.vars {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			old, had := before.vars[n]
			switch {
			case !had:
				return true, fmt.Sprintf("%s adds the package-level variable %s", p, n)
			case old != after.vars[n]:
				return true, fmt.Sprintf("%s changes the package-level variable %s", p, n)
			}
		}
		switch {
		case after.inits > before.inits:
			return true, fmt.Sprintf("%s adds an init function", p)
		case after.goStmts > before.goStmts:
			return true, fmt.Sprintf("%s adds a go statement", p)
		case after.syncUses > before.syncUses:
			return true, fmt.Sprintf("%s adds a use of package sync", p)
		}
	}
	return false, ""
}

type stateFacts struct {
	vars                     map[string]string // package-level variable name -> its printed spec
	inits, goStmts, syncUses int
}

func facts(src []byte) (stateFacts, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, parser.SkipObjectResolution)
	if err != nil {
		return stateFacts{}, err
	}
	out := stateFacts{vars: map[string]string{}}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.GenDecl:
			if d.Tok != token.VAR {
				continue
			}
			for _, s := range d.Specs {
				vs := s.(*ast.ValueSpec)
				var buf bytes.Buffer
				vs.Doc, vs.Comment = nil, nil
				if err := printer.Fprint(&buf, fset, vs); err != nil {
					return stateFacts{}, err
				}
				for _, n := range vs.Names {
					out.vars[n.Name] = buf.String()
				}
			}
		case *ast.FuncDecl:
			if d.Recv == nil && d.Name.Name == "init" {
				out.inits++
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GoStmt:
			out.goStmts++
		case *ast.SelectorExpr:
			if id, ok := n.X.(*ast.Ident); ok && id.Name == "sync" {
				out.syncUses++
			}
		}
		return true
	})
	return out, nil
}
