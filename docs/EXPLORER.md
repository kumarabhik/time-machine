# Explorer: dependency graph and trace correlation (P2-12, P2-16)

FR17 and §6.1. Built by Claude Code (CB6, CB7) on `feat/claude-bonus`. Read-only, with no migration. In the courtroom UI it's the **Explorer** page (`/explorer`, in the main navigation).

## Dependency graph (P2-12)

`GET /projects/{projectId}/dependency-graph`

For each service of the project, the graph shows:
- **Routes:** the service's registered routes.
- **Declared dependencies:** each dependency's operations and their `METHOD /path`, from the service's registration.
- **Observed calls:** what the **trusted mock recorder** counted in the project's stored sandbox runs, including replays, experiments, trials, branches and bisects.

**Rules:**
- **Not observed:** production traffic. The graph shows only what sandbox runs recorded.
- **Undeclared calls:** an operation that was called but isn't declared is shown, marked **UNDECLARED**, never hidden. The strict mock refuses it inside a sandbox, so it is evidence of a problem.
- **Never called:** a declared operation that was never called is shown with 0 calls.
- **No registration:** a service without one shows no routes or dependencies.

## Trace correlation (P2-16)

`GET /projects/{projectId}/traces?limit=1..100` lists recent traces, newest first. `GET /projects/{projectId}/traces/{traceId}` returns one trace.

**The data:** the SDKs report the W3C trace ID from the `traceparent` header, and ingestion stores it per event (`events.trace_id`, indexed by project and trace).

**What you get:**
- **The list:** each trace with its event count, failure count, services and incidents.
- **One trace:** every stored event of that trace, across the project's services, in the producers' reported time order. An event whose producer's clock disagreed with ingestion is flagged as clock skew.

**What it won't do:**
- **No call tree:** span links aren't stored, so the order is a timeline, not a tree of calls.
- **Only this project:** a trace that also passed through another project's services shows only this project's events. Another project's events with the same trace ID never appear.

## Errors

| Case | Status |
|---|---|
| A project that isn't the caller's | 404 |
| A trace with no event in this project | 404 |
| A trace ID that isn't 32 lowercase hex characters | 400 |
| `limit` outside 1 to 100 | 400 (router); the handler checks it too |

## Evidence

Results from 2026-12-04, with the test database.

- **`backend/internal/explorer`, 5 tests:**
  - the graph: summed calls, a declared operation never called, an undeclared dependency, a run without a recording, another project's runs excluded
  - an empty project
  - a trace across two services, with another project's event under the same trace ID excluded and an event in two incidents counted once
  - unknown and malformed trace IDs
  - recent traces, including the limit bounds 0, 1, -1, 100 and 101
- **`backend/internal/httpapi/explorer_test.go`:** events ingested through the real API with a shared trace ID; viewer access; 404 for another organization on all three endpoints; 400 and 404 cases; 501 when not wired.
- **Mutation check, 4 of 4 caught:**
  - a trace showing another project's events
  - an undeclared dependency hidden
  - the trace handler skipping the project check
  - the limit bound removed
- **Frontend:** `frontend/src/features/explorer`, 5 tests.
