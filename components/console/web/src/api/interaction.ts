import { httpClient } from "./client";
import { ApiClientError, type ApiEnvelope } from "./errors";

export interface InteractionItem {
  itemId: string;
  workspaceId: string;
  sourceKind: string;
  sourceRef: { resourceId: string; requestId: string; workNodeId: string; executionGeneration: number; artifactDigest: string };
  requestVersion: string;
  viewRevision: string;
  title: string;
  state: "pending" | "resolved" | "invalidated";
  requestedAt: string;
  expiresAt?: string;
  observedAt: string;
  freshness: "fresh" | "stale";
  actions: Array<{ actionId: string; label: string; requiresReason: boolean }>;
  evidence: { name: string; path: string; digest: string };
  domainOutcome?: Record<string, unknown>;
}

export interface InteractionItemPage {
  items: InteractionItem[];
  nextCursor?: string;
  count: number | null;
  knownCount: number;
  coverage: string;
  asOf: string;
}

export interface InteractionReceipt {
  operationId: string;
  itemId: string;
  requestVersion: string;
  actionId: string;
  state: "accepted" | "executing" | "reconciling" | "confirmed" | "rejected";
  domainOutcome?: Record<string, unknown>;
  failureCode?: string;
  acceptedAt: string;
  resolvedAt?: string;
  nextPollAfterMs?: number;
}

function query(path: string, params: Record<string, string | number | undefined>): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) if (value !== undefined && value !== "") search.set(key, String(value));
  return `${path}?${search}`;
}

/** 所有响应经共享客户端校验 envelope，并沿用同源凭据；signal 供 scope 变化取消旧查询。 */
export async function listInteractionItems(workspaceId: string, options: { cursor?: string; limit?: number; taskId?: string } = {}, signal?: AbortSignal) {
  const result = await httpClient<ApiEnvelope<InteractionItemPage>>(query("/api/v1/interactions/item-list", { workspaceId, ...options }), { method: "GET", signal });
  return result.data;
}

export async function getInteractionItem(workspaceId: string, itemId: string, signal?: AbortSignal) {
  const result = await httpClient<ApiEnvelope<InteractionItem>>(query("/api/v1/interactions/item-get", { workspaceId, itemId }), { method: "GET", signal });
  return result.data;
}

export async function submitInteractionAction(body: { workspaceId: string; itemId: string; expectedRequestVersion: string; actionId: string; inputs: Record<string, string> }, idempotencyKey: string) {
  const result = await httpClient<ApiEnvelope<InteractionReceipt>>("/api/v1/interactions/action-submit", {
    method: "POST", headers: { "Content-Type": "application/json", "Idempotency-Key": idempotencyKey }, body: JSON.stringify(body),
  });
  return result.data;
}

export async function getInteractionOperation(workspaceId: string, operationId: string, signal?: AbortSignal) {
  const result = await httpClient<ApiEnvelope<InteractionReceipt>>(query("/api/v1/interactions/operation-get", { workspaceId, operationId }), { method: "GET", signal });
  return result.data;
}

/** 404 仅表示当前尚未观察到受理，不得据此换 key 或推断提交失败。 */
export async function lookupInteractionOperation(workspaceId: string, idempotencyKey: string, signal?: AbortSignal) {
  try {
    const result = await httpClient<ApiEnvelope<InteractionReceipt>>(query("/api/v1/interactions/operation-lookup", { workspaceId }), { method: "GET", headers: { "Idempotency-Key": idempotencyKey }, signal });
    return result.data;
  } catch (error) {
    if (error instanceof ApiClientError && error.status === 404) return null;
    throw error;
  }
}
