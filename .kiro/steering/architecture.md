---
inclusion: always
---

# Architecture (design doc §4, §30; SYSTEMS.md PD-01..PD-08)

- Three planes:
  - **Control plane** (Go API): projects, incidents, orchestration, durable state.
  - **Execution plane** (Go worker + Docker + C++ warden): builds, replay, tests, cleanup.
  - **Intelligence plane** (Python agent service): hypotheses and patches through restricted tools only.
- Modular Go monolith (`backend/cmd/api`) + one Go worker (`backend/cmd/worker`). No microservices.
- PostgreSQL is the source of truth **and** the job queue (leases, fencing tokens, `FOR UPDATE SKIP LOCKED`). No broker.
- v1 artifacts live in a local folder, addressed by SHA-256 content hash, pinned and verified on every read. Fail closed on mismatch.
- `contracts/` is the single source of truth for every cross-language boundary. Change the contract first, then regenerate clients. Never hand-edit generated code.
- Boundaries:
  - UI → REST + SSE → Go API
  - Go worker → REST → Python agents (`POST /agents/{role}`)
  - Go worker → Docker API → sandbox with the C++ warden as PID 1 (`warden --timeout 30s --out usage.json -- <cmd>`)
- Go packages under `backend/internal/`: auth, project, repository, deployment, telemetry, incident, timeline, investigation, manifest, sandbox, replay, agent, patch, trial, verification, judge, report, export, queue, storage. Dependencies point inward: handlers → services → repositories.
- The deterministic Go Judge is the **only** component allowed to issue a verdict.
