# What Am I Doing Now

> The live status board. Updated at the **start** and **end** of every task, and before any long operation.
> If a chat is compacted or a new window starts, this file is the handoff: read it right after [AGENTS.md](AGENTS.md).
> When a roadmap item turns `[x]` in [ROADMAP.md](ROADMAP.md), **remove it from this file** (its result goes to [SYSTEMS.md](SYSTEMS.md)).

**Last updated:** 2026-11-26 (session 5) · calendar Day 2 of 10, work at plan Day 4 · Phase: v1 · Design **v3.1** (§34)
**Updated by:** Claude Code
**Gates:** **G1 PASSED** (RES-020) · **G2 PASSED** (RES-022) · next is **G3**: full demo end to end 3× in a row

---

## Now

**State at handoff (2026-11-26, end of session 5).** Three agents; ownership in [docs/WORK_SPLIT.md](docs/WORK_SPLIT.md).
- **Claude Code (main):** batches 1–3 done (RES-024 to RES-052). Nothing in flight. The last 13 local commits on `main` are **not pushed** (push only when the user asks).
- **Codex** (`../time-machine-codex`, branch `feat/codex-agents`): **C1–C10 done**. 8 commits, clean worktree. `agents/scripts/check.sh` gives 48 passed, 1 skipped; the Docker image builds and `/healthz` answers. **Not merged yet.** Its requests are in `docs/CODEX_STATUS.md` on its branch.
- **Kiro** (`../time-machine-kiro`, branch `feat/kiro-patch-court-trial`): K1 spec committed (`ea9505f`). The user is giving it the A-1..A-5 answers and starting K2 (golden tests). Kiro's work in progress may be uncommitted: **never touch its worktree.** Its requests RQ-1..RQ-10 are in `docs/KIRO_STATUS.md` on its branch.
- kiro-cli was reinstalled with the official `install.ps1` (verified identical to cli.kiro.dev). Kiro CLI is now 3.6.2.

**Session 6 progress (2026-11-26, Claude Code):** Rule 0 read done. Kiro finished K2 + K3 (Judge, 61/61 tests) on its branch, not merged. Codex is waiting for the "Claude Code is done" message before C11.
- [x] Step 1: Codex merged (`015eb8a`), check.sh 48 passed 1 skipped, C- entries copied, RES-053.
- [x] Step 2: RQ-10 fixed (ERR-030, DEC-032). ERR-031 found: prompt version format mismatch, fixed in step 3.
- [x] Step 3: DEC-033 contract change (ERR-031, ERR-032), compose agents service, detective replay key (ERR-033, RES-054). agents check.sh is 1 failed until Codex C11 renames the recording.
- [ ] Step 4: Kiro RQ-4, RQ-1, RQ-2, RQ-11, then RQ-8 when the trial package exists. Also a DEC for the app-event shape (Kiro K-DEC-005 is provisional).

**Next steps for Claude Code, in order (written at the end of session 5):**
1. **Merge Codex** (`git merge --no-ff feat/codex-agents` on main), after reading its diff. Then copy `C-RES/C-ERR/C-DEC` from `docs/CODEX_STATUS.md` into SYSTEMS.md, keeping the C- IDs, and tick A01–A08 in ROADMAP only where its evidence meets the Definition of Done. Re-run `agents/scripts/check.sh` yourself.
2. **Fix RQ-10 (my bug, M1):** `agentclient.Do` builds the replay key only from `Call.Evidence`. Defense and Prosecutor send no evidence, so their key ignores the request fields. Fix: include a canonical hash of `Call.Fields` in the key (`agentkey.KeyInput`) for every role. Add a test that two Defense calls with different fields get different keys.
3. **Codex requests:**
   - add `IDEMPOTENCY_KEY_REUSED` to the `AgentError.error_code` enum in `contracts/agent-io.schema.json`, then regenerate with `bash scripts/gen-contracts.sh` (logged as a DEC);
   - align Prosecutor case IDs (agent output `P<n>` vs case-suite `PT|PR|H|HR`; this is also Kiro's RQ-9). Decide it in one DEC.
   - fix the `agents` compose service: Codex's `agents/Dockerfile` needs **build context = repo root** (`build: {context: ., dockerfile: agents/Dockerfile}`); drop the profile once it builds;
   - fill `agents/recordings/required-keys.txt` with real worker replay keys (after the RQ-10 fix, because the keys change).
4. **Kiro requests:**
   - RQ-1: export `stages.Deps.scenario` and `mockPlan`, or move them to a package.
   - RQ-2: link `demo/fixtures/mocks/payment_gateway-ok-v1.json` into `manifest.Dependencies` in the collector.
   - RQ-4: `repository.Tree` returning path, mode and size.
   - RQ-8: register `trial.Handler()` under `stages.JobTrial` and set `TrialInstalled`, once Kiro's trial package exists.
   - RQ-3: a typed compile error from `EnsureImage` (optional).
   - RQ-5, RQ-6, RQ-7: lower priority.
5. Then: run the full checks (backend `go test ./...` with both DB URLs; frontend from an uppercase `C:` path per ERR-029; `tests/deploy/check_isolation.sh`; `tests/deploy/e2e_reproduce.sh`), commit each step, and update this file.
- Blocked on the user: D09 (OD-02 LLM provider), L02 (OD-03 VM), L03 on an ARM machine, and the decision on whether a Kiro spec written without `/spec new` is acceptable for F03.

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
  - Batch 3: M1 to M10 (RES-044 to RES-052). Fresh install: `bash tests/deploy/fresh_install.sh`.
  - Compose stack: `docker compose up -d`, then `bash tests/deploy/check_isolation.sh` (15/15) and `bash tests/deploy/e2e_reproduce.sh` (COMPLETED / MATCHED).
