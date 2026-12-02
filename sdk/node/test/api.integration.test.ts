import assert from "node:assert/strict";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import test from "node:test";
import { randomUUID } from "node:crypto";

import { middleware, type Event, type EventSink } from "../src/index.js";

const enabled = process.env.TM_RUN_API_INTEGRATION === "1";

class HttpIngestSink implements EventSink {
  ingestion: Promise<{ accepted?: number }> | undefined;

  enqueue(event: Event): boolean {
    const baseUrl = (process.env.TM_API_BASE_URL ?? "http://127.0.0.1:18080/api/v1").replace(/\/$/, "");
    const token = process.env.TM_API_INGEST_TOKEN;
    if (!token) throw new Error("TM_API_INGEST_TOKEN must be set");
    this.ingestion = fetch(`${baseUrl}/ingest/events`, {
      method: "POST",
      headers: { Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
      body: JSON.stringify({ events: [event] }),
    }).then(async (response) => {
      if (!response.ok) throw new Error(`Time Machine ingest API returned HTTP ${response.status}`);
      return await response.json() as { accepted?: number };
    });
    return true;
  }
}

test("opt-in SDK failure event is ingested and appears as an incident", { skip: !enabled }, async () => {
  const baseUrl = (process.env.TM_API_BASE_URL ?? "http://127.0.0.1:18080/api/v1").replace(/\/$/, "");
  const adminToken = process.env.TM_API_ADMIN_TOKEN;
  assert.ok(adminToken, "TM_API_ADMIN_TOKEN must contain the development admin token");
  assert.ok(process.env.TM_API_INGEST_TOKEN, "TM_API_INGEST_TOKEN must contain the development ingest token");

  const unique = randomUUID().replaceAll("-", "");
  const service = "payment-service";
  const requestPath = `/__codex_integration__/node/${unique}`;
  const sink = new HttpIngestSink();
  const server = createServer(middleware({
    service,
    environment: "development",
    producerId: `codex-c38-node-${unique}`,
    sink,
  }, async (_request, response) => {
    response.writeHead(503, { "Content-Type": "text/plain" });
    response.end("synthetic failure");
  }));

  try {
    await new Promise<void>((resolve, reject) => {
      server.once("error", reject);
      server.listen(0, "127.0.0.1", resolve);
    });
    const address = server.address() as AddressInfo;
    const failure = await fetch(`http://127.0.0.1:${address.port}${requestPath}`, { method: "POST" });
    assert.equal(failure.status, 503);
    const ingested = await sink.ingestion;
    assert.equal(ingested?.accepted, 1);

    const projectId = process.env.TM_PROJECT_ID ?? "prj_demo";
    const deadline = Date.now() + 10_000;
    let matchingEvidence = false;
    while (Date.now() < deadline) {
      const docketResponse: Response = await fetch(`${baseUrl}/projects/${encodeURIComponent(projectId)}/incidents`, {
        headers: { Authorization: `Bearer ${adminToken}` },
      });
      assert.equal(docketResponse.status, 200);
      const docket = await docketResponse.json() as { items?: { id?: string; service?: string }[] };
      for (const candidate of docket.items ?? []) {
        if (candidate.service !== service || !candidate.id) continue;
        const response: Response = await fetch(`${baseUrl}/incidents/${encodeURIComponent(candidate.id)}/events`, {
          headers: { Authorization: `Bearer ${adminToken}` },
        });
        assert.equal(response.status, 200);
        const evidence = await response.json() as { items?: { request?: { path?: string } }[] };
        if (evidence.items?.some((item) => item.request?.path === requestPath)) {
          matchingEvidence = true;
          break;
        }
      }
      if (matchingEvidence) break;
      await new Promise((resolve) => setTimeout(resolve, 250));
    }
    assert.ok(matchingEvidence, "ingested SDK failure did not appear in incident evidence");
  } finally {
    await new Promise<void>((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
  }
});
