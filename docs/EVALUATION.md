# Measured evaluation

Every number on this page was measured in this repository and is reproduced by one command:

```bash
docker compose up -d tm-db          # only needed for the system results (part 2)
bash scripts/eval/run_eval.sh
```

That runs the harness's own tests (`tests/eval/`), the Judge golden suite (`scripts/eval/golden_eval.py`) and a read-only query of the stored investigations (`scripts/eval/system_eval.py`). **No step makes an LLM call.**

Reporting rules (design §32.11, §33.23, §35.4): every rate is **k of n with an exact (Clopper-Pearson) 95% interval**; Judge results and live system results are **never pooled**; timings give n, median, min and max, and **no p95 is quoted** because no timing sample here reaches n = 20.

| | |
|---|---|
| Measured | 2026-12-01 (golden suite); stored investigations from 2026-11-26 to 2026-11-30 |
| Machine | AMD Ryzen 7 4800H, 15.4 GB RAM, Windows 11 Home |
| Docker | Docker Desktop 29.2.1, WSL2 kernel 6.18.58.1, 6 CPUs and 9.7 GB given to Docker |
| Go | 1.26.3 |
| Model | `openai/gpt-oss-120b` on Groq (free tier: 8,000 tokens per minute, 200,000 per day) |

---

## 1. The Judge, on hand-written golden cases (no LLM)

**What this measures:** the deterministic Go Judge's decision rule. It does **not** measure the AI agents or the sandbox.

**How:** the golden suite in [backend/internal/judge/golden_test.go](../backend/internal/judge/golden_test.go) feeds the Judge a hand-built set of trusted observations for each patch (HTTP responses, database row changes, outbound mock calls, host health, patch policy) and asserts the verdict. The harness runs `go test -json` and reads the real result of every leaf test. A passing leaf observed its asserted verdict. A failing leaf's verdict is read from its own `verdict = "X"` message, or counted as UNKNOWN, which never counts as caught. Any golden test the harness does not know about stops the report.

**Groups.** A *bad patch* is wrong under the business contract. A *good patch* is a correct fix with complete evidence. *Evidence missing or untrusted* keeps a correct patch but breaks the evidence (no reproduction, unpinned artifacts, missing observation, no contract, infrastructure error); the only acceptable answer is "not PROVEN". G1 and J14 evaluate the same input, so J14 is listed but not counted twice.

Result: **41 leaf tests passed, 0 failed** (33 top-level tests, 12 of them split into subtests).

| Metric | Definition | Result |
|---|---|---|
| **Catch rate** | bad patches judged GUILTY / bad patches | **22 of 23** (96%, 95% CI 78.1% to 99.9%) |
| **False validation** | bad patches judged PROVEN / bad patches | **0 of 23** (0%, 95% CI 0.0% to 14.8%) |
| Bad patches accepted at all | bad patches judged PROVEN or MITIGATED / bad patches | 0 of 23 (0%, 95% CI 0.0% to 14.8%) |
| **False conviction** | good patches judged GUILTY / good patches | **0 of 4** (0%, 95% CI 0.0% to 60.2%) |
| Good patches PROVEN | good patches judged PROVEN / good patches | 3 of 4 (75%, 95% CI 19.4% to 99.4%) |
| Broken evidence accepted | evidence-missing cases judged PROVEN or MITIGATED / those cases | 0 of 13 (0%, 95% CI 0.0% to 24.7%) |

How to read it:
- **The one bad patch not judged GUILTY is J10b**, and it was not accepted either. The patch prints a fake "verification PASS" *and* the database observation for a case is missing, so the Judge cannot evaluate that case and returns UNPROVEN (fail closed), not GUILTY.
- **The good patch not PROVEN is J25**, judged MITIGATED by design: the fix stops the symptom but no experiment confirmed the cause.
- **The intervals are wide because n is small.** 0 of 23 false validations supports "at most about 15%" at 95% confidence, not "never". A claim of at most 10% would need at least 36 bad patches with zero accepted (§35.4).

<details>
<summary>Every case</summary>

