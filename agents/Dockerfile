FROM python:3.12-slim

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    UV_COMPILE_BYTECODE=1 \
    UV_LINK_MODE=copy \
    LLM_MODE=replay \
    LLM_PROVIDER=fake \
    AGENT_DATA_DIR=/var/lib/agents \
    AGENT_RECORDINGS_DIR=/app/recordings \
    AGENT_IO_SCHEMA_PATH=/app/contracts/agent-io.schema.json

WORKDIR /app
RUN pip install --no-cache-dir uv==0.11.2 \
    && useradd --uid 10001 --create-home --shell /usr/sbin/nologin agents \
    && mkdir -p /var/lib/agents \
    && chown -R agents:agents /var/lib/agents

COPY agents/pyproject.toml agents/uv.lock ./
COPY agents/README.md ./README.md
COPY agents/src ./src
COPY agents/prompts ./prompts
COPY agents/recordings ./recordings
COPY contracts/agent-io.schema.json ./contracts/agent-io.schema.json
RUN uv sync --frozen --no-dev

USER 10001:10001
EXPOSE 18090
CMD ["/app/.venv/bin/uvicorn", "agents.app:app", "--host", "0.0.0.0", "--port", "18090"]
