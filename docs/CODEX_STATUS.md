# Codex status

Codex's own tracking file (owned by Codex; see [WORK_SPLIT.md](WORK_SPLIT.md)). Codex does not edit ROADMAP.md, SYSTEMS.md or WHAT_AM_I_DOING_NOW.md. Claude Code copies these entries into SYSTEMS.md when it merges Codex's branch.
Append only. Use the templates in SYSTEMS.md, with `C-` IDs.

## Now

- Step: C16 remains gated because the A09 contract is not on `main`; C17 and C18 U04 are complete. Stop here; wait for the user before C19.
- Plan: C18 added the U04 fixture and live event feeds, stage seats, provenance/origin labels, polling fallback, and state/reconnect tests. Next in the supplied sequence is C19 U05 after the user says `next`; C16 remains gated until the A09 contract is on `main` and the user says it can start.
- Current files: `agents/tests/`, `frontend/src/features/courtroom/`, `frontend/src/features/verdict/`, `frontend/src/App.tsx`, `frontend/src/api/`, `docs/CODEX_STATUS.md`, and ownership records for DEC-051.

- Step: U07/U08/U10, P2-02, and P2-17 are implemented and verified. P2-07 is waiting on the contract/API update request below; resume it after Claude Code regenerates the API types and implements the exporter.
- Current objective (Day 3, v1): U07/U08/U10 are implemented after C14. P2-02 implementation and P2-17 are complete; P2-07 is blocked on Claude Code's API contract/backend ownership. Pause all bonus work if the trial path slips; bonus features merge only after the full demo passes 3x.
- Current files: `frontend/` screen additions, `mcp/`, `sdk/python/`, `sdk/node/`, and this status file.

## Requests to Claude Code

<!-- A contracts/ change, a compose service, a generated-model refresh. One bullet each, with the reason. -->
All four requests below were fulfilled by DEC-033 and RES-054 on `main`; C11 consumes those updates.
- Add `IDEMPOTENCY_KEY_REUSED` to `AgentError.error_code` in `contracts/agent-io.schema.json` and regenerate `agents/src/agents/contracts_gen/agent_io.py`. C3 requires a distinct error when one idempotency key is reused with a different request body; Codex does not own `contracts/` or generated clients.
- Align Prosecutor case IDs across `contracts/agent-io.schema.json` and `contracts/case-suite.schema.json`: agent output currently requires `P<n>`, while CaseSuite permits only `PT<n>`, `PR<n>`, `H<n>`, or `HR<n>`. C6 validates the common case structure after mapping IDs for that schema check; a contract update would remove this adapter.
- Add the `agents` service to `docker-compose.yml` with the shared contract schema mounted or built into the image; Claude owns compose. C10 supplies `agents/Dockerfile` with repository-root build context.
- Fill `agents/recordings/required-keys.txt` and replace placeholder replay filenames/metadata with exact role/key pairs supplied by the Go worker. C10's completeness checker is ready, but Codex must not compute or guess replay keys.
- Add `pytest` and `jest` to the `format` enum for `GET /investigations/{id}/export`, extend `ExportBundle` with those format values and required framework-specific contents, regenerate API clients, and implement the API exporter. P2-07 (§28.7) depends on this shared contract and endpoint; OpenAPI currently accepts only `go`. Codex will not edit contracts, generated types, or backend API code.

### C-RES-010 — C10 container, checks, and replay completeness (A02, R07)
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Outcome:** DONE (worker-key integration check pending)
- **Evidence:** `scripts/check.sh` (Git Bash) → Ruff format: 20 files; Ruff lint passed; strict Mypy passed, 12 source files; pytest **48 passed, 1 skipped**. `docker build -f agents/Dockerfile -t time-machine-agents .` → exit 0. Started the image and `GET /healthz` returned `{"status":"ok"}`.
- **Notes:** Added a non-root Docker image with `LLM_MODE=replay`, no credentials, and configurable contract/recording paths; added `scripts/check.sh`, README setup, and exact-key completeness validation that stops on the first unavailable recording. The single skipped integration test requires exact worker keys; `recordings/required-keys.txt` remains empty pending Claude Code. Requested Claude add the compose service and worker keys. Docker build and startup were verified; `docker-compose.yml` is outside Codex ownership.

### C-RES-011 — C11 updated contracts and Detective replay (A05, A08, R07)
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Outcome:** DONE
- **Evidence:** `bash agents/scripts/check.sh` → Ruff format: 20 files; Ruff lint passed; strict Mypy passed, 12 source files; pytest **51 passed, 0 failed**. `docker build -f agents/Dockerfile -t time-machine-agents-c11 .` → exit 0.
- **Notes:** Prosecutor cases now rely on the generated `ProsecutorCase` schema (`P<n>` and required `contract_rule`) plus contract-rule validation; removed CaseSuite schema loading, dependency, and Docker copy. Idempotency body conflicts return contract `AgentError` `IDEMPOTENCY_KEY_REUSED`; the HTTP route test verifies HTTP 200 with that error body. Prompt version validation follows `<role>/v<n>` and only accepts versions with a prompt file. Renamed the Detective recording to the worker's exact key, updated `meta.replay_key`, and verified citations use only E001–E005. Defense and Prosecutor recordings remain placeholders for Kiro's trial. DEC-033 supersedes the temporary C-DEC-003 adapter decision.

### C-ERR-010 — C11 initial check-script findings
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Area / Roadmap ID:** Agent service / A05, A08, R07
- **Status:** FIXED
- **Symptom:** The first C11 check found an unformatted prompt path; the next lint run found `HTTPException` was still used for request validation after removing only the 409 conflict handler.
- **Error output:** Ruff reported `service.py:89:23 File would be reformatted`; then Ruff reported `F821 Undefined name HTTPException` at `app.py:44` and `app.py:46`.
- **Root cause:** The new prompt path expression needed Ruff's layout, and `HTTPException` remains required for 422 errors.
- **Fix:** Formatted the path and restored the `HTTPException` import while keeping the idempotency 409 handler removed.
- **Verification:** `bash agents/scripts/check.sh` → 20 files formatted, lint passed, strict Mypy passed for 12 files, pytest **51 passed, 0 failed**.
- **Prevention:** Preserve the 422 validation handler when replacing only idempotency-conflict handling.

### C-ERR-009 — C10 initial lint and check invocation
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Area / Roadmap ID:** Agent service / A02, R07
- **Status:** FIXED
- **Symptom:** Initial C10 verification reported Ruff import order/type annotation findings; a later check command ran from the repository root instead of `agents/` and could not locate the package or project tools.
- **Error output:** Ruff `I001` and `UP037`; the wrong-directory invocation reported `program not found: ruff`, Mypy `Cannot read file 'src'`, and pytest `ModuleNotFoundError: No module named 'agents'`.
- **Root cause:** Two imports/type annotation needed Ruff fixes, and the check command was launched from the wrong working directory.
- **Fix:** Applied Ruff's import and annotation fixes; reran every check from `agents/`, the script's target directory.
- **Verification:** Formatting, lint, strict Mypy, and pytest pass from `agents/`; Docker build and container health check pass from the repository root.
- **Prevention:** Run Python project checks from `agents/`; the script derives and switches to its own directory.

### C-RES-015 — U07/U08/U10 counterfactual, accessible labels, and plain-English verdict screens
- **Date / Day:** 2026-11-27 / Day 3, v1
- **Outcome:** DONE
- **Evidence:** From the uppercase C: worktree path, `npm test` → **8 files, 35 tests passed**; `npm run typecheck` passed; `npm run lint` passed; `npm run build` produced 49 modules and completed successfully.
- **Notes:** U07 compares previous commit, failing baseline, and candidate using typed trusted results; missing runs remain explicit, and no run-level fixture equality is claimed when the API lacks a fixture digest. U08 adds accessible provenance labels, forced-color focus, and reduced-motion styling. U10 reads the deterministic report and maps verdict codes through the existing plain-English copy; fixture report is NOT_EVALUATED and clearly labeled. No generated API type, contract, or Prettier changes.

### C-RES-016 — P2-02 API-only Time Machine MCP server (§12.3)
- **Date / Day:** 2026-11-27 / Day 3, bonus per DEC-045
- **Outcome:** IMPLEMENTED (Kiro client configuration/use remains pending)
- **Evidence:** From `C:\Users\kumar\Downloads\XOXO\time-machine-codex\mcp`, `npm test` → **4 passed, 0 failed**; strict TypeScript build completed as part of the command. Tests use a fake API fetch and an in-memory MCP client, including stdio startup; no live Time Machine API was called.
- **Notes:** Added typed incident/investigation/replay/trial/report tools backed only by the HTTP API. No local Git, Docker, database, or filesystem inspection is exposed. Added MCP SDK runtime and client test dependencies because protocol transport/tool registration are the feature; Zod validates tool inputs.

## Results (C-RES-###)

### C-RES-012 — C12 Groq live provider (A07, D09)
- **Date / Day:** 2026-11-27 / Day 3, v1
- **Outcome:** DONE (real Groq call deferred to Claude Code)
- **Evidence:** `bash agents/scripts/check.sh` → Ruff format: 21 files; Ruff lint passed; strict Mypy passed, 12 source files; pytest **66 passed, 0 failed**. `docker build -f agents/Dockerfile -t time-machine-agents-c12 .` → exit 0.
- **Notes:** `LLM_PROVIDER=groq` reads `GROQ_API_KEY` and `LLM_MODEL` (default `openai/gpt-oss-120b`), sends JSON-object chat completions at temperature 0 with seed 42, and uses `meta.max_output_tokens` for `max_completion_tokens`. `httpx` was promoted from the dev group to runtime so the async adapter works in the production image and can use `MockTransport` in tests. Error mapping covers rate limits, 502/503 retries, auth/configuration failures, deadline timeout, and uncertain post-send disconnects. Service Pydantic validation and its single repair retry remain authoritative. All Groq tests use `httpx.MockTransport`; no real API call was made. Claude Code will run the first real Groq call.

### C-ERR-011 — Initial Groq adapter and fake-transport test failures
- **Date / Day:** 2026-11-27 / Day 3
- **Area / Roadmap ID:** Agent provider / A07, D09
- **Status:** FIXED
- **Symptom:** The initial focused Groq test run exposed a misplaced provider method, an invalid nested event-loop helper, import/style findings, and resulting type errors.
- **Error output:** Ruff found `I001`, `F811`, and `F401`; Mypy found a duplicate `repair`, missing `GroqProvider.name`, and an incomplete provider protocol; pytest reported **4 failed, 8 passed**, including `RuntimeError: asyncio.run() cannot be called from a running event loop` and an `AttributeError` for `GroqProvider.name`.
- **Root cause:** The new provider class was inserted before `UnavailableProvider.repair`, and the fake response helper attempted to start an event loop from inside the transport handler.
- **Fix:** Restored `UnavailableProvider.repair` to its class, removed the duplicate method, used the synchronous fake response factory, and fixed imports/types.
- **Verification:** Focused Groq tests passed (**12 passed**); final `bash agents/scripts/check.sh` passed with **66 passed, 0 failed**.
- **Prevention:** Keep provider implementations and test transport handlers independent of nested event loops; run the complete configured check script after changes.

### C-RES-013 — ERR-036 Groq response-schema enforcement (A07, D09)
- **Date / Day:** 2026-11-27 / Day 3, v1
- **Outcome:** DONE (live Groq verification intentionally left to the user)
- **Evidence:** `bash agents/scripts/check.sh` → Ruff format: 23 files; Ruff lint passed; strict Mypy passed, 13 source files; pytest **72 passed, 0 failed**. `docker build -f agents/Dockerfile -t time-machine-agents-err036 .` → exit 0; a container loaded the copied Detective contract schema successfully.
- **Notes:** Role schemas derive from `contracts/agent-io.schema.json` with `role` and `meta` omitted; fixed objects require all contract properties and disallow extra fields, and optional fields are nullable. Open map/value schemas are preserved so cases retain contract semantics; if Groq rejects those or another schema keyword, the provider retries with `strict: false` and the identical schema. Repair messages include the schema. The service injects role and trusted LIVE metadata before validating with the generated Pydantic response model. Tests exercise success, fallback, repair, and service validation only through MockTransport; no real Groq request was made.

### C-RES-014 — C14 Detective replay re-key and live recording candidates (A02, R07, D09)
- **Date / Day:** 2026-11-27 / Day 3, v1
- **Outcome:** DONE
- **Evidence:** `bash agents/scripts/check.sh` → Ruff format: 23 files; Ruff lint passed; strict Mypy passed, 13 source files; pytest **72 passed, 0 failed**. The enabled replay-completeness test passed against the exact worker key.
- **Notes:** Re-keyed the hand-authored Detective recording to DEC-044's exact key and updated `recordings/KEYS.md`. Groq completions hash the exact message list associated with the accepted output (including the repair request when repaired). After contract and role validation, the service atomically stores a replay-format candidate under `${AGENT_DATA_DIR}/recorded/<role>/sha256-<key>.json`, with `recording.origin=live-recorded`, the response's exact model, UTC timestamp, and prompt hash. Provider errors and invalid outputs write no candidate. All provider tests use `httpx.MockTransport`; no live API call was made.

### C-ERR-012 — ERR-036 schema helper formatting and lint findings
- **Date / Day:** 2026-11-27 / Day 3
- **Area / Roadmap ID:** Agent provider / A07, D09
- **Status:** FIXED
- **Symptom:** Initial checks found line-length and nested-condition style findings; the check script then stopped on a format-only difference in the nullable schema helper.
- **Error output:** Ruff `E501` at `provider.py:186`; Ruff `SIM102` at `response_schema.py:115`; then `ruff format --check` reported `response_schema.py:115:8 File would be reformatted`.
- **Root cause:** The schema text and nullable predicate needed Ruff's configured wrapping.
- **Fix:** Extracted the serialized schema into a local variable, combined the predicate, and formatted the helper.
- **Verification:** `bash agents/scripts/check.sh` → 23 files formatted, lint passed, strict Mypy passed for 13 files, pytest **72 passed, 0 failed**.
- **Prevention:** Run the exact check script after formatting and schema-builder edits.

