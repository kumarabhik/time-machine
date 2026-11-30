from __future__ import annotations

import asyncio
import hashlib
import json
import random
from collections.abc import Callable
from pathlib import Path
from typing import Any

import httpx
import pytest

from agents.contracts_gen.agent_io import DefenseRequest, DetectiveRequest
from agents.gateway_log import GatewayLogger
from agents.idempotency import IdempotencyStore
from agents.provider import (
    FakeProvider,
    GroqProvider,
    RetryingProvider,
    create_provider,
)
from agents.replay import RecordingStore
from agents.response_schema import load_response_schema
from agents.service import AgentService

REPLAY_KEY = "sha256:" + "f" * 64
API_KEY = "groq-test-secret-do-not-log"
MODEL_ID = "openai/gpt-oss-120b"


class RecordingClock:
    def __init__(self) -> None:
        self.current = 0.0
        self.delays: list[float] = []

    def monotonic(self) -> float:
        return self.current

    async def sleep(self, seconds: float) -> None:
        self.delays.append(seconds)
        self.current += seconds


def payload(*, deadline_ms: int = 5000) -> dict[str, Any]:
    return {
        "role": "detective",
        "meta": {
            "investigation_id": "groq-test",
            "prompt_version": "detective/v1",
            "policy_version": "v1",
            "llm_mode": "live",
            "replay_key": REPLAY_KEY,
            "idempotency_key": "groq-test-key-1",
            "deadline_ms": deadline_ms,
            "max_output_tokens": 321,
        },
        "incident_summary": "A request failed.",
        "evidence": [{"id": "E001", "kind": "log", "content": "failure", "untrusted": True}],
    }


def defense_payload() -> dict[str, Any]:
    return {
        "role": "defense",
        "meta": {
            "investigation_id": "groq-defense-log",
            "prompt_version": "defense/v1",
            "policy_version": "v1",
            "llm_mode": "live",
            "replay_key": REPLAY_KEY,
            "idempotency_key": "groq-defense-search-key",
            "deadline_ms": 5000,
            "attempt_number": 1,
        },
        "hypotheses": [
            {
                "id": "H1",
                "hypothesis": "The failure needs a guard.",
                "observation": "The captured request triggered the failure.",
                "evidence": ["E001"],
                "contradicting_evidence": [],
                "experiment": {"change": "Add a guard.", "predicted_outcome": "No failure."},
                "status": "SUSPECTED",
            }
        ],
        "editable_files": [
            {"path": "demo/payment-service-go/payment.go", "content": "return nil\n"}
        ],
        "feedback": ["The baseline failure reproduced."],
    }


def set_provider_allowance(request_payload: dict[str, Any], allowance: int) -> None:
    request_payload["meta"]["max_provider_requests"] = allowance


def completion_content() -> str:
    request = DetectiveRequest.model_validate(payload())
    output = FakeProvider._response(request)
    output.pop("role")
    output.pop("meta")
    return json.dumps(output)


def completion_response(
    content: str,
    *,
    status: int = 200,
    model: str = "groq-returned-model",
    headers: dict[str, str] | None = None,
) -> httpx.Response:
    return httpx.Response(
        status,
        headers=headers,
        json={
            "model": model,
            "choices": [{"message": {"content": content}}],
        },
    )


def service_for(
    handler: Callable[[httpx.Request], httpx.Response | Any],
    tmp_path: Path,
    *,
    api_key: str | None = API_KEY,
    model: str | None = MODEL_ID,
    deadline_ms: int = 5000,
    idempotency: IdempotencyStore | None = None,
) -> tuple[AgentService, RecordingClock, list[httpx.Request], dict[str, Any]]:
    requests: list[httpx.Request] = []

    async def transport_handler(request: httpx.Request) -> httpx.Response:
        requests.append(request)
        result = handler(request)
        if asyncio.iscoroutine(result):
            return await result
        return result

    clock = RecordingClock()
    provider = RetryingProvider(
        GroqProvider(
            api_key,
            model,
            transport=httpx.MockTransport(transport_handler),
        ),
        clock,
        random.Random(7),
    )
    agent_service = AgentService(
        provider,
        idempotency=idempotency,
        gateway_logger=GatewayLogger(tmp_path / "calls.jsonl"),
        recording_candidates_dir=tmp_path / "recorded",
    )
    request_payload = payload(deadline_ms=deadline_ms)
    return agent_service, clock, requests, request_payload


