package storage

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// NewID returns prefix + "_" + 16 random hex characters, e.g. "evt_1a2b3c4d5e6f7a8b".
func NewID(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand failed: %v", err)) // unrecoverable platform failure
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

// Digest returns "sha256:<hex>" of b.
func Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// CanonicalDigest hashes the canonical JSON encoding of v. encoding/json sorts map keys and
// struct fields have a fixed order, so equal values always give equal digests.
func CanonicalDigest(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("canonical json: %w", err)
	}
	// Re-decode into a generic value so struct and map encodings of the same data agree.
	// UseNumber keeps each number's exact text: a float64 round trip would make integers
	// above 2^53 collide (design §35.6, DEC-042).
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		return "", fmt.Errorf("canonical json: %w", err)
	}
	b, err = json.Marshal(generic)
	if err != nil {
		return "", fmt.Errorf("canonical json: %w", err)
	}
	return Digest(b), nil
}

// StableID derives an ID from a row's natural key (review F-7, roadmap R07): the same evidence
// gets the same ID on every install, so replay keys and fixtures never depend on random IDs.
// parts must be the columns of a unique constraint; they are length-prefixed so ("ab","c") and
// ("a","bc") differ. Format matches NewID: prefix + "_" + 16 hex characters.
func StableID(prefix string, parts ...string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00", prefix)
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s\x00", len(p), p)
	}
	return prefix + "_" + hex.EncodeToString(h.Sum(nil))[:16]
}
