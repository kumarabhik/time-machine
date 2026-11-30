from __future__ import annotations

import asyncio
import hashlib
import json
from pathlib import Path
from typing import Any

import pytest
from pydantic import ValidationError

from agents.contracts_gen.agent_io import DefenseRequest
from agents.provider import AgentRequest, FakeProvider, consume_provider_request
from agents.replay import RecordingStore
from agents.service import AgentRequestError, AgentService

REPLAY_KEY = "sha256:" + "2" * 64
ALLOWED_PATH = "demo/payment-service-go/payment.go"


def request_payload(
    path: str = ALLOWED_PATH, content: str = "func validate() {}\n"
) -> dict[str, Any]:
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
        "editable_files": [{"path": path, "content": content}],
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


class DefenseEditProvider(FakeProvider):
    def __init__(self, first_search: str, repaired_search: str | None = None) -> None:
        self.first_search = first_search
        self.repaired_search = repaired_search
        self.repairs: list[str] = []
        self.prompt_versions: list[str] = []
        self.sent_requests = 0

    def _output(self, request: AgentRequest, search: str) -> dict[str, Any]:
        assert isinstance(request, DefenseRequest)
        return {
            "role": "defense",
            "meta": {"provenance": "LIVE", "replay_key": request.meta.replay_key, "model": "fake"},
            "edits": [
                {"path": request.editable_files[0].path, "search": search, "replace": "return 1"}
            ],
            "rationale_evidence": ["E001"],
        }

    async def generate(self, request: AgentRequest) -> object:
        assert isinstance(request, DefenseRequest)
        self.prompt_versions.append(request.meta.prompt_version)
        consume_provider_request()
        self.sent_requests += 1
        return self._output(request, self.first_search)

    async def repair(
        self, request: AgentRequest, invalid_output: object, validation_error: str
    ) -> object:
        del invalid_output
        self.repairs.append(validation_error)
        consume_provider_request()
        self.sent_requests += 1
        return self._output(request, self.repaired_search or self.first_search)


def test_allowed_search_replace_edit_passes() -> None:
    response = asyncio.run(
        AgentService(FakeProvider()).invoke("defense", request_payload(content="placeholder\n"))
    )
    assert response.get("edits"), response
    assert response["edits"][0]["path"] == ALLOWED_PATH
    assert response["rationale_evidence"] == ["E001"]


def test_valid_single_line_edit_is_checked_against_supplied_file_text() -> None:
    provider = DefenseEditProvider("return nil")
    response = asyncio.run(
        AgentService(provider).invoke(
            "defense", request_payload(content="func f() {\n\treturn nil\n}\n")
        )
    )

    assert provider.repairs == []
    assert response["edits"][0]["search"] == "return nil"
    assert provider.sent_requests == 1


def test_missing_search_is_repaired_once_with_edit_number_and_search_prefix() -> None:
    provider = DefenseEditProvider("return missing", "return nil")
    response = asyncio.run(
        AgentService(provider).invoke(
            "defense", request_payload(content="func f() {\n\treturn nil\n}\n")
        )
    )

    assert len(provider.repairs) == 1
    assert "edit 1 of 1: search text not found" in provider.repairs[0]
    assert "return missing" in provider.repairs[0][:100]
    assert response["edits"][0]["search"] == "return nil"
    assert response["meta"]["repair_retry_used"] is True
    assert provider.sent_requests == 2


def test_search_still_missing_after_repair_returns_answer_as_is() -> None:
    provider = DefenseEditProvider("return missing", "still missing")
    response = asyncio.run(
        AgentService(provider).invoke(
            "defense", request_payload(content="func f() {\n\treturn nil\n}\n")
        )
    )

    assert len(provider.repairs) == 1
    assert response["edits"][0]["search"] == "still missing"
    assert response["meta"]["repair_retry_used"] is True
    assert "error_code" not in response


