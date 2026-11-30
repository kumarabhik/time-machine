"""Role request parsing, output validation, and one repair attempt."""

from __future__ import annotations

import asyncio
import json
import os
import re
import tempfile
from collections.abc import Awaitable
from contextlib import suppress
from datetime import UTC, datetime
from pathlib import Path
from typing import Any, TypeVar, cast

from pydantic import BaseModel, ValidationError

from agents.clock import Clock, SystemClock
from agents.contracts_gen.agent_io import (
    AgentError,
    DefenseRequest,
    DefenseResponse,
    DetectiveRequest,
    DetectiveResponse,
    ErrorCode,
    ProsecutorRequest,
    ProsecutorResponse,
)
from agents.defense import (
    DefenseEditSearchError,
    UnknownEvidenceCitation,
    validate_defense_edit_searches,
    validate_defense_output,
)
from agents.detective import validate_detective_experiments
from agents.gateway_log import GatewayLogger, ProviderRequestTrace
from agents.idempotency import (
    IdempotencyConflict,
    IdempotencyStore,
    IdempotencyUncertain,
    OutcomeUncertain,
)
from agents.prosecutor import ProsecutorValidator, SemanticOutputError
from agents.provider import (
    Provider,
    ProviderCompletion,
    ProviderOutcomeUnknown,
    ProviderRequestBudget,
    ProviderRequestCapReached,
    ProviderTransientError,
    ProviderUnavailableError,
    flush_provider_request_trace,
    mark_provider_validation_error,
    reset_provider_request_budget,
    reset_provider_request_trace,
    set_provider_request_budget,
    set_provider_request_trace,
)
from agents.replay import RecordingStore, RecordingUnavailable, unavailable_error

REQUEST_MODELS: dict[str, type[BaseModel]] = {
    "detective": DetectiveRequest,
    "defense": DefenseRequest,
    "prosecutor": ProsecutorRequest,
}
RESPONSE_MODELS: dict[str, type[BaseModel]] = {
    "detective": DetectiveResponse,
    "defense": DefenseResponse,
    "prosecutor": ProsecutorResponse,
}
T = TypeVar("T")


class ProviderTimeoutError(Exception):
    """The provider call or repair exceeded the request deadline."""


class AgentRequestError(ValueError):
    """A schema-valid request violates a role-specific request rule."""


