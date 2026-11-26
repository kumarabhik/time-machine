from __future__ import annotations

import asyncio
from typing import Any

import pytest
from pydantic import ValidationError

from agents.contracts_gen.agent_io import DefenseRequest
from agents.provider import AgentRequest, FakeProvider
from agents.service import AgentRequestError, AgentService

REPLAY_KEY = "sha256:" + "2" * 64
ALLOWED_PATH = "demo/payment-service-go/payment.go"


def request_payload(path: str = ALLOWED_PATH) -> dict[str, Any]:
    return {
        "role": "defense",
        "meta": {
            "investigation_id": "inv-defense",
            "prompt_version": "defense/v1",
            "policy_version": "v1",
            "llm_mode": "live",
            "replay_key": REPLAY_KEY,
            "idempotency_key": "defense-key-1",
            "deadline_ms": 5000,
            "attempt_number": 1,
        },
        "hypotheses": [
            {
                "id": "H1",
                "hypothesis": "Installments need validation.",
                "observation": "A zero value triggered a panic.",
                "evidence": ["E001"],
                "contradicting_evidence": [],
                "experiment": {"change": "Use a positive value", "predicted_outcome": "No panic"},
                "status": "SUSPECTED",
            }
        ],
        "editable_files": [{"path": path, "content": "func validate() {}\n"}],
        "feedback": ["The baseline panic reproduced."],
    }


class BadPathProvider(FakeProvider):
    def __init__(self, path: str, bad_evidence: bool = False) -> None:
        self.path = path
        self.bad_evidence = bad_evidence
        self.repairs = 0

    async def generate(self, request: AgentRequest) -> object:
        output = await super().generate(request)
        assert isinstance(output, dict)
        output["edits"][0]["path"] = self.path
        if self.bad_evidence:
            output["rationale_evidence"] = ["E999"]
        return output

    async def repair(
        self, request: AgentRequest, invalid_output: object, validation_error: str
    ) -> object:
        self.repairs += 1
        return await self.generate(request)


def test_allowed_search_replace_edit_passes() -> None:
    response = asyncio.run(AgentService(FakeProvider()).invoke("defense", request_payload()))
    assert response.get("edits"), response
    assert response["edits"][0]["path"] == ALLOWED_PATH
    assert response["rationale_evidence"] == ["E001"]


@pytest.mark.parametrize(
    "blocked_path",
    [
        "tests/unit.go",
        "demo/protected-tests/secret.go",
        "contracts/business/payments.yaml",
        "demo/holdouts/case.json",
        "demo/mocks/plan.json",
        "go.mod",
        "go.sum",
        "vendor/example.go",
        "db/migrations/0001.sql",
        "agents/Dockerfile",
        "demo/.tm.Dockerfile",
        "../outside.go",
        "C:/outside.go",
    ],
)
def test_blocked_or_unsafe_paths_are_rejected(blocked_path: str) -> None:
    provider = BadPathProvider(blocked_path)
    response = asyncio.run(
        AgentService(provider).invoke("defense", request_payload(path=blocked_path))
    )
    assert provider.repairs == 1
    assert response["error_code"] == "SCHEMA_INVALID_AFTER_RETRY"


def test_path_outside_request_allowlist_is_rejected() -> None:
    provider = BadPathProvider("demo/other.go")
    response = asyncio.run(AgentService(provider).invoke("defense", request_payload()))
    assert response["error_code"] == "SCHEMA_INVALID_AFTER_RETRY"


def test_rationale_must_cite_request_evidence() -> None:
    provider = BadPathProvider(ALLOWED_PATH, bad_evidence=True)
    response = asyncio.run(AgentService(provider).invoke("defense", request_payload()))
    assert response["error_code"] == "UNKNOWN_EVIDENCE_ID"


def test_attempt_number_is_required_and_limited_to_three() -> None:
    missing = request_payload()
    del missing["meta"]["attempt_number"]
    with pytest.raises(AgentRequestError, match="attempt_number"):
        asyncio.run(AgentService(FakeProvider()).invoke("defense", missing))

    too_many = request_payload()
    too_many["meta"]["attempt_number"] = 4
    with pytest.raises(ValidationError):
        DefenseRequest.model_validate(too_many)


def test_prompt_is_versioned_and_limits_defense_to_allowlisted_edits() -> None:
    from pathlib import Path

    prompt = Path(__file__).parents[1] / "prompts" / "defense" / "v1.md"
    text = " ".join(prompt.read_text(encoding="utf-8").lower().split())
    assert "editable_files" in text
    assert "limited to 1 through 3" in text