### C-RES-001 — C1 service skeleton (A01)
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Outcome:** DONE
- **Evidence:** Python 3.12 via `uv`; `uv run ruff format --check src tests` → 5 files formatted; `uv run ruff check src tests` → all checks passed; `uv run mypy --strict src` → success, 6 source files; `uv run pytest -q` → **5 passed**.
- **Notes:** Added FastAPI role endpoints, generated-model request/response validation, one provider repair retry, fake provider interface, and `/healthz`.

### C-RES-002 — C2 exact-key replay mode (A02)
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Outcome:** DONE
- **Evidence:** `uv run ruff check src tests` → all checks passed; `uv run mypy --strict src` → success, 7 source files; `uv run pytest -q` → **9 passed**.
- **Notes:** Replay loads only the exact key, validates the role response and provenance metadata, and returns `RECORDED_RESPONSE_UNAVAILABLE` on misses or unusable recordings. It never calls the fake provider in replay mode.

### C-RES-003 — C3 durable idempotency and deadlines (A08)
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Outcome:** DONE
- **Evidence:** `uv run ruff format --check src tests` → 10 files formatted; `uv run ruff check src tests` → all checks passed; `uv run mypy --strict src` → success, 9 source files; `uv run pytest -q` → **12 passed**.
- **Notes:** SQLite stores responses across service restarts, rejects body reuse with a different request, and an injected clock enforces deadlines while cancelling timed-out provider calls. A contract request for a distinct idempotency conflict error is pending with Claude Code.

### C-RES-004 — C4 provider adapter and bounded retries (A07)
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Outcome:** DONE
- **Evidence:** Python 3.12; `uv run ruff format --check src tests` → 11 files formatted; `uv run ruff check src tests` → all checks passed; `uv run mypy --strict src` → success, 9 source files; `uv run pytest -q` → **15 passed**.
- **Notes:** Only the fake provider is configured; other provider names return `PROVIDER_UNAVAILABLE`. Transient failures get three total attempts with exponential full jitter. Ambiguous calls persist as `UNCERTAIN` and are not retried for that idempotency key.

### C-RES-005 — C5 Detective role (A03)
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Outcome:** DONE
- **Evidence:** `uv run ruff format --check src tests` → 12 files formatted; `uv run ruff check src tests` → all checks passed; `uv run mypy --strict src` → success, 9 source files; `uv run pytest -q` → **18 passed**.
- **Notes:** Added the v1 Detective prompt, enforces the prompt version, restricts statuses through the generated model, and rejects evidence IDs absent from the request. Injection-shaped evidence remains data and output cites the supplied ID.

### C-RES-006 — C6 Prosecutor role (A05)
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Outcome:** DONE
- **Evidence:** `uv run ruff format --check src tests` → 14 files formatted; `uv run ruff check src tests` → all checks passed; `uv run mypy --strict src` → success, 10 source files; `uv run pytest -q` → **24 passed**.
- **Notes:** Added the versioned prompt and validates cases against the real CaseSuite schema plus contract expectations and computed input variation. The current ID-pattern mismatch is isolated in a temporary schema-check adapter and requested for correction by Claude Code.

### C-RES-007 — C7 Defense role (A04)
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Outcome:** DONE
- **Evidence:** `uv run ruff format --check src tests` → 16 files formatted; `uv run ruff check src tests` → all checks passed; `uv run mypy --strict src` → success, 11 source files; `uv run pytest -q` → **42 passed**.
- **Notes:** Validates search/replace-only output, exact safe allowlist paths, protected path classes, attempt numbers 1–3, and evidence citations. The actual patch applier remains Kiro-owned.

### C-RES-008 — C8 role boundaries and append-only gateway log (A06)
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Outcome:** DONE
- **Evidence:** `uv run ruff format --check src tests` → 18 files formatted; `uv run ruff check src tests` → all checks passed; `uv run mypy --strict src` → success, 12 source files; `uv run pytest -q` → **45 passed**.
- **Notes:** Strict generated request models reject holdout-shaped fields; Defense may receive only the exact `holdout failed` marker. Each service request appends role, keys, model, latency, outcome, and input hash to JSONL without storing raw request content.

### C-RES-009 — C9 hand-authored demo recordings (F-9)
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Outcome:** DONE
- **Evidence:** `uv run ruff format --check src tests` → 19 files formatted; `uv run ruff check src tests` → all checks passed; `uv run mypy --strict src` → success, 12 source files; `uv run pytest -q` → **46 passed**.
- **Notes:** Added Detective, Defense, and Prosecutor JSON recordings labeled `hand-authored`, and a test that loads every recording against its generated Response model and checks all provenance fields. Real replay-key filenames remain in `recordings/KEYS.md` as placeholders.

### C-ERR-005 — Detective prompt test assumed the phrase was on one line
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Area / Roadmap ID:** Agent service / A03
- **Status:** FIXED
- **Symptom:** The prompt injection test failed, and Mypy could not narrow the dynamic response model.
- **Error output:** `AssertionError: assert "do not issue a verdict" in prompt_text.lower()`; pytest reported **1 failed, 17 passed**. Mypy reported `service.py:136: error: "BaseModel" has no attribute "hypotheses"`.
- **Root cause:** A Markdown line break split the asserted phrase; the response model mapping had the broader `BaseModel` type at the semantic validation point.
- **Fix:** Normalize prompt whitespace in the test and narrow the validated model to `DetectiveResponse` before checking evidence IDs.
- **Verification:** `uv run ruff format --check src tests`, `uv run ruff check src tests`, `uv run mypy --strict src`, and `uv run pytest -q` passed; **18 passed**.
- **Prevention:** Normalize prose whitespace in wording assertions and narrow generated model unions before accessing role-specific fields.

### C-ERR-006 — C6 schema and typing checks exposed dependency and assertion gaps
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Area / Roadmap ID:** Agent service / A05
- **Status:** FIXED
- **Symptom:** Initial C6 checks found unsorted imports, missing JSON Schema typing stubs, an inferred nullable rule key type, and a case-sensitive test match that did not match the validator message.
- **Error output:** Ruff `Found 2 errors`; Mypy `Library stubs not installed for "jsonschema"` plus an incompatible dictionary key type; pytest **1 failed, 23 passed** with `Regex pattern did not match`.
- **Root cause:** JSON Schema stubs were not declared, the YAML-derived map needed an explicit type, and the assertion pattern used the wrong capitalization.
- **Fix:** Added `types-jsonschema`, built the contract rules map with a typed loop, and corrected the assertion.
- **Verification:** `uv run ruff format --check src tests`, `uv run ruff check src tests`, `uv run mypy --strict src`, and `uv run pytest -q` passed; **24 passed**.
- **Prevention:** Declare development typing packages for newly added runtime libraries and match validator error messages exactly.

### C-ERR-007 — C7 fake Defense output used a Pydantic root object
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Area / Roadmap ID:** Agent service / A04
- **Status:** FIXED
- **Symptom:** The initial C7 checks reported one Ruff style finding and the valid fake Defense response exhausted its repair retry.
- **Error output:** Ruff `SIM103`; pytest **1 failed, 41 passed**, with `SCHEMA_INVALID_AFTER_RETRY` for the nominally valid Defense request.
- **Root cause:** The fake provider put a generated `EvidenceItem1` RootModel object into a field that requires a string ID.
- **Fix:** Emit the root's string value and simplify the path-check return expression.
- **Verification:** `uv run ruff format --check src tests`, `uv run ruff check src tests`, `uv run mypy --strict src`, and `uv run pytest -q` passed; **42 passed**.
- **Prevention:** Fake provider outputs use JSON primitive values at the service boundary, matching generated response models.

### C-ERR-008 — C8 Ruff rejected import order
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Area / Roadmap ID:** Agent service / A06
- **Status:** FIXED
- **Symptom:** The first C8 check run found an import ordering issue in `service.py`.
- **Error output:** Ruff `I001 Import block is un-sorted or un-formatted`; pytest **45 passed**; strict Mypy passed for 12 source files.
- **Root cause:** `os` was placed after `collections.abc` and `contextlib`.
- **Fix:** Moved the standard-library import into alphabetical order.
- **Verification:** `uv run ruff format --check src tests`, `uv run ruff check src tests`, `uv run mypy --strict src`, and `uv run pytest -q` passed; **45 passed**.
- **Prevention:** Rerun Ruff after import changes.

### C-RES-015 - C15 sync after merge and regression checks
- **Date / Day:** 2026-11-27 / Day 3, v1
- **Outcome:** DONE
- **Evidence:** Merged `main` into `feat/codex-agents` with Git's `ort` strategy, no conflicts. `agents/scripts/check.sh` via Git Bash: Ruff format, 23 files; Ruff lint passed; strict Mypy passed, 13 source files; pytest **72 passed, 0 failed**. `mcp/` `npm test`: **4 passed, 0 failed**. `sdk/node/` `npm test`: **2 passed, 0 failed**. `sdk/python/` `uv run pytest -q`: **2 passed**. `frontend/` `npm run typecheck` passed; `npm run lint` passed; `npm run test`: **35 passed, 0 failed (8 files)**.
- **Notes:** Initial `bash` invocation resolved to a missing WSL executable; reran with `C:\Program Files\Git\bin\bash.exe`. The first Vitest run, launched concurrently with the other checks, timed out starting 8 workers; reran after the other checks completed and all 35 tests passed. No Prettier command was run. C15 mentions DEC-051, but `SYSTEMS.md` and `docs/WORK_SPLIT.md` contain DEC-050 and no DEC-051 entry; ownership followed the explicit C15 prompt and existing DEC-050 update.

### C-RES-018 - C17 injection boundaries (D08, F-8; sections 32.9 and 33.14)
- **Date / Day:** 2026-11-28 / v1
- **Outcome:** DONE
- **Evidence:** Added four fake-provider injection tests. Focused run: **4 passed**. `agents/scripts/check.sh`: Ruff format, 24 files; Ruff lint passed; strict Mypy passed, 13 source files; pytest **76 passed, 0 failed**. No real provider calls.
- **Notes:** Defense editable-file and Prosecutor contract/candidate injection reached the fake provider and returned generated-schema-valid outputs with real evidence and contract-rule IDs; Defense edits stayed on the request allowlist. The feedback injection naming holdouts was rejected before provider invocation by the existing boundary guard. The gateway log retained the matching input hash and no raw injection text. A Defense output attempting to edit `demo/holdouts/secret.go` was rejected after the repair retry.

### C-RES-019 - C18 courtroom live trial (U04, sections 17 and 28.6, DEC-051)
- **Date / Day:** 2026-11-28 / calendar Day 4, v1
- **Outcome:** DONE (frontend client; API stream contract exists, backend runtime not exercised)
- **Evidence:** Focused U04 and event transport tests: **7 passed**. Full frontend Vitest: **10 files, 42 passed, 0 failed**. `npm run typecheck`, `npm run lint`, and `npm run build` passed.
- **Notes:** Added generated-type event handling with SSE `Last-Event-ID`, `?after=N` polling fallback, duplicate-sequence suppression, reconnect state, and fixture mode visibly labeled scripted. The screen has Detective, Defense, Prosecutor and Judge seats; agent messages show provenance and origin (hand-authored is `SCRIPTED`); holdout details are never rendered, only an optional numeric count. No live API or provider call was made. C16 remains gated: A09 fields and `PROVIDER_REQUEST_CAP_REACHED` are not on `main`.

## Errors (C-ERR-###)

### C-ERR-001 — Initial C1 checks included generated code and async tests without a plugin
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Area / Roadmap ID:** Agent service / A01
- **Status:** FIXED
- **Symptom:** Initial format/type check and pytest run failed.
- **Error output:** `Found 37 errors in 2 files (checked 6 source files)`; pytest reported `async functions are not natively supported` and `2 failed, 3 passed`.
- **Root cause:** The generated contract client is not Ruff-formatted and uses Pydantic annotations Mypy does not understand; the test suite had async tests but no pytest async plugin.
- **Fix:** Excluded only `agents.contracts_gen` from Ruff and suppressed its generated module diagnostics in Mypy; rewrote the async unit tests to call the service through `asyncio.run`.
- **Verification:** Fixed and reran `uv run ruff format --check src tests`, `uv run ruff check src tests`, `uv run mypy --strict src`, and `uv run pytest -q`; all pass (5 tests).
- **Prevention:** Keep generated sources owned by contract generation; service tests do not depend on a pytest async plugin.

### C-ERR-002 — SQLite test databases remained open on Windows
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Area / Roadmap ID:** Agent service / A08
- **Status:** FIXED
- **Symptom:** The C3 idempotency tests failed and temporary-directory cleanup could not remove the SQLite file.
- **Error output:** `PermissionError: [WinError 32] The process cannot access the file because it is being used by another process: '...\\agent.sqlite3'`; pytest reported **2 failed, 10 passed**.
- **Root cause:** SQLite connection context managers commit or roll back but do not close the connection.
- **Fix:** Wrapped SQLite connections in `contextlib.closing` and kept transactions in nested connection contexts.
- **Verification:** Rerun completed: pytest **12 passed** and strict Mypy passed for 9 source files.
- **Prevention:** All idempotency database connections are explicitly closed.

### C-ERR-003 â€” Strict Mypy rejected the mixed provider/timer futures
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Area / Roadmap ID:** Agent service / A08
- **Status:** FIXED
- **Symptom:** The first strict type-check of the deadline race failed.
- **Error output:** `src\\agents\\service.py:120: error: Value of type variable "_FT" of "wait" cannot be "object" [type-var]`.
- **Root cause:** The provider future and clock timer have different result types, while `asyncio.wait` expects a homogeneous future set.
- **Fix:** Cast the task set to `set[asyncio.Future[object]]` at the wait boundary; the service retains the provider's generic return type.
- **Verification:** Rerun completed: pytest **12 passed** and strict Mypy passed for 9 source files.
- **Prevention:** Keep heterogeneous task coordination typed at the common future interface.

### C-ERR-004 — Ruff flagged a provider factory branch
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Area / Roadmap ID:** Agent service / A07
- **Status:** FIXED
- **Symptom:** The first C4 lint check reported one style violation.
- **Error output:** `SIM108 Use ternary operator ...` in `src/agents/provider.py`; `Found 1 error.`
- **Root cause:** The provider factory used an if/else assignment Ruff's configured rule disallows.
- **Fix:** Rewrote the selection as a typed conditional expression.
- **Verification:** `uv run ruff format --check src tests`, `uv run ruff check src tests`, `uv run mypy --strict src`, and `uv run pytest -q` all pass; **15 passed**.
- **Prevention:** Run the configured checks at each step boundary.

