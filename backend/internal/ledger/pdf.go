package ledger

import (
	"bytes"
	"fmt"
	"strings"
)

// PDF renders lines of text as a plain, paginated A4 PDF (Helvetica, standard library only).
// Characters outside printable ASCII become '?', so nothing can break the content stream.
func PDF(title string, lines []string) []byte {
	const perPage = 56
	all := append([]string{title, ""}, lines...)
	var pages [][]string
	for len(all) > 0 {
		n := min(perPage, len(all))
		pages = append(pages, all[:n])
		all = all[n:]
	}

	var buf bytes.Buffer
	offsets := []int{}
	obj := func(body string) {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	buf.WriteString("%PDF-1.4\n")
	// 1 catalog, 2 pages, 3 font, then (page, content) pairs.
	kids := make([]string, len(pages))
	for i := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", 4+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(pages)))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	for i, page := range pages {
		var content strings.Builder
		content.WriteString("BT /F1 10 Tf 13 TL 50 800 Td\n")
		for j, l := range page {
			size := 10
			if i == 0 && j == 0 {
				size = 14
			}
			fmt.Fprintf(&content, "/F1 %d Tf (%s) Tj T*\n", size, escape(l))
		}
		fmt.Fprintf(&content, "/F1 8 Tf (page %d of %d) Tj\nET", i+1, len(pages))
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+2*i))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", content.Len(), content.String()))
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return buf.Bytes()
}

func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '(' || r == ')' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r >= 0x20 && r < 0x7f:
			b.WriteRune(r)
		case r == '\t':
			b.WriteString("    ")
		default:
			b.WriteByte('?')
		}
	}
	if b.Len() > 110 {
		return b.String()[:107] + "..."
	}
	return b.String()
}
