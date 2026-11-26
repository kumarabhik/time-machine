# Python agent service

The recordings under `recordings/` are **SCRIPTED (hand-written, not model output)**. Their
`recording.origin` is `hand-authored`. The replay-key filenames are placeholders documented in
[`recordings/KEYS.md`](recordings/KEYS.md); Claude Code must replace them with the exact keys sent by
the Go worker. No key is computed or guessed here.

## Run locally

Requires Python 3.12 and `uv`.

```sh
uv sync --frozen
uv run uvicorn agents.app:app --host 127.0.0.1 --port 18090
```

The service reads `AGENT_DATA_DIR` (default `var/agents`) for SQLite idempotency and the append-only
call log. `AGENT_RECORDINGS_DIR` defaults to this package's `recordings/` directory. The request's
`meta.llm_mode` selects replay or provider mode; only the fake provider is configured.

Run formatting, lint, strict typing, and tests with `sh agents/scripts/check.sh` from the repository
root, or `sh scripts/check.sh` from this directory. The replay completeness test reads
[`recordings/required-keys.txt`](recordings/required-keys.txt); it currently has no real worker keys,
so its live-key check reports zero checked until Claude Code fills the exact keys.

## Container

Build from the repository root so the Dockerfile can copy the shared contract schema:

```sh
docker build -f agents/Dockerfile -t time-machine-agents .
docker run --rm -p 18090:18090 time-machine-agents
```

The image runs as UID 10001, defaults `LLM_MODE` to `replay`, and contains no credentials. Recorded
demo answers remain visibly labeled as hand-authored; replay requests without an exact recording
return `RECORDED_RESPONSE_UNAVAILABLE`.
