package ledger

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"testing"
)

func TestPDFStructure(t *testing.T) {
	var lines []string
	for i := range 130 {
		lines = append(lines, fmt.Sprintf("line %d (with parens) and \\ backslash and é", i))
	}
	b := PDF("Patch certificate", lines)
	if !bytes.HasPrefix(b, []byte("%PDF-1.4\n")) || !bytes.HasSuffix(b, []byte("%%EOF\n")) {
		t.Fatal("not a PDF envelope")
	}
	if got := bytes.Count(b, []byte("/Type /Page ")); got != 3 {
		t.Fatalf("pages = %d, want 3 for 132 lines", got)
	}
	// Every xref offset points at the start of its object.
	m := regexp.MustCompile(`(?s)xref\n0 (\d+)\n0000000000 65535 f \n(.*?)trailer`).FindSubmatch(b)
	if m == nil {
		t.Fatal("no xref")
	}
	for i, line := range bytes.Split(bytes.TrimSpace(m[2]), []byte("\n")) {
		off, _ := strconv.Atoi(string(line[:10]))
		want := fmt.Sprintf("%d 0 obj", i+1)
		if !bytes.HasPrefix(b[off:], []byte(want)) {
			t.Fatalf("xref entry %d points at %q", i+1, b[off:off+12])
		}
	}
	if !bytes.Contains(b, []byte(`line 0 \(with parens\) and \\ backslash and ?`)) {
		t.Fatal("text not escaped")
	}
}
