// Package collector turns stored evidence into a Replay Manifest (design doc §9, §33.11, roadmap
// M01). It reads the pinned occurrence, its deployment and the service registration, gives every
// input an honest status, and never invents data: what was not captured is INFERRED, SYNTHETIC or
// MISSING, and fidelity drops accordingly (DEC-016).
package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"gopkg.in/yaml.v3"

	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/replay"
	"timemachine/backend/internal/repository"
	"timemachine/backend/internal/sandbox"
	"timemachine/backend/internal/storage"
)

// Evidence is what the control plane knows about one investigation's pinned occurrence.
type Evidence struct {
	InvestigationID string
	IncidentID      string
	EventID         string
	OccurredAt      time.Time
	RouteTemplate   string
	Payload         map[string]any    // redacted SDK event as stored
	Completeness    map[string]string // capture_completeness as stored
	Deployment      *Deployment       // nil when the event's deployment is not registered
}

// Deployment is the registered deployment that served the failing request.
type Deployment struct {
	ExternalID        string
	CommitSHA         string
	PreviousCommitSHA string // parent from the imported commit history, "" if not imported
	ImageDigest       string
	ConfigRef         string
}

// Errors that stop manifest building. The investigation waits for context instead (§2.2).
var (
	ErrUnknownDeployment = errors.New("collector: the failing request's deployment is not registered, so the commit is unknown")
	ErrNoContract        = errors.New("collector: no business contract is registered for this route")
	ErrNoRequest         = errors.New("collector: the occurrence has no replayable request")
)

// LoadEvidence reads the investigation's pinned occurrence and its deployment.
func LoadEvidence(ctx context.Context, pool *pgxpool.Pool, investigationID string) (Evidence, error) {
	var (
		ev                                     Evidence
		payload, completeness                  []byte
		route                                  *string
		depExt, depSHA, parent, digest, cfgRef *string
	)
	err := pool.QueryRow(ctx, `
		SELECT i.id, i.incident_id, e.id, e.occurred_at, e.route_template, e.payload, e.capture_completeness,
		       d.external_id, d.commit_sha, c.parent_sha, d.image_digest, d.config_ref
		  FROM investigations i
		  JOIN events e ON e.id = i.pinned_occurrence_id
		  LEFT JOIN deployments d ON d.id = e.deployment_id
		  LEFT JOIN commits c ON c.id = d.commit_id
		 WHERE i.id = $1`, investigationID).Scan(
		&ev.InvestigationID, &ev.IncidentID, &ev.EventID, &ev.OccurredAt, &route, &payload, &completeness,
		&depExt, &depSHA, &parent, &digest, &cfgRef)
	if errors.Is(err, pgx.ErrNoRows) {
		return Evidence{}, fmt.Errorf("collector: investigation %s not found", investigationID)
	}
	if err != nil {
		return Evidence{}, fmt.Errorf("load evidence: %w", err)
	}
	if route != nil {
		ev.RouteTemplate = *route
	}
	if err := json.Unmarshal(payload, &ev.Payload); err != nil {
		return Evidence{}, fmt.Errorf("event payload: %w", err)
	}
	if err := json.Unmarshal(completeness, &ev.Completeness); err != nil {
		return Evidence{}, fmt.Errorf("capture completeness: %w", err)
	}
	if depSHA != nil {
		ev.Deployment = &Deployment{ExternalID: *depExt, CommitSHA: *depSHA}
		if parent != nil {
			ev.Deployment.PreviousCommitSHA = *parent
		}
		if digest != nil {
			ev.Deployment.ImageDigest = *digest
		}
		if cfgRef != nil {
			ev.Deployment.ConfigRef = *cfgRef
		}
	}
	return ev, nil
}

// Env is where the collector reads trusted files.
type Env struct {
	RepoRoot        string // Time Machine repo: fixtures, contracts, suites
	CompilerVersion string // from the registered builder image, e.g. "go1.26"
	OS, Arch        string // sandbox platform, e.g. linux/amd64
	RNGSeed         int64  // replay seed (production seed is not captured)
}

