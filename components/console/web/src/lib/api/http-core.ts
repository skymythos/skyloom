import { isAPIEnvelope } from "../../api/envelope";
import { operationMap, type OperationAlias } from "../../api/operation-map";
import { currentExecutionEnvironment, type ExecutionEnvironment } from "../execution-environment";
import { HTTPClientError, withTraceId } from "../http-error";
import { createRequestId } from "../request-id";
import { notifySessionUnauthorized } from "../session-expiration";

export interface HTTPEnvelope<T> {
  code: string;
  info: string;
  data: T;
  total?: number;
  /** 分页接口的下一页游标；没有下一页时不返回。 */
  nextCursor?: string;
}

function assertOperationParameters(alias: OperationAlias, params: Record<string, unknown>): void {
  const operation = operationMap[alias];
  const present = new Set(Object.entries(params).filter(([, value]) => value !== undefined).map(([key]) => key));
  const contractFields = operation.method === "GET" ? operation.queryFields : operation.bodyFields;
  const allowed = contractFields === null ? null : new Set<string>([
    ...contractFields,
    ...(operation.method === "POST" && operation.idempotent ? ["idempotencyKey"] : []),
  ]);
  const unknown = allowed === null ? [] : [...present].filter((key) => !allowed.has(key));
  const required = operation.method === "GET" ? operation.requiredQueryFields : operation.requiredBodyFields;
  const missing = required.filter((key) => !present.has(key));
  if (unknown.length === 0 && missing.length === 0) return;
  const details = [
    unknown.length > 0 ? `undeclared fields: ${unknown.sort().join(", ")}` : "",
    missing.length > 0 ? `missing required fields: ${missing.join(", ")}` : "",
  ].filter(Boolean).join("; ");
  throw new HTTPClientError(0, "request.contract_mismatch", `${alias} does not match the generated OpenAPI contract (${details})`);
}

export async function requestHTTPEnvelope<T>(
  alias: OperationAlias,
  params: Record<string, unknown>,
  signal?: AbortSignal,
  environment?: ExecutionEnvironment,
): Promise<HTTPEnvelope<T>> {
  assertOperationParameters(alias, params);
  const operation = operationMap[alias];
  const headers: Record<string, string> = { Accept: "application/json" };
  const scopedEnvironment = environment ?? (alias.startsWith("chat.") && params.conversationType !== "assistant_chat" ? currentExecutionEnvironment() : undefined);
  if (scopedEnvironment?.kind === "machine") headers["X-Fusion-Machine-ID"] = scopedEnvironment.machineId;
  let url = operation.path;
  let body: string | undefined;
  if (operation.method === "GET") {
    const query = new URLSearchParams();
    for (const [key, value] of Object.entries(params)) {
      if (value === undefined || value === null) continue;
      if (Array.isArray(value)) {
        for (const item of value) query.append(key, String(item));
      } else if (typeof value === "object") {
        query.set(key, JSON.stringify(value));
      } else {
        query.set(key, String(value));
      }
    }
    const encoded = query.toString();
    if (encoded) url += `?${encoded}`;
  } else {
    const { idempotencyKey, ...payload } = params;
    headers["Content-Type"] = "application/json";
    if (operation.idempotent) {
      headers["Idempotency-Key"] = typeof idempotencyKey === "string" && idempotencyKey.trim()
        ? idempotencyKey.trim()
        : createRequestId();
    }
    body = JSON.stringify(payload);
  }
  const response = await fetch(url, { method: operation.method, headers, body, ...(signal ? { signal } : {}) });
  if (response.status === 401) notifySessionUnauthorized(url);
  let envelope: HTTPEnvelope<T> | undefined;
  try {
    const payload: unknown = await response.json();
    if (!isAPIEnvelope(payload)) throw new TypeError("API envelope is invalid");
    envelope = payload as HTTPEnvelope<T>;
  } catch (cause) {
    if (cause instanceof Error && ["AbortError", "TimeoutError"].includes(cause.name)) throw cause;
    throw withTraceId(new HTTPClientError(response.status, response.ok ? "response.invalid" : `http.${response.status}`, `HTTP request failed with status ${response.status}`, undefined, { cause }), response);
  }
  if (!response.ok || envelope.code !== "ok") {
    throw withTraceId(new HTTPClientError(response.status, envelope.code || `http.${response.status}`, envelope.info || `HTTP request failed with status ${response.status}`, envelope.data), response);
  }
  return envelope;
}

export async function requestHTTP<T>(
  alias: OperationAlias,
  params: Record<string, unknown>,
  environment?: ExecutionEnvironment,
): Promise<T> {
  return (await requestHTTPEnvelope<T>(alias, params, undefined, environment)).data;
}

interface SSEEnvelope<T> {
  eventId: string;
  type: string;
  resourceId: string;
  revision: number;
  payload: T;
}

