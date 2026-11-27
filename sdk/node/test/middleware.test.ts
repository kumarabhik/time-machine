import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import { createServer } from "node:http";
import test from "node:test";
import type { IncomingMessage, ServerResponse } from "node:http";
import { middleware, type Event, type EventSink } from "../src/index.js";

class Sink implements EventSink {
  readonly events: Event[] = [];
  enqueue(event: Event): boolean { this.events.push(event); return true; }
}

function fakeRequest(): IncomingMessage {
  const request = new EventEmitter() as IncomingMessage;
  Object.assign(request, {
    method: "POST",
    url: "/items?token=secret",
    headers: { "content-type": "application/json", authorization: "hidden", "x-request-id": "req-1" },
  });
  return request;
}

function fakeResponse(): ServerResponse & { finish(): void } {
  const response = new EventEmitter() as ServerResponse & { finish(): void };
  let headersSent = false;
  let writableEnded = false;
  Object.assign(response, {
    statusCode: 200,
    writeHead(code: number) { response.statusCode = code; headersSent = true; return response; },
    end() { headersSent = true; writableEnded = true; return response; },
    finish() { response.emit("finish"); },
  });
  Object.defineProperty(response, "headersSent", { get: () => headersSent });
  Object.defineProperty(response, "writableEnded", { get: () => writableEnded });
  return response;
}

test("middleware emits a redacted 5xx event with the API contract shape", async () => {
  const sink = new Sink();
  const request = fakeRequest();
  const response = fakeResponse();
  const wrapped = middleware({
    service: "inventory", environment: "development", producerId: "test", sink,
    newId: () => "evt_test", clock: () => new Date("2026-11-27T00:00:00.000Z"),
    redactor: (req) => ({ ...req, body: { secret: "[REDACTED]" } }),
  }, async (_req, res) => {
    request.emit("data", Buffer.from('{"secret":"value"}'));
    res.writeHead(503);
    res.end();
  });
  createServer(wrapped);

  await wrapped(request, response);
  response.finish();
  assert.equal(sink.events.length, 1);
  assert.deepEqual(sink.events[0]?.request.headers, { "content-type": "application/json", "x-request-id": "req-1" });
  assert.deepEqual(sink.events[0]?.request.body, { secret: "[REDACTED]" });
  assert.equal(sink.events[0]?.response.status, 503);
  assert.equal(sink.events[0]?.schema_version, 1);
});

test("middleware turns a thrown handler error into HTTP 500 and reports it once", async () => {
  const sink = new Sink();
  const request = fakeRequest();
  const response = fakeResponse();
  const wrapped = middleware({ service: "inventory", environment: "staging", producerId: "test", sink }, async () => {
    throw new Error("synthetic failure");
  });
  createServer(wrapped);

  await wrapped(request, response);
  response.finish();
  assert.equal(response.statusCode, 500);
  assert.equal(sink.events.length, 1);
  assert.deepEqual(sink.events[0]?.error, { type: "Error", message: "synthetic failure" });
  assert.equal(sink.events[0]?.response.outcome_class, "HTTP_500_RECOVERED");
});