// Build assembles an unsealed manifest and its input statuses. It reads the service repository
// only for the migration checksum, and the Time Machine repo for fixtures and pinned test sets.
func Build(ctx context.Context, ev Evidence, reg project.Registration, env Env) (manifest.Manifest, map[string]manifest.InputRecord, error) {
	if ev.Deployment == nil {
		return manifest.Manifest{}, nil, ErrUnknownDeployment
	}
	req, _ := ev.Payload["request"].(map[string]any)
	method, _ := req["method"].(string)
	path, _ := req["path"].(string)
	if method == "" || path == "" {
		return manifest.Manifest{}, nil, ErrNoRequest
	}
	operation := operationOf(method, path, ev.RouteTemplate)
	route, ok := findRoute(reg, operation)
	if !ok {
		return manifest.Manifest{}, nil, fmt.Errorf("%w: %s", ErrNoContract, operation)
	}

	inputs := map[string]manifest.InputRecord{}
	var assumptions []string
	src := "event:" + ev.EventID
	commit := ev.Deployment.CommitSHA

	inputs["commit"] = manifest.InputRecord{Status: manifest.StatusCaptured, Required: true, Source: "deployment:" + ev.Deployment.ExternalID}
	inputs["request"] = manifest.InputRecord{Status: manifest.StatusCaptured, Required: true, Source: src}

	// Request body: captured, redacted or missing as the SDK and ingest recorded it.
	body, bodyRec, redacted := requestBody(req, ev, src)
	inputs["request_body"] = bodyRec

	// Pre-request DB state: the demo restores a synthetic fixture, never captured production rows.
	inputs["db_pre_state"] = manifest.InputRecord{Status: manifest.StatusSynthetic, Required: true, OnCodePath: true, Source: reg.Database.Fixture}
	assumptions = append(assumptions, "Synthetic fixture used for historical DB state ("+reg.Database.Fixture+")")

	// Clock: the occurrence time is captured; RNG seed is not, so a fixed replay seed is used.
	inputs["clock"] = manifest.InputRecord{Status: manifest.StatusCaptured, Required: false, Source: src}
	inputs["rng_seed"] = manifest.InputRecord{Status: manifest.StatusInferred, Required: false,
		Source: "replay default"}
	assumptions = append(assumptions, fmt.Sprintf("Production RNG seed not captured; replay uses seed %d", env.RNGSeed))

	if role, _ := req["auth_role"].(string); role != "" {
		inputs["auth_context"] = manifest.InputRecord{Status: manifest.StatusCaptured, Source: src}
	} else {
		inputs["auth_context"] = manifest.InputRecord{Status: manifest.StatusMissing}
	}

	if ev.Deployment.ImageDigest != "" {
		inputs["runtime_image"] = manifest.InputRecord{Status: manifest.StatusCaptured, Source: "deployment:" + ev.Deployment.ExternalID}
	} else {
		inputs["runtime_image"] = manifest.InputRecord{Status: manifest.StatusInferred, Source: "rebuilt from commit with the registered recipe"}
	}
	configVersion := ev.Deployment.ConfigRef
	if configVersion != "" {
		inputs["configuration"] = manifest.InputRecord{Status: manifest.StatusCaptured, Source: "deployment:" + ev.Deployment.ExternalID}
	} else {
		configVersion = "registration:" + strings.TrimPrefix(reg.Hash, "sha256:")[:12]
		inputs["configuration"] = manifest.InputRecord{Status: manifest.StatusInferred, Source: "service registration"}
	}

	// Dependencies (DEC-034, Kiro RQ-2). No production recordings exist. A dependency with a
	// registered fixture runs as a strict mock of that hand-written plan, so its responses are
	// SYNTHETIC, never CAPTURED. Without a fixture, calls fail closed against an unreachable host.
	deps := []manifest.Dependency{}
	for _, d := range reg.Dependencies {
		if d.Fixture == "" {
			inputs[d.Name+"_responses"] = manifest.InputRecord{Status: manifest.StatusMissing}
			assumptions = append(assumptions, "No recording for "+d.Name+": calls fail closed (unreachable host)")
			continue
		}
		if !safeRel(d.Fixture) {
			return manifest.Manifest{}, nil, fmt.Errorf("collector: unsafe fixture path %q for %s", d.Fixture, d.Name)
		}
		digest, err := fileDigest(env.RepoRoot, d.Fixture)
		if err != nil {
			return manifest.Manifest{}, nil, err
		}
		deps = append(deps, manifest.Dependency{
			Name: d.Name, Mode: "strict-mock", FixtureRef: d.Fixture, FixtureDigest: digest,
			MockVersion: strings.TrimSuffix(d.Fixture[strings.LastIndex(d.Fixture, "/")+1:], ".json"),
		})
		inputs[d.Name+"_responses"] = manifest.InputRecord{Status: manifest.StatusSynthetic, Source: "fixture:" + d.Fixture}
		assumptions = append(assumptions, "Hand-written fixture for "+d.Name+" (not recorded in production); unexpected or unconsumed calls fail")
	}

	repoDir := filepath.Join(env.RepoRoot, filepath.FromSlash(reg.Repository.LocalPath))
	migrations, err := repository.TreeDigest(ctx, repoDir, commit, reg.Database.MigrationsDir)
	if err != nil {
		return manifest.Manifest{}, nil, fmt.Errorf("migration checksum: %w", err)
	}
	fixtureDigest, err := fileDigest(env.RepoRoot, reg.Database.Fixture)
	if err != nil {
		return manifest.Manifest{}, nil, err
	}
	contractHash, contractVersion, err := contractInfo(env.RepoRoot, route.Contract)
	if err != nil {
		return manifest.Manifest{}, nil, err
	}
	suiteHash, err := fileDigest(env.RepoRoot, route.ProtectedSuite)
	if err != nil {
		return manifest.Manifest{}, nil, err
	}
	var holdoutHash *string
	if route.Holdouts != "" {
		h, err := fileDigest(env.RepoRoot, route.Holdouts)
		if err != nil {
			return manifest.Manifest{}, nil, err
		}
		holdoutHash = &h
	}

	captured := manifest.HTTPRequest{
		Method:   method,
		Path:     path,
		Query:    stringMap(req["query"]),
		Headers:  stringMap(req["headers"]),
		AuthRole: str(req["auth_role"]),
		Body:     body,
	}
	steps, setupNote, err := scenarioSteps(route, captured)
	if err != nil {
		return manifest.Manifest{}, nil, err
	}
	if setupNote != "" {
		inputs["scenario_setup"] = manifest.InputRecord{Status: manifest.StatusSynthetic, Required: true, OnCodePath: true, Source: "registration:" + route.Route}
		assumptions = append(assumptions, setupNote)
	}

	m := manifest.Manifest{
		SchemaVersion:      1,
		ManifestVersion:    1,
		InvestigationID:    ev.InvestigationID,
		IncidentID:         ev.IncidentID,
		PinnedOccurrenceID: ev.EventID,
		TargetTimestamp:    ev.OccurredAt.UTC().Format(time.RFC3339),
		Source: manifest.Source{
			Repository:        reg.Repository.Name,
			CommitSHA:         commit,
			PreviousCommitSHA: ev.Deployment.PreviousCommitSHA,
			DeploymentID:      ev.Deployment.ExternalID,
			EditablePaths:     reg.EditablePaths,
		},
		Runtime: manifest.Runtime{
			Language:        reg.Runtime.Language,
			ImageDigest:     ev.Deployment.ImageDigest,
			BuildProfile:    reg.Runtime.BuildProfile,
			BuildFlags:      reg.Build.Flags,
			CompilerVersion: env.CompilerVersion,
			OS:              env.OS,
			Arch:            env.Arch,
			Port:            reg.Runtime.Port,
			ReadinessPath:   reg.Runtime.ReadinessPath,
		},
		Configuration: manifest.Configuration{
			Version:        configVersion,
			Env:            reg.Env,
			FeatureFlags:   map[string]any{},
			SecretsProfile: "sandbox-only",
		},
		Database: manifest.Database{
			Engine:            reg.Database.Engine,
			EngineVersion:     reg.Database.EngineVersion,
			MigrationChecksum: migrations,
			RestoreMode:       "template_clone",
			FixtureRef:        reg.Database.Fixture,
			FixtureDigest:     fixtureDigest,
			InspectedTables:   reg.Database.InspectedTables,
		},
		Scenario: manifest.Scenario{
			ScenarioID:  "occurrence-" + ev.EventID,
			FailingStep: "s1",
			Steps:       steps,
		},
		ExpectedFailure: manifest.ExpectedFailure{StrictSignature: expectedSignature(ev, commit, operation)},
		Dependencies:    deps,
		Determinism: manifest.Determinism{
			FrozenTime: ev.OccurredAt.UTC().Format(time.RFC3339),
			RNGSeed:    env.RNGSeed,
			Locale:     "en_US",
			Timezone:   "UTC",
		},
		RedactedFields: redacted,
		Contract:       manifest.ContractRef{Route: route.Route, ContractVersion: contractVersion, ContractHash: contractHash},
		TestSets:       manifest.TestSets{ProtectedSuiteHash: suiteHash, HoldoutHash: holdoutHash},
		ExecutionPolicy: manifest.ExecutionPolicy{
			Network:        "isolated",
			TimeoutSeconds: 300,
			MemoryLimitMB:  512,
			CPUs:           1,
			PidsLimit:      sandbox.DefaultAppLimits.PIDs,
			RepeatsPerCase: 3,
			LogLimitBytes:  1 << 20,
		},
		Assumptions: assumptions,
		Provenance: map[string]string{
			"collector":         "collector.Build v1",
			"registration_hash": reg.Hash,
		},
	}
	return m, inputs, nil
}

