package tmsdk

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// Clock is the injected time source (§32.3). Applications read time only through a Clock so
// that replays can freeze it at the manifest's frozen_time.
type Clock interface {
	Now() time.Time
}

// SystemClock reads the real wall clock in UTC.
type SystemClock struct{}

// Now returns the current UTC time.
func (SystemClock) Now() time.Time { return time.Now().UTC() }

// FixedClock always returns the same instant. Used in tests and frozen-time replays.
type FixedClock struct{ T time.Time }

// Now returns the fixed instant.
func (c FixedClock) Now() time.Time { return c.T }

// RandomID returns a prefix plus 16 random hex characters. It is used for event and trace IDs,
// which must be unique per producer but never influence application behavior.
func RandomID(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand never fails on supported platforms; a fixed fallback keeps the SDK
		// from crashing the application it observes.
		return prefix + "0000000000000000"
	}
	return prefix + hex.EncodeToString(b[:])
}
