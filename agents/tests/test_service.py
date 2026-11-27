from __future__ import annotations

import asyncio
from typing import Any

import httpx

from agents.app import app
from agents.provider import AgentRequest, FakeProvider
from agents.service import AgentService

REPLAY_KEY = "sha256:" + "a" * 64


async def _request(method: str, path: str, **kwargs: Any) -> httpx.Response:
    transport = httpx.ASGITransport(app=app)
    async with httpx.AsyncClient(transport=transport, base_url="http://test") as client:
        return await client.request(method, path, **kwargs)


def detective_request() -> dict[str, Any]:
    return {
        "role": "detective",
        "meta": {
            "investigation_id": "inv-1",
            "prompt_version": "detective/v1",
            "policy_version": "v1",
            "llm_mode": "live",
            "replay_key": REPLAY_KEY,
            "idempotency_key": "idempotency-1",
            "deadline_ms": 1000,
        },
        "incident_summary": "A request failed.",
        "evidence": [{"id": "E001", "kind": "log", "content": "failure", "untrusted": True}],
    }


class RepairingProvider(FakeProvider):
    def __init__(self, fail_repair: bool = False) -> None:
        self.repair_calls = 0
        self.fail_repair = fail_repair

    async def generate(self, request: AgentRequest) -> object:
        return {"invalid": True}

    async def repair(
        self, request: AgentRequest, invalid_output: object, validation_error: str
    ) -> object:
        self.repair_calls += 1
        if self.fail_repair:
            return {"still": "invalid"}
        return await super().generate(request)


def test_healthz() -> None:
    response = asyncio.run(_request("GET", "/healthz"))
    assert response.status_code == 200
    assert response.json() == {"status": "ok"}


def test_valid_request_returns_valid_response() -> None:
    response = asyncio.run(_request("POST", "/agents/detective", json=detective_request()))
    assert response.status_code == 200
    assert response.json()["hypotheses"][0]["evidence"] == ["E001"]


def test_invalid_request_is_422() -> None:
    payload = detective_request()
    payload["unexpected"] = "field"
    response = asyncio.run(_request("POST", "/agents/detective", json=payload))
    assert response.status_code == 422


def test_http_idempotency_reuse_returns_agent_error() -> None:
    async def run() -> tuple[httpx.Response, httpx.Response]:
        payload = detective_request()
        payload["meta"]["idempotency_key"] = "route-idempotency-conflict-c11"
        first = await _request("POST", "/agents/detective", json=payload)
        changed = detective_request()
        changed["meta"]["idempotency_key"] = "route-idempotency-conflict-c11"
        changed["incident_summary"] = "Changed request under the same key."
        second = await _request("POST", "/agents/detective", json=changed)
        return first, second

    first, second = asyncio.run(run())
    assert first.status_code == 200
    assert second.status_code == 200
    assert second.json()["error_code"] == "IDEMPOTENCY_KEY_REUSED"


def test_invalid_output_is_repaired_once() -> None:
    provider = RepairingProvider()
    result = asyncio.run(AgentService(provider).invoke("detective", detective_request()))
    assert provider.repair_calls == 1
    assert result["meta"]["repair_retry_used"] is True


def test_output_invalid_after_repair_returns_agent_error() -> None:
    provider = RepairingProvider(fail_repair=True)
    result = asyncio.run(AgentService(provider).invoke("detective", detective_request()))
    assert provider.repair_calls == 1
    assert result["error_code"] == "SCHEMA_INVALID_AFTER_RETRY"
