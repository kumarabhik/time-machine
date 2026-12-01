# Kiroween 2026 submission (draft)

> **Draft, 2026-12-01.** Items marked **[USER]** need the project owner before submission: the video link, the hosted demo and its guest credentials, making the repository public, and the final check of the official rules. Nothing below claims a result that is not in [EVALUATION.md](EVALUATION.md) or SYSTEMS.md, or a Kiro use that is not a dated entry in [KIRO_LOG.md](KIRO_LOG.md).

- **Project:** Time Machine — Patch Court
- **Category:** Frankenstein (four languages, one job each: Go, Python, TypeScript, C++17)
- **Repository:** <https://github.com/kumarabhik/time-machine> **[USER: make public]**
- **Video (under 3 minutes):** **[USER: link]**
- **Hosted demo:** **[USER: URL and guest token, once the VM is up (OD-03, L02)]**. Without it, the keyless local demo in the README runs in about 5.5 minutes.

---

## The pitch

AI coding agents now write fixes that pass the tests and are still wrong. Time Machine puts every fix on trial. It rewinds to the commit that failed in production, reproduces the real incident in a sandbox, lets an AI Defense write a fix and an AI Prosecutor try to break it, and then a **deterministic Go Judge, not an AI,** rules PROVEN or GUILTY from trusted observations against a human-written business contract the AI cannot edit.

In the demo, a refund endpoint crashes on a duplicate refund. The model's first fix stops the crash but returns the wrong error (422 instead of the contract's 409); the service's protected tests still pass. The Judge rules it **GUILTY**. With that feedback the second fix is **PROVEN** against 5 protected, 7 adversarial and 6 sealed holdout cases, each run 3 times on a fresh database. This happened on Groq `openai/gpt-oss-120b` in SYSTEMS.md RES-095 (6 min 20 s), with the Defense and the Prosecutor live and the Detective replayed from the earlier live run RES-085. The keyless demo replays the recorded answers of both runs: the Detective's from RES-085, the Defense's and the Prosecutor's from RES-095.

## What it does

- **Rewind:** maps a production error to its deployed commit, builds that commit in a trusted build container with vendored dependencies, and freezes everything in an immutable, hashed Replay Manifest.
- **Reproduce:** replays the captured request against a fresh clone of a fixture database, with strict mocks for outside services, inside a sandbox with no network, resource limits, a read-only filesystem and a C++ PID 1 supervisor. A strict failure signature (outcome class, frames, location) must MATCH, or the result is AMBIGUOUS and nothing is claimed.
- **Investigate:** an AI Detective ranks hypotheses that cite evidence IDs; each one is tested by a causal experiment in the sandbox. The previous commit is replayed as a counterfactual.
- **Repair and attack:** an AI Defense returns search/replace edits inside an allowlist (protected tests, contracts, build files and holdouts cannot be touched). An AI Prosecutor writes declarative HTTP cases that are validated against the contract and frozen.
- **Judge:** a deterministic Go Judge runs every case 3 times on fresh clones and checks status codes, error codes, database row effects, outbound calls and invariants. Every check is PASS, FAIL, MISSING or ERROR, and MISSING or ERROR never counts as success. The verdict comes with an evidence ledger, a certificate (JSON and PDF) and an exportable Go regression test.
- **Courtroom UI:** docket, timeline scrubber, live trial, split timeline, three-timeline counterfactual, verdict and certificate, with every agent message labelled REPLAY, RECORDED or LIVE.

## Measured results

From [EVALUATION.md](EVALUATION.md), reproduced by `bash scripts/eval/run_eval.sh` with no LLM call. Rates are k of n with exact 95% intervals; Judge and live results are kept apart.

- **Judge on 41 hand-written golden cases:** catch rate 22 of 23 bad patches (95% CI 78.1% to 99.9%); false validation 0 of 23 (0% to 14.8%); false conviction 0 of 4 good patches (0% to 60.2%).
- **System, live:** 7 user-approved runs on Groq `openai/gpt-oss-120b`, 12 patch attempts, under setups that changed between runs. Reported case by case, not as a rate.
- **Reproduction (replay mode):** 12 of 12 baselines in the counted 3-run demo pass; 81 of 83 across every stored investigation.
- **Timing (replay mode, one laptop):** median 110.4 s per verified trial attempt (n = 14); median 348.8 s per whole trial (n = 7).

Limits: synthetic data and one demo service; APPROXIMATE replay fidelity; small samples; the Groq free tier (8,000 tokens per minute); x86-64 only (ARM untested).

---

## How it was built

Built from 2026-11-25 to 2026-12-04 by one person directing three AI coding agents, each owning separate paths of the repository (SYSTEMS.md DEC-024, DEC-029, DEC-050, DEC-066; [WORK_SPLIT.md](WORK_SPLIT.md)):

- **Kiro** (Kiro CLI and the Kiro IDE agent): the Judge, the patch applier, the trial loop and their spec; from 2026-11-27 also the platform, the tracking files, reviews and merges, and the live runs.
- **Claude Code:** the platform up to 2026-11-27 (ingestion, replay engine, sandbox, observers, worker, API, contracts), and on 2026-12-01 the measured evaluation, this README and this draft.
- **Codex:** the Python agent service, the courtroom UI, the MCP server and the Python and Node SDKs.

The rules every agent followed are in [AGENTS.md](../AGENTS.md): the design document is the source of truth, contracts first, tests before Judge code, fail closed, and no result claimed before it is measured. Every result, error and decision is logged in SYSTEMS.md (`RES-`, `ERR-`, `DEC-` entries).

