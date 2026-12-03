# Time Machine — Feature Roadmap

Source of truth: [Time_Machine_Patch_Court_Design_v3.0.md](Time_Machine_Patch_Court_Design_v3.0.md) (§ = section number in that doc).
Day numbers refer to [PLAN_10_DAYS.md](PLAN_10_DAYS.md). Days 1–8 (Nov 25 – Dec 2) build all of v1 · Days 9–10 (Dec 3–4) add [P2] features · Final submit Dec 4 evening IST · Deadline Dec 5, 3:30 AM IST.
Nothing from the design doc is cut. Every capability is listed below with a checkbox.
v3.1 (design §34): review findings F-1..F-14 are tracked as items below (F-1, F-2, F-3, F-5, F-11 are already fixed; see SYSTEMS.md).

## Status legend

| Mark | Meaning |
|---|---|
| `[ ]` | Not started |
| `[~]` | Started / in progress |
| `[x]` | Completed (built **and** its tests pass; see Definition of Done in [AGENTS.md](AGENTS.md)) |

Rules:

- At most two items should be `[~]` at once. The active one is mirrored in [WHAT_AM_I_DOING_NOW.md](WHAT_AM_I_DOING_NOW.md).
- When an item turns `[x]`, remove it from WHAT_AM_I_DOING_NOW.md and add a `RES-###` line to [SYSTEMS.md](SYSTEMS.md).
- When a whole section below is `[x]`, collapse it to one line: `- [x] <Section> — done on Day N`.
- Never mark `[x]` for something that only exists as a plan, a stub or a hardcoded result.

## Gates

- [x] **G1 — Day 3 (Nov 27) midday:** C++ warden passes C1–C6, or fall back to Docker `--init` + `timeout` (§30.3)
- [x] **G2 — Day 4 (Nov 28):** baseline replay of demo case 1 matches the strict signature (passed 2026-11-26, RES-022)
- [x] **G3 — Day 7 (Dec 1):** full demo runs end to end 3× in a row (passed 2026-12-01, RES-096)
- [ ] **G4 — Day 8 (Dec 2) evening IST:** v1 complete, video recorded, draft submission saved
- [ ] **G5 — Day 10 (Dec 4) evening IST:** Day 9–10 features merged, video/README updated, final submission

---

## v1 — Hackathon submission (Days 1–8)

### 0. Project tracking

- [x] F00 Planning and tracking docs: ROADMAP, PLAN, SYSTEMS, WHAT_AM_I_DOING_NOW, AGENTS, CLAUDE — Day 1

### A. Foundation & Kiro (§21, §22, §30, §31, §32.14)

- [x] F01 Repo scaffold per §21, `git init`, LICENSE, README skeleton, `.env.example`, `.gitignore` (keep `.kiro/` committed) — Day 1
- [x] F02 `.kiro/steering/`: architecture, languages, security, agents, design, testing — Day 1
- [ ] F03 4 core specs **generated in Kiro** (`/spec new`): replay-manifest, sandbox-and-warden, patch-court-trial, courtroom-ui — Day 1–2
- [x] F04 Kiro hooks per language (§30.2) + block edits to protected tests/contracts — Day 2
- [~] F05 `docs/KIRO_LOG.md` with dated entries — ongoing from Day 1
- [x] F06 `contracts/`: openapi.yaml, manifest/agent-io/verdict JSON schemas; generated Go/Python/TS clients — Day 1
- [x] F07 `contracts/business/`: `POST /api/payments` and refund route contracts (§33.3) — Day 1
- [x] F08 `docker-compose.yml` starting every component — Day 2 → Day 7
- [~] F09 Kiro-centred workflow for remaining v1 modules: specs before code, `Kiro-Spec:` commit trailers, hook-blocks-Kiro clip (design §34.3, review K-1; decided DEC-024: Kiro owns patch-court-trial + courtroom-ui, see docs/WORK_SPLIT.md) — Day 4 →