/** Retry-After 支持秒数与 HTTP-date；服务端限流预算可以长于本地退避上限。 */
function sseRetryAfter(value: string | null): number {
  if (!value) return 0;
  if (/^\d+$/.test(value)) return Number(value) * 1000;
  const deadline = Date.parse(value);
  return Number.isFinite(deadline) ? Math.max(0, deadline - Date.now()) : 0;
}

export function subscribeSSE<T>(options: {
  path: string;
  query: Record<string, string>;
  initialCursor: number;
  cursorOf: (event: T) => number;
  onEvent: (event: T) => void;
  onConnectionChange?: (connected: boolean) => void;
  onError: (error: unknown) => void;
  shouldReconnect?: () => boolean;
}): () => void {
  let closed = false;
  let cursor = options.initialCursor;
  let controller: AbortController | undefined;
  let retryTimer: number | undefined;
  let failures = 0;
  let activeReader: ReadableStreamDefaultReader<string> | undefined;
  const connect = async () => {
    if (closed) return;
    retryTimer = undefined;
    let terminal = false, retryAfter = 0;
    let connectedAt: number | undefined;
    let reader: ReadableStreamDefaultReader<string> | undefined;
    controller = new AbortController();
    const query = new URLSearchParams(options.query);
    try {
      const response = await fetch(`${options.path}?${query}`, {
        headers: { Accept: "text/event-stream", ...(cursor > 0 ? { "Last-Event-ID": String(cursor) } : {}) },
        signal: controller.signal,
      });
      if (response.status === 401) notifySessionUnauthorized(options.path);
      if (response.status === 401 || response.status === 403) terminal = true;
      if (response.status === 429) retryAfter = sseRetryAfter(response.headers.get("Retry-After"));
      if (!response.ok || !response.body) {
        const failure = await response.json().catch(() => undefined) as Partial<HTTPEnvelope<unknown>> | undefined;
        throw withTraceId(new HTTPClientError(response.status, failure?.code ?? `http.${response.status}`, failure?.info ?? `SSE request failed with status ${response.status}`, failure?.data), response);
      }
      if (!response.headers.get("content-type")?.includes("text/event-stream")) {
        throw new HTTPClientError(response.status, "event.invalid_response", "Event endpoint did not return an SSE stream");
      }
      if (closed) return;
      connectedAt = performance.now();
      options.onConnectionChange?.(true);
      reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
      activeReader = reader;
      let buffer = "";
      while (!closed) {
        const chunk = await reader.read();
        if (chunk.done) break;
        buffer += chunk.value;
        let boundary = /\r?\n\r?\n/.exec(buffer);
        while (boundary && !closed) {
          const record = buffer.slice(0, boundary.index).replaceAll("\r\n", "\n");
          buffer = buffer.slice(boundary.index + boundary[0].length);
          const data = record.split("\n").filter((line) => line.startsWith("data:")).map((line) => line.slice(5).trimStart()).join("\n");
          if (data) {
            const envelope = JSON.parse(data) as SSEEnvelope<T>;
            const nextCursor = options.cursorOf(envelope.payload);
            if (!Number.isSafeInteger(nextCursor) || nextCursor < 1) throw new HTTPClientError(0, "event.invalid_cursor", "Event cursor is invalid");
            if (nextCursor > cursor) {
              options.onEvent(envelope.payload);
              cursor = nextCursor;
              // 只有持久游标确实前进才证明恢复；重复重放加立即 EOF 不得重置退避。
              failures = 0;
            }
          }
          boundary = /\r?\n\r?\n/.exec(buffer);
        }
      }
    } catch (error) {
      if (!closed && !(error instanceof DOMException && error.name === "AbortError")) {
        options.onError(error);
      }
    } finally {
      await reader?.cancel().catch(() => undefined);
      reader?.releaseLock();
      if (activeReader === reader) activeReader = undefined;
      options.onConnectionChange?.(false);
      if (!closed && !terminal && (options.shouldReconnect?.() ?? true)) {
        // HTTP 200 尚不能证明链路稳定，避免空流反复成功后维持最短重连间隔。
        if (connectedAt !== undefined && performance.now() - connectedAt >= 30_000) failures = 0;
        const base = Math.min(30_000, 1000 * 2 ** Math.min(failures++, 5));
        const delay = Math.max(retryAfter, Math.min(30_000, base * (0.8 + Math.random() * 0.4)));
        retryTimer = window.setTimeout(() => {
          if (!closed && (options.shouldReconnect?.() ?? true)) void connect();
        }, delay);
      }
    }
  };
  void connect();
  return () => {
    closed = true;
    controller?.abort();
    void activeReader?.cancel().catch(() => undefined);
    if (retryTimer !== undefined) window.clearTimeout(retryTimer);
  };
}
