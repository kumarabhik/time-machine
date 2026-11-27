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