### B. Demo service & Go SDK (§28.5, §32.2–32.4, §33.8)

- [x] D01 Go `payment-service` with injected `Clock` and seeded RNG — Day 1
- [x] D02 Go SDK: recover middleware (panic → 500 + failure event), async bounded collector — Day 1
- [x] D03 Git history with known faults (zero installments, missing customer, refund double credit) + good previous commit — Day 2
- [x] D04 `go mod vendor` committed; `-mod=vendor` builds — Day 2
- [x] D05 Fixtures, seed, template Postgres DB per fixture — Day 2
- [x] D06 `demo/protected-tests/` (read-only) + ≥5 sealed holdouts per route — Day 2–3
- [x] D07 Editable-path allowlist per demo service — Day 2
- [x] D08 Injection payloads in a valid full trial — Day 8 (RES-050, RES-096, RES-097)
- [x] D09 Record Defense patch #1 (the fake fix) from a **real model run** with `recording.origin`; if no model produces it, label it SCRIPTED (review F-9) — Day 6 (RES-095: live fake fix GUILTY, then PROVEN; stored as live-recorded, C35)

### C. Storage & ingestion (§6, §8, §32.9, §33.13, §33.18)

- [x] I01 PostgreSQL migrations: §8.2 + §28.8 + §33.18 — Day 2
- [x] I02 One project, one ingest token, one admin user — Day 2
- [x] I03 Ingest API: auth, schema validation, 256 KB limit, 400/413/422, clock-skew flag — Day 2
- [x] I04 Redaction: type-preserving, scoped consistent pseudonyms — Day 3
- [x] I05 Dedup on `(project_id, source_event_id)`; changed payload → conflict — Day 3
- [x] I06 Deployment → commit + image digest mapping — Day 2
- [x] I07 Allowlisted Git repo: commits and diffs — Day 3
- [x] I08 Local artifact store: hashes, pins, verify-on-read, fail closed — Day 3
- [x] I09 Ingest aggregation per fingerprint, only if measurement shows hot-row contention (review F-4) — Day 5

### D. Timeline & incidents (§7, §33.10)

- [x] T01 Grouping fingerprint (Go only; environment in, deployment out) — Day 3
- [x] T02 Atomic incident upsert, counters, min/max occurrence, reopen rule — Day 3
- [x] T03 Timeline API — Day 3
- [x] T04 One active investigation per incident (409 + existing ID) — Day 4

### E. Replay Manifest (§2.1, §9, §33.11)

- [x] M01 Immutable manifest builder, canonical JSON hash — Day 4
- [x] M02 Per-input status + fidelity — Day 4
- [x] M03 Feasibility analyzer — Day 4
- [x] M04 Sequential scenario (duplicate refund) — Day 6
- [x] M05 Pinned occurrence + evidence snapshot — Day 4
- [x] M06 `POST /investigations/{id}/context` + WaitingForContext — Day 7

### F. Sandbox & C++ warden (§10, §30, §32.4, §33.6, §33.8)

- [x] S01 Trusted build container; image cache key = commit + patch hash + profile — Day 4
- [x] S02 Run flags: `--internal`, memory/cpus/pids, read-only rootfs, non-root, cap drop, log cap — Day 4
- [x] S03 Template DB clone per case and repeat — Day 4
- [x] S04 Strict mock container + recorder — Day 5
- [x] S05 C++ warden: PID 1, signals, reaping, timeout, `usage.json` (display only) — Day 2–3 → **G1**
- [x] S06 Cleanup by run ID + generation; reaper — Day 5
- [x] S07 Admission control: max 2 sandboxes per investigation — Day 5
- [x] S08 Pre-warmed clone pool + warm build cache; measure one attempt p50/p95 cold and warm (review F-6) — Day 4–6
- [x] S09 One sandbox per slot per repeat with a DB swap per case, rotated case order, restart-per-case fallback for stateful patches, start an attempt only if its estimate fits (RES-076); measure one attempt n >= 20 (RES-065); the report names the mode that ran (RES-077) (design §35.2, DEC-038, Kiro RQ-7) — Day 5–6

