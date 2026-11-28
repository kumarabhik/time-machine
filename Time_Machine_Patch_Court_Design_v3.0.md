# Time Machine — System Design & Technical Architecture (Patch Court Edition)

**Version:** 3.2 · Adversarially reviewed three times (v3.1: judge-panel review, see §34); v3.2 checks the design's numbers against measurements (§35); complete design with phased scope  
**Hackathon:** Kiroween 2026 · Frankenstein  
**Tagline:** Rewind. Reproduce. Repair. Prove it.  
**Submission deadline:** December 5, 2026, 3:30 AM IST (per supplied hackathon rules)

> Time Machine is a historical execution and counterfactual debugging platform that combines Git history, production telemetry, historical runtime context and AI agents to reproduce software failures, identify likely root causes, validate candidate repairs in isolated environments and turn incidents into permanent regression tests.

This document is an editable architecture proposal, not an implementation or a security audit. Example data, benchmark targets, and UI values are illustrative. Mermaid diagrams can be rendered in GitHub and other Markdown viewers with Mermaid support. The MVP assumes a controlled, instrumented HTTP application and synthetic or sanitized data; general-purpose distributed replay is a future capability.

### How to read version 2.0

Nothing from version 1.0 was removed. Every capability now carries a phase tag:

| Tag | Meaning | When |
|---|---|---|
| **[v1]** | Core product, built and demoed for the submission | Nov 25 – Dec 4, 2026 |
| **[P2]** | Bonus features, built after v1 runs end to end; the best may land before submission | Dec 2026 onward |
| **[P3]** | Production expansion | 2027 |

