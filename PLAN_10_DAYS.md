# Time Machine — 10-Day Plan (8 build days + 2 feature days, 10 h/day)

| | Days | Dates | Goal |
|---|---|---|---|
| Build | 1–8 | Wed Nov 25 – Wed Dec 2 | **All of v1, nothing cut** — every v1 item in [ROADMAP.md](ROADMAP.md) |
| Features | 9–10 | Thu Dec 3 – Fri Dec 4 | [P2] features in §29.2 order, then the final submission |
| Deadline | — | **Sat Dec 5, 3:30 AM IST** (Dec 4, 2:00 PM PST) | Final submit by the **evening of Dec 4 IST** |

Item IDs (F01, R06, P2-01 …) match ROADMAP.md. § numbers refer to the design doc.

## Daily routine (exactly 10 working hours)

Shift the clock if you start later. Keep the block lengths.

| Time | Block | Length | Rule |
|---|---|---|---|
| 08:00–08:30 | **Start-up** | 0.5 h | AGENTS.md Rule 0: read all `.md` files; set today's task in WHAT_AM_I_DOING_NOW.md |
| 08:30–11:00 | **Block A** | 2.5 h | Hardest item of the day, fresh brain |
| 11:00–11:10 | break | — | |
| 11:10–13:30 | **Block B** | 2.33 h | |
| 13:30–14:10 | lunch | — | |
| 14:10–17:00 | **Block C** | 2.83 h | |
| 17:00–17:10 | break | — | |
| 17:10–18:40 | **Block D — tests** | 1.5 h | Tests for today's work. Fix red before close-out |
| 18:40–19:00 | **Close-out** | 0.33 h | ROADMAP `[x]`, SYSTEMS RES/ERR, KIRO_LOG, commit, write tomorrow's first step |