### G. Replay & trusted observers (§11, §33.4, §33.7)

- [x] R01 Trusted HTTP runner + outcome classes — Day 4
- [x] R02 DB row inspector (row diff by PK and column) — Day 5
- [x] R03 Host monitor (Docker API/cgroups) — Day 5
- [x] R04 Strict replay signature + AMBIGUOUS — Day 4
- [x] R05 Response normalization ignore-list — Day 4
- [x] R06 Baseline replay of case 1 reproduces → **G2** — Day 4
- [x] R07 Fresh-install replay determinism: fixed seed IDs, content-keyed replay cache, CI check with 0 misses (review F-7) — Day 5 (RES-097: fresh install, whole demo, 0 misses)

### H. Python agent service (§12, §32.6, §33.14)

- [x] A01 FastAPI `POST /agents/{role}`, schema validation, one repair retry — Day 5
- [x] A02 `LLM_MODE=live|replay`, canonical key, `RECORDED_RESPONSE_UNAVAILABLE` — Day 5
- [x] A03 Detective: hypothesis schema with evidence IDs — Day 5
- [x] A04 Defense: search/replace edits, max 3 attempts — Day 5
- [x] A05 Prosecutor: declarative cases, ≥50% varied values — Day 6
- [x] A06 Information boundaries + tool gateway log — Day 6
- [x] A07 Timeouts, backoff with jitter, UNCERTAIN calls — Day 6
- [x] A08 Agent service honours `deadline_ms` and `idempotency_key`; sets `recording` on every REPLAY response (review F-14, F-9; contract done) — Day 5
- [x] A09 Budget counts provider requests: contract fields `max_provider_requests` / `provider_requests` + `PROVIDER_REQUEST_CAP_REACHED`; service enforces the allowance (Codex, RES-071); J09 reserves and refunds (Kiro, RES-078) (design §35.5, DEC-041) — Day 6

### I. Patch Court & Judge (§28, §33.2–33.5, §33.15–33.17)

