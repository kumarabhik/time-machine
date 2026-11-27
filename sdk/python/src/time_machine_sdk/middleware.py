"""ASGI failure capture matching contracts/openapi.yaml IngestEvent (§6.1, §32.2)."""

from __future__ import annotations

import json
import time
from collections.abc import Awaitable, Callable, Iterable
from typing import Any, Protocol, TypedDict
from uuid import uuid4

ASGIApp = Callable[
    [
        dict[str, Any],
        Callable[[], Awaitable[dict[str, Any]]],
        Callable[[dict[str, Any]], Awaitable[None]],
    ],
    Awaitable[None],
]


class Event(TypedDict, total=False):
    event_id: str
    producer_id: str
    event_type: str
    schema_version: int
    service: str
    environment: str
    deployment_id: str
    trace_id: str
    occurred_at: str
    request: dict[str, Any]
    response: dict[str, Any]
    error: dict[str, str]
    capture_completeness: dict[str, str]


class EventSink(Protocol):
    """enqueue must be bounded and non-blocking; drops must be counted by the sink."""

    def enqueue(self, event: Event) -> bool: ...


Redactor = Callable[[dict[str, Any]], dict[str, Any]]


class Config(TypedDict, total=False):
    service: str
    environment: str
    producer_id: str
    deployment_id: str
    sink: EventSink
    header_allowlist: Iterable[bytes]
    max_body_bytes: int
    redactor: Redactor
    clock: Callable[[], float]
    new_id: Callable[[], str]


class Middleware:
    def __init__(self, app: ASGIApp, config: Config) -> None:
        for field in ("service", "environment", "producer_id", "sink"):
            if not config.get(field):
                raise ValueError(f"{field} is required")
        if config["environment"] not in {"production", "staging", "development"}:
            raise ValueError("environment must match the ingest contract")
        self.app = app
        self.config = config

    async def __call__(
        self,
        scope: dict[str, Any],
        receive: Callable[[], Awaitable[dict[str, Any]]],
        send: Callable[[dict[str, Any]], Awaitable[None]],
    ) -> None:
        if scope.get("type") != "http":
            await self.app(scope, receive, send)
            return

        body = bytearray()
        body_complete = True
        status = 0
        committed = False

        async def tracked_receive() -> dict[str, Any]:
            nonlocal body_complete
            message = await receive()
            if message["type"] == "http.request" and message.get("body"):
                limit = self.config.get("max_body_bytes", 65536)
                if len(body) + len(message["body"]) <= limit:
                    body.extend(message["body"])
                else:
                    body_complete = False
                    body.clear()
            return message

        async def tracked_send(message: dict[str, Any]) -> None:
            nonlocal status, committed
            if message["type"] == "http.response.start":
                status = int(message["status"])
                committed = True
            await send(message)

        error: BaseException | None = None
        try:
            await self.app(scope, tracked_receive, tracked_send)
        except BaseException as exc:
            error = exc
            if not committed:
                status = 500
            raise
        finally:
            if error is not None or status >= 500:
                self._emit(scope, body, body_complete, status, committed, error)

    def _emit(
        self,
        scope: dict[str, Any],
        body: bytearray,
        body_complete: bool,
        status: int,
        committed: bool,
        error: BaseException | None,
    ) -> None:
        headers = {key.lower(): value for key, value in scope.get("headers", [])}
        allow = {
            name.lower()
            for name in self.config.get(
                "header_allowlist", (b"content-type", b"idempotency-key", b"x-request-id")
            )
        }
        request_headers = {
            key.decode("latin-1"): value.decode("latin-1")
            for key, value in headers.items()
            if key in allow
        }
        request: dict[str, Any] = {
            "method": scope["method"],
            "path": scope.get("path", "/"),
            "headers": request_headers,
        }
        query = scope.get("query_string", b"")
        if query:
            # Query values often contain credentials; omit them unless the caller redacts explicitly.
            request["query"] = {}
        if body_complete:
            try:
                request["body"] = json.loads(body) if body else None
            except (ValueError, UnicodeDecodeError):
                request["body"] = bytes(body).decode("utf-8", errors="replace")
        event: Event = {
            "event_id": self.config.get("new_id", lambda: f"evt_{uuid4().hex}")(),
            "producer_id": self.config["producer_id"],
            "event_type": "http_request_failed",
            "schema_version": 1,
            "service": self.config["service"],
            "environment": self.config["environment"],
            "occurred_at": time.strftime(
                "%Y-%m-%dT%H:%M:%SZ", time.gmtime(self.config.get("clock", time.time)())
            ),
            "request": request,
            "response": {"status": status},
            "capture_completeness": {"request_body": "CAPTURED" if body_complete else "MISSING"},
        }
        if error:
            event["response"]["outcome_class"] = (
                "PARTIAL_RESPONSE" if committed else "HTTP_500_RECOVERED"
            )
        if self.config.get("deployment_id"):
            event["deployment_id"] = self.config["deployment_id"]
        trace_id = headers.get(b"traceparent", b"").decode("ascii", errors="ignore").split("-")
        if len(trace_id) == 4 and len(trace_id[1]) == 32:
            event["trace_id"] = trace_id[1]
        elif headers.get(b"x-request-id"):
            event["trace_id"] = headers[b"x-request-id"].decode("latin-1")
        if error:
            event["error"] = {"type": type(error).__name__, "message": str(error)[:1024]}
        redactor = self.config.get("redactor")
        if redactor:
            event["request"] = redactor(request)
        self.config["sink"].enqueue(event)
