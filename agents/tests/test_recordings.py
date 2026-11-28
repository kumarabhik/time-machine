from __future__ import annotations

import json
from pathlib import Path
from typing import Any

from pydantic import BaseModel

from agents.contracts_gen.agent_io import (
    DefenseResponse,
    DetectiveResponse,
    ProsecutorResponse,
    Provenance,
)

RESPONSE_MODELS: dict[str, type[BaseModel]] = {
    "detective": DetectiveResponse,
    "defense": DefenseResponse,
    "prosecutor": ProsecutorResponse,
}
RECORDINGS_DIR = Path(__file__).parents[1] / "recordings"
LIVE_RECORDINGS = {
    "defense/sha256-16d7f68cd5ee63ce11d1aabc3843c77bd85c05af3ce38dadee4116a322945c96.json",
    "defense/sha256-8b2f28bdd4bed17649d53c5a21109cba582aa6ab53133501e1cce7b206a4b1f1.json",
    "detective/sha256-f1ef0f6915bd10f5f2de826e2fae55a7c5f54034668e2ad4c599c4bfa421297e.json",
    "prosecutor/sha256-34ffe884020aec5d1be988d690e1420d9a66d3995d534a23203b272e05a2ac7e.json",
}


def test_every_demo_recording_is_labeled_and_schema_valid() -> None:
    files = sorted(RECORDINGS_DIR.glob("*/*.json"))
    assert len(files) == 6
    for path in files:
        role = path.parent.name
        model = RESPONSE_MODELS[role]
        raw: Any = json.loads(path.read_text(encoding="utf-8"))
        response = model.model_validate(raw)
        assert response.meta.provenance is Provenance.REPLAY
        recording = response.meta.recording
        assert recording is not None
        relative_path = path.relative_to(RECORDINGS_DIR).as_posix()
        expected_origin = "live-recorded" if relative_path in LIVE_RECORDINGS else "hand-authored"
        assert recording.origin.value == expected_origin
        assert recording.model
        assert recording.recorded_at.tzinfo is not None
        assert recording.prompt_hash.startswith("sha256:")
        if role == "detective":
            allowed = {f"E00{index}" for index in range(1, 6)}
            assert all(
                str(evidence.root) in allowed
                for hypothesis in response.hypotheses
                for evidence in hypothesis.evidence
            )
            assert all(
                evidence_id in allowed
                for hypothesis in response.hypotheses
                for evidence_id in hypothesis.contradicting_evidence
            )


def test_live_recorded_demo_keys_are_registered_as_required() -> None:
    required_keys = {
        line.strip()
        for line in (RECORDINGS_DIR / "required-keys.txt").read_text(encoding="utf-8").splitlines()
        if line.strip() and not line.lstrip().startswith("#")
    }
    assert required_keys == {
        "defense sha256:16d7f68cd5ee63ce11d1aabc3843c77bd85c05af3ce38dadee4116a322945c96",
        "defense sha256:8b2f28bdd4bed17649d53c5a21109cba582aa6ab53133501e1cce7b206a4b1f1",
        "detective sha256:f1ef0f6915bd10f5f2de826e2fae55a7c5f54034668e2ad4c599c4bfa421297e",
        "prosecutor sha256:34ffe884020aec5d1be988d690e1420d9a66d3995d534a23203b272e05a2ac7e",
    }