- [x] J01 Patch applier: allowlist, atomic, tree hash, AST literal warning — Day 5
- [x] J02 Case validation vs contract; frozen set; adequacy (≥3/branch, ≥6 total) — Day 6
- [x] J03 3 repeats per case on fresh clones; NONDETERMINISTIC blocks PROVEN — Day 6 (RES-069, RES-076)
- [x] J04 Fail-closed Judge, status dimensions, MITIGATED — Day 6
- [x] J05 Trial loop GUILTY → retry (max 3) → UNRESOLVED — Day 6 (Kiro, RES-063; runs in the worker once S09's runner exists, RQ-8)
- [x] J06 Causal experiments → EXPERIMENTALLY_SUPPORTED — Day 7
- [x] J07 Previous-commit counterfactual — Day 6
- [x] J08 Evidence ledger + certificate (JSON + PDF) — Day 7
- [x] J09 Global budget, atomic reservations — Day 6 (RES-078; token recording from response metadata still open, R7.8)
- [x] J10 Certificate `repeat_policy` (3 repeats detect p >= 0.632 at 95%, DEC-055) and the same sentence in verdict details + README (design §35.3, DEC-039) — Day 7 (RES-073)

### J. Jobs, API & progress (§14, §15, §33.9)

- [x] Q01 Jobs table, lease, fencing, lease predicate on every write — Day 3
- [x] Q02 Investigation state machine — Day 4
- [x] Q03 Cancel vs complete race — Day 7
- [x] Q04 API endpoints §15 + `/trial` + `/export?format=go` — Day 4–7 (RES-072, RES-079; `/demo/session/reset` is L02)
- [x] Q05 SSE with Last-Event-ID, heartbeat, polling fallback — Day 7

### K. Courtroom UI (§17, §28.6)

- [x] U01 React + TS + Tailwind; generated API types; recorded fixtures — Day 2
- [x] U02 Docket — Day 3
- [x] U03 Timeline scrubber — Day 4
- [x] U04 Courtroom live trial — Day 5 (Codex; real event fields RES-075/RES-081, INCONCLUSIVE terminal RES-083)
- [x] U05 Split timeline — Day 6 (Codex, RES-071; live data from `/results` since RES-072, screenshots RES-075)
- [x] U06 Verdict + case report + certificate — Day 7 (Codex, RES-071; `/trial` and repeat policy live since RES-075, screenshots RES-075)
- [x] U07 Separate counterfactual 3-timeline screen — Day 7 (Codex, merged RES-070; check on real data at G3); C36 shows the last attempt's R0 next to the previous and failing commits, checked on G3 run inv_9c4f700e7b7858c6
- [x] U08 Gothic theme, a11y, reduced motion, REPLAY/RECORDED/LIVE labels — Day 7 (Codex, C21 merged RES-071; LIVE-without-recording label RES-081)
- [x] U09 Feasibility analyzer screen — Day 5
- [x] U10 Plain-English verdict + provenance labels wired into courtroom and verdict screens (copy module done, `frontend/src/lib/verdictCopy.ts`) — Day 5–7 (Codex, merged RES-070; seen live RES-075, RES-081)

### L. Tests (§22.4, §32.10, §33.19)

- [x] X01 Judge golden G1–G10 + [v1] J-tests — Day 6
- [x] X02 Warden chaos C1–C6 — Day 3
- [x] X03 [v1] T-tests — Days 6–8 (RES-086)
- [x] X04 [v1] S-tests - Day 7 (RES-086, RES-097, RES-098; S20 Codex C37 `restores durable trial events once and stops reconnecting after COMPLETED`)
- [x] X05 Property-based invariants — Day 7 (RES-086)
- [x] X06 E2E: 4 demo cases - Day 7 (reproduce stage 4 of 4 and the refund case through the trial, 3 runs in a row, RES-096)
- [x] X07 Measured evaluation in README — Day 8 (Claude Code CC1, RES-099: `bash scripts/eval/run_eval.sh`, docs/EVALUATION.md)
- [x] X08 Judge/app input-classifier equivalence: identical T01–T14 inputs through both (review F-10) — Day 6 (RES-086)

### M. Delivery (§31.3, §32.13)

- [x] L01 Go regression test export — Day 7 (RES-079)
- [~] L02 VM deploy: guest mode, rate limit, spend caps, kill switch, session reset — Day 7 (backend done RES-091, DEC-063: guests replay only, so no spend; the VM waits on OD-03)
- [~] L03 Keyless `docker-compose up` on a fresh x86 and ARM machine — Day 8 (x86 verified, CC-RES-003; ARM needs an ARM machine)
- [x] L04 Full demo 3× → **G3** — Day 7 (RES-096)
- [ ] L05 Video < 3 min + backup take — Day 8
- [ ] L06 README, Kiro write-up, draft submission → **G4** Day 8; final → **G5** Day 10
- [ ] L07 Blog + social `#KiroweenHackathon26` — Day 8
- [x] L08 Restricted Docker socket proxy: only the worker reaches Docker; the API container has no socket (review F-12) — Day 7

---

## P2 — Bonus features (§29.2, in value order)

Days 9–10 take items in this order, starting only after **G4**. Anything not finished by Day 10 stays here for after the hackathon.

- [x] P2-01 Branching timelines: `POST /investigations/{id}/branches`, delta model, UI (§24.2) — **Day 9** (Kiro, DEC-068; RES-103, RES-104)
- [x] P2-02 Time Machine MCP server (Node/TS), used from Kiro (§12.3) — **Day 10** (Codex, merged RES-070; registered by the user and used from Kiro, RES-102)
- [x] P2-03 Git bisect replay + bisect view (§24.1) (Claude Code CB2, DEC-068; reviewed and merged, RES-104)
- [x] P2-04 Human-approved GitHub PR (FR16) (Claude Code CB1, DEC-068) (RES-100; dry run by default, a real PR needs the user)
- [x] P2-05 Human jury with logged overrides (§28.1) (Claude Code CB3, DEC-068)
- [ ] P2-06 Runtime adapters + demo services: Python orders (rounding), Node inventory (unhandled rejection), C++ pricing (overflow) (FR34)
- [x] P2-07 pytest / Jest / GoogleTest export (§28.7)
- [x] P2-08 Flaky-failure repeated trials, reproduction rate (FR32) (Kiro, RES-105)
- [~] P2-09 Mutation testing of Prosecutor tests (§28.4)
- [ ] P2-10 C++ warden seccomp profile (§30)
- [ ] P2-11 Review, Evidence and Git Analysis agents as separate roles (§12)
- [ ] P2-12 Trace / dependency graph explorer (FR17)
- [ ] P2-13 Multiple repositories (FR18)
- [ ] P2-14 Automatic incident monitoring within quota (FR19)
- [x] P2-15 GitHub webhook ingestion with signature verification (§15) (Claude Code CB1, DEC-068) (RES-100)
- [ ] P2-16 OpenTelemetry trace correlation (§4.2, §6)
- [x] P2-17 Python and Node SDK middleware (§21) (Codex, merged RES-070) (C38, RES-100)
- [ ] P2-18 Remaining benchmark scenarios from §23.1 (config, gateway timeout, rounding, idempotency, migration, race)
- [x] P2-19 Evaluation metrics dashboard (§23.2)
- [ ] P2-20 Rootless Docker (§10.4, §20.1)
- [x] P2-21 Organizations, memberships, RBAC (§8, §18.2) (Kiro, DEC-068) (RES-100)
- [ ] P2-22 MinIO / S3 artifact storage (§8.5)
- [x] P2-23 Multi-worker queue with fairness and per-tenant limits (§14.3) (Kiro, DEC-068) (RES-101)
- [ ] P2-24 Remaining Kiro specs beyond the 4 core (§21, §22)
- [ ] P2-25 Generated code tests from the Prosecutor (§28.4)
- [ ] P2-26 Holdouts generated from the business contract (§33.5)
- [ ] P2-27 Mutation benchmark (§33.19, §33.23)
- [x] P2-28 Hash-linked evidence ledger with external anchor (§33.17)
- [ ] P2-29 CONFIG_CHANGE, ROLLBACK, dependency-response variation experiments (§33.16)
- [ ] P2-30 Consistent read-snapshot capture; session, cache, retry history (§33.11)
- [ ] P2-31 General multi-step scenarios with timing (§33.11)
- [ ] P2-32 Restart per case for in-memory-state services (§33.6)
- [ ] P2-33 Remaining J/T/S tests tagged [P2] (§33.19)

## P3 — Production expansion (§29.3, after the hackathon)

- [ ] P3-01 Database point-in-time recovery, full snapshots, event sourcing (FR20)
- [ ] P3-02 Distributed and multi-service replay (FR21)
- [ ] P3-03 Kubernetes deployment (§20.2)
- [ ] P3-04 Pre-deployment replay gate in CI (§24.4, FR24)
- [ ] P3-05 microVM / VM sandbox isolation for untrusted tenants (§10.4)
- [ ] P3-06 Telemetry gateway, event stream, telemetry store (§20.2)
- [ ] P3-07 Temporal or message broker for workflows (§14.3)
- [ ] P3-08 Multi-tenant RBAC, GitHub App, retention, full audit (§18.2)
- [ ] P3-09 C++ SDK for native services (§21)
- [ ] P3-10 VS Code extension (FR36)
- [ ] P3-11 Incident knowledge graph (FR37)
- [ ] P3-12 Capacity planning at scale (§20.3)
- [ ] P3-13 Config, rollback and mitigation experiments as one abstraction (§26)
