package patch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"sort"
	"strconv"
	"strings"
)

// goAnalysis is what the applier needs to know about one changed Go file.
type goAnalysis struct {
	codeChanged bool     // something other than comments or formatting changed
	newImports  []string // import paths the file did not import before
}

// printedCode is the file as the printer writes it with comments dropped and no position
// information, so two files with the same code and different comments, blank lines or layout
// print the same.
func printedCode(f *ast.File) (string, error) {
	var b bytes.Buffer
	if err := printer.Fprint(&b, token.NewFileSet(), f); err != nil {
		return "", err
	}
	return b.String(), nil
}

func importPaths(f *ast.File) map[string]bool {
	out := map[string]bool{}
	for _, s := range f.Imports {
		if p, err := strconv.Unquote(s.Path.Value); err == nil {
			out[p] = true
		}
	}
	return out
}

func analyze(name string, before, after []byte) (goAnalysis, error) {
	fset := token.NewFileSet()
	nf, err := parser.ParseFile(fset, name, after, 0)
	if err != nil {
		return goAnalysis{}, firstError(err)
	}
	a := goAnalysis{codeChanged: true}
	of, err := parser.ParseFile(token.NewFileSet(), name, before, 0)
	if err != nil {
		// The base does not parse, so there is nothing to compare with; every import is new.
		for ip := range importPaths(nf) {
			a.newImports = append(a.newImports, ip)
		}
		sort.Strings(a.newImports)
		return a, nil
	}
	pn, err1 := printedCode(nf)
	po, err2 := printedCode(of)
	a.codeChanged = err1 != nil || err2 != nil || pn != po
	old := importPaths(of)
	for ip := range importPaths(nf) {
		if !old[ip] {
			a.newImports = append(a.newImports, ip)
		}
	}
	sort.Strings(a.newImports)
	return a, nil
}

func firstError(err error) error {
	if list, ok := err.(interface{ Error() string }); ok {
		msg := list.Error()
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		return fmt.Errorf("%s", msg)
	}
	return err
}

// stdlibRoots are the top-level directories of the Go standard library. An import whose first
// element is not one of them, is not in the service's own module and is not listed in
// vendor/modules.txt is refused (R2.6).
var stdlibRoots = map[string]bool{
	"archive": true, "bufio": true, "bytes": true, "cmp": true, "compress": true, "container": true,
	"context": true, "crypto": true, "database": true, "debug": true, "embed": true, "encoding": true,
	"errors": true, "expvar": true, "flag": true, "fmt": true, "go": true, "hash": true, "html": true,
	"image": true, "index": true, "io": true, "iter": true, "log": true, "maps": true, "math": true,
	"mime": true, "net": true, "os": true, "path": true, "plugin": true, "reflect": true, "regexp": true,
	"runtime": true, "slices": true, "sort": true, "strconv": true, "strings": true, "structs": true,
	"sync": true, "syscall": true, "testing": true, "text": true, "time": true, "unicode": true,
	"unique": true, "unsafe": true, "weak": true,
}

// importChecker knows what a new import may be: the standard library, the service's own module,
// or a package listed in vendor/modules.txt at the base commit.
type importChecker struct {
	module   string
	vendored map[string]bool
}

func newImportChecker(ctx context.Context, files Files) (*importChecker, error) {
	c := &importChecker{vendored: map[string]bool{}}
	if _, ok := files.Stat("go.mod"); ok {
		b, err := files.Read(ctx, "go.mod")
		if err != nil {
			return nil, fmt.Errorf("patch: read go.mod: %w", err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
				c.module = strings.Trim(strings.TrimSpace(rest), `"`)
				break
			}
		}
	}
	if _, ok := files.Stat("vendor/modules.txt"); ok {
		b, err := files.Read(ctx, "vendor/modules.txt")
		if err != nil {
			return nil, fmt.Errorf("patch: read vendor/modules.txt: %w", err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") {
				c.vendored[line] = true
			}
		}
	}
	return c, nil
}

