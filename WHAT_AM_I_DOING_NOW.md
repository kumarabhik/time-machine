# What Am I Doing Now

> The live status board. Updated at the **start** and **end** of every task, and before any long operation.
> If a chat is compacted or a new window starts, this file is the handoff: read it right after [AGENTS.md](AGENTS.md).
> When a roadmap item turns `[x]` in [ROADMAP.md](ROADMAP.md), **remove it from this file** (its result goes to [SYSTEMS.md](SYSTEMS.md)).

**Last updated:** 2026-11-26 (session 5) · calendar Day 2 of 10, work at plan Day 4 · Phase: v1 · Design **v3.1** (§34)
**Updated by:** Claude Code
**Gates:** **G1 PASSED** (RES-020) · **G2 PASSED** (RES-022) · next is **G3**: full demo end to end 3× in a row

---

## Now

**Work split (DEC-024, DEC-029):** three agents; see [docs/WORK_SPLIT.md](docs/WORK_SPLIT.md).
- **Kiro:** K1 to K5 ([docs/KIRO_TASKS.md](docs/KIRO_TASKS.md)) in `../time-machine-kiro`: spec, golden tests, Judge, patch applier, case validation.
- **Codex:** C1 to C10 ([docs/CODEX_TASKS.md](docs/CODEX_TASKS.md)) in `../time-machine-codex`: the Python agent service.

**Claude Code: batch 3 (session 5)**
1. M1 `internal/agentclient`: Go client for `POST /agents/{role}` (replay key, idempotency, deadline, response validation, provenance)
2. M2 Detective evidence assembler (manifest + baseline replay → labelled, normalized evidence)
3. M3 ANALYZING stage: call the Detective, store hypotheses, events
4. M4 J06 causal experiment runner (`internal/experiment`)
5. M5 J07 previous-commit counterfactual run
6. M6 J08 evidence ledger + certificate JSON (`internal/ledger`)
7. M7 U09 feasibility screen (`frontend/src/features/feasibility/`)
8. M8 D08 injection payloads in demo evidence + observable checks
9. M9 I09 ingest hot-row measurement (aggregate only if needed)
10. M10 L03 fresh-volume install check + agents compose service (profile until Codex ships C10)
- Current step: 10 (M10). Done: M1 (RES-044), M2+M3 (RES-045), M4 J06 (RES-046), M5 J07 (RES-047), M6 J08 (RES-048), M7 U09 (RES-049), M8 D08 part (RES-050), M9 I09 (RES-051)
- Blocked on the user: D09 (OD-02), L02 (OD-03)

## Next up (design §34.10 order)

1. **Kiro:** K1–K10 (J04, J01, J02, J03, J09, A01/A02/A08, U04).
2. **Claude Code, next batch (proposed):** wire Kiro's trial into the worker once K3 to K7 land, then J07 counterfactual, J08 ledger and certificate, L01 regression export, D08 injection trial, I09 ingest measurement. Earlier list (mostly done):
   - R07 fixed seed IDs + content-keyed cache
   - F-6 timing wins: parallel container start, cleanup off the critical path
   - the worker loop: manifest stage, then WAITING_FOR_CONTEXT, the cancel finisher and replay results, with J05 hooks for Kiro
   - D09
   - L08 socket proxy + L02 hosting
   - R03 OOM chaos check, Q04/Q05 remaining API + SSE, D08 injection trial
3. **Merge Kiro** when the user says so (docs/WORK_SPLIT.md).

## Blockers / waiting on the user

- **F03:** run the 4 `/spec new` commands in kiro-cli; `/hooks` to confirm the hooks.
- **kiro-cli:** installed and working (3.5.0); `kiro-cli whoami` says **Not logged in**. The user must run `kiro-cli login` (opens a browser).
- **GitHub:** pushed to **github.com/kumarabhik/time-machine** (PRIVATE, `main`, first commit `a82dc49`, 2026-11-26). Make it public before submission.
- **OD-01** license · **OD-02** LLM provider (Day 5).

