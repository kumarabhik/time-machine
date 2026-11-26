package judge

import "time"

// Verdict is the verdict document of contracts/verdict.schema.json, field for field.
type Verdict struct {
	VerdictID       string                  `json:"verdict_id"`
	InvestigationID string                  `json:"investigation_id"`
	PatchID         *string                 `json:"patch_id"`
	AttemptNumber   int                     `json:"attempt_number"`
	Verdict         VerdictValue            `json:"verdict"`
	Policy          Policy                  `json:"policy"`
	Checks          map[CheckName]CheckJSON `json:"checks"`
	Dimensions      Dimensions              `json:"dimensions"`
	Hashes          HashesJSON              `json:"hashes"`
	Counts          Counts                  `json:"counts"`
	ForbiddenEdits  []string                `json:"forbidden_edits"`
	LiteralWarnings []string                `json:"literal_warnings"`
	Feedback        []string                `json:"feedback_for_defense"`
	LedgerEntryIDs  []string                `json:"ledger_entry_ids"`
	IssuedAt        time.Time               `json:"issued_at"`
}

// CheckJSON is verdict.schema.json#/$defs/CheckResult.
type CheckJSON struct {
	State       CheckState `json:"state"`
	Detail      string     `json:"detail,omitempty"`
	EvidenceIDs []string   `json:"evidence_ids,omitempty"`
}

// Dimensions are the seven independent status dimensions of design §33.2.
type Dimensions struct {
	InvestigationStatus  string `json:"investigation_status"`
	ReproductionStatus   string `json:"reproduction_status"`
	ReplayFidelity       string `json:"replay_fidelity"`
	CandidateVerdict     string `json:"candidate_verdict"`
	CausalConfidence     string `json:"causal_confidence"`
	InfrastructureStatus string `json:"infrastructure_status"`
	HumanDecision        string `json:"human_decision"`
}

// HashesJSON is verdict.schema.json hashes.
type HashesJSON struct {
	ManifestHash      string   `json:"manifest_hash"`
	PatchHash         *string  `json:"patch_hash"`
	TreeHash          *string  `json:"tree_hash"`
	ContractHash      string   `json:"contract_hash"`
	TestSetHash       string   `json:"test_set_hash"`
	ImageDigest       *string  `json:"image_digest"`
	ObservationHashes []string `json:"observation_hashes"`
}

// PassFail is verdict.schema.json#/$defs/PassFail. Holdouts are reported as counts only.
type PassFail struct {
	Total  int `json:"total"`
	Passed int `json:"passed"`
	Failed int `json:"failed"`
}

// Counts is verdict.schema.json counts.
type Counts struct {
	Protected             PassFail `json:"protected"`
	AdversarialAccepted   PassFail `json:"adversarial_accepted"`
	AdversarialRejected   int      `json:"adversarial_rejected"`
	Holdouts              PassFail `json:"holdouts"`
	NondeterministicCases []string `json:"nondeterministic_cases"`
}
