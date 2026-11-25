-- Time Machine control-plane schema, v1 (design doc §8.2, §8.3, §8.4, §28.8, §33.18).
-- v1 runs one project, one ingest token and one admin user (§32.12). Organizations, memberships
-- and RBAC tables are [P2].
-- Conventions: TEXT ids with a type prefix, TIMESTAMPTZ everywhere, enums as CHECK constraints.

-- ---------- Identity and project scope ----------
CREATE TABLE users (
    id         TEXT PRIMARY KEY,
    email      TEXT NOT NULL UNIQUE,
    name       TEXT NOT NULL,
    role       TEXT NOT NULL CHECK (role IN ('admin', 'developer', 'viewer', 'guest')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE projects (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    settings   JSONB NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Tokens are stored as SHA-256 hashes only, never in plain text.
CREATE TABLE api_tokens (
    id         TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id),
    user_id    TEXT REFERENCES users(id),
    kind       TEXT NOT NULL CHECK (kind IN ('ingest', 'admin', 'guest')),
    token_hash TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at TIMESTAMPTZ,
    CHECK ((kind = 'ingest') = (user_id IS NULL))
);

-- ---------- Source and runtime ----------
CREATE TABLE repositories (
    id             TEXT PRIMARY KEY,
    project_id     TEXT NOT NULL REFERENCES projects(id),
    provider       TEXT NOT NULL CHECK (provider IN ('local', 'github')),
    name           TEXT NOT NULL,
    location       TEXT NOT NULL,
    default_branch TEXT NOT NULL DEFAULT 'main',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (project_id, name)
);

CREATE TABLE services (
    id                TEXT PRIMARY KEY,
    project_id        TEXT NOT NULL REFERENCES projects(id),
    repository_id     TEXT NOT NULL REFERENCES repositories(id),
    name              TEXT NOT NULL,
    runtime           TEXT NOT NULL CHECK (runtime IN ('go', 'python', 'node', 'cpp')),
    registration      JSONB NOT NULL,
    registration_hash TEXT NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (project_id, name)
);

CREATE TABLE commits (
    id            TEXT PRIMARY KEY,
    repository_id TEXT NOT NULL REFERENCES repositories(id),
    sha           TEXT NOT NULL CHECK (sha ~ '^[0-9a-f]{40}$'),
    parent_sha    TEXT CHECK (parent_sha ~ '^[0-9a-f]{40}$'),
    author        TEXT NOT NULL,
    message       TEXT NOT NULL,  -- untrusted text: may contain prompt injection (§33.14)
    committed_at  TIMESTAMPTZ NOT NULL,
    UNIQUE (repository_id, sha)
);

CREATE TABLE deployments (
    id            TEXT PRIMARY KEY,
    project_id    TEXT NOT NULL REFERENCES projects(id),
    service_id    TEXT NOT NULL REFERENCES services(id),
    external_id   TEXT NOT NULL,          -- deployment_id reported by CI and the SDK
    commit_sha    TEXT NOT NULL CHECK (commit_sha ~ '^[0-9a-f]{40}$'),
    commit_id     TEXT REFERENCES commits(id),
    image_digest  TEXT CHECK (image_digest ~ '^sha256:[0-9a-f]{64}$'),
    config_ref    TEXT,
    environment   TEXT NOT NULL CHECK (environment IN ('production', 'staging', 'development')),
    deployed_at   TIMESTAMPTZ NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (service_id, external_id)
);
CREATE INDEX deployments_history ON deployments (service_id, deployed_at DESC);

-- ---------- Artifacts (local folder + content hashes in v1, §32.12) ----------
CREATE TABLE artifacts (
    id             TEXT PRIMARY KEY,
    project_id     TEXT NOT NULL REFERENCES projects(id),
    storage_key    TEXT NOT NULL,
    content_hash   TEXT NOT NULL CHECK (content_hash ~ '^sha256:[0-9a-f]{64}$'),
    media_type     TEXT NOT NULL,
    size_bytes     BIGINT NOT NULL CHECK (size_bytes >= 0),
    availability   TEXT NOT NULL DEFAULT 'available' CHECK (availability IN ('staged', 'available', 'expired', 'missing')),
    deletion_state TEXT NOT NULL DEFAULT 'none' CHECK (deletion_state IN ('none', 'scheduled', 'deleted')),
    expires_at     TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (project_id, content_hash)
);

-- Pinned artifacts cannot expire (§33.18). active pin count = rows here.
CREATE TABLE artifact_pins (
    artifact_id TEXT NOT NULL REFERENCES artifacts(id),
    holder_type TEXT NOT NULL CHECK (holder_type IN ('investigation', 'manifest', 'verdict')),
    holder_id   TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (artifact_id, holder_type, holder_id)
);

-- ---------- Telemetry ----------
CREATE TABLE events (
    id                   TEXT PRIMARY KEY,
    project_id           TEXT NOT NULL REFERENCES projects(id),
    service_id           TEXT NOT NULL REFERENCES services(id),
    deployment_id        TEXT REFERENCES deployments(id),
    deployment_external  TEXT,                -- as reported, even if not registered yet
    producer_id          TEXT NOT NULL,
    source_event_id      TEXT NOT NULL,
    event_type           TEXT NOT NULL CHECK (event_type IN ('http_request_failed', 'http_request_completed', 'business_assertion_failed')),
    schema_version       INTEGER NOT NULL,
    environment          TEXT NOT NULL CHECK (environment IN ('production', 'staging', 'development')),
    trace_id             TEXT,
    route_template       TEXT,
    error_type           TEXT,
    occurred_at          TIMESTAMPTZ NOT NULL,
    ingested_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    clock_skew           BOOLEAN NOT NULL DEFAULT false,
    payload              JSONB NOT NULL,       -- redacted event body
    payload_digest       TEXT NOT NULL CHECK (payload_digest ~ '^sha256:[0-9a-f]{64}$'),
    capture_completeness JSONB NOT NULL DEFAULT '{}',
    -- Different producers may reuse an event id (scenario S03): dedupe per producer.
    UNIQUE (project_id, producer_id, source_event_id)
);
CREATE INDEX events_timeline ON events (project_id, occurred_at DESC, id);
CREATE INDEX events_trace ON events (project_id, trace_id);

-- ---------- Incidents ----------
CREATE TABLE incidents (
    id                       TEXT PRIMARY KEY,
    project_id               TEXT NOT NULL REFERENCES projects(id),
    service_id               TEXT NOT NULL REFERENCES services(id),
    environment              TEXT NOT NULL,
    fingerprint              TEXT NOT NULL,
    fingerprint_version      INTEGER NOT NULL,
    error_type               TEXT NOT NULL,
    route_template           TEXT,
    severity                 TEXT NOT NULL CHECK (severity IN ('low', 'medium', 'high', 'critical')),
    status                   TEXT NOT NULL DEFAULT 'OPEN'
                             CHECK (status IN ('OPEN', 'ACKNOWLEDGED', 'INVESTIGATING', 'MITIGATED', 'RESOLVED', 'REOPENED')),
    first_seen               TIMESTAMPTZ NOT NULL,
    last_seen                TIMESTAMPTZ NOT NULL,
    occurrence_count         BIGINT NOT NULL DEFAULT 1 CHECK (occurrence_count >= 1),
    reopen_count             INTEGER NOT NULL DEFAULT 0 CHECK (reopen_count >= 0),
    first_seen_deployment_id TEXT REFERENCES deployments(id),
    last_seen_deployment_id  TEXT REFERENCES deployments(id),
    resolved_at              TIMESTAMPTZ,
    created_at               TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (last_seen >= first_seen),
    -- One incident per grouping fingerprint; recurrence reopens the same row (§33.10).
    UNIQUE (project_id, service_id, environment, fingerprint)
);
CREATE INDEX incidents_docket ON incidents (project_id, status, last_seen DESC);

CREATE TABLE incident_events (
    incident_id TEXT NOT NULL REFERENCES incidents(id),
    event_id    TEXT NOT NULL REFERENCES events(id),
    PRIMARY KEY (incident_id, event_id)
);

-- ---------- Investigations ----------
CREATE TABLE investigations (
    id                    TEXT PRIMARY KEY,
    incident_id           TEXT NOT NULL REFERENCES incidents(id),
    requested_by          TEXT NOT NULL REFERENCES users(id),
    session_id            TEXT,                -- guest demo session scope (§32.13)
    status                TEXT NOT NULL DEFAULT 'QUEUED' CHECK (status IN (
                              'QUEUED', 'COLLECTING_EVIDENCE', 'BUILDING_MANIFEST', 'WAITING_FOR_CONTEXT',
                              'REPRODUCING', 'ANALYZING', 'GENERATING_PATCH', 'VALIDATING', 'CANCELLING',
                              'COMPLETED', 'INCONCLUSIVE', 'UNRESOLVED', 'FAILED', 'CANCELLED')),
    version               INTEGER NOT NULL DEFAULT 1,
    mode                  TEXT NOT NULL CHECK (mode IN ('reproduce_and_repair', 'reproduce_only')),
    llm_mode              TEXT NOT NULL CHECK (llm_mode IN ('live', 'replay')),
    max_patch_attempts    INTEGER NOT NULL DEFAULT 3 CHECK (max_patch_attempts BETWEEN 1 AND 3),
    allow_approximate     BOOLEAN NOT NULL DEFAULT false,
    pinned_occurrence_id  TEXT NOT NULL REFERENCES events(id),
    evidence_snapshot_ref TEXT,
    policy_version        TEXT NOT NULL,
    idempotency_key       TEXT NOT NULL,
    request_hash          TEXT NOT NULL,
    -- Status dimensions (§33.2)
    reproduction_status   TEXT NOT NULL DEFAULT 'NOT_ATTEMPTED' CHECK (reproduction_status IN ('MATCHED', 'MISMATCHED', 'AMBIGUOUS', 'NOT_ATTEMPTED')),
    replay_fidelity       TEXT CHECK (replay_fidelity IN ('HIGH', 'APPROXIMATE', 'FORENSIC')),
    candidate_verdict     TEXT NOT NULL DEFAULT 'NOT_EVALUATED' CHECK (candidate_verdict IN ('PROVEN', 'MITIGATED', 'GUILTY', 'UNPROVEN', 'NOT_EVALUATED')),
    causal_confidence     TEXT NOT NULL DEFAULT 'NONE' CHECK (causal_confidence IN ('NONE', 'SUSPECTED', 'SUPPORTED', 'EXPERIMENTALLY_SUPPORTED')),
    infrastructure_status TEXT NOT NULL DEFAULT 'HEALTHY' CHECK (infrastructure_status IN ('HEALTHY', 'DEGRADED', 'FAILED')),
    human_decision        TEXT NOT NULL DEFAULT 'PENDING' CHECK (human_decision IN ('PENDING', 'ACCEPTED', 'REJECTED')),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at            TIMESTAMPTZ,
    completed_at          TIMESTAMPTZ,
    failure_reason        TEXT,
    UNIQUE (requested_by, idempotency_key)
);
-- One active investigation per incident (§32.9, §33.10).
CREATE UNIQUE INDEX investigations_one_active ON investigations (incident_id)
    WHERE status NOT IN ('COMPLETED', 'INCONCLUSIVE', 'UNRESOLVED', 'FAILED', 'CANCELLED');
CREATE INDEX investigations_by_incident ON investigations (incident_id, created_at DESC);

CREATE TABLE investigation_events (
    id               TEXT PRIMARY KEY,
    investigation_id TEXT NOT NULL REFERENCES investigations(id),
    sequence         BIGINT NOT NULL CHECK (sequence >= 1),
    event_type       TEXT NOT NULL,
    payload          JSONB NOT NULL,
    provenance       TEXT CHECK (provenance IN ('LIVE', 'REPLAY', 'RECORDED', 'FRESH')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (investigation_id, sequence)
);

-- ---------- Manifests (immutable once written, §2.1) ----------
CREATE TABLE replay_manifests (
    id                   TEXT PRIMARY KEY,
    investigation_id     TEXT NOT NULL REFERENCES investigations(id),
    manifest_version     INTEGER NOT NULL CHECK (manifest_version >= 1),
    content              JSONB NOT NULL,
    content_hash         TEXT NOT NULL CHECK (content_hash ~ '^sha256:[0-9a-f]{64}$'),
    fidelity             TEXT NOT NULL CHECK (fidelity IN ('HIGH', 'APPROXIMATE', 'FORENSIC')),
    input_status_json    JSONB NOT NULL,
    provenance_json      JSONB NOT NULL DEFAULT '{}',
    parent_manifest_hash TEXT,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (investigation_id, manifest_version)
);

-- ---------- Jobs (PostgreSQL-backed queue, §14.3, §33.9) ----------
CREATE TABLE jobs (
    id               TEXT PRIMARY KEY,
    investigation_id TEXT NOT NULL REFERENCES investigations(id),
    job_type         TEXT NOT NULL,
    stage_id         TEXT,
    status           TEXT NOT NULL DEFAULT 'QUEUED' CHECK (status IN ('QUEUED', 'RUNNING', 'COMPLETED', 'FAILED', 'CANCELLED')),
    worker_id        TEXT,
    attempts         INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts     INTEGER NOT NULL DEFAULT 3 CHECK (max_attempts >= 1),
    fencing_token    BIGINT NOT NULL DEFAULT 0,
    lease_until      TIMESTAMPTZ,
    next_run_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    deadline         TIMESTAMPTZ,
    retry_class      TEXT CHECK (retry_class IN ('transient', 'permanent', 'infra')),
    idempotency_key  TEXT NOT NULL UNIQUE,
    payload          JSONB NOT NULL DEFAULT '{}',
    last_error       TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX jobs_claim_queued ON jobs (next_run_at, id) WHERE status = 'QUEUED';
CREATE INDEX jobs_claim_expired ON jobs (lease_until) WHERE status = 'RUNNING';

-- ---------- Patch Court ----------
CREATE TABLE hypotheses (
    id                     TEXT PRIMARY KEY,
    investigation_id       TEXT NOT NULL REFERENCES investigations(id),
    hypothesis_key         TEXT NOT NULL,                 -- H1, H2 ...
    description            TEXT NOT NULL,
    observation            TEXT NOT NULL,
    evidence_refs          JSONB NOT NULL,
    contradicting_evidence JSONB NOT NULL DEFAULT '[]',
    experiment             JSONB NOT NULL,
    status                 TEXT NOT NULL CHECK (status IN ('SUSPECTED', 'SUPPORTED', 'EXPERIMENTALLY_SUPPORTED', 'REJECTED')),
    rank                   INTEGER,
    provenance             TEXT NOT NULL CHECK (provenance IN ('LIVE', 'REPLAY')),
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (investigation_id, hypothesis_key)
);

CREATE TABLE patches (
    id                TEXT PRIMARY KEY,
    investigation_id  TEXT NOT NULL REFERENCES investigations(id),
    attempt_number    INTEGER NOT NULL CHECK (attempt_number BETWEEN 1 AND 3),
    parent_attempt_id TEXT REFERENCES patches(id),
    base_commit       TEXT NOT NULL,
    edits             JSONB NOT NULL,
    diff_ref          TEXT,
    tree_hash         TEXT,
    patch_hash        TEXT,
    status            TEXT NOT NULL CHECK (status IN ('PROPOSED', 'REJECTED_POLICY', 'APPLIED', 'VERIFIED')),
    policy_violations JSONB NOT NULL DEFAULT '[]',
    literal_warnings  JSONB NOT NULL DEFAULT '[]',
    provenance        TEXT NOT NULL CHECK (provenance IN ('LIVE', 'REPLAY', 'GOLDEN')),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (investigation_id, attempt_number)
);

CREATE TABLE sandbox_runs (
    id                  TEXT PRIMARY KEY,
    manifest_id         TEXT NOT NULL REFERENCES replay_manifests(id),
    patch_id            TEXT REFERENCES patches(id),
    attempt_id          TEXT,
    generation          INTEGER NOT NULL DEFAULT 1,
    run_type            TEXT NOT NULL CHECK (run_type IN ('BASELINE', 'CANDIDATE', 'PREVIOUS_COMMIT', 'CAUSAL_EXPERIMENT')),
    status              TEXT NOT NULL DEFAULT 'QUEUED' CHECK (status IN (
                            'QUEUED', 'PROVISIONING', 'RESTORING', 'STARTING', 'READY', 'REPLAYING',
                            'COLLECTING_RESULTS', 'CLEANING', 'CLEANUP_PENDING', 'COMPLETED', 'FAILED')),
    worker_id           TEXT,
    fencing_token       BIGINT,
    commit_sha          TEXT,
    actual_image_digest TEXT,
    outcome             JSONB,
    resource_usage      JSONB,
    started_at          TIMESTAMPTZ,
    expires_at          TIMESTAMPTZ,
    completed_at        TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE replay_results (
    id                  TEXT PRIMARY KEY,
    sandbox_run_id      TEXT NOT NULL REFERENCES sandbox_runs(id),
    expected_outcome    JSONB NOT NULL,
    actual_outcome      JSONB NOT NULL,
    outcome_class       TEXT NOT NULL,
    failure_signature   JSONB,
    reproduction_status TEXT NOT NULL CHECK (reproduction_status IN ('MATCHED', 'MISMATCHED', 'AMBIGUOUS', 'NOT_ATTEMPTED')),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Frozen per investigation: no patch_id (§33.18).
CREATE TABLE prosecutor_tests (
    id               TEXT PRIMARY KEY,
    investigation_id TEXT NOT NULL REFERENCES investigations(id),
    case_id          TEXT NOT NULL,
    case_json        JSONB NOT NULL,
    visibility       TEXT NOT NULL CHECK (visibility IN ('visible', 'holdout')),
    status           TEXT NOT NULL CHECK (status IN ('accepted', 'rejected')),
    reject_reason    TEXT,
    contract_rule    TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (investigation_id, case_id),
    CHECK ((status = 'rejected') = (reject_reason IS NOT NULL))
);

CREATE TABLE test_executions (
    id               TEXT PRIMARY KEY,
    run_id           TEXT NOT NULL REFERENCES sandbox_runs(id),
    suite            TEXT NOT NULL CHECK (suite IN ('replay', 'protected', 'adversarial', 'holdout', 'experiment')),
    case_id          TEXT NOT NULL,
    repeat_no        INTEGER NOT NULL CHECK (repeat_no BETWEEN 1 AND 3),
    outcome_class    TEXT NOT NULL,
    state            TEXT NOT NULL CHECK (state IN ('PASS', 'FAIL', 'MISSING', 'ERROR')),
    failures         JSONB NOT NULL DEFAULT '[]',
    observations_ref TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (run_id, suite, case_id, repeat_no)
);

CREATE TABLE verification_policies (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL CHECK (name IN ('full', 'visible-only')),
    version         TEXT NOT NULL,
    contract_hash   TEXT NOT NULL,
    required_checks JSONB NOT NULL,
    immutable       BOOLEAN NOT NULL DEFAULT true,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (name, version, contract_hash)
);

CREATE TABLE verdicts (
    id                 TEXT PRIMARY KEY,
    investigation_id   TEXT NOT NULL REFERENCES investigations(id),
    patch_id           TEXT REFERENCES patches(id),
    attempt_number     INTEGER NOT NULL CHECK (attempt_number BETWEEN 0 AND 3),
    verdict            TEXT NOT NULL CHECK (verdict IN ('PROVEN', 'MITIGATED', 'GUILTY', 'UNPROVEN', 'NOT_EVALUATED')),
    policy_id          TEXT NOT NULL REFERENCES verification_policies(id),
    checks_json        JSONB NOT NULL,
    manifest_hash      TEXT NOT NULL,
    patch_hash         TEXT,
    test_set_hash      TEXT NOT NULL,
    observation_hashes JSONB NOT NULL DEFAULT '[]',
    document           JSONB NOT NULL,   -- full verdict.schema.json document
    issued_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (investigation_id, attempt_number)
);

-- Append-only (§33.17): enforced by the trigger below.
CREATE TABLE evidence_ledger (
    id               TEXT PRIMARY KEY,
    investigation_id TEXT NOT NULL REFERENCES investigations(id),
    entry_key        TEXT NOT NULL CHECK (entry_key ~ '^E[0-9]{3,}$'),
    source           TEXT NOT NULL,
    expected         TEXT,
    observed         TEXT,
    run_id           TEXT REFERENCES sandbox_runs(id),
    digest           TEXT,
    result           TEXT NOT NULL CHECK (result IN ('PASS', 'FAIL', 'MISSING', 'ERROR', 'INFO')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (investigation_id, entry_key)
);

CREATE TABLE reports (
    id                  TEXT PRIMARY KEY,
    investigation_id    TEXT NOT NULL UNIQUE REFERENCES investigations(id),
    root_cause          TEXT,
    reproduction_status TEXT NOT NULL,
    validation_status   TEXT NOT NULL,
    certificate         JSONB,
    report_ref          TEXT,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Global budget with atomic reservations (§33.15).
CREATE TABLE budget_reservations (
    id               TEXT PRIMARY KEY,
    investigation_id TEXT REFERENCES investigations(id),   -- NULL = global/session scope
    scope            TEXT NOT NULL CHECK (scope IN ('investigation', 'session', 'global')),
    scope_key        TEXT NOT NULL,
    resource         TEXT NOT NULL CHECK (resource IN ('patch_attempts', 'causal_experiments', 'adversarial_cases',
                                                       'agent_calls', 'wall_clock_seconds', 'sandboxes', 'tokens', 'spend_usd')),
    amount           NUMERIC NOT NULL CHECK (amount > 0),
    state            TEXT NOT NULL CHECK (state IN ('reserved', 'used', 'uncertain', 'released')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX budget_by_scope ON budget_reservations (scope, scope_key, resource) WHERE state <> 'released';

CREATE TABLE audit_events (
    id            TEXT PRIMARY KEY,
    project_id    TEXT REFERENCES projects(id),
    actor_id      TEXT,
    action        TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id   TEXT,
    metadata      JSONB NOT NULL DEFAULT '{}',
    occurred_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ---------- Integrity triggers ----------
CREATE FUNCTION tm_forbid_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION '% on % is not allowed: rows are immutable', TG_OP, TG_TABLE_NAME
        USING ERRCODE = 'restrict_violation';
END;
$$;

CREATE TRIGGER evidence_ledger_append_only
    BEFORE UPDATE OR DELETE ON evidence_ledger
    FOR EACH ROW EXECUTE FUNCTION tm_forbid_mutation();

CREATE TRIGGER replay_manifests_immutable
    BEFORE UPDATE OR DELETE ON replay_manifests
    FOR EACH ROW EXECUTE FUNCTION tm_forbid_mutation();

CREATE TRIGGER verdicts_immutable
    BEFORE UPDATE OR DELETE ON verdicts
    FOR EACH ROW EXECUTE FUNCTION tm_forbid_mutation();
