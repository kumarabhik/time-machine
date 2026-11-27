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
