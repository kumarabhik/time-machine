# Time Machine Python SDK

`time_machine_sdk.Middleware` wraps an ASGI application and emits a contract-shaped
`http_request_failed` event for exceptions and HTTP 5xx responses. It passes requests and
responses through, captures at most 64 KiB of request body by default, captures only
`Content-Type`, `Idempotency-Key`, and `X-Request-Id` headers by default, and omits query values.
Provide an event sink whose `enqueue` method is bounded and non-blocking; the sink owns retries
and drop accounting. Configure a producer-side redactor for any captured fields that need
type-preserving sanitization before enqueueing.

```python
from time_machine_sdk import Config, Middleware

config: Config = {
    "service": "inventory",
    "environment": "production",
    "producer_id": "inventory-worker-1",
    "deployment_id": "deploy-123",
    "sink": event_sink,
    "redactor": redact_request,
}
app = Middleware(asgi_app, config)
```

Only synthetic events are used in the SDK tests. Install with `python -m pip install -e .`;
run tests with `python -m pytest -q` from this directory.

## Opt-in compose API integration test

The regular tests are offline. To send a synthetic middleware-generated HTTP 503 event to a
running compose API and verify its event appears in incident evidence, set
`TM_RUN_API_INTEGRATION=1`, `TM_API_BASE_URL`, `TM_API_INGEST_TOKEN`,
`TM_API_ADMIN_TOKEN`, and optionally `TM_PROJECT_ID`, then run `uv run pytest -q`. In
PowerShell:

```powershell
$env:TM_RUN_API_INTEGRATION = "1"
$env:TM_API_BASE_URL = "http://127.0.0.1:18080/api/v1"
$env:TM_API_INGEST_TOKEN = "<development ingest token>"
$env:TM_API_ADMIN_TOKEN = "<development admin token>"
$env:TM_PROJECT_ID = "prj_demo"
uv run pytest -q
```

The test uses a unique request path under the registered `payment-service`, posts through
`/ingest/events` with the ingest token, then uses the admin token to find that path in the
incident's evidence. It creates a real synthetic event in the local compose database. Without
the opt-in variable, this network test is skipped.
