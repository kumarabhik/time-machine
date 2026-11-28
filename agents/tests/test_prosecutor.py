from __future__ import annotations

from typing import Any

import pytest
from pydantic import ValidationError

from agents.contracts_gen.agent_io import ProsecutorRequest, ProsecutorResponse
from agents.prosecutor import ProsecutorValidator, SemanticOutputError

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
    from pathlib import Path

    prompt = Path(__file__).parents[1] / "prompts" / "prosecutor" / "v1.md"
    text = " ".join(prompt.read_text(encoding="utf-8").lower().split())
    assert "declarative http cases only" in text
    assert "at least half" in text
    assert "at least 6 cases" in text
    assert "at least 3" in text and "valid branch" in text and "invalid branch" in text
