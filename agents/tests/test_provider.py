from __future__ import annotations

import asyncio
import random
import tempfile
from pathlib import Path
from typing import Any

from agents.contracts_gen.agent_io import DetectiveRequest
from agents.idempotency import IdempotencyStore
from agents.provider import (
    AgentRequest,
    FakeProvider,
    ProviderOutcomeUnknown,
    ProviderTransientError,
    RetryingProvider,
    create_provider,
)
from agents.service import AgentService

REPLAY_KEY = "sha256:" + "e" * 64


def request_payload() -> dict[str, Any]:
    return {
        "role": "detective",
        "meta": {
            "investigation_id": "inv-provider",
            "prompt_version": "detective/v1",
            "policy_version": "v1",
            "llm_mode": "live",
            "replay_key": REPLAY_KEY,
            "idempotency_key": "provider-call-1",
            "deadline_ms": 5000,
        },
        "incident_summary": "A request failed.",
        "evidence": [{"id": "E001", "kind": "log", "content": "failure", "untrusted": True}],
    }


class RecordingClock:
    def __init__(self) -> None:
        self.delays: list[float] = []
        self.current = 0.0

    def monotonic(self) -> float:
        return self.current

    async def sleep(self, seconds: float) -> None:
        self.delays.append(seconds)
        self.current += seconds


class TransientTwiceProvider(FakeProvider):
    def __init__(self) -> None:
        self.calls = 0

    async def generate(self, request: AgentRequest) -> object:
        self.calls += 1
        if self.calls < 3:
            raise ProviderTransientError("temporary outage")
        return await super().generate(request)


class UnknownOutcomeProvider(FakeProvider):
    def __init__(self) -> None:
        self.calls = 0

    async def generate(self, request: AgentRequest) -> object:
        self.calls += 1
        raise ProviderOutcomeUnknown("connection ended after request submission")


def test_transient_failures_retry_with_seeded_jitter_and_zero_temperature() -> None:
    provider = TransientTwiceProvider()
    clock = RecordingClock()
    rng = random.Random(7)
    retrying = RetryingProvider(provider, clock, rng)
    request = DetectiveRequest.model_validate(request_payload())
    result = asyncio.run(retrying.generate(request))
    expected_rng = random.Random(7)
    assert provider.calls == 3
    assert clock.delays == [
        expected_rng.uniform(0.0, 0.2),
        expected_rng.uniform(0.0, 0.4),
    ]
    assert result["role"] == "detective"
    assert retrying.temperature == 0.0


def test_unconfigured_provider_returns_provider_unavailable() -> None:
    async def run() -> dict[str, Any]:
        clock = RecordingClock()
        provider = create_provider("anthropic", clock, random.Random(2))
        return await AgentService(provider).invoke("detective", request_payload())

    response = asyncio.run(run())
    assert response["error_code"] == "PROVIDER_UNAVAILABLE"
    assert "not configured" in response["message"]


def test_uncertain_provider_call_is_recorded_and_never_retried() -> None:
    provider = UnknownOutcomeProvider()
    with tempfile.TemporaryDirectory() as temp_dir:
        store = IdempotencyStore(Path(temp_dir) / "calls.sqlite3")
        service = AgentService(provider, idempotency=store)
        first = asyncio.run(service.invoke("detective", request_payload()))
        second = asyncio.run(service.invoke("detective", request_payload()))
    assert first["error_code"] == "PROVIDER_UNAVAILABLE"
    assert "UNCERTAIN" in first["message"]
    assert second == first
    assert provider.calls == 1
