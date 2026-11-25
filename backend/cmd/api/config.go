package main

import (
	"errors"
	"fmt"
)

// devRedactionKey is only accepted when TM_ENV=dev, so local runs need no setup.
const devRedactionKey = "dev-only-redaction-key"

// minRedactionKeyLen keeps HMAC pseudonyms from being brute-forced through a short key.
const minRedactionKeyLen = 16

// ErrRedactionKey means the redaction key is missing or too weak outside dev.
var ErrRedactionKey = errors.New("TM_REDACTION_KEY must be set (at least 16 characters) unless TM_ENV=dev")

// redactionKey returns the HMAC key for pseudonyms (§33.13). A predictable default key would let
// anyone re-identify people by pseudonymizing guessed emails, so outside dev a real key is required
// (review F-11).
func redactionKey(getenv func(string) string) ([]byte, error) {
	key := getenv("TM_REDACTION_KEY")
	if getenv("TM_ENV") == "dev" {
		if key == "" {
			key = devRedactionKey
		}
		return []byte(key), nil
	}
	if len(key) < minRedactionKeyLen || key == devRedactionKey {
		return nil, fmt.Errorf("%w (got %d characters)", ErrRedactionKey, len(key))
	}
	return []byte(key), nil
}
