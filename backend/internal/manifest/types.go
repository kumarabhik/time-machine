package manifest

import (
	"encoding/json"

	"timemachine/backend/internal/replay"
)

// Manifest mirrors contracts/manifest.schema.json field for field (DEC-007: hand-written struct,
// validated against the schema before it is stored, so the two cannot drift silently).
type Manifest struct {
	SchemaVersion       int                    `json:"schema_version"`
	ManifestVersion     int                    `json:"manifest_version"`
	ParentManifestHash  string                 `json:"parent_manifest_hash,omitempty"`
	InvestigationID     string                 `json:"investigation_id"`
	IncidentID          string                 `json:"incident_id"`
	PinnedOccurrenceID  string                 `json:"pinned_occurrence_id"`
	EvidenceSnapshotRef *ArtifactRef           `json:"evidence_snapshot_ref,omitempty"`
	TargetTimestamp     string                 `json:"target_timestamp"`
	Source              Source                 `json:"source"`
	Runtime             Runtime                `json:"runtime"`
	Configuration       Configuration          `json:"configuration"`
	Database            Database               `json:"database"`
	Scenario            Scenario               `json:"scenario"`
	ExpectedFailure     ExpectedFailure        `json:"expected_failure"`
	Dependencies        []Dependency           `json:"dependencies"`
	Determinism         Determinism            `json:"determinism"`
	RedactedFields      []RedactedField        `json:"redacted_fields"`
	InputStatus         map[string]InputRecord `json:"input_status"`
	Contract            ContractRef            `json:"contract"`
	TestSets            TestSets               `json:"test_sets"`
	ExecutionPolicy     ExecutionPolicy        `json:"execution_policy"`
	Fidelity            string                 `json:"fidelity"`
	Assumptions         []string               `json:"assumptions"`
	Provenance          map[string]string      `json:"provenance,omitempty"`
}

// ArtifactRef points at a pinned, hashed artifact.
type ArtifactRef struct {
	ArtifactID string `json:"artifact_id"`
	Digest     string `json:"digest"`
}

// Source identifies the historical code.
type Source struct {
	Repository        string       `json:"repository"`
	CommitSHA         string       `json:"commit_sha"`
	PreviousCommitSHA string       `json:"previous_commit_sha,omitempty"`
	DeploymentID      string       `json:"deployment_id"`
	SourceArtifact    *ArtifactRef `json:"source_artifact,omitempty"`
	EditablePaths     []string     `json:"editable_paths"`
}

// Runtime describes how the code is built and served.
type Runtime struct {
	Language        string   `json:"language"`
	ImageDigest     string   `json:"image_digest,omitempty"`
	BuildProfile    string   `json:"build_profile"`
	BuildFlags      []string `json:"build_flags,omitempty"`
	CompilerVersion string   `json:"compiler_version"`
	OS              string   `json:"os"`
	Arch            string   `json:"arch"`
	Port            int      `json:"port"`
	ReadinessPath   string   `json:"readiness_path,omitempty"`
}

// Configuration holds safe values only; secrets are always sandbox-only.
type Configuration struct {
	Version        string            `json:"version"`
	Env            map[string]string `json:"env"`
	FeatureFlags   map[string]any    `json:"feature_flags"`
	SecretsProfile string            `json:"secrets_profile"`
}

// Database describes the pre-request state.
type Database struct {
	Engine            string   `json:"engine"`
	EngineVersion     string   `json:"engine_version"`
	MigrationChecksum string   `json:"migration_checksum"`
	RestoreMode       string   `json:"restore_mode"`
	FixtureRef        string   `json:"fixture_ref"`
	FixtureDigest     string   `json:"fixture_digest"`
	InspectedTables   []string `json:"inspected_tables"`
}

// Scenario is the ordered list of HTTP steps; a single request is a one-step scenario.
type Scenario struct {
	ScenarioID  string `json:"scenario_id"`
	FailingStep string `json:"failing_step"`
	Steps       []Step `json:"steps"`
}

// Step is one HTTP request, optionally saving response values for later steps.
type Step struct {
	StepID  string            `json:"step_id"`
	Request HTTPRequest       `json:"request"`
	Save    map[string]string `json:"save,omitempty"`
}

// HTTPRequest is a replayable request. Body is raw JSON (absent when not captured).
type HTTPRequest struct {
	Method   string            `json:"method"`
	Path     string            `json:"path"`
	Query    map[string]string `json:"query,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	AuthRole string            `json:"auth_role,omitempty"`
	Body     json.RawMessage   `json:"body,omitempty"`
}

// ExpectedFailure is what the baseline must reproduce.
type ExpectedFailure struct {
	StrictSignature replay.Signature `json:"strict_signature"`
}

// Dependency is a strict mock with recorded responses.
type Dependency struct {
	Name          string `json:"name"`
	Mode          string `json:"mode"`
	FixtureRef    string `json:"fixture_ref"`
	FixtureDigest string `json:"fixture_digest"`
	MockVersion   string `json:"mock_version"`
}

// Determinism pins time, randomness and locale (§32.3).
type Determinism struct {
	FrozenTime string `json:"frozen_time"`
	RNGSeed    int64  `json:"rng_seed"`
	Locale     string `json:"locale"`
	Timezone   string `json:"timezone"`
}

// RedactedField records a field altered by redaction (§33.13).
type RedactedField struct {
	Path              string `json:"path"`
	Method            string `json:"method"`
	BehaviorPreserved bool   `json:"behavior_preserved"`
	LostProperty      string `json:"lost_property,omitempty"`
}

// ContractRef pins the business contract by hash.
type ContractRef struct {
	Route           string `json:"route"`
	ContractVersion int    `json:"contract_version"`
	ContractHash    string `json:"contract_hash"`
}

// TestSets pins the protected suite and holdouts by hash. A nil HoldoutHash means the weaker,
// disclosed visible-only policy.
type TestSets struct {
	ProtectedSuiteHash    string  `json:"protected_suite_hash"`
	HoldoutHash           *string `json:"holdout_hash"`
	ProsecutorCaseSetHash string  `json:"prosecutor_case_set_hash,omitempty"`
}

// ExecutionPolicy bounds the sandbox.
type ExecutionPolicy struct {
	Network        string  `json:"network"`
	TimeoutSeconds int     `json:"timeout_seconds"`
	MemoryLimitMB  int     `json:"memory_limit_mb"`
	CPUs           float64 `json:"cpus"`
	PidsLimit      int     `json:"pids_limit"`
	RepeatsPerCase int     `json:"repeats_per_case"`
	LogLimitBytes  int     `json:"log_limit_bytes,omitempty"`
}