class AgentService:
    def __init__(
        self,
        provider: Provider,
        recordings: RecordingStore | None = None,
        idempotency: IdempotencyStore | None = None,
        clock: Clock | None = None,
        prosecutor_validator: ProsecutorValidator | None = None,
        gateway_logger: GatewayLogger | None = None,
        recording_candidates_dir: Path | None = None,
    ) -> None:
        self._provider = provider
        self._recordings = recordings
        self._idempotency = idempotency
        self._clock = clock or SystemClock()
        self._prosecutor_validator = prosecutor_validator or ProsecutorValidator()
        data_dir = Path(os.environ.get("AGENT_DATA_DIR", "var/agents"))
        self._recording_candidates_dir = recording_candidates_dir or data_dir / "recorded"
        self._gateway_logger = gateway_logger or GatewayLogger(data_dir / "calls.jsonl")

    @staticmethod
    def _validate_prompt_version(
        request: DetectiveRequest | DefenseRequest | ProsecutorRequest,
    ) -> bool:
        version_match = re.fullmatch(rf"{request.role}/v([0-9]+)", request.meta.prompt_version)
        if version_match is None:
            return False
        prompt_path = (
            Path(__file__).resolve().parents[2]
            / "prompts"
            / request.role
            / (f"v{version_match.group(1)}.md")
        )
        return prompt_path.is_file()

    async def invoke(self, role: str, raw_request: dict[str, Any]) -> dict[str, Any]:
        started = self._clock.monotonic()
        meta = raw_request.get("meta")
        meta_dict = meta if isinstance(meta, dict) else {}
        replay_key = meta_dict.get("replay_key")
        idempotency_key = meta_dict.get("idempotency_key")
        input_hash = GatewayLogger.input_hash(raw_request)
        model: str | None = None
        outcome = "ERROR"
        try:
            response = await self._invoke_request(role, raw_request)
            response_meta = response.get("meta")
            if isinstance(response_meta, dict) and isinstance(response_meta.get("model"), str):
                model = response_meta["model"]
            error_code = response.get("error_code")
            outcome = str(error_code) if isinstance(error_code, str) else "RESPONSE"
            return response
        except asyncio.CancelledError:
            outcome = "CANCELLED"
            raise
        except Exception as exc:
            outcome = f"ERROR:{type(exc).__name__}"
            raise
        finally:
            latency_ms = max(0, round((self._clock.monotonic() - started) * 1000))
            self._gateway_logger.append(
                role=role,
                replay_key=replay_key if isinstance(replay_key, str) else None,
                idempotency_key=(idempotency_key if isinstance(idempotency_key, str) else None),
                model=model,
                latency_ms=latency_ms,
                outcome=outcome,
                input_hash=input_hash,
            )

    async def _invoke_request(self, role: str, raw_request: dict[str, Any]) -> dict[str, Any]:
        request_model = REQUEST_MODELS.get(role)
        response_model = RESPONSE_MODELS.get(role)
        if request_model is None or response_model is None:
            return AgentError(
                error_code=ErrorCode.PROVIDER_UNAVAILABLE,
                message="Unknown agent role.",
            ).model_dump(mode="json", exclude_none=True)
        request = request_model.model_validate(raw_request)
        if not isinstance(request, (DetectiveRequest, DefenseRequest, ProsecutorRequest)):
            raise TypeError("Role request model did not produce an agent request")
        if isinstance(request, DefenseRequest) and request.meta.attempt_number is None:
            raise AgentRequestError("Defense request must include meta.attempt_number.")
        if isinstance(request, DefenseRequest) and any(
            "holdout" in feedback.lower() and feedback.strip().lower() != "holdout failed"
            for feedback in request.feedback
        ):
            raise AgentRequestError(
                "Defense feedback may reveal only the exact marker 'holdout failed'."
            )
        if not self._validate_prompt_version(request):
            return AgentError(
                error_code=ErrorCode.PROVIDER_UNAVAILABLE,
                message=f"Prompt version {request.meta.prompt_version!r} is not configured.",
                retryable=False,
            ).model_dump(mode="json", exclude_none=True)

        async def execute() -> dict[str, Any]:
            return await self._invoke(request, role, response_model)

        if self._idempotency is None:
            try:
                return await execute()
            except OutcomeUncertain:
                return self._uncertain_error()
        try:
            return await self._idempotency.run(request.meta.idempotency_key, raw_request, execute)
        except IdempotencyConflict:
            return AgentError(
                error_code=ErrorCode.IDEMPOTENCY_KEY_REUSED,
                message="Idempotency key was reused with a different request.",
                replay_key=request.meta.replay_key,
            ).model_dump(mode="json", exclude_none=True)
        except IdempotencyUncertain:
            return self._uncertain_error()
        except OutcomeUncertain:
            return self._uncertain_error()

    async def _invoke(
        self,
        request: DetectiveRequest | DefenseRequest | ProsecutorRequest,
        role: str,
        response_model: type[BaseModel],
    ) -> dict[str, Any]:
        if request.meta.llm_mode.value == "replay":
            if self._recordings is None:
                return unavailable_error(request.meta.replay_key)
            try:
                response = self._recordings.load(role, request.meta.replay_key)
                response["meta"]["provider_requests"] = 0
                return response
            except RecordingUnavailable:
                return unavailable_error(request.meta.replay_key)

        allowance = request.meta.max_provider_requests
        budget = ProviderRequestBudget(allowance if allowance is not None else 6)
        budget_token = set_provider_request_budget(budget)
        trace = ProviderRequestTrace(
            self._gateway_logger,
            idempotency_key=request.meta.idempotency_key,
            replay_key=request.meta.replay_key,
            role=role,
        )
        trace_token = set_provider_request_trace(trace)
        deadline = self._clock.monotonic() + request.meta.deadline_ms / 1000
        try:
            output = await self._within_deadline(self._provider.generate(request), deadline)
            for retry_used in (False, True):
                candidate, repair_input = self._response_candidate(output, role, request)
                try:
                    validated = response_model.model_validate(candidate)
                    if isinstance(request, DetectiveRequest) and isinstance(
                        validated, DetectiveResponse
                    ):
                        validate_detective_experiments(validated)
                    if isinstance(request, ProsecutorRequest) and isinstance(
                        validated, ProsecutorResponse
                    ):
                        self._prosecutor_validator.validate(request, validated)
                    if isinstance(request, DefenseRequest) and isinstance(
                        validated, DefenseResponse
                    ):
                        try:
                            validate_defense_output(request, validated)
                            validate_defense_edit_searches(request, validated)
                        except UnknownEvidenceCitation as exc:
                            mark_provider_validation_error("unknown_evidence_id")
                            return AgentError(
                                error_code=ErrorCode.UNKNOWN_EVIDENCE_ID,
                                message=str(exc),
                                replay_key=request.meta.replay_key,
                            ).model_dump(mode="json", exclude_none=True)
                except DefenseEditSearchError as exc:
                    mark_provider_validation_error("search_text")
                    if retry_used:
                        response = validated.model_dump(mode="json", exclude_none=True)
                        response["meta"]["repair_retry_used"] = True
                        response["meta"]["provider_requests"] = budget.requests
                        if isinstance(output, ProviderCompletion):
                            self._store_recording_candidate(
                                role,
                                request.meta.replay_key,
                                response,
                                output,
                            )
                        return response
                    output = await self._within_deadline(
                        self._provider.repair(request, repair_input, str(exc)), deadline
                    )
                    continue
                except (ValidationError, SemanticOutputError) as exc:
                    mark_provider_validation_error(
                        "schema" if isinstance(exc, ValidationError) else "semantic"
                    )
                    if retry_used:
                        return AgentError(
                            error_code=ErrorCode.SCHEMA_INVALID_AFTER_RETRY,
                            message="Provider output remained invalid after one repair retry.",
                            replay_key=request.meta.replay_key,
                        ).model_dump(mode="json", exclude_none=True)
                    output = await self._within_deadline(
                        self._provider.repair(request, repair_input, str(exc)), deadline
                    )
                    continue
                response = validated.model_dump(mode="json", exclude_none=True)
                if isinstance(request, DetectiveRequest) and isinstance(
                    validated, DetectiveResponse
                ):
                    known_ids = {item.id for item in request.evidence}
                    hypotheses = validated.hypotheses
                    unknown_ids = {
                        evidence_id
                        for hypothesis in hypotheses
                        for evidence_id in [
                            *(str(item.root) for item in hypothesis.evidence),
                            *hypothesis.contradicting_evidence,
                        ]
                        if evidence_id not in known_ids
                    }
                    if unknown_ids:
                        mark_provider_validation_error("unknown_evidence_id")
                        return AgentError(
                            error_code=ErrorCode.UNKNOWN_EVIDENCE_ID,
                            message="Detective output cites evidence IDs absent from the request.",
                            replay_key=request.meta.replay_key,
                        ).model_dump(mode="json", exclude_none=True)
                response["meta"]["repair_retry_used"] = retry_used
                response["meta"]["provider_requests"] = budget.requests
                if isinstance(output, ProviderCompletion):
                    self._store_recording_candidate(
                        role,
                        request.meta.replay_key,
                        response,
                        output,
                    )
                return response
        except ProviderRequestCapReached:
            return AgentError(
                error_code=ErrorCode.PROVIDER_REQUEST_CAP_REACHED,
                message="Provider request allowance was exhausted.",
                retryable=False,
            ).model_dump(mode="json", exclude_none=True)
        except ProviderTimeoutError:
            return self._timeout_error()
        except ProviderOutcomeUnknown as exc:
            raise OutcomeUncertain from exc
        except ProviderTransientError as exc:
            code = (
                ErrorCode.PROVIDER_RATE_LIMITED
                if exc.rate_limited
                else ErrorCode.PROVIDER_UNAVAILABLE
            )
            return AgentError(
                error_code=code,
                message=str(exc),
                retryable=True,
            ).model_dump(mode="json", exclude_none=True)
        except ProviderUnavailableError as exc:
            return AgentError(
                error_code=ErrorCode.PROVIDER_UNAVAILABLE,
                message=str(exc),
                retryable=False,
            ).model_dump(mode="json", exclude_none=True)
        finally:
            flush_provider_request_trace()
            reset_provider_request_trace(trace_token)
            reset_provider_request_budget(budget_token)
        raise AssertionError("Output validation loop did not return")

    def _store_recording_candidate(
        self,
        role: str,
        replay_key: str,
        response: dict[str, Any],
        completion: ProviderCompletion,
    ) -> None:
        candidate = json.loads(json.dumps(response))
        candidate_meta = candidate["meta"]
        candidate_meta["provenance"] = "REPLAY"
        candidate_meta["model"] = completion.model
        candidate_meta["recording"] = {
            "origin": "live-recorded",
            "model": completion.model,
            "recorded_at": datetime.now(UTC).isoformat(),
            "prompt_hash": completion.prompt_hash,
        }
        filename = replay_key.replace(":", "-") + ".json"
        target = self._recording_candidates_dir / role / filename
        target.parent.mkdir(parents=True, exist_ok=True)
        temporary_path: Path | None = None
        try:
            with tempfile.NamedTemporaryFile(
                mode="w",
                encoding="utf-8",
                dir=target.parent,
                prefix=f".{target.name}.",
                suffix=".tmp",
                delete=False,
            ) as temporary_file:
                temporary_path = Path(temporary_file.name)
                json.dump(candidate, temporary_file, ensure_ascii=False, indent=2)
                temporary_file.write("\n")
            os.replace(temporary_path, target)
        finally:
            if temporary_path is not None:
                temporary_path.unlink(missing_ok=True)

    @staticmethod
    def _response_candidate(
        output: object,
        role: str,
        request: DetectiveRequest | DefenseRequest | ProsecutorRequest,
    ) -> tuple[object, object]:
        provider_completion = output if isinstance(output, ProviderCompletion) else None
        model_output = provider_completion.output if provider_completion is not None else output
        if not isinstance(model_output, dict):
            return model_output, model_output

        candidate = dict(model_output)
        candidate["role"] = role
        existing_meta = candidate.get("meta")
        meta = dict(existing_meta) if isinstance(existing_meta, dict) else {}
        meta["provenance"] = "LIVE"
        meta["replay_key"] = request.meta.replay_key
        if provider_completion is not None:
            meta = {
                "provenance": "LIVE",
                "replay_key": request.meta.replay_key,
                "model": provider_completion.model,
            }
        candidate["meta"] = meta
        return candidate, model_output

    async def _within_deadline(self, call: Awaitable[T], deadline: float) -> T:
        remaining = deadline - self._clock.monotonic()
        if remaining <= 0:
            raise ProviderTimeoutError
        provider_task: asyncio.Future[T] = asyncio.ensure_future(call)
        timer_task = asyncio.create_task(self._clock.sleep(remaining))
        futures = cast(set[asyncio.Future[object]], {provider_task, timer_task})
        done, _ = await asyncio.wait(futures, return_when=asyncio.FIRST_COMPLETED)
        if provider_task in done:
            timer_task.cancel()
            with suppress(asyncio.CancelledError):
                await timer_task
            return await provider_task
        provider_task.cancel()
        with suppress(asyncio.CancelledError):
            await provider_task
        raise ProviderTimeoutError

    @staticmethod
    def _timeout_error() -> dict[str, Any]:
        return AgentError(
            error_code=ErrorCode.PROVIDER_TIMEOUT,
            message="Provider call exceeded its deadline.",
            retryable=True,
        ).model_dump(mode="json", exclude_none=True)

    @staticmethod
    def _uncertain_error() -> dict[str, Any]:
        return AgentError(
            error_code=ErrorCode.PROVIDER_UNAVAILABLE,
            message="Provider call outcome is UNCERTAIN; this idempotency key will not be retried.",
            retryable=False,
        ).model_dump(mode="json", exclude_none=True)
