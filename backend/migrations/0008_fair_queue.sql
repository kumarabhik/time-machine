-- P2-23 (design §14.3, DEC-068): several workers share the queue fairly across organizations, and
-- an organization runs at most max_running_jobs jobs at once. 4 leaves room for the guest demo's 2
-- active runs (DEC-063) plus an admin's.
ALTER TABLE organizations
    ADD COLUMN max_running_jobs INTEGER NOT NULL DEFAULT 4 CHECK (max_running_jobs BETWEEN 1 AND 1000);

-- The claim counts running jobs per organization; this index serves it.
CREATE INDEX jobs_running ON jobs (investigation_id) WHERE status = 'RUNNING';