def invoke(service: AgentService, request_payload: dict[str, Any]) -> dict[str, Any]:
    return asyncio.run(service.invoke("detective", request_payload))


def provider_log(path: Path) -> list[dict[str, Any]]:
    lines = (path / "calls.jsonl").read_text(encoding="utf-8").splitlines()
    records = [json.loads(line) for line in lines]
    return [record for record in records if "request_number" in record]


def test_groq_success_sends_expected_request_and_uses_response_model(tmp_path: Path) -> None:
    service, _, requests, request_payload = service_for(
        lambda _request: completion_response(completion_content()), tmp_path
    )

    result = invoke(service, request_payload)

    assert result["meta"]["provenance"] == "LIVE"
    assert result["meta"]["model"] == "groq-returned-model"
    assert result["meta"]["replay_key"] == REPLAY_KEY
    assert result["meta"]["provider_requests"] == 1
    assert result["role"] == "detective"
    sent = requests[0]
    assert str(sent.url) == GroqProvider.endpoint
    assert sent.headers["Authorization"] == f"Bearer {API_KEY}"
    body = json.loads(sent.content)
    assert body["model"] == MODEL_ID
    assert body["temperature"] == 0
    assert body["seed"] == 42
    assert body["max_completion_tokens"] == 321
    response_format = body["response_format"]
    assert response_format["type"] == "json_schema"
    json_schema = response_format["json_schema"]
    assert json_schema["name"] == "detective_response"
    assert json_schema["strict"] is True
    assert json_schema["schema"] == load_response_schema("detective")
    assert "role" not in json_schema["schema"]["properties"]
    assert "meta" not in json_schema["schema"]["properties"]
    assert json_schema["schema"]["additionalProperties"] is False
    assert "Authorization" not in (tmp_path / "calls.jsonl").read_text(encoding="utf-8")
    assert API_KEY not in (tmp_path / "calls.jsonl").read_text(encoding="utf-8")
    candidate_path = tmp_path / "recorded" / "detective" / f"{REPLAY_KEY.replace(':', '-')}.json"
    candidate = json.loads(candidate_path.read_text(encoding="utf-8"))
    loaded_candidate = RecordingStore(tmp_path / "recorded").load("detective", REPLAY_KEY)
    assert loaded_candidate["meta"]["recording"]["origin"] == "live-recorded"
    assert (
        loaded_candidate["meta"]["recording"]["prompt_hash"]
        == (candidate["meta"]["recording"]["prompt_hash"])
    )
    assert candidate["meta"]["provenance"] == "REPLAY"
    assert candidate["meta"]["model"] == "groq-returned-model"
    recording = candidate["meta"]["recording"]
    assert recording["origin"] == "live-recorded"
    assert recording["model"] == "groq-returned-model"
    assert recording["recorded_at"].endswith("+00:00")
    prompt_bytes = json.dumps(body["messages"], ensure_ascii=False, separators=(",", ":")).encode(
        "utf-8"
    )
    assert recording["prompt_hash"] == "sha256:" + hashlib.sha256(prompt_bytes).hexdigest()


@pytest.mark.parametrize("retry_after", [None, "0.5"])
def test_rate_limit_retries_and_honors_retry_after(tmp_path: Path, retry_after: str | None) -> None:
    responses = [
        completion_response(
            "rate limited",
            status=429,
            headers={"retry-after": retry_after} if retry_after is not None else None,
        ),
        completion_response(completion_content()),
    ]
    service, clock, requests, request_payload = service_for(
        lambda _request: responses.pop(0), tmp_path
    )

    result = invoke(service, request_payload)

    assert result["hypotheses"]
    assert len(requests) == 2
    if retry_after is not None:
        assert clock.delays[0] >= float(retry_after)
    else:
        assert len(clock.delays) == 1
    log = provider_log(tmp_path)
    assert len(log) == 2
    assert [entry["status"] for entry in log] == [429, 200]
    assert [entry["kind"] for entry in log] == ["generate", "transport_retry"]
    assert log[0]["retry_after_seconds"] == (
        float(retry_after) if retry_after is not None else None
    )
    assert [entry["request_number"] for entry in log] == [1, 2]