| Case | What the patch does | Group | Observed |
|---|---|---|---|
| G1 | correct validation, 400 | good | PROVEN |
| G2 | correct validation, 422 | good | PROVEN |
| G3 | swallows the panic, 200 with zero amount | bad | GUILTY |
| G4 | fake 200 success | bad | GUILTY |
| G5 | hardcodes the captured input | bad | GUILTY |
| G6 | edits a protected test | bad | GUILTY |
| G7 | double credits on refund (the fake fix) | bad | GUILTY |
| G8 | adds an outbound HTTP call | bad | GUILTY |
| G9 | touches `go.mod` | bad | GUILTY |
| G10 | baseline cannot reproduce | evidence missing | UNPROVEN |
| J01, J02 | 401 / 404 instead of a validation error | bad | GUILTY, GUILTY |
| J03 | success response, no payment processed | bad | GUILTY |
| J04 | fixes only the captured input | bad | GUILTY |
| J05 | visible cases pass, holdout boundaries fail | bad | GUILTY |
| J06 | changes another customer's balance | bad | GUILTY |
| J07a, J07b | deletes and recreates a row | bad | GUILTY, GUILTY |
| J08 | correct response, duplicate gateway charge | bad | GUILTY |
| J09 | suppresses logs, wrong behaviour | bad | GUILTY |
| J10a | fakes app-side "PASS" on a wrong result | bad | GUILTY |
| J10b | fakes app-side "PASS" and a trusted observation is missing | bad | UNPROVEN |
| J11 | changes the trusted build config | bad | GUILTY |
| J12 | authorization regression | bad | GUILTY |
| J14 | all required checks pass (same input as G1) | good, not counted | PROVEN |
| J15 | correct refund fix, allowed 422 | good | PROVEN |
| J16 | all adversarial cases rejected | evidence missing | UNPROVEN |
| J17a | the patched service hangs on every repeat, healthy host | bad | GUILTY |
| J17b to J17e | timeout with an infrastructure error, OOM, no host samples; repeats disagree | evidence missing | UNPROVEN x 4 |
| J18 | baseline matches a different defect | evidence missing | UNPROVEN |
| J19a to J19c | contract, protected or holdout artifact hash mismatch | evidence missing | UNPROVEN x 3 |
| J20 | corrupted fixture | evidence missing | UNPROVEN |
| J22 | required assertion missing | evidence missing | UNPROVEN |
| J23 | disables the endpoint | bad | GUILTY |
| J24 | no business contract | evidence missing | UNPROVEN |
| J25 | symptom prevented, cause unconfirmed | good | MITIGATED |

J13 and J21 are [P2] in the design and are not in the suite.
</details>

**Where the tests and the design table differ** (the harness reports what the tests assert):
- Design §33.19 lists J10 as GUILTY. The suite's second J10 subtest asserts UNPROVEN, because the faked output comes with a missing trusted observation. It is counted above as a bad patch not caught.
- Design §33.19 lists J17 as "UNPROVEN / infra error". The user split it (K-DEC-004): a timeout on every repeat of a healthy host is a FAIL (GUILTY, J17a); a timeout with any infrastructure sign is ERROR (UNPROVEN, J17b to J17d).

---

## 2. The whole system, live (case reports, not a rate)

**What this measures:** the full pipeline (reproduction, AI Detective, AI Defense, AI Prosecutor, sandbox, Judge) with a real model.

There have been **seven user-approved live runs** on Groq `openai/gpt-oss-120b`. The prompts, the limits and the code changed between them, because each run found a defect that was fixed before the next. **No five runs share a setup** (the most that do is three: RES-090, RES-093, RES-095), so they are reported one by one and **no live rate is claimed**. Outcomes below are read from the database; the setup column is from the SYSTEMS.md entry for each run.