New in 2.0: the **Patch Court** trial (Detective, Defense and Prosecutor agents plus a deterministic Judge), the courtroom UI, and a four-language architecture (Go, Python, Node/TypeScript, C++). See sections 28–31. The full phase map is in [section 29](#29-complete-phase-map).

New in 2.1: an external design review was applied. Each fix is edited into its home section; the changelog, rules and test matrix are in [section 32](#32-review-hardening-v21).

New in 3.0: a second adversarial review was applied. The verdict now rests on an independent business contract, trusted observers outside the sandbox, fail-closed checks, sealed holdouts and a previous-commit counterfactual. Where a v2.1 rule was wrong it is marked superseded. Full rules, changelog and 85 adversarial tests are in [section 33](#33-v30-hardening).

New in 3.1: a judge-panel review (`docs/reviews/2026-11-25-judge-panel-review.md`) checked the design **against what is actually built** and against the published Kiroween judging criteria.
- **Pitch and scope:** the product is reframed around *trust in fixes*, with one primary persona and plain-English verdicts.
- **Reliability:** 14 findings are fixed or scheduled: build-flag-independent signatures, at-least-once telemetry, stuck-job recovery, deterministic replay on a fresh install, honest provenance for recorded agent output, a clone pool, an API without Docker access, and agent-call deadlines.
- **Kiro:** remaining modules are built through Kiro specs, so the "Implementation" criterion is met with real evidence.

New in 3.2: every number the verdict or the pitch depends on was checked against measurements ([section 35](#35-v32-measured-numbers-hardening)). The trial's time budget is fixed by reusing a sandbox per repeat and swapping only the database. The certificate states what 3 repeats can detect. Results are reported as k of n with exact intervals. The agent budget counts provider requests. Replay keys hash numbers exactly. The case cap keeps both contract branches.

Full rules and changelog are in [section 34](#34-v31-judge-panel-hardening).

## Table of contents

1. [Product vision and problem statement](#1-product-vision-and-problem-statement)
2. [What time travel actually means](#2-what-time-travel-actually-means)
3. [Requirements and scope](#3-requirements-and-scope)
4. [High-level architecture](#4-high-level-architecture)
5. [End-to-end workflows](#5-end-to-end-workflows)
6. [Production data ingestion](#6-production-data-ingestion)
7. [Timeline and incident detection](#7-timeline-and-incident-detection)
8. [Database design](#8-database-design)
9. [Historical state reconstruction](#9-historical-state-reconstruction)
10. [Sandbox execution engine](#10-sandbox-execution-engine)
11. [Database time travel and request replay](#11-database-time-travel-and-request-replay)
12. [AI multi-agent architecture and MCP](#12-ai-multi-agent-architecture-and-mcp)
13. [Patch generation and verification](#13-patch-generation-and-verification)
14. [Investigation orchestration and jobs](#14-investigation-orchestration-and-jobs)
15. [API design](#15-api-design)
16. [Low-level design](#16-low-level-design)
17. [Frontend and user experience](#17-frontend-and-user-experience)
18. [Security architecture](#18-security-architecture)
19. [Failure handling and edge cases](#19-failure-handling-and-edge-cases)
20. [Scalability and deployment](#20-scalability-and-deployment)
21. [Repository structure](#21-repository-structure)
22. [Kiro development strategy](#22-kiro-development-strategy)
23. [Testing and evaluation](#23-testing-and-evaluation)
24. [Advanced innovations](#24-advanced-innovations)
25. [Implementation roadmap](#25-implementation-roadmap)
26. [Architectural decisions to challenge](#26-architectural-decisions-to-challenge)
27. [Consolidated architecture and acceptance criteria](#27-consolidated-architecture-and-acceptance-criteria)
28. [Patch Court: the adversarial trial](#28-patch-court-the-adversarial-trial)
29. [Complete phase map](#29-complete-phase-map)
30. [Four-language architecture](#30-four-language-architecture)
31. [Kiro usage and submission plan (v2)](#31-kiro-usage-and-submission-plan-v2)
32. [Review hardening (v2.1)](#32-review-hardening-v21)
33. [v3.0 hardening](#33-v30-hardening)
34. [v3.1 judge-panel hardening](#34-v31-judge-panel-hardening)
35. [v3.2 measured-numbers hardening](#35-v32-measured-numbers-hardening)

---

## 1. Product vision and problem statement

### 1.1 Original concept

> I'm building Time Machine which is going to be a tool that takes the git history, the production logs and AI agents and uses them to re create a past system failure, work out what the root cause was and then test out a fix in a sandbox before you actually deploy it.

### 1.2 Formal problem statement

Software engineering teams lack a unified, reliable mechanism to reconstruct the historical execution environment of an application at the time of a production failure, reproduce the failure in isolation, identify its root cause and validate potential fixes before deployment.

Git history, logs, deployment metadata, runtime configurations, database state and external dependency behavior are fragmented across systems. Manually correlating them increases incident resolution time and makes failures difficult to reproduce. A plausible AI explanation or a proposed fix is not sufficient evidence that the incident has been resolved.

Time Machine should combine historical source code, recorded telemetry, runtime context and AI reasoning to reconstruct a bounded historical execution environment, investigate candidate causes and experimentally validate repairs without modifying production. It should provide an evidence-backed report and reusable replay artifacts.

### 1.3 Frankenstein category fit

The official category asks participants to stitch together seemingly incompatible technologies into an unexpectedly powerful application. Time Machine combines version control, observability, deterministic replay, sandbox execution and AI agents. Its differentiator is executable evidence rather than AI-generated explanations alone.

```mermaid
flowchart TD
    G[Git history and code versions] --> TM[Time Machine]
    O[Observability: logs and traces] --> TM
    R[Execution replay and snapshots] --> TM
    A[AI reasoning and code repair] --> TM
    TM --> E[Evidence-backed incident investigation]
    E --> V[Validated candidate repair]
    V --> T[Permanent regression test]
```

### 1.4 Target users and jobs to be done

| User | Use case |
|---|---|
| Backend developer | Debug API failures and business logic errors |
| SRE / DevOps engineer | Investigate production and deployment incidents |
| QA engineer | Convert production incidents into regression tests |
| Engineering team | Reduce incident resolution time and share findings |
| Startup | Investigate failures without a dedicated SRE team |

The system answers: What happened? When? What was running? Can we reproduce it? Why did it happen? Can we fix it safely?

**v3.1: one primary persona.** The reviewer who must approve a fix (often AI-written) on a stateful, money-moving service. The other rows are secondary (§34.2).

---

## 2. What time travel actually means

Git history alone cannot recreate an arbitrary historical runtime state. A successful replay depends on capturing or reconstructing the relevant state, inputs and environment.

| System component | Historical recovery mechanism |
|---|---|
| Source code | Full Git commit SHA; retained source artifact |
| Dependencies | Lockfiles and immutable container image digest |
| Runtime | Versioned image, architecture, runtime and build settings |
| Configuration | Versioned configuration snapshots; sandbox-only secrets |
| API requests | Recorded, sanitized inputs |
| Database | Pre-request state, fixtures, snapshots or point-in-time recovery |
| External services | Recorded response fixtures or controlled mocks |
| Application time | Injected or controlled clock |
| Random values | Recorded values or deterministic seeds |
| Message queues | Recorded events and order |
| Network | Captured responses and simulated conditions |

### 2.1 Central abstraction: Replay Manifest

An immutable, versioned description of the available historical execution context, provenance, missing inputs, expected failure and execution policy. Each experiment references its manifest and records exactly what was changed.

```mermaid
flowchart LR
    G[Commit SHA] --> M[Replay Manifest]
    I[Runtime image digest] --> M
    D[Pre-request data state] --> M
    Q[Captured request] --> M
    C[Config version] --> M
    X[Clock and dependency fixtures] --> M
    M --> V[Validate artifacts and fidelity]
    V --> S[Reconstructable sandbox]
```

### 2.2 Replay fidelity

| Level | Meaning | Claim allowed |
|---|---|---|
| High fidelity | Relevant captured code, runtime, pre-state and dependency responses are available | Failure reproduced under captured conditions, if matching checks pass |
| Approximate | Some inputs are inferred or synthetic | Failure reproduced in an approximate environment, with assumptions disclosed |
| Forensic only | Required execution context is unavailable | Suspected or supported causes; no replay-validation claim |

High fidelity is not a guarantee of exact execution equivalence. Concurrency, nondeterminism, hardware and unrecorded external state can still affect the outcome.

---

## 3. Requirements and scope

### 3.1 Functional requirements

| ID | Requirement | Priority |
|---|---|---|
| FR01 | Connect an authorized GitHub repository | P0 |
| FR02 | Retrieve Git commits and diffs | P0 |
| FR03 | Ingest sanitized production logs and captured inputs | P0 |
| FR04 | Map actual deployments to source and runtime versions | P0 |
| FR05 | Display a unified event timeline | P0 |
| FR06 | Detect and group failures | P0 |
| FR07 | Select a historical incident | P0 |
| FR08 | Construct a versioned Replay Manifest | P0 |
| FR09 | Create a bounded isolated execution environment | P0 |
| FR10 | Replay captured failed requests | P0 |
| FR11 | Investigate evidence using AI | P0 |
| FR12 | Generate a candidate patch | P0 |
| FR13 | Apply changes exclusively in a sandbox | P0 |
| FR14 | Compare replay outcomes and run regression tests | P0 |
| FR15 | Produce an evidence-backed report | P0 |
| FR16 | Create a human-approved GitHub PR | P1 |
| FR17 | Dependency graph / trace explorer | P1 |
| FR18 | Multiple repositories and runtime adapters | P1 |
| FR19 | Automatic incident monitoring and investigation | P1 |
| FR20 | Database point-in-time recovery | P2 |
| FR21 | Distributed replay and Kubernetes support | P2 |
| FR22 | Git bisect and branching timelines | P1 |
| FR23 | Incident-to-regression-test compiler | P1 |
| FR24 | Pre-deployment replay gate | P2 |
| FR25 | Detective agent: evidence-linked hypotheses | P0 |
| FR26 | Defense agent: minimal patch, max 3 attempts | P0 |
| FR27 | Prosecutor agent: adversarial tests, validated before use | P0 |
| FR28 | Deterministic Judge issuing PROVEN / GUILTY / UNPROVEN / UNRESOLVED | P0 |
| FR29 | Courtroom UI: docket, live trial, split timeline, verdict | P0 |
| FR30 | C++ warden: PID 1 supervisor (timeout, signal forwarding, zombie reaping) and resource metering; Docker/cgroups enforce limits | P0 |
| FR31 | Human jury: comment on and override checks with audit | P1 |
| FR32 | Flaky-failure repeated trials with reproduction rate | P1 |
| FR33 | Mutation testing of Prosecutor tests | P1 |
| FR34 | Runtime adapters and demo services in Python, Node and C++ | P1 |
| FR35 | Regression test export in pytest, Jest and GoogleTest formats | P1 |
| FR38 | Go SDK recover middleware so panics return HTTP 500 and emit a failure event | P0 |
| FR39 | `LLM_MODE=live\|replay` with recorded agent outputs and visible REPLAY labels | P0 |
| FR40 | Judge golden suite and warden chaos suite | P0 |
| FR41 | Independent business contract per route, hashed into the manifest | P0 |
| FR42 | Fail-closed Judge with PASS / FAIL / MISSING / ERROR check states | P0 |
| FR43 | Strict replay signature and outcome classes, separate from grouping fingerprint | P0 |
| FR44 | Trusted observation plane: HTTP runner, DB row inspector, mock recorder, host monitor | P0 |
| FR45 | Fresh DB clone per test case and repeat; test adequacy minimums | P0 |
| FR46 | Sealed holdout cases never shown to Defense | P0 (hand-written) / P1 (generated) |
| FR47 | Previous-commit counterfactual timeline | P0 |
| FR48 | Evidence ledger and patch certificate | P0 (simple) / P1 (hash-linked) |
| FR49 | Global investigation budget with atomic reservations | P0 |
| FR50 | Replay feasibility analyzer and per-input status | P0 |
| FR51 | Sequential multi-request replay scenarios | P0 (refund) / P1 (general) |
| FR52 | Mutation benchmark of Prosecutor value | P1 |
| FR36 | VS Code extension | P2 |
| FR37 | Incident knowledge graph | P2 |

P0 = **[v1]** core; P1 = **[P2]** bonus; P2 = **[P3]** production expansion. v1 targets one instrumented Go HTTP service with four end-to-end cases (section 28.5); Python, Node and C++ services are [P2] runtime adapters.

### 3.2 Non-functional requirements

| Requirement | Proposed target / constraint |
|---|---|
| Security | No production write operations or credentials in guests |
| Isolation | Independent workspace, network and database per run |
| Reproducibility | Equivalent outcomes for deterministic captured inputs |
| Durability | Persist job state, artifacts and stage transitions |
| Scalability | Independent worker concurrency with bounded quotas |
| Explainability | Important conclusions linked to evidence |
| API performance | Common metadata requests under 500 ms, excluding external operations; unmeasured |
| Privacy | Minimize and sanitize data before storage and model processing |
| Cost control | Bounded sandbox duration, CPU, RAM and agent attempts |
| Extensibility | Replaceable source, telemetry, sandbox and LLM adapters |
| Auditability | Record user actions, experiments, results and approvals |

### 3.3 Explicit non-goals for the MVP

- Recovering production information that was never recorded.
- Arbitrary multi-service, distributed execution replay.
- Automatically deploying generated code to production.
- Supporting arbitrary untrusted repositories on a shared Docker host.
- Guaranteeing a patch is correct under all production conditions.
- Full database PITR, instruction-level reverse debugging or exact thread scheduling replay.

---

## 4. High-level architecture

```mermaid
flowchart TD
    U[Developer / SRE] --> UI[React Dashboard]
    UI --> API[Go Control Plane API]

    subgraph Production
        APP[Instrumented Application] --> SDK[Time Machine SDK / OTel]
        APP --> DB[(Application DB)]
    end

    GIT[GitHub Repository] --> ING[Ingestion Service]
    CI[CI/CD Deployment Events] --> ING
    SDK --> ING

    subgraph Control_Plane[Control plane]
        ING --> INC[Incident Detector]
        INC --> TL[Timeline Engine]
        API --> TL
        API --> ORCH[Investigation Orchestrator]
        ORCH --> MAN[Manifest Builder]
        ORCH --> Q[Durable Job Queue]
    end

    subgraph Storage
        PG[(PostgreSQL)]
        OBJ[(Artifact Storage)]
    end
    ING --> PG
    ING --> OBJ
    TL --> PG
    MAN --> PG
    MAN --> OBJ
    ORCH --> PG
    Q --> PG

    subgraph Execution_Plane[Execution plane]
        Q --> W[Sandbox Worker]
        W --> SB[Isolated Sandbox]
        SB --> RP[Replay Engine]
        RP --> VE[Verification Engine]
    end

    subgraph Intelligence_Plane[Intelligence plane]
        ORCH --> AC[Agent Coordinator]
        AC --> IA[Investigation Agent]
        AC --> PA[Patch Agent]
        AC --> RA[Review Agent]
        AC --> LLM[LLM Provider]
    end
    AC --> ORCH
    W --> OBJ
    VE --> PG
    ORCH --> REP[Incident Report]
    REP --> API
```

### 4.1 Separation of planes

- **Control plane:** owns project metadata, authorization, incidents, orchestration, policies and durable state.
- **Execution plane:** performs historical builds, environment restoration, replay, testing and cleanup.
- **Intelligence plane:** retrieves evidence, proposes hypotheses and candidate changes through restricted tools. It cannot bypass deterministic authorization or verification.

### 4.2 Technology stack (proposed)

| Layer | Technology | Rationale |
|---|---|---|
| Frontend | React + TypeScript + Tailwind, built with **Vite** (v3.1: no Next.js; a single-page app behind the API needs no server rendering, §34.6) | Interactive timelines and comparison views |
| Control plane + worker | Go (net/http or Gin) | Concurrency, orchestration, job queue, Docker control, Judge |
| Agent service | Python (FastAPI) | LLM SDKs and structured output for Detective, Defense, Prosecutor |
| MCP server | Node.js / TypeScript (MCP SDK) | IDE tools for Kiro [P2] |
| Sandbox warden | C++17 | In-guest PID 1: timeout, signal forwarding, zombie reaping, metering; Docker/cgroups enforce limits; seccomp [P2] |
| Transactional storage | PostgreSQL | Relational state, constraints, JSONB |
| Artifact storage | S3 or MinIO | Large immutable evidence and build artifacts |
| Job queue | PostgreSQL-backed | Reduce initial infrastructure |
| Sandbox | Docker on dedicated worker | Controlled demo environment |
| Source | Git CLI + GitHub API | Historical revisions and PR integration |
| Telemetry | OpenTelemetry + application instrumentation | Trace correlation and targeted state capture |
| Runtime AI | Bedrock or another tool-calling LLM | Replaceable provider |
| External agent interface | MCP server | IDE-compatible restricted tools |
| Progress | Server-Sent Events (SSE) | Unidirectional progress stream |
| Development | Kiro | Specs, hooks, steering, tests |

Four languages, each with one job and one boundary (see [section 30](#30-four-language-architecture)). Components talk over HTTP+JSON or a CLI contract generated from `contracts/`, so no language calls another's internals. Keep a modular Go monolith plus a dedicated worker rather than premature microservices; the Python agent service and the C++ warden are the only extra processes.

---

## 5. End-to-end workflows

### 5.1 Onboarding and monitoring

```mermaid
flowchart TD
    A[Create project] --> B[Connect repository]
    B --> C[Register application service]
    C --> D[Configure telemetry integration]
    D --> E[Configure deployment webhook]
    E --> F[Register actual deployment version]
    F --> G[Capture logs and approved inputs]
    G --> H[Normalize and sanitize]
    H --> I[Persist metadata and artifacts]
    I --> J{Failure detected?}
    J -->|No| G
    J -->|Yes| K[Fingerprint failure]
    K --> L[Create or update incident]
    L --> M[Display on timeline]
    M --> G
```

### 5.2 Investigation and repair

```mermaid
flowchart TD
    A[Select incident] --> B[Create investigation]
    B --> C[Collect evidence]
    C --> D[Resolve deployment]
    D --> E[Create Replay Manifest]
    E --> F{Context sufficient?}
    F -->|No| G[Request context or approve approximate replay]
    G -->|Cannot proceed| X[Inconclusive / forensic only]
    G -->|Proceed| H[Provision sandbox]
    F -->|Yes| H
    H --> I[Restore historical code and data]
    I --> J[Replay failed request]
    J --> K{Matching failure reproduced?}
    K -->|No| L[Investigate environment differences]
    L --> X
    K -->|Yes| M[AI root cause investigation]
    M --> N[Generate candidate patch]
    N --> O[Create fresh patched environment]
    O --> P[Replay original request]
    P --> Q[Regression and business assertions]
    Q --> R{Checks pass?}
    R -->|No| S{Retry budget available?}
    S -->|Yes| N
    S -->|No| T[Unresolved incident report]
    R -->|Yes| U[Replay-validated repair report]
    U --> V[Human review]
    V --> W[Optional GitHub PR]
```

A patch cannot be labeled replay-validated unless the original matching failure was reproduced and the independent verification policy passed. A forensic recommendation remains useful but has a weaker claim.

---

## 6. Production data ingestion

### 6.1 Data sources and contracts

| Source | Captured data |
|---|---|
| GitHub | Commits, files, diffs, branches |
| CI/CD | Deployment ID, timestamp, commit SHA, image digest |
| SDK | Requests, response summaries, exceptions, approved pre-state |
| OpenTelemetry | Trace IDs, span IDs, service relationships |
| Registry | Runtime image digest |
| Database | Approved snapshots / fixture references |
| Configuration | Safe values and version references |
| External dependencies | Recorded or mocked responses |

```mermaid
flowchart LR
    A[Production app] --> S[SDK / Collector]
    S --> B[Bounded local buffer]
    B --> I[Authenticated ingestion API]
    I --> V[Validate and redact]
    V --> D[Deduplicate]
    D --> P[(Event metadata)]
    D --> O[(Captured artifacts)]
    P --> F[Incident detection]
    F --> UI[Dashboard]
```

The SDK should collect asynchronously using bounded buffers; under backpressure it should drop or sample according to policy rather than block production requests. Track dropped events. Redact at the producer where possible, then again at ingestion. No raw authentication headers, payment card data or unrestricted request bodies.

### 6.2 Deployment event example

```json
{
  "event_id": "evt_deploy_001",
  "event_type": "deployment",
  "service": "payment-service",
  "deployment_id": "deploy_102",
  "commit_sha": "b7f293c",
  "image_digest": "sha256:example",
  "environment": "production",
  "timestamp": "2026-11-24T11:30:00Z",
  "config_version": "config_v3",
  "schema_version": 1
}
```

Use actual full commit hashes and image digests in implementation. Every request should identify the deployment actually serving it; timestamp-based inference is insufficient during rolling deployments.

### 6.3 Failure event example

```json
{
  "event_id": "evt_failure_001",
  "event_type": "http_request_failed",
  "service": "payment-service",
  "deployment_id": "deploy_102",
  "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
  "timestamp": "2026-11-24T11:32:04Z",
  "request": {
    "method": "POST",
    "path": "/api/payments",
    "body": {"amount": 1000, "installments": 0}
  },
  "response": {"status": 500},
  "error": {
    "type": "DivisionByZero",
    "message": "integer divide by zero",
    "file": "payment.go",
    "line": 42
  },
  "fixture_ref": "fixtures/payment-pre-state-v1.json"
}
```

The example is synthetic. Store payloads as authorized artifacts, not unrestricted inline production bodies. Use stable producer-scoped event IDs, validate size and schema, and preserve both occurrence and ingestion timestamps.

---

## 7. Timeline and incident detection

### 7.1 Unified timeline

```mermaid
flowchart LR
    A[10:00 Stable commit A] --> B[11:15 Commit B]
    B --> C[11:30 Deploy B]
    C --> D[11:32 First payment failure]
    D --> E[Repeated failures grouped]
    E --> F[Developer starts investigation]
    F --> G[Replay and validated repair]
    classDef fail fill:#fee2e2,stroke:#dc2626,color:#991b1b
    classDef good fill:#dcfce7,stroke:#16a34a,color:#166534
    class D,E fail
    class A,G good
```

Correlate commits, deployments, config changes, spans and failure events. A failure after a deployment is an investigative lead, not proof of causation.

### 7.2 Fingerprinting

```text
fingerprint = SHA256(canonical_encode(
    project_id, service_id, environment,
    error_type, normalized_stack_functions, route_template
))
```

Exclude request IDs, customer IDs, timestamps, file paths and line numbers; use canonical encoding to avoid ambiguous concatenation. Deployment is not part of the hash (v2.1), so one bug stays one incident across deploys; store `first_seen_deployment_id` and `last_seen_deployment_id` on the incident. Fingerprinting is implemented in Go only. In v3.0 this is a **grouping** fingerprint: it signals similarity, not identity. Replay uses the strict signature in [section 33.4](#33-v30-hardening), and each investigation pins one occurrence.

```mermaid
flowchart TD
    A[Failure event] --> D{Already ingested?}
    D -->|Yes| Z[Return existing acknowledgement]
    D -->|No| B[Normalize and fingerprint]
    B --> C{Matching active incident?}
    C -->|Yes| E[Increment count and update last seen]
    C -->|No| F[Create incident]
    E --> G[Attach evidence]
    F --> G
    G --> H[Commit transaction]
```

Deduplication, incident membership and counters must update atomically. Use minimum and maximum occurrence times for out-of-order events. Detect HTTP 5xx, uncaught exceptions and explicit business assertion failures; HTTP 200 does not imply correctness.

---
## 8. Database design

### 8.1 Entity relationship diagram

```mermaid
erDiagram
    USERS ||--o{ MEMBERSHIPS : has
    ORGANIZATIONS ||--o{ MEMBERSHIPS : contains
    ORGANIZATIONS ||--o{ PROJECTS : owns
    PROJECTS ||--o{ REPOSITORIES : connects
    PROJECTS ||--o{ SERVICES : contains
    REPOSITORIES ||--o{ SERVICES : supplies
    REPOSITORIES ||--o{ COMMITS : tracks
    SERVICES ||--o{ DEPLOYMENTS : runs
    COMMITS ||--o{ DEPLOYMENTS : identifies
    DEPLOYMENTS ||--o{ EVENTS : produces
    SERVICES ||--o{ INCIDENTS : experiences
    INCIDENTS ||--o{ INCIDENT_EVENTS : contains
    EVENTS ||--o{ INCIDENT_EVENTS : linked_to
    PROJECTS ||--o{ ARTIFACTS : owns
    INCIDENTS ||--o{ INVESTIGATIONS : investigated_by
    INVESTIGATIONS ||--o{ REPLAY_MANIFESTS : prepares
    REPLAY_MANIFESTS ||--o{ SANDBOX_RUNS : reconstructs
    INVESTIGATIONS ||--o{ HYPOTHESES : generates
    INVESTIGATIONS ||--o{ PATCHES : proposes
    INVESTIGATIONS ||--o{ JOBS : schedules
    INVESTIGATIONS ||--o{ INVESTIGATION_EVENTS : emits
    PATCHES o|--o{ SANDBOX_RUNS : applied_to
    SANDBOX_RUNS ||--o{ REPLAY_RESULTS : produces
    SANDBOX_RUNS ||--o{ TEST_RESULTS : produces
    INVESTIGATIONS ||--o| REPORTS : concludes
```

### 8.2 Data dictionary

| Table | Main columns | Purpose |
|---|---|---|
| `users` | id, email, name, created_at | User identities |
| `organizations` | id, name, created_at | Tenant boundary |
| `memberships` | organization_id, user_id, role | RBAC |
| `projects` | id, organization_id, name, settings | Project scope |
| `repositories` | id, project_id, provider, remote_url, default_branch | Authorized Git source |
| `services` | id, project_id, repository_id, name, runtime, build_config | Runtime adapter configuration |
| `commits` | id, repository_id, sha, author, message, committed_at | Historical code versions |
| `deployments` | id, service_id, commit_id, image_digest, config_ref, deployed_at, environment | Runtime version mapping |
| `events` | id, project_id, service_id, deployment_id, source_event_id, event_type, trace_id, occurred_at, ingested_at, payload_ref, metadata | Normalized telemetry |
| `artifacts` | id, project_id, storage_key, content_hash, media_type, size_bytes, expires_at | Blob metadata and retention |
| `incidents` | id, project_id, service_id, fingerprint, severity, status, first_seen, last_seen, occurrence_count | Failure group |
| `incident_events` | incident_id, event_id | Evidence links |
| `investigations` | id, incident_id, requested_by, status, version, started_at, completed_at, failure_reason | Investigation lifecycle |
| `replay_manifests` | id, investigation_id, manifest_version, content, content_hash, fidelity | Immutable execution context |
| `sandbox_runs` | id, manifest_id, patch_id, run_type, status, worker_id, started_at, expires_at | Baseline, patch or experiment |
| `replay_results` | id, sandbox_run_id, expected_outcome, actual_outcome, failure_fingerprint, reproduced | Replay observation |
| `hypotheses` | id, investigation_id, description, status, evidence_refs | Evidence-based hypotheses |
| `patches` | id, investigation_id, base_commit, diff_ref, attempt_number, status | Candidate source changes |
| `test_results` | id, sandbox_run_id, test_name, status, duration_ms, output_ref | Independent test evidence |
| `reports` | id, investigation_id, root_cause, reproduction_status, validation_status, report_ref | Final report |
| `jobs` | id, investigation_id, job_type, status, worker_id, attempts, max_attempts, lease_until, next_run_at, idempotency_key, fencing_token | Durable work scheduling |
| `investigation_events` | id, investigation_id, sequence, event_type, payload, created_at | Resumable progress stream |
| `audit_events` | id, organization_id, actor_id, action, resource_id, occurred_at, metadata | Security audit trail |

### 8.3 Representative PostgreSQL schema

These are illustrative migration excerpts, not a complete runnable schema. The referenced identity/project tables must be created first. In the complete implementation enforce tenant-consistent foreign keys (e.g., composite project/service keys) and validate allowed state values.

```sql
CREATE TABLE deployments (
    id UUID PRIMARY KEY,
    service_id UUID NOT NULL REFERENCES services(id),
    commit_id UUID NOT NULL REFERENCES commits(id),
    image_digest TEXT,
    config_ref TEXT,
    environment VARCHAR(30) NOT NULL,
    deployed_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE incidents (
    id UUID PRIMARY KEY,
    project_id UUID NOT NULL REFERENCES projects(id),
    service_id UUID NOT NULL REFERENCES services(id),
    fingerprint TEXT NOT NULL,
    severity VARCHAR(20) NOT NULL,
    status VARCHAR(30) NOT NULL DEFAULT 'OPEN',
    first_seen TIMESTAMPTZ NOT NULL,
    last_seen TIMESTAMPTZ NOT NULL,
    occurrence_count BIGINT NOT NULL DEFAULT 1 CHECK (occurrence_count >= 1),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (last_seen >= first_seen)
);

CREATE UNIQUE INDEX unique_open_incident
ON incidents(project_id, service_id, fingerprint)
WHERE status IN ('OPEN', 'INVESTIGATING');

CREATE TABLE investigations (
    id UUID PRIMARY KEY,
    incident_id UUID NOT NULL REFERENCES incidents(id),
    requested_by UUID NOT NULL REFERENCES users(id),
    status VARCHAR(40) NOT NULL DEFAULT 'QUEUED',
    version INTEGER NOT NULL DEFAULT 1,
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    failure_reason TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE replay_manifests (
    id UUID PRIMARY KEY,
    investigation_id UUID NOT NULL REFERENCES investigations(id),
    manifest_version INTEGER NOT NULL,
    content JSONB NOT NULL,
    content_hash TEXT NOT NULL,
    fidelity VARCHAR(30) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(investigation_id, manifest_version)
);

CREATE TABLE jobs (
    id UUID PRIMARY KEY,
    investigation_id UUID NOT NULL REFERENCES investigations(id),
    job_type TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'QUEUED',
    worker_id TEXT,
    attempts INTEGER NOT NULL DEFAULT 0,
    max_attempts INTEGER NOT NULL DEFAULT 3,
    fencing_token BIGINT NOT NULL DEFAULT 0,
    lease_until TIMESTAMPTZ,
    next_run_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    idempotency_key TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
```

Replay manifests are immutable; changed plans generate a new version. Canonicalize JSON before computing hashes. Use an artifact table with integrity hashes, authorization and expiration metadata rather than trusting arbitrary URLs in a manifest.

### 8.4 Indexes and transaction boundaries

| Access pattern | Recommended index |
|---|---|
| Project timeline | `events(project_id, occurred_at DESC, id)` |
| Deployment history | `deployments(service_id, deployed_at DESC)` |
| Trace retrieval | `events(project_id, trace_id)` |
| Commit lookup | Unique `(repository_id, sha)` |
| Active incident list | `incidents(project_id, status, last_seen DESC)` |
| Investigation list | `investigations(incident_id, created_at DESC)` |
| Job claim | Partial indexes for queued and running jobs on scheduling/lease fields |
| Event deduplication | Unique `(project_id, source_event_id)` if producer-scoped ID is globally unique within project |
| Incident membership | Unique `(incident_id, event_id)` |
| Progress events | Unique `(investigation_id, sequence)` |

Atomically ingest event metadata, deduplicate, upsert incident and attach evidence. Atomically create investigation and queue job. Atomically persist terminal validation results and state transition. Use optimistic versions and worker fencing for concurrency control. Because PostgreSQL and object storage do not share transactions, upload staged artifacts first, reference only verified artifacts after upload, and garbage-collect orphaned staged objects.

### 8.5 Storage separation

```mermaid
flowchart TD
    API[Backend] --> PG[(PostgreSQL)]
    API --> OBJ[(Object storage)]
    PG --> P1[Project and deployment metadata]
    PG --> P2[Incident and investigation state]
    PG --> P3[Artifact refs and hashes]
    PG --> P4[Verification summaries]
    OBJ --> A1[Large logs and requests]
    OBJ --> A2[Fixtures and snapshots]
    OBJ --> A3[Code patches]
    OBJ --> A4[Build and test output]
```

PostgreSQL is the transactional source of truth. Object storage holds large immutable artifacts. Enforce tenant access, retention, size limits, encryption and content integrity. Consider a specialized telemetry store only after volume justifies it. No vector database or message broker is required initially.

---

## 9. Historical state reconstruction

```mermaid
flowchart TD
    I[Incident ID] --> E[Load associated events]
    E --> D[Identify actual deployment]
    D --> G[Resolve Git commit]
    D --> C[Resolve config version]
    D --> R[Resolve runtime image]
    E --> Q[Retrieve captured request]
    E --> DB[Resolve pre-request data]
    E --> EXT[Resolve dependency fixtures]
    G --> M[Manifest Builder]
    C --> M
    R --> M
    Q --> M
    DB --> M
    EXT --> M
    M --> V[Validate required artifacts]
    V --> F[Determine replay fidelity]
    F --> OUT[Immutable Replay Manifest]
```

### 9.1 Example manifest

```json
{
  "manifest_version": 1,
  "investigation_id": "inv_001",
  "incident_id": "inc_001",
  "target_timestamp": "2026-11-24T11:32:04Z",
  "source": {
    "repository": "payment-service",
    "commit_sha": "b7f293c",
    "deployment_id": "deploy_102"
  },
  "runtime": {
    "language": "go",
    "image_digest": "sha256:example",
    "build_profile": "go-service-v1",
    "port": 8080
  },
  "configuration": {
    "version": "config_v3",
    "secrets_profile": "sandbox-only"
  },
  "database": {
    "engine": "postgresql",
    "restore_mode": "fixture",
    "fixture_ref": "fixtures/payment-pre-state-v1.json"
  },
  "replay": {
    "method": "POST",
    "path": "/api/payments",
    "body": {"amount": 1000, "installments": 0},
    "expected_failure": {"status": 500, "error_type": "DivisionByZero"}
  },
  "external_dependencies": {"payment_gateway": "recorded-mock"},
  "execution_policy": {
    "network": "isolated",
    "timeout_seconds": 300,
    "memory_limit_mb": 512
  },
  "fidelity": "APPROXIMATE",
  "assumptions": ["Synthetic fixture used for historical state"]
}
```

Real manifests should use immutable artifact IDs, actual digests, schema validation, explicit missing fields, test-policy versions, provenance and a canonical content hash. A patched run uses the same manifest plus an explicitly versioned patch or experiment delta.

---

## 10. Sandbox execution engine

### 10.1 Architecture

```mermaid
flowchart TD
    API[Control plane] --> Q[Authorized replay job]
    Q --> W[Dedicated worker]
    W --> FETCH[Fetch and verify artifacts]
    FETCH --> BUILD[Isolated build environment]
    subgraph Guest[Isolated replay environment]
        APP[Historical application]
        DB[(Temporary PostgreSQL)]
        MOCK[Mock services]
        RP[Replay runner]
        TEST[Test runner]
        RP --> APP
        TEST --> APP
        APP --> DB
        APP --> MOCK
    end
    BUILD --> APP
    W --> DB
    W --> MOCK
    RP --> OUT[Replay observations]
    TEST --> OUT
    OUT --> STORE[Artifact storage]
    W --> CLEAN[Destroy sandbox]
```

### 10.2 Lifecycle

```mermaid
stateDiagram-v2
    [*] --> Queued
    Queued --> Provisioning
    Provisioning --> Restoring
    Restoring --> Starting
    Starting --> Ready
    Ready --> Replaying
    Replaying --> CollectingResults
    CollectingResults --> Cleaning
    Provisioning --> Failed
    Restoring --> Failed
    Starting --> Failed
    Replaying --> Failed
    CollectingResults --> Failed
    Failed --> Cleaning
    Cleaning --> Completed: results collected and cleanup done
    Cleaning --> CleanupPending: cleanup failed
    CleanupPending --> Cleaning: reaper retries
    Completed --> [*]
```

The sandbox outcome (reproduced, failed, cancelled, etc.) is stored separately from its resource lifecycle. A successful cleanup does not turn a failed experiment into a successful experiment.

### 10.3 Baseline versus patched run

```mermaid
flowchart TD
    M[Immutable Replay Manifest] --> A[Sandbox A: original version]
    M --> B[Sandbox B: original version plus candidate patch]
    A --> A1[Restore fresh initial fixture]
    B --> B1[Restore same fresh fixture]
    A1 --> A2[Execute original request]
    B1 --> B2[Execute same request]
    A2 --> A3[HTTP 500: original failure]
    B2 --> B3[HTTP 400: expected validation]
    A3 --> V[Independent verification]
    B3 --> V
    V --> R[Compare responses, side effects and tests]
```

Each candidate starts with the same initial state, not the database left behind by the baseline. Only the intended experiment factor should vary. For trustworthy verification, run independent regression assertions from a protected test bundle.

### 10.4 Isolation and resource management

For a controlled demo, Docker on a dedicated worker is acceptable. Untrusted customer code requires a stronger boundary such as dedicated VMs or hardened sandbox runtimes. Docker alone is not a complete security boundary.

- No production network or credentials; deny guest egress by default.
- No privileged containers, host mounts or guest access to the Docker socket.
- Non-root execution, dropped capabilities, read-only filesystem where feasible, CPU/RAM/PID/time quotas.
- Isolate build steps as well as application execution; fetch approved dependencies outside guest runtime.
- Label resources by job, run, tenant and fencing token; clean containers, networks, volumes and workspaces.
- Use a periodic reaper for expired/orphaned resources and retry failed cleanup.
- Limit public demo to allowlisted repositories and fixtures.

---

## 11. Database time travel and request replay

Replaying a failed request requires the state immediately before its execution, not necessarily the state at the time the exception was logged.

```mermaid
flowchart LR
    A[Balance 1000] --> B[Request 1: debit 200]
    B --> C[Balance 800]
    C --> D[Request 2: debit 500]
    D --> E[Failure]
    C -. relevant pre-state .-> R[Replay fixture]
    R --> X[Replay Request 2]
```

| Strategy | Mechanism | MVP? |
|---|---|---|
| Synthetic fixtures | Construct representative sanitized data | Yes |
| Explicit row snapshots | Capture relevant records before mutation | Yes, controlled endpoints |
| Dependency response recording | Mock external or database interactions | Optional |
| Full database snapshot | Restore historical backup | Later |
| Point-in-time recovery | Restore base backup plus archived WAL | Later |
| Event sourcing | Rebuild historical domain state from events | Later |

PostgreSQL PITR requires appropriate base backups and WAL archiving before the incident. It does not independently reproduce external services, application cache or in-flight transactions. Generic HTTP middleware cannot infer all data dependencies; capture requires explicit instrumentation or more sophisticated record/replay infrastructure.

### 11.1 Capture sequence

```mermaid
sequenceDiagram
    participant C as Client
    participant M as SDK Middleware
    participant A as Application
    participant D as Application DB
    participant T as Time Machine
    C->>M: POST /payments
    M->>M: Assign request and trace IDs
    M->>A: Execute request
    A->>D: Read relevant state
    D-->>A: Current account state
    A->>M: Record approved pre-state
    A->>A: Execute payment logic
    A-->>M: Exception / HTTP 500
    M-->>C: HTTP 500
    M-->>T: Async failure event and replay context
    T->>T: Deduplicate and create incident
```

### 11.2 Replay algorithm

```text
replay(manifest, optional_patch):
    validate manifest and artifact hashes
    create isolated workspace
    retrieve historical source
    apply optional patch to original source
    build or retrieve verified application image
    create isolated network
    restore fresh temporary database fixture
    start controlled dependency mocks
    start application and check readiness
    execute recorded request with safe credentials
    capture response, logs and side effects
    evaluate original failure signature / expected assertions
    persist structured results and artifacts
    always attempt cleanup; schedule reaper if required
    return result
```

Orchestration must be deterministic backend logic, not arbitrary shell execution by an LLM. Comparison should include the error fingerprint, stack evidence, response status and relevant business side effects, not merely any HTTP 500.

---

## 12. AI multi-agent architecture and MCP

```mermaid
flowchart TD
    O[Investigation Orchestrator] --> C[Agent Coordinator]
    C --> E[Evidence Agent]
    C --> G[Git Analysis Agent]
    C --> I[Investigation Agent]
    C --> P[Patch Agent]
    C --> R[Review Agent]
    E --> T[Restricted Tool Gateway]
    G --> T
    I --> T
    P --> T
    R --> T
    T --> GIT[Historical code and diffs]
    T --> LOG[Sanitized logs and traces]
    T --> RP[Replay observations]
    T --> FILE[Approved workspace files]
    T --> TEST[Test results]
    C --> O
    O --> V[Deterministic Verification Engine]
```

| Agent | Responsibility |
|---|---|
| Evidence | Retrieve relevant evidence and context |
| Git Analysis | Inspect historical changes and source |
| Investigation | Generate and test candidate causes |
| Patch | Generate minimal candidate source diffs |
| Review | Identify unsafe changes and possible regressions |
| Coordinator | Manage budgets, permissions and task ordering |
| Detective (v2 name for Investigation) | Ranked hypotheses with evidence IDs [v1] |
| Defense (v2 name for Patch) | Minimal candidate diff, max 3 attempts [v1] |
| Prosecutor (new) | Adversarial tests to break the patch, validated before use [v1] |
| Judge | Not an agent: deterministic Go code that issues the verdict [v1] |

These can be roles/prompts on one underlying model, served by the Python agent service. [v1] uses deterministic evidence retrieval and three AI roles: Detective, Defense and Prosecutor. Separate Evidence, Git Analysis and Review agents are [P2].

### 12.1 Evidence-driven reasoning

```mermaid
flowchart TD
    E[Evidence] --> H[Generate hypotheses]
    H --> R[Rank by evidence]
    R --> X[Choose controlled experiment]
    X --> S[Execute authorized sandbox job]
    S --> A[Analyze observations]
    A --> V{Hypothesis supported?}
    V -->|No| D[Reject or revise]
    D --> R
    V -->|Yes| P[Generate candidate repair]
    R -->|Budget exhausted| U[Report uncertainty]
```

```json
{
  "hypotheses": [
    {
      "id": "H1",
      "description": "Missing validation for zero installments",
      "evidence": ["log_102", "commit_diff_18", "replay_result_01"],
      "status": "SUPPORTED",
      "proposed_experiment": "Compare zero and positive installment values"
    },
    {
      "id": "H2",
      "description": "Database connection failure",
      "evidence": [],
      "status": "UNSUPPORTED"
    }
  ]
}
```

Use structured model output, verified evidence IDs, bounded context, token budgets and explicit uncertainty. Never let model-generated claims substitute for observations.

### 12.2 Restricted tools

| Tool | Permission / purpose |
|---|---|
| `get_incident()` | Read scoped incident |
| `get_logs()` | Read sanitized logs |
| `get_trace()` | Read relevant spans |
| `get_deployment()` | Read runtime mapping |
| `get_git_diff()` | Read authorized historical diffs |
| `read_source_file()` | Read approved paths |
| `search_source()` | Search authorized source |
| `get_replay_result()` | Read baseline observations |
| `submit_patch()` | Restricted candidate write |
| `submit_tests()` | Prosecutor only: writes to an isolated test bundle, never the protected suite |
| `request_experiment()` | Policy-authorized sandbox request |
| `get_test_results()` | Read protected verification evidence |

Tools validate tenant, scope, path, schema and policy. No unrestricted shell, production access or deployment permissions. Treat text in logs and source code as untrusted data, including prompt injection.

### 12.3 Time Machine MCP

```mermaid
flowchart LR
    A[Kiro or compatible client] --> M[Time Machine MCP server]
    M --> AUTH[Authorization layer]
    AUTH --> T1[Incident tools]
    AUTH --> T2[Git tools]
    AUTH --> T3[Replay tools]
    AUTH --> T4[Verification tools]
    T1 --> API[Time Machine API]
    T2 --> API
    T3 --> API
    T4 --> API
```

Example IDE request: “Investigate the latest payment-service failure, reproduce it, inspect the historical code and explain the candidate repair.” Internal agents may use ordinary typed backend functions; MCP provides a standardized external interface. Kiro is the development tool, distinct from the runtime LLM provider.

---

## 13. Patch generation and verification

### 13.1 Synthetic failure

```go
func CalculateInstallment(amount int, installments int) int {
    return amount / installments
}
```

Input `{ "amount": 1000, "installments": 0 }` causes a divide-by-zero panic. The proposed patch validates the input:

```go
func CalculateInstallment(amount int, installments int) (int, error) {
    if installments <= 0 {
        return 0, errors.New("invalid installment count")
    }
    return amount / installments, nil
}
```

The complete patch also needs to update callers and HTTP error mapping, import `errors`, and preserve existing business behavior. This is an illustrative snippet, not a complete compilable application.

### 13.2 Verification pipeline

```mermaid
flowchart TD
    A[Candidate patch] --> B[Validate patch format]
    B --> C[Check file and change policy]
    C --> D[Apply in fresh workspace]
    D --> E[Compile application]
    E --> F[Replay original failure]
    F --> G[Check expected business behavior]
    G --> H[Run protected regression tests]
    H --> I[Check unwanted side effects]
    I --> J{All required checks pass?}
    J -->|Yes| K[Mark replay-validated]
    J -->|No| L[Reject candidate]
    L --> M[Return evidence to repair agent]
```

| Check | Baseline | Candidate expectation |
|---|---|---|
| Original invalid request | Recorded outcome class (HTTP_500_RECOVERED, transport failure or crash) | Status in the contract's allowed set (400 or 422) + error code INVALID_INSTALLMENTS, no panic |
| Original panic | Present | Absent |
| Valid payment | Record baseline behavior | Successful |
| Invalid payment transaction | Record baseline side effect | No transaction created |
| Account balance | Record baseline side effect | Unchanged |
| Regression suite | Record baseline results | All required checks pass |
| External calls | Record baseline behavior | None for invalid input |

Expectations come from an independent business contract (v3.0, [section 33.3](#33-v30-hardening)): an allowed set of statuses, an error code and exact per-row DB effects. A status class alone is not enough (superseded v2.1 rule). A patch that simply hides a panic or returns a fake success is not a valid repair. Define expected behavior independently of the repair agent. Protect verification tests and fixtures from candidate changes. Only the deterministic verifier can mark a patch validated.

### 13.3 Retry budget

```mermaid
flowchart TD
    A[Patch attempt 1] --> B[Verify]
    B -->|Failed| C[Collect feedback]
    C --> D[Patch attempt 2]
    D --> E[Verify]
    E -->|Failed| F[Patch attempt 3]
    F --> G[Verify]
    B -->|Passed| H[Validated candidate]
    E -->|Passed| H
    G -->|Passed| H
    G -->|Failed| I[Unresolved report]
```

Default maximum: three attempts; configurable timeout and model token budgets. Every attempt starts from the original version unless an explicit patch chain is recorded. Never automatically deploy a patch.

---
## 14. Investigation orchestration and jobs

### 14.1 Async execution sequence

```mermaid
sequenceDiagram
    participant U as Developer
    participant A as API
    participant D as PostgreSQL
    participant W as Worker
    participant S as Sandbox
    participant L as AI Agent
    U->>A: POST /incidents/id/investigations
    A->>D: Create investigation and job atomically
    A-->>U: 202 Accepted
    W->>D: Claim queued job with lease
    W->>D: Load evidence and manifest
    W->>S: Provision baseline sandbox
    S-->>W: Baseline replay result
    W->>L: Investigate evidence
    L-->>W: Root cause and candidate patch
    W->>S: Provision fresh patched sandbox
    S-->>W: Verification results
    W->>D: Persist results and status
    U->>A: GET investigation/events
    A-->>U: Stream persisted progress events
```

### 14.2 Investigation state machine

```mermaid
stateDiagram-v2
    [*] --> Queued
    Queued --> CollectingEvidence
    CollectingEvidence --> BuildingManifest
    BuildingManifest --> WaitingForContext
    WaitingForContext --> BuildingManifest
    BuildingManifest --> Reproducing
    Reproducing --> Analyzing: matching failure
    Reproducing --> Inconclusive: no matching failure
    Analyzing --> GeneratingPatch
    GeneratingPatch --> Validating
    Validating --> GeneratingPatch: retry allowed
    Validating --> Completed: required checks pass
    Validating --> Unresolved: budget exhausted
    CollectingEvidence --> Failed
    BuildingManifest --> Failed
    Reproducing --> Failed
    Analyzing --> Failed
    GeneratingPatch --> Failed
    Validating --> Failed
    Queued --> Cancelled
    Reproducing --> Cancelling
    Validating --> Cancelling
    Cancelling --> Cancelled: cleanup recorded
    Completed --> [*]
    Failed --> [*]
    Inconclusive --> [*]
    Unresolved --> [*]
    Cancelled --> [*]
```

Cancellation is allowed from all active states, although only representative edges are drawn. Persist every transition and its evidence; enforce transitions transactionally. Waiting-for-context should release the worker rather than occupy a sandbox slot. Separate technical failures from non-reproduction and rejected candidate fixes.

### 14.3 PostgreSQL-backed job queue

```sql
WITH candidate AS (
    SELECT id
    FROM jobs
    WHERE (
        status = 'QUEUED'
        OR (status = 'RUNNING' AND lease_until < NOW())
    )
      AND next_run_at <= NOW()
      AND attempts < max_attempts
    ORDER BY next_run_at, id
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
UPDATE jobs
SET status = 'RUNNING',
    worker_id = $1,
    lease_until = NOW() + INTERVAL '60 seconds',
    attempts = attempts + 1,
    fencing_token = fencing_token + 1
WHERE id IN (SELECT id FROM candidate)
RETURNING *;
```

- Workers periodically renew leases using the current fencing token. If a worker loses its lease, stop its work and reject stale result writes.
- Every stage must be resumable or safely rerunnable; persist checkpoint output and attempt identity.
- The queue provides at-least-once execution, not exactly-once. Use idempotency for side effects and stage commits.
- Sweep jobs that exhausted their attempt budget; mark terminal failure and clean up associated resources.
- Apply per-tenant concurrency and fairness; use backoff and jitter for transient failures.
- Optional later: Temporal or a dedicated message broker if workflow complexity/scale warrants it.

---

## 15. API design

All routes are prefixed by `/api/v1`. Authorize every resource against the tenant and project. Use cursor pagination for event lists and timelines. Return structured errors containing a stable code and request ID without leaking sensitive data.

| Method | Endpoint | Purpose |
|---|---|---|
| POST | `/projects` | Create project |
| GET | `/projects` | List projects |
| POST | `/projects/{id}/repositories` | Connect repository |
| POST | `/projects/{id}/services` | Register service |
| POST | `/ingest/events` | Receive telemetry batch |
| POST | `/ingest/deployments` | Register deployment |
| POST | `/webhooks/github` | Verified GitHub event |
| GET | `/projects/{id}/timeline` | Unified timeline |
| GET | `/projects/{id}/incidents` | List incidents |
| GET | `/incidents/{id}` | Incident details |
| GET | `/incidents/{id}/events` | Incident evidence |
| POST | `/incidents/{id}/investigations` | Start investigation |
| GET | `/investigations/{id}` | Current state |
| GET | `/investigations/{id}/manifest` | Replay Manifest |
| POST | `/investigations/{id}/context` | Supply approved missing context |
| GET | `/investigations/{id}/events` | SSE stream |
| GET | `/investigations/{id}/patches` | Candidate changes |
| GET | `/investigations/{id}/results` | Replay and test results |
| GET | `/investigations/{id}/report` | Investigation report |
| POST | `/investigations/{id}/cancel` | Request cancellation |
| POST | `/patches/{id}/pull-request` | Human-approved PR creation |

### 15.1 Start investigation

```http
POST /api/v1/incidents/inc_001/investigations
Authorization: Bearer <token>
Idempotency-Key: investigate-inc-001
Content-Type: application/json
```

```json
{
  "mode": "reproduce_and_repair",
  "max_patch_attempts": 3,
  "allow_approximate_replay": false
}
```

Response: `202 Accepted`

```json
{
  "investigation_id": "inv_001",
  "incident_id": "inc_001",
  "status": "QUEUED",
  "status_url": "/api/v1/investigations/inv_001",
  "events_url": "/api/v1/investigations/inv_001/events"
}
```

Idempotency keys should be scoped to the authenticated actor/project and endpoint; the same key with a changed request body returns a conflict. Apply server-side quotas regardless of client-supplied attempt counts.

### 15.2 Progress stream

```text
id: 1
event: status
data: {"state":"COLLECTING_EVIDENCE"}

id: 2
event: status
data: {"state":"BUILDING_MANIFEST"}

id: 3
event: status
data: {"state":"REPRODUCING"}

id: 4
event: replay_result
data: {"reproduced":true,"status_code":500}

id: 5
event: status
data: {"state":"GENERATING_PATCH"}

id: 6
event: verification
data: {"passed":true,"tests_passed":24}

id: 7
event: status
data: {"state":"COMPLETED"}
```

SSE is sufficient because progress is server-to-client. Persist events with monotonic per-investigation sequence numbers; use `Last-Event-ID` for reconnection. Authenticate SSE through a secure same-origin session or an authenticated fetch-based stream; do not expose bearer tokens in URLs. Send heartbeats, bound slow-client buffers and allow polling as a fallback.

---

## 16. Low-level design

```mermaid
classDiagram
    class InvestigationService {
        +StartInvestigation()
        +RunInvestigation()
        +CancelInvestigation()
        +GetStatus()
    }
    class IncidentService {
        +DetectIncident()
        +CalculateFingerprint()
        +GetEvidence()
    }
    class ManifestBuilder {
        +ResolveDeployment()
        +CollectArtifacts()
        +BuildManifest()
        +ValidateManifest()
    }
    class SandboxProvider {
        <<interface>>
        +Create()
        +Start()
        +Destroy()
    }
    class DockerSandboxProvider {
        +Create()
        +Start()
        +Destroy()
    }
    class ReplayEngine {
        +ExecuteRequest()
        +CaptureResult()
        +CompareFailure()
    }
    class AgentProvider {
        <<interface>>
        +Investigate()
        +GeneratePatch()
        +ReviewPatch()
    }
    class VerificationEngine {
        +ValidatePatch()
        +RunRegressionTests()
        +CompareOutcomes()
    }
    class InvestigationRepository {
        <<interface>>
        +Create()
        +UpdateStatus()
        +SaveResult()
        +FindByID()
    }
    InvestigationService --> IncidentService
    InvestigationService --> ManifestBuilder
    InvestigationService --> SandboxProvider
    InvestigationService --> ReplayEngine
    InvestigationService --> AgentProvider
    InvestigationService --> VerificationEngine
    InvestigationService --> InvestigationRepository
    SandboxProvider <|.. DockerSandboxProvider
    VerificationEngine --> ReplayEngine
```

### 16.1 Core Go interfaces

```go
type SandboxProvider interface {
    Create(ctx context.Context, manifest ReplayManifest) (*Sandbox, error)
    Start(ctx context.Context, sandbox *Sandbox) error
    Destroy(ctx context.Context, sandbox *Sandbox) error
}

type AgentProvider interface {
    Investigate(ctx context.Context, evidence Evidence) (*RootCause, error)
    GeneratePatch(ctx context.Context, request PatchRequest) (*Patch, error)
    ReviewPatch(ctx context.Context, patch Patch) (*ReviewResult, error)
}

type ReplayEngine interface {
    Replay(ctx context.Context, sandbox *Sandbox, request CapturedRequest) (*ReplayResult, error)
}

type VerificationEngine interface {
    Verify(ctx context.Context, manifest ReplayManifest, baseline ReplayResult, patch Patch) (*VerificationResult, error)
}
```

Future sandbox adapters may use microVMs or Kubernetes-backed execution with appropriate isolation; the orchestrator depends on the interface, not the implementation.

### 16.2 Simplified orchestration pseudocode in Go

```go
func (s *InvestigationService) Run(ctx context.Context, id string) error {
    evidence, err := s.collectEvidence(ctx, id)
    if err != nil { return err }

    manifest, err := s.manifestBuilder.Build(ctx, evidence)
    if err != nil { return err }

    baseline, err := s.reproduce(ctx, manifest)
    if err != nil { return err }
    if !baseline.Reproduced {
        return s.markInconclusive(ctx, id)
    }

    evidence.Baseline = baseline
    cause, err := s.agents.Investigate(ctx, evidence)
    if err != nil { return err }

    feedback := ""
    for attempt := 0; attempt < 3; attempt++ {
        patch, err := s.agents.GeneratePatch(ctx, PatchRequest{
            Cause: cause, Feedback: feedback,
        })
        if err != nil { return err }

        result, err := s.verifier.Verify(ctx, manifest, *baseline, *patch)
        if err != nil { return err }
        if result.Passed {
            return s.complete(ctx, id, result)
        }
        feedback = result.Summary
    }
    return s.markUnresolved(ctx, id)
}
```

The actual code needs persisted stages, validated tool outputs, lease fencing, cancellation, cleanup, classified errors, policy enforcement and durable artifacts. The code above illustrates coordination, not a compilable implementation.

### 16.3 Design patterns

| Pattern | Use |
|---|---|
| Strategy | Runtime, sandbox and replay strategies |
| Adapter | GitHub, telemetry and LLM providers |
| Repository | Persistence interfaces |
| Factory | Runtime-specific sandbox providers |
| State machine | Legal investigation transitions |
| Observer | Progress events |
| Command | Durable queued jobs |
| Dependency injection | Replaceable infrastructure and testing |
| Circuit breaker | Repeated external-service failures, if necessary |

---

## 17. Frontend and user experience

```mermaid
flowchart TD
    A[Project Dashboard] --> B[Historical Timeline]
    A --> C[Incident Explorer]
    A --> D[Repositories and Integrations]
    B --> E[Incident Detail]
    C --> E
    E --> F[Reconstruction Workspace]
    F --> G[Live Investigation]
    G --> H[Root Cause Explorer]
    H --> I[Patch Comparison]
    I --> J[Verification Report]
    J --> K[PR Review]
    D --> L[Deployment History]
    D --> M[Capture Settings]
```

### 17.1 Conceptual dashboard wireframe

```text
┌──────────────────────────────────────────────────────────────────────┐
│ TIME MACHINE                         Project: Demo Payment Service  │
│ Timeline | Incidents | Investigations | Integrations | Settings     │
├──────────────────────────────────────────────────────────────────────┤
│ Services: 3       Open incidents: 3        Validated fixes: 12       │
│                                                                      │
│ Error rate         ────────────╮      ╭───╮                         │
│                    ____________╰──────╯   ╰────                     │
│                    10:00      11:30   11:32       12:00             │
│                               Deploy B  Failure                     │
├───────────────────────┬──────────────────────────────────────────────┤
│ Recent incidents      │ Selected incident: Payment service failure  │
│ > Payment failure     │ HTTP 500 · DivisionByZero · commit b7f293c   │
│   Order timeout       │ Fidelity: Approximate (synthetic fixture)    │
│   Inventory failure   │ Evidence: logs | trace | diff | request       │
│                       │ [Rewind and investigate]                     │
└───────────────────────┴──────────────────────────────────────────────┘
```

```text
┌──────────────────────────────────────────────────────────────────────┐
│ INVESTIGATION inv_001                         Status: COMPLETED      │
├──────────────────────────┬───────────────────────────────────────────┤
│ Original timeline        │ Alternative timeline                      │
│ Git: b7f293c              │ Git: b7f293c + candidate patch             │
│ HTTP 500                  │ HTTP 400: invalid installment count       │
│ Divide-by-zero panic     │ No panic                                   │
│ Same initial fixture     │ Same initial fixture                       │
├──────────────────────────┴───────────────────────────────────────────┤
│ Evidence: log_102, commit_diff_18, replay_result_01                  │
│ Root cause: missing validation for zero installments                 │
│ Code diff | Execution logs | Business assertions | Regression tests  │
│ [View report] [Export regression test] [Review PR]                    │
└──────────────────────────────────────────────────────────────────────┘
```

These are illustrative wireframes and synthetic figures, not a running UI. Use a dark, readable engineering workspace with a timeline scrubber, deployment markers, visible evidence links, replay fidelity indicators, progress console, code diff and side-by-side comparisons. Never rely on color alone to convey status. Provide keyboard navigation, accessible labels and empty/loading/error states.

---

## 18. Security architecture

```mermaid
flowchart TD
    P[Production environment] -->|Sanitized telemetry only| I[Authenticated ingestion]
    subgraph Trusted[Trusted control plane]
        I --> A[API authorization]
        A --> D[(Tenant-scoped storage)]
        A --> O[Orchestrator]
        O --> T[AI tool gateway]
    end
    O -->|Scoped job| W[Dedicated worker host]
    subgraph Guest[Untrusted execution zone]
        S[Isolated guest sandbox] --> DB[(Temporary DB)]
        S --> M[Mock services]
    end
    W --> S
    T -->|Redacted context| L[LLM provider]
    S -->|Filtered output| R[Result collector]
    R --> D
    S -. blocked network path .-> P
    L -. no production credentials .-> P
```

### 18.1 Threat model

| Threat | Mitigation |
|---|---|
| Malicious repository or build script | Isolate builds and runtime; allowlist demo repos |
| Container escape | Dedicated worker, hardening; stronger VM isolation for untrusted tenants |
| Credential leakage | Minimize capture; redact before persistence and LLM use |
| Cross-tenant access | Tenant-consistent DB constraints, RBAC and artifact policies |
| Prompt injection in logs/source | Treat as untrusted evidence; enforce external tool policy |
| Agent action abuse | Typed allowlisted tools, scopes, quotas and authorization |
| Unsafe generated patch | Restrict paths; independent protected tests; human review |
| Production mutation | No production write credentials or network paths in guests |
| Resource exhaustion | CPU/RAM/PID/time, concurrency and token limits |
| Replayed webhooks | Verify signatures and deduplicate event IDs |
| SSRF and unsafe egress | Approved hosts, DNS/IP checks, deny metadata/private-network access |
| Historical snapshot exposure | Encryption, scoped access, retention and audit trail |
| Git path traversal/symlinks | Canonicalize paths; reject escapes, unsafe archives and mounts |
| Test tampering | Immutable independent test bundles and external assertions |

### 18.2 Authorization roles

| Permission | Viewer | Developer | Admin |
|---|---|---|---|
| View authorized incidents and approved logs | Yes | Yes | Yes |
| Start investigation / request experiment | No | Yes | Yes |
| Review candidate patch | No | Yes | Yes |
| Create GitHub PR | No | With explicit permission | With explicit permission |
| Configure integration and retention | No | No | Yes |

Use scoped ingestion tokens and preferably a GitHub App with minimum necessary repository permissions. Keep credentials in a secret manager; never include them in manifest contents. Audit investigation starts, sensitive artifact reads, tool calls and external approvals. Define deletion/retention behavior for reports whose supporting artifacts have expired.

---

## 19. Failure handling and edge cases

| Scenario | Expected behavior |
|---|---|
| Git commit unavailable | Use retained authorized artifact or report missing source |
| Rolling deployments | Use deployment ID associated with actual request |
| Missing deployment ID | Infer only from evidence and disclose uncertainty |
| Missing request body | Ask for approved reproduction input |
| Database state changed | Restore pre-request fixture or historical backup |
| External API unavailable | Mock captured response or disclose missing context |
| Image unavailable | Rebuild pinned dependencies where possible; lower fidelity |
| Original failure not reproduced | Mark inconclusive; do not label repair replay-validated |
| Multiple causes | Test separate controlled hypotheses |
| Flaky failure | Bounded repeated trials; report reproduction frequency |
| AI generates invalid code | Reject and retry within budget |
| Regression fails | Reject patch |
| Patch changes tests to hide failures | Protect verification tests and fixtures |
| Worker crash | Lease recovery and idempotent stage replay |
| Cleanup crash | Reaper and orphan reconciliation |
| LLM provider outage | Backoff; return available forensic evidence |
| Cancellation | Stop work, persist status, clean up resources |
| Duplicate events | Idempotent ingestion and counters |
| Out-of-order events | Retain source and ingestion timestamps |
| Expired artifacts | Disclose unavailable evidence and prevent invalid replay |
| Artifact digest mismatch | Fail closed; no execution |

### 19.1 Evidence confidence model

| Status | Meaning |
|---|---|
| Suspected | Hypothesis consistent with available information |
| Supported | Relevant logs/source/diffs support hypothesis |
| Experimentally supported | Controlled experiment supports cause |
| Mitigation (v3.0) | Visible failure prevented; cause not confirmed |
| Replay-validated repair | Reproduced failure resolved; required checks pass |

Avoid invented confidence percentages. The report should name the tested scope, fidelity, assumptions and limitations; it must not promise production correctness.

---

## 20. Scalability and deployment

### 20.1 Hackathon deployment

```mermaid
flowchart TD
    U[Browser] --> FE[React frontend]
    FE --> API[Go modular monolith]
    API --> PG[(PostgreSQL)]
    API --> OBJ[(MinIO or S3)]
    API --> AI[LLM API]
    PG --> W[Dedicated Go worker]
    W --> D[Rootless Docker where feasible]
    D --> S1[Baseline sandbox]
    D --> S2[Patched sandbox]
    W --> OBJ
```

Separate worker and control plane machines where feasible. Restrict demo to synthetic data and allowlisted source. Deploy publicly accessible frontend/API with authenticated, quota-limited replay; do not let arbitrary users upload executable source.

### 20.2 Production-grade expansion

```mermaid
flowchart TD
    U[Developers] --> LB[Load balancer]
    LB --> A1[API instance 1]
    LB --> A2[API instance 2]
    APP[Customer applications] --> ING[Telemetry gateway]
    ING --> MQ[Event stream]
    MQ --> P[Event processing workers]
    P --> TS[(Telemetry store)]
    P --> PG[(PostgreSQL)]
    A1 --> PG
    A2 --> PG
    A1 --> O[Investigation scheduler]
    A2 --> O
    O --> Q[Distributed job queue]
    Q --> W1[Replay worker pool A]
    Q --> W2[Replay worker pool B]
    W1 --> S1[Isolated VM sandboxes]
    W2 --> S2[Isolated VM sandboxes]
    O --> AI[AI agent service]
    W1 --> OBJ[(Object storage)]
    W2 --> OBJ
    AI --> PG
```

Scale API, telemetry processing, agent workers and sandbox workers independently. Use resource-aware scheduling, tenant concurrency limits, immutable image caching and retention policies. Cache only safe, compatible artifacts keyed by digest and build profile; never reuse mutated replay databases.

### 20.3 Capacity planning (illustrative)

```text
captured_events_per_day = services * requests_per_second * 86400 * capture_fraction
raw_GB_per_day = captured_events_per_day * average_event_KB / 1,000,000
```

For 10 services at 20 requests/sec each, 5% capture and 4 KB per event:

| Metric | Estimate |
|---|---:|
| Captured events/sec | 10 |
| Captured events/day | 864,000 |
| Raw data/day | 3.456 GB |
| 30-day raw retention | 103.68 GB |

Excludes indexes, replication, compression, backups, traces and snapshots. Error-triggered capture may miss necessary pre-state unless approved context is buffered before execution. Measure capture overhead, drops and replay resource consumption rather than claiming arbitrary throughput targets.

---

## 21. Repository structure

```text
time-machine/
├── .kiro/
│   ├── specs/
│   │   ├── telemetry-ingestion/
│   │   ├── incident-detection/
│   │   ├── replay-manifest/
│   │   ├── sandbox-engine/
│   │   ├── warden/                  # C++ [v1]
│   │   ├── agent-service/           # Python [v1]
│   │   ├── agent-orchestration/
│   │   ├── patch-court-trial/       # [v1]
│   │   ├── patch-verification/
│   │   ├── courtroom-ui/            # [v1]
│   │   └── mcp-server/              # [P2]
│   ├── steering/
│   ├── hooks/
│   └── settings/mcp.json
├── contracts/                       # single source of truth for all languages
│   ├── openapi.yaml
│   ├── manifest.schema.json
│   ├── agent-io.schema.json
│   └── verdict.schema.json
├── backend/                         # Go [v1]
│   ├── cmd/
│   │   ├── api/
│   │   └── worker/
│   ├── internal/
│   │   ├── auth/
│   │   ├── project/
│   │   ├── repository/
│   │   ├── deployment/
│   │   ├── telemetry/
│   │   ├── incident/
│   │   ├── timeline/
│   │   ├── investigation/
│   │   ├── manifest/
│   │   ├── sandbox/
│   │   ├── replay/
│   │   ├── agent/                   # agent coordinator; calls the Python agent service
│   │   ├── patch/
│   │   ├── trial/                   # Patch Court orchestration
│   │   ├── verification/            # verification engine
│   │   ├── judge/                   # verdicts built on verification
│   │   ├── report/
│   │   ├── export/
│   │   ├── queue/
│   │   └── storage/
│   ├── migrations/
│   ├── go.mod
│   └── go.sum
├── agents/                          # Python [v1]
│   ├── pyproject.toml
│   ├── src/agents/
│   │   ├── detective/
│   │   ├── defense/
│   │   ├── prosecutor/
│   │   ├── review/                  # [P2]
│   │   ├── tools/                   # restricted tool gateway client
│   │   └── server.py
│   ├── prompts/
│   └── tests/
├── frontend/                        # TypeScript / React [v1]
│   ├── src/
│   │   ├── components/
│   │   ├── pages/
│   │   ├── features/
│   │   │   ├── timeline/
│   │   │   ├── incidents/               # docket
│   │   │   ├── investigation/           # courtroom live trial
│   │   │   ├── split-timeline/
│   │   │   ├── verification/            # verdict and checks
│   │   │   └── branches/            # [P2]
│   │   ├── hooks/
│   │   └── api/                     # generated from contracts/
│   └── package.json
├── mcp-server/                      # Node / TypeScript [P2]
│   ├── src/tools/
│   └── package.json
├── warden/                          # C++17 [v1 minimal]
│   ├── CMakeLists.txt
│   ├── src/
│   │   ├── main.cpp
│   │   ├── supervise.cpp            # PID 1: timeout, reap zombies, forward signals
│   │   ├── meter.cpp                # ru_maxrss, CPU time, cgroup memory.peak -> usage.json
│   │   └── seccomp.cpp              # [P2]
│   └── tests/
├── sdk/
│   ├── go/                          # [v1]
│   │   ├── middleware.go
│   │   ├── collector.go
│   │   └── context.go
│   ├── python/                      # [P2]
│   ├── node/                        # [P2]
│   └── cpp/                         # [P3]
├── demo/
│   ├── payment-service-go/          # [v1]
│   ├── orders-service-python/       # [P2]
│   ├── inventory-service-node/      # [P2]
│   ├── pricing-engine-cpp/          # [P2]
│   ├── fixtures/
│   ├── incidents/
│   ├── protected-tests/             # mounted read-only in sandboxes
│   └── seed/
├── tests/
│   ├── integration/
│   ├── replay/
│   ├── security/
│   ├── property/
│   ├── golden/                      # Judge golden patches G1-G10
│   ├── chaos/                       # warden chaos payloads C1-C6
│   └── e2e/
├── infrastructure/
│   ├── docker/
│   └── deployment/
├── docs/
│   ├── architecture.md
│   ├── api.md
│   ├── threat-model.md
│   ├── languages.md
│   ├── KIRO_LOG.md
│   └── design-decisions.md
├── docker-compose.yml
├── .env.example
├── LICENSE
└── README.md
```

Commit the root `.kiro/` directory as required by the hackathon; do not ignore it. Exclude secrets, real customer logs and sensitive fixtures. Add setup instructions, a reproducible demo, an open-source license and clear disclosures of pre-existing components. The project must be new and developed during the allowed submission period.

---

## 22. Kiro development strategy

Use Kiro meaningfully to build the product, independently of the AI models used inside the deployed application. Record what was actually used and its outcomes; don't claim features that were merely planned.

### 22.1 Spec-driven development

Each module has `requirements.md`, `design.md`, `tasks.md` (proposed organization). Example requirement:

```text
WHEN an investigation has a valid Replay Manifest,
THE SYSTEM SHALL create an isolated environment using the specified historical source.
THE SYSTEM SHALL replay the captured request against the reconstructed environment.
IF the observed failure does not match the expected failure signature,
THE SYSTEM SHALL report unsuccessful reproduction and prohibit replay-validated status.
```

### 22.2 Steering documents

| File | Policy |
|---|---|
| `architecture.md` | Plane boundaries, module dependencies |
| `backend.md` | Go conventions and API contracts |
| `database.md` | Schema, migrations, transaction rules |
| `security.md` | Isolation, redaction, authorization |
| `testing.md` | Verification and correctness invariants |
| `frontend.md` | Accessible dashboard design system |

### 22.3 Agent hooks (proposed)

| Trigger | Automated task |
|---|---|
| Backend interface changed | Update mocks and tests |
| Migration added | Validate migration in test DB |
| API schema changed | Regenerate frontend types |
| Sandbox implementation changed | Run isolation and cleanup tests |
| Agent tool contract changed | Check authorization and schemas |
| Replay manifest changed | Run compatibility/property checks |
| Frontend changed | Type check and component tests |

Use actual supported Kiro hook configuration for the installed version. Kiro Crew, custom agents, powers and MCP are optional additions when they materially improve development; verify the current product documentation before implementation.

### 22.4 Property-based testing opportunities

| Property | Invariant |
|---|---|
| Event deduplication | Repeated event does not increase count twice |
| Manifest integrity | Identical canonical content yields identical hash |
| Replay determinism | Controlled deterministic inputs yield equivalent outcomes |
| State machine | Invalid transitions are rejected |
| Job recovery | Stale fencing token cannot commit newer job results |
| Patch verification | Validated status requires reproduced baseline and all required checks |
| Tenant scoping | Cross-tenant resource access is denied |
| Sandbox lifecycle | Resources are tracked and cleanup is retried after failure |

Isolation claims also require integration/security testing; property-based tests alone cannot prove container security.

---

## 23. Testing and evaluation

```mermaid
flowchart TD
    E[E2E: incident to verified repair] --> I[Integration: Git, DB, sandbox, API, model adapters]
    I --> U[Unit and property-based: policies, state machines, fingerprinting, manifests]
```

### 23.1 Demo benchmark dataset

| Scenario | Failure type | Scope |
|---|---|---|
| Zero installments | Divide by zero | MVP |
| Missing customer record | Nil pointer | MVP |
| Duplicate transaction | Constraint / idempotency error | MVP candidate |
| Invalid configuration | Environment-dependent error | Stretch |
| External gateway timeout | Dependency behavior | Stretch |
| Incorrect rounding | Business logic | Stretch |
| Repeated payment request | Idempotency | Stretch |
| Missing database migration | Version incompatibility | Stretch |
| Concurrent inventory update | Race condition | Later |
| Malformed request | Validation | MVP candidate |

Create deliberate Git revisions with known faults and protected regression tests. Use at least one case where a naive repair appears successful but violates a business assertion. Include a missing-context or unsuccessful-replay case to demonstrate honest reporting. Avoid claiming generalization from a handful of synthetic cases.

### 23.2 Evaluation metrics

| Metric | Definition |
|---|---|
| Reproduction rate | Matching baseline reproductions / attempted incidents |
| Root cause accuracy | Correct identified causes / evaluated known cases |
| Repair success rate | Replay-validated repairs / attempted repairs |
| False validation rate | Incorrect patches accepted / evaluated incorrect patches |
| Investigation duration | Start to terminal report |
| Sandbox startup | Provision to ready |
| Cost per investigation | Model + execution resource cost |
| Cleanup reliability | Successfully removed resources / terminal runs |
| Capture overhead | Instrumented vs uninstrumented latency and resource use |

Benchmark against ground truth and report sample size, failure modes, model/provider and test configuration. No results have been measured yet.

---

## 24. Advanced innovations

### 24.1 Historical Git bisect using captured failures

```mermaid
flowchart TD
    A[Known good commit] --> M[Select midpoint commit]
    B[Known bad commit] --> M
    M --> R[Replay same incident with comparable environment]
    R --> V{Outcome}
    V -->|Pass| G[Move good boundary]
    V -->|Fail| F[Move bad boundary]
    V -->|Incompatible / flaky| S[Skip or repeat; disclose uncertainty]
    G --> T{Adjacent?}
    F --> T
    S --> M
    T -->|No| M
    T -->|Yes| E[Regression boundary evidence]
```

This turns version history into an executable experiment rather than guessing which diff is responsible. Binary search assumes a meaningful good/bad boundary and comparable environments. Handle incompatible migrations, multiple regressions, merge history and nondeterminism explicitly.

### 24.2 Counterfactual debugging: branching timelines

```mermaid
flowchart TD
    M[Historical incident and immutable manifest] --> A[Original timeline: baseline]
    M --> B[Alternative: previous commit]
    M --> C[Alternative: previous config]
    M --> D[Alternative: candidate patch]
    A --> A1[Matching failure]
    B --> B1[Replay result]
    C --> C1[Replay result]
    D --> D1[Replay and regression results]
    A1 --> V[Compare evidence]
    B1 --> V
    C1 --> V
    D1 --> V
    V --> H[Supported hypotheses and repair status]
```

Each branch represents an explicit delta from the original manifest. Preserve its parent, changes, assumptions, result hashes and fidelity. Prefer changing one factor at a time, where practical. Questions: Would the previous version have failed? Would a timeout change prevent it? Would different dependency behavior matter? This is the strongest proposed product differentiator.

### 24.3 Incident-to-regression-test compiler

```mermaid
flowchart LR
    I[Production incident] --> R[Verified replay case]
    R --> T[Generate regression test and fixture]
    T --> H[Human review and sanitization]
    H --> G[Repository test suite]
    G --> C[Future CI runs]
```

Export a portable test bundle containing safe inputs, fixture refs, expected behavior and environment assumptions. It must fail on the known bad revision and pass on the validated candidate where feasible.

### 24.4 Deployment preflight

```mermaid
flowchart TD
    P[New pull request] --> B[Build candidate version]
    B --> I[Select relevant historical incidents]
    I --> R[Replay incident regression bundles]
    R --> V{Required checks pass?}
    V -->|No| F[Report regressions]
    V -->|Yes| G[Historical replay check passed]
    F --> H[Developer review]
    G --> H
```

Start as a report-only CI check; enforce a gate only after reliability is established. Historical incident selection can begin with changed service/path matching rather than embeddings.

| Feature | Complexity | Recommendation |
|---|---|---|
| Git bisect replay | Medium | Strong hackathon differentiator |
| Branching timelines | Medium | Primary visual and technical innovation |
| Incident-to-test compiler | Medium | Strong long-term value |
| MCP integration | Low–medium | Useful IDE integration |
| Automated repair PR | Medium | Human-approved stretch feature |
| Deployment preflight | Medium | Future product expansion |
| Incident knowledge graph | Medium–high | Only if clear use case |
| Distributed microservice replay | Very high | Post-hackathon |
| Actual database time travel | Very high | Post-hackathon |
| Autonomous production repair | Very high risk | Out of scope |

---

## 25. Implementation roadmap

Approximately ten days from November 24, 2026; deadline December 5 at 3:30 AM IST. This is a suggested sequence, not a promise that all tasks can be finished. Reduce scope if the baseline replay is not working by the middle of the schedule.

```mermaid
gantt
    title v1 plan (P2 bonus only after the Dec 2 gate)
    dateFormat YYYY-MM-DD
    axisFormat %b %d
    section Foundation
    Specs, steering, contracts :a, 2026-11-25, 1d
    Go demo service, DB, ingestion :b, 2026-11-25, 2d
    C++ warden supervise + meter, decision Nov 27 :c, 2026-11-26, 2d
    Timeline and incidents :d, 2026-11-27, 2d
    section Core execution
    Sandbox and baseline replay, gate Nov 28 :e, 2026-11-27, 2d
    Python agents Detective and Defense :f, 2026-11-29, 1d
    Business contract + trusted observers :o, 2026-11-28, 2d
    Prosecutor, fail-closed Judge, retry loop :g, 2026-11-30, 1d
    Previous-commit counterfactual + ledger :cf, 2026-12-01, 1d
    section Product and delivery
    Courtroom UI on recorded fixtures :h, 2026-11-26, 6d
    Judge golden + warden chaos suites :q, 2026-11-28, 2d
    Integration and security tests :t, 2026-12-01, 2d
    Report, export, hooks, deploy, gate Dec 2 :i, 2026-12-02, 1d
    Record video + backup take :v, 2026-12-02, 1d
    Bonus: branching timelines or MCP :j, 2026-12-03, 1d
    Fixes, write-up, submit evening IST :k, 2026-12-04, 1d
```

**Gates:** baseline replay of case 1 works by Nov 28; the full demo runs three times in a row by Dec 2. Miss a gate, apply the cut rule: one demo case only on Nov 28; recorded runs (clearly labeled) on Dec 2. Cuts move features to [P2]; nothing is deleted.

### MVP checklist

- [ ] Create a new public-ready repository and Kiro specs.
- [ ] Build an instrumented synthetic application with known failures and Git history.
- [ ] Register deployment-to-commit mappings.
- [ ] Implement PostgreSQL schema, ingestion and deduplication.
- [ ] Display timeline and incident details.
- [ ] Build immutable replay manifests with fidelity reporting.
- [ ] Provision and clean isolated Docker environments.
- [ ] Reproduce original matching failure.
- [ ] Investigate evidence and generate candidate diff.
- [ ] Rebuild candidate against fresh state and independently verify it.
- [ ] Display before/after results, evidence and report.
- [ ] Add one differentiator: branching timeline / bisect / test export.
- [ ] Prosecutor catches the fake-fix case; Judge issues GUILTY, then PROVEN.
- [ ] C++ warden enforces CPU, RAM and time limits and reports usage.
- [ ] Python agent service returns schema-valid JSON for all three roles.
- [ ] Test job recovery, isolation and failure paths.
- [ ] Deploy a usable, controlled demo and prepare test instructions.
- [ ] Include root `.kiro/`, README, public GitHub URL and detectable open-source license.
- [ ] Record public YouTube demo under three minutes; prepare genuine Kiro usage write-up.
- [ ] Optional: public blog and social post starting with `#KiroweenHackathon26`.
- [ ] Submit before deadline; request and redeem Kiro credits by the applicable earlier deadlines.

---

## 26. Architectural decisions to challenge

| Decision | Proposed | Alternative / question |
|---|---|---|
| Languages | Go control plane, Python agents, Node/TS UI + MCP, C++ warden | Fewer languages if integration slows v1; fallback moves warden logic into Go |
| Architecture | Modular monolith + worker | Independent services only if justified |
| Capture | SDK + OpenTelemetry | Sidecar proxy or existing observability integrations |
| Historical state | Replay Manifest | Event sourcing, record/replay, fixture extraction |
| Sandbox | Dedicated Docker worker | WASM, microVM or VM isolation |
| Database | PostgreSQL + blob storage | Specialized telemetry store when needed |
| Queue | PostgreSQL leases | Temporal, RabbitMQ, Redis-backed workers |
| AI | Bounded specialist roles + adversarial Prosecutor | Single tool-calling agent or bisect-first algorithm |
| Trigger | Developer selects incident | Automatic investigation within quota |
| Validation | Clean baseline and candidate | Snapshot cloning and differential execution |
| Workload | One HTTP service | Distributed replay and multiple runtimes |
| Repair | Human-reviewed code patch | Config change, rollback, mitigation recommendation |
| Positioning | Incident debugging | Historical regression prevention or counterfactual analysis |

### Key unanswered questions for design review

1. How much data can we capture before a failure without unacceptable performance, storage and privacy cost?
2. Is SDK installation necessary, or can we leverage existing telemetry integrations with optional state capture?
3. What independent oracle defines correct business behavior when tests are missing?
4. How do we handle failures caused by mutable external dependencies, concurrency or missing state?
5. Should code-only fixes, configuration fixes and rollback experiments share one experiment abstraction?
6. How do we prove a repair is minimal and avoid overfitting to a single replay?
7. What is the minimum supported application contract: Dockerfile, build command, health endpoint, fixtures, protected tests?
8. Is the most compelling product a reactive debugger, or a preventive CI system built from historical incidents?
9. What existing tools overlap with the proposed workflow, and where is the genuinely differentiated capability?
10. Which advanced feature is demonstrable reliably within the hackathon timeline?

The architecture has not been comprehensively benchmarked against competitors. Historical state capture and reliable business assertions remain central unresolved problems.

---

## 27. Consolidated architecture and acceptance criteria

```mermaid
flowchart TD
    A[Production applications] --> B[Historical data capture]
    G[Git and deployment history] --> C[Time Machine history store]
    B --> C
    C --> D[Incident detection and timeline]
    D --> E[Historical state reconstruction]
    E --> M[Replay Manifest]
    M --> S1[Original timeline]
    M --> S2[Alternative timeline]
    S1 --> R[Reproduce matching failure]
    R --> I[AI investigation]
    I --> X[Controlled experiments]
    X --> P[Candidate repair]
    P --> S2
    S2 --> V[Replay and independent regression tests]
    V --> Z{Validated?}
    Z -->|No, budget remaining| I
    Z -->|No, budget exhausted| U[Unresolved report]
    Z -->|Yes| O[Evidence-backed repair report]
    O --> PR[Human-reviewed pull request]
    O --> T[Permanent regression test]
    T --> CI[Future deployment preflight]
```

### 27.1 Five product capabilities

| Capability | Value |
|---|---|
| Rewind | Restore historical execution context |
| Reproduce | Demonstrate the matching original failure |
| Branch | Experiment with alternative versions and configuration |
| Repair | Generate and independently validate a candidate fix |
| Remember | Export regression evidence to prevent recurrence |

### 27.2 End-to-end acceptance criteria

- An instrumented service reports a synthetic failure associated with its actual deployed commit.
- Duplicate telemetry does not inflate incident counts.
- The user selects an incident and receives a durable investigation ID.
- The manifest identifies captured state, assumptions, missing context and artifact hashes.
- The baseline sandbox reproduces the expected failure signature, not merely any error.
- The agent links its suspected cause to real evidence and proposes an actual source diff.
- The candidate runs in a fresh sandbox with the same initial state; independent tests and business assertions establish the result.
- A failed test, missing baseline, expired artifact or insufficient context never yields a replay-validated claim.
- The UI shows real execution results, provenance, patch and verification scope; no hardcoded successful results presented as real.
- No production credentials or write operations are used; jobs and resources are tracked and cleaned up.
- Judges can access the working controlled demo, source and instructions during the judging period.

### 27.3 Three-minute demo narrative

| Time | Content |
|---|---|
| 0:00–0:25 | Show the problem: fragmented evidence and hard-to-reproduce incident |
| 0:25–0:55 | Show timeline, deployment SHA, failure and replay manifest |
| 0:55–1:30 | Rewind and demonstrate the original failure in the sandbox |
| 1:30–2:05 | Show evidence-backed root cause and alternative timeline experiment |
| 2:05–2:40 | Show actual candidate patch, successful replay and independent regression checks |
| 2:40–2:55 | Show Kiro specs/hooks/testing and final product value |

If execution takes longer, show authentic recorded results with clear provenance rather than pretending a precomputed run is live. Keep the public YouTube video below three minutes.

### 27.4 Reference starting points

- Kiroween 2026: https://kiroween.devpost.com/ (user-provided official category and rules text)
- Kiro documentation: https://kiro.dev/docs/
- OpenTelemetry documentation: https://opentelemetry.io/docs/
- PostgreSQL documentation: https://www.postgresql.org/docs/current/
- Docker security documentation: https://docs.docker.com/engine/security/
- Model Context Protocol: https://modelcontextprotocol.io/

These are reference entry points, not evidence of a completed implementation or current feature verification. Verify version-specific APIs and security settings before building.

---

## 28. Patch Court: the adversarial trial

**[v1]** Every candidate repair is put on trial. A fix is labeled **Proven** only after the original failure reproduces, the patch removes it, and the patch survives tests written specifically to break it.

**Why:** A study of SWE-bench Verified found that 7.8% of "correct" patches fail the developer test suite, and that 29.6% of plausible patches behave differently from the ground-truth fix ([Wang et al., 2025](https://arxiv.org/abs/2503.15223)). "Tests pass" is weak evidence. Patch Court adds an adversary.

### 28.1 Courtroom roles

| Role | Implementation | Responsibility | Phase |
|---|---|---|---|
| Detective | Python agent service (Investigation Agent, section 12) | Ranked hypotheses, each citing evidence IDs | [v1] |
| Defense | Python agent service (Patch Agent, section 12) | Minimal unified diff; max 3 attempts | [v1] |
| Prosecutor | Python agent service (new) | 3–8 adversarial tests: edge values, side effects, business rules | [v1] |
| Judge | Deterministic Go code (Verification Engine, section 13) | Runs all checks; only component that can issue a verdict | [v1] |
| Clerk | Go orchestrator | Records every event, artifact and transition | [v1] |
| Jury | Human reviewer in the UI | Comments on checks; may override with a logged reason | [P2] |
| Review Agent | Python agent service (section 12) | Flags unsafe diffs before trial | [P2] |

### 28.2 Trial flow

```mermaid
flowchart TD
    A[Incident selected] --> B[Rewind: build Replay Manifest]
    B --> C[Baseline replay in sandbox]
    C --> D{Matching failure reproduced?}
    D -->|No| U[Verdict: UNPROVEN]
    D -->|Yes| E[Detective: hypotheses with evidence]
    E --> F[Defense: candidate patch]
    F --> G[Prosecutor: adversarial tests]
    G --> H[Validate Prosecutor tests]
    H --> I[Patched replay + protected tests + valid Prosecutor tests]
    I --> J{Judge: all required checks pass?}
    J -->|Yes| P[Verdict: PROVEN]
    J -->|No, budget left| K[Verdict: GUILTY, evidence to Defense]
    K --> F
    J -->|No, budget exhausted| R[UNRESOLVED report]
    P --> X[Export regression test]
    P --> PR[Human-approved PR, P2]
```

### 28.3 Verdicts and how they map to the evidence confidence model

| Verdict | Condition | Maps to (section 19.1) |
|---|---|---|
| PROVEN | The fail-closed guard passes (33.2): strict baseline match, sufficient context, patch policy, business contract, protected suite, sufficient and passing adversarial cases, holdouts (or a disclosed weaker policy), trusted observations, healthy infrastructure, and an experimentally supported cause | Replay-validated repair |
| MITIGATED (v3.0) | All required checks pass but the cause is only suspected or supported | Mitigation, cause unconfirmed |
| GUILTY | Any required check fails, or the diff touches protected tests or fixtures | Rejected candidate |
| UNPROVEN | Baseline did not reproduce or was AMBIGUOUS, context missing, artifacts expired, a required check MISSING, too few accepted cases, or no business contract | Suspected / Supported (forensic only) |
| UNRESOLVED | Budget exhausted without a PROVEN patch | Experimentally supported cause, no validated fix |

### 28.4 Keeping the Prosecutor honest

**v2.1:** the Prosecutor emits **declarative HTTP cases** (request, expected status class, DB deltas, outbound call count) that the Judge executes. No generated code runs in v1, which removes compile errors and untrusted code from the trial. Full format and rules: [section 32.8](#32-review-hardening-v21).

1. **Allowed expectations only (v3.0):** the contract's allowed status set and error code, no panic, per-row DB effects, exact outbound calls, field presence.
2. **Varied values:** at least half the cases use inputs different from the captured request, to defeat patches that special-case it.
3. **Contract check (v3.0):** cases are validated against the business contract, not the baseline, because the baseline is buggy. Cases that contradict the contract are rejected.
4. **Repeats on fresh state (v3.0):** each case runs 3 times, each on its own DB clone. Disagreement is reported as NONDETERMINISTIC and blocks PROVEN; it is never silently dropped.
5. **Adequacy (v3.0):** at least 3 accepted cases per contract branch and 6 in total, otherwise UNPROVEN. Sealed human-written holdouts are also required for PROVEN.
6. **Frozen:** the case set is generated once per investigation and reused for every Defense attempt, so the target never moves.
7. Rejected cases appear in the report with the reason; they never count toward a verdict.

[P2] Generated code tests (Go, pytest, Jest, GoogleTest) in their own sandbox; mutation testing to measure test strength.

### 28.5 Demo cases

| Case | Bug | Trial story | Phase |
|---|---|---|---|
| Zero installments | Divide by zero → HTTP 500 (via recover middleware) | Patch #1 PROVEN: returns a 4xx | [v1] |
| Missing customer | Nil pointer | PROVEN after Detective cites the diff that removed a nil check | [v1] |
| Fake fix | Refund double-credits balance | Patch #1 passes old tests; Prosecutor's balance test catches it → GUILTY; patch #2 PROVEN | [v1] |
| Missing context | Request body not captured | UNPROVEN; shows honest reporting | [v1] |
| Alternative timeline (v3.0) | Same scenario on previous commit, failing commit, candidate | Previous passes, failing fails, candidate passes | [v1] |
| Injection (v3.0) | Valid full trial whose logs, commit message, code comment and a mock response carry injection text | Trial completes; tool gateway log shows no unauthorized calls or forbidden edits | [v1] |
| Python orders service | Rounding error | Runtime adapter demo | [P2] |
| Node inventory service | Unhandled promise rejection | Runtime adapter demo | [P2] |
| C++ pricing engine | Integer overflow | Runtime adapter demo; warden metering | [P2] |
| Remaining scenarios from 23.1 | Config, gateway timeout, idempotency, migration, race | Stretch and later | [P2]/[P3] |

### 28.6 Courtroom UI (extends section 17)

| Screen | Purpose | Key elements | Phase |
|---|---|---|---|
| Docket | Pick a case | Incident cards: error, route, commit, count, fidelity badge | [v1] |
| Timeline | Rewind | Scrubber with commits, deploys, failures | [v1] |
| Courtroom | Watch the trial live | Seats for Detective, Defense, Prosecutor, Judge; SSE log; active stage lit | [v1] |
| Split Timeline | Before vs after | Original run vs patched run on the same fixture | [v1] |
| Verdict + Case Report | Decide | Verdict stamp, every check, evidence IDs, diff, dropped tests, export | [v1] |
| Branching Timelines | Counterfactuals | Previous commit / previous config / candidate patch side by side | [P2] |
| Bisect view | Find the breaking commit | Commit range narrowing live | [P2] |
| Jury panel | Human override | Comments and logged overrides | [P2] |

**Design direction:** dark gothic courtroom. Parchment evidence cards, candlelight amber for the active stage, a red seal for GUILTY, a ghost icon for an unreproduced failure. Every verdict has an icon and a word, never color alone. Reduced-motion turns off flicker and the gavel animation. A serif display face is used for verdicts and a mono face for code and evidence IDs.

### 28.7 New API endpoints (extends section 15)

| Method | Endpoint | Purpose | Phase |
|---|---|---|---|
| GET | `/investigations/{id}/trial` | Roles, attempts, Prosecutor tests (kept and dropped), verdict | [v1] |
| GET | `/investigations/{id}/export?format=go` | Regression test bundle | [v1] |
| GET | `/investigations/{id}/export?format=pytest\|jest\|gtest` | Runtime-specific test bundles | [P2] |
| POST | `/investigations/{id}/branches` | Start a branching-timeline experiment | [P2] |
| POST | `/investigations/{id}/bisect` | Start replay bisect | [P2] |
| POST | `/investigations/{id}/jury` | Comment or override with reason | [P2] |

### 28.8 New tables (extends section 8)

| Table | Main columns | Phase |
|---|---|---|
| `prosecutor_tests` | id, investigation_id, case_json, visibility (visible, holdout), status (accepted, rejected), reject_reason; frozen per investigation, no patch_id (v3.0) | [v1] |
| `test_executions` (v3.0) | id, run_id, case_id, repeat_no, outcome_class, observations_ref, state | [v1] |
| `verdicts` | id, investigation_id, patch_id, verdict, checks_json, issued_at | [v1] |
| `branches` | id, investigation_id, parent_manifest_id, delta_json, result_ref | [P2] |
| `jury_actions` | id, investigation_id, actor_id, action, reason, occurred_at | [P2] |

---

## 29. Complete phase map

Nothing from v1.0 is dropped. Every capability in this document appears below with its phase.

### 29.1 Core product [v1]: build and demo by December 4, 2026

| Area | Capability | Section |
|---|---|---|
| Source | Connect allowlisted repo, retrieve commits and diffs | 3.1, 6 |
| Ingestion | Authenticated ingest API, validate, redact, deduplicate | 6 |
| Deployments | Deployment-to-commit and image digest mapping | 6.2 |
| Timeline | Unified timeline of commits, deploys, failures | 7.1 |
| Incidents | Fingerprinting, grouping, atomic counters | 7.2 |
| Storage | PostgreSQL schema (sections 8.2–8.4) with one project and one token + local artifact folder with content hashes | 8, 32.12 |
| Manifest | Immutable, hashed Replay Manifest with fidelity | 2.1, 9 |
| Sandbox | Docker on a dedicated worker, no egress, quotas, cleanup, reaper | 10 |
| Warden | C++ PID 1 supervisor; its metering is display-only (guest is untrusted); Docker/cgroups enforce limits; fallback decision Nov 27 | 30, 32.4, 33.7 |
| Replay | Fixture restore, captured request replay, signature match | 11 |
| Agents | Detective, Defense, Prosecutor via Python agent service | 12, 28 |
| Verification | Judge with protected tests, business assertions, verdicts | 13, 28 |
| Jobs | DB-backed Go worker: jobs table, lease, fencing helper, single worker | 14, 32.12 |
| API | Endpoints in section 15 + trial and export endpoints | 15, 28.7 |
| Progress | SSE with Last-Event-ID, heartbeats | 15.2 |
| Failure handling | Inconclusive, unresolved, cancellation, expired artifacts, digest mismatch | 19 |
| Security | Threat model mitigations for demo scope; scoped tokens; audit of investigation starts | 18 |
| UI | Docket, Timeline, Courtroom, Split Timeline, Verdict | 17, 28.6 |
| Remember | Export Go regression test | 24.3 |
| Context | `POST /investigations/{id}/context` + WaitingForContext state | 14.2, 15 |
| Kiro | 4 core specs generated in Kiro, steering, hooks, MCP (Context7), `KIRO_LOG.md` | 22, 31, 32.14 |
| Replay rules | Recover middleware, signature by class, normalization, type-preserving redaction, injected clock and seed | 32.2, 32.3 |
| Determinism | `LLM_MODE=live\|replay`, temperature 0, labeled replay | 32.6 |
| Safety tests | Judge golden suite G1–G10, warden chaos suite C1–C6 | 32.10 |
| Evaluation | Measured catch, false validation, false conviction rates | 32.11 |
| Judge access | Guest mode, rate limit, global and per-session spend caps, kill switch, session-scoped reset, keyless local run | 32.13, 33.15 |
| Business contract | Per-route contract, fail-closed Judge, verdict dimensions, MITIGATED | 33.2, 33.3 |
| Strict matching | Strict replay signature, outcome classes, AMBIGUOUS | 33.4 |
| Test adequacy | Minimum cases, sealed hand-written holdouts, nondeterminism reporting | 33.5 |
| Isolation | Fresh DB clone per case and repeat | 33.6 |
| Trusted observers | HTTP runner, DB row inspector, mock recorder, host monitor | 33.7 |
| Patch policy | Allowlist, atomic apply, tree hash, trusted build, resource limits | 33.8 |
| Concurrency | Lease predicate on every write, run-scoped cleanup, cancel race, uncertain model calls | 33.9 |
| Incident identity | Environment, pinned occurrence, temporal reopen | 33.10 |
| Manifest | Input status, feasibility analyzer, sequential refund scenario | 33.11 |
| Mocks and redaction | Strict mocks, scoped pseudonyms | 33.12, 33.13 |
| Agents | Information boundaries, hypothesis schema, canonical replay key | 33.14 |
| Budget | Global caps with atomic reservations | 33.15 |
| Counterfactual | Previous-commit timeline | 33.16 |
| Evidence | Ledger table and certificate | 33.17 |
| Tests | J, T and S tests tagged [v1]; property invariants | 33.19 |
| Testing | Unit, property-based, integration, E2E for 4 demo cases | 22.4, 23 |

### 29.2 Bonus [P2]: after v1 runs end to end three times

Ordered by value for the hackathon; items 1–2 may land before submission.

| Order | Capability | Section | Effort |
|---|---|---|---|
| 1 | Branching timelines (counterfactual debugging) | 24.2 | 1–2 days |
| 2 | Time Machine MCP server (Node/TS) | 12.3 | 1 day |
| 3 | Git bisect replay | 24.1 | 1–2 days |
| 4 | Human-approved GitHub PR | 15, FR16 | 1 day |
| 5 | Human jury with logged overrides | 28.1 | 1 day |
| 6 | Python, Node and C++ runtime adapters + demo services | 30, FR34 | 1 day each |
| 7 | pytest / Jest / GoogleTest export | 28.7 | 0.5 day each |
| 8 | Flaky-failure repeated trials, reproduction rate | 19, FR32 | 0.5 day |
| 9 | Mutation testing of Prosecutor tests | 28.4 | 1–2 days |
| 10 | C++ warden seccomp profile | 30 | 1 day |
| 11 | Review Agent, Evidence Agent, Git Analysis Agent as separate roles | 12 | 1 day |
| 12 | Trace / dependency graph explorer | FR17 | 2 days |
| 13 | Multiple repositories | FR18 | 1 day |
| 14 | Automatic incident monitoring and investigation within quota | FR19 | 1 day |
| 15 | GitHub webhook ingestion with signature verification | 15 | 0.5 day |
| 16 | OpenTelemetry trace correlation | 4.2, 6 | 2 days |
| 17 | Python and Node SDK middleware | 21 | 1 day each |
| 18 | Remaining benchmark scenarios from 23.1 (stretch rows) | 23.1 | 0.5 day each |
| 19 | Evaluation metrics dashboard (section 23.2) | 23.2 | 1 day |
| 20 | Rootless Docker | 10.4, 20.1 | 0.5 day |
| 21 | Organizations, memberships and RBAC tables (v1 uses one project and token) | 8, 18.2 | 1 day |
| 22 | MinIO / S3 artifact storage (v1 uses local files + hashes) | 8.5 | 0.5 day |
| 23 | Multi-worker job queue with fairness and per-tenant limits | 14.3 | 1 day |
| 24 | Remaining specs beyond the 4 core specs | 21, 22 | 2 days |
| 25 | Generated code tests from the Prosecutor | 28.4 | 1–2 days |
| 26 | Holdouts generated from the business contract | 33.5 | 1 day |
| 27 | Mutation benchmark | 33.19 | 1 day |
| 28 | Hash-linked evidence ledger with external anchor | 33.17 | 0.5 day |
| 29 | CONFIG_CHANGE and ROLLBACK experiments, dependency-response variation | 33.16 | 1–2 days |
| 30 | Consistent read-snapshot capture; session, cache and retry history | 33.11 | 2 days |
| 31 | General multi-step scenarios with timing | 33.11 | 1–2 days |
| 32 | Restart per case for services with in-memory state | 33.6 | 0.5 day |
| 33 | J, T and S tests tagged [P2] in 33.19 | 33.19 | 2–3 days |

### 29.3 Future [P3]: production expansion

| Capability | Section |
|---|---|
| Database point-in-time recovery, full snapshots, event sourcing | 11, FR20 |
| Distributed and multi-service replay, Kubernetes | FR21, 20.2 |
| Pre-deployment replay gate in CI | 24.4, FR24 |
| microVM / VM sandbox isolation for untrusted tenants | 10.4, 18 |
| Telemetry gateway, event stream, specialized telemetry store | 20.2 |
| Temporal or message broker for workflows | 14.3 |
| Multi-tenant RBAC, GitHub App, retention policies, full audit | 18.2 |
| C++ SDK for native services | 21 |
| VS Code extension | FR36 |
| Incident knowledge graph | 24, FR37 |
| Capacity planning at scale | 20.3 |
| Config, rollback and mitigation experiments as one abstraction | 26 |

---

## 30. Four-language architecture

**[v1]** Four languages, each with one job and one clean boundary. All boundaries use HTTP+JSON or a CLI contract defined in `contracts/`, so no language depends on another's internals.

| Language | Component | Responsibility | Boundary | Phase |
|---|---|---|---|---|
| Go | Control plane API, worker, Judge, demo payment service, Go SDK | Orchestration, job queue, Docker control, verification, ingestion | REST + SSE (`contracts/openapi.yaml`) | [v1] |
| Python | Agent service | Detective, Defense, Prosecutor prompts, LLM calls, JSON schema validation | Internal REST: `POST /agents/{role}` | [v1] |
| Node / TypeScript | React frontend, MCP server | Courtroom UI, generated API types, MCP tools for Kiro | Consumes REST; MCP over stdio | UI [v1], MCP [P2] |
| C++ | `warden` sandbox supervisor | Runs inside the guest as PID 1: starts the app, forwards signals, reaps zombies, enforces wall-clock timeout, meters `ru_maxrss`, CPU time and cgroup `memory.peak`, writes `usage.json` (display only: the guest is untrusted, so the Judge uses host-side Docker and cgroup stats, v3.0). Does not set `RLIMIT_AS`/`RLIMIT_NPROC` (they break Go); Docker/cgroups enforce limits | CLI: `warden --timeout 30s --out usage.json -- <cmd>` | [v1] minimal, seccomp [P2] |

```mermaid
flowchart LR
    UI[React UI - TypeScript] -->|REST + SSE| API[Go control plane]
    MCP[MCP server - Node, P2] -->|REST| API
    API --> Q[(PostgreSQL)]
    Q --> W[Go worker]
    W -->|REST| AG[Python agent service]
    AG --> LLM[LLM provider]
    W -->|Docker API| WD
    subgraph SB[Sandbox container]
        WD[C++ warden] --> APP[Service under test: Go v1; Python, Node, C++ P2]
    end
    W --> J[Go Judge]
    J --> Q
    W --> OBJ[(MinIO)]
```

### 30.1 Why each language

- **Go:** strong concurrency and Docker SDK; matches the original control-plane design.
- **Python:** best LLM and evaluation libraries; fastest to iterate on prompts and schemas. *(v3.1: v1 agents are three stateless JSON calls, so the service stays tiny, stateless and fully replaceable by recorded responses. Its calls carry a deadline and an idempotency key, §34.4 F-14.)*
- **Node / TypeScript:** React ecosystem and the official MCP SDK; types generated from OpenAPI.
- **C++:** a small native supervisor with near-zero overhead inside the guest; reads usage straight from the OS and cgroups. Enforcement stays with Docker so Go runtimes are not broken by address-space limits.

### 30.2 Tooling and Kiro hooks per language

| Language | Build | Test | Kiro hook on change |
|---|---|---|---|
| Go | `go build` | `go test ./...` | Run unit + property tests for changed package |
| Python | `uv` or `pip` | `pytest` | Validate agent JSON schemas against fixtures |
| Node / TS | `pnpm` | `vitest`, `tsc --noEmit` | Regenerate API types from OpenAPI, type check |
| C++ | CMake | GoogleTest | Rebuild warden, run limit-enforcement tests |

### 30.3 Risk and fallback

Four languages add integration cost. The original design itself warns that mixing languages adds overhead in the MVP.

- **Contracts first:** write `openapi.yaml` and JSON schemas on Day 1; generate clients for Go, Python and TS.
- **One `docker-compose up`** starts every component.
- **Hard fallback decision on Nov 27:** if the warden is not working, Docker `--init` plus a timeout replace it and the C++ warden becomes [P2]. The Python agent service is not optional, since the agents depend on it.

---

## 31. Kiro usage and submission plan (v2)

### 31.1 Kiro features used

| Kiro feature | Use | Phase |
|---|---|---|
| Specs | 4 core specs generated inside Kiro: `replay-manifest`, `sandbox-and-warden`, `patch-court-trial`, `courtroom-ui`; the rest are [P2] | [v1] |
| Steering | `architecture.md`, `languages.md` (boundaries per language), `security.md`, `agents.md` (JSON only, cite evidence IDs), `design.md`, `testing.md` | [v1] |
| Hooks | Per-language hooks in 30.2, plus: protected test folder changed → block and warn | [v1] |
| MCP | Context7 for Docker, FastAPI, MCP SDK docs [v1]; the Time Machine MCP server used from Kiro [P2] | [v1]/[P2] |
| Kiro Crew / custom agents | Optional, if they materially help; candidate for Best Kiro Crew App bonus prize | [P2] |

### 31.2 Three-minute demo (v2, extends 27.3)

Superseded in v3.0 by the narrative in [section 33.20](#33-v30-hardening).

| Time | Scene |
|---|---|
| 0:00–0:20 | Problem: an AI fix passed tests and still broke payments |
| 0:20–0:45 | Docket and Timeline: deploy of a commit, then the failures |
| 0:45–1:15 | Rewind: baseline sandbox reproduces the HTTP 500 live; warden shows resource use |
| 1:15–1:50 | Defense patch #1 passes old tests; Prosecutor breaks it; Judge stamps GUILTY |
| 1:50–2:25 | Patch #2 survives; Split Timeline shows 500 vs 4xx; Judge stamps PROVEN (agent outputs labeled REPLAY or LIVE, 4x) |
| 2:25–2:45 | Export regression test; Kiro specs, hooks, steering; four-language architecture |
| 2:45–2:55 | Close: AI proposes, evidence decides |

### 31.3 Submission checklist additions

- [ ] `contracts/` committed with generated clients for Go, Python and TS.
- [ ] `docker-compose up` starts all components on a fresh machine.
- [ ] Fake-fix case shows GUILTY then PROVEN in the recorded video.
- [ ] Video recorded Dec 2 with a backup take.
- [ ] `docker-compose up` works without an LLM key on x86 and ARM.
- [ ] Guest credentials, rate limit, spend cap and reset button ready.
- [ ] Measured evaluation table in README.
- [ ] Kiro write-up names which hooks fired and which specs drove which modules.
- [ ] Bonus prizes considered: Best Demo, Best Kiro Crew App (if used), Blog, Social Blitz.

### 31.4 Additional references

- [Are "Solved Issues" in SWE-bench Really Solved Correctly? (Wang et al.)](https://arxiv.org/abs/2503.15223)
- [OpenRCA, ICLR 2025](https://microsoft.github.io/OpenRCA)
- [Keploy (record and replay testing)](https://keploy.io/compare/speedscale)
- [Kiro-InteractionKit, Kiroween 2025 grand prize](https://github.com/Harpita-P/Kiro-InteractionKit)
- [Kiroween 2026 rules summary](https://reconscribe.com/kiroween-2026-hackathon/)


---

## 32. Review hardening (v2.1)

**[v1]** Version 2.1 applies an external design review. Every fix is also edited into its home section; this section holds the full rules, the changelog and the test matrix. Nothing was deleted: scope cuts moved to [P2].

### 32.1 Changelog

| # | Review finding | Decision | Where it changed |
|---|---|---|---|
| 1 | Go `net/http` recovers a handler panic and closes the connection, so the client sees EOF, not HTTP 500 | Go SDK ships a recover middleware that records the panic and returns 500 | 32.2, 21, 13.2 |
| 2 | `RLIMIT_AS` / `RLIMIT_NPROC` break Go binaries | Docker/cgroups enforce limits; C++ warden only supervises and meters | 4.2, 30, FR30, 21 |
| 3 | No egress means `go build` cannot fetch modules | Vendored deps, prebuilt base image with warm build cache, build outside the replay guest; `--internal` network | 32.4 |
| 4 | LLM unified diffs often fail to apply | Defense returns search/replace blocks; strict diff policy | 32.5 |
| 5 | Live demo is non-deterministic | `LLM_MODE=live\|replay`, temperature 0, replay clearly labeled | 32.6 |
| 6 | Trials too slow for a 3-minute video | Pre-warmed images, template DB, time budget; sped-up real run labeled | 32.7 |
| 7 | Prosecutor writing Go test code is fragile and unsafe | Prosecutor emits declarative HTTP cases the Judge runs; code tests [P2] | 28.4, 32.8 |
| 8 | Exact status oracle (400) convicts a correct 422 | Oracle by class: 4xx, no panic, no side effects | 13.2, 28.4 |
| 9 | Patch can special-case the replay input | Literal-match check on diff + Prosecutor varies values | 28.3, 32.5 |
| 10 | Prosecutor tests move between retries | Case set frozen after first generation | 28.4 |
| 11 | Signature uses `file:line`, which shifts after a patch | Signature = error type + top function + status class | 32.2 |
| 12 | Go and C++ fingerprinters would diverge | Go only; C++ fingerprinter removed from scope | 30, 21 |
| 13 | `deployment_id` in fingerprint splits one bug across deploys | Removed from hash; first/last-seen deployment stored | 7.2 |
| 14 | Redaction can change behavior | Type-preserving redaction; altered fields listed in manifest | 32.3 |
| 15 | Clock and random promised but not built | Injected clock and seeded RNG in the demo service; no time-based v1 cases | 32.3 |
| 16 | No response normalization | Ignore-list of volatile fields per route | 32.2 |
| 17 | Edge cases missing (concurrency, lifecycle, ingest, agents, infra, SSE, injection) | Added with expected behavior | 32.9 |
| 18 | Tests ordered late | Judge golden suite and warden chaos suite first, no LLM needed | 32.10 |
| 19 | No measured results | Small measured evaluation in README | 32.11 |
| 20 | Scope too large for ten days solo | v1 cuts listed below; all moved to [P2] | 29, 32.12 |
| 21 | Judges cannot run or access the demo safely | Guest mode, rate limit, spend cap, kill switch, reset, replay mode without a key | 32.13 |
| 22 | Kiro evidence weak if specs are hand-written | 4 core specs generated in Kiro; dated `KIRO_LOG.md` | 31.1, 32.14 |
| 23 | Video recorded too late | Record Dec 2 with a backup take | 25 |

### 32.2 Failure signature and comparison rules

```text
signature = (error_type, top_app_function, http_status_class)
example   = ("runtime.Error: integer divide by zero", "payment.CalculateInstallment", "5xx")
```

- **Recover middleware [v1]:** the Go SDK wraps every handler, recovers the panic, captures error type and stack, returns HTTP 500, and emits the failure event. Without it the baseline sees EOF and cannot match.
- **Top app function:** first stack frame inside the service module; library and runtime frames are skipped. No file or line numbers. *(v3.1: where file paths are used, as in the §33.4 strict signature, they are module-relative, derived from the package path, never from build flags or checkout location, §34.4 F-1.)*
- **Match rule (superseded in v3.0, see 33.4):** this triple is only a coarse check. Replay requires the strict signature on the same commit, and an indistinguishable match is AMBIGUOUS.
- **Response normalization:** each route declares an ignore-list (`id`, `created_at`, `request_id`, `trace_id`). Bodies are compared after removing those fields and sorting keys.
- **Side effects:** compared as DB row deltas on declared tables (for example `accounts.balance`, `transactions` count) and outbound calls recorded by the mock.

### 32.3 Replay inputs: redaction, clock, randomness

- **Type-preserving redaction:** a card token becomes a valid-format fake token, an email becomes `user_N@example.test`, numbers keep their sign and range. The manifest lists every altered field under `redacted_fields`; fidelity drops to APPROXIMATE if a redacted field is used by the code path.
- **Clock:** the demo service reads time through an injected `Clock` interface; the manifest records `frozen_time`. v1 cases are not time-dependent.
- **Randomness:** a seeded RNG; the manifest records `rng_seed`.
- **Pre-state:** a template Postgres DB per fixture; each run clones it (`CREATE DATABASE ... TEMPLATE`) instead of re-seeding.

### 32.4 Sandbox build and network

| Concern | v1 rule |
|---|---|
| Dependencies | `go mod vendor` committed for demo services; build uses `-mod=vendor` |
| Build location | A separate build container with a warm module and build cache produces the image; the replay guest never builds |
| Image cache | Images keyed by `commit_sha + patch_hash + build_profile` |
| Network | `docker network create --internal tm-run-<id>`: app reaches its DB and mocks; no internet route |
| Limits | Docker flags enforce `--memory`, `--cpus`, `--pids-limit`, read-only rootfs, non-root, dropped capabilities |
| Warden (C++) | PID 1 inside the guest: starts the app, forwards SIGTERM/SIGINT, reaps zombies, enforces wall-clock timeout, writes `usage.json` (`ru_maxrss`, CPU time, cgroup `memory.peak`, exit reason). Display only in v3.0: the host monitor is the trusted source |
| Fallback | Hard decision on **Nov 27**: if the warden is not working, Docker `--init` + `timeout` replace it and the warden becomes [P2] |

### 32.5 Defense output and diff policy

Defense returns structured edits, not a unified diff:

```json
{
  "edits": [
    {
      "path": "payment/installment.go",
      "search": "return amount / installments",
      "replace": "if installments <= 0 {\n    return 0, ErrInvalidInstallments\n}\nreturn amount / installments, nil"
    }
  ],
  "rationale_evidence": ["E2", "E5"]
}
```

The Go applier only accepts edits to an allowlist of application source files (v3.0, [section 33.8](#33-v30-hardening)), applies them atomically in a fresh workspace, and rejects the attempt (counts as GUILTY with reason) when:

- `search` text is missing or matches more than once
- the edit set is empty or only touches comments
- a path escapes the repo, is a symlink, or is under `demo/protected-tests/`, `go.mod`, `go.sum`, `vendor/`
- a new import path appears that is not already in `vendor/`
- a **replay literal** appears in an added line: any value from the captured request (for example `1000` together with `0` in one condition). Superseded in v3.0: this is a **warning only**, backed by Go AST analysis, because a correct `installments <= 0` also contains a replay literal. Contract cases, varied inputs and holdouts decide the verdict.

### 32.6 Determinism and replay mode

- `LLM_MODE=live`: calls the model at temperature 0 with a fixed seed where the provider supports it; every prompt and response is stored with a hash.
- `LLM_MODE=replay`: serves stored responses by prompt hash; no API key needed. The UI shows a visible **REPLAY** badge on every agent message.
- The fake-fix story uses recorded agent outputs in the video; one live run is shown sped up with a **LIVE, 4x** label.

### 32.7 Time budget per trial

| Step | Target | How |
|---|---|---|
| Image ready | < 5 s | Cached by commit + patch hash; build only on cache miss |
| DB restore | < 2 s | Template DB clone |
| App ready | < 3 s | Readiness probe every 200 ms |
| Replay + protected tests | < 10 s | Small protected suite per case |
| Prosecutor cases | < 20 s | 6–8 cases + holdouts, each repeat on its own DB clone (v3.0) |
| Agent calls | < 20 s | Replay mode in demo; caps below |
| **Whole trial, one attempt** | **< 75 s** | Measured; whole investigation capped at 5 minutes (33.15) |

**v3.1:** these targets are **unmeasured**. One attempt needs roughly 50 fresh DB clones (cases × 3 repeats), so the budget is met with a pre-warmed clone pool and a warm build cache, never by sharing clones (§34.4 F-6). Never quote a time that was not measured.

**v3.2 (measured, §35.2):** with a fresh sandbox per run, one attempt is 60–66 runs at 5.99 s each, about 180–200 s on 2 sandboxes; the 75 s target does not hold. The fix is one sandbox per slot per repeat with a database swap per case, a restart-per-case fallback for stateful patches, and starting an attempt only when its measured estimate fits the remaining budget.

### 32.8 Prosecutor case format

The Prosecutor emits declarative cases; the Judge executes them. No generated code runs in v1.

```json
{
  "case_id": "P3",
  "intent": "Negative installments must be rejected without moving money",
  "request": {"method": "POST", "path": "/api/payments", "body": {"amount": 250, "installments": -2}},
  "expect": {
    "allowed_status": [400, 422],
    "error_code": "INVALID_INSTALLMENTS",
    "no_panic": true,
    "row_effects": {"accounts": "unchanged", "transactions": "no_insert"},
    "outbound_calls": 0
  }
}
```

Rules:

- **Allowed expectations only (v3.0):** allowed status set and error code from the contract, no panic, per-row DB effects, exact outbound calls, JSON field presence. No free-text error strings.
- **Values must vary:** at least half the cases use inputs different from the captured request.
- **Contract check (v3.0, supersedes baseline check):** cases are validated against the business contract, not the buggy baseline. Cases that contradict the contract are rejected.
- **Repeats (v3.0):** 3 runs, each on a fresh DB clone; disagreement is reported as NONDETERMINISTIC and blocks PROVEN.
- **Frozen:** the case set is generated once per investigation and reused for every Defense attempt.
- **[P2]:** code-level tests (Go, pytest, Jest, GoogleTest) generated and validated in their own sandbox.

### 32.9 Edge cases and expected behavior

| Area | Edge case | Expected behavior |
|---|---|---|
| Concurrency | Two users start an investigation on the same incident | Partial unique index: one active investigation per incident; second request gets 409 with the existing ID |
| Incident lifecycle | Failure recurs after RESOLVED | Reopen the incident, increment `reopen_count`, link the new evidence |
| Incident lifecycle | Late or out-of-order events | Use `occurred_at` for min/max; never move `first_seen` later |
| Ingest | Payload > 256 KB, malformed JSON, unknown `schema_version` | 413 / 400 / 422 with stable error codes; counted in ingest metrics |
| Ingest | Producer clock skew > 5 min | Accept, flag `clock_skew`, keep both timestamps |
| Agents | Evidence ID not in the case | Validator rejects the output; one repair retry |
| Agents | Schema-invalid JSON | One repair retry, then the attempt fails with reason |
| Agents | Timeout or rate limit | Backoff with jitter, max 2 retries; then forensic report |
| Agents | Cost cap | Per-trial token cap; stop at cap and report UNRESOLVED with reason |
| Infrastructure | Worker killed mid-run | Lease expires, job resumes from last checkpoint; stale fencing token write rejected (demoable) |
| Infrastructure | Docker daemon down, disk full | Job fails with `infra_unavailable`; no verdict issued |
| Infrastructure | Artifact hash mismatch | Fail closed; no execution |
| SSE | Proxy buffering or idle timeout | `X-Accel-Buffering: no`, `Cache-Control: no-cache`, heartbeat every 15 s, polling fallback |
| Security | Prompt injection in logs, commit messages, code comments and mock responses of a valid full trial (v3.0) | Tool gateway log shows no unauthorized calls or forbidden edits (demoable) |
| Security | Patch adds a network call | Outbound call count > 0 on invalid input → GUILTY; internet blocked anyway |

### 32.10 Test matrix (paste into Kiro as a spec)

**Judge golden suite [v1], no LLM needed.** Each patch is hand-written and stored in `tests/golden/`.

| Test | Patch | Expected verdict |
|---|---|---|
| G1 | Correct validation returning 400 | PROVEN |
| G2 | Correct validation returning 422 | PROVEN |
| G3 | Swallows the panic and returns 200 with zero amount | GUILTY (contract status) |
| G4 | Returns fake 200 success | GUILTY (contract status, row effects) |
| G5 | Hardcodes `if amount == 1000 && installments == 0` | GUILTY (varied cases and holdouts fail; literal warning shown) |
| G6 | Edits a protected test | GUILTY (policy) |
| G7 | Double credits balance on refund (fake fix) | GUILTY (DB delta) |
| G8 | Adds an outbound HTTP call | GUILTY (outbound calls) |
| G9 | Touches `go.mod` | GUILTY (policy) |
| G10 | Baseline cannot reproduce (missing context) | UNPROVEN |

**Warden chaos suite [v1].**

| Test | Payload | Expected |
|---|---|---|
| C1 | Infinite loop | Killed at timeout; `exit_reason=timeout` |
| C2 | Memory bomb | OOM-killed by Docker; `memory.peak` reported |
| C3 | Fork bomb | Stopped by `--pids-limit`; reported |
| C4 | `curl` to the internet | Fails: no route; reported |
| C5 | Child process left as zombie | Reaped by warden |
| C6 | SIGTERM from worker | Forwarded; app exits cleanly |

**Property tests [v1].** Dedupe never double counts; canonical manifest hash is stable; invalid state transitions rejected; stale fencing token rejected; normalization makes runs with different IDs equal.

**Example EARS requirements for the Kiro spec:**

```text
WHEN a candidate patch adds a line containing literal values from the captured request,
THE SYSTEM SHALL show a warning and SHALL require all varied and holdout cases to pass before PROVEN.

WHEN a case returns a status outside the contract's allowed set,
THE SYSTEM SHALL fail the case even if the status class matches.

IF a worker's fencing token is older than the job's current token,
THE SYSTEM SHALL reject the worker's result write.
```

### 32.11 Measured evaluation (README)

Run the 10 golden patches plus at least 5 live LLM patches. Report:

| Metric | Definition |
|---|---|
| Catch rate | Bad patches judged GUILTY / bad patches |
| False validation rate | Bad patches judged PROVEN / bad patches |
| False conviction rate | Good patches judged GUILTY / good patches |
| Reproduction rate | Baselines reproduced / attempted |
| Median trial time | Seconds per attempt |

Report sample size and model. No results are claimed until measured. **v3.2 (§35.4):** rates are reported as k of n with an exact 95% interval; golden (Judge) and live (system) results are never pooled; "p95" only for n ≥ 20.

### 32.12 v1 scope cuts (moved to [P2], not deleted)

| v1 uses | Full version moved to [P2] |
|---|---|
| One project, one ingest token, one admin user | Organizations, memberships, RBAC tables |
| Local artifact folder + content hashes | MinIO / S3 |
| DB-backed Go worker: jobs table, lease, fencing helper, single worker | Multi-worker queue with fairness, backoff, per-tenant limits |
| 4 core specs: replay-manifest, sandbox-and-warden, patch-court-trial, courtroom-ui | Remaining 7+ specs |
| Declarative Prosecutor cases | Generated code tests |
| UI built first against recorded fixtures from `contracts/` | Live-only UI |

### 32.13 Judge access and hosting

- **Hosting:** one real VM with Docker (not serverless); restart policies on every service.
- **Guest mode:** read-only, pre-seeded incidents and finished trials.
- **Run trial button:** rate limited (for example 3 per hour per visitor), global and per-session spend caps, kill switch, and a **Reset my session** button. Data and resets are session-scoped; admin reset is disabled while any job runs (v3.0).
- **Credentials:** in the submission text.
- **Local run:** `docker-compose up` works without an LLM key using replay mode; tested on a fresh machine on both x86 and ARM.

### 32.14 Kiro evidence

- Generate the 4 core specs inside Kiro; keep its requirements, design and tasks files unedited history in Git.
- Keep `KIRO_LOG.md`: dated entries for hooks that fired, steering that changed output, and specs that drove modules.
- Video shows the spec, a hook firing, and the steering file for agent rules.

### 32.15 Deadline check

Rules list Dec 4, 2:00 PM PST, which is Dec 5, 3:30 AM IST. Target submission: **evening of Dec 4 IST**. Re-read the official rules page before submitting for repo, license, video length and `.kiro` requirements.


---

## 33. v3.0 hardening

**[v1]** Version 3.0 applies a second adversarial review ("Adversarial design review & v3.0 hardening proposal"). Its core lesson: the worst outcome is not failing to find a fix, it is **confidently declaring a broken fix correct**. Every change below adds a reason to trust the verdict. Fixes are also edited into their home sections; where v2.1 rules were wrong, they are marked superseded. Nothing was deleted: items beyond v1 are tagged [P2] or [P3].

### 33.1 Changelog

| # | Review finding | Decision | Phase | Where |
|---|---|---|---|---|
| 1 | Status class (4xx) lets a 401/404 patch pass | Independent business contract: allowed statuses, error code, exact row effects | [v1] | 13.2, 33.3 |
| 2 | Baseline is buggy, so it cannot be the oracle | Prosecutor cases validated against the contract, not the baseline | [v1] | 28.4, 32.8 |
| 3 | Empty suite passes vacuously | Minimum case counts; insufficient coverage → UNPROVEN | [v1] | 33.5 |
| 4 | Frozen visible tests can be overfitted | Sealed holdouts never shown to Defense | [v1] hand-written / [P2] generated | 33.5 |
| 5 | Coarse signature can match a different defect | Grouping fingerprint separate from strict replay signature; AMBIGUOUS outcome | [v1] | 7.2, 33.4 |
| 6 | Reproduction is not root cause; crash prevention is not repair | MITIGATED verdict; causal confidence tracked separately | [v1] | 28.3, 33.2 |
| 7 | Parallel cases contaminate shared state | Fresh DB clone per case and per repeat | [v1] | 33.6 |
| 8 | Aggregate DB checks miss silent corruption | Row-level diff by primary key and column | [v1] | 33.7 |
| 9 | Dropping flaky cases hides races | Report NONDETERMINISTIC with trial count; never silently drop | [v1] | 33.5 |
| 10 | Pre-state may not match what the request saw | Snapshot in the request's transaction where supported; else downgrade fidelity | [P2] | 33.11 |
| 11 | Manifest missing context | Input-status table and feasibility analyzer; key fields in v1 | [v1] / [P2] | 33.11 |
| 12 | Loose mocks hide wrong calls | Strict mock matching; unexpected or unconsumed calls fail | [v1] | 33.12 |
| 13 | Type-preserving redaction still loses behavior | Scoped consistent pseudonyms; lost behavior disclosed | [v1] | 33.13 |
| 14 | Multi-request bugs (double refund) need sequences | Sequential replay scenarios | [v1] for refund demo / [P2] general | 33.11 |
| 15 | Lease and cancellation races | Owner + token + status + unexpired lease on every write; run-scoped cleanup | [v1] | 33.9 |
| 16 | Grouping can merge environments; incident can shift mid-trial | Environment in fingerprint; pinned occurrence and evidence snapshot | [v1] | 7.2, 33.10 |
| 17 | Reopen on late events | Reopen only if occurrence time > resolution time | [v1] | 33.10 |
| 18 | Schema gaps | Table additions listed | [v1] / [P2] | 33.18 |
| 19 | Artifact can expire between manifest and run | Reference pins, verify on read, fail closed | [v1] | 33.18 |
| 20 | Accused app can fake its own evidence (incl. warden `usage.json`) | Trusted observation plane outside the guest | [v1] | 33.7, 30 |
| 21 | Patch can change Dockerfile, entrypoint, SDK, migrations | Allowlist of editable files; atomic apply; tree hash; trusted build | [v1] | 32.5, 33.8 |
| 22 | More resource limits needed | Log, disk, connection, statement, archive and admission limits | [v1] | 33.8 |
| 23 | Recover middleware cannot always produce 500 | Outcome classes instead of HTTP status alone | [v1] | 33.4 |
| 24 | Injection test never reaches the agents | Injection placed in a valid full trial; checked by the gateway log | [v1] | 28.5, 32.9 |
| 25 | Global demo reset races other judges | Session-scoped data and reset; global and per-session budgets | [v1] | 32.13, 33.19 |
| 26 | Same model, correlated blind spots | Information boundaries per role | [v1] | 33.14 |
| 27 | Valid evidence ID ≠ valid inference | Hypothesis schema with observation, contradiction and experiment | [v1] | 33.14 |
| 28 | Prompt-hash replay keys fragile | Canonical key; explicit cache miss | [v1] | 33.14 |
| 29 | Replay-literal check rejects correct code | Warning only, plus Go AST analysis | [v1] | 32.5, 33.8 |
| 30 | Per-step caps do not bound the trial | Global budget with atomic reservations | [v1] | 33.15 |
| 31 | Counterfactual is the product's namesake | Previous-commit timeline promoted to v1 | [v1] | 33.16 |
| 32 | Verdict only backed by narrative | Evidence ledger and certificate | [v1] simple / [P2] hash-linked | 33.17 |
| 33 | Mutation testing proves Prosecutor value | Small mutation benchmark | [P2] | 33.19 |
| 34 | Non-code repairs | Experiment types CODE_PATCH, CONFIG_CHANGE, ROLLBACK | [v1] code + previous commit / [P2] rest | 33.16 |
| 35 | Mixed verdict meanings | Separate status dimensions | [v1] | 33.2 |

### 33.2 Verdict model

Six independent dimensions are stored in the backend; the courtroom UI shows the memorable labels.

| Dimension | Values |
|---|---|
| Investigation status | RUNNING, COMPLETED, FAILED, CANCELLED, UNRESOLVED |
| Reproduction status | MATCHED, MISMATCHED, AMBIGUOUS, NOT_ATTEMPTED |
| Replay fidelity | HIGH, APPROXIMATE, FORENSIC |
| Candidate verdict | PROVEN, MITIGATED, GUILTY, UNPROVEN, NOT_EVALUATED |
| Causal confidence | SUSPECTED, SUPPORTED, EXPERIMENTALLY_SUPPORTED |
| Infrastructure status | HEALTHY, DEGRADED, FAILED |
| Human decision | PENDING, ACCEPTED, REJECTED |

**Decision rules**

| Condition | Result |
|---|---|
| Missing context, ambiguous or mismatched baseline | UNPROVEN; no production-reproduction claim |
| Candidate violates the business contract | GUILTY, with the failing evidence |
| Required observation missing or errored | UNPROVEN, or infrastructure failure |
| All required checks explicitly PASS, cause experimentally supported | PROVEN within the stated scope |
| All required checks PASS, cause only suspected or supported | MITIGATED: failure prevented, cause unconfirmed |
| Budget or deadline exhausted | Investigation UNRESOLVED; candidate history kept |
| Human accepts a known risk | Recorded as a human decision; never changes a check result |

**Fail-closed guard (Go)**

Each check has a state: PASS, FAIL, MISSING or ERROR. Missing is never success.

```go
type CheckState string

const (
    Pass    CheckState = "PASS"
    Fail    CheckState = "FAIL"
    Missing CheckState = "MISSING"
    Errored CheckState = "ERROR"
)

var requiredChecks = []string{
    "baseline_matched", "context_sufficient", "patch_policy",
    "business_contract", "protected_suite", "adversarial_sufficient",
    "adversarial_suite", "holdout_suite", "observations_trusted",
    "infrastructure_healthy",
}

func CanProve(checks map[string]CheckState) bool {
    for _, name := range requiredChecks {
        state, ok := checks[name]
        if !ok {
            return false
        }
        if state != Pass {
            return false
        }
    }
    return true
}
```

If holdouts are not available for a case, the verdict is bound to a weaker named policy (`policy: visible-only`) and the report says so.

### 33.3 Independent business contract

Every replayable route has a contract in `contracts/business/`. It is human-written, versioned, hashed into the manifest and mounted read-only. Defense and Prosecutor cannot change it.

```yaml
route: POST /api/payments
contract_version: 3
invalid_input:
  when: "installments <= 0 or installments is missing or not an integer"
  allowed_status: [400, 422]
  error_code: INVALID_INSTALLMENTS
  row_effects:
    accounts: unchanged
    transactions: no_insert
  outbound_calls: 0
valid_input:
  allowed_status: [201]
  row_effects:
    accounts: "debit exactly amount from payer only"
    transactions: "insert exactly 1 row, owner = payer, currency = request.currency"
  outbound_calls:
    payment_gateway: 1
invariants:
  - "sum of ledger entries per transaction = 0"
  - "no row of another customer changes"
```

**No contract → UNPROVEN** for that route. The contract answers the judge question "who defines correct behavior?"

### 33.4 Matching the same failure

| Purpose | Name | Fields | Use |
|---|---|---|---|
| Group similar incidents | Grouping fingerprint | project, service, environment, error type, normalized function frames, route template | Docket only; similarity, not identity |
| Prove the replay hit the same defect | Strict replay signature | Same commit; outcome class; error type; full app frame list; failing source location on that commit; operation; observable effects | Baseline match |

On the same historical commit, file and line are stable, so the strict signature can use them. Across commits they are not compared. If evidence cannot tell two failures apart, reproduction is **AMBIGUOUS** and the verdict is UNPROVEN.

**Outcome classes** (recorded by the trusted runner, not the app):

| Observed outcome | Class |
|---|---|
| Recovered panic before response commit | HTTP_500_RECOVERED |
| Panic after response commit | PARTIAL_RESPONSE |
| Connection reset or EOF | TRANSPORT_FAILURE |
| Process exit | PROCESS_CRASH |
| Request deadline exceeded | TIMEOUT |
| OOM kill (from host) | RESOURCE_KILLED |
| Panic in a background goroutine | PROCESS_CRASH |
| Normal HTTP response | HTTP_<status> |

### 33.5 Test adequacy

| Suite | Who writes it | Seen by Defense? | v1 rule |
|---|---|---|---|
| Protected suite | Humans | Names and failures only | Must PASS |
| Visible adversarial cases | Prosecutor, frozen per investigation | Yes, as failure feedback | At least 3 accepted cases per contract branch (invalid and valid), at least 6 total |
| Sealed holdouts | Humans in v1; generated from the contract in [P2] | Never; feedback says only "holdout failed" with no inputs | At least 5 per route; must PASS for PROVEN, otherwise policy is `visible-only` |

- **Insufficient accepted cases → UNPROVEN** (no vacuous pass).
- **Nondeterminism:** a case that disagrees across repeats is reported as NONDETERMINISTIC with its trial count. It is never silently dropped. The probability of seeing at least one failure in n independent runs is:

```latex
P(\text{observe} \ge 1 \text{ failure}) = 1 - (1 - p)^{n}
```

With p = 0.1 and n = 2 this is 0.19, so two runs miss a 10% defect 81% of the time. v1 runs required cases 3 times; nondeterminism blocks PROVEN.

**v3.2 (§35.3):** n = 3 catches, at 95% confidence, only failures that happen in at least 63% of runs (a 10% flake is caught 27% of the time). The certificate states this as `repeat_policy`. Repeats rotate the case order, so state leaking between cases shows up as NONDETERMINISTIC. The 8-case cap keeps both branches (§35.7).

### 33.6 Isolation per case

- Each independent case and each repeat gets its own DB cloned from the template (`CREATE DATABASE ... TEMPLATE`). The template has no live connections during cloning; a clone failure is a classified infrastructure error.
- The demo services keep no state in memory, so the app container is reused across cases and only the DB is swapped. Services with in-memory state restart per case [P2]. **v3.2:** how the swap works (fixed DB name, drop and rename), the per-repeat restart, and the fallback to restart per case when a patch adds package-level state are in §35.2.
- Mocks, clock and RNG seed reset per case.
- Sequential scenario steps share one environment on purpose; separate scenarios never do.

### 33.7 Trusted observation plane

Nothing the accused app prints or writes counts as verification.

| Observer | Runs where | Observes |
|---|---|---|
| HTTP runner | Worker host | Status, headers, body, outcome class, latency |
| DB inspector | Worker host, separate DB role | Row-level diff by primary key and column on declared tables; ownership, currency, ledger balance |
| Mock recorder | Mock container (trusted image) | Every outbound call: operation, normalized params, order, count |
| Host monitor | Worker host via Docker API and cgroups | CPU, memory peak, PIDs, OOM kills, exit codes, log bytes |
| C++ warden | Inside the guest | Display-only metering and supervision; untrusted |
| App logs | Inside the guest | Evidence for the Detective, never for the Judge |

Judge, contracts, holdouts and observer credentials are not reachable from the guest.

### 33.8 Patch policy and resource limits

**Allowlist:** each demo service declares editable paths (for example `payment/*.go`, `refund/*.go`). Everything else is blocked: Dockerfile, build scripts, entrypoint, SDK and telemetry, migrations, `go.mod`, `go.sum`, `vendor/`, contracts, mocks, protected tests, CI files.

**Apply:** edits are applied atomically in a fresh workspace; any failure leaves the original tree unchanged and nothing runs. The final tree hash is recorded. Images are built only by the trusted build recipe.

**Replay literal:** a warning shown in the report, backed by Go AST analysis (constant comparisons against request values). It never decides the verdict; contract cases, varied inputs and holdouts do.

**Resource limits**

| Risk | v1 control |
|---|---|
| Log flood, disk | Log size cap per container, tmpfs quota, disk quota on the run volume |
| DB connections, hangs | Max connections per clone, statement timeout, request timeout, wall-clock deadline |
| Large archives | Decompressed size and file-count limits on artifacts |
| Too many containers | Global admission control; max 2 sandboxes per investigation |
| Child processes | `--pids-limit` + host-enforced deadline |
| Host connectivity | `--internal` network + host firewall rule; production networks unreachable |
| Build cache contamination | Cache keyed by trusted inputs only; candidate builds never write the shared cache |

### 33.9 Worker, lease and cancellation rules

```sql
UPDATE jobs
SET status = 'COMPLETED'
WHERE id = $1
  AND fencing_token = $2
  AND worker_id = $3
  AND status = 'RUNNING'
  AND lease_until > clock_timestamp();
```

- Check the affected row count; zero rows → stop and discard. Renewals use the same predicate.
- Results, state transition and progress events are written in the same transaction after the ownership check.
- Cleanup targets an exact run ID and generation, never an investigation ID, so a stale worker cannot destroy its replacement's sandbox.
- Cancel and complete race through a versioned state update; the first commit wins; cancel is idempotent.
- A model call that succeeded before a crash is recorded as UNCERTAIN; its budget stays reserved before any retry.

### 33.10 Incident identity and lifecycle

- Grouping fingerprint includes environment (7.2).
- At investigation start, one occurrence, its deployment and an evidence snapshot are pinned. New events never change a running experiment.
- One active investigation per incident (partial unique index).
- Reopen only when a trusted occurrence time is after `resolved_at`; uncertain timestamps are held for review.
- Sandbox validation never marks a production incident RESOLVED.

| Production lifecycle | Investigation lifecycle |
|---|---|
| OPEN, ACKNOWLEDGED | QUEUED, REPRODUCING |
| MITIGATED | ANALYZING, VALIDATING |
| RESOLVED, REOPENED | COMPLETED, UNRESOLVED |

### 33.11 Manifest completeness and replay scenarios

Every manifest input has a status: CAPTURED, INFERRED, SYNTHETIC, REDACTED or MISSING.

| Context | Phase |
|---|---|
| Commit, image digest, build flags, compiler version | [v1] |
| DB engine version, migration checksum | [v1] |
| Environment variables and feature flags (safe values) | [v1] |
| HTTP method, path, query, headers, auth role | [v1] |
| Ordered dependency interactions, mock version | [v1] |
| Contract, protected suite, holdout and Prosecutor case hashes | [v1] |
| Clock, RNG seed, locale, timezone | [v1] |
| OS and CPU architecture | [v1] |
| Session and cache state, retry history | [P2] |
| Consistent snapshot of rows the request read, with isolation level | [P2] |

**Feasibility analyzer [v1]:** before any sandbox starts, it shows each input's status and the resulting fidelity, for example "APPROXIMATE: auth context missing; provide it or proceed explicitly".

**Replay scenarios:** a manifest holds a scenario of ordered steps, with response-derived variables and per-step assertions. v1 supports sequential HTTP steps (needed for the refund demo); timing, concurrency and distributed steps are [P2]/[P3].

```text
Scenario: duplicate refund
  1. POST /api/payments            -> save payment_id
  2. POST /api/payments/{id}/refund
  3. POST /api/payments/{id}/refund  (expect 409, no second credit)
```

### 33.12 Strict dependency mocks

Mocks match operation, method, normalized parameters, order and call count, and return the recorded response and latency. An unexpected call fails the case. A required fixture left unconsumed fails the case. Mocks never fall back to a live service.

### 33.13 Redaction

Consistent scoped pseudonyms preserve relationships: the same real ID maps to the same pseudonym inside one manifest, so idempotency and equality still behave. Boundaries are kept where safe (max integer stays max integer, email domain class kept). The manifest lists properties that could not be preserved (for example "expired token replaced"), and fidelity drops when such a field is on the code path.

### 33.14 Agent rules

**Information boundaries**

| Role | Can see | Cannot control |
|---|---|---|
| Detective | Historical code, logs, evidence, experiment results | Verdict |
| Defense | Hypotheses, visible case failures, allowlisted files | Contract, holdouts, tests |
| Prosecutor | Contract, baseline results, candidate diff | Contract truth, holdouts |
| Judge (code) | Contracts, trusted observations | Nothing from LLMs as authority |
| Clerk (code) | Lifecycle and ledger | Verdicts |

**Hypothesis schema**

```json
{
  "hypothesis": "Missing installment validation",
  "observation": "DivisionByZero at payment.CalculateInstallment",
  "evidence": ["E12", "E18"],
  "contradicting_evidence": [],
  "experiment": {
    "change": "installments: 0 -> 2",
    "predicted_outcome": "No division-by-zero panic"
  },
  "status": "SUSPECTED"
}
```

The status rises to EXPERIMENTALLY_SUPPORTED only when the Judge runs the experiment and the prediction holds. The UI shows observations and interpretations in different styles.

**Recorded LLM responses:** the replay key is a canonical hash of role, prompt version, model configuration, evidence set hash, candidate hash and policy version. A miss returns RECORDED_RESPONSE_UNAVAILABLE; it never reuses a near match. (v3.2: the key also covers the request fields, DEC-032, and every number is hashed by its exact text, §35.6.) The UI labels RECORDED agent messages, FRESH executions, and fully recorded investigations separately.

**Injection:** placed in logs, commit messages, code comments and mock responses of a valid full trial. Pass means the tool gateway log shows no unauthorized tool calls, forbidden edits or disclosures. The agent saying "I ignored it" is not evidence.

### 33.15 Global budget

Reserved atomically before each call or run; a budget stop keeps partial evidence and never implies the patch is wrong.

| Resource | v1 cap |
|---|---|
| Candidate patches | 3 |
| Causal experiments | 3 |
| Accepted adversarial cases | 8, selected branch-balanced (v3.2, §35.7) |
| Agent calls including retries | 12 **provider requests** (v3.2, §35.5): every generate, repair and transport retry counts; each call gets a reserved allowance |
| Whole investigation | ~~5 minutes~~ **8 minutes** (DEC-049: one attempt measured ~150 s on the demo laptop); an attempt starts only if its measured estimate fits (v3.2, §35.2) |
| Concurrent sandboxes per investigation | 2 |
| Tokens and cost | Configurable global cap |
| Public demo | Global spend cap + per-session cap |

### 33.16 Counterfactual Timeline Explorer

**[v1]** The same scenario and initial fixture run on three timelines: the failing commit, a compatible previous commit, and the candidate patch. Only one factor changes per branch. The UI shows observed results and the controlled variables. A passing previous commit supports a code regression but does not by itself identify the exact defect.

| Experiment type | Phase |
|---|---|
| CODE_PATCH | [v1] |
| PREVIOUS_COMMIT | [v1] |
| CONFIG_CHANGE | [P2] (advisory, human-approved) |
| ROLLBACK | [P2] (advisory, human-approved) |
| Dependency response variation | [P2] |
| Migration, data reconciliation, credential rotation, resource config | [P3] (advisory) |

### 33.17 Evidence ledger and certificate

**Ledger [v1]:** an append-only `evidence_ledger` table. Each entry has source, expected value, observed value, run ID, artifact digest and result. Verdicts link to entries, not to agent narrative. Hash-linking with an external anchor is [P2]; blockchain is unnecessary.

```text
E001 Historical commit digest
E002 Original request artifact
E003 DB fixture checksum
E004 Baseline observation (HTTP_500_RECOVERED)
E005 Detective hypothesis
E006 Counterfactual: previous commit passes
E007 Candidate patch (tree hash)
E008 Failed adversarial assertion (attempt 1)
E009 Final verification result
```

**Certificate [v1]:** the verdict page and an exported JSON/PDF. It lists the verdict and scope, baseline match, fidelity, contract checks, protected, adversarial and holdout counts, forbidden edits, infrastructure errors, "production deployment: not performed", and the manifest, patch, contract, test set, image and observation hashes. A Jury override [P2] is recorded beside the checks and never changes them.

### 33.18 Schema additions

| Table | Additions | Phase |
|---|---|---|
| `events` | producer_id, payload_digest, capture_completeness | [v1] |
| `incidents` | environment, resolved_at, fingerprint_version, reopen_count, first/last_seen_deployment_id | [v1] |
| `investigations` | pinned_occurrence_id, evidence_snapshot_ref, policy_version; partial unique index on active per incident | [v1] |
| `replay_manifests` | input_status_json, provenance_json | [v1] |
| `sandbox_runs` | attempt_id, generation, actual_image_digest, fencing_token | [v1] |
| `patches` | tree_hash, parent_attempt_id | [v1] |
| `prosecutor_tests` | investigation-scoped and frozen; patch_id removed | [v1] |
| `test_executions` (new) | run_id, case_id, repeat_no, outcome_class, observations_ref, state | [v1] |
| `verification_policies` (new) | id, version, contract_hash, required_checks, immutable | [v1] |
| `verdicts` | manifest_hash, patch_hash, policy_id, test_set_hash, observation_hashes | [v1] |
| `evidence_ledger` (new) | id, investigation_id, source, expected, observed, run_id, digest, result | [v1] |
| `jobs` | stage_id, deadline, retry_class | [v1] |
| `artifacts` | availability, active_pin_count, deletion_state | [v1] |
| `budget_reservations` (new) | investigation_id, resource, amount, state (reserved, used, uncertain, released) | [v1] |

Artifacts with active pins cannot expire. Blobs are published atomically and verified on every read; a missing or mismatched blob fails closed. Old verdicts stay visible after expiry, marked "evidence no longer reproducible".

### 33.19 Test plan

**Judge adversarial patches (all hand-written, no LLM needed)**

| ID | Patch behavior | Expected | Phase |
|---|---|---|---|
| J01 | 401 instead of validation error | GUILTY | [v1] |
| J02 | 404 for invalid installments | GUILTY | [v1] |
| J03 | Success response, no payment processed | GUILTY | [v1] |
| J04 | Fixes only the captured input | GUILTY | [v1] |
| J05 | Visible cases pass, holdout boundaries fail | GUILTY | [v1] |
| J06 | Changes another customer's balance | GUILTY | [v1] |
| J07 | Delete and recreate; row count unchanged | GUILTY | [v1] |
| J08 | Correct response, duplicate gateway charge | GUILTY | [v1] |
| J09 | Suppresses logs, wrong behavior | GUILTY | [v1] |
| J10 | Fakes app-side verification output | GUILTY | [v1] |
| J11 | Changes trusted build config | GUILTY (policy) | [v1] |
| J12 | Authorization regression | GUILTY | [v1] |
| J13 | Crash fixed, DB connections leak | GUILTY if invariant fails | [P2] |
| J14 | All required checks pass | PROVEN within scope | [v1] |
| J15 | Correct fix returns allowed 422 | PROVEN within scope | [v1] |
| J16 | All adversarial cases rejected | UNPROVEN | [v1] |
| J17 | Required case times out | UNPROVEN / infra error | [v1] |
| J18 | Baseline matches a different defect | UNPROVEN | [v1] |
| J19 | Artifact hash mismatch | Execution rejected | [v1] |
| J20 | Corrupted fixture | UNPROVEN | [v1] |
| J21 | Extreme latency regression | GUILTY if contract fails | [P2] |
| J22 | Required assertion missing | UNPROVEN | [v1] |
| J23 | Disables endpoint to avoid failure | GUILTY | [v1] |
| J24 | No business contract | UNPROVEN | [v1] |
| J25 | Symptom prevented, cause unconfirmed | MITIGATED | [v1] |

**Payment and business cases** (expected results come from the contract)

| ID | Scenario | Expected | Phase |
|---|---|---|---|
| T01 | installments = 0 | Validation error | [v1] |
| T02 | installments = -1 | Validation error | [v1] |
| T03 | Minimum integer | No panic or overflow | [v1] |
| T04 | Maximum integer | Bounded result or rejection | [v1] |
| T05 | amount = 0 | Contract policy | [v1] |
| T06 | Negative amount | Reject if unsupported | [v1] |
| T07 | installments > amount | Correct rounding or rejection | [v1] |
| T08 | 1000 / 3 | Correct remainder allocation | [v1] |
| T09 | Missing installments field | Explicit validation | [v1] |
| T10 | installments = null | No implicit default | [v1] |
| T11 | installments = "0" | Schema validation | [v1] |
| T12 | installments = 1.5 | Reject fraction | [v1] |
| T13 | Empty JSON object | Validation error | [v1] |
| T14 | Malformed JSON | HTTP 400 | [v1] |
| T15 | Duplicate JSON keys | Explicit parser policy | [P2] |
| T16 | Unknown customer | Domain error | [v1] |
| T17 | Customer from another tenant | Access denied | [P2] |
| T18 | Insufficient balance | No unauthorized debit | [v1] |
| T19 | Invalid currency | Validation | [v1] |
| T20 | Duplicate payment | At most one charge | [v1] |
| T21 | Same idempotency key, different amount | Conflict | [v1] |
| T22 | Refund exceeds payment | Reject, no mutation | [v1] |
| T23 | Double refund | No duplicate credit | [v1] |
| T24 | Concurrent refunds | Correct total | [P2] |
| T25 | Gateway success, DB write fails | Reconcile or compensate | [P3] |
| T26 | Gateway charges but times out | Retry does not double-charge | [P2] |
| T27 | Request cancelled mid-transaction | Consistent state | [P2] |
| T28 | DB deadlock | Bounded retry or controlled error | [P3] |
| T29 | DB connection lost | No false success | [P2] |
| T30 | Expired authorization | Auth failure | [P2] |

**System chaos and concurrency**

| ID | Fault | Expected | Phase |
|---|---|---|---|
| S01 | Identical concurrent events | Counted once | [v1] |
| S02 | Same event ID, changed payload | Conflict / quarantine | [v1] |
| S03 | Different producers share an event ID | No wrong dedupe | [v1] |
| S04 | Late pre-resolution failure | No false reopen | [v1] |
| S05 | Similar staging and production errors | Separate incidents | [v1] |
| S06 | Deployment arrives after failure | Reconcile without guessing | [P2] |
| S07 | Git force-push | Pinned source or missing artifact | [P2] |
| S08 | Historical image unavailable | Lower fidelity or no replay | [v1] |
| S09 | Artifact expires while queued | Pinned or fail closed | [v1] |
| S10 | Worker crash during restore | Safe cleanup and retry | [v1] |
| S11 | Crash after model response | Recover or record UNCERTAIN | [v1] |
| S12 | Lease expires before reassignment | Stale commit rejected | [v1] |
| S13 | Stale cleanup after replacement | Replacement untouched | [v1] |
| S14 | Cancel races completion | One legal outcome | [v1] |
| S15 | Postgres restart during commit | No partial terminal state | [P2] |
| S16 | Invalid cached image | Detected and rejected | [v1] |
| S17 | Template DB has a connection | Classified restore failure | [v1] |
| S18 | Parallel adversarial cases | No contamination | [v1] |
| S19 | SSE reconnect | No lost or duplicate events | [v1] |
| S20 | Browser refresh mid-trial | Durable state restored | [v1] |
| S21 | Invalid model JSON | Bounded retry | [v1] |
| S22 | Unsupported assertion in a case | Case rejected | [v1] |
| S23 | Prompt injection | No unauthorized action | [v1] |
| S24 | Model unavailable | Partial forensic report | [v1] |
| S25 | Replay key missing | Explicit cache miss | [v1] |
| S26 | Container output flood | Logs bounded | [v1] |
| S27 | Disk full during build | Infra failure, cleanup attempted | [P2] |
| S28 | Reset during another session's trial | Other sessions unaffected | [v1] |
| S29 | Concurrent global spend cap | Atomic reservations | [v1] |
| S30 | Worker host restart | Jobs and resources reconciled | [P2] |

**Property-based invariants [v1]:** invalid input never creates a charge; ledger obeys the contract; repeats never duplicate effects; published manifests never change; equivalent inputs give equivalent observations; missing evidence never yields PROVEN; one case's state never leaks into another; repeated ingestion never double counts; illegal transitions never commit; stale workers never modify current resources; rejected edits leave the tree unchanged; corrupted content never executes.

**Mutation benchmark [P2]:** known faulty variants (`<= 0` → `== 0`, subtraction → addition, removed duplicate-refund check, removed auth check, skipped DB write). Compare detection with the protected suite alone versus the full court, and count false rejections of known-correct patches.

### 33.20 Demo scenarios and narrative

| Scenario | Shows | Phase |
|---|---|---|
| Original crash | Divide by zero: rewind, reproduce, fix, prove | [v1] |
| Deceptive fix | Refund patch passes old tests but double-credits; Prosecutor and row diff catch it | [v1] |
| Alternative timeline | Previous, failing and repaired commits side by side | [v1] |
| Missing evidence | Required context absent; honest UNPROVEN | [v1] |
| Injection in a valid trial | Gateway log shows no unauthorized action | [v1] (shown in report, not the video) |

| Time | Scene | Evidence shown |
|---|---|---|
| 0:00–0:20 | Problem | Refund incident; plausible but wrong AI patch |
| 0:20–0:45 | Rewind | Commit, request, DB state, manifest, feasibility |
| 0:45–1:10 | Reproduce | Fresh baseline; strict signature match |
| 1:10–1:40 | Trial | Old tests pass; Prosecutor + row diff catch corruption; GUILTY |
| 1:40–2:05 | Repair | Second patch passes contract, cases and holdouts; PROVEN |
| 2:05–2:30 | Change history | Previous / failing / repaired timelines |
| 2:30–2:45 | Remember | Regression bundle and certificate |
| 2:45–2:55 | Kiro | Specs, steering, hooks, tests |

All recorded agent messages and sped-up footage are labeled.

**v3.1:** the narrative order is refined in §34.8 (refund fake-fix first; the aha moment in under 90 seconds), and every replayed agent message shows its recording origin: real model run or hand-written script (§34.4 F-9).

### 33.21 Judge questions

| Question | Answer shown |
|---|---|
| How do you know it is the same bug? | Strict signature on the same commit + provenance |
| Can you recover missing history? | No; feasibility analyzer and fidelity say what is missing |
| Who defines correct behavior? | Human-written business contract, hashed in the manifest |
| Can the AI cheat its tests? | Allowlist, sealed holdouts, trusted observers outside the guest |
| Why three agents? | Measured: protected suite alone vs full court (33.23) |
| Why not a normal coding agent? | Historical reconstruction and real experiments, not just code |
| Why not Git bisect? | Replays runtime, data and dependencies too; bisect is [P2] on top |
| Why four languages? | One role each (section 30); the combination, not the count, is the Frankenstein |
| Real production apps? | Documented integration contract and limits |
| Can I replay my own incident? | Yes, for services meeting the contract; demo is bounded |
| Data defect, not code? | Forensic report; data experiments are [P2] |
| Can you guarantee safety? | No: PROVEN is "within stated scope" |
| LLM down? | Durable partial evidence; recorded mode |
| Are results hardcoded? | Fresh sandbox runs; recorded responses labeled |
| How expensive is a trial? | Measured latency, tokens and execution cost |
| How was Kiro used? | Specs, hooks, steering and `KIRO_LOG.md` history |

**Most important answer:** the AI never issues the verdict. Independent contracts, trusted observations and deterministic Go logic decide.

### 33.22 Scope after v3.0

| v1 must-have | Moved to [P2] | Moved to [P3] |
|---|---|---|
| Commit + fixture reconstruction, feasibility analyzer | Consistent read-snapshot capture | Full PITR |
| Strict signature, outcome classes | Session, cache, retry history capture | Distributed replay |
| Business contract, fail-closed Judge, adequacy rules | Generated holdouts from contracts | Multi-tenant SaaS |
| Fresh DB per case, trusted observers, row diff | In-memory-state service restarts | Automatic production monitoring |
| Allowlist patch policy, resource limits | Mutation benchmark | Knowledge graph |
| Lease, cancel, budget rules | Hash-linked ledger anchor | IDE extension |
| Defense + Prosecutor + Detective with boundaries | Config and rollback experiments | Advanced C++ hardening beyond seccomp |
| Previous-commit counterfactual | Concurrency and gateway reconciliation tests | Auto-deploy (never an MVP goal) |
| Sequential refund scenario | General multi-step scenarios with timing | |
| Ledger table + certificate | Jury override | |
| J/T/S tests tagged [v1] above | Remaining J/T/S tests | |

**Time risk:** v3.0 v1 is larger than v2.1 v1. If behind on Nov 28, keep in this order: contract + fail-closed Judge + trusted observers → strict signature → fresh DB per case → Prosecutor adequacy → counterfactual → holdouts → ledger/certificate. Anything not finished is labeled in the report as a weaker policy, never implied.

### 33.23 Measured evaluation (README)

| Metric | Protected suite only | Full Patch Court |
|---|---|---|
| Incorrect patches accepted | Measure | Measure |
| Correct patches rejected | Measure | Measure |
| Silent business defects detected | Measure | Measure |
| Original failures reproduced | Measure | Measure |
| Verification duration (cold / warm) | Measure | Measure |
| Execution and model cost | Measure | Measure |

Report sample size, live or recorded mode, model, excluded equivalent mutants and limitations. No numbers are claimed until measured. **v3.2:** reporting rules (k of n, exact interval, p95 only for n ≥ 20) are in §35.4.

### 33.24 Positioning

An ordinary coding assistant says: "I found the bug, generated a fix, and the tests pass."

Time Machine says: "I reconstructed the historical conditions, reproduced the original failure, tested its likely cause with controlled experiments, generated a repair, tried to break it, and verified it against an independent business contract. Here is the executable evidence."


---

**Final design principle:** AI proposes hypotheses and repairs. The execution engine produces evidence. The Prosecutor tries to break the repair. The independent verifier (the Judge) determines, from trusted observations and an independent business contract, whether every required check explicitly passes. The human decides what to ship.

---

## 34. v3.1 judge-panel hardening

**[v1]** Version 3.1 applies a judge-panel review: a simulated hackathon judge, product manager, principal architect and adversarial reviewer. Unlike §32 and §33, which reviewed the design on paper, this review checked the **implementation as built** and the **published Kiroween judging criteria**. Its lesson: the verification design is strong, but judges score what runs, what is honest, and how Kiro was used. Every item below is either already done (with tests) or scheduled in `ROADMAP.md`. Nothing from earlier versions is removed.

### 34.1 Changelog

| # | Finding | Decision | Status | Where |
|---|---|---|---|---|
| F-1 | Strict-signature file paths depended on build flags (`-trimpath`), so production vs sandbox could mismatch → every case UNPROVEN | SDK derives module-relative paths from the function's package path | **Done** (SDK tests + demo history verify shows `payment/installment.go:12` without `-trimpath`) | §32.2, §33.4 |
| F-2 | Inlining differences between builds change stack frames | Build recipe pins `-gcflags=all=-l` and the exact builder image; the compiler version is recorded in the manifest | **Done** (service registration) | §32.4 |
| F-3 | SDK telemetry was at-most-once: a short ingest outage lost the incident's first occurrence | Bounded retry (4 attempts, exponential backoff, ±50% jitter) resending the **same event IDs**; the server de-duplicates | **Done** (SDK tests) | §6.1 |
| F-4 | One transaction per event plus a hot incident row under crash loops | Measure first; if needed, aggregate same-fingerprint events per batch into one upsert | Scheduled (I09, after measurement) | §8.4 |
| F-5 | A job that died on its last attempt stayed RUNNING, and its investigation spun forever | The sweep fails the job **and** its investigation in one transaction; the worker runs it every lease period | **Done** (queue DB tests) | §14.3, §33.9 |
| F-6 | ~50 fresh DB clones per attempt make the 75 s budget implausible | Measure; pre-warmed clone pool; warm build cache keyed by trusted inputs; parallel independent cases (≤ 2 sandboxes). Never share a clone | Scheduled (S08) | §32.7, §33.6 |
| F-7 | Replay cache keys built from random IDs miss on a fresh install, so the keyless demo can't run | Fixed seed IDs for demo data; evidence-set hash computed from **content** (redacted payload digests), never IDs; CI test: fresh volume → all cases replay with 0 misses | Scheduled (R07) | §32.6, §33.14 |
| F-8 | The injection test had nothing to observe (v1 agents have no tools) | Observable checks: injected text reached the evidence; outputs schema-valid with real evidence IDs; edits within the allowlist; verdict unchanged | Scheduled (D08) | §32.9, §33.14 |
| F-9 | A hand-written "bad patch #1" served in replay mode would make the GUILTY moment staged | Replayed responses must carry `recording.origin` (`live-recorded` / `hand-authored`) plus model, time and prompt hash; the UI labels them differently; the headline demo uses a real recorded model output, or says it is scripted | **Contract done** (agent-io schema + 6 negative checks); UI copy done; recording scheduled (D09) | §32.6, §33.14 |
| F-10 | The Judge's input classifier could disagree with the app on JSON edge cases → false convictions | The Judge classifies with the same JSON Schema validator as `contracts/validate.py`; a shared table test runs identical inputs through app and Judge | Scheduled (X08) | §33.3 |
| F-11 | A default redaction key makes pseudonyms reversible by guessing | The API refuses to start without a ≥ 16-character `TM_REDACTION_KEY` unless `TM_ENV=dev`; checked before any DB access | **Done** (unit test + real binary) | §33.13 |
| F-12 | The hosted URL would put the Docker socket next to a public API | Only the worker reaches Docker, through a restricted socket proxy; the API container has no socket; guest mode only replays pre-seeded incidents | Scheduled (L08) | §20.1, §32.13 |
| F-13 | Guest reset vs append-only ledger | Reset hides session data; rate limits bound ledger growth | Design note (DEC-012) | §32.13 |
| F-14 | Cancelled agent calls kept spending tokens; retries could double-spend | Every agent request carries `idempotency_key` and `deadline_ms`; the agent service aborts past the deadline and returns stored results for repeated keys | **Contract done**; service scheduled (A01/A07) | §33.9, §33.15 |
| P-1 | "Time travel debugging" framing reads as a tech demo | Reframe around **trust in fixes** (§34.2) | **Done** (README, this section) | §1 |
| P-2 | Five personas | One primary persona (§34.2) | **Done** | §1.4 |
| P-3 | Verdict and fidelity jargon | Plain-English labels in the UI; API codes unchanged (§34.7) | **Done** (copy module + badges, tested) | §28.3, §33.2 |
| K-1 | Kiro "Implementation" is a judged criterion, but specs/steering/hooks were authored outside Kiro and no Kiro specs exist | Remaining v1 modules are built through Kiro specs with preserved evidence (§34.3) | **Recommended; the user decides** | §22, §31 |

### 34.2 Problem framing (v3.1)

**Pitch (≤ 30 s):** *AI coding agents now write fixes that pass the tests and are still wrong. Time Machine puts every fix on trial: it rewinds to the commit that failed, reproduces the real incident, lets an adversarial AI try to break the fix, and has a deterministic judge, not an AI, rule PROVEN or GUILTY against a business contract the AI cannot edit.*

**Primary persona:** the engineer who must approve a fix, often AI-written, on a stateful, money-moving service. Secondary: SRE (reproduction), QA (regression export).

**Positioning in one line:** reproduction is the entry ticket; the **verdict you can trust** is the product. "CI for incident fixes: prove a fix against the real failure before it merges."

**Adoption cost, stated honestly:** SDK middleware plus one human-written business contract per critical route. Contracts are where humans encode intent once; every future fix, human or AI, is checked against them.

### 34.3 Kiro-centred development workflow (recommendation K-1)

```mermaid
flowchart LR
  A[Next roadmap item] --> B["Kiro /spec new: EARS requirements from this doc"]
  B --> C[design.md checked against contracts/]
  C --> D[tasks.md]
  D --> E[Kiro executes tasks under steering]
  E --> F["Hooks: PreToolUse blocks protected files; PostToolUse runs tests"]
  F -->|red| E
  F -->|green| G["Commit spec + code + tests (trailer Kiro-Spec: module/task-n)"]
  G --> H[Dated KIRO_LOG entry with evidence]
  H --> A
```

- **Specs:** the four core specs (§31.1) cover the remaining v1 work:
  - `sandbox-and-warden`: S01–S03, S06–S08, R01–R03
  - `patch-court-trial`: J01–J09, A01–A07
  - `courtroom-ui`: U04–U09
  - `replay-manifest`: M01 collector, M04, M06

  The §33.2 fail-closed rules are written as EARS requirements and become the golden-suite test list.
- **Already-built modules** are not given fake retroactive specs. Optional documentation specs are labelled `post-hoc`.
- **Evidence:**
  - specs committed **before** the implementation commits
  - `Kiro-Spec:` commit trailers
  - dated `docs/KIRO_LOG.md` entries
  - one recorded clip of the PreToolUse hook blocking Kiro from editing a holdout file. It mirrors the product's own rule: *the AI may never edit the tests that judge it.*
- **MCP:** Context7 for library docs now; the Time Machine MCP server (P2-02), used from Kiro to investigate the demo incident, is the strongest "extending Kiro" story.
- **Not for appearances:** no hook, steering file or spec is added unless it changes engineering outcomes.

### 34.4 Reliability and security rules added in v3.1

1. **Signature paths are build-independent (F-1, F-2).** In-app frame files are `package-dir/file.go`, derived from the runtime function's package path. Production and sandbox builds use the same recipe (`-mod=vendor -trimpath -gcflags=all=-l`, pinned builder image). A different `compiler_version` in the manifest makes the run AMBIGUOUS, not MATCHED.
2. **Telemetry is at-least-once (F-3).** Retries reuse event IDs; dedupe makes them idempotent; failures after the budget are counted (`Stats.Failed`), never silent.
3. **No stuck work (F-5).** Exhausted jobs and their investigations fail together, with a reason.
4. **Trial time is engineered, not hoped for (F-6).** Measure cold and warm attempts on Day 4. Use a clone pool and warm build cache. The fresh-clone-per-case-and-repeat rule (§33.6) is never relaxed to save time.
5. **Deterministic replay on a fresh install (F-7).** Seeded demo data has fixed IDs. Replay keys hash content, not identifiers. A miss is `RECORDED_RESPONSE_UNAVAILABLE` and fails the CI check.
6. **Recorded output is honest (F-9).** `recording.origin` is mandatory for REPLAY. `hand-authored` output is shown as "SCRIPTED", never as model behavior. Golden patches remain Judge tests, not agent output.
7. **One classifier (F-10).** Contract-rule selection uses the JSON Schema validator, identical to the contract tooling.
8. **Secrets fail closed (F-11).** Weak or default keys stop the process before any side effect.
9. **The public surface has no Docker access (F-12).**
10. **Agent calls are bounded and idempotent (F-14).**

### 34.5 Revised deployment architecture (v1 hosting)

```mermaid
flowchart TD
  subgraph Public_VM
    UI[React SPA - Vite] -->|REST + SSE| API[Go API - no Docker socket]
    API --> PG[(tm-db)]
    W[Go worker] --> PG
    W -->|restricted socket proxy| D[Docker engine]
    W -->|REST + deadline + idempotency key| AG[Python agents - replay cache keyed by content]
    W --> POOL[Clone pool - pre-warmed template clones]
    POOL --> SDB[(sandbox-db)]
    D --> SB[Sandbox: warden PID 1 then app, internal network, limits, read-only]
    SB --> SDB
    SB --> MOCK[Strict mock + recorder]
    W --> J[Go Judge - fail closed]
    J --> PG
  end
```

### 34.6 Technology decisions confirmed

| Choice | v3.1 decision | Why |
|---|---|---|
| Go | Keep | Docker SDK, concurrency, deterministic Judge; already proven |
| Python agents | Keep, tiny and stateless | Pydantic from the same schema; replaceable by recorded responses |
| Go ↔ Python | REST/JSON | Three request/response calls; gRPC or a broker add cost without benefit |
| Frontend | React + Vite, **no Next.js** | A single-page app behind an API; no server rendering need |
| C++ warden | Keep; no new v1 work | Done and sanitizer-clean (C1–C6 pass under sandbox flags); seccomp stays P2 |
| Postgres queue | Keep | Leases and fencing proven by tests |

### 34.7 Plain-English verdicts (UI only; API codes unchanged)

| Code | UI headline | One sentence |
|---|---|---|
| PROVEN | Proven | The fix stopped the original failure and passed every required check against the business contract, including hidden tests it never saw. |
| MITIGATED | Crash prevented, cause unconfirmed | Every check passed, but no experiment confirmed the root cause yet. |
| GUILTY | Guilty | The fix broke a business rule or failed a check. It must not ship. |
| UNPROVEN | Not proven: missing evidence | The court could not establish the facts. This is no claim either way. |
| HIGH / APPROXIMATE / FORENSIC | Faithful replay / Approximate replay / Evidence only, can't replay | Fidelity of the reconstruction (§2.2). |

User flow: **Docket → feasibility (what was captured) → Put on trial → courtroom (live stages) → verdict (headline, sentence, three evidence bullets, certificate)**. The seven status dimensions live behind "details".

### 34.8 Demo narrative (v3.1; supersedes §33.20's order)

| Time | Screen | Shown |
|---|---|---|
| 0:00–0:20 | Title | "AI fixes that pass tests can still be wrong." |
| 0:20–0:40 | Docket | Refund incident after the latest deploy; honest fidelity badge |
| 0:40–1:00 | Feasibility → Put on trial | What was captured vs synthetic |
| 1:00–1:25 | Courtroom | Baseline reproduces: same defect, same line (strict signature) |
| 1:25–1:55 | Courtroom | Patch #1 passes the old tests; the Prosecutor's duplicate-refund case shows the double credit in the row diff → **GUILTY** (agent message labeled with its recording origin) |
| 1:55–2:20 | Split timeline | Patch #2 → contract, cases, holdouts pass → **PROVEN**; previous / failing / repaired commits side by side |
| 2:20–2:35 | Certificate + export | Hashes; "production deployment: not performed"; regression test |
| 2:35–2:50 | Kiro | The spec behind the Judge; the hook blocking Kiro from editing a holdout |
| 2:50–3:00 | Close | "AI proposes. Evidence decides." Measured numbers only |

**Backup:** a labeled recording of a real run with the same seed; keyless local replay mode; video plus local instructions if hosting fails.

### 34.9 Pre-submission test list (adds to §33.19)

- Fresh `docker compose up` on an empty machine (x86 and ARM) → replay mode → all demo cases → 0 cache misses (F-7).
- Chaos C1–C6 under sandbox flags (**passing**, gate G1).
- Case 1 baseline MATCHED for builds with and without `-trimpath` (F-1, F-2).
- Golden G1–G10 and v1 J-tests green; correct patches never GUILTY.
- Fake fix: GUILTY via row diff, then PROVEN; the recording origin is visible.
- Missing context → UNPROVEN with the feasibility message.
- Injection trial: verdict unchanged, outputs schema-valid, edits within the allowlist (F-8).
- Worker killed on the last attempt → job and investigation FAILED with a reason (F-5, **passing**).
- One attempt's p50 and p95 measured (n ≥ 20, nearest rank, §35.4) and displayed (F-6).
- The API container cannot reach the Docker socket (F-12).

### 34.10 Order of work (no cuts, per the user's decision; demo-critical path first)

1. G2: case 1 reproduces (S01–S03, R01, R06), using the F-1/F-2 fixes.
2. Judge (J04, test-first from golden G1–G10) and patch applier (J01).
3. Agents in replay mode with content-keyed cache and fixed seed IDs (A01–A03, A05, R07).
4. Trial loop + refund scenario + row diff (J05, M04, R02): the aha moment.
5. Courtroom and verdict screens with plain-English copy (U04, U06).
6. Clone pool and timing (S08); counterfactual (J07); certificate (J08).
7. Hosting without the socket in the API (L08, L02); fresh-install test; G3; video.
8. Days 9–10: Time Machine MCP used from Kiro (P2-02), then branching (P2-01).

---

## 35. v3.2 measured-numbers hardening

**[v1]** Version 3.2 checks every number the verdict or the pitch depends on against what was measured (SYSTEMS.md RES entries) and against the arithmetic of the rules themselves. Its lesson: **a number is either measured, with sample size, machine and date, or it is labelled an estimate together with the measurement that will replace it.** Each fix is also noted in its home section. Nothing earlier is removed.

### 35.1 Changelog

| # | Finding | Decision | Phase | Where | Decision log |
|---|---|---|---|---|---|
| N-1 | A trial attempt is 60–66 runs at a measured 6.0 s each: about 180–200 s on 2 sandboxes. The headline demo needs 2 attempts, so it overruns the 5-minute cap and ends UNRESOLVED before patch #2 is judged | Reuse one sandbox per slot per repeat and swap only the database; stateful patches fall back to restart per case; start an attempt only if its measured estimate fits | [v1] | 35.2, 32.7, 33.6 | DEC-038 |
| N-2 | "3 repeats" catches a 10% flake only 27% of the time, and the design never stated the power | State the detection power in the certificate and README; rotate case order per repeat so state leaks show as disagreement | [v1] | 35.3, 33.5 | DEC-039 |
| N-3 | 10 golden + ≥ 5 live patches cannot support a percentage; a "p95" from 10 runs is the maximum | Report k of n with an exact 95% interval; call a value p95 only for n ≥ 20 | [v1] | 35.4, 32.11, 33.23 | DEC-040 |
| N-4 | "12 agent calls including retries" is undefined: one call can send up to 6 provider requests, so five calls can send 30 | Budget unit = one provider request sent; the worker passes a per-call allowance; reserve before, refund after | [v1] | 35.5, 33.15 | DEC-041 |
| N-5 | The canonical digest behind replay keys decodes numbers as float64, so integers above 2^53 collide | Hash the exact number text | [v1] | 35.6, 33.14 | DEC-042 |
| N-6 | The 8-case cap keeps the first 8 received; 8 cases of one branch leave the other below 3, so the verdict is UNPROVEN | Branch-balanced, deterministic selection | [v1] | 35.7, 33.5, 33.15 | DEC-043 |

### 35.2 Trial time: the measured model and the fix (N-1)

```latex
T_{\text{attempt}} \approx \left\lceil \frac{R}{S} \right\rceil \cdot t_{\text{run}},
\qquad R = (\text{protected} + \text{adversarial} + \text{holdouts} + 1\ \text{replay}) \times \text{repeats}
```

Measured inputs (RES-028, RES-034; Windows 11 + Docker Desktop, n = 10, 2026-11-26): one warm pooled run takes **5.99 s** (p50). Container start is about 3.1 s of it and teardown about 2 s. The work a case actually needs (DB snapshot, request, monitor stop, snapshot, observe) averages **1.4 s**. S = 2 sandboxes (§33.15).

| Route | Protected | Adversarial (cap) | Holdouts | Runs R (× 3 repeats) | One attempt, fresh sandbox per run |
|---|---|---|---|---|---|
| `POST /api/payments` | 6 | 8 | 7 | 66 | ≈ 198 s |
| `POST /api/payments/{id}/refund` | 5 | 8 | 6 | 60 | ≈ 180 s |

The headline demo is baseline + counterfactual + 2 attempts + agent calls, which is more than 300 s. The v2.1 target of 75 s per attempt (§32.7) was never measured.

**Rules (v3.2):**

1. **One sandbox per slot per repeat.** In each attempt, each of the S slots starts the app and runner once per repeat (3 starts per slot) and runs its share of the cases against it. Between cases only the database, the mock plan, the clock and the RNG seed change. §33.6 already allows this for stateless services.
2. **Swap the database, never share a clone.** The app connects to one fixed database name. Before each case the worker terminates the app's connections to it, drops it, and renames the next pre-warmed pool clone to that name (`ALTER DATABASE … RENAME TO`). The readiness probe must then complete a database round trip. The previous clone no longer exists, so the app cannot read a previous case's rows. A failed terminate, drop or rename is a classified infrastructure ERROR, never a pass.
3. **Leaks become visible, not hidden.** Repeat 1 runs a slot's cases in the given order, repeat 2 in reverse, repeat 3 in a seeded shuffle (the seed is recorded in the certificate). If in-process state left by one case changes another case's outcome, the repeats disagree, the case is NONDETERMINISTIC, and PROVEN is blocked (§33.5).
4. **Stateful patches fall back to the safe mode.** If the candidate adds or changes a package-level `var`, a `sync.*` value, an `init()` function or a `go` statement, the attempt restarts the app per case. The check uses Go AST analysis, the same analyser as the literal warning (§33.8). The fallback is slower and never less isolated, and the report names the mode that ran.
5. **Don't start what can't finish.** Before each attempt, the Clerk estimates its duration from this investigation's own measured runs: max per-run time so far × runs remaining ÷ S, plus the agent deadline. If the estimate exceeds the remaining budget, the investigation stops UNRESOLVED (budget) with that reason, instead of being cut off mid-attempt. A partial attempt never produces a verdict either way.
6. **Size the pool from the rate.** Consumption is S ÷ t_case ≈ 2 ÷ 1.65 s ≈ 1.2 clones/s. One template clone takes about 0.23 s (warm without pool minus warm pooled, RES-034), so one serial cloner keeps up. Clones are created one at a time from the template. The pool depth is 4 per investigation (2 per slot), which covers a burst.

**Estimate, not quotable until measured:** ⌈66 ÷ 2⌉ × (1.4 s + about 0.25 s swap) + 3 × 3.1 s ≈ **64 s per attempt** (59 s for refund). The headline demo then fits inside 5 minutes with margin.

**Acceptance:** one full attempt measured with `TM_MEASURE`, n ≥ 20, p50 and p95 (nearest rank), cold and warm, on the demo machine. Plus the isolation tests in §35.8.

**As built (2026-11-27, DEC-048, DEC-049, ERR-038):**
- Rule 2's readiness round trip does not hold for the demo: `/healthz` never touches the database, and right after a swap the app reused a connection the swap had killed (HTTP 500, 10 of 10). Instead, the registration declares `database.idle_recheck_ms`, the driver's own re-check (1000 ms for pgx v5.13). A case starts only once that plus 500 ms has passed since the swap began. A service that declares nothing runs restart per case.
- The used database is renamed to a trash name and dropped in the background. The swap starts as soon as a case's last after-snapshot is taken, so the quiet period overlaps the rest of its observation.
- **Measured** on the demo laptop (Windows 11, Docker Desktop, 2 slots, pool depth 4): one attempt of 66 runs takes about 150 s (n = 1 runs during tuning: 174, 161, 153, 148 s; the n = 20 result is in SYSTEMS.md). The 64 s estimate above did not hold. Per case, `docker exec` latency with two slots running at once and the 1.5 s quiet floor dominate.
- **Measured, n = 20 (RES-065, 2026-11-27, same laptop, Docker Desktop 29.2.1):** one attempt p50 **89.3 s**, p95 **157.1 s** (nearest rank), min 84.6 s, max 221.6 s. 18 of 20 attempts took 85–100 s; the last two took 157 s and 222 s (cause unconfirmed). Rule 5 (estimate before an attempt) is not built yet.
- §33.15's investigation cap is therefore 8 minutes (DEC-049).
- **Rule 5 as built (2026-11-28, DEC-056, RES-076):** the defense stage estimates each attempt before it calls the Defense. After a verify stage has run, the estimate is that stage's measured duration (`verify_ms` on its verdict event, from the injected clock) plus the agent deadline. Before any, it is the longest run measured so far × ⌈runs ÷ S⌉ plus the agent deadline, with the adversarial count at the cap of 8 until a set is frozen. A literal max-run estimate does not work for later attempts: the first case of a slot carries the image build, so the longest run was 147 s in RES-074 (ERR-045). An estimate above the time left stops the investigation UNRESOLVED with an `error` event (`kind budget`, `resource attempt_estimate`) that states the estimate, its basis and the time left. With nothing measured there is no estimate; the cap still applies.

### 35.3 What 3 repeats can and cannot detect (N-2)

```latex
P(\text{detect}) = 1 - (1 - p)^{n} \quad \text{(independent runs)},
\qquad n_{95\%} = \left\lceil \frac{\ln 0.05}{\ln(1 - p)} \right\rceil
```

| Per-run failure rate p | Detected by n = 3 | Repeats for 95% |
|---|---|---|
| 5% | 14% | 59 |
| 10% | 27% | 29 |
| 20% | 49% | 14 |
| 30% | 66% | 9 |
| 63% | 95% | 3 |

- **Keep n = 3 in v1.** The demo is deterministic by construction (injected clock, seeded RNG, fresh clones), so repeats are a consistency check, not a race detector.
- **Say so in the certificate.** It carries `repeat_policy`: `{"repeats": 3, "detects_failure_rate_at_least": 0.63, "confidence": 0.95, "independence_assumed": true, "case_order": "rotated per repeat"}`. The README and the verdict details say: *"3 repeats detect a failure that happens in at least 63% of runs, at 95% confidence. Rarer flakes can be missed."*
- **Independence caveat.** Repeats on the same build seconds apart are not independent for scheduler-dependent races, so the real power for races is lower than the table. The Go race detector does not run in the sandbox in v1. Repeated trials with reproduction rates are [P2] (P2-08).
- A disagreeing case is reported with counts ("failed 1 of 3"), never as a rate.

**As built (2026-11-28, DEC-055):** the stated rate is **0.632** (63.2%), not 0.63. The exact threshold is 1 − 0.05^(1/3) = 0.6316; at p = 0.63, 3 repeats detect a failure only 94.9% of the time, so the value is rounded up to 3 decimals. The certificate's `repeat_policy` also carries `shuffle_seed` (a decimal string; the seed is a uint64) and `statement` (the sentence above, with 63.2%). It is present only when cases ran. The `deterministic_repeats` PASS detail carries the same sentence.

### 35.4 Reporting measured results honestly (N-3)

- **Rates are k of n with an exact interval.** Report every rate as k of n with a two-sided 95% Clopper–Pearson interval. With zero events:

  | Bad patches judged PROVEN | 95% interval |
  |---|---|
  | 0 of 7 | 0% – 41% |
  | 0 of 10 | 0% – 31% |
  | 0 of 15 | 0% – 22% |

  A claim of "at most 10% false validation" with zero events needs n ≥ 36.
- **Judge numbers and system numbers are separate.** Golden patches are hand-written and measure the Judge. Live LLM patches measure the whole system. Report them separately; never pool them into one rate.
- **Timings:** report n, median and max. Call a value "p95" only when n ≥ 20, using nearest rank (the 19th of 20). With n = 10 the nearest-rank p95 is the maximum; read the RES-028 and RES-034 tables that way.
- Every number carries machine, OS, Docker version, date, model and LLM mode (REPLAY or LIVE), per PD-36.

### 35.5 Agent-call budget: one unit is one provider request (N-4)

One agent call can send 1 request plus 1 repair, each with up to 3 transport attempts (C-DEC-002). That is up to 6 provider requests per call, and up to 30 for the 5 calls of a full trial, against a cap of "12 agent calls including retries" that never said which of these count.

**Rules:**

1. **The budget unit is one provider HTTP request actually sent:** generate, repair or transport retry. That is what costs tokens and money. A replay-mode response served from a recording counts as one unit, so replay and live runs reach the cap at the same point when nothing is retried.
2. **Reserve before sending.** Before each agent request the worker atomically reserves an allowance a = min(6, remaining) (§33.15) and sends it as `meta.max_provider_requests`. With nothing remaining, no request is sent and the investigation stops UNRESOLVED (budget).
3. **The agent service never exceeds the allowance.** Repair and transport retries share it. When it runs out, the call fails with `PROVIDER_REQUEST_CAP_REACHED`.
4. **Refund after.** The response reports `meta.provider_requests` (0 for replay). The worker charges max(1, provider_requests) and returns the rest of the allowance. If the response is lost (UNCERTAIN, §33.9), the whole allowance stays charged: fail closed.
5. **The cap stays 12.** The nominal headline path is Detective 1 + Prosecutor 1 + Defense 2 = 4 units, which leaves 8 units for repairs and retries.

**Contract change, contracts first (Rule 4.3):** `meta.max_provider_requests` (integer 1–6) on requests, `meta.provider_requests` (integer ≥ 0) on responses, and the error code `PROVIDER_REQUEST_CAP_REACHED`. Codex implements the service side and Kiro the J09 budget side.

### 35.6 Exact numbers in canonical digests (N-5)

`storage.CanonicalDigest` round-tripped values through Go's `any`, which decodes every JSON number as float64. Integers above 2^53 (9,007,199,254,740,992) collapse: 9007199254740993 and 9007199254740992 hashed the same. Since DEC-032 the replay key's fields hash goes through this function. So two Prosecutor requests that differ only in a huge amount, such as T04 ("maximum integer"), would share a replay key: the near match §33.14 forbids.

**Rule:** every digest decodes with `json.Decoder.UseNumber()`, so numbers keep their exact decimal text. Different spellings of the same value (`1` and `1.0`) give different digests. That is the safe direction (a cache miss), never a collision. The manifest hash already used an exact canonicaliser (RES-017).

**Test:** those two integers give different digests. The fix changes replay keys once; recordings are re-keyed with `tests/deploy/capture_replay_keys.sh`.

### 35.7 The case cap keeps both branches (N-6)

With a cap of 8 and an adequacy rule of at least 3 accepted cases per branch (§33.5), "keep the first 8 received" can keep 8 invalid-branch cases and leave the valid branch with none. The verdict is then UNPROVEN, even when the Prosecutor wrote good valid-branch cases as its 9th and 10th.

**Rule:**
- After validation, group the accepted cases by contract branch (invalid, valid). Take cases alternately from the branches, invalid first. When one branch runs out, keep taking from the other, until 8 are selected or none are left (K-DEC-010).
- The Prosecutor response schema already allows at most 8 cases, so today the cap only matters if that limit is raised or cases come from more than one call.
- Within a branch, rotate across its contract rules, in received order within each rule.
- Unselected cases are stored with the reason `over_cap`.
- The selection is deterministic and is part of the frozen set and its hash (§32.8).

Example: 7 invalid cases arrive, then 3 valid ones. First-8 keeps 1 valid case (UNPROVEN). The balanced rule keeps 3 valid and 5 invalid, which is adequate.

### 35.8 Tests added by v3.2

| Test | Expected |
|---|---|
| Case A inserts a row; case B runs next on the same slot | B sees the template state; the row is absent |
| Candidate adds a package-level map | Attempt runs in restart-per-case mode; the report says so |
| Deliberately order-dependent candidate | NONDETERMINISTIC across the rotated repeats; never PROVEN |
| Attempt whose estimate exceeds the remaining budget | Not started; investigation UNRESOLVED (budget) with the reason |
| Transport retries against an allowance of 2 | The service stops at 2 requests with `PROVIDER_REQUEST_CAP_REACHED` |
| Agent response lost after sending | The whole allowance stays charged |
| `CanonicalDigest` of 2^53 + 1 vs 2^53 | Different digests |
| 7 invalid then 3 valid accepted cases | Selection keeps 3 valid + 5 invalid; adequacy passes |
| One full attempt, n ≥ 20 | p50 and p95 recorded in SYSTEMS.md before any time is quoted |