def test_rate_limit_retry_after_outside_deadline_is_not_retried(tmp_path: Path) -> None:
    service, clock, requests, request_payload = service_for(
        lambda _request: completion_response(
            "rate limited", status=429, headers={"retry-after": "6"}
        ),
        tmp_path,
        deadline_ms=5000,
    )

    result = invoke(service, request_payload)

    assert result["error_code"] == "PROVIDER_RATE_LIMITED"
    assert result["retryable"] is True
    assert len(requests) == 1
    assert clock.delays == []


def test_unsupported_strict_schema_retries_with_same_schema_non_strict(
    tmp_path: Path,
) -> None:
    responses = [
        httpx.Response(
            400,
            json={"error": {"message": "Unsupported JSON schema keyword: pattern"}},
        ),
        completion_response(completion_content()),
    ]
    service, _, requests, request_payload = service_for(lambda _request: responses.pop(0), tmp_path)

    result = invoke(service, request_payload)

    assert result["role"] == "detective"
    assert len(requests) == 2
    strict_format = json.loads(requests[0].content)["response_format"]["json_schema"]
    fallback_format = json.loads(requests[1].content)["response_format"]["json_schema"]
    assert strict_format["strict"] is True
    assert fallback_format["strict"] is False
    assert strict_format["schema"] == fallback_format["schema"]


@pytest.mark.parametrize("status", [502, 503])
def test_service_unavailable_retries_then_succeeds(tmp_path: Path, status: int) -> None:
    responses = [
        completion_response("unavailable", status=status),
        completion_response(completion_content()),
    ]
    service, clock, requests, request_payload = service_for(
        lambda _request: responses.pop(0), tmp_path
    )

    result = invoke(service, request_payload)

    assert result["hypotheses"]
    assert len(requests) == 2
    assert len(clock.delays) == 1


@pytest.mark.parametrize("status", [401, 403])
def test_unauthorized_is_non_retryable_and_does_not_expose_key(tmp_path: Path, status: int) -> None:
    service, clock, requests, request_payload = service_for(
        lambda _request: httpx.Response(status, json={"error": API_KEY}), tmp_path
    )

    result = invoke(service, request_payload)

    assert result["error_code"] == "PROVIDER_UNAVAILABLE"
    assert result["retryable"] is False
    assert "not authorized" in result["message"]
    assert API_KEY not in result["message"]
    assert len(requests) == 1
    assert clock.delays == []
    assert not (tmp_path / "recorded").exists()


def test_missing_key_or_model_is_non_retryable_and_never_calls_transport(
    tmp_path: Path,
) -> None:
    for api_key, model in [(None, MODEL_ID), (API_KEY, None)]:
        service, clock, requests, request_payload = service_for(
            lambda _request: pytest.fail("unconfigured Groq must not call HTTP"),
            tmp_path / f"case-{api_key is None}",
            api_key=api_key,
            model=model,
        )
        result = invoke(service, request_payload)
        assert result["error_code"] == "PROVIDER_UNAVAILABLE"
        assert result["retryable"] is False
        assert "not configured" in result["message"]
        assert requests == []
        assert clock.delays == []


def test_http_timeout_past_deadline_returns_provider_timeout(tmp_path: Path) -> None:
    async def hang(_request: httpx.Request) -> httpx.Response:
        await asyncio.Event().wait()
        raise AssertionError("unreachable")

    service, _, requests, request_payload = service_for(hang, tmp_path, deadline_ms=25)

    result = invoke(service, request_payload)

    assert result["error_code"] == "PROVIDER_TIMEOUT"
    assert len(requests) == 1
    log = provider_log(tmp_path)
    assert len(log) == 1
    assert log[0]["status"] == "timeout"


def test_timeout_result_is_not_cached_for_same_idempotency_key(tmp_path: Path) -> None:
    calls = 0

    async def timeout_once(_request: httpx.Request) -> httpx.Response:
        nonlocal calls
        calls += 1
        if calls == 1:
            await asyncio.Event().wait()
        return completion_response(completion_content())

    store = IdempotencyStore(tmp_path / "idempotency.sqlite3")
    service, _, requests, request_payload = service_for(
        timeout_once, tmp_path, deadline_ms=25, idempotency=store
    )

    first = invoke(service, request_payload)
    second = invoke(service, request_payload)

    assert first["error_code"] == "PROVIDER_TIMEOUT"
    assert second["role"] == "detective"
    assert calls == 2
    assert len(requests) == 2


