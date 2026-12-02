# Time Machine Node SDK

`middleware(config, handler)` wraps a Node HTTP request handler and emits a contract-shaped
`http_request_failed` event for thrown handler errors and HTTP 5xx responses. It captures at
most 64 KiB by default, only allowlisted headers (`content-type`, `idempotency-key`, and
`x-request-id` by default), and omits query values. The supplied `EventSink.enqueue` must be
bounded and non-blocking; it owns retries and drop accounting. Use the redactor callback to
sanitize captured request fields before enqueueing.

```ts
import { createServer } from "node:http";
import { middleware } from "@time-machine/sdk";

const handler = middleware({
  service: "inventory",
  environment: "production",
  producerId: "inventory-worker-1",
  deploymentId: "deploy-123",
  sink: eventSink,
  redactor: redactRequest,
}, routeRequest);

createServer(handler).listen(3000);
```

Install the package from this directory with `npm install`; run `npm test` to compile and run
the in-memory middleware tests. The tests make no network calls.

## Opt-in compose API integration test

The regular tests are offline. To send a synthetic middleware-generated HTTP 503 event to a
running compose API and verify its event appears in incident evidence, set
`TM_RUN_API_INTEGRATION=1`, `TM_API_BASE_URL`, `TM_API_INGEST_TOKEN`,
`TM_API_ADMIN_TOKEN`, and optionally `TM_PROJECT_ID`, then run `npm test`. In PowerShell:

```powershell
$env:TM_RUN_API_INTEGRATION = "1"
$env:TM_API_BASE_URL = "http://127.0.0.1:18080/api/v1"
$env:TM_API_INGEST_TOKEN = "<development ingest token>"
$env:TM_API_ADMIN_TOKEN = "<development admin token>"
$env:TM_PROJECT_ID = "prj_demo"
npm test
```

The test runs the SDK middleware in a local HTTP server, posts its failure event to
`/ingest/events` with the ingest token, then uses the admin token to find the unique request path
in incident evidence. It creates a real synthetic event in the local compose database. Without
the opt-in variable, this network test is skipped.
