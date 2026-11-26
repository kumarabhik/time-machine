"""FastAPI application for the Detective, Defense, and Prosecutor roles."""

from __future__ import annotations

import os
from pathlib import Path
from typing import Any

from fastapi import FastAPI, HTTPException
from pydantic import ValidationError

from agents.idempotency import IdempotencyConflict, IdempotencyStore
from agents.provider import FakeProvider
from agents.service import AgentService

app = FastAPI(title="Time Machine Agent Service")
data_dir = Path(os.environ.get("AGENT_DATA_DIR", "var/agents"))
service = AgentService(
    FakeProvider(), idempotency=IdempotencyStore(data_dir / "idempotency.sqlite3")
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
    except ValidationError as exc:
        raise HTTPException(status_code=422, detail=exc.errors()) from exc