def test_rate_limit_result_is_not_cached_for_same_idempotency_key(tmp_path: Path) -> None:
    responses = [
        completion_response("rate limited", status=429, headers={"retry-after": "6"}),
        completion_response(completion_content()),
    ]
    store = IdempotencyStore(tmp_path / "idempotency.sqlite3")
    service, _, requests, request_payload = service_for(
        lambda _request: responses.pop(0), tmp_path, idempotency=store
    )

    first = invoke(service, request_payload)
    second = invoke(service, request_payload)

    assert first["error_code"] == "PROVIDER_RATE_LIMITED"
    assert second["role"] == "detective"
    assert len(requests) == 2


def test_rate_limit_log_captures_codes_and_numeric_headers_without_message(
    tmp_path: Path,
) -> None:
    responses = [
        httpx.Response(
            429,
            headers={
                "retry-after": "0.5",
                "x-ratelimit-limit-tokens": "8000",
                "x-ratelimit-remaining-tokens": "100",
                "x-ratelimit-reset-tokens": "2.5s",
            },
            json={
                "error": {
                    "code": "rate_limit_exceeded",
                    "type": "tokens",
                    "message": "private quota details",
                }
            },
        ),
        completion_response(completion_content()),
    ]
    service, _, requests, request_payload = service_for(lambda _request: responses.pop(0), tmp_path)

    result = invoke(service, request_payload)

    assert result["role"] == "detective"
    assert len(requests) == 2
    first_log = provider_log(tmp_path)[0]
    assert first_log["provider_error_code"] == "rate_limit_exceeded"
    assert first_log["provider_error_type"] == "tokens"
    assert first_log["rate_limit_limit_tokens"] == 8000
    assert first_log["rate_limit_remaining_tokens"] == 100
    assert first_log["rate_limit_reset_tokens"] == 2.5
    assert "private quota details" not in (tmp_path / "calls.jsonl").read_text(encoding="utf-8")


def test_schema_invalid_after_retry_remains_cached(tmp_path: Path) -> None:
    store = IdempotencyStore(tmp_path / "idempotency.sqlite3")
    responses = [completion_response("not json"), completion_response("still not json")]
    service, _, requests, request_payload = service_for(
        lambda _request: responses.pop(0), tmp_path, idempotency=store
    )

    first = invoke(service, request_payload)
    second = invoke(service, request_payload)

    assert first["error_code"] == "SCHEMA_INVALID_AFTER_RETRY"
    assert second == first
    assert len(requests) == 2


def test_provider_request_cap_error_stays_cached(tmp_path: Path) -> None:
    store = IdempotencyStore(tmp_path / "idempotency.sqlite3")
    service, _, requests, request_payload = service_for(
        lambda _request: completion_response("busy", status=503),
        tmp_path,
        idempotency=store,
    )
    set_provider_allowance(request_payload, 1)

    first = invoke(service, request_payload)
    second = invoke(service, request_payload)

    assert first["error_code"] == "PROVIDER_REQUEST_CAP_REACHED"
    assert second == first
    assert len(requests) == 1


def test_connection_drop_after_send_is_uncertain_and_not_retried(tmp_path: Path) -> None:
    calls = 0

    def drop(_request: httpx.Request) -> httpx.Response:
        nonlocal calls
        calls += 1
        raise httpx.ReadError("socket dropped")

    store = IdempotencyStore(tmp_path / "calls.sqlite3")
    service, _, requests, request_payload = service_for(drop, tmp_path, idempotency=store)

    first = invoke(service, request_payload)
    second = invoke(service, request_payload)

    assert first["error_code"] == "PROVIDER_UNAVAILABLE"
    assert "UNCERTAIN" in first["message"]
    assert second == first
    assert calls == 1
    assert len(requests) == 1
    log = provider_log(tmp_path)
    assert len(log) == 1
    assert log[0]["status"] == "connection_error"


