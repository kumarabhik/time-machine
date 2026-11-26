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


def test_every_demo_recording_is_labeled_and_schema_valid() -> None:
    files = sorted(RECORDINGS_DIR.glob("*/*.json"))
    assert len(files) == 3
    for path in files:
        role = path.parent.name
        model = RESPONSE_MODELS[role]
        raw: Any = json.loads(path.read_text(encoding="utf-8"))
        response = model.model_validate(raw)
        assert response.meta.provenance is Provenance.REPLAY
        recording = response.meta.recording
        assert recording is not None
        assert recording.origin.value == "hand-authored"
        assert recording.model
        assert recording.recorded_at.tzinfo is not None
        assert recording.prompt_hash.startswith("sha256:")
