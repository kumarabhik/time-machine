package judge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func enumOr(v string, allowed []string, fallback string) string {
	if slices.Contains(allowed, v) {
		return v
	}
	return fallback
}

func ptr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func causalConfidence(hyps []string) string {
	for _, want := range []string{"EXPERIMENTALLY_SUPPORTED", "SUPPORTED", "SUSPECTED"} {
		if slices.Contains(hyps, want) {
			return want
		}
	}
	return "NONE"
}

func passFail(results []CaseResult, s Suite) PassFail {
	var pf PassFail
	for _, r := range results {
		if r.Suite != s {
			continue
		}
		pf.Total++
		switch r.State {
		case Pass:
			pf.Passed++
		case Fail:
			pf.Failed++
		}
	}
	return pf
}

// observationDigest hashes what the Judge judged for one run: only trusted fields.
func observationDigest(r Run) string {
	doc := struct {
		Suite, Case string
		Repeat      int
		Class       string
		Status      int
		Body        string
		Diff        any
		Counts      map[string]int
	}{Suite: string(r.Suite), Case: r.CaseID, Repeat: r.Repeat, Class: ClassOf(r.Outcome)}
	if step, ok := r.Outcome.Last(); ok {
		doc.Status, doc.Body = step.Observation.Status, step.Observation.Body
		if step.DB != nil {
			doc.Diff = step.DB.Diff
		}
		if step.Mocks != nil {
			doc.Counts = step.Mocks.Counts
		}
	}
	b, err := json.Marshal(doc)
	if err != nil {
		// not a sha256 value, so the schema check in Marshal refuses the document: an observation
		// that cannot be hashed never yields a stored verdict (fail closed, FC-11)
		return "unhashable: " + err.Error()
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func buildDocument(in Input, policy Policy, verdict VerdictValue, checks map[CheckName]Check,
	results []CaseResult, _ [][]runEval, nondeterministic, fb []string) Verdict {
	docChecks := map[CheckName]CheckJSON{}
	for name, c := range checks {
		docChecks[name] = CheckJSON{State: c.State.Effective(), Detail: c.Detail, EvidenceIDs: c.EvidenceIDs}
	}
	infra := "HEALTHY"
	switch {
	case in.InfraFailed:
		infra = "FAILED"
	case in.Retried:
		infra = "DEGRADED"
	}
	var obs []string
	for _, r := range in.Runs {
		obs = append(obs, observationDigest(r))
	}
	slices.Sort(obs)
	return Verdict{
		VerdictID:       in.VerdictID,
		InvestigationID: in.InvestigationID,
		PatchID:         ptr(in.PatchID),
		AttemptNumber:   in.AttemptNumber,
		Verdict:         verdict,
		Policy:          policy,
		Checks:          docChecks,
		Dimensions: Dimensions{
			InvestigationStatus:  "RUNNING",
			ReproductionStatus:   enumOr(in.Reproduction, []string{"MATCHED", "MISMATCHED", "AMBIGUOUS", "NOT_ATTEMPTED"}, "NOT_ATTEMPTED"),
			ReplayFidelity:       enumOr(in.Fidelity, []string{"HIGH", "APPROXIMATE", "FORENSIC"}, "FORENSIC"),
			CandidateVerdict:     string(verdict),
			CausalConfidence:     causalConfidence(in.Hypotheses),
			InfrastructureStatus: infra,
			HumanDecision:        enumOr(in.HumanDecision, []string{"PENDING", "ACCEPTED", "REJECTED"}, "PENDING"),
		},
		Hashes: HashesJSON{
			ManifestHash: in.Hashes.Manifest, PatchHash: ptr(in.Patch.PatchHash), TreeHash: ptr(in.Patch.TreeHash),
			ContractHash: in.Hashes.Contract, TestSetHash: in.Hashes.TestSet, ImageDigest: ptr(in.Hashes.ImageDigest),
			ObservationHashes: nonNil(obs),
		},
		Counts: Counts{
			Protected:             passFail(results, SuiteProtected),
			AdversarialAccepted:   passFail(results, SuiteAdversarial),
			AdversarialRejected:   in.Adequacy.Rejected,
			Holdouts:              passFail(results, SuiteHoldout), // counts only (R8.5)
			NondeterministicCases: nonNil(nondeterministic),
		},
		ForbiddenEdits:  nonNil(slices.Clone(in.Patch.ForbiddenEdits)),
		LiteralWarnings: nonNil(slices.Clone(in.Patch.LiteralWarnings)),
		Feedback:        nonNil(fb),
		LedgerEntryIDs:  []string{},
		IssuedAt:        in.IssuedAt,
	}
}

// DocumentValidator validates verdict documents against contracts/verdict.schema.json. It is
// built from the schema's bytes so the Judge itself does no I/O.
type DocumentValidator struct{ schema *jsonschema.Schema }

// NewDocumentValidator compiles the verdict schema.
func NewDocumentValidator(schemaJSON []byte) (*DocumentValidator, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
	if err != nil {
		return nil, fmt.Errorf("judge: parse verdict schema: %w", err)
	}
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	const url = "verdict.schema.json"
	if err := c.AddResource(url, doc); err != nil {
		return nil, fmt.Errorf("judge: verdict schema: %w", err)
	}
	s, err := c.Compile(url)
	if err != nil {
		return nil, fmt.Errorf("judge: compile verdict schema: %w", err)
	}
	return &DocumentValidator{schema: s}, nil
}

// Marshal returns the verdict document as JSON after validating it against the schema (FC-11).
func (d *DocumentValidator) Marshal(v Verdict) ([]byte, error) {
	if d == nil || d.schema == nil {
		return nil, errors.New("judge: no verdict schema")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("judge: marshal verdict: %w", err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("judge: verdict is not JSON: %w", err)
	}
	if err := d.schema.Validate(inst); err != nil {
		return nil, fmt.Errorf("judge: verdict violates the schema: %w", err)
	}
	return b, nil
}

// MarshalStored returns the document that is stored: the Judge document plus `scope` and
// `certificate` (R6.15), validated as a whole against the schema (FC-11, DEC-046). Nothing is
// added after the check.
func (d *DocumentValidator) MarshalStored(v Verdict, scope string, cert Certificate) ([]byte, error) {
	if d == nil || d.schema == nil {
		return nil, errors.New("judge: no verdict schema")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("judge: marshal verdict: %w", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("judge: verdict is not a JSON object: %w", err)
	}
	if doc["scope"], err = json.Marshal(scope); err != nil {
		return nil, fmt.Errorf("judge: marshal scope: %w", err)
	}
	if doc["certificate"], err = json.Marshal(cert); err != nil {
		return nil, fmt.Errorf("judge: marshal certificate: %w", err)
	}
	full, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("judge: marshal stored document: %w", err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(full))
	if err != nil {
		return nil, fmt.Errorf("judge: stored document is not JSON: %w", err)
	}
	if err := d.schema.Validate(inst); err != nil {
		return nil, fmt.Errorf("judge: stored document violates the schema: %w", err)
	}
	return full, nil
}
