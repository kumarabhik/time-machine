-- GitHub integration (P2-15 webhooks, P2-04 human-approved pull requests; design §15, §18.1, §18.2,
-- FR16; DEC-068). Number 0007 is reserved for this feature; 0006 is access control (Kiro). The two
-- touch different tables, so either may be applied first.

-- Every verified webhook delivery. Only deliveries whose signature checked out are stored, so an
-- unsigned flood cannot fill the table. The delivery ID is GitHub's X-GitHub-Delivery GUID; a
-- redelivery reuses it, which is how a replay is recognised (§18.1 "Replayed webhooks").
CREATE TABLE github_deliveries (
    delivery_id TEXT PRIMARY KEY CHECK (length(delivery_id) BETWEEN 1 AND 128),
    event       TEXT NOT NULL CHECK (length(event) BETWEEN 1 AND 64),
    repository  TEXT,
    outcome     TEXT NOT NULL CHECK (outcome IN ('PROCESSING', 'PROCESSED', 'IGNORED', 'UNKNOWN_REPOSITORY')),
    detail      TEXT,
    received_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- One row per approved pull request request, dry run or sent. Rows are never updated except to
-- record what GitHub answered for a real send.
CREATE TABLE pull_requests (
    id               TEXT PRIMARY KEY,
    project_id       TEXT NOT NULL REFERENCES projects(id),
    investigation_id TEXT NOT NULL REFERENCES investigations(id),
    patch_id         TEXT NOT NULL REFERENCES patches(id),
    requested_by     TEXT NOT NULL,
    dry_run          BOOLEAN NOT NULL,
    status           TEXT NOT NULL CHECK (status IN ('DRY_RUN', 'SENDING', 'SENT', 'FAILED')),
    repository       TEXT,
    base_commit      TEXT NOT NULL CHECK (base_commit ~ '^[0-9a-f]{40}$'),
    branch           TEXT NOT NULL,
    tree_hash        TEXT NOT NULL,
    body_sha256      TEXT NOT NULL CHECK (body_sha256 ~ '^[0-9a-f]{64}$'),
    number           INTEGER CHECK (number >= 1),
    url              TEXT,
    error            TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (dry_run = (status = 'DRY_RUN'))
);

-- At most one real pull request per patch, in flight or sent.
CREATE UNIQUE INDEX pull_requests_one_real_per_patch ON pull_requests (patch_id) WHERE status IN ('SENDING', 'SENT');
CREATE INDEX pull_requests_by_patch ON pull_requests (patch_id, created_at);
