---
inclusion: always
---

# Languages and their boundaries (design doc §30)

| Language | Owns | Must not |
|---|---|---|
| Go 1.26 | API, worker, Judge, manifest, sandbox control, ingestion, fingerprinting, Go SDK, demo payment-service | Call LLMs directly |
| Python 3.11 (uv) | Agent service: Detective, Defense, Prosecutor prompts, LLM calls, Pydantic schema validation | Touch Docker, the DB or verdicts |
| TypeScript (React + Vite + Tailwind) | Courtroom UI; MCP server ([P2]) | Hold business logic the backend owns |
| C++17 (CMake) | `warden`: PID 1, signal forwarding, zombie reaping, wall-clock timeout, `usage.json` metering | Set `RLIMIT_AS`/`RLIMIT_NPROC` (they break Go) or enforce limits (Docker/cgroups do) |

Tooling:

- **Go:** `gofmt`, `go vet`, `staticcheck`, `go test ./... -race`. Wrap errors with `%w`; `context.Context` is the first parameter.
- **Python:** `uv`, `ruff check`, `ruff format`, `mypy --strict`, `pytest`.
- **TypeScript:** `npm`, `eslint`, `prettier`, `tsc --noEmit`, `vitest`. `"strict": true`, no `any`. API types generated from `contracts/openapi.yaml`.
- **C++:** CMake, `-Wall -Wextra -Werror`, RAII, check every syscall return, GoogleTest. Built inside a Linux container.
