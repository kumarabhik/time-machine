-- L02 guest demo (design §32.13, DEC-063): one session per browser. A guest's investigations carry
-- its session (investigations.session_id, 0001). Reset starts a new session and deletes nothing, so
-- an old session is only marked reset.
CREATE TABLE demo_sessions (
    id         TEXT PRIMARY KEY CHECK (id ~ '^ses_[0-9a-f]{32}$'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    reset_at   TIMESTAMPTZ
);

ALTER TABLE investigations
    ADD CONSTRAINT investigations_session_fk FOREIGN KEY (session_id) REFERENCES demo_sessions(id);

-- The rate limits count a session's starts in the last hour and all guest starts in the last hour.
CREATE INDEX investigations_by_session ON investigations (session_id, created_at) WHERE session_id IS NOT NULL;
