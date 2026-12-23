import { HTTPClientError, normalizeTaskSnapshot, requestHTTPEnvelope } from "./http-api";
import type { TaskSnapshot } from "./types";

export const taskQueueStatuses = ["creating", "running", "paused", "completed", "failed", "canceled"] as const;
export type TaskQueueStatus = typeof taskQueueStatuses[number];
export type TaskQueueItem = { source: "task"; id: string; title: string; status: TaskQueueStatus; createdAt: string; task: TaskSnapshot };
export type TaskQueuePage = { items: TaskQueueItem[]; total: number };

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** 任务列表只接收正式 Task；来源或分页不符合合同时显式报错，不能靠前端过滤 Work 修正服务端总数。 */
export function normalizeTaskQueuePage(data: unknown, total: unknown): TaskQueuePage {
  if (!Array.isArray(data) || !Number.isSafeInteger(total) || (total as number) < data.length) throw invalidQueue();
  const items = data.map((item): TaskQueueItem => {
    if (!record(item) || item.source !== "task" || typeof item.id !== "string" || !item.id || typeof item.title !== "string" || typeof item.createdAt !== "string" || !taskQueueStatuses.includes(item.status as TaskQueueStatus)) throw invalidQueue();
    if (!record(item.task) || item.task.taskId !== item.id || typeof item.task.title !== "string" || typeof item.task.status !== "string") throw invalidQueue();
    return { source: "task", id: item.id, title: item.title, status: item.status as TaskQueueStatus, createdAt: item.createdAt, task: normalizeTaskSnapshot(item.task as unknown as TaskSnapshot) };
  });
  return { items, total: total as number };
}

function invalidQueue() {
  return new HTTPClientError(0, "response.invalid", "Invalid task queue page");
}

export function hasPendingTaskQueue(items: TaskQueueItem[] | undefined): boolean {
  return items?.some(item => ["creating", "running", "paused"].includes(item.status)) ?? false;
}

/** 请求服务端按正式 Task 筛选和分页的结果，保留 React Query 的取消信号。 */
export async function listTaskQueuePage(workspaceId: string, options: { page: number; size: number; query?: string; status?: TaskQueueStatus }, signal?: AbortSignal): Promise<TaskQueuePage> {
  const envelope = await requestHTTPEnvelope<unknown>("task.queue-list", { workspaceId, ...options }, signal);
  return normalizeTaskQueuePage(envelope.data, envelope.total);
}
