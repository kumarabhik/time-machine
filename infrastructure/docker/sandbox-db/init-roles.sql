-- Roles on the sandbox database server (design doc §33.7, §33.8).
-- app:       what the application under test connects as. Limited connections and a statement
--            timeout so a patched app cannot hang or exhaust the server.
-- inspector: the trusted DB row inspector. Read-only, separate credentials, never given to the guest.
-- Local demo passwords only; never used outside the sandbox network.

CREATE ROLE app LOGIN PASSWORD 'app' CONNECTION LIMIT 100;
ALTER ROLE app SET statement_timeout = '5s';
ALTER ROLE app SET idle_in_transaction_session_timeout = '10s';

CREATE ROLE inspector LOGIN PASSWORD 'inspector' CONNECTION LIMIT 50;
ALTER ROLE inspector SET default_transaction_read_only = on;

-- Run roles may connect only to their own clone (S03, ERR-025). PostgreSQL grants CONNECT to
-- PUBLIC by default; a run role on template1 could plant objects in every future database.
-- Fixture templates are revoked by the worker (sandbox.Cloner.Harden) when they are created.
REVOKE CONNECT ON DATABASE postgres FROM PUBLIC;
REVOKE CONNECT ON DATABASE sandbox FROM PUBLIC;
REVOKE CONNECT ON DATABASE template1 FROM PUBLIC;
