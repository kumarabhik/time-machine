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
