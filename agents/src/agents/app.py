"""FastAPI application for the Detective, Defense, and Prosecutor roles."""

from __future__ import annotations

import os
import random
from pathlib import Path
from typing import Any

from fastapi import FastAPI, HTTPException
from pydantic import ValidationError

from agents.clock import SystemClock
from agents.idempotency import IdempotencyConflict, IdempotencyStore
from agents.provider import create_provider
from agents.replay import RecordingStore
from agents.service import AgentRequestError, AgentService

app = FastAPI(title="Time Machine Agent Service")
data_dir = Path(os.environ.get("AGENT_DATA_DIR", "var/agents"))
recordings_dir = Path(
    os.environ.get("AGENT_RECORDINGS_DIR", str(Path(__file__).resolve().parents[2] / "recordings"))
)
clock = SystemClock()
provider = create_provider(os.environ.get("LLM_PROVIDER", "fake"), clock, random.Random())
service = AgentService(
    provider,
    recordings=RecordingStore(recordings_dir),
    idempotency=IdempotencyStore(data_dir / "idempotency.sqlite3"),
    clock=clock,
)


@app.get("/healthz")
async def healthz() -> dict[str, str]:
    return {"status": "ok"}


@app.post("/agents/{role}")
async def invoke_agent(role: str, payload: dict[str, Any]) -> dict[str, Any]:
    try:
        return await service.invoke(role, payload)
    except IdempotencyConflict as exc:
        raise HTTPException(status_code=409, detail=str(exc)) from exc
    except AgentRequestError as exc:
        raise HTTPException(status_code=422, detail=str(exc)) from exc
    except ValidationError as exc:
        raise HTTPException(status_code=422, detail=exc.errors()) from exc