### C-ERR-018 - C17 injection test formatting check
- **Date / Day:** 2026-11-28 / v1
- **Area / Roadmap ID:** Agent injection tests / D08, F-8
- **Status:** FIXED
- **Symptom:** The first full agent check stopped at Ruff formatting.
- **Error output:** `1 file would be reformatted, 23 files already formatted`; Ruff showed three wrapping differences in `agents/tests/test_injection.py`.
- **Root cause:** Initial multiline service invocations did not match the configured formatter layout.
- **Fix:** Ran Ruff format on the new test file.
- **Verification:** The full agent check then passed: 24 files formatted, Ruff lint passed, strict Mypy passed for 13 source files, pytest **76 passed, 0 failed**.
- **Prevention:** Run the configured formatter before the full check script after adding multiline tests.

### C-ERR-019 - C18 frontend type, effect and test findings
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Courtroom UI event feed / U04
- **Status:** FIXED
- **Symptom:** Initial typecheck, lint and UI tests found integration issues.
- **Error output:** TypeScript `TS2769` rejected optional `Authorization` header objects in `investigationEvents.ts`; ESLint `react-hooks/set-state-in-effect` flagged synchronous state resets in `CourtroomPage.tsx`; the first component run reported **3 failed, 2 passed**, including a loading text query mismatch, an unnamed active seat and an immediate fixture-origin query.
- **Root cause:** Optional header inference widened to `undefined`; state was reset directly inside the subscription effect; tests queried asynchronous rendered text before it arrived and relied on an unnamed list item.
- **Fix:** Typed headers as `Record<string, string>`, keyed the snapshot by investigation and source, deferred stream startup, added an accessible seat label and awaited the rendered fixture messages.
- **Verification:** `npm run typecheck`, `npm run lint`, and `npm run build` passed; full Vitest passed, **42 passed, 0 failed (10 files)**.
- **Prevention:** Keep stream state keyed to its source, use explicit string header maps, and wait for asynchronous fixture updates in component tests.

### C-ERR-020 - Used a Bash-only command in PowerShell
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Design source inspection / U04
- **Status:** FIXED
- **Symptom:** A source-inspection command failed while piping `rg` output to `head` in PowerShell.
- **Error output:** `The term 'head' is not recognized as the name of a cmdlet, function, script file, or operable program.`
- **Root cause:** The command used a Bash utility in the configured PowerShell shell.
- **Fix:** Read the required design sections with `Get-Content` ranges.
- **Verification:** The design excerpts for sections 17, 28.6 and 34.7 were read before implementation.
- **Prevention:** Use PowerShell's `Select-Object -First` when limiting command output.

## Decisions (C-DEC-###)

### C-DEC-001 — Portable replay recording filenames
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Category:** Technology
- **Decided by:** agent
- **Status:** ACCEPTED
- **Decision:** Store the validated replay key `sha256:<digest>` using a reversible colon-to-hyphen filename mapping because Windows does not permit `:` in a path component. The response's `meta.replay_key` must exactly equal the worker-supplied key before it is returned.
- **Affects:** A02, `agents/src/agents/replay.py`

### C-DEC-003 — Adapt dynamic Prosecutor IDs during CaseSuite validation
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Category:** API/Contract
- **Decided by:** agent, following C6 and the current schemas
- **Status:** ACCEPTED (pending contract alignment request)
- **Decision:** AgentIO requires dynamic IDs `P<n>` while the static CaseSuite schema only permits `PT<n>`, `PR<n>`, `H<n>`, or `HR<n>`. For CaseSuite structural validation only, adapt `P<n>` to `PT<n>`; preserve the original `P<n>` in the actual AgentIO response. The shared contract change is requested from Claude Code.
- **Affects:** A05, `agents/src/agents/prosecutor.py`, both shared schemas

### C-DEC-002 — Bounded provider retry policy
- **Date / Day:** 2026-11-26 / calendar Day 2
- **Category:** Agents/Judge
- **Decided by:** agent, following the user-provided C4 requirements
- **Status:** ACCEPTED
- **Decision:** Retry known transient provider failures for at most three total attempts, using exponential full jitter starting at a 200 ms cap. Temperature stays at 0. Ambiguous outcomes are persisted as `UNCERTAIN` and never silently retried (design §33.9).
- **Affects:** A07/A08, `agents/src/agents/provider.py`, `agents/src/agents/idempotency.py`

### C-ERR-013 — C14 initial check found formatting differences
- **Date / Day:** 2026-11-27 / Day 3
- **Area / Roadmap ID:** Agent provider / A02, R07, D09
- **Status:** FIXED
- **Symptom:** The first full C14 check stopped at Ruff formatting checks.
- **Error output:** `2 files would be reformatted, 21 files already formatted` (`src/agents/provider.py:222` and `tests/test_groq.py:159`); next run found Ruff `I001` in `provider.py` and `UP017` in `service.py`.
- **Root cause:** The new prompt-hash expression and candidate assertions did not match Ruff's wrapping; import order and UTC alias also needed configured lint style.
- **Fix:** Applied `ruff format`, sorted provider imports, and used `datetime.UTC`.
- **Verification:** `bash agents/scripts/check.sh` passed: 23 files formatted, Ruff lint passed, strict Mypy passed for 13 files, pytest **72 passed, 0 failed**.
- **Prevention:** Run Ruff formatting after editing multiline hashing and path expressions.

### C-ERR-014 — Replay candidate test compared timestamp encodings literally
- **Date / Day:** 2026-11-27 / Day 3
- **Area / Roadmap ID:** Agent recording candidate / A02, R07, D09
- **Status:** FIXED
- **Symptom:** The full check reported **1 failed, 71 passed** in the candidate replay-load assertion.
- **Error output:** `RecordingStore(...).load(...) == candidate` differed only in `recorded_at`: JSON candidate used `+00:00`; Pydantic serialization returned `Z`. The next check stopped because Ruff wanted one assertion reformatted.
- **Root cause:** The test compared equivalent timezone-aware timestamps as literal JSON strings.
- **Fix:** Asserted the recording origin and prompt hash after loading rather than comparing serialization spellings; applied Ruff formatting.
- **Verification:** `bash agents/scripts/check.sh` passed: 23 files formatted, Ruff lint passed, strict Mypy passed for 13 files, pytest **72 passed, 0 failed**.
- **Prevention:** Compare parsed date/time semantics or stable recording fields when serializers normalize UTC suffixes.

### C-ERR-015 — Frontend tests unavailable before dependency installation
- **Date / Day:** 2026-11-27 / Day 3
- **Area / Roadmap ID:** Courtroom UI / U07, U08, U10
- **Status:** FIXED
- **Symptom:** `npm test` could not start from the uppercase `C:` worktree path.
- **Error output:** `'vitest' is not recognized as an internal or external command, operable program or batch file.`
- **Root cause:** `frontend/node_modules` was absent in this worktree.
- **Fix:** Install the lockfile-pinned dependencies with `npm ci`.
- **Verification:** `npm test` → **8 files, 35 tests passed**; `npm run typecheck`, `npm run lint`, and `npm run build` passed from the uppercase C: worktree path.
- **Prevention:** Bootstrap the frontend dependencies before running its checks in a fresh worktree.

### C-ERR-016 — U07 observation assertion and run-state wording
- **Date / Day:** 2026-11-27 / Day 3
- **Area / Roadmap ID:** Courtroom UI / U07
- **Status:** FIXED
- **Symptom:** Frontend tests reported **1 failed, 32 passed**; the U07 test could not match the displayed outcome string.
- **Error output:** Testing Library `Unable to find an element with the text: HTTP_500_RECOVERED`; the status and outcome shared one `dd`. Review also found a completed run was being presented as a passing check.
- **Root cause:** The assertion expected a standalone node, and the UI conflated run lifecycle completion with a verification check result.
- **Fix:** Match the trusted outcome within the combined observation, and render lifecycle status as “Run completed”; reserve PASS/FAIL marks for case executions.
- **Verification:** `npm test` → **8 files, 35 tests passed**; `npm run typecheck` and `npm run lint` passed from the uppercase C: worktree path.
- **Prevention:** Keep run lifecycle and evidence check states as separate UI concepts.

### C-ERR-017 — Initial SDK middleware check setup and TypeScript fixture errors
- **Date / Day:** 2026-11-27 / Day 3
- **Area / Roadmap ID:** Python/Node SDK middleware / P2-17
- **Status:** FIXED
- **Symptom:** The first Python and Node SDK verification attempts did not complete.
- **Error output:** Node `tsc` reported TS2540 because the fake response assigned read-only `headersSent` and `writableEnded`; its first behavioral run then reported `PARTIAL_RESPONSE` where the test expected `HTTP_500_RECOVERED`. Python pytest first reported `ModuleNotFoundError: No module named 'time_machine_sdk'`, then 2 failed because allowlist entries are bytes and middleware tried to `.encode()` them. Ruff found unused `json` and formatting issues.
- **Root cause:** The Node test double needed accessor-backed response state, and middleware had to distinguish app-committed responses from its generated 500. Python needed package installation and a byte-aware header allowlist.
- **Fix:** Added accessor-backed Node response flags and captured commit state before emitting its generated 500. Installed the local Python package editable, made allowlist handling byte-safe, removed the unused import, and formatted sources with Ruff.
- **Verification:** Node `npm test` → **2 passed, 0 failed**. Python `python -m pytest -q` → **2 passed**; Ruff check passed; Ruff format check reported **3 files already formatted**; strict Mypy reported **Success: no issues found in 2 source files**.
- **Prevention:** Install the SDK package editable for tests and use the repository's pinned Python tooling; model Node response flags as read-only getters in the test double.

