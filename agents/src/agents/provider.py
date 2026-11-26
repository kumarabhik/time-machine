"""Provider interface and deterministic fake used until a provider is selected."""

from __future__ import annotations

import random
from collections.abc import Awaitable, Callable
from typing import Any, Protocol, TypeVar

from agents.contracts_gen.agent_io import (
    DefenseRequest,
    DetectiveRequest,
    ProsecutorRequest,
)

AgentRequest = DetectiveRequest | DefenseRequest | ProsecutorRequest
T = TypeVar("T")


class ProviderError(Exception):
    """Provider failure with an explicit retry classification."""


class ProviderTransientError(ProviderError):
    def __init__(self, message: str, *, rate_limited: bool = False) -> None:
        super().__init__(message)
        self.rate_limited = rate_limited


class ProviderOutcomeUnknown(ProviderError):
    """A provider may have completed the request before the connection failed."""


class ProviderUnavailableError(ProviderError):
    """The selected provider is not configured."""


class Clock(Protocol):
    async def sleep(self, seconds: float) -> None: ...


class Provider(Protocol):
    """Generate an output and optionally repair it after schema feedback."""

    async def generate(self, request: AgentRequest) -> object: ...

    async def repair(
        self, request: AgentRequest, invalid_output: object, validation_error: str
    ) -> object: ...


class FakeProvider:
    """A no-network provider that returns schema-valid placeholder role outputs."""

    temperature = 0.0

    async def generate(self, request: AgentRequest) -> object:
        return self._response(request)

    async def repair(
        self, request: AgentRequest, invalid_output: object, validation_error: str
    ) -> object:
        del invalid_output, validation_error
        return self._response(request)

    @staticmethod
    def _response(request: AgentRequest) -> dict[str, Any]:
        common: dict[str, Any] = {
            "role": request.role,
            "meta": {
                "provenance": "LIVE",
                "replay_key": request.meta.replay_key,
                "model": "fake",
            },
        }
        if isinstance(request, DetectiveRequest):
            evidence_id = request.evidence[0].id
            common["hypotheses"] = [
                {
                    "id": "H1",
                    "hypothesis": "Inspect the captured failure path.",
                    "observation": "The request contains evidence to investigate.",
                    "evidence": [evidence_id],
                    "contradicting_evidence": [],
                    "experiment": {"change": "No change", "predicted_outcome": "No change"},
                    "status": "SUSPECTED",
                }
            ]
        elif isinstance(request, DefenseRequest):
            common["edits"] = [
                {
                    "path": request.editable_files[0].path,
                    "search": "placeholder",
                    "replace": "placeholder",
                }
            ]
            common["rationale_evidence"] = [str(request.hypotheses[0].evidence[0].root)]
        else:
            common["cases"] = [
                {
                    "case_id": f"P{i}",
                    "intent": "Placeholder case",
                    "steps": [{"request": {"method": "POST", "path": "/"}}],
                    "expect": {"allowed_status": [400], "no_panic": True},
                }
                for i in range(1, 4)
            ]
        return common


class UnavailableProvider:
    def __init__(self, name: str) -> None:
        self.name = name

    async def generate(self, request: AgentRequest) -> object:
        del request
        raise ProviderUnavailableError(f"Provider {self.name!r} is not configured.")

    async def repair(
        self, request: AgentRequest, invalid_output: object, validation_error: str
    ) -> object:
        del request, invalid_output, validation_error
        raise ProviderUnavailableError(f"Provider {self.name!r} is not configured.")


class RetryingProvider:
    """Retry only known transient failures, with bounded exponential full jitter."""

    def __init__(
        self,
        provider: Provider,
        clock: Clock,
        rng: random.Random,
        *,
        max_attempts: int = 3,
        base_delay_seconds: float = 0.2,
    ) -> None:
        self._provider = provider
        self._clock = clock
        self._rng = rng
        self._max_attempts = max_attempts
        self._base_delay_seconds = base_delay_seconds
        self.temperature = 0.0

    async def generate(self, request: AgentRequest) -> object:
        return await self._retry(lambda: self._provider.generate(request))

    async def repair(
        self, request: AgentRequest, invalid_output: object, validation_error: str
    ) -> object:
        return await self._retry(
            lambda: self._provider.repair(request, invalid_output, validation_error)
        )

    async def _retry(self, call: Callable[[], Awaitable[T]]) -> T:
        for attempt in range(self._max_attempts):
            try:
                return await call()
            except ProviderTransientError:
                if attempt + 1 >= self._max_attempts:
                    raise
                cap = self._base_delay_seconds * (2**attempt)
                await self._clock.sleep(self._rng.uniform(0.0, cap))
        raise AssertionError("Retry loop did not return")


def create_provider(name: str, clock: Clock, rng: random.Random) -> Provider:
    """Expose only the fake provider until the user selects a real provider."""
    provider: Provider = FakeProvider() if name == "fake" else UnavailableProvider(name)
    return RetryingProvider(provider, clock, rng)
