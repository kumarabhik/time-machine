# What Am I Doing Now

> The live status board. Updated at the **start** and **end** of every task, and before any long operation.
> If a chat is compacted or a new window starts, this file is the handoff: read it right after [AGENTS.md](AGENTS.md).
> When a roadmap item turns `[x]` in [ROADMAP.md](ROADMAP.md), **remove it from this file** (its result goes to [SYSTEMS.md](SYSTEMS.md)).

**Last updated:** 2026-11-26 ~00:45 IST (session 3) · calendar Day 2 of 10, work at plan Day 4 · Phase: v1 · Design **v3.1** (§34)
**Updated by:** Claude Code
**Gates:** **G1 PASSED** (RES-020) · **G2 PASSED** (RES-022) · next is **G3**: full demo end to end 3× in a row

---

## Now

**Task:** **J04 fail-closed Judge**, test-first from golden G1–G10 and the J-tests (session 4; Claude Code work, OD-06 still open). G2 (RES-022) and M01 (RES-023) are done.
- **PAUSED for OD-06.** Design §34.3 assigns J01–J09 and A01–A07 to the Kiro spec `patch-court-trial`, and its spec files must be committed **before** the code. Building J04 in Claude Code now would remove the main Kiro story for good. Waiting for the user: (a) run `/spec new patch-court-trial` in kiro-cli first, or (b) Claude Code builds it, labelled as such.
- Found: `tests/golden/` is empty. The G1–G10 expected verdicts are defined in design §32.10 and can be transcribed (not invented).
- Note: S01–S03, R01 and the M01 collector were in the planned Kiro specs `sandbox-and-warden` and `replay-manifest`. They are now built by Claude Code (labelled in RES-022/023). Any later Kiro spec for them must be marked `post-hoc`.

## Next up (design §34.10 order)

1. **Then:**
   - J04 fail-closed Judge (test-first from golden G1–G10), J01 patch applier
   - A01–A03, A05, A08 agents in replay mode; R07 fixed seed IDs + content-keyed cache
   - J05 + M04 + R02: the refund GUILTY → PROVEN aha moment; D09 real recorded bad patch
   - U04/U06/U10 courtroom + verdict screens
   - S08 clone pool + timing; J07; J08
   - L08 + L02 hosting; fresh-install test; G3; video

## Blockers / waiting on the user

- **OD-06:** Kiro specs vs Claude Code for the remaining modules (affects the "Implementation" criterion).
- **F03:** run the 4 `/spec new` commands in kiro-cli; `/hooks` to confirm the hooks.
- **Commit permission:** the repo has **no commits**. Say "commit".
- **OD-01** license · **OD-05** GitHub repo · **OD-02** LLM provider (Day 5).

## How to run things (handoff)

- **Databases:** `docker compose up -d --wait tm-db sandbox-db` (55432 / 55433). After any Docker restart, check that each port reaches the right server (ERR-016). Never touch docviewer (5432/8080/5173).
- **All backend tests:** `cd backend && TM_TEST_DATABASE_URL="postgres://tm:tm@127.0.0.1:55432/timemachine?sslmode=disable" go test ./...` (109 passing)
- **Contracts:** `bash scripts/gen-contracts.sh` (33 checks + regenerate Go/TS/Python)
- **Demo history:** `uv run --no-project python -I scripts/build_demo_history.py --verify`, then `uv run --no-project python -I scripts/sync_fixture_shas.py` (SHAs change whenever demo code or the vendored SDK changes). Current: c0 08aef5c · c1 f7f87e9 · c2 13503dd · c3 6416d3f
- **Template DB:** `bash scripts/build_fixture_template.sh`
- **Chaos / G1:** `bash tests/chaos/run_chaos.sh` (6/6)
- **Images:** `bash scripts/build_images.sh` (tm-warden, tm-runtime, tm-runner; rerun after changing `cmd/runner`)
- **G2 / sandbox:** `cd backend && TM_SANDBOX_DATABASE_URL="postgres://sandbox:sandbox@127.0.0.1:55433/sandbox?sslmode=disable" go test ./internal/replayengine/` (6 Docker tests; ~30 s warm)
- **Frontend:** `cd frontend && npm run typecheck && npm run lint && npm test` (23 passing)
- **Never** pass code with backticks through `bash -c`/`python -c` (ERR-014, ERR-023): use script files or the edit tool.

## Session handoff notes

- Day 1: F01 F02 F06 F07 D01 D02. Day 2 run: D03–D07, I01–I03, I05, I06, S05.
- Day 3 run: T01 I04 U01 F04.
- Session 2: R04 R05 M02 M03 U02 U03; review written (`docs/reviews/2026-11-25-judge-panel-review.md`).
- Session 3:
  - Docker recovered; ports were cross-wired, fixed by recreating the containers (ERR-016).
  - All DB suites pass; **G1 passed**.
  - Applied the review: F-1, F-2, F-3, F-5, F-11 fixed with tests; F-9/F-14 contract changes; plain-English copy; design v3.1 §34; README pitch; 9 new roadmap items.
- Session 4: S01 S02 S03 S06 R01 R06 → **G2 passed** (RES-022, ERR-024, ERR-025, DEC-023). M01 done (RES-023). Next: J04.
