package manifest

import (
	"errors"
	"fmt"
	"sort"
)

// Sealed is a validated, hashed manifest ready to store. Manifests are immutable once stored
// (DB trigger replay_manifests_immutable); a changed plan is a new version with ParentHash set.
type Sealed struct {
	Manifest    Manifest
	ContentHash string
	Feasibility Feasibility
}

// ErrVersionChain means a new manifest version does not point at its parent.
var ErrVersionChain = errors.New("manifest: version > 1 must set parent_manifest_hash")

// Seal derives input-status fidelity, fills the assumptions it implies, validates against the
// schema and computes the canonical content hash. The caller supplies every collected input; Seal
// never invents data (missing inputs stay MISSING and lower fidelity).
func Seal(m Manifest, inputs map[string]InputRecord, v *Validator) (Sealed, error) {
	if m.ManifestVersion > 1 && m.ParentManifestHash == "" {
		return Sealed{}, ErrVersionChain
	}
	f := Analyze(inputs)
	m.InputStatus = inputs
	m.Fidelity = f.Fidelity
	m.Assumptions = mergeAssumptions(m.Assumptions, f.Reasons)
	if m.RedactedFields == nil {
		m.RedactedFields = []RedactedField{}
	}
	// One canonical spelling for "none": empty collections, never null or absent (hash stability).
	if m.Dependencies == nil {
		m.Dependencies = []Dependency{}
	}
	if m.Configuration.Env == nil {
		m.Configuration.Env = map[string]string{}
	}
	if m.Configuration.FeatureFlags == nil {
		m.Configuration.FeatureFlags = map[string]any{}
	}
	if err := v.Validate(m); err != nil {
		return Sealed{}, err
	}
	h, err := Hash(m)
	if err != nil {
		return Sealed{}, err
	}
	return Sealed{Manifest: m, ContentHash: h, Feasibility: f}, nil
}

func mergeAssumptions(existing []string, reasons []Reason) []string {
	set := map[string]bool{}
	out := []string{}
	add := func(s string) {
		if !set[s] {
			set[s] = true
			out = append(out, s)
		}
	}
	for _, a := range existing {
		add(a)
	}
	derived := len(out) // existing may contain duplicates, so count after de-duplication
	for _, r := range reasons {
		switch r.Status {
		case StatusSynthetic:
			add(fmt.Sprintf("%s is synthetic, not captured from production", r.Input))
		case StatusInferred:
			add(fmt.Sprintf("%s is inferred from other evidence", r.Input))
		case StatusRedacted:
			add(fmt.Sprintf("%s was redacted in a way that may change behavior", r.Input))
		case StatusMissing:
			add(fmt.Sprintf("%s was not captured", r.Input))
		}
	}
	sort.Strings(out[derived:])
	return out
}
