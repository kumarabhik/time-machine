-- Human-supplied context for an investigation waiting on missing inputs (design doc §14.2,
-- §33.11, roadmap M06). Append-only: each submission is a new sequence number; the next
-- manifest version is built from the latest one. Values are redacted before they are stored
-- (§33.13) and are never treated as CAPTURED production evidence.
CREATE TABLE investigation_context (
    id                  TEXT PRIMARY KEY,
    investigation_id    TEXT NOT NULL REFERENCES investigations(id),
    sequence            INTEGER NOT NULL CHECK (sequence >= 1),
    submitted_by        TEXT NOT NULL REFERENCES users(id),
    inputs              JSONB NOT NULL,   -- {"<input name>": <redacted value>}
    redacted_fields     JSONB NOT NULL DEFAULT '[]',
    proceed_approximate BOOLEAN NOT NULL,
    manifest_version    INTEGER NOT NULL CHECK (manifest_version >= 1), -- the manifest this answers
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (investigation_id, sequence)
);
