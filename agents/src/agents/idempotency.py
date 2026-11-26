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
                        response_json TEXT NOT NULL
                    )"""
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
                    "SELECT request_hash, response_json FROM agent_results "
                    "WHERE idempotency_key = ?",
                    (key,),
                ).fetchone()
            if row is not None:
                if row[0] != request_hash:
                    raise IdempotencyConflict(
                        "Idempotency key was reused with a different request."
                    )
                value = json.loads(row[1])
                if not isinstance(value, dict):
                    raise sqlite3.DatabaseError("Stored agent response is not a JSON object")
                return value

            response = await action()
            response_json = json.dumps(response, sort_keys=True, separators=(",", ":"))
            with closing(sqlite3.connect(self.database_path)) as connection, connection:
                connection.execute(
                    "INSERT INTO agent_results "
                    "(idempotency_key, request_hash, response_json) VALUES (?, ?, ?)",
                    (key, request_hash, response_json),
                )
            return response
