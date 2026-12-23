import { httpClient } from "./client";
import { ApiClientError, type ApiEnvelope } from "./errors";
import type { TaskQueueItem } from "../lib/task-queue-api";
import { normalizeTaskSnapshot } from "../lib/http-api";
import type { TaskSnapshot } from "../lib/types";
import type { WorkOverview as WorkOverviewContract } from "./generated/models";

export type WorkOverviewItem = Omit<TaskQueueItem, "status"> & { status: string; projectId: string };
export interface WorkOverview extends Omit<WorkOverviewContract, "items"> {
  items: WorkOverviewItem[];
}
export interface WorkOverviewQuery {
  from: string; to: string; page: number; size: number;
  query?: string; status?: string; projectId?: string;
}

function nullableCount(value: unknown): boolean {
  return value === null || typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function record(value: unknown): value is Record<string, unknown> { return !!value && typeof value === "object" && !Array.isArray(value); }
function invalidOverview(): never { throw new ApiClientError(0, "response.invalid", "Invalid overview response", undefined); }

/** 新状态保留原文并显示未知；不能把未知状态伪装为失败或暂停。 */
function normalizeOverviewItem(value: unknown): WorkOverviewItem {
  if (!record(value) || typeof value.id !== "string" || !value.id || typeof value.title !== "string" || typeof value.status !== "string" || typeof value.createdAt !== "string" || typeof value.projectId !== "string") return invalidOverview();
  const base = { id: value.id, title: value.title, status: value.status, createdAt: value.createdAt, projectId: value.projectId };
  if (value.source === "task" && record(value.task) && value.task.taskId === value.id && typeof value.task.status === "string" && typeof value.task.title === "string") return { ...base, source: "task", task: normalizeTaskSnapshot(value.task as unknown as TaskSnapshot) };
  return invalidOverview();
}

/** 同一服务端快照的全量指标与分页；失败不能被转为空队列或 0% 成功率。 */
export async function getWorkOverview(workspaceId: string, options: WorkOverviewQuery, signal?: AbortSignal): Promise<WorkOverview> {
  const params = new URLSearchParams({ workspaceId });
  for (const [key, value] of Object.entries(options)) if (value !== undefined && value !== "") params.set(key, String(value));
  const result = await httpClient<ApiEnvelope<WorkOverview>>(`/api/v1/work/overview?${params}`, { method: "GET", signal });
  const data = result.data;
  if (!data || data.coverage !== "task_only" || !data.counts ||
    !Number.isSafeInteger(data.succeeded) || !Number.isSafeInteger(data.failed) ||
    data.succeeded < 0 || data.failed < 0 ||
    Object.values(data.counts).some(value => !Number.isSafeInteger(value) || value < 0) ||
    Object.values(data.counts).reduce((sum, value) => sum + value, 0) !== data.total ||
    (data.counts.completed ?? 0) !== data.succeeded || (data.counts.failed ?? 0) !== data.failed ||
    !Number.isFinite(Date.parse(data.asOf)) || !Number.isFinite(Date.parse(data.from)) || !Number.isFinite(Date.parse(data.to)) ||
    !nullableCount(data.acceptedDeliveries) || !nullableCount(data.humanIntervention) ||
    (data.successRate !== null && (!Number.isFinite(data.successRate) || data.successRate < 0 || data.successRate > 1))) {
    throw new ApiClientError(0, "response.invalid", "Invalid overview response", undefined);
  }
  if (data.buckets && (!Array.isArray(data.buckets) || data.buckets.some(row => !Number.isFinite(Date.parse(row.from)) || !Number.isFinite(Date.parse(row.to)) || ![row.total, row.succeeded, row.failed].every(value => Number.isSafeInteger(value) && value >= 0) || row.succeeded + row.failed > row.total) || data.buckets.reduce((sum, row) => sum + row.total, 0) !== data.total)) return invalidOverview();
  const denominator = data.succeeded + data.failed;
  if (denominator === 0 ? data.successRate !== null : data.successRate === null || Math.abs(data.successRate - data.succeeded / denominator) > Number.EPSILON) {
    throw new ApiClientError(0, "response.invalid", "Invalid overview denominator", undefined);
  }
  if (!Array.isArray(data.items) || !Number.isSafeInteger(data.total) || data.total < data.items.length) return invalidOverview();
  return { ...data, items: data.items.map(normalizeOverviewItem) };
}
