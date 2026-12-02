package github

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func sign(secret, body string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// GitHub's documented example (docs.github.com, "Validating webhook deliveries"): secret
// "It's a Secret to Everybody", payload "Hello, World!".
func TestVerifySignature_GitHubDocumentedExample(t *testing.T) {
	const want = "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17"
	if err := VerifySignature([]byte("It's a Secret to Everybody"), []byte("Hello, World!"), want); err != nil {
		t.Fatalf("documented example refused: %v", err)
	}
}

func TestVerifySignature(t *testing.T) {
	const secret, body = "s3cret-value", `{"zen":"Keep it logically awesome."}`
	good := sign(secret, body)
	tests := []struct {
		name   string
		secret string
		body   string
		header string
		want   error
	}{
		{"valid", secret, body, good, nil},
		{"valid with upper-case hex", secret, body, "sha256=" + strings.ToUpper(strings.TrimPrefix(good, "sha256=")), nil},
		{"missing header", secret, body, "", ErrNoSignature},
		{"wrong secret", "other-secret", body, good, ErrBadSignature},
		{"body changed by one byte", secret, body + " ", good, ErrBadSignature},
		{"sha1 header form", secret, body, "sha1=" + strings.TrimPrefix(good, "sha256="), ErrBadSignature},
		{"no prefix", secret, body, strings.TrimPrefix(good, "sha256="), ErrBadSignature},
		{"short digest", secret, body, good[:len(good)-2], ErrBadSignature},
		{"long digest", secret, body, good + "00", ErrBadSignature},
		{"not hex", secret, body, "sha256=" + strings.Repeat("zz", 32), ErrBadSignature},
		{"empty body signed", secret, "", sign(secret, ""), nil},
		{"no secret configured", "", body, sign("", body), ErrNoSecret},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := VerifySignature([]byte(tc.secret), []byte(tc.body), tc.header)
			if !errors.Is(err, tc.want) || (tc.want == nil) != (err == nil) {
				t.Fatalf("VerifySignature = %v, want %v", err, tc.want)
			}
		})
	}
}
