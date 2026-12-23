import { ApiClientError, type ApiEnvelope } from "../api/errors";
import type { ChatConversation, ChatConversationDetail, ObservabilityRun } from "./types";

export type ObservabilityScope = "all" | "team" | "workflow" | "managed_agent" | "development_machine" | "serverless_agent_bot";
type ObservabilityBucket = "hour" | "day";

export interface ObservabilityFilter {
  workspaceId: string;
  projectId?: string;
  search?: string;
  traceId?: string;
  from?: string;
  to?: string;
  timezone?: string;
  bucket?: ObservabilityBucket;
  scope?: ObservabilityScope;
  workloadId?: string;
  modelId?: string;
  status?: string;
  page?: number;
  size?: number;
}

export interface ObservabilitySummary {
  durationKnownRuns?: number;
  durationUnknownRuns?: number;
  durationP50Millis?: number | null;
  durationP90Millis?: number | null;
  toolCalls?: number;
  unclassifiedTokens?: number;
  runs: number;
  completed: number;
  failed: number;
  canceled: number;
  running: number;
  knownUsageRuns: number;
  unknownUsageRuns: number;
  knownCostRuns: number;
  unknownCostRuns: number;
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  reasoningTokens: number;
  durationMillis: number;
  estimatedCostUsd: number;
}

export interface ObservabilityWorkspaceReport {
  from: string;
  to: string;
  timezone: string;
  bucket: ObservabilityBucket;
  summary: ObservabilitySummary;
  buckets: Array<{ start: string; summary: ObservabilitySummary }>;
  models: Array<{ modelId: string; providerId?: string; summary: ObservabilitySummary }>;
  indexEvidence: string;
  detailEvidence: string;
}

export interface ObservabilitySessionSummary {
  sessionId: string;
  conversation: ChatConversation;
  runCount: number;
  summary: ObservabilitySummary;
  latestRun?: ObservabilityRun;
}

export interface ObservabilitySessionDetail {
  sessionId: string;
  conversation: ChatConversationDetail;
  runs: ObservabilityRun[];
  runTotal: number;
  summary: ObservabilitySummary;
}

export interface ObservabilityCollectionStatus {
  runIndex: { available: boolean; evidence: string; detail?: string };
  traceDetail: { name?: string; available: boolean; checkedAt?: string; detail?: string; evidence: string };
}

interface ListResult<T> { items: T[]; total: number; page: number; size: number }

async function read<T>(path: string, params: Record<string, string | number | undefined>, signal?: AbortSignal): Promise<T> {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) if (value !== undefined && value !== "") query.set(key, String(value));
  const response = await fetch(`${path}?${query}`, { credentials: "same-origin", signal, headers: { Accept: "application/json" } });
  const envelope = await response.json() as ApiEnvelope<T>;
  if (!response.ok || envelope.code !== "ok") throw new ApiClientError(response.status, envelope.code, envelope.info, envelope.data);
  return envelope.data;
}

async function readList<T>(path: string, values: Record<string, string | number | undefined>, signal?: AbortSignal): Promise<ListResult<T>> {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(values)) if (value !== undefined && value !== "") query.set(key, String(value));
  const response = await fetch(`${path}?${query}`, { credentials: "same-origin", signal, headers: { Accept: "application/json" } });
  const envelope = await response.json() as ApiEnvelope<T[]> & { total?: number };
  if (!response.ok || envelope.code !== "ok") throw new ApiClientError(response.status, envelope.code, envelope.info, envelope.data);
  return { items: envelope.data, total: envelope.total ?? envelope.data.length, page: Number(values.page ?? 1), size: Number(values.size ?? envelope.data.length) };
}

const params = (filter: ObservabilityFilter) => ({
  projectId: filter.projectId, search: filter.search, traceId: filter.traceId, workspaceId: filter.workspaceId, from: filter.from, to: filter.to, timezone: filter.timezone,
  bucket: filter.bucket, scope: filter.scope, workloadId: filter.workloadId, modelId: filter.modelId, status: filter.status,
  page: filter.page, size: filter.size,
});

export const getWorkspaceObservability = (filter: ObservabilityFilter, signal?: AbortSignal) => read<ObservabilityWorkspaceReport>("/api/v1/observability/workspace-overview", params(filter), signal);
export const listWorkspaceObservabilityRuns = (filter: ObservabilityFilter, signal?: AbortSignal) => readList<ObservabilityRun>("/api/v1/observability/runs-list", params(filter), signal);
export const listObservabilitySessions = (filter: ObservabilityFilter) => readList<ObservabilitySessionSummary>("/api/v1/observability/sessions-list", params(filter));
export const getObservabilitySession = (workspaceId: string, sessionId: string, filter: Omit<ObservabilityFilter, "workspaceId"> = {}) => read<ObservabilitySessionDetail>("/api/v1/observability/sessions-get", { sessionId, ...params({ workspaceId, ...filter }) });
export const getObservabilityCollectionStatus = (workspaceId: string) => read<ObservabilityCollectionStatus>("/api/v1/observability/status", { workspaceId });
