from __future__ import annotations

import asyncio
from collections.abc import Awaitable, Callable
from typing import Any

from time_machine_sdk import Config, EventSink, Middleware


class MemorySink(EventSink):
    def __init__(self) -> None:
        self.events: list[dict[str, Any]] = []

    def enqueue(self, event: dict[str, Any]) -> bool:
        self.events.append(event)
        return True


def test_asgi_middleware_emits_contract_shaped_redacted_failure_event() -> None:
    sink = MemorySink()
    config: Config = {
        "service": "inventory",
        "environment": "development",
        "producer_id": "test-producer",
        "sink": sink,
        "new_id": lambda: "evt_test",
        "clock": lambda: 0,
        "redactor": lambda request: {**request, "body": {"secret": "[REDACTED]"}},
    }

    async def app(
        scope: dict[str, Any],
        receive: Callable[[], Awaitable[dict[str, Any]]],
        send: Callable[[dict[str, Any]], Awaitable[None]],
    ) -> None:
        message = await receive()
        assert message["body"] == b'{"secret":"value"}'
        await send({"type": "http.response.start", "status": 500, "headers": []})
        await send({"type": "http.response.body", "body": b"failed"})

    messages = [
        {"type": "http.request", "body": b'{"secret":"value"}', "more_body": False},
        {"type": "http.disconnect"},
    ]
    sent: list[dict[str, Any]] = []

    async def receive() -> dict[str, Any]:
        return messages.pop(0)

    async def send(message: dict[str, Any]) -> None:
        sent.append(message)

    scope = {
        "type": "http",
        "method": "POST",
        "path": "/items",
        "query_string": b"token=secret",
        "headers": [
            (b"content-type", b"application/json"),
            (b"authorization", b"secret"),
            (b"x-request-id", b"req-1"),
        ],
    }
    asyncio.run(Middleware(app, config)(scope, receive, send))

    assert len(sent) == 2
    assert len(sink.events) == 1
    event = sink.events[0]
    assert event["event_id"] == "evt_test"
    assert event["schema_version"] == 1
    assert event["event_type"] == "http_request_failed"
    assert event["request"]["headers"] == {
        "content-type": "application/json",
        "x-request-id": "req-1",
    }
    assert event["request"]["query"] == {}
    assert event["request"]["body"] == {"secret": "[REDACTED]"}
    assert event["response"]["status"] == 500


def test_asgi_middleware_marks_panics_and_oversized_body_missing() -> None:
    sink = MemorySink()
    config: Config = {
        "service": "inventory",
        "environment": "staging",
        "producer_id": "test-producer",
        "sink": sink,
        "max_body_bytes": 3,
    }

    async def app(
        scope: dict[str, Any],
        receive: Callable[[], Awaitable[dict[str, Any]]],
        send: Callable[[dict[str, Any]], Awaitable[None]],
    ) -> None:
        await receive()
        raise RuntimeError("synthetic failure")

    async def receive() -> dict[str, Any]:
        return {"type": "http.request", "body": b"large", "more_body": False}

    async def send(message: dict[str, Any]) -> None:
        raise AssertionError("app failed before sending")

    try:
        asyncio.run(
            Middleware(app, config)({"type": "http", "method": "GET", "path": "/"}, receive, send)
        )
    except RuntimeError as exc:
        assert str(exc) == "synthetic failure"
    else:
        raise AssertionError("middleware swallowed the app exception")

    event = sink.events[0]
    assert event["response"] == {"status": 500, "outcome_class": "HTTP_500_RECOVERED"}
    assert event["capture_completeness"] == {"request_body": "MISSING"}
    assert event["error"] == {"type": "RuntimeError", "message": "synthetic failure"}
    assert "body" not in event["request"]
