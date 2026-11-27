from __future__ import annotations

import asyncio
import json
import tempfile
from pathlib import Path
from typing import Any

import pytest

from agents.provider import FakeProvider
from agents.replay import RecordingStore, RecordingUnavailable
from agents.service import AgentService

REPLAY_KEY = "sha256:" + "b" * 64
PROMPT_HASH = "sha256:" + "c" * 64


def request_payload() -> dict[str, Any]:
    return {
        "role": "detective",
        "meta": {
            "investigation_id": "inv-1",
            "prompt_version": "detective/v1",
            "policy_version": "v1",
            "llm_mode": "replay",
            "replay_key": REPLAY_KEY,
            "idempotency_key": "idempotency-1",
            "deadline_ms": 1000,
        },
        "incident_summary": "A request failed.",
        "evidence": [{"id": "E001", "kind": "log", "content": "failure", "untrusted": True}],
    }


def recording_response() -> dict[str, Any]:
    return {
        "role": "detective",
        "meta": {
            "provenance": "REPLAY",
            "replay_key": REPLAY_KEY,
            "model": "hand-written-fixture",
            "recording": {
                "origin": "hand-authored",
                "model": "hand-written-fixture",
                "recorded_at": "2026-11-26T10:00:00Z",
                "prompt_hash": PROMPT_HASH,
            },
        },
        "hypotheses": [
            {
                "id": "H1",
                "hypothesis": "Inspect the captured failure path.",
                "observation": "The request contains evidence to investigate.",
                "evidence": ["E001"],
                "contradicting_evidence": [],
                "experiment": {"change": "No change", "predicted_outcome": "No change"},
                "status": "SUSPECTED",
            }
        ],
    }


def write_recording(root: Path, body: object) -> None:
    directory = root / "detective"
    directory.mkdir(parents=True)
    (directory / (REPLAY_KEY.replace(":", "-") + ".json")).write_text(
        json.dumps(body), encoding="utf-8"
    )


def test_replay_exact_key_hit() -> None:
    async def run() -> dict[str, Any]:
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            expected = recording_response()
            write_recording(root, expected)
            return await AgentService(FakeProvider(), RecordingStore(root)).invoke(
                "detective", request_payload()
            )

    result = asyncio.run(run())
    assert result["meta"]["provenance"] == "REPLAY"
    assert result["meta"]["provider_requests"] == 0
    assert result["meta"]["recording"]["origin"] == "hand-authored"
    assert result["meta"]["replay_key"] == REPLAY_KEY


def test_replay_miss_is_explicit_error() -> None:
    async def run(root: Path) -> dict[str, Any]:
        return await AgentService(FakeProvider(), RecordingStore(root)).invoke(
            "detective", request_payload()
        )

    with tempfile.TemporaryDirectory() as temp_dir:
        result = asyncio.run(run(Path(temp_dir)))
    assert result["error_code"] == "RECORDED_RESPONSE_UNAVAILABLE"


def test_corrupt_recording_is_unavailable() -> None:
    import tempfile

    with tempfile.TemporaryDirectory() as temp_dir:
        root = Path(temp_dir)
        write_recording(root, "{")
        with_error = RecordingStore(root)
        with pytest.raises(RecordingUnavailable):
            with_error.load("detective", REPLAY_KEY)


def test_recording_without_origin_is_unavailable() -> None:
    with tempfile.TemporaryDirectory() as temp_dir:
        root = Path(temp_dir)
        response = recording_response()
        del response["meta"]["recording"]["origin"]
        write_recording(root, response)
        with pytest.raises(RecordingUnavailable):
            RecordingStore(root).load("detective", REPLAY_KEY)