## How Kiro was used

Only what [KIRO_LOG.md](KIRO_LOG.md) records with a date. Where the log says something was **not** done, this section says so too.

**Specs (spec-driven development).**

- **2026-11-26:** the Kiro agent wrote the `patch-court-trial` spec (`.kiro/specs/patch-court-trial/`: requirements with 14 EARS fail-closed criteria and a traceability table of the golden suite, design, tasks). It used its file-write tools in the IDE chat; **the `/spec new` command and the spec UI were not used** (the agent cannot run slash commands). The other three core specs (replay-manifest, sandbox-and-warden, courtroom-ui) **have not been generated in Kiro** (ROADMAP F03, open).
- **2026-11-26 to 2026-11-28:** Kiro worked through the spec's tasks, writing the spec text first and the failing tests before the code: task 1, 61 golden tests failing against a stub; task 2, the Judge, until they passed without a test changed; task 2b, coverage tests; task 3, the patch applier; task 4, case validation and adequacy; task 7, the trial loop; task 5.5, the per-run rows. On most tasks it then ran mutation checks of its own code. 27 commits carry a `Kiro-Spec: patch-court-trial/<task>` trailer. The log also records the three times a spec edit came after the code, and one trailer typo.
- **Outcome noted in the log:** writing the spec against the real code surfaced ten requests to Claude Code (RQ-1 to RQ-10), including that no candidate could reach PROVEN without mock fixtures in the manifest (RQ-2).

**Hooks.**

- The three hook files in `.kiro/hooks/` were **written by Claude Code outside Kiro** on 2026-11-25.
- **2026-11-26:** the `protected-guard` hook blocked a Kiro write: a Go comment that only named a protected folder (K-ERR-001). No protected file was written.
- **2026-11-28:** after an automatic context compaction, a workspace hook told Kiro to re-read the project Markdown before writing code; it did, then built J10 test first.
- **2026-11-28 and 2026-11-30:** the SessionStart hook told Kiro to follow AGENTS.md Rule 0 (read every Markdown file) before anything else.
- **Disclosed (DEC-059, 2026-11-28):** the guard hook blocked a user-approved edit to a protected service registration. The edit was then applied with a shell script, which the hook's write matcher does not cover. The content is exactly what the user approved, and the rule since then is to ask the user instead of going around the hook.

**Steering.** The six files in `.kiro/steering/` were **written by Claude Code outside Kiro** on 2026-11-25. KIRO_LOG records them being loaded as Kiro's rules in session 11 (2026-11-30 to 2026-12-01).

**Sub-agents.** **2026-11-28:** Kiro sent a read-only context-gatherer sub-agent to map every [v1] row of the design's test tables to the test that covers it; Kiro spot-checked the result, which became `docs/EDGE_CASE_AUDIT.md` (27 gaps found, 7 marked as risks).

**Agent sessions (Kiro CLI, model claude-opus-5.5).** From 2026-11-27 Kiro owned the main checkout. Logged work: the S09 timing measurement (n = 20), reviews and merges of Codex's branch with every check run on the merged tree, the live runs 5 to 7 with the user's approval, the G3 gate (the demo 3 times in a row), the fresh-install replay check and the last v1 test rows.

**MCP: not claimed.** `.kiro/settings/mcp.json` configures the Context7 server, but no KIRO_LOG entry records Kiro calling an MCP tool. The project's own MCP server (`mcp/`) is built and tested but is not yet registered or used from Kiro (ROADMAP P2-02).

---

## Pre-existing components (disclosure)

All of Time Machine's own code was written during the build period; the repository history starts with commit `a82dc49` on 2026-11-26, which imports the work done since 2026-11-25. It builds on these third-party components, used unmodified under their own licenses:

| Where | Components |
|---|---|
| Go (backend, SDK) | `jackc/pgx` (PostgreSQL driver), `getkin/kin-openapi`, `oapi-codegen/runtime` and `nethttp-middleware`, `santhosh-tekuri/jsonschema`, `gopkg.in/yaml.v3`, and their dependencies |
| Go (demo service, vendored in its Git history) | `jackc/pgx` and its dependencies, `golang.org/x/sync`, `golang.org/x/text` |
| Python (agent service) | FastAPI, Uvicorn, Pydantic, httpx, PyYAML |
| TypeScript (UI, MCP) | React, React Router, `openapi-fetch`, Vite, Tailwind CSS, Vitest, Testing Library, ESLint, TypeScript; `@modelcontextprotocol/server`, Zod |
| C++ (warden) | GoogleTest |
| Runtime | PostgreSQL 16 (Alpine image), BusyBox (sandbox base image), Docker |
| Model | `openai/gpt-oss-120b`, served by Groq (live mode only) |

The demo payment service, its faulty Git history, the fixtures, the business contracts, the protected tests and the holdouts were written for this project. All data is synthetic.

---

## Checklist before submitting **[USER]**

- [ ] Video under 3 minutes; recorded or sped-up parts labelled (L05)
- [ ] Repository public; this draft's links checked
- [ ] Hosted demo and guest credentials, or remove that line (L02, OD-03)
- [ ] The four core specs generated with `/spec new` in Kiro (F03), or keep the disclosure above
- [ ] Re-read the official rules; final submission by Dec 4 evening IST
- [ ] Blog and social post with `#KiroweenHackathon26` (L07)
