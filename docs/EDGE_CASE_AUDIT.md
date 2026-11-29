# Edge-case audit (2026-11-28)

Kiro, at the user's request. **Sources:**
- the design's own test lists: §33.19 T/S tables and the property invariants, and §32.9;
- the rules behind today's work: §35.2 rule 5, §35.5, §33.9, §33.14, §33.15, §24.3, R8.5;
- the code itself.

Each row says what the design or the code requires, what exists, and what is missing. Nothing below was run for this audit. Statuses come from reading the test bodies; the design-table part was mapped by a context-gatherer sub-agent and spot-checked.

Status: **COVERED** (a test exercises it), **PARTIAL** (part of it is tested), **MISSING** (no test), **NOT BUILT** (the behaviour itself does not exist yet).

## 1. The design's [v1] test tables

### Payment and business cases (T01–T30, [v1] rows): 21 of 21 covered
All covered by `demo/payment-service-go/api/contract_test.go` (tagged T01–T23), plus:
- the protected cases (PT1–PT6, PR1–PR5);
- the holdouts (H1–H7, HR1–HR6);
- the Judge's rule-selection tables in `backend/internal/judge/coverage_test.go`.

One weak spot: T04 "maximum integer" is tested for `amount`, but for `installments` only at the `jsonin` unit level.

### System chaos and concurrency (S01–S30, [v1] rows): 14 covered, 9 partial, 2 missing

| ID | Requirement | Status | What is missing |
|---|---|---|---|
| S01 | Identical concurrent events counted once | PARTIAL | Only a sequential resend is tested. Need: the same event sent concurrently is counted once |
| S08 | Historical image unavailable → lower fidelity or no replay | PARTIAL | Missing inputs lower fidelity, but no test makes the image or build unavailable |
| S10 | Worker crash during restore → safe cleanup and retry | PARTIAL | No test interrupts a clone restore, then checks cleanup and retry |
| S11 | Crash after model response → recover or UNCERTAIN | PARTIAL | Python side and budget side tested. No Go test where the worker dies after the answer and the retried job recovers the stored answer |
| S16 | Invalid cached image → detected and rejected | PARTIAL | Artifact blobs are hash-checked; a corrupted or replaced Docker image is not |
| S17 | Template DB has a connection → classified restore failure | **MISSING** | No test |
| S18 | Parallel adversarial cases → no contamination | PARTIAL | Sequential cases on one slot are tested; two slots running at once are not checked for cross-effects |
| S20 | Browser refresh mid-trial → durable state | PARTIAL | Server reads are durable; no UI test remounts mid-trial |
| S24 | Model unavailable → partial forensic report | PARTIAL / NOT BUILT | A replay miss ends FAILED with no report; nothing produces a "partial forensic report" |
| S26 | Container output flood → logs bounded | PARTIAL | The log-cap flags are checked; nothing floods stdout and measures the stored log |
| S28 | Reset during another session's trial | **MISSING / NOT BUILT** | `/demo/session/reset` is still 501 (L02) |

### Property invariants (§33.19, 12 listed)

| Invariant | Status | Evidence or gap |
|---|---|---|
| Invalid input never creates a charge | PARTIAL | Example tables only (`contract_test.go`, Judge G3/G4); no randomized property test |
| Ledger obeys the contract | PARTIAL | `assertInvariants` in the demo tests; no property test |
| Repeats never duplicate effects | PARTIAL | Fresh clone per repeat tested by example (`TestSlotNextCaseSeesTheTemplate`); no property |
| Published manifests never change | PARTIAL | Hash stability tested; no test that a stored manifest row cannot be updated |
| Equivalent inputs give equivalent observations | COVERED | `replay/normalize_test.go` `TestNormalize_RunsWithDifferentIDsAreEqual` |
| Missing evidence never yields PROVEN | COVERED (property) | `judge/property_test.go` |
| One case's state never leaks into another | PARTIAL | By example (S09 isolation tests); see S18 |
| Repeated ingestion never double counts | PARTIAL | By example; see S01 |
| Illegal transitions never commit | COVERED (property) | `investigation/state_test.go` random walk |
| Stale workers never modify current resources | COVERED (example) | queue fencing, `TestCleanupTargetsExactGeneration` |
| Rejected edits leave the tree unchanged | COVERED (property) | `patch/property_test.go` |
| Corrupted content never executes | COVERED (example) | artifact tamper tests, `TestVerify_ATamperedPatchIsNeverRun` |

### §32.9 edge cases: 4 covered, 11 partial

| Row | Status | What is missing |
|---|---|---|
| Reopen after RESOLVED links the new evidence | PARTIAL | `reopen_count` tested; the link of the new event to the incident is not asserted |
| Late or out-of-order events: `first_seen` never moves later | PARTIAL | Events arrive in order in every test; need an older event after a newer one |
| 413/400/422 counted in ingest metrics | PARTIAL | Codes tested; metrics not |
| Clock skew: keep both timestamps | PARTIAL | The flag is tested; storing both timestamps is not |
| Unknown evidence ID: one repair retry | PARTIAL | Rejection tested; "exactly one repair" not asserted for this case |
| Timeout or rate limit: then forensic report | PARTIAL | Retries tested; the report does not exist (see S24) |
| Cost cap: per-trial **token** cap | **NOT BUILT** | Provider-request and time caps exist; tokens are neither recorded nor capped (R7.8) |
| Worker killed mid-run resumes on another worker | PARTIAL | Fencing tested; no two-worker resume test |
| Docker down or disk full → `infra_unavailable`, no verdict | PARTIAL | Infra errors from fakes tested; no simulated daemon-down |
| SSE headers `X-Accel-Buffering: no`, `Cache-Control: no-cache`, 15 s heartbeat | PARTIAL | Heartbeat seen; the two headers and the 15 s interval are not asserted |
| Injection across a valid full trial; gateway log audit | PARTIAL | Unit-level only; no full trial with all four injection places (D08) |

