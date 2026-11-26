from __future__ import annotations

import asyncio
import json
import tempfile
from pathlib import Path
from typing import Any

import pytest
from pydantic import ValidationError

from agents.contracts_gen.agent_io import DefenseRequest, ProsecutorRequest
from agents.gateway_log import GatewayLogger
from agents.provider import FakeProvider
from agents.service import AgentRequestError, AgentService


def defense_request() -> dict[str, Any]:
    return {
        "role": "defense",
        "meta": {
            "investigation_id": "inv-boundary",
            "prompt_version": "defense/v1",
            "policy_version": "v1",
            "llm_mode": "live",
            "replay_key": "sha256:" + "3" * 64,
            "idempotency_key": "boundary-key-1",
            "deadline_ms": 5000,
            "attempt_number": 1,
        },
        "hypotheses": [
            {
                "id": "H1",
                "hypothesis": "An invalid value causes a panic.",
                "observation": "The baseline panicked.",
                "evidence": ["E001"],
                "contradicting_evidence": [],
                "experiment": {"change": "Use a valid value", "predicted_outcome": "No panic"},
                "status": "SUSPECTED",
            }
        ],
        "editable_files": [{"path": "demo/payment-service-go/payment.go", "content": "source"}],
        "feedback": ["visible case failed"],
    }


def prosecutor_request() -> dict[str, Any]:
    return {
        "role": "prosecutor",
        "meta": {
            "investigation_id": "inv-boundary",
            "prompt_version": "prosecutor/v1",
            "policy_version": "v1",
            "llm_mode": "live",
            "replay_key": "sha256:" + "4" * 64,
            "idempotency_key": "boundary-key-2",
            "deadline_ms": 5000,
        },
        "contract_yaml": "route: POST /api/payments\nrules: []",
        "captured_request": {"method": "POST", "path": "/api/payments", "body": {}},
        "baseline_summary": "Baseline failed.",
        "candidate_diff": "Candidate diff.",
    }


def test_defense_and_prosecutor_reject_holdout_fields_and_contract_leak() -> None:
    defense = defense_request()
    defense["holdouts"] = [{"request": {"body": {"secret": "value"}}}]
    with pytest.raises(ValidationError):
        DefenseRequest.model_validate(defense)

    defense = defense_request()
    defense["contract_yaml"] = "private contract truth"
    with pytest.raises(ValidationError):
        DefenseRequest.model_validate(defense)

    prosecutor = prosecutor_request()
    prosecutor["holdouts"] = [{"request": {"body": {"secret": "value"}}}]
    with pytest.raises(ValidationError):
        ProsecutorRequest.model_validate(prosecutor)


def test_defense_holdout_feedback_must_be_only_the_safe_marker() -> None:
    payload = defense_request()
    payload["feedback"] = ["holdout failed with customer_id cus_secret and amount 100"]
    with pytest.raises(AgentRequestError, match="exact marker"):
        asyncio.run(AgentService(FakeProvider()).invoke("defense", payload))


def test_gateway_log_appends_one_hash_only_record_per_call() -> None:
    async def run(log_path: Path) -> None:
        service = AgentService(FakeProvider(), gateway_logger=GatewayLogger(log_path))
        payload = defense_request()
        payload["editable_files"][0]["content"] = "private marker must not be logged"
        await service.invoke("defense", payload)
        await service.invoke("defense", payload)

    with tempfile.TemporaryDirectory() as temp_dir:
        log_path = Path(temp_dir) / "calls.jsonl"
        asyncio.run(run(log_path))
        lines = log_path.read_text(encoding="utf-8").splitlines()

    assert len(lines) == 2
    records = [json.loads(line) for line in lines]
    for record in records:
        assert set(record) == {
            "role",
            "replay_key",
            "idempotency_key",
            "model",
            "latency_ms",
            "outcome",
            "input_hash",
        }
        assert record["role"] == "defense"
        assert record["model"] == "fake"
        assert record["outcome"] == "RESPONSE"
        assert record["latency_ms"] >= 0
        assert record["input_hash"].startswith("sha256:")
        assert "private marker" not in json.dumps(record)
