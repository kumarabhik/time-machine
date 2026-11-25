# Time Machine — Patch Court: Judge-Panel Review (2026-11-25)

**Reviewers (simulated):** senior hackathon judge, senior product manager, principal architect, adversarial reviewer.
**Inputs read:** `Time_Machine_Patch_Court_Design_v3.0.md` (all 33 sections), `ROADMAP.md`, `PLAN_10_DAYS.md`, `SYSTEMS.md`, `AGENTS.md`, `.kiro/steering/*`, `.kiro/hooks/*`, `docs/KIRO_LOG.md`, `contracts/**`, and the code in `backend/`, `sdk/go/`, `demo/`, `warden/`, `frontend/`.
**Snapshot:** end of session 2, calendar Day 1 of 10. Plan-wise the work is at Day 4. Docker has been down for hours (ERR-009).

---

## 0. Ground rules, sources and assumptions

### Official rules: what is verified and what isn't

| Item | Source | Status |
|---|---|---|
| Criteria: **Potential Value** ("How useful, accessible, and impactful is your solution?"), **Implementation** ("How effectively did you leverage Kiro's capabilities?"), **Quality and Design** ("How creative, original, and polished is your project?") | [kiro.dev/blog/kiroween-2025](https://kiro.dev/blog/kiroween-2025/) | Verified, **2025 edition** |
| Required: public repo **with `.kiro` directory**, **functional application URL**, **3-minute video**, write-up on **vibe coding, agent hooks, spec-driven development, steering, MCP** | same | Verified, **2025 edition** |
| Categories incl. **Frankenstein** ("stitch together a chimera of technologies") | same | Verified, 2025 |
| 2026: deadline Dec 4, 2026; judging Dec 16, 2026 – Jan 29, 2027; $100k pool; Devpost administers | [Internshala listing](https://internshala.com/competitions/?p=13309) | **Third-party, unverified** |
| Weights, stages, license rule, full eligibility | kiroween.devpost.com/rules | **Not readable (HTTP 403)**. Re-read it yourself before submitting (§32.15 already says so) |

**Assumption A1.** The 2026 criteria match 2025: three criteria, which I treat as equally weighted. Scores below that use weights are **illustrative**.

### Contradictions between your brief and the project (Rule 12 of the brief)

| # | Your brief says | The project actually has | Consequence |
|---|---|---|---|
| C1 | Frontend is "React and Next.js" | **React 19 + Vite 8**; no Next.js anywhere (design §4.2 says React + TS + Tailwind) | Don't add Next.js (Phase 5). Fix the description in your write-up |
| C2 | Backend is "Go and Python" | Go + Python + **TypeScript + C++17** (design §30, PD-02) | The C++ warden is real and tested; mention it or drop it consciously |
| C3 | "`design.md`" | `Time_Machine_Patch_Court_Design_v3.0.md` (3,323 lines) | None |
| C4 | Design §31.1 / §32.14: "4 core specs generated inside Kiro" | **0 specs exist.** Steering and hooks were **written by Claude Code**, not by Kiro (KIRO_LOG says so honestly) | **The largest risk in this review** (§6) |
| C5 | Design §28.5: the fake-fix story is "Patch #1 passes old tests, Prosecutor catches it" | Agents not built. In replay mode, *recorded* agent outputs are used. Unless the "bad patch #1" is a **real recorded LLM output**, the GUILTY moment is staged | Honesty risk on the headline demo (§4, F-9) |
| C6 | Design §32.7: "whole trial < 75 s" | Unmeasured; the clone math (§4, F-6) suggests it will be blown | Don't put the number on a slide until measured |

### What exists today (evidence, not intention)

| Built **and tested** this week | Written, **tests waiting for Docker** | Not started |
|---|---|---|
| Contracts + codegen (27 checks), business contracts, Go SDK (17), demo service + 4-commit buggy history (45 + history verify), fixture template, migrations/schema invariants (9), ingest API incl. SDK → API end to end (13), C++ warden (18 + 18 ASan/UBSan), fingerprint (5), redaction (4), strict signature + normalization (9), manifest hash/fidelity/feasibility (11), state-machine rules (6), UI docket + timeline on fixtures (19) | incident grouping, timeline API, commit import, artifact store, job queue, guarded transitions, warden chaos in containers | **sandbox build/run, trusted runner, DB inspector, mocks, host monitor, Python agent service, patch applier, Judge, trial loop, counterfactual, ledger/certificate, SSE, courtroom live view, verdict page, deployment, video** |

**Plainly:** the plumbing and the safety rules are unusually solid. **No investigation has ever run end to end.** No replay, no agent call, no verdict. Judges score the product, not the plumbing.

---

## Executive summary

| | |
|---|---|
| **Concept** | Strong and timely. "An AI fix that passes the tests can still be wrong; here is the executable proof that this one isn't." The fail-closed Judge plus an independent business contract is a genuinely differentiated idea, not just "an agent that fixes bugs". |
| **Engineering quality so far** | High. Contract-first codegen, DB-enforced invariants, fencing tokens, deterministic demo history, sanitizer-tested C++. |
| **Current competitiveness** | **Low.** No demo, no Kiro evidence, no hosted URL. As of today it would not pass a "does it work?" check. |
| **Biggest single risk** | **Kiro "Implementation" criterion.** It's about 1/3 of the score, and so far Kiro has written none of this project. |
| **Second biggest** | **Scope versus 7 remaining days.** The core trial loop (sandbox → runner → agents → Judge) is the hard 60% and is untouched, and Docker is down. |
| **Verdict** | A finalist-grade idea with a real chance, **if** the next 7 days go into (1) one reliable end-to-end trial, (2) moving development into Kiro, and (3) a hosted, deterministic demo. Everything else is secondary. |

### Scorecard (illustrative; 0–10; "now" = demonstrable today, "ceiling" = if the P0 list in §7 lands)

| Category | Now | Ceiling | One-line reason |
|---|---|---|---|
| Problem significance | 7 | 8 | Real pain (unverified AI fixes, unreproducible incidents), but adoption cost is high |
| Innovation | 8 | 9 | Adversarial Prosecutor + sealed holdouts + fail-closed Judge + counterfactual is rare |
| Usability | 2 | 7 | No end-to-end flow exists; heavy jargon |
| User experience | 3 | 7 | Docket and timeline are good on fixtures; no trial view, no verdict page |
| Performance and speed | 2 | 6 | Nothing measured; the trial budget is at risk (F-6) |
| Reliability | 5 | 8 | Excellent rules (fencing, fail-closed); the core loop is unbuilt; at-most-once telemetry (F-3) |
| Scalability | 4 | 5 | Single worker by design. Fine for a hackathon; say so |
| Security | 5 | 7 | Good isolation design; sandbox not built; guest mode not built; default redaction key (F-11) |
| Product completeness | 1 | 7 | 0 of 4 demo cases run |
| Technical depth | 7 | 9 | The design is deep; implemented depth is real but mostly infrastructure |
| **Kiro integration** | **1** | **8** | Steering/hooks authored outside Kiro; 0 specs; 0 Kiro-written code |
| Demo quality | 0 | 8 | No demo exists |
| Practical value | 5 | 6 | Needs SDK + fixtures + contracts per route: a real barrier |

**Illustrative weighted score (A1: three equal criteria):**

| Criterion | Mapped categories | Now | Ceiling |
|---|---|---|---|
| Potential Value | problem, usability, UX, practical value | 4.3 | 7.0 |
| Implementation (Kiro) | Kiro integration (dominant), technical depth | 2.5 | 8.3 |
| Quality and Design | innovation, completeness, demo, reliability, security, performance | 3.5 | 7.5 |
| **Overall** | | **3.4 / 10** | **7.6 / 10** |

---

## Phase 1 — The problem statement, challenged

1. **What problem?** Two problems are fused together:
   - (a) A production failure can't be **reproduced** with its historical code, data and dependencies.
   - (b) A proposed fix, AI-written or human, is "verified" only by tests that may not cover the failure ("tests pass" is weak evidence; design §28 cites Wang et al. 2025).
2. **Primary user?** The design names five personas (§1.4); that's too many. The sharpest user is **a backend team on a money-moving or stateful service that is starting to accept AI-generated patches**: the reviewer who has to say "ship it".
3. **Severity and frequency?** Severity is high for payments and state; the frequency of *needing a reproducible proof* is moderate. Incidents happen weekly; most fixes are trivial and don't need a trial.
4. **Current workarounds:**
   - Manual repro from logs (Sentry, Datadog).
   - Record/replay tools (Keploy, Speedscale) for tests.
   - Autofix agents (Sentry Autofix, Copilot Autofix, SWE-agent) that propose a fix and run existing tests.
   - Human code review.
5. **Why switch?** Not for reproduction alone; Keploy-style tools exist. You'd switch for a **verdict you can trust about a fix**:
   - reproduced on the historical commit,
   - verified against a contract the AI can't edit,
   - attacked by an adversary,
   - checked on hidden holdouts,
   - with the AI never allowed to decide.
6. **Real pain or tech demo?** Real pain, **if framed around trust in fixes**. Framed as "time travel debugging", it reads as a tech demo.
7. **30-second pitch (proposed):** *"AI coding agents now write fixes that pass the tests and are still wrong. Time Machine puts every fix on trial: it rewinds to the commit that failed, reproduces the real incident, lets an adversarial AI try to break the fix, and has a deterministic judge, not an AI, rule PROVEN or GUILTY against a business contract the AI can't edit."* That can be said in under 30 seconds. "Historical execution and counterfactual debugging platform" (§1) can't.
8. **Different from existing tools?** The **verifier**: fail-closed, an independent contract, sealed holdouts, trusted observers outside the guest. That is the moat. Reproduction is the *entry ticket*, not the product.
9. **More complexity than needed?** Yes, in places:
   - Seven status dimensions (§33.2) and five verdict labels for the user.
   - The four-language split (§30) where Go alone could call the LLM API.
   - A C++ warden whose numbers are explicitly display-only (§33.7).

   The *verification* complexity is justified; the *surface* complexity isn't.
10. **Used after the hackathon?** Only if onboarding drops to "add SDK middleware + write a contract for one route". Per-route business contracts and holdouts are both the insight and the main adoption barrier. Address it in the pitch: "contracts are where humans encode intent once; every future AI fix is checked against them."

**Stronger framing (same core):** **"CI for incident fixes: prove a fix against the real failure before it merges."** Lead with the verdict, not the time travel.

---

## Phase 2 — Judging simulation, category by category

The format for each: *evidence → deductions → missing → what it takes to reach 9+ → how a judge would challenge it.*

**Problem significance: 7.**
- Evidence: §1.2, §28 citation, §33.24 positioning.
- Deductions: five personas; the problem statement mixes repro and verification.
- To reach 9+: one persona, one sentence, one real-world anecdote (the wrong-AI-fix story).
- Judge challenge: "Who loses money today because of this?"

**Innovation: 8.**
- Evidence: Patch Court (§28), sealed holdouts (§33.5), fail-closed guard (§33.2), previous-commit counterfactual (§33.16).
- Deductions: individual pieces exist elsewhere (record/replay, autofix, mutation testing).
- To reach 9+: show, live, a patch that passes the old tests **and** is caught. That moment *is* the innovation.
- Judge challenge: "Isn't this Keploy + Copilot Autofix + a test runner?"

**Usability: 2.**
- Evidence: UI docket and timeline on fixtures only (`frontend/src/features/*`).
- Missing: "Put on trial" action, trial progress, verdict page, feasibility screen (U09).
- To reach 9+: a three-click flow: docket → Put on trial → verdict.
- Judge challenge: "Show me what I do after I see an incident."

**UX: 3.**
- Evidence: icon + word badges, empty/error states, reduced motion, fixture/live badge (RES-014, RES-019).
- Deductions: jargon (PROVEN/MITIGATED/UNPROVEN/UNRESOLVED/INCONCLUSIVE plus fidelity HIGH/APPROXIMATE/FORENSIC); no plain-English sentence under the verdict.
- To reach 9+: every verdict gets a one-sentence explanation plus "why we believe it" (three evidence bullets).

**Performance: 2.**
- Evidence: targets in §32.7, all marked "unmeasured".
- Missing: any timing.
- Risk: F-6 (clone count) and cold `go build` per patch attempt.
- To reach 9+: measured cold and warm trial time, shown on screen.

**Reliability: 5.**
- Evidence (strong): DB-enforced immutability and append-only ledger; fencing predicate on every write; idempotent ingest; deterministic SHAs.
- Deductions: F-3 (telemetry loss), F-5 (stuck jobs), F-7 (replay-cache misses break the demo).
- To reach 9+: run the full demo 3× from `docker compose up` on a clean machine (G3).

**Scalability: 4.**
- By design: single worker, Postgres queue, max 2 sandboxes per investigation. That's appropriate for a hackathon.
- To reach 9+ in a judge's eyes: you don't need to. Say "designed for one worker; the queue and leases are multi-worker-safe (Q01 tests)". Don't fake scale.

**Security: 5.**
- Evidence: hashed tokens, contract-driven auth, redaction, sandbox flag set (§32.4) proven in the chaos script, read-only inspector role.
- Deductions: sandbox not implemented; guest mode/rate limit/spend cap (L02) not built; the hosted VM will need the Docker socket (F-12); default redaction key (F-11).

**Product completeness: 1.** 0 of 4 demo cases run. This is the only number that really matters this week.

**Technical depth: 7.** Real depth (the warden's `sigtimedwait` design, fencing, canonical hashing), but judges will only see it if the trial runs.

**Kiro integration: 1.** See Phase 6. With the current artifacts, an honest write-up can claim "steering and hooks exist, written by another agent". That scores near zero on "Implementation".

**Demo quality: 0.** No demo.

**Practical value: 5.** The adoption-cost concern (Phase 1 Q10).

---

## Phase 3 — Product review: a first-time user's journey

| Step | Today | Problem | Fix |
|---|---|---|---|
| Discover | README (no "what works" yet) | No screenshot, no 30-second pitch | Pitch + GIF of GUILTY→PROVEN at the top of the README |
| Onboard | Not designed | Real onboarding = SDK + deployment webhook + contract + fixture + holdouts | v1: **pre-seeded guest workspace** (§32.13). Post-v1: an "add your service" checklist |
| Connect resources | Not in UI | — | v1 doesn't need it; say so |
| First meaningful action | **Missing** | No "Put on trial" button | Docket card → **Put on trial** (calls `startInvestigation`), with a confirmation that shows feasibility first (U09) |
| Time to first result | Unknown | Target 75 s; risk F-6 | Show a live stage stepper; show the measured time at the end |
| Progress | Missing (SSE not built) | A silent wait kills demos | Courtroom view: Detective → Defense → Prosecutor → Judge seats light up; every agent message labeled REPLAY/LIVE |
| Failure | States exist on two pages | Infra failure vs. GUILTY vs. UNPROVEN must look different | Three visual families: "the fix lost" (GUILTY, red seal), "the court can't decide" (UNPROVEN/AMBIGUOUS, ghost), "the court broke" (infrastructure, grey with retry) |
| Understand output | Missing | Seven dimensions are too many | Verdict headline + one sentence + 3 evidence bullets; dimensions behind "details" |
| Trust | Designed (certificate §33.17) | Not built | Certificate with hashes + "production deployment: not performed" |
| Return | Not designed | — | "Remember": exported regression test (L01) is the return hook |

**Confusing terms to rename in the UI only (keep them in the API):**
- UNPROVEN → "Not proven (missing evidence)"
- MITIGATED → "Crash prevented, cause unconfirmed"
- INCONCLUSIVE → "Couldn't reproduce"
- FORENSIC → "Evidence only, can't replay"

**Features that sound impressive but add little user value in v1:**
- warden `usage.json` (display-only by design)
- seven status dimensions on screen
- the tree-hash and observation-hash list on the main page (keep in the certificate)

**The aha moment:** the split screen where **patch #1 shows "old tests: 11/11 passed"** next to the **Prosecutor's case: refund credited twice: `accounts.balance +500` twice (row diff)**, the red **GUILTY** seal, and then patch #2 turning green. Build the whole demo around reaching that screen in under 90 seconds.

---

## Phase 4 — Adversarial architecture review

Out of scope for v1 (by design and acceptable): network partitions between services, service discovery, multi-region, distributed locking beyond Postgres. They are irrelevant to a single-VM, single-worker deployment, and claiming them would be a red flag.

### F-1 · Strict-signature file paths depend on build flags · **High (blocks G2)**
- **Component:** `sdk/go/middleware.go` `trimFile`; R04 `replay.Match`.
- **Failure:** The SDK trims file paths only if the absolute path contains the module prefix (`paymentservice/`). Without `-trimpath` the path is `/src/payment-service-go/payment/installment.go`, which doesn't contain `paymentservice/`, so it stays absolute. The production event (expected signature) and the sandbox baseline (observed) get **different `location.file`**, so the result is MISMATCHED and every case ends UNPROVEN.
- **Evidence:** the RES-008 verify output printed `C:/Users/.../payment/installment.go:12`.
- **Repro:** build the demo once with and once without `-trimpath`; compare `Error.Frames[0].File`.
- **Root cause:** path normalization tied to a build flag.
- **Fix:** derive the module root from `runtime/debug.ReadBuildInfo().Main.Path` plus the frame's package path, so files are always module-relative regardless of flags. Also record `build_flags` in the manifest and **refuse** to replay when they differ from the production build.
- **Test:** a table test that runs `stackFrames` on binaries built with and without `-trimpath` and expects equal `File` values.

### F-2 · Strict signature compares a closure frame name · **Medium**
- `payment.(*Service).Create.func1` is stable on one commit, and that's fine. But the **expected** signature comes from production and the **observed** from a sandbox build of the same commit with a possibly different Go toolchain. Inlining decisions can change frames (Go ≥1.21 inlines more aggressively, and an inlined `CalculateInstallment` disappears from the stack).
- **Timeline:** prod built with go1.26.0 → frames [CalculateInstallment, Create.func1, ...]; sandbox built with golang:1.26-bookworm (go1.26.x) → same; a toolchain bump → frames [Create.func1, ...] → MISMATCHED.
- **Fix:** pin `compiler_version` in the manifest (already a field) and use the **exact** image tag; build with `-gcflags=all=-l` in **both** places, or compare only frames present on both sides with the innermost frame required.
- **Test:** build c1 with two Go patch versions; assert MATCHED.

### F-3 · Telemetry is at-most-once; the first occurrence can be lost silently · **High (product)**
- **Component:** `sdk/go/collector.go` `flush`.
- **Timeline:**
  - t0: payment-service panics, event E1 enqueued.
  - t1: flusher posts the batch; the ingest API is restarting → connection refused.
  - t2: `failed += 1`, batch discarded.
  - Result: the incident never appears; the investigation is impossible.
- **Expected:** E1 delivered once (server dedupe already makes retries safe, S01/S02).
- **Root cause:** no retry, although the server is idempotent by `(producer_id, event_id)`.
- **Fix:** bounded retry with exponential backoff and jitter, keeping the **same event IDs**; drop only after N attempts or when the buffer is full; expose `Stats` via a `/metrics` or log line.
- **Test:** a sender that fails twice then succeeds → `Sent == n`, `Failed == 0`; plus the API-side test that a resend is counted once (already passing).

### F-4 · Ingest does one transaction per event plus a hot incident row · **Medium**
- **Component:** `telemetry.Service.Ingest`.
- **Scenario:** a crash loop emits 500 identical failures per batch → 500 sequential transactions, each `UPDATE`-locking the **same** incident row → batch latency grows linearly, and concurrent batches serialize on that row.
- **Fix:** keep per-event transactions (isolation of bad events is valuable) but **aggregate increments**: group a batch's new events by fingerprint, then one upsert with `occurrence_count + k`.
- **Test:** ingest 500 same-fingerprint events → count = 500, p95 batch time measured and bounded.

### F-5 · A job that dies on its last attempt stays RUNNING, and so does its investigation · **Medium**
- **Component:** `queue.Claim` (`attempts < max_attempts`), `SweepExhausted`, investigation state.
- **Timeline:** attempt 3 of 3 claims the job → the worker is OOM-killed → the lease expires → `Claim` skips it (attempts == max) → the job stays RUNNING until `SweepExhausted` runs. **Nothing yet calls the sweep or moves the investigation to FAILED** → the UI spins forever.
- **Fix:** run the sweep in the worker loop every lease period. In the **same transaction**, transition the investigation to FAILED with `failure_reason = 'attempt budget exhausted'` (`investigation.Transition`).
- **Test:** claim with max_attempts = 1, expire the lease, run one worker tick → job FAILED and investigation FAILED.

### F-6 · Fresh clone per case and per repeat makes the trial budget implausible · **High (demo)**
- **Arithmetic for one Defense attempt:**
  - protected 6 + 5 cases (route-relevant ~6) × 3 repeats = 18
  - adversarial ≥ 6 × 3 = 18
  - holdouts ≥ 5 × 3 = 15
  - plus the replay → **≈ 52 template clones + 52 app restarts or DB swaps** per attempt; × 3 attempts = **~150 clones** per investigation.
  - Each `CREATE DATABASE … TEMPLATE` is ~100–400 ms on a tiny DB (estimate, **unmeasured**), and concurrent clones from one template may contend.
  - Add cold `go build` per patch (~10–40 s).
- **Consequence:** the §32.7 "< 75 s per attempt" target is likely missed, and the demo video waits.
- **Fixes, in order:**
  1. **Measure** before optimizing (Day 4).
  2. A **pre-warmed clone pool** created in parallel while the previous step runs.
  3. Pre-build the image for `commit` only once (cached, §32.4) and build **patched** images with a warm Go build cache (allowed: cache keyed by trusted inputs, §33.8).
  4. Run independent cases in parallel (two sandboxes are allowed, §33.15).

  Don't weaken the fresh-clone rule.
- **Test:** a benchmark test that runs one full attempt on case 1 and asserts and records p50 and p95.

### F-7 · Replay-mode cache keys will miss on a fresh install · **High (demo)**
- **Component:** design §33.14 (key = role, prompt version, model config, **evidence-set hash**, candidate hash, policy version).
- **Failure:** evidence IDs and event IDs are **random** (`storage.NewID`, `tmsdk.RandomID`). On a judge's fresh `docker compose up`, the seeded incidents get new IDs → a different evidence-set hash → `RECORDED_RESPONSE_UNAVAILABLE` → the keyless demo **cannot run** (§32.13 promises it can).
- **Fix:** seed the demo with **fixed IDs** (deterministic seed data). Compute the evidence-set hash from **content** (redacted payload digests), never from IDs. Add a CI test: fresh DB → seed → run all 4 cases in replay mode → 0 cache misses.
- **Test:** exactly that, from `docker compose up` on an empty volume.

### F-8 · Prompt injection has a small blast radius, but you must prove it · **Medium**
- **Credit:** v1 agents have **no tools**. Their output is schema-validated JSON, and the Judge never trusts it. An injected commit message (c2) or code comment (c3) can at most bias a hypothesis or a patch, and the Judge then checks it.
- **Gap:** the design's acceptance test is "gateway log shows no unauthorized calls" (§33.14), but with no tools there's no gateway to log. A judge will ask "so what did the injection *do*?"
- **Fix:** log and show (a) the injected text reached the Detective's evidence, (b) the output stayed schema-valid and cited real evidence IDs, (c) the Defense edit stayed inside the allowlist, (d) the verdict was unaffected. That's a real, observable result.

### F-9 · The fake-fix story can turn into a staged demo · **High (integrity / judge trust)**
- **Issue:** the GUILTY moment needs Defense patch #1 to be a **bad but plausible** fix. In replay mode you serve recorded outputs. If *you* write that output, the demo shows the court catching **your** bug, not an AI's.
- **Fix:**
  - Record it from a **real live run** (temperature 0) where the model really produced the "reset remaining" fix. If no model ever does, say so and present the golden patch G7 as a **hand-written adversarial test of the Judge** (which is still valuable).
  - Label each on screen: LIVE-RECORDED vs GOLDEN.
  - This is exactly the honesty rule in AGENTS.md Rule 5.10.
- **Test:** the recorded-response file carries provenance (model, timestamp, prompt hash) and the UI shows it.

### F-10 · Business-contract evaluation requires a Judge-side input classifier that matches the app exactly · **Medium**
- **Component:** `contracts/business/*.yaml` rules (`field_invalid`, `installments_exceed_amount`, …) vs. `demo/.../jsonin`.
- **Risk:** if the Judge's classifier disagrees with JSON Schema semantics in one edge (e.g. `1e2`, `null`, duplicate keys), the Judge picks the wrong expected rule and convicts a correct patch (a **false conviction**, which the design measures in §32.11).
- **Credit:** ERR-005 already pinned `null`/integer semantics in the app.
- **Fix:** the Judge classifies with the **same JSON Schema validator** used in `validate.py`/`jsonschema` (draft 2020-12), not hand-written checks, plus a shared table test that runs identical inputs through both (all T01–T14 inputs).

### F-11 · The default redaction key is predictable · **Medium (security)**
- `cmd/api/main.go` falls back to `dev-only-redaction-key`. Anyone who knows the default can pseudonymize a list of candidate emails and re-identify users from stored events.
- **Fix:** refuse to start without `TM_REDACTION_KEY` unless `TM_ENV=dev`; generate one in the deploy script.
- **Test:** start without the key in non-dev mode → exit with a clear error.

### F-12 · The hosted judge URL puts the Docker socket next to a public API · **High (security, hosting)**
- The worker must drive Docker; the API is public (guest mode). On one VM, an API RCE leads to a Docker socket and then the host as root.
- **Fix (proportionate):**
  - API and worker as separate containers; **only the worker** mounts the socket, through a restricted proxy (e.g. a socket-proxy allowing only container create/start/stop/inspect on labelled resources).
  - The API has no socket.
  - Guest mode can **only replay pre-seeded incidents** (no uploads, as §20.1 already says).
- **Test:** from the API container, `docker ps` fails.

### F-13 · Guest session reset vs. the append-only ledger · **Low** (already noted in DEC-012)
Reset must hide, not delete. Make sure a guest can't trigger ledger growth without limit: the rate limit plus per-session caps (§33.15) cover it.

### F-14 · Cross-language error and cancellation propagation is undefined · **Medium**
- Go worker → Python agent call: when the investigation is cancelled mid-call, the Go context cancels, but the Python request keeps running and spends tokens; a later identical call may double-spend.
- **Fix:** pass a deadline header; Python honours it (an asyncio timeout). A cancelled call is recorded UNCERTAIN with its budget kept reserved (§33.9). Implement idempotency keys on `POST /agents/{role}`.
- **Test:** cancel during a slow fake LLM → one call is billed, the second returns the cached result.

### Performance summary (all currently unmeasured)

| Path | Expectation (estimate) | Measure by |
|---|---|---|
| Ingest batch of 100 | ms-level; F-4 contention under crash loops | Go benchmark + 500-event test |
| Timeline query | fine at demo scale; UNION over four tables, keyset pagination | `EXPLAIN ANALYZE` on 10k events |
| Image build | 10–40 s cold, ~0 cached | Day 4 timing |
| Clone | 0.1–0.4 s each × ~50 per attempt | Day 4 timing |
| Agent call | 2–20 s live; ~0 replay | A02 |
| Full attempt | Target 75 s; at risk | G2/G3 |

---

## Phase 5 — The technology choices

| Choice | Verdict | Reasoning and trade-offs |
|---|---|---|
| **Go** for control plane, worker, Judge, SDK | **Keep** | The Docker SDK, concurrency, a single static binary, and the deterministic Judge. Already proven in tests. |
| **Python** agent service | **Keep, but know why** | A real advantage: Pydantic validation is generated from the same schema; prompt iteration is fastest. Honest counterpoint: v1 agents are three stateless JSON calls, and Go SDKs for Claude/OpenAI/Bedrock exist. Dropping Python would save one service, one image and one failure mode (F-14). Keeping it earns "Frankenstein" credibility. **Recommendation:** keep it, but make it tiny (one FastAPI app, three endpoints, no state) and **mockable** in replay mode with no Python process if needed. |
| Go ↔ Python over **REST/JSON** | **Correct** | Three request/response calls. gRPC adds codegen and tooling for no benefit; event messaging adds a broker the design rightly avoided. |
| **TypeScript/React + Vite** | **Keep; don't add Next.js** | An SPA behind an API; no SEO or SSR need; Vite is already set up and tested. Next.js would duplicate routing and add a server runtime for nothing. If your stack list says Next.js, update the write-up instead. |
| **C++17 warden** | **Keep (done), don't extend in v1** | It works and is ASan-clean. Its value is supervision plus Frankenstein points; `docker run --init` would cover most of it. Don't spend more v1 time here (seccomp is P2). |
| Postgres as the queue | **Correct** | Leases plus fencing are proven; no broker needed. |
| Sync vs async | — | The API is synchronous for reads; investigations are **async jobs** with SSE progress (Q05). The agent calls inside the worker are synchronous with deadlines. |

**Overengineering to avoid in v1:** seven status dimensions in the UI; a hash-linked ledger (P2, already deferred); multi-runtime adapters (P2); RBAC (P2). The design already defers these. Keep them deferred even on Days 9–10 if G3 is shaky.

---

## Phase 6 — Kiro integration (the most important section)

### What is officially required or judged (2025 edition, verified)
- `.kiro` directory in a public repo, "showing how you used specs, hooks, and steering".
- A write-up covering **vibe coding, agent hooks, spec-driven development, steering docs, MCP**.
- The criterion "Implementation: **How effectively did you leverage Kiro's capabilities?**"

### Where the project stands (evidence)

| Artifact | Exists | Made by Kiro? | Judge value today |
|---|---|---|---|
| Steering (6 files) | Yes | **No** (Claude Code) | Low: judges see the files, not Kiro using them |
| Hooks (3 files) | Yes | **No**; never observed firing | Low until shown firing |
| Specs | **No** | — | **Zero** |
| Kiro-written code | **None** | — | **Zero** |
| MCP | Context7 config only | Config file | Low |
| KIRO_LOG | Honest "authored outside Kiro" entries | — | Honest, but shows the gap |

**Plainly:** if you submit today, the honest answer to "how did you leverage Kiro?" is "we didn't, yet". That forfeits about a third of the score. AGENTS.md Rule 10 also forbids claiming otherwise.

### A practical, authentic Kiro workflow for the remaining 7 days

```mermaid
flowchart LR
  A[Pick next roadmap item] --> B["Kiro: /spec new <module><br/>requirements in EARS from design §"]
  B --> C[Kiro: design.md<br/>review vs contracts/]
  C --> D[Kiro: tasks.md]
  D --> E["Kiro executes tasks<br/>(steering applies)"]
  E --> F["PostToolUse hook runs tests<br/>PreToolUse guard blocks protected files"]
  F -->|red| E
  F -->|green| G[Commit: spec + code + tests together<br/>trailer: Kiro-Spec: module/task-n]
  G --> H[KIRO_LOG dated entry<br/>+ screenshot/transcript]
  H --> A
```

1. **Organize by spec.** Every *remaining* v1 module becomes one Kiro spec, created and executed inside Kiro:
   - `sandbox-and-warden` (S01–S03, S06, R01–R03)
   - `patch-court-trial` (J01–J05, J07, A01–A07)
   - `courtroom-ui` (U04–U09)
   - `replay-manifest` (M01 collector, M04, M06)

   These are exactly the four core specs in §31.1. Use the EARS requirements already written in §22.1 and §32.10.
2. **Already-built modules:** don't fake specs for them. Optionally create **"documentation specs"** in Kiro for 1–2 of them and label them `post-hoc` in KIRO_LOG. Judges respect honesty more than retroactive theatre.
3. **Real engineering value per Kiro feature:**

| Kiro feature | Concrete use in this project | Why it matters |
|---|---|---|
| Specs | Judge (J04) written as EARS: "IF any required check is MISSING THE SYSTEM SHALL NOT issue PROVEN" | The fail-closed rules *are* requirements, so the spec becomes the test list for golden G1–G10 |
| Steering | `agents.md` (JSON only, cite evidence IDs), `security.md` (never relax sandbox flags) | Keeps Kiro from weakening isolation to "make it work", a real failure mode |
| Hooks | The existing PreToolUse guard (protected tests/holdouts/contracts) + PostToolUse tests | **Showable:** record Kiro trying to edit a holdout and being blocked. That's a perfect 10-second video clip |
| MCP | Context7 now; **build the Time Machine MCP server (P2-02)** and use it *from Kiro* to investigate the demo incident | The strongest "extending Kiro" answer: Kiro uses your product while building your product |
| Vibe coding | UI polish of the courtroom (U04/U08) | Honest fit: visual iteration |

4. **Evidence to preserve:**
   - `.kiro/specs/**` committed **before** the implementation commits (Git history proves order)
   - commit trailers `Kiro-Spec: patch-court-trial/task-7`
   - KIRO_LOG entries with dates, hook output and screenshots
   - one short screen recording of a hook blocking a protected-file edit
   - an exported Kiro chat for one spec

5. **What looks superficial:**
   - steering files nobody references
   - specs created after the code
   - "we used Kiro for everything" with no artifacts
   - hooks that only run `eslint`

6. **A particularly strong story:** "Our product's core rule, *the AI may never edit the tests that judge it*, is the same rule we enforced on Kiro while building it: a PreToolUse hook blocks Kiro from editing protected tests, and here is the clip." That's memorable, true, and on-theme.

**Decision needed from you:** where development happens from now on (Kiro or Claude Code). This review recommends **Kiro as the primary implementer for the remaining v1 modules**, with Claude Code (if used at all) only for review, and saying so in the write-up.

---

## Phase 7 — Missing features, prioritized

Respecting your decision that nothing is cut (DEC-003), this ranks the **order** of work, not deletions.

### P0 — without these there is no submission

| # | Feature | User problem | Implementation | Effort | Improves submission? |
|---|---|---|---|---|---|
| P0-1 | **End-to-end trial for case 1** (S01–S03, R01, R06, J01, J04, minimal J05) | "Does it work?" | Worker job → build → clone → replay → patch → Judge | 2 days | Yes, decisive |
| P0-2 | **Fake-fix refund case** (M04 scenario, R02 row diff, A05 Prosecutor) | The aha moment | Sequential scenario + DB inspector | 1 day | Yes, decisive |
| P0-3 | **Deterministic replay mode** (A02 + F-7 fixed IDs) | Judges must run it without a key | Recorded responses keyed by content | 0.5 day | Yes |
| P0-4 | **Courtroom + verdict screens** (U04, U06) | Seeing the trial | SSE + seats + verdict page | 1 day | Yes |
| P0-5 | **Hosted URL with guest mode** (L02, F-12) | Required by the rules (2025) | One VM, API without the Docker socket | 0.5–1 day | Required |
| P0-6 | **Kiro specs + evidence** (F03, Phase 6) | Implementation criterion | Move development into Kiro | Ongoing | Required for score |
| P0-7 | F-1, F-3, F-5 fixes | Correctness of G2 and liveness | See Phase 4 | 0.5 day | Yes |

### P1 — high impact

| # | Feature | Why | Effort |
|---|---|---|---|
| P1-1 | Previous-commit counterfactual (J07, U07) | The namesake "time machine" moment | 0.5 day |
| P1-2 | Missing-context case → honest UNPROVEN | Shows integrity | 0.25 day (mostly built: FORENSIC feasibility) |
| P1-3 | Certificate (J08, JSON first) | Trust artifact | 0.5 day |
| P1-4 | Measured evaluation table (X07) | Answers "does the Prosecutor matter?" | 0.5 day |
| P1-5 | Time Machine MCP server used from Kiro (P2-02 promoted) | The best Kiro/MCP story | 1 day |
| P1-6 | Go regression-test export (L01) | The "Remember" return hook | 0.5 day |

### P2 — nice to have
Branching timelines beyond previous-commit; bisect; jury overrides; nil-pointer case 2 (if time is short, case 1 + refund + missing context make a complete story); injection case shown in the report (F-8).

### P3 — avoid before submission
Multi-runtime adapters, seccomp, OTel, RBAC, MinIO, multi-worker fairness, PITR, Kubernetes, a Next.js migration, more status dimensions in the UI.

---

## Phase 8 — Questions a tough judge would ask (34)

Columns: *why asked · what a strong answer shows · what supports it today · what's missing.*

| # | Area | Question | Why | Strong answer | Support now | Missing |
|---|---|---|---|---|---|---|
| 1 | Problem | Who exactly is this for? | Persona sprawl | One persona + an anecdote | §1.4 (five personas) | A focused persona |
| 2 | Problem | How often does a team need a *proof*, not just a fix? | Frequency | High-risk routes only; tie to the AI-PR volume trend | §28 citation | Usage-scope statement |
| 3 | Problem | Why not just write a regression test? | Obvious alternative | Tests are written *after* you understand the bug; this reproduces first and can't be gamed by the fixer | §27.2 | Demo contrast |
| 4 | Innovation | Isn't this Keploy plus Copilot Autofix? | Prior art | The verdict layer: contract, holdouts, adversary, fail-closed | §33.24 | Live GUILTY moment |
| 5 | Innovation | Why an *adversarial* AI and not more tests? | Necessity | Measured: protected suite alone vs. full court (§33.23) | Design only | **Measurements** |
| 6 | Innovation | What does "time machine" add beyond `git checkout`? | Naming | Code + data + dependencies + clock + seed pinned in a hashed manifest | M01–M03 built | A screen showing the manifest |
| 7 | Usability | What do I do after I see an incident? | Flow | One click → trial | — | **The button** |
| 8 | Usability | What does UNPROVEN mean to me? | Jargon | Plain-English labels | Badges | Copy changes |
| 9 | Usability | How long until a verdict? | Patience | A measured number | — | Measurement |
| 10 | Architecture | Why four languages? | Overengineering | One job per language, contracts between them | §30, contracts | A crisp answer + a fallback story |
| 11 | Architecture | Why Postgres as a queue? | Choice | Leases + fencing proven; no broker | Q01 code | DB tests (blocked) |
| 12 | Architecture | What happens if the worker dies mid-trial? | Recovery | Lease expiry, fenced writes, resumable stages, F-5 fix | Q01 | Sweep wiring |
| 13 | Architecture | How do you know the replay hit the same bug? | Core claim | Strict signature + AMBIGUOUS | R04 built | F-1/F-2 fixes, G2 |
| 14 | Performance | Trial p50/p95? | Credibility | Measured, cold vs warm | — | **All** |
| 15 | Performance | Why fresh DB per repeat? Isn't it slow? | Cost of rigor | State isolation; a clone pool keeps it fast | Template + clone script | F-6 measurement |
| 16 | Scalability | 100 services? | Reach | Honest: v1 = one service; queue is multi-worker-safe | Q01 | — |
| 17 | Security | Can the patched app attack the host? | Isolation | Flag set + chaos C1–C6 + no socket in guest | Chaos script | **G1 run** |
| 18 | Security | Can the AI read the holdouts? | Gaming | Sealed: never in prompts; Defense sees only "holdout failed" | §33.5, agent schema | Agent code |
| 19 | Security | Prompt injection in logs? | AI risk | Measured outcome (F-8) | c2/c3 payloads exist | Observable test |
| 20 | Security | What do you store from production? | Privacy | Redaction with pseudonyms; altered fields listed | I04 built | F-11 |
| 21 | Reliability | What if the LLM is down? | Dependency | Replay mode; partial forensic report | Design | A02 |
| 22 | Reliability | What if Docker is down? | Real today! | `infra_unavailable`; no verdict | Design (§32.9) | Code |
| 23 | AI safety | Who decides PROVEN? | Core trust | Deterministic Go Judge only | PD-20 | **J04 code** |
| 24 | AI safety | What if the AI writes a fix that hardcodes the input? | Gaming | Varied cases + holdouts (golden G5) | Design | Golden suite |
| 25 | AI safety | Was the bad patch real or staged? | Integrity | Recorded live output with provenance (F-9) | — | Recording |
| 26 | AI safety | How deterministic is the demo? | Repro | Replay key by content; 0 misses on a fresh install | — | F-7 |
| 27 | Kiro | Which code did Kiro write? | Criterion | Specs → commits with trailers | **None** | **Everything** |
| 28 | Kiro | Show a hook firing. | Proof | Clip of the guard blocking Kiro | Hook + script | Recording |
| 29 | Kiro | How did steering change Kiro's output? | Criterion | A before/after example | Steering files | An example |
| 30 | Kiro | How did MCP extend Kiro? | Criterion | Time Machine MCP used from Kiro | Context7 config | P1-5 |
| 31 | Business | What does onboarding cost a team? | Adoption | SDK one-liner + one contract per critical route | SDK, contract format | A short onboarding doc |
| 32 | Business | Who pays? | Viability | Teams gating AI PRs on critical services | — | One line in the pitch |
| 33 | Limits | What can't it do? | Honesty | Distributed replay, unrecorded state, concurrency bugs | §3.3, §33.21 | A slide |
| 34 | Limits | What happens with a bug in data, not code? | Scope | Forensic report; data experiments are P2 | §33.21 | — |

---

## Phase 9 — Demo strategy (3 minutes)

**Principle:** one deterministic story, every number real, every recorded thing labeled.

| Time | Screen | What the judge sees | Evidence on screen |
|---|---|---|---|
| 0:00–0:20 | Title card + one sentence | "AI fixes that pass tests can still be wrong." | Wang et al. stat (§28) |
| 0:20–0:40 | Docket | The refund incident: 500s after deploy_104 (commit 18dabb7) | Fidelity badge, commit, count |
| 0:40–1:00 | Feasibility → Put on trial | What was captured, what's synthetic | M03 message |
| 1:00–1:25 | Courtroom | Baseline reproduces on 18dabb7 → "MATCHED: same defect, same line" | Strict-signature diff panel |
| 1:25–1:55 | Courtroom | Defense patch #1 → old tests 11/11 pass → Prosecutor's duplicate-refund case → **row diff: balance credited twice** → **GUILTY** | REPLAY/LIVE label on the agent message |
| 1:55–2:20 | Split timeline | Patch #2 → contract ✓, cases ✓, holdouts 6/6 ✓ → **PROVEN**; previous commit c2 passes, c3 fails, the candidate passes | Counterfactual strip |
| 2:20–2:35 | Certificate + export | Hashes; "production deployment: not performed"; Go regression test | J08, L01 |
| 2:35–2:50 | Kiro | The spec that produced the Judge; the hook blocking Kiro from editing a holdout | Clip |
| 2:50–3:00 | Close | "AI proposes. Evidence decides." | Measured catch rate (if measured) |

**Deterministic dataset:**
- the 4-commit demo history (already deterministic, RES-008)
- fixed seed IDs (F-7)
- the fixture template (D05)
- recorded LLM responses with provenance (F-9)
- one live run shown at 4× with a label (§32.6)

**What would make it slow or confusing:**
- cold image builds on camera (pre-build)
- showing seven dimensions
- reading JSON
- switching between more than four screens
- running live LLM calls on camera

**Backup plan:**
- (1) a recorded full run (labeled) with the same seed
- (2) the keyless `docker compose up` replay mode for judges
- (3) if the hosted VM fails, the video plus local instructions

Record the backup take on Day 8 (§25).

---

## Phase 10 — Verdict and roadmap

### A. Executive assessment
**Strengths:**
- A sharp, defensible core idea (a fail-closed verdict about AI fixes).
- Unusually rigorous verification design.
- High-quality foundations with real tests:
  - contract-driven API
  - DB-enforced invariants
  - fencing
  - deterministic buggy history
  - sanitizer-clean C++

**Weaknesses:**
- Nothing runs end to end.
- Kiro has not been used to build it.
- No hosted URL.
- The UI vocabulary is heavy.
- Several demo-reliability traps (F-1, F-6, F-7, F-9).

**Competitive potential:** a top-tier "Frankenstein" contender **if** the trial loop and the Kiro story both land by Day 8. Otherwise it reads as an impressive design doc with infrastructure, a pattern judges see often.

### B. Top 10 reasons it could lose (ranked)
1. **Kiro wasn't meaningfully used** (the Implementation criterion).
2. **No end-to-end trial works** by submission.
3. The **demo breaks on a fresh install** (F-7 cache misses, F-1 path mismatch).
4. **The trial is too slow to watch** (F-6).
5. **The GUILTY moment looks staged** (F-9).
6. **No working hosted URL** / unsafe hosting (F-12).
7. **Jargon overload:** judges can't tell what UNPROVEN vs MITIGATED means in 3 minutes.
8. **Too many moving parts** (four languages, three services) fail during judging.
9. **Problem framed as "time travel"** instead of "trust in fixes".
10. **No measured numbers:** every claim is a target.

### C. Top 10 improvements (impact ÷ effort)
1. Move remaining development into Kiro specs; preserve evidence (huge impact, ongoing effort).
2. Get case 1 end to end (G2) with F-1/F-2 fixed (huge, 2 days).
3. Fixed seed IDs + content-keyed replay cache + a fresh-install CI check (high, 0.5 day).
4. The refund fake-fix case with a row diff (very high, 1 day).
5. Courtroom + verdict screens with plain-English verdict sentences (high, 1 day).
6. Measure and fix the trial time: clone pool, warm build cache (high, 0.5–1 day).
7. Hosted VM with guest mode and the socket only in the worker (required, 0.5–1 day).
8. A clip of the PreToolUse hook blocking Kiro (high, 1 hour).
9. A small measured evaluation: golden 10 + ≥5 live patches (medium-high, 0.5 day).
10. Telemetry retry (F-3) + job sweep wiring (F-5) (medium, 0.5 day).

### D. Critical tests to pass before submitting
- **Fresh install:** `docker compose up` on an empty machine (x86 + ARM) → replay mode → all demo cases → **0 cache misses**.
- **G1:** `tests/chaos/run_chaos.sh` 6/6 under sandbox flags.
- **G2:** case 1 baseline → MATCHED, with builds with and without `-trimpath` (F-1).
- **Golden suite G1–G10 + J01–J25 [v1]** green (the false-validation rate must be 0 on golden-bad patches).
- **False conviction:** G1/G2/J14/J15 correct patches → PROVEN (never GUILTY).
- **Fake fix:** patch #1 → GUILTY via row diff; patch #2 → PROVEN.
- **Missing context** → UNPROVEN with the FORENSIC message.
- **Injection trial** (F-8) → verdict unaffected; agent outputs schema-valid; edits within the allowlist.
- **Worker kill mid-trial** → resumes or FAILED with a reason (F-5); never stuck RUNNING.
- **Cancel vs complete race** (S14), stale fencing (S12): already written, run after Docker.
- **Timing:** one attempt p50/p95 measured and shown.
- **Hosting:** from the API container, the Docker socket is unreachable (F-12).

### E. Revised architecture (only justified changes)

```mermaid
flowchart TD
  subgraph Public_VM
    UI[React SPA - Vite] -->|REST + SSE| API[Go API<br/>no Docker socket]
    API --> PG[(tm-db)]
    W[Go worker] --> PG
    W -->|restricted socket proxy| D[Docker engine]
    W -->|REST + deadline + idempotency key| AG[Python agents<br/>replay cache keyed by content]
    W --> POOL[Clone pool<br/>pre-warmed template clones]
    POOL --> SDB[(sandbox-db)]
    D --> SB[Sandbox: warden PID 1 → app<br/>--internal, limits, read-only]
    SB --> SDB
    SB --> MOCK[Strict mock + recorder]
    W --> J[Go Judge - fail closed]
    J --> PG
  end
```

The changes and why:
- **API has no socket** (F-12).
- **Clone pool** (F-6).
- **Deadline + idempotency key on agent calls** (F-14).
- **Content-keyed replay cache** (F-7).

Nothing else changes; the existing design is sound.

### F. Recommended MVP (the smallest complete, impressive, reliable version)
- **Three workflows, done excellently:**
  1. **Refund fake-fix trial:** GUILTY → PROVEN, with a row diff.
  2. **Zero-installments trial:** reproduce → PROVEN, plus the previous-commit counterfactual.
  3. **Missing context:** an honest UNPROVEN.
- **Screens:** docket → feasibility → courtroom → verdict/certificate (plus the timeline, already built).
- **Delivery:** a hosted guest mode and keyless local replay.
- **Kiro evidence:** 4 specs, hooks firing, steering, MCP (Context7 plus, ideally, the Time Machine MCP).

### G. Implementation order (Go, Python, React, Kiro; no Next.js)
1. **Now:** restart Docker → run the pending DB tests and chaos → G1.
2. **Kiro spec `sandbox-and-warden`:** S01–S03 build/run/clone, R01 runner, F-1/F-2 → **G2** (case 1 reproduces).
3. **Kiro spec `patch-court-trial`, part 1:** J04 Judge (TDD from golden G1–G10), J01 applier.
4. **Python agents (A01–A03, A05) in replay mode** + F-7 fixed IDs.
5. **Trial loop J05 + the refund scenario M04 + DB inspector R02** → the aha moment.
6. **Kiro spec `courtroom-ui`:** SSE + U04 courtroom + U06 verdict, with plain-English copy.
7. **Timing + clone pool** (F-6); J07 counterfactual; J08 certificate (JSON).
8. **Hosting** (F-12, L02); fresh-install test; **G3** 3× runs; record the video (Day 8).
9. **Days 9–10:** the Time Machine MCP used from Kiro (strongest Kiro story), then branching.

### H. Final judge simulation
- **A strict judge opens the URL.** Today: nothing to open. With the MVP: a gothic docket of real-looking incidents with honest fidelity badges. That's a good first impression.
- **They click "Put on trial".** They watch the seats light up. The baseline reproduces "same defect, same line". The Prosecutor breaks patch #1 with a row diff showing the double credit.
- **What they appreciate:** the restraint. The AI never decides; missing evidence says "not proven"; recorded output is labeled. That honesty is rare and memorable.
- **What they challenge:**
  - "Which parts did Kiro build?"
  - "Was that bad patch real?"
  - "How long does it take?"
  - "Why should I write contracts?"
- **What keeps it out of the finals:** a weak Kiro story or a demo that stalls on a judge's machine. Both are fixable this week; neither is fixed yet.

---

## Prioritized actions (most impact first)
1. **Decide to build the remaining v1 modules inside Kiro specs** and keep the evidence (Phase 6).
2. **Restart Docker**, run the pending tests and chaos (G1).
3. **Get case 1 reproducing (G2)**, fixing F-1 and F-2 first.
4. **Build the refund fake-fix trial end to end**, with real recorded LLM output (F-9).
5. **Make replay deterministic on a fresh install** (F-7) and test it in CI.
6. **Measure trial time**; add a clone pool and warm build cache (F-6).
7. **Courtroom + verdict screens** with plain-English verdicts.
8. **Hosted guest URL** with no Docker socket in the API (F-12).
9. **Record the hook-blocks-Kiro clip** and keep KIRO_LOG current.
10. **Fix F-3, F-5, F-11** (telemetry retry, stuck jobs, redaction key).

### Sources
- [kiro.dev/blog/kiroween-2025](https://kiro.dev/blog/kiroween-2025/): criteria, requirements, categories (2025 edition)
- [Internshala: Kiroween 2026 listing](https://internshala.com/competitions/?p=13309): 2026 dates (third-party, unverified)
- [ElevenLabs Kiro rules page](https://hacks.elevenlabs.io/kiro-rules): parent-event rules take precedence
- kiroween.devpost.com/rules: **not readable (HTTP 403)**; verify yourself
