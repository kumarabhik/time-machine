package patch

import (
	"regexp"
	"strings"
)

// Match reports whether a glob matches a repo-relative, slash-separated path. "*" matches within
// one path segment, "**" matches across segments, "**/" also matches no directory at all, and the
// match is case-sensitive like git.
func Match(pattern, file string) bool {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '*' && i+1 < len(pattern) && pattern[i+1] == '*':
			i++
			if i+1 < len(pattern) && pattern[i+1] == '/' {
				i++
				b.WriteString("(?:.*/)?")
			} else {
				b.WriteString(".*")
			}
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return false // fail closed: a pattern that cannot be read matches nothing
	}
	return re.MatchString(file)
}
