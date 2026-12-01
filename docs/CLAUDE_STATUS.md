# Claude Code status (DEC-066)

Claude Code's results, errors and decisions while it works in `../time-machine-claude` on `feat/claude-v1`. Same templates as [SYSTEMS.md](../SYSTEMS.md), with `CC-RES-###`, `CC-ERR-###` and `CC-DEC-###` IDs. Kiro copies these into SYSTEMS.md when it merges (DEC-053). Tasks: [CLAUDE_TASKS.md](CLAUDE_TASKS.md).

## Session 1 (2026-12-01)

**Rule 0 read:** AGENTS.md, CLAUDE.md, docs/CLAUDE_TASKS.md, WHAT_AM_I_DOING_NOW.md, ROADMAP.md, PLAN_10_DAYS.md, docs/WORK_SPLIT.md, docs/KIRO_LOG.md and README.md in full. SYSTEMS.md: the log rules and templates, the baseline PD table, RES-066 to RES-098, DEC-061 to DEC-066 and the ERR-047 entry. Design doc: §32.10, §32.11, §33.19 (the J rows), §33.23, §35.4, §35.5. **Not read in full:** the rest of SYSTEMS.md and of the design doc, the other docs (`KIRO_STATUS.md`, `CODEX_STATUS.md`, `CODEX_TASKS.md`, `KIRO_TASKS.md`, `EDGE_CASE_AUDIT.md`, the review, the specs, the steering files, the agent prompts). These tasks change only docs and the evaluation harness.

Day 7 of 10 (calendar Dec 1), phase v1, gate G4 next (Dec 2 evening IST).

---

## Results

### CC-RES-001 - X07 measured evaluation: harness, golden and system numbers, docs/EVALUATION.md (CC1)
- **Date / Day:** 2026-12-01 / Day 7
- **Outcome:** MEASURED. X07 can be ticked by Kiro after review.
- **Built:**
  - `scripts/eval/stats.py`: exact two-sided Clopper-Pearson interval (standard library, bisection on the binomial CDF), `rate()` prints "k of n (x%, 95% CI lo% to hi%)", `timing()` prints n, median, min, max and never p95.
  - `scripts/eval/golden_eval.py`: runs `go test -count=1 -json -run '^(TestGolden_|TestJ_)' ./internal/judge/`, classifies all 41 leaf tests (23 bad, 5 good with J14 a duplicate of G1, 13 evidence missing), reads each leaf's real outcome. A failing leaf's verdict comes from its own `verdict = "X"` message or is UNKNOWN (never counted as caught); a missing or skipped leaf is reported missing; an unclassified golden test stops the report (exit 2). No golden expectation was changed (Rule 7.2).
  - `scripts/eval/system_eval.py`: read-only `psql` through `docker exec time-machine-tm-db-1`: the 12 patch attempts of the 7 live runs, reproduction counts, attempt timings.
  - `scripts/eval/run_eval.sh`: one command for all three.
  - `tests/eval/test_eval_harness.py`: 15 tests. The design §35.4 interval table (0 of 7, 10, 15) and its n = 36 claim, a known interior value (5 of 10: 0.187086 to 0.812914), bad inputs refused, a failing leaf with and without a verdict, a missing and a skipped leaf, an unclassified test, exit codes 0, 1, 2 and no numbers on a harness error.
  - `docs/EVALUATION.md`; README "Measured evaluation" now summarises and links it.
