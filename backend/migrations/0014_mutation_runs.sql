-- Mutation testing of the Prosecutor's tests (design A28.4, roadmap P2-09, DEC-074).
-- One row per run. result is the completed report (baseline, every mutant, the summary); it is a
-- report about the tests and never feeds the Judge. patch_id and verdict_id name the PROVEN attempt
-- the mutants were derived from. FAILED means the run's job ended without a result (its attempts were
-- spent); the service closes such a row when the next run is asked for. No existing table changes.
CREATE TABLE mutation_runs (
    id               TEXT PRIMARY KEY,
    investigation_id TEXT NOT NULL REFERENCES investigations(id),
    patch_id         TEXT NOT NULL REFERENCES patches(id),
    verdict_id       TEXT NOT NULL REFERENCES verdicts(id),
    requested_by     TEXT NOT NULL,
    max_mutants      INTEGER NOT NULL CHECK (max_mutants BETWEEN 1 AND 6),
    status           TEXT NOT NULL DEFAULT 'RUNNING' CHECK (status IN ('RUNNING', 'COMPLETED', 'FAILED')),
    result           JSONB,
    error            TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at     TIMESTAMPTZ,
    CHECK ((status = 'RUNNING') = (completed_at IS NULL)),
    CHECK ((status = 'COMPLETED') = (result IS NOT NULL)),
    CHECK ((status = 'FAILED') = (error IS NOT NULL))
);
CREATE UNIQUE INDEX mutation_runs_one_running ON mutation_runs (investigation_id) WHERE status = 'RUNNING';
CREATE INDEX mutation_runs_by_investigation ON mutation_runs (investigation_id, created_at, id);
