// Package github is the GitHub integration (design §15, §18.1, §18.2, FR16; P2-15, P2-04): verified
// webhook deliveries, and human-approved pull requests for PROVEN patches, dry run by default.
package github

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
)

// Signature errors. Each one refuses the delivery before its body is parsed.
var (
	ErrNoSecret     = errors.New("github: no webhook secret is configured")
	ErrNoSignature  = errors.New("github: X-Hub-Signature-256 is missing")
	ErrBadSignature = errors.New("github: X-Hub-Signature-256 does not match the body")
)

const signaturePrefix = "sha256="

// VerifySignature checks GitHub's X-Hub-Signature-256 header: "sha256=" and the hex HMAC-SHA256 of
// the raw body under the webhook secret. The comparison is constant time. An empty secret verifies
// nothing (fail closed): an HMAC under an empty key is easy to forge.
func VerifySignature(secret, body []byte, header string) error {
	if len(secret) == 0 {
		return ErrNoSecret
	}
	if header == "" {
		return ErrNoSignature
	}
	if !strings.HasPrefix(header, signaturePrefix) {
		return ErrBadSignature
	}
	got, err := hex.DecodeString(header[len(signaturePrefix):])
	if err != nil || len(got) != sha256.Size {
		return ErrBadSignature
	}
	m := hmac.New(sha256.New, secret)
	m.Write(body)
	if !hmac.Equal(got, m.Sum(nil)) {
		return ErrBadSignature
	}
	return nil
}