def test_invalid_json_is_repaired_once(tmp_path: Path) -> None:
    responses = [
        completion_response("not json"),
        completion_response(completion_content()),
    ]
    service, _, requests, request_payload = service_for(lambda _request: responses.pop(0), tmp_path)

    result = invoke(service, request_payload)

    assert result["meta"]["repair_retry_used"] is True
    assert result["meta"]["provider_requests"] == 2
    assert len(requests) == 2
    log = provider_log(tmp_path)
    assert len(log) == 2
    assert [entry["kind"] for entry in log] == ["generate", "repair"]
    assert log[0]["validation_error_class"] == "json_decode"
    assert "not json" not in (tmp_path / "calls.jsonl").read_text(encoding="utf-8")
    assert API_KEY not in (tmp_path / "calls.jsonl").read_text(encoding="utf-8")
    repair_messages = json.loads(requests[1].content)["messages"]
    assert repair_messages[-1]["role"] == "user"
    assert "previous output" in repair_messages[-1]["content"].lower()
    assert "required response schema" in repair_messages[-1]["content"].lower()
    assert "hypotheses" in repair_messages[-1]["content"]
    candidate_path = tmp_path / "recorded" / "detective" / f"{REPLAY_KEY.replace(':', '-')}.json"
    candidate = json.loads(candidate_path.read_text(encoding="utf-8"))
    prompt_bytes = json.dumps(repair_messages, ensure_ascii=False, separators=(",", ":")).encode(
        "utf-8"
    )
    assert candidate["meta"]["recording"]["prompt_hash"] == (
        "sha256:" + hashlib.sha256(prompt_bytes).hexdigest()
    )


def test_defense_search_text_failure_is_logged_as_search_text(tmp_path: Path) -> None:
    defense_request = DefenseRequest.model_validate(defense_payload())
    output = FakeProvider._response(defense_request)
    output.pop("role")
    output.pop("meta")
    output["edits"][0]["search"] = "text absent from editable file"
    content = json.dumps(output)
    service, _, requests, _ = service_for(lambda _request: completion_response(content), tmp_path)

    result = asyncio.run(service.invoke("defense", defense_payload()))

    assert result["meta"]["repair_retry_used"] is True
    assert len(requests) == 2
    log = provider_log(tmp_path)
    assert [entry["validation_error_class"] for entry in log] == ["search_text", "search_text"]


def test_transport_retries_stop_at_provider_request_allowance(tmp_path: Path) -> None:
    service, _, requests, request_payload = service_for(
        lambda _request: completion_response("busy", status=503), tmp_path
    )
    set_provider_allowance(request_payload, 2)

    result = invoke(service, request_payload)

    assert result["error_code"] == "PROVIDER_REQUEST_CAP_REACHED"
    assert len(requests) == 2
    log = provider_log(tmp_path)
    assert len(log) == 2
    assert [entry["status"] for entry in log] == [503, 503]
    assert [entry["request_number"] for entry in log] == [1, 2]
    assert [entry["kind"] for entry in log] == ["generate", "transport_retry"]


def test_absent_allowance_defaults_to_six_provider_requests(tmp_path: Path) -> None:
    responses = [
        completion_response("busy", status=503),
        completion_response("busy", status=503),
        completion_response("not json"),
        completion_response("busy", status=503),
        completion_response("busy", status=503),
        completion_response(completion_content()),
    ]
    service, _, requests, request_payload = service_for(lambda _request: responses.pop(0), tmp_path)

    result = invoke(service, request_payload)

    assert result["meta"]["provider_requests"] == 6
    assert result["meta"]["repair_retry_used"] is True
    assert len(requests) == 6


def test_strict_schema_fallback_counts_as_provider_request(tmp_path: Path) -> None:
    responses = [
        completion_response('"strict" schema not supported', status=400),
        completion_response(completion_content()),
    ]
    service, _, requests, request_payload = service_for(lambda _request: responses.pop(0), tmp_path)

    result = invoke(service, request_payload)

    assert result["meta"]["provider_requests"] == 2
    assert len(requests) == 2


