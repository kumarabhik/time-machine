package trial

import (
	"errors"

	"timemachine/backend/internal/judge"
)

// ErrDigestMismatch means a suite file does not hash to the digest pinned in the manifest.
// Nothing from the file is loaded (design §33.7, R5.10).
var ErrDigestMismatch = errors.New("trial: suite digest differs from the manifest pin")

// Sealed holds a loaded suite in memory. It does not print, log or marshal its cases, so a
// holdout cannot reach an event, a log line or an API response by accident (R8.5).
type Sealed struct{}

// MarshalText must refuse (stub).
func (s Sealed) MarshalText() ([]byte, error) { return []byte("x"), nil }

// Len is the number of cases.
func (s Sealed) Len() int { return -1 }

// Cases returns a copy of the cases, for the trial's runner only.
func (s Sealed) Cases() []judge.Case { return nil }

// Suite kinds of LoadSuite.
const (
	Protected = "protected"
	Holdout   = "holdout"
)

// LoadSuite reads a human suite through read, refuses it unless its SHA-256 equals pinned, and
// checks it against the CaseSuite schema, the expected visibility and the contract.
func (v *Validator) LoadSuite(read func(path string) ([]byte, error), path, pinned, visibility string, c *judge.Contract) (Sealed, error) {
	return Sealed{}, errors.New("trial: LoadSuite not implemented")
}
