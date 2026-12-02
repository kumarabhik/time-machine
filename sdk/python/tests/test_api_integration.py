from __future__ import annotations

import asyncio
import json
import os
import time
from typing import Any
from urllib.error import HTTPError
from urllib.request import Request, urlopen
from uuid import uuid4

import pytest

from time_machine_sdk import Config, EventSink, Middleware


pytestmark = pytest.mark.skipif(
    os.environ.get("TM_RUN_API_INTEGRATION") != "1",
    reason="set TM_RUN_API_INTEGRATION=1 to use the running compose API",
)


def _request(path: str, token: str, body: dict[str, Any] | None = None) -> dict[str, Any]:
    base_url = os.environ.get("TM_API_BASE_URL", "http://127.0.0.1:18080/api/v1").rstrip("/")
    headers = {"Authorization": f"Bearer {token}", "Accept": "application/json"}
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        headers["Content-Type"] = "application/json"
    req = Request(f"{base_url}{path}", data=data, headers=headers)
    try:
        with urlopen(req, timeout=10) as response:
            return json.loads(response.read())
    except HTTPError as error:
        raise AssertionError(f"Time Machine API returned HTTP {error.code}") from None


class HttpIngestSink(EventSink):
    def __init__(self, ingest_token: str) -> None:
        self.ingest_token = ingest_token
        self.result: dict[str, Any] | None = None

    def enqueue(self, event: dict[str, Any]) -> bool:
        self.result = _request("/ingest/events", self.ingest_token, {"events": [event]})
        return True


def test_asgi_failure_event_is_ingested_and_appears_as_an_incident() -> None:
    ingest_token = os.environ.get("TM_API_INGEST_TOKEN")
    admin_token = os.environ.get("TM_API_ADMIN_TOKEN")
    assert ingest_token, "TM_API_INGEST_TOKEN must contain the development ingest token"
    assert admin_token, "TM_API_ADMIN_TOKEN must contain the development admin token"

    unique = uuid4().hex
    service = "payment-service"
    request_path = f"/__codex_integration__/python/{unique}"
    sink = HttpIngestSink(ingest_token)

    async def failing_app(
        _scope: dict[str, Any],
        _receive: Any,
        send: Any,
    ) -> None:
        await send({"type": "http.response.start", "status": 503, "headers": []})
        await send({"type": "http.response.body", "body": b"synthetic failure"})

    config: Config = {
        "service": service,
        "environment": "development",
        "producer_id": f"codex-c38-python-{unique}",
        "sink": sink,
    }
    middleware = Middleware(failing_app, config)
    messages = [{"type": "http.request", "body": b"", "more_body": False}]
    sent: list[dict[str, Any]] = []

    async def receive() -> dict[str, Any]:
        return messages.pop(0)

    async def send(message: dict[str, Any]) -> None:
        sent.append(message)

    scope = {
        "type": "http",
        "method": "POST",
        "path": request_path,
        "query_string": b"",
        "headers": [],
    }
    asyncio.run(middleware(scope, receive, send))
    assert any(message.get("type") == "http.response.start" and message.get("status") == 503 for message in sent)
    assert sink.result is not None and sink.result["accepted"] == 1

    project_id = os.environ.get("TM_PROJECT_ID", "prj_demo")
    deadline = time.monotonic() + 10
    matching_evidence: tuple[dict[str, Any], dict[str, Any]] | None = None
    while time.monotonic() < deadline:
        docket = _request(f"/projects/{project_id}/incidents", admin_token)
        for candidate in docket["items"]:
            if candidate.get("service") != service:
                continue
            evidence = _request(f"/incidents/{candidate['id']}/events", admin_token)
            if any(item.get("request", {}).get("path") == request_path for item in evidence["items"]):
                matching_evidence = (candidate, evidence)
                break
        if matching_evidence:
            break
        time.sleep(0.25)
    assert matching_evidence is not None, "ingested SDK failure did not appear in incident evidence"