// operationOf names the route as the registration does ("POST /api/payments"). The SDK reports
// Go ServeMux patterns, which already carry the method; older producers send only the path.
func operationOf(method, path, template string) string {
	switch {
	case template == "":
		return method + " " + path
	case strings.HasPrefix(template, method+" "):
		return template
	default:
		return method + " " + template
	}
}

func findRoute(reg project.Registration, operation string) (project.Route, bool) {
	for _, r := range reg.Routes {
		if r.Route == operation {
			return r, true
		}
	}
	return project.Route{}, false
}

// requestBody maps the stored body and the redaction record onto the manifest.
func requestBody(req map[string]any, ev Evidence, src string) (json.RawMessage, manifest.InputRecord, []manifest.RedactedField) {
	redacted := []manifest.RedactedField{}
	raw, present := req["body"]
	status := ev.Completeness["request_body"]
	if !present || raw == nil || status == manifest.StatusMissing {
		return nil, manifest.InputRecord{Status: manifest.StatusMissing, Required: true, OnCodePath: true, Source: src}, redacted
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, manifest.InputRecord{Status: manifest.StatusMissing, Required: true, OnCodePath: true, Source: src}, redacted
	}
	rec := manifest.InputRecord{Status: manifest.StatusCaptured, Required: true, OnCodePath: true, Source: src}
	altered, _ := ev.Payload["redacted_fields"].([]any)
	for _, a := range altered {
		ptr, _ := a.(string)
		rest, ok := strings.CutPrefix(ptr, "/request/body")
		if !ok {
			continue
		}
		// Ingest redaction uses scoped pseudonyms: equal inputs stay equal (§33.13).
		redacted = append(redacted, manifest.RedactedField{
			Path: "/scenario/steps/0/request/body" + rest, Method: "scoped_pseudonym", BehaviorPreserved: true,
		})
	}
	if len(redacted) > 0 {
		rec.Status = manifest.StatusRedacted
		rec.BehaviorPreserved = true
	}
	return b, rec, redacted
}