## 2. Today's work (S09 rule 5, J09, L01, ERR-045, J10)

Found by reading the code against its rules. Items marked **risk** could hide a real bug.

### Budget (J09, §35.5, §33.15)

| # | Edge case | Status | Why it matters |
|---|---|---|---|
| B1 | Reservations of **another investigation** do not count against this one | MISSING, **risk** | The cap is per investigation; a scoping bug would stop unrelated trials |
| B2 | The service reports a negative, fractional or string `provider_requests` | MISSING | The contract check should reject it and the whole allowance should be charged; unproven |
| B3 | The lease is lost after a successful call, before the charge | MISSING, **risk** | The reservation must stay counted and the stage must be discarded |
| B4 | The service reports more requests than its allowance | MISSING | The code charges what is reported (never hides spend); not pinned by a test |
| B5 | A released reservation is re-reserved on retry | MISSING | Code path `ON CONFLICT DO UPDATE` never runs in a test |
| B6 | Detective + Defense + Prosecutor share one cap of 12 across stages | PARTIAL | Each stage tested alone; not the shared total |
| B7 | Cap configuration: `TM_MAX_AGENT_CALLS` 0, negative, non-number | NOT BUILT | The cap is a hard-coded default of 12; no env wiring |
| B8 | Causal experiments cap 3 counted from `sandbox_runs` (spec 6.6) | PARTIAL | `MaxCausalExperiments` exists in the experiment stage; the budget does not count it |
| B9 | Token recording from response metadata (R7.8) | NOT BUILT | |

### Attempt estimate (S09 rule 5, §35.2)

| # | Edge case | Status | Why it matters |
|---|---|---|---|
| E1 | Estimate exactly equal to the time left | MISSING | The code starts it (`<=`); boundary not pinned |
| E2 | Investigation with no `started_at` | MISSING | No estimate is made; not tested |
| E3 | A stored `duration_ms` that is not a number | MISSING, **risk** | The SQL cast raises an error, so the defense stage fails and is retried until FAILED. Needs a decision: skip the bad row, or fail closed with a clear reason |
| E4 | Negative or absurdly large stored durations; overflow of runs × longest | MISSING, **risk** | `time.Duration` overflow could turn a huge estimate negative and let the attempt start |
| E5 | The clock goes backwards during verify (negative `verify_ms`) | MISSING | A negative duration would make the next estimate too small |

### Regression-test export (L01, §24.3, R8.5)

| # | Edge case | Status | Why it matters |
|---|---|---|---|
| X1 | An investigation of **another project** | MISSING, **risk** | Must be 404; the query is project-scoped, but no test proves it |
| X2 | Nothing sealed (holdout inputs, holdout rule names) appears in the bundle | MISSING, **risk** | R8.5 |
| X3 | A redacted field stays redacted in the bundle | MISSING | §33.13: the bundle reads the redacted manifest |
| X4 | 2 of 3 repeats passed | MISSING | Must be 409 (tested only 0 of 3) |
| X5 | Repeats judged under different rules | MISSING | Must be 409 |
| X6 | Status 600 (upper bound); a path without a leading `/` | MISSING | Low end (99) tested only |
| X7 | Generated test: a saved value is an object or array; an unknown `${var}` | MISSING | The generated test must fail with a clear message |
| X8 | A response body over 1 MiB, Unicode in bodies | MISSING | |
| X9 | `format` missing | MISSING | Should be 400 from the generated validation |

### Build lock and warm builder (ERR-045)

| # | Edge case | Status | Why it matters |
|---|---|---|---|
| L1 | The first build fails; the waiting slot builds itself | MISSING | |
| L2 | A candidate that does not compile, with the new builder recipe | MISSING, **risk** | Must still be classified as before (design A-5: a build error is GUILTY), not as infrastructure |
| L3 | Two different patches at once both need the builder | MISSING | The builder lock should serialize them |
| L4 | The builder image is deleted between the builder check and the candidate build | MISSING | Must be a classified infrastructure error |

## 3. Suggested order

**Progress 2026-11-28 (RES-080):** step 1 is done. B1, B3, X1, X2 were correct and are now pinned by tests. E3, E4 and E5 were real bugs (ERR-048, fixed), and so was L2 (ERR-049, fixed). E1, E2, X4, X5, X6 and X9 were also tested and were correct.

1. **The risk rows:** B1, B3, E3, E4, X1, X2, L2. Done.
2. **Cheap boundaries:** B2, B4, B5, E1, E2, E5, X3 to X9, L1, L3, L4.
3. **Design partials that are only tests:** S01, S17, S18, S26, E03 (out-of-order `first_seen`), SSE headers, reopen evidence link, both timestamps on skew.
4. **Behaviour that is not built:** token cap and recording (B7, B9, §32.9), partial forensic report (S24), session reset (S28, L02). These need code, and some need a decision.
5. **Property tests (X05):** invalid input never charges, ledger obeys the contract, repeats never duplicate effects, published manifests never change.

**Progress 2026-11-29 (RES-086):** S01 (concurrent), S16, S17, S18, S26, the SSE headers, out-of-order `first_seen` and the property rows are now tested. The audit's "published manifests never change" row was wrong: `TestSchema_ManifestsAreImmutable` already refuses the UPDATE. Real defects found: ERR-051 (SSE headers), ERR-052 (a counterfeit image accepted as cache), ERR-053 (log-capped flag). Still open: S08, S10, S11, S20, S24 (not built), S28 (L02), the token cap (B7, B9), and the cheap boundary rows B2, B4, B5, E1 to E5 beyond those already pinned in RES-080.
