from __future__ import annotations

import json
from pathlib import Path

import pytest

from agents.replay import (
    RecordingStore,
    ReplayCompletenessError,
    check_required_recordings,
)

RECORDINGS_DIR = Path(__file__).parents[1] / "recordings"


def test_completeness_stops_at_first_missing_recording(tmp_path: Path) -> None:
    keys_file = tmp_path / "required-keys.txt"
    keys_file.write_text(
        "detective sha256:" + "1" * 64 + "\nprosecutor sha256:" + "2" * 64 + "\n",
        encoding="utf-8",
    )

    with pytest.raises(ReplayCompletenessError, match="RECORDED_RESPONSE_UNAVAILABLE.*line 1"):
        check_required_recordings(RecordingStore(tmp_path / "recordings"), keys_file)


def test_completeness_accepts_a_valid_exact_key(tmp_path: Path) -> None:
    replay_key = "sha256:" + "3" * 64
    source = next((RECORDINGS_DIR / "detective").glob("*.json"))
    response = json.loads(source.read_text(encoding="utf-8"))
    response["meta"]["replay_key"] = replay_key
    role_dir = tmp_path / "recordings" / "detective"
    role_dir.mkdir(parents=True)
    (role_dir / (replay_key.replace(":", "-") + ".json")).write_text(
        json.dumps(response), encoding="utf-8"
    )
    keys_file = tmp_path / "required-keys.txt"
    keys_file.write_text(f"detective {replay_key}\n", encoding="utf-8")

    assert check_required_recordings(RecordingStore(tmp_path / "recordings"), keys_file) == 1


def test_all_worker_recordings_exist() -> None:
    keys_file = RECORDINGS_DIR / "required-keys.txt"
    entries = [
        line.strip()
        for line in keys_file.read_text(encoding="utf-8").splitlines()
        if line.strip() and not line.strip().startswith("#")
    ]
    if not entries:
        pytest.skip("Worker replay keys are pending from Claude Code.")
    assert check_required_recordings(RecordingStore(RECORDINGS_DIR), keys_file) == len(entries)
