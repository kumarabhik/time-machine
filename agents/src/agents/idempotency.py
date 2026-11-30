"""Durable idempotency results backed by SQLite."""

from __future__ import annotations

import asyncio
import hashlib
import json
import sqlite3
from collections.abc import Awaitable, Callable
from contextlib import closing
from pathlib import Path
from typing import Any


class IdempotencyConflict(Exception):
    """An idempotency key was reused for a different request body."""


class IdempotencyUncertain(Exception):
    """A prior call may have reached the provider and must not be retried."""


class OutcomeUncertain(Exception):
    """Raised when provider outcome cannot be known safely."""


class IdempotencyStore:
    def __init__(self, database_path: Path) -> None:
        self.database_path = database_path
        self.database_path.parent.mkdir(parents=True, exist_ok=True)
        self._lock = asyncio.Lock()
        with closing(sqlite3.connect(self.database_path)) as connection, connection:
            connection.execute(
                """CREATE TABLE IF NOT EXISTS agent_results (
                        idempotency_key TEXT PRIMARY KEY,
                        request_hash TEXT NOT NULL,
                        response_json TEXT NOT NULL,
                        call_state TEXT NOT NULL DEFAULT 'COMPLETED'
                    )"""
            )
            columns = {row[1] for row in connection.execute("PRAGMA table_info(agent_results)")}
            if "call_state" not in columns:
                connection.execute(
                    "ALTER TABLE agent_results ADD COLUMN call_state "
                    "TEXT NOT NULL DEFAULT 'COMPLETED'"
                )
            connection.execute(
                "UPDATE agent_results SET call_state = 'UNCERTAIN' WHERE call_state = 'IN_PROGRESS'"
            )

    async def run(
        self,
        key: str,
        request: dict[str, Any],
        action: Callable[[], Awaitable[dict[str, Any]]],
    ) -> dict[str, Any]:
        encoded = json.dumps(request, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
        request_hash = hashlib.sha256(encoded.encode("utf-8")).hexdigest()
        async with self._lock:
            with closing(sqlite3.connect(self.database_path)) as connection:
                row = connection.execute(
                    "SELECT request_hash, response_json, call_state FROM agent_results "
                    "WHERE idempotency_key = ?",
                    (key,),
                ).fetchone()
            if row is not None:
                if row[0] != request_hash:
                    raise IdempotencyConflict(
                        "Idempotency key was reused with a different request."
                    )
                if row[2] != "COMPLETED":
                    raise IdempotencyUncertain("Call outcome is UNCERTAIN; it will not be retried.")
                value = json.loads(row[1])
                if not isinstance(value, dict):
                    raise sqlite3.DatabaseError("Stored agent response is not a JSON object")
                return value

            with closing(sqlite3.connect(self.database_path)) as connection, connection:
                connection.execute(
                    "INSERT INTO agent_results "
                    "(idempotency_key, request_hash, response_json, call_state) "
                    "VALUES (?, ?, 'null', 'IN_PROGRESS')",
                    (key, request_hash),
                )
            try:
                response = await action()
            except OutcomeUncertain:
                with closing(sqlite3.connect(self.database_path)) as connection, connection:
                    connection.execute(
                        "UPDATE agent_results SET call_state = 'UNCERTAIN' "
                        "WHERE idempotency_key = ?",
                        (key,),
                    )
                raise
            if response.get("error_code") in {"PROVIDER_TIMEOUT", "PROVIDER_RATE_LIMITED"}:
                with closing(sqlite3.connect(self.database_path)) as connection, connection:
                    connection.execute(
                        "DELETE FROM agent_results WHERE idempotency_key = ? AND request_hash = ?",
                        (key, request_hash),
                    )
                return response
            response_json = json.dumps(response, sort_keys=True, separators=(",", ":"))
            with closing(sqlite3.connect(self.database_path)) as connection, connection:
                connection.execute(
                    "UPDATE agent_results SET response_json = ?, call_state = 'COMPLETED' "
                    "WHERE idempotency_key = ?",
                    (response_json, key),
                )
            return response
