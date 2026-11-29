from __future__ import annotations

import asyncio
import hashlib
import json
from pathlib import Path
from typing import Any

import pytest
from pydantic import ValidationError

from agents.contracts_gen.agent_io import ProsecutorRequest, ProsecutorResponse
from agents.prosecutor import ProsecutorValidator, SemanticOutputError
from agents.provider import AgentRequest, FakeProvider
from agents.replay import RecordingStore
from agents.service import AgentService

REPLAY_KEY = "sha256:" + "1" * 64
CONTRACT = """
route: POST /api/payments
contract_version: 1
inspected_tables: [accounts, payments]
rules:
  - id: invalid_installments
    expect:
      allowed_status: [400, 422]
      error_code: INVALID_INSTALLMENTS
      row_effects:
        accounts: {unchanged: true}
        payments: {unchanged: true}
      outbound_calls:
        payment_gateway.charge: 0
        payment_gateway.refund: 0
  - id: valid_payment
    expect:
      allowed_status: [201]
      row_effects:
        accounts: {updated: 1}
        payments: {inserted: 1}
      outbound_calls:
        payment_gateway.charge: 1
        payment_gateway.refund: 0
      response_fields: [payment_id, amount]
"""


def prosecutor_request(contract: str = CONTRACT) -> ProsecutorRequest:
    return ProsecutorRequest.model_validate(
        {
            "role": "prosecutor",
            "meta": {
                "investigation_id": "inv-prosecutor",
                "prompt_version": "prosecutor/v1",
                "policy_version": "v1",
                "llm_mode": "live",
                "replay_key": REPLAY_KEY,
                "idempotency_key": "prosecutor-key-1",
                "deadline_ms": 5000,
            },
            "contract_yaml": contract,
            "captured_request": {
                "method": "POST",
                "path": "/api/payments",
                "body": {
                    "customer_id": "cus_demo",
                    "amount": 100,
                    "currency": "USD",
                    "installments": 0,
                },
            },
            "baseline_summary": "Captured request panicked.",
            "candidate_diff": "Candidate validates installments.",
        }
    )


def prosecutor_response(cases: list[dict[str, Any]] | None = None) -> ProsecutorResponse:
    if cases is None:
        cases = [
            {
                "case_id": f"P{index}",
                "intent": "Reject invalid installments without side effects",
                "contract_rule": "invalid_installments",
                "varies_from_capture": index != 1,
                "steps": [
                    {
                        "request": {
                            "method": "POST",
                            "path": "/api/payments",
                            "body": {
                                "customer_id": "cus_demo",
                                "amount": 100,
                                "currency": "USD",
                                "installments": 0 if index == 1 else -index,
                            },
                        }
                    }
                ],
                "expect": {
                    "allowed_status": [422],
                    "error_code": "INVALID_INSTALLMENTS",
                    "no_panic": True,
                    "row_effects": {"accounts": "unchanged", "payments": "no_insert"},
                    "outbound_calls": 0,
                },
            }
            for index in range(1, 7)
        ]
        for index, case in enumerate(cases, start=1):
            request = case["steps"][0]["request"]
            body = request["body"]
            if index <= 3:
                body["installments"] = 0 if index == 1 else -index
                case["varies_from_capture"] = index != 1
            else:
                case["contract_rule"] = "valid_payment"
                body["installments"] = index - 3
                case["expect"] = {
                    "allowed_status": [201],
                    "no_panic": True,
                    "row_effects": {"accounts": "per_contract", "payments": "insert_one"},
                    "outbound_calls": 1,
                    "required_fields": ["payment_id"],
                }
    return ProsecutorResponse.model_validate(
        {
            "role": "prosecutor",
            "meta": {
                "provenance": "LIVE",
                "replay_key": REPLAY_KEY,
                "model": "fake",
            },
            "cases": cases,
        }
    )


def test_valid_cases_pass_generated_prosecutor_schema_and_contract() -> None:
    ProsecutorValidator().validate(prosecutor_request(), prosecutor_response())


def test_generated_prosecutor_case_rejects_case_suite_id() -> None:
    raw = prosecutor_response().model_dump(mode="json")
    raw["cases"][0]["case_id"] = "PT1"
    with pytest.raises(ValidationError, match="case_id"):
        ProsecutorResponse.model_validate(raw)


def test_generated_prosecutor_case_requires_contract_rule() -> None:
    raw = prosecutor_response().model_dump(mode="json")
    del raw["cases"][0]["contract_rule"]
    with pytest.raises(ValidationError, match="contract_rule"):
        ProsecutorResponse.model_validate(raw)


def test_less_than_half_varied_cases_are_rejected() -> None:
    response = prosecutor_response()
    for case in response.cases[1:]:
        case.steps[0].request.body["installments"] = 0
    with pytest.raises(SemanticOutputError, match="At least half"):
        ProsecutorValidator().validate(prosecutor_request(), response)


def test_fewer_than_six_cases_are_rejected() -> None:
    response = prosecutor_response()
    response.cases = response.cases[:3]
    with pytest.raises(SemanticOutputError, match="at least six"):
        ProsecutorValidator().validate(prosecutor_request(), response)


def test_fewer_than_three_cases_in_a_contract_branch_are_rejected() -> None:
    response = prosecutor_response()
    response.cases = response.cases[:4]
    for index, original in enumerate(response.cases[:2], start=5):
        duplicate = original.model_copy(deep=True)
        duplicate.case_id = f"P{index}"
        response.cases.append(duplicate)
    with pytest.raises(SemanticOutputError, match="three accepted cases per contract branch"):
        ProsecutorValidator().validate(prosecutor_request(), response)


