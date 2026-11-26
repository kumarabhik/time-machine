"""Append-only, payload-free JSONL records for agent gateway calls."""

from __future__ import annotations

import hashlib
import json
import threading
from pathlib import Path
from typing import Any


class GatewayLogger:
    def __init__(self, path: Path) -> None:
        self.path = path
        self.path.parent.mkdir(parents=True, exist_ok=True)
        self._lock = threading.Lock()

    @staticmethod
    def input_hash(payload: dict[str, Any]) -> str:
        canonical = json.dumps(
            payload, sort_keys=True, separators=(",", ":"), ensure_ascii=False
        ).encode("utf-8")
        return "sha256:" + hashlib.sha256(canonical).hexdigest()

    def append(
        self,
        *,
        role: str,
        replay_key: str | None,
        idempotency_key: str | None,
        model: str | None,
        latency_ms: int,
        outcome: str,
        input_hash: str,
    ) -> None:
        record = {
            "role": role,
            "replay_key": replay_key,
            "idempotency_key": idempotency_key,
            "model": model,
            "latency_ms": latency_ms,
            "outcome": outcome,
            "input_hash": input_hash,
        }
        line = json.dumps(record, sort_keys=True, separators=(",", ":")) + "\n"
        with self._lock, self.path.open("a", encoding="utf-8", newline="\n") as stream:
            stream.write(line)
            stream.flush()