def test_strict_rejection_is_remembered_for_generate_and_repair_and_error_is_sanitized(
    tmp_path: Path,
) -> None:
    responses = [
        httpx.Response(
            400,
            headers={
                "x-ratelimit-limit-tokens": "8000",
                "x-ratelimit-remaining-tokens": "7123",
                "x-ratelimit-reset-tokens": "1.5",
            },
            json={
                "error": {
                    "code": "invalid_json_schema",
                    "type": "invalid_request_error",
                    "message": "private provider detail: strict schema rejected",
                }
            },
        ),
        completion_response("not json"),
        completion_response(completion_content()),
        completion_response(completion_content()),
    ]
    service, _, requests, first_payload = service_for(lambda _request: responses.pop(0), tmp_path)

    first = invoke(service, first_payload)
    second_payload = payload()
    second_payload["meta"]["idempotency_key"] = "groq-test-key-next"
    second = invoke(service, second_payload)

    assert first["meta"]["repair_retry_used"] is True
    assert second["role"] == "detective"
    assert len(requests) == 4
    formats = [
        json.loads(request.content)["response_format"]["json_schema"] for request in requests
    ]
    assert [item["strict"] for item in formats] == [True, False, False, False]
    log = provider_log(tmp_path)
    assert log[0]["provider_error_code"] == "invalid_json_schema"
    assert log[0]["provider_error_type"] == "invalid_request_error"
    assert log[0]["rate_limit_limit_tokens"] == 8000
    assert log[0]["rate_limit_remaining_tokens"] == 7123
    assert log[0]["rate_limit_reset_tokens"] == 1.5
    logged = (tmp_path / "calls.jsonl").read_text(encoding="utf-8")
    assert "private provider detail" not in logged


def test_unrelated_groq_400_is_not_retried(tmp_path: Path) -> None:
    responses = [
        httpx.Response(
            400,
            json={
                "error": {
                    "code": "bad_request",
                    "type": "invalid_request_error",
                    "message": "invalid value",
                }
            },
        )
    ]
    service, _, requests, request_payload = service_for(lambda _request: responses.pop(0), tmp_path)

    result = invoke(service, request_payload)

    assert result["error_code"] == "PROVIDER_UNAVAILABLE"
    assert len(requests) == 1
    assert json.loads(requests[0].content)["response_format"]["json_schema"]["strict"] is True


def test_repair_and_transport_retries_share_one_allowance(tmp_path: Path) -> None:
    responses = [
        completion_response("not json"),
        completion_response("busy", status=503),
    ]
    service, _, requests, request_payload = service_for(lambda _request: responses.pop(0), tmp_path)
    set_provider_allowance(request_payload, 2)

    result = invoke(service, request_payload)

    assert result["error_code"] == "PROVIDER_REQUEST_CAP_REACHED"
    assert len(requests) == 2


def test_invalid_json_twice_returns_schema_error(tmp_path: Path) -> None:
    responses = [completion_response("not json"), completion_response("still not json")]
    service, _, requests, request_payload = service_for(lambda _request: responses.pop(0), tmp_path)

    result = invoke(service, request_payload)

    assert result["error_code"] == "SCHEMA_INVALID_AFTER_RETRY"
    assert len(requests) == 2
    assert not (tmp_path / "recorded").exists()


@pytest.mark.parametrize(
    ("configured_model", "expected_model"),
    [(None, "openai/gpt-oss-120b"), ("openai/gpt-oss-20b", "openai/gpt-oss-20b")],
)
def test_factory_reads_groq_key_and_model_from_environment(
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
    configured_model: str | None,
    expected_model: str,
) -> None:
    monkeypatch.setenv("GROQ_API_KEY", API_KEY)
    if configured_model is None:
        monkeypatch.delenv("LLM_MODEL", raising=False)
    else:
        monkeypatch.setenv("LLM_MODEL", configured_model)
    requests: list[httpx.Request] = []

    async def handler(request: httpx.Request) -> httpx.Response:
        requests.append(request)
        return completion_response(completion_content())

    factory_clock = RecordingClock()
    provider = create_provider(
        "groq",
        factory_clock,
        random.Random(4),
        http_transport=httpx.MockTransport(handler),
    )
    service = AgentService(
        provider,
        gateway_logger=GatewayLogger(tmp_path / "calls.jsonl"),
        recording_candidates_dir=tmp_path / "recorded",
    )

    result = asyncio.run(service.invoke("detective", payload()))

    assert result["meta"]["model"] == "groq-returned-model"
    assert json.loads(requests[0].content)["model"] == expected_model
