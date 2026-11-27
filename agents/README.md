# Python agent service

The recordings under `recordings/` are **SCRIPTED (hand-written, not model output)**. Their
`recording.origin` is `hand-authored`. The Detective fixture uses the exact key from the worker;
Defense and Prosecutor filenames remain placeholders until Kiro's trial sends those calls. See
[`recordings/KEYS.md`](recordings/KEYS.md). No key is computed or guessed here.

## Run locally

Requires Python 3.12 and `uv`.

```sh
uv sync --frozen
uv run uvicorn agents.app:app --host 127.0.0.1 --port 18090
```

The service reads `AGENT_DATA_DIR` (default `var/agents`) for SQLite idempotency and the append-only
call log. `AGENT_RECORDINGS_DIR` defaults to this package's `recordings/` directory. The request's
`meta.llm_mode` selects replay or live mode. Set `LLM_PROVIDER=groq` and `GROQ_API_KEY` to enable
Groq; `LLM_MODEL` selects the model and defaults to `openai/gpt-oss-120b`. The API key is sent only
in the authorization header and is not included in service logs. `LLM_PROVIDER=fake` uses the
deterministic no-network test provider.

After a Groq live response passes the service's schema and role checks, the service writes a
copyable recording candidate to `${AGENT_DATA_DIR}/recorded/<role>/sha256-<key>.json` (in Docker,
`/var/lib/agents/recorded/`). It carries `recording.origin: "live-recorded"`, the response model,
UTC capture time, and a hash of the exact messages sent. Invalid outputs and provider errors do not
produce candidates. The candidate is already in replay format; copy only reviewed responses into
`recordings/`.

Run formatting, lint, strict typing, and tests with `sh agents/scripts/check.sh` from the repository
root, or `sh scripts/check.sh` from this directory. The replay completeness test reads
[`recordings/required-keys.txt`](recordings/required-keys.txt) and fails if any required worker key
does not resolve to a valid exact-key recording.

## Container

Build from the repository root so the Dockerfile can copy the shared contract schema:

```sh
docker build -f agents/Dockerfile -t time-machine-agents .
docker run --rm -p 18090:18090 time-machine-agents
```

The image runs as UID 10001, defaults `LLM_MODE` to `replay`, and contains no credentials. Recorded
demo answers remain visibly labeled as hand-authored; replay requests without an exact recording
return `RECORDED_RESPONSE_UNAVAILABLE`. Groq adapter tests use an in-memory HTTP transport and never
contact the API.
