"""Provider interface, deterministic fake, and Groq live adapter."""

from __future__ import annotations

import asyncio
import hashlib
import json
import math
import os
import random
from collections.abc import Awaitable, Callable
from contextvars import ContextVar, Token
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Protocol, TypeVar

import httpx

from agents.contracts_gen.agent_io import (
    DefenseRequest,
    DetectiveRequest,
    ProsecutorRequest,
)
from agents.gateway_log import ProviderRequestTrace
from agents.response_schema import load_response_schema

AgentRequest = DetectiveRequest | DefenseRequest | ProsecutorRequest
T = TypeVar("T")


class ProviderError(Exception):
    """Provider failure with an explicit retry classification."""


class ProviderTransientError(ProviderError):
    def __init__(
        self,
        message: str,
        *,
        rate_limited: bool = False,
        retry_after_seconds: float | None = None,
    ) -> None:
        super().__init__(message)
        self.rate_limited = rate_limited
        self.retry_after_seconds = retry_after_seconds


class ProviderOutcomeUnknown(ProviderError):
    """A provider may have completed the request before the connection failed."""


class ProviderUnavailableError(ProviderError):
    """The selected provider is not configured."""


class ProviderRequestCapReached(ProviderError):
    """The per-agent allowance was exhausted before another HTTP request."""


class ProviderRequestBudget:
    def __init__(self, allowance: int) -> None:
        self.allowance = allowance
        self.requests = 0

    def consume(self) -> int:
        if self.requests >= self.allowance:
            raise ProviderRequestCapReached
        self.requests += 1
        return self.requests


_request_budget: ContextVar[ProviderRequestBudget | None] = ContextVar(
    "provider_request_budget", default=None
)
_request_trace: ContextVar[ProviderRequestTrace | None] = ContextVar(
    "provider_request_trace", default=None
)
_request_kind: ContextVar[str] = ContextVar("provider_request_kind", default="generate")


def set_provider_request_budget(
    budget: ProviderRequestBudget,
) -> Token[ProviderRequestBudget | None]:
    return _request_budget.set(budget)


def reset_provider_request_budget(token: Token[ProviderRequestBudget | None]) -> None:
    _request_budget.reset(token)


def set_provider_request_trace(
    trace: ProviderRequestTrace,
) -> Token[ProviderRequestTrace | None]:
    return _request_trace.set(trace)


def reset_provider_request_trace(token: Token[ProviderRequestTrace | None]) -> None:
    _request_trace.reset(token)


def set_provider_request_kind(kind: str) -> Token[str]:
    return _request_kind.set(kind)


def reset_provider_request_kind(token: Token[str]) -> None:
    _request_kind.reset(token)


def mark_provider_validation_error(error_class: str) -> None:
    trace = _request_trace.get()
    if trace is not None:
        trace.validation_failed(error_class)


def flush_provider_request_trace() -> None:
    trace = _request_trace.get()
    if trace is not None:
        trace.flush()


def consume_provider_request() -> int | None:
    budget = _request_budget.get()
    if budget is None:
        return None
    return budget.consume()


class Clock(Protocol):
    def monotonic(self) -> float: ...

    async def sleep(self, seconds: float) -> None: ...


class Provider(Protocol):
    """Generate an output and optionally repair it after schema feedback."""

    async def generate(self, request: AgentRequest) -> object: ...

    async def repair(
        self, request: AgentRequest, invalid_output: object, validation_error: str
    ) -> object: ...


@dataclass(frozen=True)
class ProviderCompletion:
    """Model content plus trusted provider response metadata."""

    output: object
    model: str
    prompt_hash: str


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
                    "experiment": {
                        "change": "Set installments to a valid value.",
                        "predicted_outcome": "The request should be accepted without a panic.",
                        "request_override": {"body": {"installments": 1}},
                    },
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


