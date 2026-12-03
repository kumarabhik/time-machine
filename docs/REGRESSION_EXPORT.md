# Regression test export: Go, pytest, Jest, GoogleTest (L01, P2-07)

Design §24.3 and §28.7. `format=go` is Kiro's L01. `pytest`, `jest` and `gtest` were added by Claude Code (CB4, P2-07) on `feat/claude-bonus`.

```bash
curl -s "http://127.0.0.1:18080/api/v1/investigations/$INV/export?format=pytest" -H "Authorization: Bearer $TOKEN"
```

The answer is an `ExportBundle`: a list of files (path and content) plus the assumptions the test rests on. Write the files out as they are, then follow `regression/README.md` in the bundle.

## What each format exports

All four formats replay the same scenario: the incident's captured, redacted requests. Each one expects what the contract rule the Judge held it to expects: an allowed HTTP status and, when the rule names one, the error code.

**The scenario file is the same.** `regression/testdata/<investigation>.scenario.json` is byte for byte the file the Go export writes. Each language only adds a small runner that reads it.

**Captured values stay data.** They are never written into Python, TypeScript or C++ source (§33.14).

| Format | Files | Needs | Run |
|---|---|---|---|
| `go` (L01) | `*_test.go`, testdata, README | Go | `go test ./regression/` |
| `pytest` | `test_*.py`, testdata, README | Python 3.8+ and pytest; the standard library otherwise | `python -m pytest regression/` |
| `jest` | `*.test.ts`, testdata, README | Node 18+, jest, ts-jest | `npx jest regression/` |
| `gtest` | `*_test.cc`, `CMakeLists.txt`, testdata, README | CMake 3.20+, C++17, libcurl. GoogleTest v1.15.2 and nlohmann/json v3.11.3 are fetched | `cmake -S regression -B build && cmake --build build && ctest --test-dir build` |

Every format points at the service with `TM_REGRESSION_BASE_URL`. Without it, the test is **skipped, never passed**.

Every runner follows the Go runner's rules:
- A `${name}` placeholder with no saved value fails the test.
- A saved value is escaped for where it goes: the path, the JSON body or a header.
- Query parameters are sent sorted.
- If an earlier step answers 5xx, the test fails, because the last step's state was never set up.
- The last step must answer an allowed status and, where the rule names one, the error code.
- The new formats do not follow redirects; a redirect is judged as the answer it is.

## When it refuses (fail closed)

| Case | `go` | `pytest`, `jest`, `gtest` |
|---|---|---|
| Baseline not MATCHED, no validated attempt, contract pin mismatch | 409 (L01 rules) | 409, the same rules |
| The validated attempt's verdict is not PROVEN | Exports (L01 is unchanged) | 409 `NOT_PROVEN` |
| A missing evidence digest (patch, contract, or a fixture without its digest) | Exports | 409 `MISSING_EVIDENCE` |
| An unknown format | 400 (contract) | 400 (contract) |
| Another organization's or project's investigation | 404 | 404 |

**Holdouts are sealed.** The export carries only the incident's own scenario, never a holdout's case ID, intent or request (AGENTS.md Rule 5.5). Tests check this for every format against the real holdout file.

## Evidence

Results from 2026-12-03, Windows 11 x86-64. The exact commands and counts are in `docs/CLAUDE_STATUS.md` CC-RES-007.

- **Generator tests** (`backend/internal/export/formats_test.go`):
  - `go` is the same bundle as before
  - every format carries the Go scenario file unchanged, and no captured value appears outside it
  - the output is deterministic
  - 10 refusals per format, plus an unknown format and inputs the Go export refuses
- **Real runs:** each generated test was run against a fake service. It fails on a 500 and on the wrong error code, passes on the fix, and skips without a service. A two-step scenario checks that a saved value is escaped in the path and the body.
  - pytest: run with pytest 8.3.3
  - Jest: type-checked with `tsc --strict`, then run with Jest 29
  - GoogleTest: built from its own CMakeLists.txt with `-Werror` and run in a `gcc:14` container
- **HTTP tests** (`backend/internal/httpapi/export_formats_test.go`): each format for a PROVEN verdict, NOT_PROVEN, MISSING_EVIDENCE, unknown formats, another project's investigation (404), and nothing sealed in the bundle.