## How to run things (handoff)

- **Databases:** `docker compose up -d --wait tm-db sandbox-db` (55432 / 55433). After any Docker restart, check that each port reaches the right server (ERR-016). Never touch docviewer (5432/8080/5173).
- **All backend tests:** `cd backend && TM_TEST_DATABASE_URL="postgres://tm:tm@127.0.0.1:55432/timemachine?sslmode=disable" TM_SANDBOX_DATABASE_URL="postgres://sandbox:sandbox@127.0.0.1:55433/sandbox?sslmode=disable" go test ./...` (17 packages)
- **Timing measurement:** add `TM_MEASURE=10` to the replayengine test command with `-run MeasureReplayTiming -timeout 30m`
- **Race detector (Linux):** see RES-027 (golang:1.26-bookworm container, mod cache mounted, `GOPROXY=off`)
- **Contracts:** `bash scripts/gen-contracts.sh` (33 checks + regenerate Go/TS/Python)
- **Demo history:** `uv run --no-project python -I scripts/build_demo_history.py --verify`, then `uv run --no-project python -I scripts/sync_fixture_shas.py` (SHAs change whenever demo code or the vendored SDK changes). Current: c0 08aef5c · c1 f7f87e9 · c2 13503dd · c3 6416d3f
- **Template DB:** `bash scripts/build_fixture_template.sh`
- **Chaos / G1:** `bash tests/chaos/run_chaos.sh` (6/6)
- **Images:** `bash scripts/build_images.sh` (tm-warden, tm-runtime, tm-runner; rerun after changing `cmd/runner`)
- **G2 / sandbox:** `cd backend && TM_SANDBOX_DATABASE_URL="postgres://sandbox:sandbox@127.0.0.1:55433/sandbox?sslmode=disable" go test ./internal/replayengine/` (6 Docker tests; ~30 s warm)
- **Frontend:** `npm run typecheck && npm run lint`, then the tests from an uppercase-drive path (ERR-029): PowerShell `Set-Location C:\Users\kumar\Downloads\XOXO\time-machine\frontend; npx vitest run` (29 passing). Never run Prettier (not configured).
- **Never** pass code with backticks through `bash -c`/`python -c` (ERR-014, ERR-023): use script files or the edit tool.

## Session handoff notes

- Day 1: F01 F02 F06 F07 D01 D02. Day 2 run: D03–D07, I01–I03, I05, I06, S05.
- Day 3 run: T01 I04 U01 F04.
- Session 2: R04 R05 M02 M03 U02 U03; review written (`docs/reviews/2026-11-25-judge-panel-review.md`).
- Session 3:
  - Docker recovered; ports were cross-wired, fixed by recreating the containers (ERR-016).
  - All DB suites pass; **G1 passed**.
  - Applied the review: F-1, F-2, F-3, F-5, F-11 fixed with tests; F-9/F-14 contract changes; plain-English copy; design v3.1 §34; README pitch; 9 new roadmap items.
- Session 4: S01 S02 S03 S06 R01 R06 → **G2 passed** (RES-022, ERR-024, ERR-025, DEC-023). M01 done (RES-023).
- Session 5:
  - Work split with Kiro (DEC-024; docs/WORK_SPLIT.md, docs/KIRO_TASKS.md; worktree ../time-machine-kiro).
  - Built R02, S04, R03, S07, S08, M04, M05, T04, M06, Q03 (RES-024 to RES-033, DEC-025, DEC-026, ERR-026).
  - Measured warm replay p50 6.96 s (n=10).
  - Batch 2: S08b, R07 (Go), W1 to W4 worker + stages, Q04 reads, Q05 SSE, R03b OOM, L08 proxy + F08 compose (RES-034 to RES-043, DEC-027, DEC-028, ERR-027, ERR-028).
  - Compose stack: `docker compose up -d`, then `bash tests/deploy/check_isolation.sh` (15/15) and `bash tests/deploy/e2e_reproduce.sh` (COMPLETED / MATCHED).
