from __future__ import annotations

from typing import Any

import pytest

from agents.response_schema import load_response_schema


@pytest.mark.parametrize("role", ["detective", "defense", "prosecutor"])
def test_response_schema_comes_from_contract_without_service_fields(role: str) -> None:
    schema = load_response_schema(role)

    assert schema["type"] == "object"
    assert "role" not in schema["properties"]
    assert "meta" not in schema["properties"]
    assert schema["additionalProperties"] is False
    assert schema["required"] == list(schema["properties"])


def test_detective_schema_requires_every_contract_hypothesis_field() -> None:
    schema = load_response_schema("detective")
    hypothesis_schema = schema["properties"]["hypotheses"]["items"]

    assert hypothesis_schema["additionalProperties"] is False
    assert hypothesis_schema["required"] == list(hypothesis_schema["properties"])
    assert set(hypothesis_schema["properties"]) == {
        "id",
        "hypothesis",
        "observation",
        "evidence",
        "contradicting_evidence",
        "experiment",
        "status",
        "rank",
    }
    assert hypothesis_schema["properties"]["rank"]["anyOf"][-1] == {"type": "null"}


def test_contract_open_objects_keep_their_schema_for_non_strict_fallback() -> None:
    schema = load_response_schema("prosecutor")
    steps = schema["properties"]["cases"]["items"]["properties"]["steps"]
    body_schema: Any = steps["items"]["properties"]["request"]["properties"]["body"]

    assert body_schema == {"anyOf": [{}, {"type": "null"}]}
