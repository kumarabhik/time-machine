"""Strict, key-addressed response recordings."""

from __future__ import annotations

import json
import re
from pathlib import Path
from typing import Any

from pydantic import BaseModel, ValidationError

from agents.contracts_gen.agent_io import (
    AgentError,
    DefenseResponse,
    DetectiveResponse,
    ErrorCode,
    ProsecutorResponse,
    Provenance,
)

REPLAY_KEY_PATTERN = re.compile(r"^sha256:[0-9a-f]{64}$")
RESPONSE_MODELS: dict[str, type[BaseModel]] = {
    "detective": DetectiveResponse,
    "defense": DefenseResponse,
    "prosecutor": ProsecutorResponse,
}


class RecordingUnavailable(Exception):
    """The exact requested recording is missing or unusable."""


class ReplayCompletenessError(RecordingUnavailable):
    """A required replay key has no usable recording."""


def check_required_recordings(store: RecordingStore, keys_file: Path) -> int:
    """Load every listed key, stopping at the first missing or invalid recording."""
    checked = 0
    for line_number, raw_line in enumerate(keys_file.read_text(encoding="utf-8").splitlines(), 1):
        line = raw_line.strip()
        if not line or line.startswith("#"):
            continue
        parts = line.split()
        if len(parts) != 2:
            raise ValueError(f"Invalid required replay key at {keys_file}:{line_number}.")
        role, replay_key = parts
        try:
            store.load(role, replay_key)
        except RecordingUnavailable as exc:
            raise ReplayCompletenessError(
                f"RECORDED_RESPONSE_UNAVAILABLE for {role} {replay_key} "
                f"(required-keys line {line_number})."
            ) from exc
        checked += 1
    return checked


class RecordingStore:
    def __init__(self, root: Path) -> None:
        self.root = root

    def load(self, role: str, replay_key: str) -> dict[str, Any]:
        model = RESPONSE_MODELS.get(role)
        if model is None or REPLAY_KEY_PATTERN.fullmatch(replay_key) is None:
            raise RecordingUnavailable("Unknown role or invalid replay key.")

        # ':' is not a legal Windows filename character; replacing it is reversible
        # because replay keys have a fixed, validated prefix.
        filename = replay_key.replace(":", "-") + ".json"
        path = self.root / role / filename
        try:
            raw = json.loads(path.read_text(encoding="utf-8"))
        except (OSError, UnicodeError, json.JSONDecodeError) as exc:
            raise RecordingUnavailable("Recording is missing or corrupt.") from exc
        try:
            response = model.model_validate(raw)
        except ValidationError as exc:
            raise RecordingUnavailable(
                "Recording does not validate against its response model."
            ) from exc

        body = response.model_dump(mode="json", exclude_none=True)
        if body["meta"]["provenance"] != Provenance.REPLAY.value:
            raise RecordingUnavailable("Recording provenance must be REPLAY.")
        if body["meta"]["replay_key"] != replay_key:
            raise RecordingUnavailable("Recording key does not match the requested key.")
        recording = body["meta"].get("recording")
        if not isinstance(recording, dict) or not recording.get("origin"):
            raise RecordingUnavailable("Recording origin is required.")
        return body


def unavailable_error(replay_key: str) -> dict[str, Any]:
    return AgentError(
        error_code=ErrorCode.RECORDED_RESPONSE_UNAVAILABLE,
        message="No valid recording exists for the exact replay key.",
        replay_key=replay_key,
    ).model_dump(mode="json", exclude_none=True)
