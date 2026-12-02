-- P2-08 flaky-failure repeated trials (design FR32, §35.3, §35.4; DEC-067). 0011 is reserved for
-- Claude Code's CB3. Two new tables; no existing table changes, so the order with 0011 does not matter.

-- One row per trial. result is the completed trial's summary (classification, k of n with its
-- interval, infrastructure errors, statement); it never feeds the Judge.
CREATE TABLE reproduction_trials (
    id               TEXT PRIMARY KEY,
    investigation_id TEXT NOT NULL REFERENCES investigations(id),
    manifest_id      TEXT NOT NULL REFERENCES replay_manifests(id),
    requested_by     TEXT NOT NULL,
    runs_requested   INTEGER NOT NULL CHECK (runs_requested BETWEEN 2 AND 10),
    status           TEXT NOT NULL DEFAULT 'RUNNING' CHECK (status IN ('RUNNING', 'COMPLETED')),
    result           JSONB,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at     TIMESTAMPTZ,
    CHECK ((status = 'RUNNING') = (completed_at IS NULL)),
    CHECK ((status = 'COMPLETED') = (result IS NOT NULL))
);
CREATE UNIQUE INDEX reproduction_trials_one_running ON reproduction_trials (investigation_id) WHERE status = 'RUNNING';
CREATE INDEX reproduction_trials_by_investigation ON reproduction_trials (investigation_id, created_at, id);

-- One row per finished run, written by the run's job in its completion transaction (job_id and
-- fencing_token name the lease). ERROR means the run produced no observation.
CREATE TABLE reproduction_trial_runs (
    trial_id       TEXT NOT NULL REFERENCES reproduction_trials(id),
    run_no         INTEGER NOT NULL CHECK (run_no BETWEEN 1 AND 10),
    status         TEXT NOT NULL CHECK (status IN ('MATCHED', 'MISMATCHED', 'AMBIGUOUS', 'ERROR')),
    reason         TEXT NOT NULL,
    outcome_class  TEXT,
    signature_hash TEXT CHECK (signature_hash ~ '^sha256:[0-9a-f]{64}$'),
    duration_ms    BIGINT CHECK (duration_ms >= 0),
    job_id         TEXT NOT NULL REFERENCES jobs(id),
    fencing_token  BIGINT NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (trial_id, run_no),
    CHECK ((status = 'ERROR') = (signature_hash IS NULL))
);
