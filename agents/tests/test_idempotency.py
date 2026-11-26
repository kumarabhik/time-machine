from __future__ import annotations

import asyncio
import tempfile
from pathlib import Path
from typing import Any

from agents.clock import Clock
from agents.idempotency import IdempotencyConflict, IdempotencyStore
from agents.provider import AgentRequest, FakeProvider
from agents.service import AgentService

REPLAY_KEY = "sha256:" + "d" * 64


def request_payload() -> dict[str, Any]:
    return {
        "role": "detective",
        "meta": {
            "investigation_id": "inv-1",
            "prompt_version": "detective/v1",
            "policy_version": "v1",
            "llm_mode": "live",
            "replay_key": REPLAY_KEY,
            "idempotency_key": "durable-key-1",
            "deadline_ms": 5000,
        },
        "incident_summary": "A request failed.",
        "evidence": [{"id": "E001", "kind": "log", "content": "failure", "untrusted": True}],
    }


class CountingProvider(FakeProvider):
    def __init__(self) -> None:
        self.calls = 0

    async def generate(self, request: AgentRequest) -> object:
        self.calls += 1
        return await super().generate(request)


class AdvancingClock:
    def __init__(self) -> None:
        self.current = 0.0

    def monotonic(self) -> float:
        return self.current

    async def sleep(self, seconds: float) -> None:
        self.current += seconds
        await asyncio.sleep(0)


class NeverFinishingProvider(FakeProvider):
    def __init__(self) -> None:
        self.calls = 0
        self.cancelled = False
        self._wait = asyncio.Event()

    async def generate(self, request: AgentRequest) -> object:
        self.calls += 1
        try:
            await self._wait.wait()
        except asyncio.CancelledError:
            self.cancelled = True
            raise
        return await super().generate(request)


def test_repeated_key_returns_persisted_answer_after_service_restart() -> None:
    with tempfile.TemporaryDirectory() as temp_dir:
        database_path = Path(temp_dir) / "agent.sqlite3"
        payload = request_payload()
        first_provider = CountingProvider()
        first = asyncio.run(
            AgentService(first_provider, idempotency=IdempotencyStore(database_path)).invoke(
                "detective", payload
            )
        )
        second_provider = CountingProvider()
        second = asyncio.run(
            AgentService(second_provider, idempotency=IdempotencyStore(database_path)).invoke(
                "detective", payload
            )
        )
    assert first == second
    assert first_provider.calls == 1
    assert second_provider.calls == 0


def test_same_key_with_different_body_is_conflict() -> None:
    async def run(database_path: Path) -> None:
        service = AgentService(CountingProvider(), idempotency=IdempotencyStore(database_path))
        payload = request_payload()
        await service.invoke("detective", payload)
        changed = request_payload()
        changed["incident_summary"] = "A different incident."
        try:
            await service.invoke("detective", changed)
        except IdempotencyConflict:
            return
        raise AssertionError("different body reused an idempotency key")

    with tempfile.TemporaryDirectory() as temp_dir:
        asyncio.run(run(Path(temp_dir) / "agent.sqlite3"))


def test_deadline_cancels_provider_and_returns_timeout() -> None:
    provider = NeverFinishingProvider()
    clock: Clock = AdvancingClock()
    payload = request_payload()
    payload["meta"]["deadline_ms"] = 100
    result = asyncio.run(AgentService(provider, clock=clock).invoke("detective", payload))
    assert result["error_code"] == "PROVIDER_TIMEOUT"
    assert provider.calls == 1
    assert provider.cancelled
