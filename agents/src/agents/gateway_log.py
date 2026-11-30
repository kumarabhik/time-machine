"""Append-only, payload-free JSONL records for agent gateway calls."""

from __future__ import annotations

import hashlib
import json
import threading
import time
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

    def append_provider_request(
        self,
        *,
        idempotency_key: str,
        replay_key: str,
        role: str,
        request_number: int,
        kind: str,
        status: int | str,
        retry_after_seconds: float | None,
        latency_ms: int,
        validation_error_class: str | None = None,
        provider_error_code: str | None = None,
        provider_error_type: str | None = None,
        rate_limit_limit_tokens: int | float | None = None,
        rate_limit_remaining_tokens: int | float | None = None,
        rate_limit_reset_tokens: int | float | None = None,
    ) -> None:
        record = {
            "idempotency_key": idempotency_key,
            "replay_key": replay_key,
            "role": role,
            "request_number": request_number,
            "kind": kind,
            "status": status,
            "retry_after_seconds": retry_after_seconds,
            "latency_ms": latency_ms,
            "provider_error_code": provider_error_code,
            "provider_error_type": provider_error_type,
            "rate_limit_limit_tokens": rate_limit_limit_tokens,
            "rate_limit_remaining_tokens": rate_limit_remaining_tokens,
            "rate_limit_reset_tokens": rate_limit_reset_tokens,
        }
        if validation_error_class is not None:
            record["validation_error_class"] = validation_error_class
        line = json.dumps(record, sort_keys=True, separators=(",", ":")) + "\n"
        with self._lock, self.path.open("a", encoding="utf-8", newline="\n") as stream:
            stream.write(line)
            stream.flush()


class ProviderRequestTrace:
    """Collect one safe log line for each transmitted provider request."""

    def __init__(
        self,
        logger: GatewayLogger,
        *,
        idempotency_key: str,
        replay_key: str,
        role: str,
    ) -> None:
        self._logger = logger
        self._idempotency_key = idempotency_key
        self._replay_key = replay_key
        self._role = role
        self._pending: dict[str, Any] | None = None

    def begin(self, request_number: int, kind: str) -> float:
        self.flush()
        started = time.perf_counter()
        self._pending = {
            "request_number": request_number,
            "kind": kind,
            "started": started,
        }
        return started

    def finish(
        self,
        *,
        status: int | str,
        retry_after_seconds: float | None = None,
        validation_error_class: str | None = None,
        provider_error_code: str | None = None,
        provider_error_type: str | None = None,
        rate_limit_limit_tokens: int | float | None = None,
        rate_limit_remaining_tokens: int | float | None = None,
        rate_limit_reset_tokens: int | float | None = None,
        defer: bool = False,
    ) -> None:
        if self._pending is None:
            return
        self._pending.update(
            {
                "status": status,
                "retry_after_seconds": retry_after_seconds,
                "validation_error_class": validation_error_class,
                "provider_error_code": provider_error_code,
                "provider_error_type": provider_error_type,
                "rate_limit_limit_tokens": rate_limit_limit_tokens,
                "rate_limit_remaining_tokens": rate_limit_remaining_tokens,
                "rate_limit_reset_tokens": rate_limit_reset_tokens,
                "latency_ms": max(
                    0, round((time.perf_counter() - self._pending["started"]) * 1000)
                ),
            }
        )
        self._pending.pop("started", None)
        if not defer:
            self.flush()

    def validation_failed(self, error_class: str) -> None:
        if self._pending is not None and self._pending.get("validation_error_class") is None:
            self._pending["validation_error_class"] = error_class

    def flush(self) -> None:
        if self._pending is None:
            return
        record = self._pending
        if "status" not in record:
            return
        self._logger.append_provider_request(
            idempotency_key=self._idempotency_key,
            replay_key=self._replay_key,
            role=self._role,
            request_number=record["request_number"],
            kind=record["kind"],
            status=record["status"],
            retry_after_seconds=record["retry_after_seconds"],
            latency_ms=record["latency_ms"],
            validation_error_class=record["validation_error_class"],
            provider_error_code=record["provider_error_code"],
            provider_error_type=record["provider_error_type"],
            rate_limit_limit_tokens=record["rate_limit_limit_tokens"],
            rate_limit_remaining_tokens=record["rate_limit_remaining_tokens"],
            rate_limit_reset_tokens=record["rate_limit_reset_tokens"],
        )
        self._pending = None