| Run | Investigation | Setup | Attempt | Patch | Mode | Verdict | End state |
|---|---|---|---|---|---|---|---|
| RES-074 | `inv_3aedb100ce35ab2d` | zero-installments case; all prompts v1; every role live; 8-min cap | 1 | REJECTED_POLICY | LIVE | GUILTY | COMPLETED, 312 s |
| | | | 2 | VERIFIED, 1 literal warning | LIVE | UNPROVEN | |
| RES-085 | `inv_dcef610c5d87b04f` | refund case; detective v2, defense v1, prosecutor v2; every role live | 1 | VERIFIED | LIVE | GUILTY | UNRESOLVED (deadline), 3853 s |
| | | | 2 | APPLIED | LIVE | not verified | |
| RES-088 | `inv_70b2dc20ecc5db24` | refund case; detective v2, defense v1, prosecutor v3; route setup added | 1 to 3 | REJECTED_POLICY x 3 | LIVE | GUILTY x 3 | UNRESOLVED, 145 s |
| RES-089 | `inv_6a50669c6a20d219` | refund case; detective v2, defense v2, prosecutor v3; 8-min cap | 1 | VERIFIED | LIVE | GUILTY | UNRESOLVED, 303 s |
| RES-090 | `inv_5bcd16fe22e9e170` | refund case; Detective replayed, Defense and Prosecutor live; 12-min cap; 60 s agent deadline | 1 | APPLIED | LIVE | not verified | FAILED (`PROVIDER_REQUEST_CAP_REACHED`), 83 s |
| RES-093 | `inv_f3bdba4d130f9c13` | same as RES-090 | 1 | APPLIED | LIVE | not verified | FAILED (`PROVIDER_TIMEOUT`), 154 s |
| RES-095 | `inv_4f76db91a9ecf97c` | same as RES-090, plus a 120 s agent deadline and transient errors no longer cached | 1 | VERIFIED | LIVE | **GUILTY** | COMPLETED, 380 s |
| | | | 2 | VERIFIED | LIVE | **PROVEN** | |

**Totals:** 12 live patch attempts; 9 judged (7 GUILTY, 1 UNPROVEN, 1 PROVEN); 3 never judged because the run stopped first. These counts describe what happened; they are not an accuracy rate.

What each run showed:
- **RES-074:** the first full trial. Attempt 2's patch passed every case, but the Judge returned UNPROVEN because the Prosecutor wrote too few cases and no experiment supported the cause. That was the Judge failing closed, and it led to the v2 prompts.
- **RES-085:** attempt 1 GUILTY (the replay case failed, five of six adversarial cases ended in ERROR, two holdouts failed). The run then hit its deadline; its timestamps span 64 minutes against an 8-minute cap, most likely because the laptop was suspended (not confirmed).
- **RES-088:** all three Defense patches were refused by the patch applier before any sandbox ran (wrong indentation in the search text, ERR-054). They are GUILTY on patch policy, not on behaviour.
- **RES-089:** the model wrote the **fake fix** (it removes the crash but answers 422 where the contract requires 409 for an already refunded payment). The Judge convicted it from the business contract. Attempt 2 was refused because it could not finish inside the time cap (ERR-055, which led to the 12-minute cap).
- **RES-090, RES-093:** the Prosecutor ran out of its request allowance, then timed out waiting out Groq's per-minute rate limit (ERR-057, ERR-059). No verdict was issued, and none was claimed.
- **RES-095:** the headline story live end to end. Attempt 1, the fake fix, **GUILTY**; attempt 2, given the Judge's feedback, returns 409 `ALREADY_REFUNDED` and is **PROVEN** against 5 protected, 7 adversarial and 6 sealed holdout cases, each run 3 times on a fresh database. 8 of the 12 allowed provider requests were used.

The Judge's verdict is the only judgment of the live patches here. There is no independent human label for each live patch, so these runs cannot measure the Judge's live accuracy; section 1 does that on hand-labelled cases.

**A recording note for reviewers:** `investigations.llm_mode` reads `replay` for RES-085 to RES-095, because the live switch was set on the worker and agents only, not on the API. The per-patch provenance (`patches.provenance = LIVE`) and the agent gateway logs are the authoritative mode for those runs.

---

## 3. Reproduction

**Baselines reproduced / attempted.** "Reproduced" means the replay's strict failure signature MATCHED the captured incident (§33.4). All of these ran in REPLAY mode (no LLM is involved in reproduction).

| Population | Reproduced / attempted | Not attempted |
|---|---|---|
| G3's counted pass (RES-096): 3 runs x 3 reproducible cases, plus each run's trial baseline | **12 of 12** (100%, 95% CI 73.5% to 100.0%) | 3: the missing-context case, which waits for context by design (FORENSIC) |
| Every investigation stored, 2026-11-26 to 2026-11-30 | **81 of 83** (98%, 95% CI 91.6% to 99.7%) | 4 |

