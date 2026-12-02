-- P2-01 branching timelines (design A24.2, DEC-068): each branch is an explicit delta from the
-- investigation's manifest, with exactly one factor changed (a commit, or one change to the
-- captured request). Asking for the same delta twice gives the same branch.
CREATE TABLE branches (
    id                 TEXT PRIMARY KEY,
    investigation_id   TEXT NOT NULL REFERENCES investigations(id),
    parent_manifest_id TEXT NOT NULL REFERENCES replay_manifests(id),
    kind               TEXT NOT NULL CHECK (kind IN ('COMMIT', 'REQUEST_OVERRIDE')),
    label              TEXT NOT NULL CHECK (char_length(label) BETWEEN 1 AND 80),
    delta              JSONB NOT NULL,
    delta_hash         TEXT NOT NULL CHECK (delta_hash ~ '^sha256:[0-9a-f]{64}$'),
    assumptions        JSONB NOT NULL DEFAULT '[]',
    status             TEXT NOT NULL DEFAULT 'QUEUED' CHECK (status IN ('QUEUED', 'RUNNING', 'COMPLETED', 'INCOMPATIBLE', 'FAILED')),
    result             JSONB,
    fidelity           TEXT NOT NULL CHECK (fidelity IN ('HIGH', 'APPROXIMATE', 'FORENSIC')),
    sandbox_run_id     TEXT REFERENCES sandbox_runs(id),
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at       TIMESTAMPTZ,
    UNIQUE (investigation_id, delta_hash)
);
CREATE INDEX branches_by_investigation ON branches (investigation_id, created_at, id);

-- A branch's replay is a sandbox run of its own kind.
ALTER TABLE sandbox_runs DROP CONSTRAINT sandbox_runs_run_type_check;
ALTER TABLE sandbox_runs ADD CONSTRAINT sandbox_runs_run_type_check
    CHECK (run_type IN ('BASELINE', 'CANDIDATE', 'PREVIOUS_COMMIT', 'CAUSAL_EXPERIMENT', 'BRANCH'));
