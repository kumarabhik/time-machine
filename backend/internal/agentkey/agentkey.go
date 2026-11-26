// Package agentkey builds the deterministic parts of an agent request (design doc §33.14,
// review F-7, roadmap R07): evidence labels, the evidence-set hash and the replay key.
//
// Everything here is computed from content, never from database IDs, run IDs or timestamps of
// this install, so a fresh install that ingests the same evidence asks the agent service for
// exactly the same recorded response. A miss is RECORDED_RESPONSE_UNAVAILABLE, never a near match.
package agentkey

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"timemachine/backend/internal/storage"
)

// Kinds are the evidence kinds the agent contract allows (contracts/agent-io.schema.json).
var Kinds = map[string]bool{
	"log": true, "error": true, "commit_diff": true, "source_file": true, "replay_observation": true,
	"experiment_result": true, "deployment": true, "request": true, "db_diff": true, "mock_calls": true,
}

// Evidence is one redacted, untrusted evidence item before labelling.
type Evidence struct {
	Kind    string
	Content string
}

// Labeled is an evidence item with its deterministic label (E001, E002, ...).
type Labeled struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Content string `json:"content"`
	// Untrusted is always true: evidence is data, never instructions (agent-io EvidenceItem).
	Untrusted bool   `json:"untrusted"`
	Digest    string `json:"-"`
}

// ErrEvidence means the evidence set can't be keyed (empty, unknown kind, or duplicates).
var ErrEvidence = errors.New("agentkey: invalid evidence set")

// Normalize replaces install-specific values (investigation IDs, run IDs, clone names, ingest
// times) with stable placeholders before hashing. volatile maps the value to its placeholder.
// Longer values are replaced first, so a value that contains another is handled whole.
func Normalize(content string, volatile map[string]string) string {
	keys := make([]string, 0, len(volatile))
	for k := range volatile {
		if k != "" {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		content = strings.ReplaceAll(content, k, volatile[k])
	}
	return content
}

// Label sorts evidence by (kind, content digest) and numbers it E001, E002, ... The same set
// always gets the same labels, whatever order it was collected in.
func Label(items []Evidence) ([]Labeled, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("%w: empty", ErrEvidence)
	}
	out := make([]Labeled, len(items))
	seen := map[string]bool{}
	for i, it := range items {
		if !Kinds[it.Kind] {
			return nil, fmt.Errorf("%w: unknown kind %q", ErrEvidence, it.Kind)
		}
		d := storage.Digest([]byte(it.Content))
		if seen[it.Kind+d] {
			return nil, fmt.Errorf("%w: duplicate %s item", ErrEvidence, it.Kind)
		}
		seen[it.Kind+d] = true
		out[i] = Labeled{Kind: it.Kind, Content: it.Content, Untrusted: true, Digest: d}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Digest < out[j].Digest
	})
	for i := range out {
		out[i].ID = fmt.Sprintf("E%03d", i+1)
	}
	return out, nil
}

// SetHash is the evidence-set hash: kinds and content digests in label order. Labels are
// derived from the same order, so they add nothing and are left out.
func SetHash(labeled []Labeled) (string, error) {
	type entry struct {
		Kind   string `json:"kind"`
		Digest string `json:"digest"`
	}
	entries := make([]entry, len(labeled))
	for i, l := range labeled {
		entries[i] = entry{l.Kind, l.Digest}
	}
	return storage.CanonicalDigest(entries)
}

// Model is the model configuration that is part of the key.
type Model struct {
	Name            string  `json:"name"`
	Temperature     float64 `json:"temperature"`
	MaxOutputTokens int     `json:"max_output_tokens"`
}

// KeyInput is every field §33.14 puts in the replay key, plus FieldsHash (DEC-032, RQ-10).
type KeyInput struct {
	Role            string `json:"role"` // detective | defense | prosecutor
	PromptVersion   string `json:"prompt_version"`
	Model           Model  `json:"model"`
	EvidenceSetHash string `json:"evidence_set_hash"`
	CandidateHash   string `json:"candidate_hash"` // patch tree hash, or "" for roles without a candidate
	PolicyVersion   string `json:"policy_version"`
	// FieldsHash covers the role's other request fields (hypotheses, editable files, feedback,
	// contract, captured request, diff...). Defense and Prosecutor send no evidence, so without
	// it two different requests of those roles would share one recording.
	FieldsHash string `json:"fields_hash"`
}

// FieldsHash is the canonical hash of a request's role fields (everything except role, meta
// and evidence). Key order and JSON spelling don't matter; nil and empty are the same.
func FieldsHash(fields map[string]any) (string, error) {
	if fields == nil {
		fields = map[string]any{}
	}
	return storage.CanonicalDigest(fields)
}

var roles = map[string]bool{"detective": true, "defense": true, "prosecutor": true}

// ReplayKey is the canonical hash of the key fields ("sha256:<hex>").
func ReplayKey(in KeyInput) (string, error) {
	if !roles[in.Role] {
		return "", fmt.Errorf("agentkey: unknown role %q", in.Role)
	}
	if in.PromptVersion == "" || in.PolicyVersion == "" || in.Model.Name == "" ||
		!strings.HasPrefix(in.EvidenceSetHash, "sha256:") || !strings.HasPrefix(in.FieldsHash, "sha256:") {
		return "", fmt.Errorf("agentkey: incomplete key input %+v", in)
	}
	return storage.CanonicalDigest(in)
}
