-- Hash-linked evidence ledger (design A33.17, roadmap P2-28).
-- Each new entry stores the hash of the entry before it (prev_hash) and its own hash, which covers
-- prev_hash. Rows written before this migration keep NULL in both columns: they are never rewritten
-- (the append-only trigger would refuse it anyway) and are reported as legacy by the verifier.
-- The chain's first entry is bound to them: its prev_hash is a digest of those legacy rows.
ALTER TABLE evidence_ledger
    ADD COLUMN prev_hash  TEXT CHECK (prev_hash  ~ '^sha256:[0-9a-f]{64}$'),
    ADD COLUMN entry_hash TEXT CHECK (entry_hash ~ '^sha256:[0-9a-f]{64}$'),
    ADD CONSTRAINT evidence_ledger_chain_pair CHECK ((prev_hash IS NULL) = (entry_hash IS NULL));

-- One parent per entry: a second entry on the same parent would fork the chain.
CREATE UNIQUE INDEX evidence_ledger_one_child ON evidence_ledger (investigation_id, prev_hash);
CREATE UNIQUE INDEX evidence_ledger_entry_hash ON evidence_ledger (entry_hash);
