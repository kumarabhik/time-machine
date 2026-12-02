-- Human jury with logged overrides (P2-05, design §28.1, §33.17; DEC-068). Number 0011 is reserved
-- for this feature. It adds one table and changes no existing one.
--
-- A jury action is a human's comment, acceptance or rejection, with a reason, recorded against the
-- Judge's verdict of that moment. It never changes the verdict, its checks or its certificate (the
-- verdicts table is immutable already); ACCEPT and REJECT set only investigations.human_decision.
-- Rows are append-only, like the evidence ledger.
CREATE TABLE jury_actions (
    id               TEXT PRIMARY KEY,
    seq              BIGINT GENERATED ALWAYS AS IDENTITY UNIQUE,
    investigation_id TEXT NOT NULL REFERENCES investigations(id),
    verdict_id       TEXT NOT NULL REFERENCES verdicts(id),
    judge_verdict    TEXT NOT NULL CHECK (judge_verdict IN ('PROVEN', 'MITIGATED', 'GUILTY', 'UNPROVEN')),
    actor_id         TEXT NOT NULL CHECK (length(actor_id) BETWEEN 1 AND 128),
    action           TEXT NOT NULL CHECK (action IN ('COMMENT', 'ACCEPT', 'REJECT')),
    check_name       TEXT CHECK (check_name ~ '^[a-z_]{1,64}$'),
    reason           TEXT NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 2000),
    -- An override is exactly: accepting a verdict other than PROVEN, or rejecting a PROVEN one.
    overrides_judge  BOOLEAN NOT NULL,
    ledger_entry     TEXT NOT NULL,
    audit_event_id   TEXT NOT NULL,
    occurred_at      TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    CHECK (overrides_judge = ((action = 'ACCEPT' AND judge_verdict <> 'PROVEN') OR (action = 'REJECT' AND judge_verdict = 'PROVEN')))
);
CREATE INDEX jury_actions_by_investigation ON jury_actions (investigation_id, seq);

CREATE TRIGGER jury_actions_append_only
    BEFORE UPDATE OR DELETE ON jury_actions
    FOR EACH ROW EXECUTE FUNCTION tm_forbid_mutation();
