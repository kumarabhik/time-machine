import { randomUUID } from "node:crypto";
import type { IncomingMessage, ServerResponse } from "node:http";

export type Event = {
  event_id: string;
  producer_id: string;
  event_type: "http_request_failed";
  schema_version: 1;
  service: string;
  environment: "production" | "staging" | "development";
  deployment_id?: string;
  trace_id?: string;
  occurred_at: string;
  request: { method: string; path: string; headers?: Record<string, string>; body?: unknown };
  response: { status: number; outcome_class?: "HTTP_500_RECOVERED" | "PARTIAL_RESPONSE" };
  error?: { type: string; message?: string };
  capture_completeness: { request_body: "CAPTURED" | "MISSING" };
};

export interface EventSink {
  /** Must be bounded and non-blocking; the sink owns drop accounting and retries. */
  enqueue(event: Event): boolean;
}

export type Handler = (request: IncomingMessage, response: ServerResponse) => void | Promise<void>;
export type Redactor = (request: Event["request"]) => Event["request"];

export type Config = {
  service: string;
  environment: Event["environment"];
  producerId: string;
  sink: EventSink;
  deploymentId?: string;
  maxBodyBytes?: number;
  headerAllowlist?: readonly string[];
  redactor?: Redactor;
  clock?: () => Date;
  newId?: () => string;
};

export function middleware(config: Config, handler: Handler): Handler {
  if (!config.service || !config.producerId || !config.sink) throw new TypeError("service, producerId, and sink are required");
  const maxBodyBytes = config.maxBodyBytes ?? 65536;
  const allowedHeaders = new Set((config.headerAllowlist ?? ["content-type", "idempotency-key", "x-request-id"]).map((h) => h.toLowerCase()));

  return async (request, response) => {
    let statusCode = 200;
    let committed = false;
    let failed = false;
    let emitted = false;
    let bodyMissing = false;
    const body: Buffer[] = [];
    let bodyBytes = 0;
    const onData = (chunk: Buffer | string) => {
      const bytes = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
      bodyBytes += bytes.length;
      if (bodyBytes <= maxBodyBytes) body.push(bytes);
      else {
        bodyMissing = true;
        body.length = 0;
      }
    };
    request.on("data", onData);
    const originalWriteHead = response.writeHead;
    response.writeHead = function patchedWriteHead(code: number, ...args: unknown[]) {
      statusCode = code;
      committed = true;
      return Reflect.apply(originalWriteHead, this, [code, ...args]) as ServerResponse;
    };
    const originalEnd = response.end;
    response.end = function patchedEnd(...args: unknown[]) {
      committed = true;
      if (args[0] === undefined && !response.headersSent) statusCode = response.statusCode;
      return Reflect.apply(originalEnd, this, args) as ServerResponse;
    };
    response.once("finish", () => {
      if (statusCode >= 500 && !emitted) {
        emitted = true;
        emit(config, request, body, bodyMissing, statusCode, committed, undefined, allowedHeaders);
      }
    });

    try {
      await handler(request, response);
    } catch (error) {
      failed = true;
      const responseWasCommitted = committed;
      statusCode = response.headersSent ? response.statusCode : 500;
      if (!response.headersSent && !response.writableEnded) {
        response.statusCode = 500;
        response.end(JSON.stringify({ error: { code: "INTERNAL", message: "internal server error" } }));
      }
      if (!emitted) {
        emitted = true;
        emit(config, request, body, bodyMissing, statusCode, responseWasCommitted, error, allowedHeaders);
      }
    } finally {
      request.off("data", onData);
      if (!failed) {
        response.writeHead = originalWriteHead;
        response.end = originalEnd;
      }
    }
  };
}

function emit(config: Config, request: IncomingMessage, bodyChunks: Buffer[], bodyMissing: boolean, status: number, committed: boolean, error: unknown, allowed: Set<string>): void {
  const captured: Event["request"] = { method: request.method ?? "GET", path: request.url?.split("?", 1)[0] ?? "/" };
  const headers: Record<string, string> = {};
  for (const [name, value] of Object.entries(request.headers)) {
    if (allowed.has(name) && typeof value === "string") headers[name] = value;
  }
  if (Object.keys(headers).length > 0) captured.headers = headers;
  if (!bodyMissing && bodyChunks.length > 0) {
    const text = Buffer.concat(bodyChunks).toString("utf8");
    try { captured.body = JSON.parse(text) as unknown; }
    catch { captured.body = text; }
  }
  const event: Event = {
    event_id: config.newId?.() ?? `evt_${randomUUID()}`,
    producer_id: config.producerId,
    event_type: "http_request_failed",
    schema_version: 1,
    service: config.service,
    environment: config.environment,
    occurred_at: (config.clock?.() ?? new Date()).toISOString(),
    request: config.redactor?.(captured) ?? captured,
    response: { status, ...(error ? { outcome_class: committed ? "PARTIAL_RESPONSE" : "HTTP_500_RECOVERED" } : {}) },
    capture_completeness: { request_body: bodyMissing ? "MISSING" : "CAPTURED" },
  };
  if (config.deploymentId) event.deployment_id = config.deploymentId;
  const requestId = request.headers["x-request-id"];
  const traceparent = request.headers.traceparent;
  if (typeof traceparent === "string" && /^[\da-f]{2}-([\da-f]{32})-[\da-f]{16}-[\da-f]{2}$/i.test(traceparent)) {
    event.trace_id = traceparent.split("-")[1]!;
  } else if (typeof requestId === "string") event.trace_id = requestId;
  if (error) event.error = { type: error instanceof Error ? error.name : typeof error, message: error instanceof Error ? error.message.slice(0, 1024) : String(error).slice(0, 1024) };
  config.sink.enqueue(event);
}