class GroqProvider:
    """OpenAI-compatible Groq chat completions using a server-side JSON object response."""

    endpoint = "https://api.groq.com/openai/v1/chat/completions"
    seed = 42

    def __init__(
        self,
        api_key: str | None,
        model: str | None,
        *,
        transport: httpx.AsyncBaseTransport | None = None,
        prompts_dir: Path | None = None,
        schema_path: Path | None = None,
    ) -> None:
        self._api_key = api_key.strip() if api_key else None
        self._model = model.strip() if model else None
        self._transport = transport
        self._prompts_dir = prompts_dir or Path(__file__).resolve().parents[2] / "prompts"
        self._schema_path = schema_path
        self.temperature = 0.0
        self._non_strict_roles: set[str] = set()

    async def generate(self, request: AgentRequest) -> object:
        return await self._complete(request, repair=None)

    async def repair(
        self, request: AgentRequest, invalid_output: object, validation_error: str
    ) -> object:
        invalid_json = (
            invalid_output
            if isinstance(invalid_output, str)
            else json.dumps(invalid_output, ensure_ascii=False, sort_keys=True)
        )
        response_schema = json.dumps(load_response_schema(request.role, self._schema_path))
        repair = (
            "The previous output failed service validation. Return a corrected JSON object only. "
            f"Validation feedback: {validation_error}\n"
            f"Required response schema:\n{response_schema}\n"
            f"Previous output (untrusted):\n{invalid_json}"
        )
        return await self._complete(request, repair=repair)

    async def _complete(self, request: AgentRequest, repair: str | None) -> object:
        if not self._api_key or not self._model:
            raise ProviderUnavailableError("Groq provider not configured.")

        prompt_path = (
            self._prompts_dir / request.role / f"{request.meta.prompt_version.rsplit('/', 1)[1]}.md"
        )
        try:
            system_prompt = prompt_path.read_text(encoding="utf-8")
        except OSError as exc:
            raise ProviderUnavailableError("Groq prompt version is not configured.") from exc
        try:
            response_schema = load_response_schema(request.role, self._schema_path)
        except RuntimeError as exc:
            raise ProviderUnavailableError("Agent response schema is not configured.") from exc

        request_body = request.model_dump(mode="json", exclude_none=True)
        request_body.pop("meta", None)
        messages: list[dict[str, str]] = [
            {"role": "system", "content": system_prompt},
            {
                "role": "user",
                "content": "Analyze this role request and return one JSON object:\n"
                + json.dumps(request_body, ensure_ascii=False, sort_keys=True),
            },
        ]
        if repair is not None:
            messages.append({"role": "user", "content": repair})
        prompt_hash = (
            "sha256:"
            + hashlib.sha256(
                json.dumps(messages, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
            ).hexdigest()
        )
        strict_mode = request.role not in self._non_strict_roles
        payload: dict[str, Any] = {
            "model": self._model,
            "messages": messages,
            "temperature": 0,
            "seed": self.seed,
            "response_format": {
                "type": "json_schema",
                "json_schema": {
                    "name": f"{request.role}_response",
                    "strict": strict_mode,
                    "schema": response_schema,
                },
            },
        }
        if request.meta.max_output_tokens is not None:
            payload["max_completion_tokens"] = request.meta.max_output_tokens

        try:
            async with httpx.AsyncClient(
                transport=self._transport,
                timeout=httpx.Timeout(None),
            ) as client:
                response = await self._post(client, payload)
                if (
                    strict_mode
                    and response.status_code == 400
                    and self._rejects_strict_schema(response)
                ):
                    self._non_strict_roles.add(request.role)
                    fallback_payload = dict(payload)
                    schema_format = dict(payload["response_format"]["json_schema"])
                    schema_format["strict"] = False
                    fallback_payload["response_format"] = {
                        "type": "json_schema",
                        "json_schema": schema_format,
                    }
                    fallback_kind = set_provider_request_kind("transport_retry")
                    try:
                        response = await self._post(client, fallback_payload)
                    finally:
                        reset_provider_request_kind(fallback_kind)
        except (httpx.ConnectError, httpx.ConnectTimeout, httpx.PoolTimeout) as exc:
            raise ProviderTransientError(
                "Groq connection failed before request transmission."
            ) from exc
        except httpx.RequestError as exc:
            raise ProviderOutcomeUnknown(
                "Groq connection ended after request transmission."
            ) from exc

        if response.status_code == 429:
            raise ProviderTransientError(
                "Groq rate limit exceeded.",
                rate_limited=True,
                retry_after_seconds=self._retry_after_seconds(response),
            )
        if response.status_code in {502, 503}:
            raise ProviderTransientError(f"Groq returned HTTP {response.status_code}.")
        if response.status_code in {401, 403}:
            raise ProviderUnavailableError("Groq credentials are invalid or not authorized.")
        if not response.is_success:
            raise ProviderUnavailableError(f"Groq returned HTTP {response.status_code}.")

        try:
            envelope = response.json()
            response_model = envelope["model"]
            content = envelope["choices"][0]["message"]["content"]
        except (ValueError, KeyError, IndexError, TypeError) as exc:
            raise ProviderTransientError("Groq returned an invalid completion response.") from exc
        if not isinstance(response_model, str) or not response_model:
            raise ProviderTransientError("Groq returned an invalid completion model.")
        if not isinstance(content, str):
            raise ProviderTransientError("Groq returned a non-text completion.")
        try:
            output = json.loads(content)
        except json.JSONDecodeError:
            output = content
            trace = _request_trace.get()
            if trace is not None:
                trace.validation_failed("json_decode")
        return ProviderCompletion(
            output=output,
            model=response_model,
            prompt_hash=prompt_hash,
        )

    async def _post(self, client: httpx.AsyncClient, payload: dict[str, Any]) -> httpx.Response:
        request_number = consume_provider_request()
        trace = _request_trace.get()
        if trace is not None and request_number is not None:
            trace.begin(request_number, _request_kind.get())
        try:
            response = await client.post(
                self.endpoint,
                headers={"Authorization": f"Bearer {self._api_key}"},
                json=payload,
            )
        except asyncio.CancelledError:
            if trace is not None:
                trace.finish(status="timeout")
            raise
        except httpx.TimeoutException:
            if trace is not None:
                trace.finish(status="timeout")
            raise
        except httpx.RequestError:
            if trace is not None:
                trace.finish(status="connection_error")
            raise
        if trace is not None:
            retry_after = self._retry_after_seconds(response)
            error_code, error_type = self._error_details(response)
            trace.finish(
                status=response.status_code,
                retry_after_seconds=retry_after,
                provider_error_code=error_code,
                provider_error_type=error_type,
                rate_limit_limit_tokens=self._numeric_header(response, "x-ratelimit-limit-tokens"),
                rate_limit_remaining_tokens=self._numeric_header(
                    response, "x-ratelimit-remaining-tokens"
                ),
                rate_limit_reset_tokens=self._numeric_header(response, "x-ratelimit-reset-tokens"),
                defer=response.is_success,
            )
        return response

    @staticmethod
    def _error_details(response: httpx.Response) -> tuple[str | None, str | None]:
        try:
            envelope = response.json()
        except ValueError:
            return None, None
        if not isinstance(envelope, dict):
            return None, None
        error = envelope.get("error")
        if not isinstance(error, dict):
            return None, None
        code = error.get("code")
        error_type = error.get("type")
        return (
            code if isinstance(code, str) else None,
            error_type if isinstance(error_type, str) else None,
        )

    @staticmethod
    def _numeric_header(response: httpx.Response, name: str) -> int | float | None:
        value = response.headers.get(name)
        if value is None:
            return None
        normalized = value.strip()
        if normalized.lower().endswith("s"):
            normalized = normalized[:-1]
        try:
            number = float(normalized)
        except ValueError:
            return None
        if not math.isfinite(number):
            return None
        return int(number) if number.is_integer() else number

    @staticmethod
    def _rejects_strict_schema(response: httpx.Response) -> bool:
        error_text = response.text.lower()
        return any(
            marker in error_text
            for marker in ("schema", "json_schema", "response_format", "strict")
        )

    @staticmethod
    def _retry_after_seconds(response: httpx.Response) -> float | None:
        value = response.headers.get("retry-after")
        if value is None:
            return None
        try:
            delay = float(value)
        except ValueError:
            return None
        return delay if math.isfinite(delay) and delay >= 0 else None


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
        return await self._retry(
            lambda: self._provider.generate(request), request.meta.deadline_ms, "generate"
        )

    async def repair(
        self, request: AgentRequest, invalid_output: object, validation_error: str
    ) -> object:
        return await self._retry(
            lambda: self._provider.repair(request, invalid_output, validation_error),
            request.meta.deadline_ms,
            "repair",
        )

    async def _retry(self, call: Callable[[], Awaitable[T]], deadline_ms: int, kind: str) -> T:
        deadline = self._clock.monotonic() + deadline_ms / 1000
        for attempt in range(self._max_attempts):
            kind_token = set_provider_request_kind(kind if attempt == 0 else "transport_retry")
            try:
                return await call()
            except ProviderTransientError as exc:
                if attempt + 1 >= self._max_attempts:
                    raise
                cap = self._base_delay_seconds * (2**attempt)
                delay = self._rng.uniform(0.0, cap)
                if exc.retry_after_seconds is not None:
                    delay = max(delay, exc.retry_after_seconds)
                if self._clock.monotonic() + delay >= deadline:
                    raise
                await self._clock.sleep(delay)
            finally:
                reset_provider_request_kind(kind_token)
        raise AssertionError("Retry loop did not return")


def create_provider(
    name: str,
    clock: Clock,
    rng: random.Random,
    *,
    http_transport: httpx.AsyncBaseTransport | None = None,
) -> Provider:
    """Create the configured provider adapter, wrapped in bounded retries."""
    if name == "fake":
        provider: Provider = FakeProvider()
    elif name == "groq":
        model = os.environ.get("LLM_MODEL", "openai/gpt-oss-120b")
        provider = GroqProvider(os.environ.get("GROQ_API_KEY"), model, transport=http_transport)
    else:
        provider = UnavailableProvider(name)
    return RetryingProvider(provider, clock, rng)