- **Commands and counts:**
  - `python -I -m unittest discover -s tests/eval`: **Ran 15 tests, OK.**
  - `uvx ruff check scripts/eval tests/eval`: All checks passed. `uvx ruff format --check`: clean.
  - `bash scripts/eval/run_eval.sh`: exit 0. Golden: **41 leaf tests passed, 0 failed** (go test 25.8 s). Catch rate **22 of 23** (95% CI 78.1% to 99.9%); false validation **0 of 23** (0% to 14.8%); false conviction **0 of 4** (0% to 60.2%); good PROVEN 3 of 4 (J25 MITIGATED by design); broken evidence accepted 0 of 13 (0% to 24.7%).
  - Live (case reports, no rate; at most 3 runs share a setup): 12 attempts, 9 judged (7 GUILTY, 1 UNPROVEN, 1 PROVEN), 3 not judged.
  - Reproduction: G3 counted pass **12 of 12** (73.5% to 100%); all stored **81 of 83** (91.6% to 99.7%); the 2 misses are ERR-047 (refund before route setup).
  - Timing: verified REPLAY attempt n = 14, median 110.4 s (min 105.3, max 190.4); LIVE attempt n = 5, median 169.0 s; whole REPLAY trial n = 7, median 348.8 s; reproduce only n = 9, median 9.0 s.
- **Not used:** `sandbox_runs.started_at/completed_at`. For the CANDIDATE runs of one patch they span 8.6 to 147.3 s, which contradicts the verify durations in RES-089 (3 min 43 s) and RES-095; the attempt time is measured from `patches.created_at` to `verdicts.issued_at` instead. See the request below.
- **No live LLM call was made.**

