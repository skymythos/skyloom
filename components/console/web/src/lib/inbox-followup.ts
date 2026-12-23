import { loadTaskFollowups, validTaskRef } from "./inbox/task-followup";
import type { InboxItem, InboxKind, InboxSource, NativeInboxSourceReason } from "../api/coordination";
import { listInboxTaskQuestions, listNativeInbox, taskQuestionStatus } from "../api/coordination";
import { httpClient } from "../api/client";
import { ApiClientError, type ApiEnvelope } from "../api/errors";
import { getTaskSnapshot, HTTPClientError } from "./http-api";
import { skybotScheduleRuns } from "../api/generated/skybot-schedules/skybot-schedules";
import type { CoworkRun } from "../api/generated/models";
import type { Work } from "../api/generated/models";

export type InboxFollowup = {
  id: string; title: string; source: InboxSource; kind: InboxKind; href: string; resourceId: string;
  nativeId?: string; conversationId?: string; questionId?: string; triageRunId?: string;
};
export type FollowupStatus = { id: string; state: "known" | "missing" | "unavailable"; unavailableReason?: NativeInboxSourceReason; status?: string; decision?: string; questionSummary?: string };
const key = (userId: string, workspaceId: string, environment: string) => environment === "cloud" ? `fusion.inbox-following:${userId}:${workspaceId}` : `fusion.inbox-following:${userId}:${workspaceId}:${encodeURIComponent(environment)}`;

/** 只保存用户选择跟进的来源引用；业务状态每次从原对象读取，不在浏览器中推导完成。 */
export function followupReference(item: InboxItem): InboxFollowup {
  return { id: item.id, title: item.title, source: item.source, kind: item.kind, href: item.href, resourceId: item.resourceId,
    ...(item.payload.type === "native" ? { nativeId: item.payload.value.id, conversationId: item.payload.value.sourceRef.conversationId } : {}),
    ...(item.payload.type === "triage" ? { triageRunId: item.payload.value.run.id } : {}),
    ...(item.payload.type === "task" ? { questionId: item.payload.questionId } : {}) };
}

export function readInboxFollowing(userId: string, workspaceId: string, environment = "cloud"): InboxFollowup[] {
  try {
    const values: unknown = JSON.parse(localStorage.getItem(key(userId, workspaceId, environment)) ?? "[]");
    if (!Array.isArray(values)) return [];
    return values.filter((item): item is InboxFollowup => !!item && typeof item === "object" && typeof item.id === "string" && typeof item.title === "string" && typeof item.resourceId === "string"
      && ["skybot", "task", "automation"].includes(item.source) && ["questions", "authorization", "acceptance", "triage"].includes(item.kind)
      && typeof item.href === "string" && item.href.startsWith(`/w/${encodeURIComponent(workspaceId)}/`) && (!item.nativeId || typeof item.nativeId === "string")
      && (!item.triageRunId || typeof item.triageRunId === "string")
      && (item.questionId === undefined || typeof item.questionId === "string" && item.questionId.length > 0 && item.source === "task" && item.kind === "questions")).slice(0, 50);
  } catch { return []; }
}

export function saveInboxFollowing(userId: string, workspaceId: string, values: InboxFollowup[], environment = "cloud"): boolean {
  try { localStorage.setItem(key(userId, workspaceId, environment), JSON.stringify(values)); return true; } catch { return false; }
}