def test_error_code_not_allowed_by_contract_is_rejected() -> None:
    response = prosecutor_response()
    response.cases[0].expect.error_code = "FREE_TEXT_ERROR"
    with pytest.raises(SemanticOutputError, match="error_code"):
        ProsecutorValidator().validate(prosecutor_request(), response)


def test_unexpected_case_expectation_field_fails_generated_schema() -> None:
    raw = prosecutor_response().model_dump(mode="json")
    raw["cases"][0]["expect"]["free_text_error"] = "anything"
    with pytest.raises(ValidationError):
        ProsecutorResponse.model_validate(raw)


def test_prompt_is_versioned_and_forbids_generated_code() -> None:
    prompt = Path(__file__).parents[1] / "prompts" / "prosecutor" / "v2.md"
    text = " ".join(prompt.read_text(encoding="utf-8").lower().split())
    assert "declarative http cases only" in text
    assert "at least half" in text
    assert "at least 6 cases" in text
    assert "at least 3" in text and "valid branch" in text and "invalid branch" in text


class PromptVersionFakeProvider(FakeProvider):
    def __init__(self) -> None:
        self.prompt_versions: list[str] = []

    async def generate(self, request: AgentRequest) -> object:
        self.prompt_versions.append(request.meta.prompt_version)
        response = prosecutor_response().model_dump(mode="json")
        response["meta"]["replay_key"] = request.meta.replay_key
        return response


def _request_payload(*, prompt_version: str, replay_key: str, llm_mode: str) -> dict[str, Any]:
    payload = prosecutor_request().model_dump(mode="json")
    payload["meta"]["prompt_version"] = prompt_version
    payload["meta"]["replay_key"] = replay_key
    payload["meta"]["llm_mode"] = llm_mode
    return payload


def test_prosecutor_v3_prompt_version_is_loaded_with_its_replay_key() -> None:
    v2_key = "sha256:" + "2" * 64
    v3_key = "sha256:" + "3" * 64
    assert v2_key != v3_key
    provider = PromptVersionFakeProvider()
    payload = _request_payload(prompt_version="prosecutor/v3", replay_key=v3_key, llm_mode="live")

    response = asyncio.run(AgentService(provider).invoke("prosecutor", payload))

    assert provider.prompt_versions == ["prosecutor/v3"]
    assert response["role"] == "prosecutor"
    assert response["meta"]["replay_key"] == v3_key


def test_v3_replay_key_does_not_fall_back_to_a_v2_recording(tmp_path: Path) -> None:
    v2_key = "sha256:" + "2" * 64
    v3_key = "sha256:" + "3" * 64
    recording = prosecutor_response().model_dump(mode="json")
    recording["meta"].update(
        {
            "provenance": "REPLAY",
            "replay_key": v2_key,
            "recording": {
                "origin": "live-recorded",
                "model": "fake",
                "recorded_at": "2026-11-29T00:00:00Z",
                "prompt_hash": "sha256:" + "a" * 64,
            },
        }
    )
    recording_dir = tmp_path / "prosecutor"
    recording_dir.mkdir()
    (recording_dir / f"{v2_key.replace(':', '-')}.json").write_text(
        json.dumps(recording), encoding="utf-8"
    )
    service = AgentService(FakeProvider(), recordings=RecordingStore(tmp_path))

    v2_response = asyncio.run(
        service.invoke(
            "prosecutor",
            _request_payload(prompt_version="prosecutor/v2", replay_key=v2_key, llm_mode="replay"),
        )
    )
    v3_response = asyncio.run(
        service.invoke(
            "prosecutor",
            _request_payload(prompt_version="prosecutor/v3", replay_key=v3_key, llm_mode="replay"),
        )
    )

    assert v2_response["meta"]["replay_key"] == v2_key
    assert v3_response["error_code"] == "RECORDED_RESPONSE_UNAVAILABLE"
    assert v3_response["replay_key"] == v3_key


def test_prosecutor_v1_and_v2_prompt_hashes_are_unchanged() -> None:
    prompt_dir = Path(__file__).parents[1] / "prompts" / "prosecutor"
    expected_hashes = {
        "v1.md": "914adeac71c19413ba7b1ec9f18c79f7f8d79076e753adab1235afce591e826d",
        "v2.md": "be01f6d7b72d091ccc8f74d718b6999783459f4d831103aef1eb78e8f1c8138e",
    }
    for filename, expected_hash in expected_hashes.items():
        prompt_bytes = (prompt_dir / filename).read_bytes()
        assert hashlib.sha256(prompt_bytes).hexdigest() == expected_hash


def test_prosecutor_v3_prompt_adds_refund_setup_and_preserves_v2_rules() -> None:
    prompt = Path(__file__).parents[1] / "prompts" / "prosecutor" / "v3.md"
    text = " ".join(prompt.read_text(encoding="utf-8").lower().split())

    assert "database starts with no payments" in text
    assert "post /api/payments" in text
    assert "cus_p1" in text
    assert "payment_id" in text and "json pointer" in text
    assert "${payment_id}" in text
    assert "last step" in text and "contract_rule" in text
    assert "at least 6 cases" in text
    assert "at least 3" in text and "valid branch" in text and "invalid branch" in text
    assert "at least half" in text
    assert "do not include holdout inputs" in text
    assert "do not invent error codes" in text