**Tight-routine rules**
1. **Timebox every item.** If an item runs 30 min past its block, log an `ERR-###`/`DEC-###`, push the leftover to the next block, and keep the gate in sight.
2. **Tests are written in the same block as the code** where possible. Block D is for integration tests and fixing failures, not for starting tests from zero.
3. **No context switching inside a block.** Group the same language/area together (that's how the blocks are arranged).
4. **Gate checks are hard stops.** At a gate time, stop and check it before anything else.
5. **Nothing is cut.** If a day overruns, it borrows from the next day's Block D first, then from Days 9–10. Features on Days 9–10 start only after G4.

## Gates

| Gate | When | Pass condition | If it fails |
|---|---|---|---|
| G1 | Day 3, 11:00 | C++ warden passes chaos C1–C6 | Keep fixing until 13:30; Docker `--init` + `timeout` is the documented fallback (§30.3), logged as DEC |
| G2 | Day 4, 17:00 | Baseline replay of case 1 matches the strict signature | Block D + next morning's Block A go to the fix |
| G3 | Day 7, 17:00 | Full demo end to end 3× in a row | Day 8 Block A goes to the fix |
| G4 | Day 8, 17:00 | v1 complete, video recorded, draft submission saved | Day 9 morning finishes v1 before any P2 |
| G5 | Day 10, 18:00 IST | Final submission sent | Hard deadline 3:30 AM IST Dec 5 |

---

## Day 1 — Wed Nov 25 · Foundation

| Block | Tasks | IDs |
|---|---|---|
| A 08:30–11:00 | Repo scaffold per §21, `git init`, license, `.gitignore`, `.env.example`, README skeleton · `.kiro/steering/` (6 files) · Context7 MCP · **you:** `/spec new` ×4 in Kiro · first KIRO_LOG entry | F01, F02, F03, F05 |
| B 11:10–13:30 | `contracts/openapi.yaml` + manifest, agent-io, verdict JSON schemas · client generation for Go/Python/TS | F06 |
| C 14:10–17:00 | Business contracts (payments, refund) · Go payment-service with Clock + RNG · SDK recover middleware + async bounded collector | F07, D01, D02 |
| D 17:10–18:40 | Schema-validates-examples tests · panic → HTTP 500 test · collector backpressure test | — |

## Day 2 — Thu Nov 26 · Demo service, DB, ingestion, warden

| Block | Tasks | IDs |
|---|---|---|
| A | Faulty Git history (zero installments, missing customer, refund double credit) + good previous commit · vendoring · allowlist · fixtures + template DB · protected tests | D03, D04, D07, D05, D06 |
| B | Migrations (§8.2 + §28.8 + §33.18) · single project/token/admin · deployment mapping · ingest API with 400/413/422 + clock skew | I01, I02, I06, I03 |
| C | C++ warden: PID 1, signal forwarding, zombie reaping, timeout (CMake + GoogleTest) · React/TS/Tailwind scaffold on recorded fixtures · Kiro hooks · compose skeleton · **you:** finish the 4 specs | S05, U01, F04, F08, F03 |
| D | Ingest error-code tests · migration tests · warden unit tests | — |

## Day 3 — Fri Nov 27 · G1, incidents, timeline

| Block | Tasks | IDs |
|---|---|---|
| A | Warden metering (`usage.json`) + chaos C1–C6 → **G1 at 11:00** | S05, X02 |
| B | Grouping fingerprint · atomic incident upsert, counters, reopen rule · dedup + changed-payload conflict | T01, T02, I05 |
| C | Redaction (pseudonyms) · artifact store (hashes, pins, verify-on-read) · Git commits/diffs · timeline API · jobs table, lease, fencing · ≥5 holdouts per route · Docket UI | I04, I08, I07, T03, Q01, D06, U02 |
| D | Dedup property test · lease/fencing tests (stale token rejected) · S01–S05 | — |

## Day 4 — Sat Nov 28 · Baseline replay (G2)

| Block | Tasks | IDs |
|---|---|---|
| A | Manifest builder + canonical hash · per-input status + fidelity · feasibility analyzer · pinned occurrence + evidence snapshot | M01, M02, M03, M05 |
| B | Trusted build container + image cache · run flags (`--internal`, limits, read-only, non-root, cap drop, log cap) · template DB clone | S01, S02, S03 |
| C | HTTP runner + outcome classes · strict signature + AMBIGUOUS · normalization → **G2 at 17:00** · state machine · one-active index · start-investigation API · timeline scrubber UI | R01, R04, R05, R06, Q02, T04, Q04, U03 |
| D | Manifest hash property test · illegal-transition property test · replay integration test for case 1 | — |

## Day 5 — Sun Nov 29 · Agents + trusted observers

| Block | Tasks | IDs |
|---|---|---|
| A | FastAPI agent service, schema validation, one repair retry · `LLM_MODE=live\|replay`, canonical replay key | A01, A02 |
| B | Detective (hypothesis schema) · Defense (search/replace edits) · patch applier (allowlist, atomic, tree hash, AST literal warning) | A03, A04, J01 |
| C | DB row inspector · strict mocks + recorder · host monitor · cleanup by run ID + reaper · admission control · Courtroom UI · feasibility screen | R02, S04, R03, S06, S07, U04, U09 |
| D | pytest agent-schema fixtures · "rejected edit leaves tree unchanged" test · observer tests | — |

## Day 6 — Mon Nov 30 · Prosecutor + fail-closed Judge

| Block | Tasks | IDs |
|---|---|---|
| A | Prosecutor (declarative cases, varied values) · information boundaries + tool gateway log · backoff, UNCERTAIN calls | A05, A06, A07 |
| B | Case validation vs contract, frozen set, adequacy · 3 repeats on fresh clones, NONDETERMINISTIC · fail-closed Judge, verdict dimensions, MITIGATED | J02, J03, J04 |
| C | Trial loop (GUILTY → retry ×3 → UNRESOLVED) · global budget · refund scenario · previous-commit counterfactual · split timeline UI | J05, J09, M04, J07, U05 |
| D | Golden suite G1–G10 + [v1] J-tests · T-tests part 1 | X01, X03 |

## Day 7 — Tue Dec 1 · Finish v1 features, deploy, G3

| Block | Tasks | IDs |
|---|---|---|
| A | Causal experiments · ledger + certificate (JSON + PDF) · SSE (Last-Event-ID, heartbeat, polling) · cancel race · context endpoint | J06, J08, Q05, Q03, M06 |
| B | Remaining API endpoints · Go regression export · verdict/report view · counterfactual 3-timeline screen · gothic theme, a11y, reduced motion, REPLAY/RECORDED/LIVE labels | Q04, L01, U06, U07, U08 |
| C | Compose finished · VM deploy (guest mode, rate limit, spend caps, kill switch, session reset) · E2E 4 demo cases · full demo 3× → **G3 at 17:00** | F08, L02, X06, L04 |
| D | [v1] S-tests · property invariants (§33.19) | X04, X05 |

## Day 8 — Wed Dec 2 · v1 complete, video, draft submission (G4)

| Block | Tasks | IDs |
|---|---|---|
| A | G3 fixes · injection payloads in a valid full trial · T-tests part 2 | D08, X03 |
| B | Record video < 3 min + backup take (labels on recorded/sped-up parts) | L05 |
| C | Measured evaluation (10 golden + ≥5 live patches) · keyless `docker-compose up` on fresh x86 **and** ARM · README + Kiro write-up · re-read official rules · **draft submission → G4 at 17:00** | X07, L03, L06 |
| D | Blog + social `#KiroweenHackathon26` draft · full test suite run · tag `v1.0-rc` | L07 |

## Day 9 — Thu Dec 3 · Feature day 1: branching timelines

| Block | Tasks | IDs |
|---|---|---|
| A | `branches` table, delta model, `POST /investigations/{id}/branches` | P2-01 |
| B | Worker runs branches (one factor per branch), result comparison, ledger entries | P2-01 |
| C | Branching Timelines UI (§28.6) | P2-01 |
| D | Tests + full E2E re-run. If finished early → start P2-03 Git bisect | P2-01, P2-03 |

## Day 10 — Fri Dec 4 · Feature day 2: MCP server + final submission (G5)

| Block | Tasks | IDs |
|---|---|---|
| A | Time Machine MCP server (Node/TS, stdio): incident, replay, trial and verdict tools | P2-02 |
| B | Register it in `.kiro/settings/mcp.json`, use it from Kiro, KIRO_LOG entry · MCP tests | P2-02, F05 |
| C | Update the video (add branching + MCP scenes, keep < 3 min) · README + write-up · full demo 3× again | L05, L06 |
| D | **Final submission by 18:00 IST → G5** · tag `v1.0-submission` · freeze the judge deploy | L06 |

**DEC-045 (2026-11-27):** bonus (P2) work starts in parallel as soon as each agent's v1 critical-path items are done; G3 stays a hard stop. Days 9–10 become finishing days. Owners and order are in DEC-045.

**Merge rule for Days 9–10:** P2 work merges into the submission only if the full E2E run still passes 3×. Otherwise submit `v1.0-rc` and keep the P2 work on its branch.

## After the hackathon

The judge deploy and `v1.0-submission` stay frozen during judging. Remaining [P2] and [P3] items in ROADMAP.md continue on `develop`.
