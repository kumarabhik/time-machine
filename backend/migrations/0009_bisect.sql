-- Git bisect replay (P2-03, design §24.1; DEC-068). Number 0009 is reserved for this feature. It adds
-- two tables and changes no existing one, so it applies in any order with 0006, 0008 and 0010.

-- At most one bisect per investigation that is not FAILED (an infrastructure failure may be started
-- again); the newest is the one read back. commits is the first-parent range from the good commit (index 0) to
-- the incident's commit (last index); the search only ever tests commits inside it.
CREATE TABLE bisects (
    id               TEXT PRIMARY KEY,
    investigation_id TEXT NOT NULL REFERENCES investigations(id),
    requested_by     TEXT NOT NULL,
    status           TEXT NOT NULL CHECK (status IN ('RUNNING', 'FOUND', 'INCONCLUSIVE', 'FAILED')),
    good_commit      TEXT NOT NULL CHECK (good_commit ~ '^[0-9a-f]{40}$'),
    bad_commit       TEXT NOT NULL CHECK (bad_commit ~ '^[0-9a-f]{40}$' AND bad_commit <> good_commit),
    commits          JSONB NOT NULL CHECK (jsonb_typeof(commits) = 'array' AND jsonb_array_length(commits) BETWEEN 2 AND 256),
    repeats          INTEGER NOT NULL CHECK (repeats BETWEEN 1 AND 3),
    step_count       INTEGER NOT NULL DEFAULT 0 CHECK (step_count >= 0),
    last_good_commit TEXT CHECK (last_good_commit ~ '^[0-9a-f]{40}$'),
    first_bad_commit TEXT CHECK (first_bad_commit ~ '^[0-9a-f]{40}$'),
    candidates       JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(candidates) = 'array'),
    reason           TEXT,
    assumptions      JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(assumptions) = 'array'),
    evidence_hash    TEXT CHECK (evidence_hash ~ '^sha256:[0-9a-f]{64}$'),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at     TIMESTAMPTZ,
    -- FOUND names both ends of the boundary; only a finished bisect has a completion time.
    CHECK (status <> 'FOUND' OR (last_good_commit IS NOT NULL AND first_bad_commit IS NOT NULL)),
    CHECK ((status = 'RUNNING') = (completed_at IS NULL))
);
CREATE UNIQUE INDEX bisects_one_per_investigation ON bisects (investigation_id) WHERE status <> 'FAILED';

-- One row per tested commit, in the order tested. Written by the step's job inside its completion
-- transaction, so job_id and fencing_token name the lease that produced it.
CREATE TABLE bisect_steps (
    bisect_id     TEXT NOT NULL REFERENCES bisects(id),
    step          INTEGER NOT NULL CHECK (step BETWEEN 1 AND 32),
    commit_sha    TEXT NOT NULL CHECK (commit_sha ~ '^[0-9a-f]{40}$'),
    position      INTEGER NOT NULL CHECK (position BETWEEN 0 AND 255),
    outcome       TEXT NOT NULL CHECK (outcome IN ('PASS', 'FAIL', 'OTHER_FAILURE', 'INCOMPATIBLE', 'FLAKY')),
    reason        TEXT NOT NULL,
    runs          JSONB NOT NULL CHECK (jsonb_typeof(runs) = 'array'),
    evidence_hash TEXT NOT NULL CHECK (evidence_hash ~ '^sha256:[0-9a-f]{64}$'),
    job_id        TEXT NOT NULL REFERENCES jobs(id),
    fencing_token BIGINT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (bisect_id, step),
    UNIQUE (bisect_id, commit_sha)
);