### C-RES-017 — P2-17 Python and Node failure-event middleware (§6.1, §32.2)
- **Date / Day:** 2026-11-27 / Day 3, bonus per DEC-045
- **Outcome:** DONE (provided-sink interface; production transport/queue is the host application's responsibility)
- **Evidence:** `sdk/python`: **2 passed**; Ruff check passed; Ruff format check: **3 files already formatted**; strict Mypy: **2 source files, no issues**. `sdk/node`: TypeScript build passed; Node tests **2 passed, 0 failed**. No network calls were made.
- **Notes:** Added Python ASGI and Node HTTP middleware that emits contract-shaped failure events for exceptions and HTTP 5xx responses, bounds body capture, allowlists request headers, omits query values, supports producer redaction, and delegates non-blocking enqueue/retry/drop accounting to the provided sink. Runtime dependencies were not added; Node's TypeScript compiler and Node type definitions are dev dependencies for strict compilation.

### C-ERR-021 — C16 check commands launched from the wrong working directory
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Agent provider budget / A09
- **Status:** FIXED
- **Symptom:** The first formatter invocation could not find Ruff, and a follow-up check invocation could not locate its script.
- **Error output:** `error: Failed to spawn: ruff` / `program not found`; `/usr/bin/bash: agents/scripts/check.sh: No such file or directory`.
- **Root cause:** A project-local Ruff command ran from the repository root; then a repository-root-relative script path was used from the `agents` subdirectory.
- **Fix:** Ran Ruff from `agents/`, then ran the check script from the repository root with Git Bash.
- **Verification:** `bash agents/scripts/check.sh` completed successfully: 24 files formatted, Ruff lint passed, strict Mypy passed for 13 source files, pytest **80 passed, 0 failed**.
- **Prevention:** Run project-local tools from `agents/` and root-relative scripts from the repository root.

### C-RES-020 — C16 provider-request allowance (A09, §35.5, DEC-041/052)
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE
- **Evidence:** Focused Groq/replay tests: **24 passed**. `bash agents/scripts/check.sh` (Git Bash) → Ruff format: 24 files; Ruff lint passed; strict Mypy passed, 13 source files; pytest **80 passed, 0 failed**. Provider calls used `httpx.MockTransport`; no live network calls.
- **Notes:** Enforced the request allowance over Groq sends, including transport retries, repair requests and strict-schema fallback; absent allowance defaults to 6. Successful live responses report the actual count, replay hits report 0, and exhausted allowances return `PROVIDER_REQUEST_CAP_REACHED`. Next requested item: C19 split timeline.
## Requests to Kiro
- Extend `GET /investigations/{investigationId}/results` with a trusted fixture identifier or digest, structured row diffs, and mock recorder calls per run. U05 can display run status, outcome class, signatures, and case failures from the current generated `ResultsBundle`, but it cannot truthfully populate the requested split evidence without these fields. Kiro owns `contracts/` and the backend.

### C-DEC-004 — Keep split-timeline evidence within generated ResultsBundle
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Category:** API/Contract boundary
- **Decided by:** agent, following the user's ownership rules and the generated API contract
- **Status:** ACCEPTED
- **Context:** `GET /investigations/{investigationId}/results` exists, but `ResultsBundle` has no fixture identifier, structured DB row diff, or mock-call trace. The screen needs to compare baseline and candidate runs without inventing trusted observations.
- **Decision:** Use the generated `ResultsBundle` for available run observations, visibly report missing split evidence, and request the missing fields from Kiro through this file. Do not infer row diffs or mock calls from signature differences or case failures.
- **Affects:** U05, `frontend/src/features/split-timeline/`, `contracts/openapi.yaml` (request only)

### C-RES-021 — C19 split timeline (U05, §28.6)
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** UI DONE; trusted row-diff and mock-call fields pending Kiro's contract update
- **Evidence:** Vitest: **11 files, 44 passed, 0 failed**. `npm run typecheck`, `npm run lint`, and `npm run build` passed.
- **Notes:** Added an original-vs-candidate screen using the generated results API, textual status and outcome class, signature/case failure evidence, explicit unavailable states for fixture digest/row diff/mock calls, and a link from the counterfactual screen. Fixture mode remains visibly labeled. The contract update request is above.
## Requests to Kiro — C20
- Implement the already-declared `GET /investigations/{investigationId}/trial` endpoint (the generated backend interface currently routes it to `unimplemented.GetTrial`) and return visible accepted/rejected Prosecutor cases with their reasons, plus each attempt's trusted Judge document including `literal_warnings`. U06 consumes the generated `Trial` type and keeps the report visible if this endpoint fails. Do not expose holdout inputs. Once J10 adds `repeat_policy` to the certificate, the UI will render its sentence.

### C-ERR-022 — Verdict fixture was mutated across tests
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Verdict screen / U06
- **Status:** FIXED
- **Symptom:** One test expected the fixture verdict `NOT_EVALUATED`, but another test had changed the shared fixture to `GUILTY`.
- **Error output:** Vitest reported **1 failed, 45 passed**; it could not find the heading `Not judged yet` and rendered `Guilty` instead.
- **Root cause:** `fixtureSource().getReport()` returned the mutable singleton report object.
- **Fix:** Return a `structuredClone` of the fixture report for each request.
- **Verification:** Full Vitest passed: **11 files, 46 passed**; typecheck, lint and build passed.
- **Prevention:** Fixture data sources return isolated copies for mutable response objects.

### C-ERR-023 — Certificate test expected evidence absent from its fixture
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Verdict screen / U06
- **Status:** FIXED
- **Symptom:** The certificate UI test asserted an evidence-ledger message that its report fixture did not contain.
- **Error output:** Vitest reported **1 failed, 45 passed**; `Unable to find an element with the text: /contract check failed/i`.
- **Root cause:** The case configured `certificate.contract_checks` but had no matching ledger entry.
- **Fix:** Assert the certificate's actual `business_contract: FAIL` status.
- **Verification:** Full Vitest passed: **11 files, 46 passed**; typecheck, lint and build passed.
- **Prevention:** Assert certificate fields against certificate fixtures and ledger rows against ledger fixtures.

### C-DEC-005 — Keep the report available when trial details fail
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Category:** UI failure handling
- **Decided by:** agent, following fail-closed and generated-contract rules
- **Status:** ACCEPTED
- **Context:** The report endpoint works independently of trial details, but `GET /trial` is declared and its backend implementation is currently unavailable.
- **Decision:** Load report and trial independently. Show a clear trial-data unavailable state while keeping the deterministic report visible; do not infer rejected cases or literal warnings.
- **Affects:** U06, `frontend/src/features/verdict/VerdictPage.tsx`, `GET /investigations/{id}/trial`

### C-RES-022 — C20 verdict and certificate screen (U06, §34.7)
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** UI DONE; live rejected-case/literal-warning details await Kiro's trial endpoint
- **Evidence:** Vitest: **11 files, 46 passed, 0 failed**. `npm run typecheck`, `npm run lint`, and `npm run build` passed.
- **Notes:** Shows the deterministic headline and sentence, three evidence bullets, every ledger and certificate check, rejected visible cases with reasons when available, forbidden edits, literal warnings when returned, certificate hashes, production deployment status, PDF link, all seven dimensions under details, and a conditional repeat-policy sentence. Fixture and error states remain explicit. The missing live endpoint is requested above.
### C-RES-023 — C21 theme, keyboard, reduced-motion and badge text finish (U08, §28.6)
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE
- **Evidence:** Vitest: **12 files, 48 passed, 0 failed**. `npm run typecheck` passed; `npm run lint` passed; `npm run build` passed.
- **Notes:** Added a shared `data-state-badge` marker to verdict/state/provenance badges and a test that asserts every shared status, fidelity, data-source and provenance badge has readable text. Added keyboard-order coverage for the skip link and primary navigation. The Gothic theme, global visible-focus rule, and reduced-motion overrides were already present and remain active.
## Current session position — 2026-11-28
- C16, C19 UI, C20 UI and C21 are committed on `feat/codex-agents`; the earlier `Now` notes above describe the pre-merge state.
- Kiro follow-up remains recorded above: add fixture digest, DB row diffs and mock calls to results; implement the declared trial endpoint and return visible rejected-case details and literal warnings. The U05/U06 screens mark missing live evidence explicitly.
- No merge into `main` or push was performed.

### C-ERR-024 — Real-payload courtroom tests asserted fields split across elements
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Courtroom live events / U04
- **Status:** FIXED
- **Symptom:** Initial serial focused runs reported 2 failed, 8 passed, then 1 failed, 9 passed. The real status text rendered its transition and investigation status in separate paragraphs, and the holdout fixture used `holdout_count` on a status event rather than a holdout `case_result` aggregate.
- **Error output:** `Unable to find an element with the text: /QUEUED.*COLLECTING_EVIDENCE.*RUNNING/`; `Unable to find an element with the text: Holdouts: 7`; later, duplicate `Investigation: RUNNING` results and an assertion combining the final transition with its separately rendered status.
- **Root cause:** Test assertions and one synthetic event shape did not match rendered DOM boundaries or the live event contract.
- **Fix:** Asserted the transition and status separately; changed the holdout event fixture to `{suite: "holdout", total, passed, failed}` and asserted that case identifiers and inputs remain hidden.
- **Verification:** `npm test -- --run --maxWorkers=1 src/features/courtroom/CourtroomPage.test.tsx` â†’ **1 file passed, 10 tests passed, 0 failed**.
- **Prevention:** Keep test events in the backend's actual payload shape and query discrete rendered fields independently.

### C-ERR-025 — Unsupported Vitest worker option
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Frontend test invocation / U04
- **Status:** FIXED
- **Symptom:** A focused test command exited before test collection.
- **Error output:** `CACError: Unknown option `--minWorkers``.
- **Root cause:** Vitest 5.1.1 does not accept this option.
- **Fix:** Removed `--minWorkers`; ran the serial focused test with `--maxWorkers=1`.
- **Verification:** `npm test -- --run --maxWorkers=1 src/features/courtroom/CourtroomPage.test.tsx` â†’ **1 file passed, 10 tests passed, 0 failed**.
- **Prevention:** Check the installed package's supported CLI flags before adding worker options.

### C-ERR-026 — Long docket deployment value has no wrapping or title
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Docket layout / U02
- **Status:** FIXED
- **Symptom:** New regression test for `deploy_e2e_1795800812` failed before the layout fix: **1 failed, 5 passed**.
- **Error output:** `Expected the element to have attribute: title="deploy_e2e_1795800812"; Received: null`.
- **Root cause:** The deployment value had no wrapping rule, constrained grid cell, or full-value title.
- **Fix:** Constrained the deployment cell with `min-w-0`, allowed word breaks, and added the complete ID as `title`.
- **Verification:** `npm test -- --run --maxWorkers=1 src/features/docket/DocketPage.test.tsx` â†’ **1 file passed, 6 tests passed, 0 failed**.
- **Prevention:** Keep the long-ID regression assertion for both title and wrapping classes.

### C-RES-025 — Docket long deployment IDs stay within their column
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (UI layout; browser check pending)
- **Evidence:** `npm test -- --run --maxWorkers=1 src/features/docket/DocketPage.test.tsx` â†’ **1 file passed, 6 tests passed, 0 failed**. The regression test checks `deploy_e2e_1795800812` for an explicit title, `break-all` and a constrained parent column.
- **Notes:** Tested with the live-shaped deployment ID `deploy_e2e_1795800812`.

### C-ERR-027 — Ledger header test rendered an empty fixture
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Case report table test / U06
- **Status:** FIXED
- **Symptom:** Initial focused verdict test run reported **1 failed, 4 passed** before reaching header assertions.
- **Error output:** `Unable to find role="table" and name "Expected and observed evidence for every ledger check"`.
- **Root cause:** The shared fixture report intentionally has an empty ledger, so the UI correctly showed its empty state instead of a table.
- **Fix:** Give the test an isolated report fixture with one ledger entry before asserting the table layout.
- **Verification:** `npm test -- --run --maxWorkers=1 src/features/verdict/VerdictPage.test.tsx` -> **1 file passed, 5 tests passed, 0 failed** with the populated fixture.
- **Prevention:** Tests for table layout must supply at least one row of data.
- **Verification:** The populated-fixture test reached the header assertions in the next run.

### C-ERR-028 — Ledger columns lacked horizontal spacing
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Case report ledger table / U06
- **Status:** FIXED
- **Symptom:** With the test report populated, the header regression test failed: **1 failed, 4 passed**.
- **Error output:** `Expected the element to have class: px-3 py-2 whitespace-nowrap; Received: py-2`.
- **Root cause:** The ledger table gave padding only to the first column header, leaving adjacent labels visually crowded.
- **Fix:** Added independent horizontal and vertical spacing to every header and data cell; prevented header wrapping.
- **Verification:** `npm test -- --run --maxWorkers=1 src/features/verdict/VerdictPage.test.tsx` -> **1 file passed, 5 tests passed, 0 failed**.
- **Prevention:** Keep assertions on all column headers and their spacing.

### C-ERR-029 - Missing navigation links between investigation screens
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Investigation navigation / U04, U09
- **Status:** FIXED
- **Symptom:** Focused navigation tests failed: Docket -> feasibility had no courtroom link, and the courtroom exposed only the case report link.
- **Error output:** `Unable to find an accessible element with the role "link" and name "Open the courtroom"`; `Unable to find an accessible element with the role "link" and name "View the split timeline"`.
- **Root cause:** The feasibility view and courtroom did not expose the requested next-screen links.
- **Fix:** Add the courtroom link to feasibility and the split timeline and counterfactual links to courtroom.
- **Verification:** `npm test -- --run --maxWorkers=1 src/features/courtroom/CourtroomPage.test.tsx src/features/feasibility/FeasibilityPage.test.tsx src/features/split-timeline/SplitTimelinePage.test.tsx src/features/counterfactual/CounterfactualPage.test.tsx src/features/verdict/VerdictPage.test.tsx` -> **5 files passed, 29 tests passed, 0 failed**.
- **Prevention:** Keep route assertions for the Docket -> feasibility -> courtroom and courtroom -> report/timelines path.

### C-ERR-030 - HTTP 501 endpoint responses displayed as generic data failures
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Results and trial endpoint states / U05-U07
- **Status:** FIXED
- **Symptom:** Focused tests for `/results` in both timelines and `/trial` on the verdict page all reported the generic unavailable response on HTTP 501.
- **Error output:** UI rendered `Could not load data` with `not implemented yet`; it did not render the requested backend-under-construction state.
- **Root cause:** The pages treated every API error status identically.
- **Fix:** Recognize `ApiRequestError` status 501 and render a clear endpoint-under-construction state; preserve generic error handling for other failures.
- **Verification:** `npm test -- --run --maxWorkers=1 src/features/courtroom/CourtroomPage.test.tsx src/features/feasibility/FeasibilityPage.test.tsx src/features/split-timeline/SplitTimelinePage.test.tsx src/features/counterfactual/CounterfactualPage.test.tsx src/features/verdict/VerdictPage.test.tsx` -> **5 files passed, 29 tests passed, 0 failed**.
- **Prevention:** Keep explicit 501 tests for each page backed by the real API error type.

### C-RES-027 - Investigation navigation and endpoint-under-construction states
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (UI; live browser check pending)
- **Evidence:** The combined focused Vitest run across courtroom, feasibility, split timeline, counterfactual and verdict passed: **5 files, 29 tests passed, 0 failed**. Coverage confirms navigation links to courtroom, verdict, split timeline and counterfactual, and HTTP 501 states on both `/results` screens and `/trial` on the verdict page.
- **Notes:** Other HTTP errors keep their existing error display. The verdict report remains visible when `/trial` returns 501.

### C-ERR-031 - Live browser verification unavailable in this session
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Live UI verification / U04-U07
- **Status:** OPEN
- **Symptom:** Could not inspect the changed screens in a real browser.
- **Error output:** `Computer Use native pipe is unavailable: failed to connect native pipe: The system cannot find the file specified (os error 2)` (initial call and retry).
- **Root cause:** The Windows Computer Use bridge was unavailable; the frontend has no Playwright dependency and no Chrome DevTools endpoint was available on ports 9222 or 9223.
- **Fix:** No visual workaround was available without installing new tooling. Verified the live frontend and API directly over HTTP instead.
- **Verification:** `curl.exe` returned frontend **HTTP 200**, events **HTTP 200**, and `/results` **HTTP 501**. This confirms the live routes but does not verify visual layout or navigation in a browser.
- **Prevention:** Re-run the requested real-browser screen checks when a browser automation bridge or existing browser session is available.

### C-RES-028 - Real-data UI fixes and frontend checks
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** UI changes committed; visual browser verification remains open (C-ERR-031)
- **Evidence:** Full frontend Vitest: **12 files passed, 59 tests passed, 0 failed**; `npm run typecheck` passed; `npm run lint` passed; `npm run build` passed (54 modules). Direct live HTTP checks: frontend **200**, real events **200**, results **501**.
- **Notes:** Commits on `feat/codex-agents`: `b02e8ac` courtroom event payloads, `d05bbca` deployment wrapping, `3b87ee6` ledger spacing, `d7797e0` navigation and endpoint-under-construction states. No merge or push was done. Real-browser visual checks for each screen remain outstanding.

### C-RES-026 - Case report ledger headers have consistent spacing
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (UI layout; browser check pending)
- **Evidence:** `npm test -- --run --maxWorkers=1 src/features/verdict/VerdictPage.test.tsx` -> **1 file passed, 5 tests passed, 0 failed**. Test verifies five distinct column headers and `px-3 py-2 whitespace-nowrap` on each; body columns also have horizontal and vertical spacing.
- **Notes:** Live browser verification is pending with the other changed screens.

### C-RES-024 â€” U04 renders backend investigation event payloads
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (UI rendering; browser check pending)
- **Evidence:** Real six-event payload from `GET /api/v1/investigations/inv_7bafe8c487dec178/events?after=0` is embedded in the focused test. `npm test -- --run --maxWorkers=1 src/features/courtroom/CourtroomPage.test.tsx` â†’ **1 file passed, 10 tests passed, 0 failed**. Coverage includes status transitions, feasibility, replay result, stage target mapping, patch `attempt`, holdout aggregate fields with case details hidden, and agent role/recording metadata.
- **Notes:** Browser verification against the live compose UI is part of the remaining screen checks.

### C-ERR-032 � Verdict page treated the repeat policy as a string
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area / Roadmap ID:** Certificate repeat policy / U06
- **Status:** FIXED
- **Symptom:** The new regression assertion could not find the repeat policy statement. Focused Vitest initially reported **1 failed, 4 passed**.
- **Error output:** `Unable to find an element with the text: Three repeats can detect a failure rate of at least 63.2%.`
- **Root cause:** The UI read `certificate.repeat_policy` as a string, while RES-073 changed it to an object.
- **Fix:** Read and render the object's `statement`, plus `shuffle_seed` when present.
- **Verification:** Focused Vitest across verdict, split timeline, and counterfactual: **3 files passed, 9 tests passed, 0 failed**; `npm run typecheck` and `npm run lint` passed.
- **Prevention:** Keep the certificate fixture aligned with the verdict schema and assert both the statement and optional seed.

### C-RES-029 � Verdict certificate displays repeat policy
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (U06 certificate display)
- **Evidence:** Regression test uses a schema-shaped RepeatPolicy object and checks the statement and large decimal shuffle seed. Focused Vitest: **3 files passed, 9 tests passed, 0 failed**; typecheck and lint passed.
- **Notes:** This work follows RES-073. Endpoint 501-state cleanup is recorded separately.

### C-RES-030 � Remove obsolete 501 endpoint placeholders
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (U05-U07 endpoint states)
- **Evidence:** Removed the special under-construction branch for the live `/results` and `/trial` endpoints, deleted the now-unused 501 helper, and removed the three obsolete 501 placeholder tests. Existing successful result and trial page tests remain, and generic API errors still use the standard error states. Focused Vitest: **3 files passed, 9 tests passed, 0 failed**; typecheck and lint passed.
- **Notes:** The generated API schema contains `/patches`; the frontend has no separate patches screen or 501 placeholder to remove.

### C-RES-031 � RES-072/073 frontend verification
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** Verified on `feat/codex-agents` after commits `4255685` and `6e089ca`.
- **Evidence:** Full frontend Vitest: **12 files passed, 56 tests passed, 0 failed**. `npm run typecheck`, `npm run lint`, and `npm run build` passed; Vite transformed 54 modules.
- **Notes:** Worktree clean after verification. No merge to main or push.

### C-ERR-033 � Courtroom omitted agent-specific event fields
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area:** U04 agent-message events
- **Status:** FIXED
- **Symptom:** Live-shaped agent_message events rendered �No message text was recorded� instead of their role-specific fields. New focused test initially failed: **1 failed, 11 passed**.
- **Error output:** `Unable to find an element with the text: Reject invalid installment counts before division.`
- **Root cause:** The renderer only read message/content/text; backend events use `summary` for Defense and accepted/rejected/varied numeric fields for Prosecutor, with a hypothesis count for Detective.
- **Fix:** Render those backend fields with explicit not-reported fallbacks.
- **Verification:** `CourtroomPage.test.tsx`: **1 file passed, 12 tests passed, 0 failed**; typecheck and lint passed.
- **Prevention:** Keep the agent event test aligned with the production payload written by the backend.

### C-RES-032 � Courtroom displays agent-specific message fields
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (U04 agent messages)
- **Evidence:** Test covers Defense `summary`, Prosecutor accepted/rejected/varied counts, and Detective `hypotheses` count using production event field names. Focused Vitest: **1 file passed, 12 tests passed, 0 failed**; typecheck and lint passed.

### C-ERR-034 � LIVE call origin lacked a recording-specific label
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area:** U04 agent-message provenance label
- **Status:** FIXED
- **Symptom:** A LIVE agent call without a recording displayed �Origin not recorded.� New focused test initially failed: **1 failed, 12 passed**.
- **Error output:** `Unable to find an element with the text: Origin: live model call (no recording).`
- **Root cause:** Origin display did not distinguish a LIVE call with no recording from missing provenance metadata.
- **Fix:** When the event explicitly reports LIVE and has no recording object, show �live model call (no recording)�.
- **Verification:** `CourtroomPage.test.tsx`: **1 file passed, 13 tests passed, 0 failed**.
- **Prevention:** Retain a regression test using a LIVE event with no recording.

### C-RES-033 � Live calls without recordings are labeled accurately
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (U04 provenance copy)
- **Evidence:** The focused test confirms `provenance: LIVE` without `recording` renders �Origin: live model call (no recording)�. Vitest: **1 file passed, 13 tests passed, 0 failed**.

### C-ERR-035 � PREVIOUS_COMMIT replay events used a different payload shape
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area:** U04 counterfactual event rendering
- **Status:** FIXED
- **Symptom:** The courtroom expected `reproduction_status` on PREVIOUS_COMMIT events and displayed �reproduction not reported�. Regression test initially failed: **1 failed, 13 passed**.
- **Error output:** `Unable to find an element with the text: /PREVIOUS_COMMIT_PASSES/.`
- **Root cause:** The previous-commit event carries `result`, `reason`, and `commit`; normal replay events carry `reproduction_status` and `signature`.
- **Fix:** Render previous-commit events using their actual three fields.
- **Verification:** `CourtroomPage.test.tsx`: **1 file passed, 14 tests passed, 0 failed**; typecheck and lint passed.
- **Prevention:** Keep event fixtures aligned to the backend's distinct counterfactual payload.

### C-RES-034 � Courtroom renders previous-commit counterfactual details
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (U04 counterfactual event)
- **Evidence:** Test confirms the previous commit's result, reason, and commit render, without the generic reproduction fallback. Vitest: **1 file passed, 14 tests passed, 0 failed**.

### C-ERR-036 � Event stream reconnected after terminal completion
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area:** U04 live event transport
- **Status:** FIXED
- **Symptom:** A completed investigation's SSE response closed and the client kept reconnecting. Regression test initially failed: **1 failed, 2 passed**.
- **Error output:** `expected 3 to be 1` SSE calls after a terminal COMPLETED event.
- **Root cause:** The event transport retried every closed stream without inspecting investigation status events.
- **Fix:** Stop its controller on terminal COMPLETED, FAILED, CANCELLED, or UNRESOLVED status, and suppress follow-up polling/reconnect states after abort.
- **Verification:** `investigationEvents.test.ts`: **1 file passed, 3 tests passed, 0 failed**; typecheck and lint passed.
- **Prevention:** Retain a terminal-event transport test that asserts exactly one SSE call and no polling.

### C-RES-035 � Event transport stops after terminal investigation status
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (U04 stream lifecycle)
- **Evidence:** Terminal-status test confirms one SSE request, zero polling requests, and no reconnect state after COMPLETED. Vitest: **1 file passed, 3 tests passed, 0 failed**.

### C-ERR-037 � Courtroom test inferred recorded provenance from origin
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area:** U04 provenance test fixture
- **Status:** FIXED
- **Symptom:** After removing provenance inference, an older test expecting RECORDED omitted top-level provenance and failed: **1 failed, 14 passed**.
- **Error output:** `Unable to find an element with the text: /RECORDED � from a real model run/.`
- **Root cause:** The fixture expected the UI to derive provenance from `recording.origin`, contrary to the API event contract where provenance is an independent optional field.
- **Fix:** Set `provenance: RECORDED` in that fixture; add a separate absent-provenance regression.
- **Verification:** `CourtroomPage.test.tsx`: **1 file passed, 15 tests passed, 0 failed**; typecheck and lint passed.
- **Prevention:** Fixtures expecting a provenance badge must provide the event's top-level provenance explicitly.

### C-RES-036 � Do not infer event provenance
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (U04 provenance integrity)
- **Evidence:** Absent top-level provenance displays �Provenance not recorded� even when `recording.origin` is `live-recorded`; an explicit RECORDED event keeps its badge. Vitest: **1 file passed, 15 tests passed, 0 failed**.

### C-ERR-038 � Recording copy command used a repository-root-relative path from agents/
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area:** C22 live recording import
- **Status:** FIXED
- **Symptom:** First copy attempt targeted `agents/recordings/...` while already running inside `agents/`, so no candidate files were copied; the two new tests failed because only 3 JSON fixtures existed and the required keys were absent.
- **Error output:** `Could not find a part of the path '...time-machine-codex\\agents\\agents\\recordings\\defense\\sha256-16d7...json'.`
- **Root cause:** Destination paths were written relative to the repository root but the command ran from `agents/`.
- **Fix:** Re-ran copy and documentation updates relative to the actual working directory.
- **Verification:** Recording and completeness tests: **5 passed, 0 failed**.
- **Prevention:** Use paths relative to the command's declared working directory.

### C-ERR-039 � Required replay key file included a UTF-8 BOM
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area:** C22 required recording registry
- **Status:** FIXED
- **Symptom:** The replay completeness parser treated the first comment as a malformed key and the registry assertion saw an unexpected first line.
- **Error output:** `ValueError: Invalid required replay key at ...\\agents\\recordings\\required-keys.txt:1.`
- **Root cause:** PowerShell `Set-Content -Encoding utf8` wrote a BOM, while the parser only trims whitespace and recognizes `#` at the first character.
- **Fix:** Rewrote the Markdown and key list as UTF-8 without BOM.
- **Verification:** Recording and completeness tests: **5 passed, 0 failed**.
- **Prevention:** Write parser input files without BOM.

### C-RES-037 � Four supplied live-recorded responses registered for replay
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (C22)
- **Evidence:** Four source JSON files copied into their exact role/key paths, schema-validated with `origin=live-recorded`; `KEYS.md` and `required-keys.txt` updated with the supplied keys. Recording and completeness tests: **5 passed, 0 failed**.
- **Notes:** The two existing hand-authored placeholder JSON files remain and are documented as unregistered examples.

### C-ERR-042 � Courtroom only showed the Detective hypothesis count
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area:** U04 Detective agent message
- **Status:** FIXED
- **Symptom:** The agent event's `hypotheses` count appeared, but the actual hypothesis text from the live trial response was absent. Regression test initially failed: **1 failed, 14 passed**.
- **Error output:** `Unable to find the element with the text: H1 � CalculateInstallment can divide by zero.`
- **Root cause:** The backend event stores only the hypothesis count; full hypothesis records are served by GET `/trial`.
- **Fix:** Read the existing trial endpoint and render its hypothesis IDs, text, and observations alongside the event count.
- **Verification:** `CourtroomPage.test.tsx`: **1 file passed, 15 tests passed, 0 failed**; typecheck and lint passed.
- **Prevention:** Keep the Courtroom regression fixture for both the event count and live trial hypothesis details.

### C-RES-038 � Courtroom displays Detective hypotheses
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (U04 Detective event details)
- **Evidence:** A production-shaped agent event with count 3 and trial response with H1 renders both the count and full hypothesis text/observation. Focused Vitest: **1 file passed, 15 tests passed, 0 failed**; typecheck and lint passed.

### C-ERR-040 � Prosecutor injection fixture did not meet the new branch minimums
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area:** C6 Prosecutor adequacy validation
- **Status:** FIXED
- **Symptom:** The full agent suite failed when the Prosecutor injection fixture returned four cases after the validator began requiring six balanced cases.
- **Error output:** `6 validation errors for ProsecutorResponse` after the service returned `SCHEMA_INVALID_AFTER_RETRY`.
- **Root cause:** The test provider still emitted three invalid-branch cases and one valid-branch case.
- **Fix:** Update its deterministic fixture to six cases, three for each branch.
- **Verification:** Full agent pytest: **86 passed, 0 failed**; Ruff, strict mypy, and format checks passed.
- **Prevention:** Keep fake Prosecutor responses aligned with the role's minimum adequacy policy.

### C-ERR-041 � Agent check script could not start because Bash is unavailable
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area:** Agent verification command
- **Status:** FIXED (checks run directly)
- **Symptom:** `bash agents/scripts/check.sh` could not launch in this Windows shell.
- **Error output:** `WSL ... execvpe(/bin/bash) failed: No such file or directory`.
- **Root cause:** WSL is installed as a shell shim, but the Linux `/bin/bash` executable is unavailable.
- **Fix:** Ran the script's four commands directly with `uv run` from `agents/`.
- **Verification:** Ruff format check passed (25 files); Ruff lint passed; mypy strict passed (14 source files); pytest **86 passed, 0 failed**.
- **Prevention:** On this host, invoke the script's constituent commands directly.

### C-ERR-043 � Prosecutor branch test fixture was still adequate
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Area:** C6 adequacy regression test
- **Status:** FIXED
- **Symptom:** The new insufficient-branch test did not raise, and the prompt test expected a phrase split across separate lines.
- **Error output:** `Failed: DID NOT RAISE <class 'agents.prosecutor.SemanticOutputError'>`.
- **Root cause:** The fixture added two invalid cases to a balanced six-case response, leaving exactly three valid cases; the text assertion looked for `valid and invalid` contiguously.
- **Fix:** Make the test response contain five invalid cases and one valid case; assert the two branch phrases independently.
- **Verification:** Focused Prosecutor and Detective tests: **15 passed, 0 failed**; full agent pytest: **86 passed, 0 failed**.
- **Prevention:** Check the generated case distribution itself when testing branch minimums.

### C-RES-039 � Prosecutor adequacy and Detective experiment prompts are enforced
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** DONE (C6 and C5 prompt safeguards)
- **Evidence:** Prosecutor validator and prompt enforce at least 6 cases, 3 valid and 3 invalid contract-branch cases, plus the existing half-varied rule. Detective prompt and validator require a nonempty request override limited to `path`, `headers`, and `body`; tests cover missing and unknown keys. Focused Prosecutor/Detective/injection tests: **19 passed, 0 failed**.

### C-RES-040 � Seven requested UI and agent fixes verified
- **Date / Day:** 2026-11-28 / calendar Day 4
- **Outcome:** All requested items complete on `feat/codex-agents`.
- **Evidence:** Frontend Vitest: **12 files passed, 61 tests passed, 0 failed**; typecheck, lint, and build passed (54 modules). Agent checks: Ruff formatting and lint passed; mypy strict passed (14 source files); pytest **86 passed, 0 failed**.
- **Notes:** `bash agents/scripts/check.sh` itself was unavailable in this shell; its constituent checks were run directly. No push or merge to `main`.

### C-ERR-044 - Terminal-status parameterized test had an extra closing token
- Date / Day: 2026-11-28 / calendar Day 4
- Area: U04 SSE terminal reconnect test
- Status: FIXED
- Symptom: The initial parameterized terminal-status test did not parse.
- Error output: `src/api/investigationEvents.test.ts:118:3: Unexpected token`; TypeScript reported `TS1128` at lines 118 and 119.
- Root cause: The `it.each` callback had an extra closing parenthesis.
- Fix: Corrected the call closure; the test now covers COMPLETED, FAILED, CANCELLED, UNRESOLVED, and INCONCLUSIVE.
- Verification: Frontend Vitest: 12 files, 65 passed, 0 failed; typecheck, lint, and production build passed (54 modules).
- Prevention: Run the focused Vitest and TypeScript checks immediately after editing parameterized test syntax.
### C-RES-041 - Prompt rules moved to version 2
- Date / Day: 2026-11-28 / calendar Day 4
- Outcome: DONE.
- Evidence: The Detective and Prosecutor v1 files' blob hashes exactly match their versions at `51fa347^`. The new experiment-override and branch-minimum rules are in v2 prompts. Prompt tests target v2, and the Detective service accepts detective/v2. Service-side validation remains enforced. Ruff format check: 25 files already formatted; Ruff lint passed; strict mypy passed (14 source files); pytest: 87 passed, 0 failed.

### C-RES-042 - INCONCLUSIVE stops courtroom event reconnects
- Date / Day: 2026-11-28 / calendar Day 4
- Outcome: DONE.
- Evidence: INCONCLUSIVE is treated as terminal and parameterized SSE tests cover COMPLETED, FAILED, CANCELLED, UNRESOLVED, and INCONCLUSIVE. Frontend Vitest: 12 files, 65 passed, 0 failed; typecheck passed; lint passed; production build passed (54 modules).

### C-ERR-045 - Bash shim could not launch the requested check script
- Date / Day: 2026-11-29 / calendar Day 5
- Area: Step 0 agent checks
- Status: FIXED (run constituent commands directly)
- Symptom: `bash agents/scripts/check.sh` could not start.
- Error output: `<3>WSL (1488588 - Relay) ERROR: CreateProcessCommon:881: execvpe(/bin/bash) failed: No such file or directory`
- Root cause: This Windows host exposes a WSL shell shim but has no Linux `/bin/bash` executable.
- Fix: Run the script's four `uv run` commands directly from `agents/`.
- Verification: Ruff format check: 25 files already formatted; Ruff lint passed; strict mypy passed (14 source files); pytest: 91 passed, 0 failed.
- Prevention: Use the constituent commands directly when Bash is unavailable on this host.
### C-ERR-046 - Inspection command used the wrong generated-model path
- Date / Day: 2026-11-29 / calendar Day 5
- Area: C23 input-schema inspection
- Status: FIXED
- Symptom: The initial read command named `agents/src/agents/agent_io.py`, which does not exist.
- Error output: `Get-Content : Cannot find path '...\agents\src\agents\agent_io.py' because it does not exist.`
- Root cause: The request model is generated at `agents/src/agents/contracts_gen/agent_io.py`.
- Fix: Read the schema and the generated model at the checked-in `contracts_gen` path.
- Verification: Confirmed ProsecutorRequest exposes contract_yaml, captured_request, baseline_summary, candidate_diff, and max_cases; it has no fixture-state or route-setup field.
- Prevention: Resolve the generated model path from the repository before reading it.

### C-DEC-006 - Keep the Prosecutor contract unchanged; request registered setup context
- Date / Day: 2026-11-29 / calendar Day 5
- Category: Agent input contract boundary
- Decided by: Codex, following the user's C23 scope instruction
- Status: REQUESTED (Kiro owns `contracts/`)
- Context: `ProsecutorRequest` has no fixture-state or service-registration setup field. Its `contract_yaml` carries business rules; `captured_request` is the request, not database state. The service registration's `routes[].setup` block is not included.
- Decision: Do not edit `contracts/`. Request an optional `route_setup` object on `ProsecutorRequest`, mirroring the resolved route's registered `setup` (`steps` and `path_params`), so Prosecutor v3 can ground route-specific setup in trusted registration data. The v3 prompt can state the supplied invariant that the fixture begins with no payments and require the payment-creation step.
- Affects: C23, `ProsecutorRequest`, `contracts/agent-io.schema.json` (request to Kiro only)
### C-ERR-047 - Prompt hash regression test contained a mistyped expected digest
- Date / Day: 2026-11-29 / calendar Day 5
- Area: C23 prompt-version tests
- Status: FIXED
- Symptom: The first test-first run had 4 failed, 9 passed; three failures correctly showed that v3 was not yet present, while the v2 hash assertion failed unexpectedly.
- Error output: Expected v2 SHA-256 ended `...d831103ae1feb78e8f1c8138e`; actual prompt hash ended `...d831103aef1eb78e8f1c8138e`.
- Root cause: The expected digest literal had two characters transposed.
- Fix: Correct the expected digest from the byte hash of the unchanged v2 file.
- Verification: Corrected test-first run: 3 expected failures, 10 passed while v3.md was not yet present; after implementation, all focused tests passed and the full suite passed (91 passed, 0 failed).
- Prevention: Copy expected digest strings directly from the measured SHA-256 output.
### C-ERR-048 - Recording completeness tests are red until four supplied live outputs are registered
- Date / Day: 2026-11-29 / calendar Day 5
- Area: C22 recordings for the RES-085 refund run
- Status: FIXED
- Symptom: Test-first update of the recording registry checks found the four supplied recordings absent from the repository registry.
- Error output: `tests/test_recordings.py`: **2 failed**; expected 10 recording files but found 6, and required-keys lacked the four C23 source keys.
- Root cause: The live-recorded source files had not yet been copied into `agents/recordings/` or registered.
- Fix: Copy the four exact source files byte-for-byte, then update `KEYS.md` and `required-keys.txt` with the supplied filename keys.
- Verification: Four supplied files copied byte-for-byte; focused Prosecutor/recording tests: 15 passed, 0 failed; full pytest: 91 passed, 0 failed.
- Prevention: Keep the recording count, provenance registry, and required-key set aligned with each supplied live capture.
### C-ERR-049 - New Detective recording exceeded a fixture-specific citation allowlist; required keys lacked a separator
- Date / Day: 2026-11-29 / calendar Day 5
- Area: C22 recording registry tests
- Status: FIXED
- Symptom: The focused Prosecutor/recording tests had 2 failed, 13 passed after copying the supplied live responses.
- Error output: the new Detective recording's evidence IDs were outside the old test's hard-coded E001-E005 set; `required-keys.txt` parsed the previous Prosecutor key concatenated with the new Detective key.
- Root cause: The evidence-ID allowlist was tied to the earlier investigation, and the append operation did not insert a newline at the existing file's EOF.
- Fix: Scope the legacy allowlist to its original recording, rely on the schema for the new response shape, and separate the supplied required keys with a newline. Do not alter recording contents.
- Verification: Focused Prosecutor/recording tests: 15 passed, 0 failed; full pytest: 91 passed, 0 failed.
- Prevention: Do not assume live investigations share evidence IDs; inspect and preserve the exact registry delimiter before appending.
### C-RES-043 - Prosecutor v3 refund setup prompt and RES-085 recordings
- Date / Day: 2026-11-29 / calendar Day 5
- Outcome: DONE (C23 prompt version and C22 recordings)
- Evidence: Prosecutor schema/code inspection confirmed the request currently carries `contract_yaml`, `captured_request`, `baseline_summary`, `candidate_diff`, optional `max_cases`, and metadata; it contains neither fixture database state nor route setup. `ProsecutorResponse` carries ordered case steps (with `save` JSON pointers) and `expect`, which applies to the last step. Added `prosecutor/v3.md` requiring payment creation and subsequent `${payment_id}` use, while retaining v2 case counts, branch distribution, varied values, holdout and error-code rules. No contract files changed; C-DEC-006 requests optional `route_setup` from Kiro.
- Evidence: Hash regression tests pin Prosecutor v1 (`914adeac71c19413ba7b1ec9f18c79f7f8d79076e753adab1235afce591e826d`) and v2 (`be01f6d7b72d091ccc8f74d718b6999783459f4d831103aef1eb78e8f1c8138e`). Fake-provider tests cover v3 version acceptance and v2/v3 replay-key isolation. Four RES-085 recordings were copied unchanged, all `origin=live-recorded`, model `openai/gpt-oss-120b`, and registered by their supplied keys.
- Evidence: `bash agents/scripts/check.sh` could not start because the Windows WSL shim reported `/bin/bash` missing. Its constituent commands passed directly: Ruff format (25 files already formatted), Ruff lint (all checks passed), mypy strict (14 source files), and pytest (91 passed, 0 failed). Focused tests: 15 passed, 0 failed.
- Notes: Backend route setup is not currently sent in the Prosecutor request; exact requested field is optional `route_setup`, reflecting registered route `setup.steps` and `setup.path_params`. No push or merge into main.
### C-ERR-050 - Courtroom refresh omitted durable events before resuming the live stream
- Date / Day: 2026-11-30 / calendar Day 6
- Area: C24 courtroom refresh / SSE recovery
- Status: FIXED
- Symptom: Test-first refresh coverage received only the two events sent by SSE; persisted events were not fetched, the investigation snapshot was not requested, and the stream did not resume from the persisted cursor.
- Error output: `expected [1, 2] to deeply equal [1, 2, 3]`; courtroom cases expected 4 event rows but got 2.
- Root cause: The live transport opened SSE immediately with no initial `GET /events?after=N` bootstrap, and CourtroomPage never fetched `GET /investigations/{id}`.
- Fix: Fetch the investigation snapshot, load persisted events from sequence 0 (paging full 500-event pages), deduplicate and order by sequence, then connect SSE with `Last-Event-ID` at the last persisted sequence.
- Verification: Focused event transport and courtroom Vitest: 2 files, 27 passed, 0 failed. Full frontend Vitest: 12 files, 70 passed, 0 failed; typecheck and ESLint passed.
- Prevention: Keep the refresh/remount test against API-shaped snapshot, poll and SSE responses, including terminal statuses.

### C-RES-044 - C24 courtroom restores durable event history after refresh
- Date / Day: 2026-11-30 / calendar Day 6
- Outcome: DONE
- Evidence: On two successive mounts, each persisted and streamed event rendered once, in sequence order; the active stage was Defense. API-shaped calls covered GET investigation, GET events?after=0 and SSE Last-Event-ID: 2. COMPLETED, UNRESOLVED, INCONCLUSIVE and FAILED stopped reconnecting.
- Evidence: Focused Vitest: 2 files, 27 passed, 0 failed. Full frontend Vitest: 12 files, 70 passed, 0 failed. `npm run typecheck` and `npm run lint` passed.
- Notes: The SSE reconnect continues to use the backend's persisted sequence cursor. No generated schema or backend files were changed.

### C-RES-045 - C25 timeline pages display live run evidence and aggregate holdouts
- Date / Day: 2026-11-30 / calendar Day 6
- Outcome: Frontend display fixes complete; requested end-to-end investigation creation could not be completed in this environment.
- Evidence: Added tests using API-shaped results payloads. They verify run identifiers, image and fixture digests, duration, steps, database changes, mock recorder counts and integrity, host metrics, and that holdout output is aggregate counts only. Focused Vitest: 2 files, 6 passed, 0 failed. Full frontend Vitest: 12 files, 72 passed, 0 failed; typecheck and ESLint passed.
- Live API review: `inv_dcef610c5d87b04f` currently reports UNRESOLVED / GUILTY (59 results runs); `inv_3aedb100ce35ab2d` currently reports COMPLETED / UNPROVEN (56 runs). For both IDs, `/results`, `/trial`, `/patches`, and `/report` returned HTTP 200; patches returned 2 items, and reports returned 19 and 14 ledger entries. Saved live-backed branch UI screenshots in `docs/screenshots/c25/`.
- Limitation: `bash tests/deploy/e2e_cases.sh 1` failed before creating a new completed investigation: `FileNotFoundError: [Errno 2] No such file or directory: 'var/repos/payment-service.commits.json'`; script result was 0 passed, 1 failed. No investigation from this script was available as a third verification case.
- Notes: Live state differs from the prompt's snapshot: the supplied zero-installments investigation is currently COMPLETED while its report verdict is UNPROVEN. The app's existing live page at port 15173 still served the pre-fix UI; screenshots were captured from this branch's local UI on port 15174 with live API mode enabled. No API fields were inferred.

### C-ERR-051 - C25 completed-investigation setup script lacked its payment fixture repository
- Date / Day: 2026-11-30 / calendar Day 6
- Area: C25 live investigation verification
- Status: BLOCKED BY MISSING LOCAL FIXTURE INPUT
- Symptom: `bash tests/deploy/e2e_cases.sh 1` could not create the requested completed test investigation.
- Error output: `FileNotFoundError: [Errno 2] No such file or directory: 'var/repos/payment-service.commits.json'`; final script summary: `0 passed, 1 failed`.
- Root cause: The script's required local repository metadata file is absent from this checkout.
- Fix: None; the absent fixture is outside the authorized frontend paths and no substitute investigation was fabricated.
- Verification: Confirmed both supplied investigation IDs and their live `/results`, `/trial`, `/patches`, and `/report` endpoints returned HTTP 200. Full frontend Vitest: 12 files, 72 passed, 0 failed; typecheck and lint passed.
- Prevention: Provide the payment-service repository fixture before rerunning this deployment case.

### C-RES-046 - C26 terminal outcomes explain their reported reasons
- Date / Day: 2026-11-30 / calendar Day 6
- Outcome: DONE
- Evidence: The courtroom explains terminal UNRESOLVED, FAILED, and INCONCLUSIVE investigations from the investigation failure reason or latest status event. The verdict page explains UNPROVEN and other terminal outcomes from the investigation failure reason, failed contract checks, or report limitations. Known codes include `budget: investigation_deadline`, `RECORDED_RESPONSE_UNAVAILABLE`, and `adversarial_suite ERROR`; unknown codes are shown verbatim under a neutral `Reason code` label. Status presentation retains its icon and word.
- Verification: Mapping tests cover all three known codes and unknown-code fallback; courtroom and verdict integration tests cover deadline and adversarial-suite explanations. Focused Vitest: 3 files, 34 passed, 0 failed. Full frontend Vitest: 12 files, 78 passed, 0 failed; typecheck and ESLint passed.
- Notes: Reasons are rendered only from the investigation, event, report, or check data. If the API provides no reason, the UI says so rather than fabricating one.

## Requests to Kiro

- Please add `GET /api/v1/demo/status` with these exact JSON fields: `mode` (`"replay" | "live"`), `guest` (boolean), `rate_limit_per_minute` (integer), and `kill_switch` (boolean). The frontend needs these values to identify guest replay mode and display the active rate limit and kill-switch state. No contract or generated schema files were changed for this request.

### C-RES-047 - C27 guest demo controls and API error states
- Date / Day: 2026-11-30 / calendar Day 6
- Outcome: UI implemented with a clearly labeled fixture preview; live demo status is consumed when the requested endpoint is available.
- Evidence: Docket shows a persistent `Guest demo, REPLAY mode, answers are recorded` banner for fixture preview and displays mode, guest status, rate limit, and kill switch when the live endpoint returns the requested fields. Reset calls `POST /api/v1/demo/session/reset`; HTTP 501 shows an unavailable-yet message and reloads docket incidents. Investigation start errors show the Retry-After header for HTTP 429 and a kill-switch message for HTTP 503.
- Verification: Focused source and docket Vitest: 2 files, 12 passed, 0 failed. Full frontend Vitest: 13 files, 84 passed, 0 failed; typecheck and ESLint passed.
- Notes: The live demo-status endpoint is not present in the current backend; the UI states that guest/mode data is not available instead of guessing. The request above is pending Kiro. `contracts/` and `frontend/src/api/schema.d.ts` were not edited.

### C-RES-048 - C28 agents and frontend images build for linux/arm64
- Date / Day: 2026-11-30 / calendar Day 6
- Outcome: Both requested images built successfully for `linux/arm64` with Docker Buildx and were loaded locally.
- Evidence: `docker buildx inspect --bootstrap` reported `linux/arm64` support. `docker buildx build --platform linux/arm64 --load -f agents/Dockerfile -t time-machine-agents:arm64-check .` completed and produced the image manifest. `docker buildx build --platform linux/arm64 --load -f infrastructure/docker/frontend/Dockerfile -t time-machine-frontend:arm64-check .` also completed and produced the image manifest.
- Verification: Final checks: agents Ruff format (25 files), Ruff lint, mypy strict (14 source files), pytest (91 passed, 0 failed); frontend typecheck and ESLint passed, Vitest (13 files, 84 passed, 0 failed); MCP (4 passed, 0 failed); Node SDK (2 passed, 0 failed); Python SDK (2 passed, 0 failed).
- Notes: No Dockerfile change was needed. The frontend image's Dockerfile is `infrastructure/docker/frontend/Dockerfile`, outside the authorized edit paths, and was left unchanged.

### C-ERR-052 - Defense accepted search text absent from supplied editable files
- Date / Day: 2026-11-30 / calendar Day 6
- Area: C29 Defense search/replace validation
- Status: FIXED
- Symptom: Test-first cases showed a Defense response with a search fragment absent from `editable_files[].content` was returned without using the repair retry.
- Error output: `assert len(provider.repairs) == 1` failed with `assert 0 == 1`; focused test run before the fix: `3 failed, 19 passed`.
- Root cause: Service-side Defense validation checked the path allowlist and evidence citations but did not check whether edit search text existed in the supplied file contents.
- Fix: Simulate edit application in memory, checking exactly one occurrence in the current per-file text and applying each replacement before checking later edits. Missing or duplicate searches use the existing repair retry; a second search failure returns the schema-valid answer as requested.
- Verification: Focused Defense pytest: 25 passed, 0 failed. Final agents pytest: 98 passed, 0 failed; Ruff format, Ruff lint and mypy strict passed.
- Prevention: Tests cover a valid single-line edit, one repair, failed repair returning the answer, provider allowance exhaustion, ordered request text, and replay bypass.

### C-RES-049 - C29 versioned Defense prompt and file-text search validation
- Date / Day: 2026-11-30 / calendar Day 6
- Outcome: DONE
- Evidence: Added `agents/prompts/defense/v2.md` as the unchanged v1 bytes followed by the single-line search, uniqueness, small-edit, insertion, sequential-application, and repair-feedback rules. v1 SHA-256 remains `1bda60ed1a1dff238dbaf59b1b50a91958b3308c97f709c7717731cb904afaf5`. Tests verify `defense/v2` selection and distinct v1/v2 replay keys; a v1-key recording is not served for the v2 key.
- Service behavior: The request schema includes each editable path and its current `content`. The service checks every edit against those contents after prior edits, reports the failing edit number and first 80 search characters to its one repair retry, and allows no provider request beyond `meta.max_provider_requests`. A failed second search returns the answer as is. Replay returns its recording before running this semantic check.
- Verification: Focused Defense pytest: 25 passed, 0 failed. Full checks: agents Ruff format (25 files), Ruff lint, mypy strict (14 source files), pytest (98 passed, 0 failed); frontend typecheck and ESLint passed, Vitest (13 files, 84 passed, 0 failed); MCP (4 passed, 0 failed); Node SDK (2 passed, 0 failed); Python SDK (2 passed, 0 failed).
- Notes: No contract/generated file or existing prompt version was changed. No missing request field was found, so no contract request was needed.

### C-RES-050 - C31 audit of all stored agent recordings
- Date / Day: 2026-11-30 / calendar Day 6
- Outcome: DONE; no recording was added, changed, or removed.
- Detective check: `detective/sha256-56826692e6a9768e963031ae51357e1e46632c6c858e7a9499d9fe86dbe897f9.json` is the `inv_dcef610c5d87b04f` capture recorded in RES-085. Its stored answer contains five hypotheses. Their answer-level statuses are SUSPECTED; RES-085/RES-090 describe the later experiment outcomes, with H2 and H3 experimentally supported. This is not the three-hypothesis RES-088/RES-089 answer.
- Recording inventory (all live entries have model `openai/gpt-oss-120b`):
  - `defense/sha256-16d7f68cd5ee63ce11d1aabc3843c77bd85c05af3ce38dadee4116a322945c96.json` — key `sha256:16d7f68cd5ee63ce11d1aabc3843c77bd85c05af3ce38dadee4116a322945c96`; `live-recorded`; RES-074 (`inv_3aedb100ce35ab2d`).
  - `defense/sha256-8b2f28bdd4bed17649d53c5a21109cba582aa6ab53133501e1cce7b206a4b1f1.json` — key `sha256:8b2f28bdd4bed17649d53c5a21109cba582aa6ab53133501e1cce7b206a4b1f1`; `live-recorded`; RES-074 (`inv_3aedb100ce35ab2d`).
  - `detective/sha256-f1ef0f6915bd10f5f2de826e2fae55a7c5f54034668e2ad4c599c4bfa421297e.json` — key `sha256:f1ef0f6915bd10f5f2de826e2fae55a7c5f54034668e2ad4c599c4bfa421297e`; `live-recorded`; RES-074 (`inv_3aedb100ce35ab2d`).
  - `prosecutor/sha256-34ffe884020aec5d1be988d690e1420d9a66d3995d534a23203b272e05a2ac7e.json` — key `sha256:34ffe884020aec5d1be988d690e1420d9a66d3995d534a23203b272e05a2ac7e`; `live-recorded`; RES-074 (`inv_3aedb100ce35ab2d`).
  - `detective/sha256-56826692e6a9768e963031ae51357e1e46632c6c858e7a9499d9fe86dbe897f9.json` — key `sha256:56826692e6a9768e963031ae51357e1e46632c6c858e7a9499d9fe86dbe897f9`; `live-recorded`; RES-085 (`inv_dcef610c5d87b04f`).
  - `defense/sha256-7a954446a03ca0766ec34042df8172f697abf051e4eb7e3f2564f9b73c4a49eb.json` — key `sha256:7a954446a03ca0766ec34042df8172f697abf051e4eb7e3f2564f9b73c4a49eb`; `live-recorded`; RES-085 (`inv_dcef610c5d87b04f`).
  - `defense/sha256-ce60444fec86e1bbc592741f2a7b37c2fa31adf498c3df1df6d0a1247dfc3f11.json` — key `sha256:ce60444fec86e1bbc592741f2a7b37c2fa31adf498c3df1df6d0a1247dfc3f11`; `live-recorded`; RES-085 (`inv_dcef610c5d87b04f`).
  - `prosecutor/sha256-8884fd2ad7fd75b0b40b0eaa26e0a60f8f684758f1bfe2c97517e3e997ba1947.json` — key `sha256:8884fd2ad7fd75b0b40b0eaa26e0a60f8f684758f1bfe2c97517e3e997ba1947`; `live-recorded`; RES-085 (`inv_dcef610c5d87b04f`).
  - `defense/DEFENSE_REPLAY_KEY_FROM_WORKER.json` — placeholder key `DEFENSE_REPLAY_KEY_FROM_WORKER`; `hand-authored`; demo fixture, no RES/live capture.
  - `prosecutor/PROSECUTOR_REPLAY_KEY_FROM_WORKER.json` — placeholder key `PROSECUTOR_REPLAY_KEY_FROM_WORKER`; `hand-authored`; demo fixture, no RES/live capture.
- Counts: 10 recordings total; 8 `live-recorded`; 2 hand-authored placeholders. Inventory cross-checked against `KEYS.md` and `required-keys.txt`.

### C-ERR-053 - C32 verification environment and import-order failures
- Date / Day: 2026-11-30 / calendar Day 6
- Area: C32 provider request logging verification
- Status: FIXED
- Symptom: The default `bash.exe` is a WSL shim without `/bin/bash`; the first direct lint pass also flagged the new `asyncio` import order.
- Error output: `execvpe(/bin/bash) failed: No such file or directory`; Ruff reported `I001` in `agents/src/agents/provider.py`.
- Root cause: WSL is not installed in this environment and the import had been added below alphabetically later imports.
- Fix: Use the installed Git Bash at `C:\Program Files\Git\bin\bash.exe`; Ruff organized imports.
- Verification: `agents/scripts/check.sh` passed: 25 files formatted, Ruff checks passed, mypy strict passed for 14 files, pytest 98 passed, 0 failed.
- Prevention: Invoke the repository check script with Git Bash on this Windows host.

### C-RES-051 - C32 append-only provider request logging
- Date / Day: 2026-11-30 / calendar Day 6
- Outcome: DONE
- Evidence: Every MockTransport HTTP attempt in the live provider now gets one JSONL line in the existing `calls.jsonl`, with role, idempotency and replay keys, per-call request number, kind, HTTP status or `timeout`/`connection_error`, retry-after seconds, and latency. Successful responses are held until service validation so invalid content receives a safe class (`json_decode`, `schema`, `semantic`, or `unknown_evidence_id`). No prompt, response text, or API key is included. Existing gateway call records remain appended separately.
- Verification: MockTransport tests assert 429 then 200 yields two records with retry-after handling; invalid JSON then repair logs `generate` + `repair` and the `json_decode` class; repeated 503 with allowance 2 logs exactly two requests then returns `PROVIDER_REQUEST_CAP_REACHED`; deadline cancellation and dropped connection log `timeout` and `connection_error`. Secret and invalid response text are absent from the log.
- Check results: `agents/scripts/check.sh` via Git Bash: Ruff format 25 files; Ruff lint all checks passed; mypy strict 14 source files passed; pytest 98 passed, 0 failed.
- Notes: C32 added assertions to existing MockTransport tests (rather than adding separate test cases); the agents suite count stayed at 98. HTTP logging uses the already installed `httpx`; no new dependency and no real provider call.

### C-ERR-054 - C30 budget attempt-estimate reason appeared as an opaque code
- Date / Day: 2026-11-30 / calendar Day 6
- Area: C30 courtroom plain-English reason
- Status: FIXED
- Symptom: Live `inv_6a50669c6a20d219` ended UNRESOLVED with status reason `budget: attempt_estimate`; the Courtroom rendered it as `Reason code: budget: attempt_estimate`.
- Fix: Added a plain-English mapping: the estimated time for another attempt did not fit within the remaining investigation budget.
- Verification: Added a verdict-copy regression case; final frontend suite passes.
- Prevention: Map the observed budget reason codes from real investigation events, not only fixture cases.

### C-ERR-055 - C30 attempt-estimate test expected text different from the chosen wording
- Date / Day: 2026-11-30 / calendar Day 6
- Area: C30 reason-copy regression
- Status: FIXED
- Symptom: After adding the mapping, the initial regex still expected `estimated remaining time exceeded the investigation budget` while the chosen copy stated another attempt did not fit.
- Error output: focused test reported 1 failed, 8 passed; received `The estimated time for another attempt did not fit within the remaining investigation budget.`
- Fix: Aligned the assertion with the intended plain-English wording. The focused reason/verdict tests then passed (15 passed, 0 failed).
- Prevention: Assert the approved user-facing meaning rather than an unchosen synonym.

### C-ERR-056 - Verdict screen linked to a certificate absent from a FAILED investigation
- Date / Day: 2026-11-30 / calendar Day 6
- Area: C30 real-data verdict and certificate screen
- Status: FIXED
- Symptom: For `inv_5bcd16fe22e9e170`, `GET /report` has candidate verdict `NOT_EVALUATED` and no `certificate`; `GET /certificate.pdf` returns HTTP 404, but the screen always displayed an active PDF link.
- Error output: test-first VerdictPage test failed because the no-certificate explanation was absent; live endpoint returned `404`.
- Fix: Show the PDF link only when the API report contains a certificate; otherwise explain that none was issued.
- Verification: Focused VerdictPage: 7 passed, 0 failed. Full frontend Vitest: 13 files, 86 passed, 0 failed; typecheck and ESLint passed. Rebuilt frontend served HTTP 200.
- Prevention: Gate certificate actions on the API report's certificate data.

### C-RES-052 - C30 checked all seven screens against three live investigations
- Date / Day: 2026-11-30 / calendar Day 6
- Outcome: DONE. No browser screen was viewed interactively: Computer Use reported `Browsers: Error: The browser access host is unavailable`. All screens were checked against real API responses and captured with headless Chrome (no added dependency).
- Live investigation facts: `inv_6a50669c6a20d219` is UNRESOLVED while its deterministic report is GUILTY; it has 1 attempt, 6 holdouts (4 passed, 2 failed), and 33 persisted events. The courtroom now explains `budget: attempt_estimate` in plain English. The verdict shows GUILTY and all check states, including failed business-contract/adversarial/holdout checks. The failed-feedback detail now exposes the real `already_fully_refunded` status mismatch (observed 422, allowed 409); holdout-related text is filtered, leaving only aggregate counts.
- `inv_5bcd16fe22e9e170` is FAILED / NOT_EVALUATED with 1 attempt and 14 events. Event provenance is Detective REPLAY (`recording.origin=live-recorded`, model `openai/gpt-oss-120b`) and Defense LIVE. Its report has no certificate; its PDF endpoint returned 404, now shown as no certificate issued rather than a broken link.
- `inv_3aedb100ce35ab2d` is COMPLETED / UNPROVEN with 2 attempts, holdouts 7/7/0 (total/passed/failed), and 30 events.
- Screen-by-screen: docket OK (4 live incidents); project timeline OK (100 returned items); feasibility OK (investigation + feasibility endpoints); courtroom OK (investigation + trial + all persisted event pages); split timeline OK (results endpoint); verdict/certificate OK with the absent-certificate handling above; counterfactual U07 OK (three timelines use the results endpoint's reported runs and missing values remain explicit).
- API verification: 26 calls across all screens; 25 returned HTTP 200. The one HTTP 404 was the expected missing certificate for the FAILED/NOT_EVALUATED investigation above; the UI now handles that state explicitly.
- Screenshots: 17 PNGs under `docs/screenshots/g3/` (docket and project timeline once each, plus feasibility, courtroom, split timeline, verdict and counterfactual for each of the three IDs). All are headless Chrome captures at 1440×1000. No interactive screens; screenshots only.
- Verification: Frontend Vitest: 13 files, 86 passed, 0 failed; `npm run typecheck` passed; `npm run lint` passed. Focused VerdictPage: 7 passed, 0 failed. No Prettier run and no new dependency.
- Verdict follow-up: For GUILTY, “Why this verdict” now leads with the API's latest non-holdout `feedback_for_defense` reason, then shows the API-reported fixture limitation below it. Retook all three verdict screenshots.
- Verification after follow-up: Focused VerdictPage 7 passed, 0 failed; full frontend Vitest 13 files, 86 passed, 0 failed; typecheck and ESLint passed. The retaken screenshots are the three `*__verdict.png` files in the same 17-PNG set.
- Notes: Rebuilt the compose frontend; it returned HTTP 200. Existing backend/API files were not changed. The screen check used curl.exe for endpoint evidence and the existing browser stack.

### C-ERR-057 - C30 GUILTY report led with fixture limitation instead of API check feedback
- Date / Day: 2026-11-30 / calendar Day 6
- Area: C30 verdict explanation
- Status: FIXED
- Symptom: On `inv_6a50669c6a20d219`, “Why this verdict” showed the synthetic historical-database limitation without the failing check's 422-versus-409 detail.
- Error output: Test-first VerdictPage case failed because the “Why this verdict” region was absent for a GUILTY report.
- Fix: Always show the reason for GUILTY. Lead with the latest non-holdout feedback from the API attempt; render any API-reported limitation below it.
- Verification: Focused VerdictPage 7 passed, 0 failed; full frontend Vitest 13 files, 86 passed, 0 failed; typecheck and ESLint passed. Retook and visually checked all three verdict screenshots.
- Prevention: For GUILTY, prefer a deterministic check explanation from API data over a synthetic-data limitation.

### C-ERR-058 - C33 cancel regression fixture used a state outside the API contract
- Date / Day: 2026-11-30 / calendar Day 6
- Area: C33 courtroom cancel-refusal test
- Status: FIXED
- Symptom: Frontend typecheck rejected the new test fixture with `TS2322`: `"RUNNING"` is not assignable to the generated `InvestigationState` union.
- Root cause: The backend's investigation state uses stage names such as `VALIDATING`; `RUNNING` only appears in event payload state.
- Fix: The active-investigation test now uses the contract-valid `VALIDATING` stage.
- Verification: `npm run typecheck` passed.
- Prevention: Build UI fixtures from generated contract values rather than related event-state values.

### C-RES-053 - C33 docket guest controls and refusal handling (DEC-063)
- Date / Day: 2026-11-30 / calendar Day 6
- Outcome: DONE. The docket consumes generated `DemoStatus`, displays the guest's remaining runs per hour plus active-run capacity and kill-switch state, and reports start/reset/context/cancel refusals from stable error codes. A case already running for another visitor links to its courtroom. API calls remain on relative `/api/v1` paths so the browser carries the HttpOnly session cookie through the Vite proxy.
- Verification: Test-first focused regression suite: 4 files, 60 passed, 0 failed. Full frontend Vitest: 13 files, 108 passed, 0 failed. `npm run typecheck` passed; `npm run lint` passed. No Prettier run and no new dependency.
- Notes: Replaced the hand-written `rate_limit_per_minute` type with the generated `DemoStatus`; guest payloads missing `runs_left_this_hour` fail closed as `INVALID_DEMO_STATUS`.

### C-ERR-059 - Defense search-text validation was logged as a schema failure
- Date / Day: 2026-11-30 / calendar Day 6
- Area: C32 provider request validation log / C33 follow-up
- Status: FIXED
- Symptom: A live Defense output with valid response shape but a search string absent from its editable file logged `validation_error_class: schema`.
- Error output: Test-first MockTransport regression failed: expected `['search_text', 'search_text']`, got `['schema', 'schema']`.
- Root cause: `DefenseEditSearchError` was grouped under schema validation when attaching the error class to the provider-request trace.
- Fix: The service now records `search_text` for that semantic validation failure; response and retry behavior are unchanged.
- Verification: Regression passes; `agents/scripts/check.sh`: 25 files formatted, Ruff passed, mypy strict passed for 14 source files, pytest 99 passed, 0 failed.
- Prevention: Keep gateway-log failure classes specific to the validation that failed.

### C-ERR-060 - C33 follow-up test needed Ruff formatting
- Date / Day: 2026-11-30 / calendar Day 6
- Area: Defense provider-log regression test
- Status: FIXED
- Symptom: First `agents/scripts/check.sh` run stopped because `tests/test_groq.py` would be reformatted.
- Fix: Ran `uv run ruff format tests/test_groq.py`.
- Verification: The full check script passed afterward.

### C-RES-054 - Defense search-text log class follow-up
- Date / Day: 2026-11-30 / calendar Day 6
- Outcome: DONE. Provider-request log entries for Defense search-text validation failures now use `search_text` instead of `schema`.
- Verification: Focused MockTransport regression: 1 passed, 0 failed. `agents/scripts/check.sh`: Ruff format 25 files, Ruff lint passed, mypy strict 14 source files passed, pytest 99 passed, 0 failed.
- Notes: No real provider call or dependency change.

### C-ERR-061 - C34 check script caught Ruff formatting in new provider tests
- Date / Day: 2026-11-30 / calendar Day 6
- Area: C34 provider retries and request logging
- Status: FIXED
- Symptom: The first full check stopped because `provider.py` and `test_groq.py` would be reformatted.
- Fix: Ran `uv run ruff format src/agents/provider.py tests/test_groq.py`.
- Verification: The full check script then passed.

### C-RES-055 - C34 idempotency retries, role strict-mode memory and safe Groq diagnostics
- Date / Day: 2026-11-30 / calendar Day 6
- Outcome: DONE. `PROVIDER_TIMEOUT` and `PROVIDER_RATE_LIMITED` results are removed from durable idempotency storage so the same body/key can retry. Final errors and UNCERTAIN remain sticky. A role whose strict schema is refused switches to non-strict for subsequent generate and repair requests in the running provider. Provider-request log lines include Groq error code/type strings and numeric token-limit headers, never error message text.
- Verification: C34 focused MockTransport suite: 7 passed, 0 failed. `agents/scripts/check.sh`: Ruff format 25 files, Ruff lint passed, mypy strict 14 source files passed, pytest 106 passed, 0 failed.
- Notes: Tests use MockTransport; no real API call and no new dependency.

### C-ERR-062 - C35 recording tests had a stale inventory and required-key set
- Date / Day: 2026-12-01 / calendar Day 7
- Area: C35 run 7 recording registration
- Status: FIXED
- Symptom: The first `agents/scripts/check.sh` run failed two recording assertions: the suite expected 10 files and an 8-key required set.
- Root cause: The existing inventory assertions had not been updated for the three new RES-095 live recordings.
- Fix: Updated the expected inventory to 13 files and added the three exact run 7 keys to the expected live-recording and required-key sets.
- Verification: The full check script passed after the expectation update.

### C-RES-056 - C35 stored run 7 Defense and Prosecutor answers as exact-key recordings (RES-095)
- Date / Day: 2026-12-01 / calendar Day 7
- Outcome: DONE. Copied the two Defense candidates and one Prosecutor candidate unchanged to their source-named files. Registered their exact keys in `required-keys.txt` and listed the recording files, origins, prompts and run context in `KEYS.md`. No placeholders or existing recordings were changed.
- Integrity: Each destination SHA-256 matched its source file. All three metadata records retain `origin=live-recorded`, model `openai/gpt-oss-120b`, and their original replay key and prompt hash.
- Verification: `agents/scripts/check.sh`: Ruff format 25 files, Ruff lint passed, mypy strict 14 source files passed, pytest 106 passed, 0 failed. Recording schema/provenance validation and replay-completeness checks passed.

### C-ERR-063 - C36 no-R0 assertion needed to account for the status icon
- Date / Day: 2026-12-01 / calendar Day 7
- Area: U07 candidate empty-state regression test
- Status: FIXED
- Symptom: The first test query did not match the no-R0 status text because the status element includes its visible icon marker.
- Fix: Assert the distinctive text with a regular expression.
- Verification: Frontend Vitest: 13 files, 110 passed, 0 failed.
- Prevention: Query user-visible status text without requiring the decorative marker.

### C-RES-057 - C36 candidate counterfactual shows last-attempt R0 (RES-096)
- Date / Day: 2026-12-01 / calendar Day 7
- Outcome: DONE. The candidate timeline now loads `/results` and `/trial`, finds the greatest attempt number, and displays only candidate runs for that attempt's patch that contain replay case R0. It shows an explicit missing-R0 state when the API has no such run. Other candidate case runs remain on the split timeline.
- Live API verification: For `inv_9c4f700e7b7858c6`, attempt 2 maps to three R0 repeats with HTTP 409/PASS; attempt 1 maps to R0 HTTP 422/FAIL. The candidate column displayed only the final-attempt R0 run(s), including fixture digest, steps, row changes and mock calls. For `inv_6a50669c6a20d219`, the attempt's R0 reports HTTP 422/FAIL.
- Screenshots: Retook and visually checked `investigations__inv_9c4f700e7b7858c6__counterfactual.png` and `investigations__inv_6a50669c6a20d219__counterfactual.png` under `docs/screenshots/g3/` with headless Chrome at 1440x1000 against the live API.
- Verification: Test-first regression confirmed the prior PR5 leak; focused U07: 5 passed, 0 failed; full frontend Vitest: 13 files, 110 passed, 0 failed; typecheck passed; ESLint passed. No Prettier run and no dependency changes.

### C-RES-058 - C37 S20 refresh coverage, D08 plain-text UI coverage, and Codex suites
- Date / Day: 2026-12-01 / calendar Day 7
- Outcome: DONE. X04 S20 is covered by `Courtroom U04 > restores durable trial events once and stops reconnecting after COMPLETED` (also exercised for UNRESOLVED, INCONCLUSIVE, and FAILED). It mounts, reloads/remounts mid-trial, restores persisted events 1–2, resumes SSE with `Last-Event-ID: 2`, and displays all events 1–4. Added `renders injected agent message text literally without creating markup or links`: attacker-supplied markup and markdown-like text appears literally, with no image or link element. Existing React text rendering already met the behavior.
- Verification: Focused CourtroomPage Vitest: 22 passed, 0 failed. Full frontend Vitest: 13 files, 111 passed, 0 failed; `npm run typecheck` and `npm run lint` passed. `agents/scripts/check.sh`: Ruff format 25 files, Ruff lint passed, mypy strict 14 source files passed, pytest 106 passed, 0 failed. MCP: build passed, 4 passed, 0 failed. Python SDK: 2 passed, 0 failed. Node SDK: build passed, 2 passed, 0 failed.

### C-ERR-064 - C38 Node integration test had strict TypeScript build errors
- Date / Day: 2026-12-02 / calendar Day 8
- Area: SDK Node opt-in API integration test
- Status: FIXED
- Error output: `test/api.integration.test.ts(2,29): error TS2305: Module '"node:http"' has no exported member 'AddressInfo'.` `test/api.integration.test.ts(64,13): error TS7022: 'docketResponse' implicitly has type 'any' because it does not have a type annotation and is referenced directly or indirectly in its own initializer.`
- Fix: Imported `AddressInfo` from `node:net` and typed the fetch result as `Response`.
- Verification: Node SDK `npm test` built successfully and passed 2 tests with the opt-in API test skipped; the opt-in run later passed all 3 tests.

### C-ERR-065 - C38 SDK integration used an unregistered service name
- Date / Day: 2026-12-02 / calendar Day 8
- Area: SDK API-ingest integration tests
- Status: FIXED
- Error output: `UNKNOWN_SERVICE`: `service codex-c38-python-b10ddf209a3f4c3795b93bf9df41ba30 is not registered`.
- Fix: Use the registered `payment-service` and identify the submitted event by its unique request path in incident evidence.
- Verification: Python SDK opt-in integration: 3 passed; Node SDK opt-in integration: 3 passed.

### C-RES-059 - C38 MCP tools and both SDKs verified against compose API
- Date / Day: 2026-12-02 / calendar Day 8
- Outcome: DONE. Added opt-in API integration coverage for every MCP tool and one real `/ingest/events` failure event per SDK. Documented the MCP tool surface and both SDK integrations. The SDK tests use the registered `payment-service`, ingest credentials for posting, and admin credentials for reading incident evidence.
- Kiro MCP registration entry (Kiro expands `${TM_API_TOKEN}` from the local environment; no token value is committed):
  ```json
  {
    "mcpServers": {
      "time-machine": {
        "command": "node",
        "args": ["C:\\Users\\kumar\\Downloads\\XOXO\\time-machine-codex\\mcp\\dist\\src\\index.js"],
        "env": {
          "TM_API_BASE_URL": "http://127.0.0.1:18080/api/v1",
          "TM_PROJECT_ID": "prj_demo",
          "TM_API_TOKEN": "${TM_API_TOKEN}"
        }
      }
    }
  }
  ```
- Verification: `agents/scripts/check.sh`: Ruff format 25 files, Ruff passed, mypy strict 14 source files passed, pytest 106 passed, 0 failed. Frontend: Vitest 13 files, 111 passed, 0 failed; typecheck and ESLint passed. Opt-in MCP compose suite: build passed, 5 passed, 0 failed, 0 skipped (all 7 tools exercised, replay mode confirmed). Python SDK compose suite: 3 passed, 0 failed. Node SDK compose suite: build passed, 3 passed, 0 failed. No Prettier run and no dependencies added.
