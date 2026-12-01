# Claude Code tasks (DEC-066, 2026-12-01)

Read `AGENTS.md` first and follow Rule 0 (read every `.md` file). Kiro owns `main`, `contracts/`, `backend/`, the tracking files (`ROADMAP.md`, `SYSTEMS.md`, `WHAT_AM_I_DOING_NOW.md`, `docs/WORK_SPLIT.md`) and `docs/KIRO_LOG.md`; Codex owns `agents/`, `frontend/`, `mcp/`, `sdk/`. Claude Code works in its own worktree `../time-machine-claude` on branch `feat/claude-v1` (`git worktree add ../time-machine-claude -b feat/claude-v1 main`), merges `main` in (never rebase), never merges into `main` and never pushes. Kiro reviews and merges (DEC-053).

**Your paths:** `README.md`, `docs/EVALUATION.md` (new), `docs/SUBMISSION.md` (new), `scripts/eval/` (new), `tests/eval/` (new), `docs/CLAUDE_STATUS.md` (new; your status file with `CC-RES-###` / `CC-ERR-###` / `CC-DEC-###` entries, same template as SYSTEMS.md). Ask Kiro (in `docs/CLAUDE_STATUS.md`) for anything outside them.

**Honesty rules (AGENTS.md Rule 5.10, Rule 10, design §32.11, §33.23, §35.4):** no number goes in the README unless it was measured in this repo; every rate is "k of n" with an exact (Clopper-Pearson) 95% interval; golden (Judge) results and live (system) results are never pooled; "p95" only for n of at least 20; name the model and the mode (REPLAY / RECORDED / LIVE). A new live LLM call needs the user's explicit approval for that run (the Groq free tier allows 200,000 tokens a day).

## CC1 X07 measured evaluation (design §32.11, §33.23, §35.4)

1. **Golden (Judge), no LLM:** run the golden suite (`backend/internal/judge`, cases G1 to G10 and the J-tests, see `tests/golden/`) and report, from its real output, catch rate (bad judged GUILTY / bad), false validation (bad judged PROVEN / bad), false conviction (good judged GUILTY / good). Write the harness under `scripts/eval/` so the numbers are reproduced by one command; do not change any golden expectation (Rule 7.2).
2. **Live system results, already measured:** seven user-approved live runs exist (SYSTEMS.md RES-074, RES-085, RES-088, RES-089, RES-090, RES-093, RES-095; their investigations are in the `tm-db` database on this machine). Report each patch attempt's outcome, what changed between runs (prompt versions, fixes), and that conditions were not identical, so they are case reports, not a rate, unless at least 5 share the same setup. Do not run new live calls without the user's approval.
3. **Reproduction rate and timing:** from G3 (RES-096: 3 runs x 4 cases) and the stored investigations: baselines reproduced / attempted, median seconds per attempt (n stated).
4. Put the tables in `docs/EVALUATION.md`, link them from the README, state sample sizes, model `openai/gpt-oss-120b`, mode, and limitations.

## CC2 L06 README and draft submission

Update `README.md` so a judge can: understand the pitch in 30 seconds; run the keyless demo (`docker compose up`, then `bash tests/deploy/g3_demo.sh 1`, replay mode, no key); see the measured results (CC1); read the honest limits (synthetic data, replay vs live, APPROXIMATE fidelity, the Groq free tier). Draft `docs/SUBMISSION.md` (project description, how it was built, the Kiro section **only from dated entries in `docs/KIRO_LOG.md`**, disclosure of pre-existing components). Do not claim a Kiro feature that `KIRO_LOG.md` does not show.

## CC3 L03 fresh x86 install, documented

Run `bash tests/deploy/fresh_install.sh` (a separate `tm-fresh` project on its own volumes; it never touches the main stack) after Kiro's R07 change lands, record the exact steps and results in `docs/CLAUDE_STATUS.md`, and write the "fresh machine" steps into the README. ARM needs an ARM machine from the user; say so instead of claiming it.

**After each task:** a `CC-RES-###` entry with the exact commands and counts, a commit with trailer `Co-Authored-By: Claude Code`, then stop and report.

---

# Bonus features (DEC-067, 2026-12-01)

`git -C ../time-machine-claude checkout -b feat/claude-bonus main` (after the CC2 README fix is merged). One feature at a time; stop after each and report. **Each feature does every layer** (contract additions, migration, backend, UI, tests, docs) in new files and folders, plus your own additions to `contracts/` (new paths and schemas only; regenerate with `bash scripts/gen-contracts.sh`, never hand-edit generated code). Ask Kiro in `docs/CLAUDE_STATUS.md` before changing anything that exists. Test first for anything that decides a result (AGENTS.md Rule 4). Kiro's review adds the DEC-057 checklist: edge cases and failure paths tested; every numeric input bounded in the contract and the handler with boundary tests (0, 1, -1, max, max+1); every suite green; fail closed (MISSING or ERROR never becomes success). Kiro merges only if `bash tests/deploy/g3_demo.sh 3` still passes.

## CB1 P2-03 Git bisect replay and bisect view (design §24.1; migration 0007)

Given an investigation whose baseline MATCHED, find the first commit that fails: binary search between a known good commit (the previous commit that passes, J07) and the failing commit, replaying the same pinned scenario (same fixture, frozen time, seed, mocks) at each midpoint through the existing replay engine. Each step is a job (lease, fencing token, generation; one sandbox at a time within the investigation's admission limit). Outcomes per step: PASS, FAIL, or INCOMPATIBLE / FLAKY (does not build, or repeats disagree): skip that commit and say so; never guess. The result names the boundary pair, every step's commit, outcome and evidence hash, and states the assumptions (one regression, comparable environment). Contract: `POST /investigations/{id}/bisect` (202), `GET /investigations/{id}/bisect`. UI: `frontend/src/features/bisect/` (a step list with the boundary highlighted; labels on skipped steps). Demo history has c0 to c3; test on it (c0 good, c3 bad) and on synthetic histories with a skip.

## CB2 P2-07 pytest and Jest regression export (design §28.7, §24.3)

`GET /investigations/{id}/export?format=pytest|jest` next to the existing `format=go` (L01, `backend/internal/export`). Same rules as the Go export: captured values only in the JSON test data, never in generated code; expectations from the contract rule the Judge used; holdouts never exported. The generated tests must run: a pytest and a Jest test against the demo service (or a fake HTTP server) that fail on the bad commit's behaviour and pass on the PROVEN candidate's.

## CB3 P2-05 Human jury with logged overrides (design §28.1; migration 0009)

A human reviewer records ACCEPTED or REJECTED on a verdict (`investigations.human_decision` exists), with a required reason; an override of the Judge (accepting a GUILTY, rejecting a PROVEN) is logged in the evidence ledger and never changes the Judge's verdict or certificate. Admin only (guests get 403). Contract, handler, ledger entry, UI on the verdict screen, tests.