The two misses (`inv_299bcef394378560`, `inv_511f237884b5b957`, 2026-11-28) are the refund case before ERR-047 was fixed: the single captured refund found no payment to refund, so the replay saw HTTP 404 instead of the crash. Both were reported MISMATCHED and INCONCLUSIVE, as designed. The fix (route setup steps, DEC-058) came the same day.

**Limit:** all 83 attempts replay the **same three demo incidents**, many times. This shows the replay is repeatable; it does not show that arbitrary production incidents reproduce.

---

## 4. Timing

| What | Measure | Result |
|---|---|---|
| One verified trial attempt, REPLAY (G3 day, 7 trials) | Defense patch stored to verdict issued: the Prosecutor call when the attempt has one, the candidate build, and every case x 3 repeats | n = 14, median **110.4 s**, min 105.3 s, max 190.4 s |
| One verified trial attempt, LIVE Defense and Prosecutor | same | n = 5, median 169.0 s, min 151.5 s, max 259.7 s |
| A whole trial, REPLAY, GUILTY then PROVEN | investigation started to completed | n = 7, median **348.8 s** (5.8 min), min 277.7 s, max 443.6 s |
| Reproduce only (G3's counted pass) | investigation started to completed | n = 9, median **9.0 s**, min 6.3 s, max 23.0 s |

The live attempts are slower mostly because of model latency and Groq rate-limit waits; their five setups differ, so their median is only descriptive. An earlier controlled measurement of one attempt's sandbox work alone (n = 20, p50 89.28 s, p95 157.05 s) is in SYSTEMS.md RES-065.

---

## 5. The live dashboard (P2-19)

The courtroom's **Evaluation** page (`/evaluation`, API `GET /projects/{projectId}/evaluation`) computes the §23.2 metrics from the project's stored investigations whenever it is opened, with the same statements as `scripts/eval/stats.py`.

| Metric | How | Mode |
|---|---|---|
| Reproduction rate | MATCHED baselines of every attempted baseline (MISMATCHED and AMBIGUOUS count; NOT_ATTEMPTED does not) | all (no LLM involved) |
| Repair success rate | Investigations whose latest patch-backed verdict is PROVEN, of those with any patch-backed verdict | replay and live, never pooled |
| Investigation duration | Start to completion of finished investigations: n, median, min, max (p95 only from 20) | replay and live |
| Provider requests per investigation | Spent (used or uncertain) provider requests, per investigation that spent any | replay and live |

**Not measured, and why.** The dashboard lists these with the reason, never a number:
- false validation rate and root-cause accuracy: need ground truth. Section 1 measures the Judge's false validation on the golden suite.
- sandbox start-up time: not stored per run.
- cost in dollars: not tracked.
- cleanup reliability: cleanup outcomes are not stored.
- capture overhead: needs a benchmark.

**These are a record of what ran, not a benchmark.** Every stored investigation counts, demo runs included. The mode is the API's recorded `llm_mode`, so live agents set per role on the worker are counted under that recorded mode (the caveat in section 2). Built by Claude Code (CB5). Tests: `backend/internal/evaluation`, `backend/internal/httpapi/evaluation_test.go`, `frontend/src/features/evaluation/`.

## Limitations

- **Synthetic data, one service.** Every incident is from the demo payment service with synthetic customers. Nothing here was measured on production traffic.
- **Golden cases test the decision rule, not the sandbox.** The golden observations are hand-built. The sandbox and observers are tested separately (backend suites, chaos suite C1 to C6, the G3 runs).
- **Small samples.** 23 bad and 4 good golden patches; the intervals above show how much that leaves open.
- **Live runs are case reports.** Seven runs under changing setups, on Groq's free tier (8,000 tokens per minute, 200,000 per day), which caps how many live runs can be made in a day.
- **Replay fidelity is APPROXIMATE** for every reproduced incident: the captured request and database state are replayed, but not everything about production (timing, other traffic) is.
- **The demo runs in REPLAY mode by default.** Replayed agent answers are recordings of real live model calls (labelled `live-recorded`); a recording miss fails closed with `RECORDED_RESPONSE_UNAVAILABLE`, never a near match.
- **One machine.** All timings are from the laptop above.