export async function loadFollowupStatuses(workspaceId: string, values: InboxFollowup[], signal?: AbortSignal, userId = ""): Promise<FollowupStatus[]> {
  signal?.throwIfAborted();
  const native = values.filter(item => item.nativeId);
  const others = values.filter(item => !item.nativeId);
  const batch = loadTaskFollowups(workspaceId, userId, others.filter(item => item.source === "task" && validTaskRef(item)), signal);
  const questionsByTask = new Map<string, ReturnType<typeof listInboxTaskQuestions>>();
  const snapshotsByTask = new Map<string, ReturnType<typeof getTaskSnapshot>>();
  const runsBySchedule = new Map<string, ReturnType<typeof skybotScheduleRuns>>();
  const questionsForTask = (taskId: string) => {
    const read = questionsByTask.get(taskId) ?? listInboxTaskQuestions(workspaceId, taskId, userId, signal);
    questionsByTask.set(taskId, read);
    return read;
  };
  const snapshotForTask = (taskId: string) => {
    const read = snapshotsByTask.get(taskId) ?? getTaskSnapshot(workspaceId, taskId);
    snapshotsByTask.set(taskId, read);
    return read;
  };
  const runsForSchedule = (scheduleId: string) => {
    const read = runsBySchedule.get(scheduleId) ?? skybotScheduleRuns(encodeURIComponent(workspaceId), encodeURIComponent(scheduleId), { limit: 50 }, { signal });
    runsBySchedule.set(scheduleId, read);
    return read;
  };
  const statuses = await Promise.all(others.map(async item => {
    try {
      if (item.triageRunId) {
        const result = await runsForSchedule(item.resourceId);
        const run = (result.data?.items ?? []).find(entry => entry.id === item.triageRunId);
        if (!run) return { id: item.id, state: "missing" as const };
        return {
          id: item.id,
          state: "known" as const,
          status: run.status,
          decision: run.triageState === "pending_review" ? "pending_review" : "resolved",
        };
      }
      if (item.source === "task") {
        if (!validTaskRef(item)) return { id: item.id, state: "unavailable" as const };
        const results = await batch;
        signal?.throwIfAborted();
        if (results) return results.get(item) ?? { id: item.id, state: "unavailable" as const };
        if (!item.questionId) return { id: item.id, state: "known" as const, status: (await snapshotForTask(item.resourceId)).status };
        if (!userId) return { id: item.id, state: "unavailable" as const };
        const question = (await questionsForTask(item.resourceId)).find(question => question.id === item.questionId);
        if (!question) return { id: item.id, state: "missing" as const };
        return { id: item.id, state: "known" as const, status: (await snapshotForTask(item.resourceId)).status,
          decision: taskQuestionStatus(question.state), questionSummary: question.message };
      }
      if (item.source === "automation") {
        const result = await httpClient<ApiEnvelope<CoworkRun>>(`/api/v1/cowork/run-get?${new URLSearchParams({ workspaceId, runId: item.resourceId })}`, { method: "GET", signal });
        return { id: item.id, state: "known" as const, status: result.data.status };
      }
      // 旧聊天关注仍读取原 Work；任务队列不再承担聊天工作的状态查询。
      if (!item.conversationId) return { id: item.id, state: "unavailable" as const };
      const query = new URLSearchParams({ workspaceId, query: item.resourceId, page: "1", size: "20" });
      const result = await httpClient<ApiEnvelope<Work[]>>(`/api/v1/work/list?${query}`, { method: "GET", signal });
      const work = result.data.find(value => value.id === item.resourceId && value.conversationId === item.conversationId);
      const status = work?.state === "active" ? "running" : work?.state === "cancelled" ? "canceled" : work?.state;
      return work ? { id: item.id, state: "known" as const, status } : { id: item.id, state: "unavailable" as const };
    } catch (error) {
      if (signal?.aborted) throw error;
      if ((error instanceof ApiClientError || error instanceof HTTPClientError) &&
        [401, 403, 404].includes(error.status)) return { id: item.id, state: "missing" as const };
      return { id: item.id, state: "unavailable" as const };
    }
  }));
  signal?.throwIfAborted();
  if (!native.length) return statuses;
  try {
    const page = await listNativeInbox(workspaceId, { itemIds: native.map(item => item.nativeId).join(","), limit: 100 }, signal);
    signal?.throwIfAborted();
    const missing = new Set(page.missingItemIds ?? []);
    const skybotReason = page.sources?.find(source => source.source === "skybot" && source.status === "unavailable")?.reason;
    return [...statuses, ...native.map(item => {
      const value = page.items.find(value => value.id === item.nativeId);
      if (value && value.source === item.source && value.sourceRef?.conversationId === item.conversationId && value.sourceRef?.resourceId === item.resourceId) return { id: item.id, state: "known" as const, status: value.followup.status, decision: value.state };
      if (item.nativeId && missing.has(item.nativeId)) return { id: item.id, state: "missing" as const };
      return { id: item.id, state: "unavailable" as const, ...(item.source === "skybot" && skybotReason ? { unavailableReason: skybotReason } : {}) };
    })];
  } catch (error) {
    if (signal?.aborted) throw error;
    const state = (error instanceof ApiClientError || error instanceof HTTPClientError) && [401, 403, 404].includes(error.status) ? "missing" as const : "unavailable" as const;
    return [...statuses, ...native.map(item => ({ id: item.id, state }))];
  }
}
