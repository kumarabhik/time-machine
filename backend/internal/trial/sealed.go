package trial

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"

	"timemachine/backend/internal/judge"
	"timemachine/backend/internal/storage"
)

// ErrDigestMismatch means a suite file does not hash to the digest pinned in the manifest.
// Nothing from the file is loaded (design §33.7, R5.10).
var ErrDigestMismatch = errors.New("trial: suite digest differs from the manifest pin")

// Sealed holds a loaded suite in memory. It does not print, log or marshal its cases, so a
// holdout cannot reach an event, a log line or an API response by accident (R8.5). Every fmt
// verb, JSON and text encoding print or refuse; only Cases returns the cases, to the runner.
type Sealed struct{ cases []judge.Case }

// Format implements fmt.Formatter for every verb, so a holdout is never printed, whatever the
// verb or the depth.
func (Sealed) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, "sealed suite") }

// MarshalJSON refuses.
func (Sealed) MarshalJSON() ([]byte, error) {
	return nil, errors.New("trial: a sealed suite is never encoded")
}

// MarshalText refuses.
func (Sealed) MarshalText() ([]byte, error) {
	return nil, errors.New("trial: a sealed suite is never encoded")
}

// Len is the number of cases.
func (s Sealed) Len() int { return len(s.cases) }

// Cases returns a copy of the cases, for the trial's runner only.
func (s Sealed) Cases() []judge.Case { return slices.Clone(s.cases) }

// Suite kinds of LoadSuite.
const (
	Protected = "protected"
	Holdout   = "holdout"
)

var (
	pinRe       = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	protectedID = regexp.MustCompile(`^(PT|PR)[0-9]+$`)
	holdoutID   = regexp.MustCompile(`^(H|HR)[0-9]+$`)
)

// LoadSuite reads a human suite through read, refuses it unless its SHA-256 equals pinned, and
// checks it against the CaseSuite schema, the expected visibility and the contract. Errors name
// no case of a holdout (R8.2).
func (v *Validator) LoadSuite(read func(path string) ([]byte, error), path, pinned, visibility string, c *judge.Contract) (Sealed, error) {
	if visibility != Protected && visibility != Holdout {
		return Sealed{}, fmt.Errorf("trial: unknown suite kind %q", visibility)
	}
	if !pinRe.MatchString(pinned) {
		return Sealed{}, fmt.Errorf("trial: the %s suite has no valid pinned digest", visibility)
	}
	data, err := read(path)
	if err != nil {
		return Sealed{}, fmt.Errorf("trial: read the %s suite: %w", visibility, err)
	}
	if storage.Digest(data) != pinned {
		return Sealed{}, fmt.Errorf("%w (%s suite)", ErrDigestMismatch, visibility)
	}
	if why := schemaProblem(v.caseSuite, data); why != "" {
		return Sealed{}, fmt.Errorf("trial: the %s suite is invalid: %s", visibility, why)
	}
	var suite struct {
		Route           string       `json:"route"`
		Visibility      string       `json:"visibility"`
		ContractVersion int          `json:"contract_version"`
		Cases           []judge.Case `json:"cases"`
	}
	if err := json.Unmarshal(data, &suite); err != nil {
		return Sealed{}, fmt.Errorf("trial: the %s suite cannot be read: %w", visibility, err)
	}
	switch {
	case suite.Visibility != visibility:
		return Sealed{}, fmt.Errorf("trial: the file is a %s suite, expected %s", suite.Visibility, visibility)
	case c == nil:
		return Sealed{}, errors.New("trial: no contract to check the suite against")
	case suite.Route != c.Route:
		return Sealed{}, fmt.Errorf("trial: the %s suite is for another route", visibility)
	case suite.ContractVersion != c.ContractVersion:
		return Sealed{}, fmt.Errorf("trial: the %s suite is for contract version %d, the contract is %d", visibility, suite.ContractVersion, c.ContractVersion)
	}
	idSpace, kind := protectedID, judge.SuiteProtected
	if visibility == Holdout {
		idSpace, kind = holdoutID, judge.SuiteHoldout
	}
	ids := map[string]bool{}
	out := make([]judge.Case, 0, len(suite.Cases))
	for _, cs := range suite.Cases {
		switch {
		case !idSpace.MatchString(cs.CaseID):
			return Sealed{}, fmt.Errorf("trial: a case of the %s suite has an id outside its id space", visibility)
		case ids[cs.CaseID]:
			return Sealed{}, fmt.Errorf("trial: the %s suite has a duplicate case id", visibility)
		case !slices.ContainsFunc(c.Rules, func(r judge.Rule) bool { return r.ID == cs.ContractRule }):
			return Sealed{}, fmt.Errorf("trial: a case of the %s suite names a rule the contract does not have", visibility)
		}
		ids[cs.CaseID] = true
		cs.Suite = kind
		out = append(out, cs)
	}
	return Sealed{cases: out}, nil
}