// expectedSignature is what the production failure looked like (app-reported, DEC-018).
func expectedSignature(ev Evidence, commit, operation string) replay.Signature {
	sig := replay.Signature{CommitSHA: commit, Operation: operation, AppFrames: []string{}}
	resp, _ := ev.Payload["response"].(map[string]any)
	if class := str(resp["outcome_class"]); class != "" {
		sig.OutcomeClass = class
	} else if status, ok := resp["status"].(float64); ok {
		sig.OutcomeClass = fmt.Sprintf("HTTP_%d", int(status))
	}
	e, _ := ev.Payload["error"].(map[string]any)
	sig.ErrorType = str(e["type"])
	frames, _ := e["frames"].([]any)
	for _, f := range frames {
		fr, _ := f.(map[string]any)
		if inApp, _ := fr["in_app"].(bool); !inApp {
			continue
		}
		if len(sig.AppFrames) == 0 {
			line, _ := fr["line"].(float64)
			sig.Location = replay.Location{File: str(fr["file"]), Line: int(line)}
		}
		sig.AppFrames = append(sig.AppFrames, str(fr["function"]))
	}
	return sig
}

// safeRel accepts a repo-relative slash path that stays inside the repo, on any host OS.
func safeRel(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.ContainsAny(rel, `\:`) {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func fileDigest(root, rel string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return "", fmt.Errorf("collector: read %s: %w", rel, err)
	}
	return storage.Digest(b), nil
}

func contractInfo(root, rel string) (string, int, error) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return "", 0, fmt.Errorf("collector: read contract %s: %w", rel, err)
	}
	var head struct {
		Version int `yaml:"contract_version"`
	}
	if err := yaml.Unmarshal(b, &head); err != nil || head.Version < 1 {
		return "", 0, fmt.Errorf("collector: contract %s has no valid contract_version (%v)", rel, err)
	}
	return storage.Digest(b), head.Version, nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func stringMap(v any) map[string]string {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}
