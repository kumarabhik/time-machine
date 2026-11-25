// Package incident groups failure events into incidents (design doc §7.2, §33.4, §33.10).
//
// The grouping fingerprint signals similarity, not identity: it drives the docket only.
// Replays use the strict replay signature (manifest package) on a single pinned occurrence.
package incident

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
)

// FingerprintVersion is stored with every incident so the algorithm can evolve safely.
const FingerprintVersion = 1

// maxFrames bounds how much of the stack contributes to grouping.
const maxFrames = 8

// FingerprintInput is everything that may influence grouping. Deployment, request ids,
// customer ids, timestamps, file paths and line numbers are deliberately absent (§7.2 v2.1).
type FingerprintInput struct {
	ProjectID     string
	ServiceID     string
	Environment   string
	ErrorType     string
	Functions     []string // in-app function names, innermost first
	RouteTemplate string
}

var (
	hexAddr     = regexp.MustCompile(`0x[0-9a-fA-F]+`)
	digits      = regexp.MustCompile(`[0-9]+`)
	closureNum  = regexp.MustCompile(`\.func[0-9]+(\.[0-9]+)*`)
	genericArgs = regexp.MustCompile(`\[[^\]]*\]`)
	spaces      = regexp.MustCompile(`\s+`)
)

// NormalizeErrorType removes volatile parts: "index out of range [5] with length 3" and
// "index out of range [9] with length 12" group together.
func NormalizeErrorType(s string) string {
	s = hexAddr.ReplaceAllString(s, "0xN")
	s = digits.ReplaceAllString(s, "N")
	return strings.TrimSpace(spaces.ReplaceAllString(s, " "))
}

// NormalizeFunction removes closure numbering and generic type arguments, which change when
// unrelated code moves: "payment.(*Service).Create.func1" -> "payment.(*Service).Create.func".
func NormalizeFunction(fn string) string {
	fn = genericArgs.ReplaceAllString(fn, "")
	return closureNum.ReplaceAllString(fn, ".func")
}

// Fingerprint returns "fp1:<sha256 hex>". The fields are JSON-encoded as one array, which is an
// unambiguous canonical encoding (no concatenation collisions).
func Fingerprint(in FingerprintInput) string {
	fns := make([]string, 0, min(len(in.Functions), maxFrames))
	for _, f := range in.Functions {
		if len(fns) == maxFrames {
			break
		}
		fns = append(fns, NormalizeFunction(f))
	}
	parts := []any{
		FingerprintVersion,
		in.ProjectID,
		in.ServiceID,
		in.Environment,
		NormalizeErrorType(in.ErrorType),
		fns,
		in.RouteTemplate,
	}
	b, err := json.Marshal(parts)
	if err != nil {
		panic("incident: fingerprint fields are always encodable: " + err.Error())
	}
	sum := sha256.Sum256(b)
	return "fp1:" + hex.EncodeToString(sum[:])
}
