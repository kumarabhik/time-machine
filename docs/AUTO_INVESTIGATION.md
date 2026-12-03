# Automatic incident investigation within quota (P2-14)

FR19 and the "automatic investigation within quota" alternative in the design. Built by Claude Code (CB8) on `feat/claude-bonus`. No migration.

**It is off by default.** When it's on, the API checks once a minute for **fresh incidents** and starts an investigation of each one, through the same starter the API uses for a person. A fresh incident is:
- OPEN or REOPENED,
- seen within the look-back window, and
- never investigated before.

## Switch it on (server only, never through the API)

| Setting | Default | Allowed |
|---|---|---|
| `TM_AUTO_INVESTIGATE` | `off` | `on` or `off` |
| `TM_AUTO_INVESTIGATE_USER` | none (required when on) | A user who holds `start_investigation` (developer or admin) in the incident's organization |
| `TM_AUTO_INVESTIGATE_MODE` | `reproduce_only` (no LLM spend) | `reproduce_only` or `reproduce_and_repair` |
| `TM_AUTO_INVESTIGATE_MAX_PER_HOUR` | 3 | 1 to 100, per organization |
| `TM_AUTO_INVESTIGATE_LOOKBACK_HOURS` | 24 | 1 to 168 |

Any bad value stops the API at startup.

## Rules (fail closed)

- **One try per incident.** The idempotency key is `auto:<incident>`, so concurrent sweeps can't start an incident twice. An incident that already has any investigation is never started again.
- **Only a permitted user.** The configured user must be a member of the incident's organization, with a role that holds `start_investigation`. Otherwise the sweep stops and starts nothing (`ErrNotPermitted`).
- **The quota holds under concurrency.** It's checked inside the starter's own insert transaction, under a per-organization advisory lock. A refused start writes nothing.
- **Every start is audited.** One `audit_events` row per start (`investigation.auto_start`, with the mode and quota) is written in the same transaction, and the quota is counted from these rows.
- **Visible, not configurable.** `GET /projects/{projectId}/auto-investigation` (needs `view`, 404 for another organization) reports whether it's on, the mode, the quota and the starts in the last hour. The Evaluation page shows the same.

## Evidence

Results from 2026-12-04, with the test database.

- **`backend/internal/autoinvestigate`, 7 tests:**
  - configuration: off by default, the defaults, bounds 1 and 100 accepted, 9 bad settings refused
  - off starts nothing
  - fresh incidents start oldest first, in `reproduce_only`, as the configured user, with one audit row each
  - the quota stops the third start, and an hour later the next one starts; stale, already-investigated and resolved incidents never start
  - 6 concurrent sweeps start exactly 2
  - 8 concurrent starts of different incidents start exactly the quota of 2
  - a viewer or an unknown user starts nothing and writes nothing
  - the status endpoint's values
- **`backend/internal/httpapi/autoinvestigate_test.go`:** viewer 200; another organization 404; no token and ingest 401; no POST; 501 when not wired.
- **Mutation check, 5 of 5 caught:**
  - the quota check removed
  - the lock removed (caught by the different-incidents race test)
  - the permission check removed
  - the look-back filter removed
  - the "never investigated" filter removed