### CC-RES-002 - L06 README for judges and the draft submission (CC2)
- **Date / Day:** 2026-12-01 / Day 7
- **Outcome:** DONE (draft). L06 stays open for the user's items (video link, public repo, hosted demo, the rules re-read) and the final version on Day 10.
- **README.md** rewritten for a judge: the pitch and the demo story (live RES-095) first; a real verdict screenshot labelled as live run RES-089; the keyless demo steps (build demo history, images, fixture template, `docker compose up`, `bash tests/deploy/g3_demo.sh 1`) with the expected output copied from `g3_demo.sh`'s print format and RES-096; the measured results from CC-RES-001; honest limits (synthetic data, replay vs live, APPROXIMATE fidelity, small samples, the 63.2% repeat limit, the Groq free tier, Docker isolation, x86 only); "what works" with the command or RES behind each row. The old "Not yet: an end-to-end trial" text is gone (G3 passed, RES-096). The fresh-checkout line says "not yet verified" until CC3.
- **docs/SUBMISSION.md** (new): pitch, what it does, measured results, how it was built (three agents and their paths, by DEC), **How Kiro was used** built only from dated KIRO_LOG entries, with what the log says was *not* done: `/spec new` not run and 3 of 4 core specs not generated (F03); hooks and steering written by Claude Code outside Kiro, then observed firing or loaded; the DEC-059 hook bypass; MCP not claimed (Context7 configured, no logged call; `mcp/` not registered in Kiro). Pre-existing components from `go.mod`, `agents/pyproject.toml`, `frontend/package.json`, `mcp/package.json`, `warden/CMakeLists.txt`. A `[USER]` checklist.
- **Checked against the source, not memory:** `git log --all --grep='^Kiro-Spec:'`: 27 commits, all `patch-court-trial/<task>`. v2 prompts first added 2026-11-28 10:30 UTC, after RES-074 (05:53 UTC), so RES-074 ran v1. DEC-059's text. KIRO_LOG's three "spec after code" notes. Unmeasured claims removed before commit (a disk-size figure; "about 6 minutes" became RES-096's 5.5).
- **Not done:** no screenshot was retaken; the README image is an existing one from `docs/screenshots/g3/`.

### CC-RES-003 - L03 fresh x86 install, documented (CC3)
- **Date / Day:** 2026-12-01 / Day 7, 13:53:33 to 14:01:33 UTC
- **Outcome:** DONE for x86-64. L03 stays `[~]`: ARM needs an ARM machine from the user, and it is not claimed.
- **Machine:** AMD Ryzen 7 4800H, Windows 11 Home, Docker Desktop 29.2.1 (WSL2 kernel 6.18.58.1), Go 1.26.3, Python 3.11.9, uv 0.11.2.
- **Starting state:** a clean worktree of `main` at `3fb8af6` (plus docs-only commits), with **no `var/` and no `.env`**. The main stack (`time-machine-*`) kept running and was not touched. No `tm-fresh` volumes existed, and port 28080 was free.
- **Steps and results, in order (the README's fresh-machine steps):**
  1. `uv run --no-project python -I scripts/build_demo_history.py --verify`: c0 to c3 verify ok, SHAs `08aef5c`, `f7f87e9`, `13503dd`, `6416d3f` (the same as documented, so the build is deterministic), 1 min 15 s.
  2. `bash scripts/build_images.sh`: `OK: tm-runner:latest tm-runtime:latest tm-warden:latest`, 25 s. These tags are shared with the main stack; they were rebuilt from source identical to `main` (`git log main..feat/claude-v1` touches docs and `scripts/eval` only).
  3. `bash tests/deploy/fresh_install.sh` (project `tm-fresh`, its own volumes, API on 28080; it runs `docker compose up --build --wait` for the databases, `scripts/build_fixture_template.sh`, then api, worker, docker-proxy and agents): **exit 0, real 8 m 0.5 s.**
     - e2e_reproduce: `inv_b31caea5375c4a66` COMPLETED MATCHED APPROXIMATE.
     - `g3_demo.sh 1`: zero_installments, missing_customer and fake_fix_refund each COMPLETED MATCHED APPROXIMATE; missing_context WAITING_FOR_CONTEXT NOT_ATTEMPTED FORENSIC; refund trial `inv_aa2040f25cf6e9dc` `verdicts ['GUILTY', 'PROVEN'] | agent messages 4 | not REPLAY []`; **G3: 1 of 1 runs passed**.
     - `agent calls: 4, recording misses: 0`; `containers left: 0`. Afterwards no `tm-fresh` volume and no `tm.owner=fresh` container remained (checked).
- **Not covered by this run:** the `frontend` container (the fresh override has no UI port, and the script never starts it), and a machine without the base images (`postgres:16-alpine`, Go, Python and Node build images were already in the local Docker cache, so nothing was downloaded from scratch). No live LLM call was made.
- **README:** the "Run the demo" section now states this verification and its limits.

_None yet._

---

## Decisions

### CC-DEC-001 - How golden rows are grouped for the X07 rates
- **Date / Day:** 2026-12-01 / Day 7
- **Category:** Process (evaluation method, §32.11, §35.4)
- **Decided by:** agent (Claude Code); for Kiro and the user to confirm on review
- **Status:** ACCEPTED (provisional)
- **Context:** §32.11 defines catch rate, false validation and false conviction over "bad" and "good" patches, but the golden suite also has rows where the patch is fine and the evidence is broken (G10, J16 to J20, J22, J24), and some rows are split into subtests.
- **Decision:** one unit per leaf test. Bad patch: wrong under the contract (G3 to G9, J01 to J12, J17a, J23). Good patch: correct with full evidence (G1, G2, J15, J25; J14 is the same input as G1 and is not counted twice). Evidence missing or untrusted: its own row, metric "judged PROVEN or MITIGATED". The expected verdict is what the test asserts; where it differs from design §33.19 (J10b UNPROVEN vs J10 GUILTY; J17a GUILTY per K-DEC-004) EVALUATION.md says so.
- **Affects:** `scripts/eval/golden_eval.py`, docs/EVALUATION.md

---

## Requests to Kiro

1. **`investigations.llm_mode` says `replay` for the live runs RES-085 to RES-095.** The live switch was set on the worker and agents only, and the column is written by the API. Patch provenance (`LIVE`) is right. Either record the mode the agent calls really used, or document that the column is the API's mode. EVALUATION.md discloses it.
2. **`sandbox_runs` timestamps for CANDIDATE runs** do not cover the verify stage (8.8 s span for 57 runs in RES-095's attempt 1). Worth checking whether `started_at`/`completed_at` are set per run or at write time.
3. **ROADMAP:** X07 can be ticked after your review (CC-RES-001).
4. **SYSTEMS.md has DEC-059 three times, word for word** (found while checking SUBMISSION.md). Probably a copy-script repeat; the log is append-only, so a short note entry may be the fix.
