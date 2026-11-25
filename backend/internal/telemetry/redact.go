package telemetry

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strings"
)

// PseudonymRedactor implements design doc §32.3 / §33.13 at ingestion (second pass after the SDK):
//
//   - Scoped consistent pseudonyms: the same real value maps to the same pseudonym within one
//     scope (here: the project, via an HMAC key), so equality, idempotency and joins still behave.
//   - Type-preserving: strings stay strings, emails stay emails in a reserved domain, card numbers
//     keep their length and last four digits, numbers are never changed.
//   - Secrets (passwords, tokens, API keys, authorization) keep their type but lose their value.
//   - Every altered field is reported so manifests can list it and lower fidelity when the field
//     is on the code path.
//
// Internal identifiers (customer_id, payment_id, ...) are not personal data and are kept: the
// replay must match fixture rows.
type PseudonymRedactor struct {
	Key []byte // per-project HMAC key; never stored with the data
}

var (
	emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	cardRe  = regexp.MustCompile(`^[0-9][0-9 -]{11,22}[0-9]$`)
)

// field name (lower case, without separators) -> how to redact it.
var sensitiveKeys = map[string]string{
	"email": "email", "emailaddress": "email", "useremail": "email",
	"name": "name", "fullname": "name", "firstname": "name", "lastname": "name", "customername": "name",
	"phone": "phone", "phonenumber": "phone", "mobile": "phone",
	"address": "text", "street": "text", "postcode": "text", "zip": "text",
	"cardnumber": "card", "pan": "card", "card": "card", "ccnumber": "card",
	"cvv": "secret", "cvc": "secret",
	"password": "secret", "passwd": "secret", "secret": "secret", "token": "secret",
	"accesstoken": "secret", "refreshtoken": "secret", "apikey": "secret", "authorization": "secret",
	"ssn": "secret", "nationalid": "secret",
}

// secretSuffixes catch prefixed secret names. "idempotencykey" is deliberately not matched.
var secretSuffixes = []string{"apikey", "token", "secret", "password", "authorization", "privatekey"}

func normalizeKey(k string) string {
	k = strings.ToLower(k)
	return strings.NewReplacer("_", "", "-", "", " ", "").Replace(k)
}

func (r PseudonymRedactor) tag(kind, value string) string {
	m := hmac.New(sha256.New, r.Key)
	m.Write([]byte(kind + "\x00" + value))
	return hex.EncodeToString(m.Sum(nil))[:10]
}

// Redact returns a redacted deep copy of payload and the sorted JSON pointers of altered fields.
func (r PseudonymRedactor) Redact(payload map[string]any) (map[string]any, []string) {
	var altered []string
	out := r.walk(payload, "", "", &altered).(map[string]any)
	sort.Strings(altered)
	return out, altered
}

func (r PseudonymRedactor) walk(v any, key, pointer string, altered *[]string) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, child := range t {
			out[k] = r.walk(child, k, pointer+"/"+escapePointer(k), altered)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, child := range t {
			out[i] = r.walk(child, key, pointer+"/"+itoa(i), altered)
		}
		return out
	case string:
		red, changed := r.redactString(normalizeKey(key), t)
		if changed {
			*altered = append(*altered, pointer)
		}
		return red
	default:
		return v // numbers, booleans and null keep their exact value and type
	}
}

func (r PseudonymRedactor) redactString(key, s string) (string, bool) {
	if s == "" {
		return s, false
	}
	kind := sensitiveKeys[key]
	// Secrets often carry prefixes (x-api-key, x-auth-token, client_secret): match by suffix.
	if kind == "" {
		for _, suffix := range secretSuffixes {
			if strings.HasSuffix(key, suffix) {
				kind = "secret"
				break
			}
		}
	}
	// Values that look like emails or card numbers are redacted wherever they appear.
	if kind == "" && emailRe.MatchString(s) {
		kind = "email"
	}
	if kind == "" && cardRe.MatchString(s) && luhn(digitsOnly(s)) {
		kind = "card"
	}
	switch kind {
	case "email":
		return "user_" + r.tag("email", strings.ToLower(s)) + "@example.test", true
	case "name":
		return "Person " + r.tag("name", s)[:6], true
	case "phone":
		return "+1555" + digitsOf(r.tag("phone", s), 7), true
	case "text":
		return "redacted-" + r.tag("text", s)[:8], true
	case "card":
		d := digitsOnly(s)
		if len(d) < 12 {
			return "[REDACTED]", true
		}
		fake := "4" + digitsOf(r.tag("card", d), len(d)-5) + d[len(d)-4:]
		return fake, true
	case "secret":
		return "[REDACTED]", true
	default:
		return s, false
	}
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// digitsOf maps hex characters to digits, deterministically, n characters long.
func digitsOf(hexs string, n int) string {
	var b strings.Builder
	for i := 0; b.Len() < n; i++ {
		c := hexs[i%len(hexs)]
		b.WriteByte('0' + (c % 10))
	}
	return b.String()
}

func luhn(d string) bool {
	if len(d) < 12 {
		return false
	}
	sum, double := 0, false
	for i := len(d) - 1; i >= 0; i-- {
		n := int(d[i] - '0')
		if double {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
		double = !double
	}
	return sum%10 == 0
}

func escapePointer(k string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(k)
}

func itoa(i int) string {
	const digits = "0123456789"
	if i < 10 {
		return digits[i : i+1]
	}
	return itoa(i/10) + digits[i%10:i%10+1]
}