func (c *importChecker) problem(imp string) string {
	root, _, _ := strings.Cut(imp, "/")
	switch {
	case imp == "C":
		return "is cgo, which the trusted build does not allow"
	case c.module != "" && (imp == c.module || strings.HasPrefix(imp, c.module+"/")):
		return ""
	case stdlibRoots[root]:
		return ""
	case c.vendored[imp]:
		return ""
	}
	return "is not in vendor/modules.txt at the base commit"
}

// capturedLiterals collects the numbers and strings of the captured request body.
func capturedLiterals(body []byte) (nums, strs map[string]bool) {
	nums, strs = map[string]bool{}, map[string]bool{}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var doc any
	if len(body) == 0 || dec.Decode(&doc) != nil {
		return nums, strs
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case json.Number:
			nums[x.String()] = true
		case string:
			if x != "" {
				strs[x] = true
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(doc)
	return nums, strs
}

// literalWarnings finds comparisons on lines the patch added that use a literal of the captured
// request (G5: `if amount == 1000 && installments == 0`). A warning is information for the
// reviewer; it never changes the policy check (R2.9).
func literalWarnings(changed []string, orig, work map[string][]byte, captured []byte) []string {
	nums, strs := capturedLiterals(captured)
	if len(nums) == 0 && len(strs) == 0 {
		return nil
	}
	var out []string
	for _, f := range changed {
		if !strings.HasSuffix(f, ".go") {
			continue
		}
		added := addedLines(orig[f], work[f])
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, f, work[f], 0)
		if err != nil {
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			be, ok := n.(*ast.BinaryExpr)
			if !ok || !isComparison(be.Op) {
				return true
			}
			for _, side := range []ast.Expr{be.X, be.Y} {
				lit, text, ok := literalOf(side)
				if !ok {
					continue
				}
				line := fset.Position(lit.Pos()).Line
				if !added[line] {
					continue
				}
				if (lit.Kind == token.STRING && strs[text]) || (lit.Kind != token.STRING && nums[text]) {
					out = append(out, fmt.Sprintf("%s:%d: compares with %s, a literal of the captured request", f, line, lit.Value))
				}
			}
			return true
		})
	}
	sort.Strings(out)
	return slicesCompact(out)
}

func slicesCompact(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	out := s[:1]
	for _, v := range s[1:] {
		if v != out[len(out)-1] {
			out = append(out, v)
		}
	}
	return out
}

func isComparison(op token.Token) bool {
	switch op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return true
	}
	return false
}

// literalOf returns a basic literal operand and its comparable text: the unquoted string, or the
// decimal number (a leading minus sign included).
func literalOf(e ast.Expr) (*ast.BasicLit, string, bool) {
	neg := false
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.SUB {
		e, neg = u.X, true
	}
	lit, ok := e.(*ast.BasicLit)
	if !ok {
		return nil, "", false
	}
	switch lit.Kind {
	case token.STRING:
		s, err := strconv.Unquote(lit.Value)
		return lit, s, err == nil
	case token.INT:
		n, err := strconv.ParseInt(lit.Value, 0, 64)
		if err != nil {
			return lit, lit.Value, true
		}
		if neg {
			n = -n
		}
		return lit, strconv.FormatInt(n, 10), true
	case token.FLOAT:
		if neg {
			return lit, "-" + lit.Value, true
		}
		return lit, lit.Value, true
	}
	return nil, "", false
}

// addedLines returns the 1-based line numbers of after whose text does not appear in before
// (compared by trimmed text, as a multiset).
func addedLines(before, after []byte) map[int]bool {
	have := map[string]int{}
	for _, l := range strings.Split(string(before), "\n") {
		have[strings.TrimSpace(l)]++
	}
	out := map[int]bool{}
	for i, l := range strings.Split(string(after), "\n") {
		t := strings.TrimSpace(l)
		if have[t] > 0 {
			have[t]--
			continue
		}
		out[i+1] = true
	}
	return out
}
