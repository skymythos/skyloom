import { currentExecutionEnvironment } from "../lib/execution-environment";
import { withTraceId } from "../lib/http-error";
import { createRequestId } from "../lib/request-id";
import { notifySessionUnauthorized } from "../lib/session-expiration";
import { ApiClientError, type ApiEnvelope } from "./errors";
import { isAPIEnvelope } from "./envelope";
import { operationMap } from "./operation-map";

const NON_IDEMPOTENT_POST_PATHS = new Set<string>(
  Object.values(operationMap)
    .filter((entry) => entry.method === "POST" && !entry.idempotent)
    .map((entry) => entry.path),
);

function isAssistantChatRequest(url: string, body: RequestInit["body"]): boolean {
  const queryIndex = url.indexOf("?");
  if (queryIndex >= 0 && new URLSearchParams(url.slice(queryIndex + 1)).get("conversationType") === "assistant_chat") {
    return true;
  }
  if (typeof body !== "string" || !body.includes("assistant_chat")) return false;
  try {
    const parsed: unknown = JSON.parse(body);
    return typeof parsed === "object" && parsed !== null && (parsed as { conversationType?: unknown }).conversationType === "assistant_chat";
  } catch {
    return false;
  }
}

/**
 * The generated Orval functions delegate transport concerns here. Keep this
 * module hand-written: it owns same-origin credentials, idempotency keys,
 * execution-environment scoping, and the product error envelope, while
 * generated code owns only operation types and URLs.
 */
export async function httpClient<T>(url: string, init: RequestInit): Promise<T> {
  return validatedBody<T>(await sendRequest(url, init));
}

export const INBOX_WINDOW_HEADER = "X-Fusion-Inbox-Window";

export class InvalidConditionalResponse extends Error {}

export async function readVersionedPage<T>(url: string, init: RequestInit) {
  const response = await sendRequest(url, { ...init, method: "GET", cache: "no-store" });
  const revision = response.headers?.get("X-Fusion-Inbox-Revision")?.trim() || undefined;
  const tag = response.headers?.get("ETag") || undefined;
  const windowProof = response.headers?.get(INBOX_WINDOW_HEADER) || undefined;
  if (response.status === 304) {
    if (!tag || !revision || tag !== new Headers(init.headers).get("If-None-Match")) {
      throw new InvalidConditionalResponse("Invalid conditional response");
    }
    return { revision, tag, windowProof, unchanged: true as const };
  }
  const body = await validatedBody<ApiEnvelope<T>>(response);
  return { revision, tag, windowProof, unchanged: false as const, body, retired: response.headers?.get("X-Fusion-Inbox-Retired") === "1" };
}

async function sendRequest(url: string, init: RequestInit) {
  const headers = new Headers(init.headers);
  const method = (init.method ?? "GET").toUpperCase();
  const pathname = url.split("?")[0];
  if (method === "POST" && !headers.has("Idempotency-Key") && !NON_IDEMPOTENT_POST_PATHS.has(pathname)) {
    headers.set("Idempotency-Key", createRequestId());
  }
  if (url.startsWith("/api/v1/chat/") && !headers.has("X-Fusion-Machine-ID") && !isAssistantChatRequest(url, init.body)) {
    const environment = currentExecutionEnvironment();
    if (environment.kind === "machine") headers.set("X-Fusion-Machine-ID", environment.machineId);
  }
  const response = await fetch(url, {
    credentials: "same-origin",
    ...init,
    headers,
  });
  if (response.status === 401) notifySessionUnauthorized(url);
  return response;
}

async function validatedBody<T>(response: Response): Promise<T> {
  const payload = await responseEnvelope(response);

  if (!response.ok || payload.code !== "ok") {
    throw withTraceId(new ApiClientError(response.status, payload.code, payload.info || `API request failed: ${payload.code}`, payload.data), response);
  }

  return payload as T;
}

async function responseEnvelope(response: Response): Promise<ApiEnvelope<unknown>> {
  try {
    const payload: unknown = await response.json();
    if (!isAPIEnvelope(payload)) throw new TypeError("API envelope is invalid");
    return payload;
  } catch (cause) {
    if (cause instanceof Error && (cause.name === "AbortError" || cause.name === "TimeoutError")) throw cause;
    throw withTraceId(new ApiClientError(response.status, response.ok ? "response.invalid" : `http.${response.status}`, "API returned an invalid response", undefined, { cause }), response);
  }
}