def test_search_repair_stops_at_provider_request_allowance() -> None:
    payload = request_payload(content="func f() {\n\treturn nil\n}\n")
    payload["meta"]["max_provider_requests"] = 1
    provider = DefenseEditProvider("return missing", "return nil")
    response = asyncio.run(AgentService(provider).invoke("defense", payload))

    assert response["error_code"] == "PROVIDER_REQUEST_CAP_REACHED"
    assert provider.sent_requests == 1
    assert len(provider.repairs) == 1


def test_defense_v2_prompt_is_versioned_and_v1_is_unchanged() -> None:
    prompt_dir = Path(__file__).parents[1] / "prompts" / "defense"
    v1 = (prompt_dir / "v1.md").read_bytes()
    v2 = (prompt_dir / "v2.md").read_bytes()

    assert (
        hashlib.sha256(v1).hexdigest()
        == "1bda60ed1a1dff238dbaf59b1b50a91958b3308c97f709c7717731cb904afaf5"
    )
    assert v2.startswith(v1.replace(b"# Defense prompt v1", b"# Defense prompt v2", 1))
    rules = v2[len(v1) :].decode("utf-8").lower()
    assert "one line" in rules and "never search a multi-line" in rules
    assert "exactly once" in rules and "edits are applied in order" in rules
    assert "edit n of m: search text not found" in rules


def test_defense_v2_is_selected_with_its_distinct_replay_key(tmp_path: Path) -> None:
    v1_key = "sha256:" + "1" * 64
    v2_key = "sha256:" + "2" * 64
    assert v1_key != v2_key
    request = request_payload(content="func f() {\n\treturn nil\n}\n")
    request["meta"]["prompt_version"] = "defense/v2"
    request["meta"]["replay_key"] = v2_key
    provider = DefenseEditProvider("return nil")

    response = asyncio.run(AgentService(provider).invoke("defense", request))

    assert provider.prompt_versions == ["defense/v2"]
    assert response["meta"]["replay_key"] == v2_key

    old_response = provider._output(DefenseRequest.model_validate(request), "return nil")
    old_response["meta"].update(
        {
            "provenance": "REPLAY",
            "replay_key": v1_key,
            "recording": {
                "origin": "live-recorded",
                "model": "fake",
                "recorded_at": "2026-11-29T00:00:00Z",
                "prompt_hash": "sha256:" + "a" * 64,
            },
        }
    )
    directory = tmp_path / "defense"
    directory.mkdir()
    (directory / f"{v1_key.replace(':', '-')}.json").write_text(
        json.dumps(old_response), encoding="utf-8"
    )
    replay_request = request_payload(content="func f() {\n\treturn nil\n}\n")
    replay_request["meta"].update(
        {"prompt_version": "defense/v2", "replay_key": v2_key, "llm_mode": "replay"}
    )
    replay_provider = DefenseEditProvider("return missing")

    replay_result = asyncio.run(
        AgentService(replay_provider, recordings=RecordingStore(tmp_path)).invoke(
            "defense", replay_request
        )
    )

    assert replay_result["error_code"] == "RECORDED_RESPONSE_UNAVAILABLE"
    assert replay_result["replay_key"] == v2_key
    assert replay_provider.sent_requests == 0


def test_replay_skips_defense_edit_search_validation(tmp_path: Path) -> None:
    v2_key = "sha256:" + "2" * 64
    request = request_payload(content="func f() {\n\treturn nil\n}\n")
    request["meta"].update(
        {"prompt_version": "defense/v2", "replay_key": v2_key, "llm_mode": "replay"}
    )
    parsed_request = DefenseRequest.model_validate(request)
    recording = DefenseEditProvider("return missing")._output(parsed_request, "return missing")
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
    directory = tmp_path / "defense"
    directory.mkdir()
    (directory / f"{v2_key.replace(':', '-')}.json").write_text(
        json.dumps(recording), encoding="utf-8"
    )
    provider = DefenseEditProvider("return nil")

    response = asyncio.run(
        AgentService(provider, recordings=RecordingStore(tmp_path)).invoke("defense", request)
    )

    assert response["edits"][0]["search"] == "return missing"
    assert response["meta"]["provider_requests"] == 0
    assert provider.sent_requests == 0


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
