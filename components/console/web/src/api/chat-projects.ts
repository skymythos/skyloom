import type { MemoryPage, MemoryPageQuery } from "../lib/types";
import { chatProjectCreate, chatProjectList, chatProjectMainBind, chatProjectMemoryDelete, chatProjectMemoryHistory, chatProjectMemoryList, chatProjectMemoryRestore, chatProjectMemoryUpsert, chatProjectRepositoryAssociation, chatProjectThreadDeliveryCapture, chatProjectThreadDispatchList, chatProjectThreadDispatchDecision, chatProjectThreadDispatchCancel, chatProjectThreadCleanup, chatProjectThreadCreate, chatProjectThreadGet, chatProjectThreadList, chatProjectThreadReview, chatProjectUpdate, chatProjectPurge } from "./generated/chat/chat";
import type { ChatProjectMemoryHistoryEntry, ChatProjectThread as GeneratedChatProjectThread, ChatProjectThreadCreateRequest, ChatProjectThreadReviewRequest, ThreadDispatchOperation, ThreadDispatchDecision, ThreadDeliveryCaptureRequest, ThreadDelivery } from "./generated/models";
import { ApiClientError } from "./errors";
import { createRequestId } from "../lib/request-id";
import { currentExecutionEnvironment, type ExecutionEnvironment } from "../lib/execution-environment";
import { runWithCloudSandboxWake } from "../lib/seamless-sandbox-send";

export type ChatProjectKind = "project" | "repository";
export type ChatProject = { id: string; userId: string; workspaceId: string; name: string; rootPath: string; kind?: ChatProjectKind; mainConversationId?: string; repositories?: import("../lib/types").ChatRepositoryBinding[]; localDirectories?: import("../lib/types").ChatLocalDirectoryBinding[]; detachedRepositories?: string[]; instructions?: string; revision: number; archived: boolean; purgeState?: "purging" | "failed"; purgeError?: string; createdAt: string; updatedAt: string };
export type ChatProjectThread = GeneratedChatProjectThread;
export type ChatProjectMemory = { id: string; projectId: string; title: string; content: string; sourceKind?: string; sourceUri?: string; sourceConversationId?: string; sourceTurnId?: string; sourceStatus?: "manual" | "available" | "unavailable"; revision: number; disabled: boolean; createdAt: string; updatedAt: string };
export type { ChatProjectMemoryHistoryEntry };
type ThreadTarget = { workspaceId: string; projectId: string; conversationId: string; idempotencyKey?: string };
type ThreadScope = Pick<ThreadTarget, "workspaceId" | "projectId"> & { conversationId?: string; parentConversationId?: string; runtimeId?: string; modelRef?: { gatewayId: string; model: string } };

function scopedThread(thread: ChatProjectThread, target: ThreadScope): ChatProjectThread {
  if (!thread || typeof thread.id !== "string" || !thread.id || thread.workspaceId !== target.workspaceId || thread.projectId !== target.projectId || target.conversationId && thread.id !== target.conversationId || target.parentConversationId && thread.parentConversationId !== target.parentConversationId) {
    throw new ApiClientError(502, "chat.thread_scope_mismatch", "Thread response does not match the requested scope.", null);
  }
  if (target.runtimeId && thread.runtimeId !== target.runtimeId || target.modelRef && (thread.modelRef?.gatewayId !== target.modelRef.gatewayId || thread.modelRef?.model !== target.modelRef.model)) {
    throw new ApiClientError(502, "chat.thread_execution_mismatch", "Thread execution does not match the requested selection.", null);
  }
  return thread;
}

export async function listChatProjectThreads(workspaceId: string, projectId: string, environment?: ExecutionEnvironment) {
  const result = list<ChatProjectThread>(await chatProjectThreadList({ workspaceId, projectId }, { headers: executionHeaders(environment) }));
  return { ...result, items: result.items.map(thread => scopedThread(thread, { workspaceId, projectId })) };
}

export async function getChatProjectThread(workspaceId: string, projectId: string, conversationId: string, environment?: ExecutionEnvironment) {
  return scopedThread(item<ChatProjectThread>(await chatProjectThreadGet({ workspaceId, projectId, conversationId }, { headers: executionHeaders(environment) })), { workspaceId, projectId, conversationId });
}

export async function createChatProjectThread(input: ChatProjectThreadCreateRequest & { idempotencyKey?: string }) {
  const { idempotencyKey, ...body } = input;
  const key = idempotencyKey ?? createRequestId();
  return scopedThread(item<ChatProjectThread>(await runWithCloudSandboxWake(() => chatProjectThreadCreate(body, { headers: { ...idempotencyHeaders(key), ...executionHeaders() } }), { workspaceId: input.workspaceId })), input);
}

export async function reviewChatProjectThread(input: ChatProjectThreadReviewRequest & { idempotencyKey?: string }, environment?: ExecutionEnvironment) {
  const { idempotencyKey, ...body } = input;
  const key = idempotencyKey ?? createRequestId();
  return scopedThread(item<ChatProjectThread>(await runWithCloudSandboxWake(() => chatProjectThreadReview(body, { headers: { ...idempotencyHeaders(key), ...executionHeaders(environment) } }), { environment, workspaceId: input.workspaceId })), input);
}

export async function cleanupChatProjectThread(input: ThreadTarget & { discardChanges: boolean; expectedRevision: number }) {
  const { idempotencyKey, ...body } = input;
  const key = idempotencyKey ?? createRequestId();
  return scopedThread(item<ChatProjectThread>(await runWithCloudSandboxWake(() => chatProjectThreadCleanup(body, { headers: { ...idempotencyHeaders(key), ...executionHeaders() } }), { workspaceId: input.workspaceId })), input);
}

export async function bindChatProjectMain(input: ThreadTarget) {
  const { idempotencyKey, ...body } = input;
  const project = item<ChatProject>(await chatProjectMainBind(body, { headers: { ...idempotencyHeaders(idempotencyKey), ...executionHeaders() } }));
  if (!project || project.workspaceId !== input.workspaceId || project.id !== input.projectId || project.mainConversationId !== input.conversationId) {
    throw new ApiClientError(502, "chat.project_scope_mismatch", "Project response does not match the requested main conversation.", null);
  }
  return project;
}

export async function setProjectRepositoryAssociation(input: { workspaceId: string; projectId: string; repositoryPath: string; associated: boolean; expectedRevision: number; idempotencyKey?: string }) {
  const { idempotencyKey, ...body } = input;
  const key = idempotencyKey ?? createRequestId();
  const project = item<ChatProject>(await runWithCloudSandboxWake(() => chatProjectRepositoryAssociation(body, { headers: { ...idempotencyHeaders(key), ...executionHeaders() } }), { workspaceId: input.workspaceId }));
  if (!project || project.workspaceId !== input.workspaceId || project.id !== input.projectId) {
    throw new ApiClientError(502, "chat.project_scope_mismatch", "Repository association response does not match the requested project.", null);
  }
  return project;
}

type List<T> = { items: T[]; total: number };

const idempotencyHeaders = (idempotencyKey?: string) => ({ "Idempotency-Key": idempotencyKey ?? createRequestId() });
const item = <T>(envelope: { data: unknown }) => envelope.data as T;
const list = <T>(envelope: { data: unknown[]; total: number }): List<T> => ({ items: envelope.data as T[], total: envelope.total });

/** 生成客户端负责认证和错误 envelope；这里只保持页面领域类型与列表投影。 */
const executionHeaders = (environment?: ExecutionEnvironment) => {
  const resolved = environment ?? currentExecutionEnvironment();
  return { "X-Fusion-Machine-ID": resolved.kind === "machine" ? resolved.machineId : "" };
};
export async function listChatProjects(workspaceId: string, environment?: ExecutionEnvironment) { return list<ChatProject>(await chatProjectList({ workspaceId }, { headers: executionHeaders(environment) })); }
export async function createChatProject(input: { workspaceId: string; name: string; kind?: ChatProjectKind; rootPath?: string; instructions?: string; repositories?: import("../lib/types").ChatRepositoryBinding[]; localDirectories?: import("../lib/types").ChatLocalDirectoryBinding[]; idempotencyKey?: string }) { const { idempotencyKey, ...body } = input; const key = idempotencyKey ?? createRequestId(); return item<ChatProject>(await runWithCloudSandboxWake(() => chatProjectCreate(body, { headers: { ...idempotencyHeaders(key), ...executionHeaders() } }), { workspaceId: input.workspaceId })); }
export async function updateChatProject(input: { workspaceId: string; projectId: string; name: string; instructions: string; archived: boolean; expectedRevision: number; localDirectories?: import("../lib/types").ChatLocalDirectoryBinding[]; idempotencyKey?: string }, environment?: ExecutionEnvironment) { const { idempotencyKey, ...body } = input; const key = idempotencyKey ?? createRequestId(); return item<ChatProject>(await runWithCloudSandboxWake(() => chatProjectUpdate(body, { headers: { ...idempotencyHeaders(key), ...executionHeaders(environment) } }), { environment, workspaceId: input.workspaceId })); }
export async function listChatProjectMemories(workspaceId: string, projectId: string, query: MemoryPageQuery = {}, signal?: AbortSignal): Promise<MemoryPage<ChatProjectMemory>> { return (await chatProjectMemoryList({ workspaceId, projectId, ...query }, { signal, headers: executionHeaders() })).data; }
export async function upsertChatProjectMemory(input: { workspaceId: string; projectId: string; id?: string; title: string; content: string; disabled?: boolean; expectedRevision: number; idempotencyKey?: string }) { const { idempotencyKey, ...body } = input; const key = idempotencyKey ?? createRequestId(); return item<ChatProjectMemory>(await runWithCloudSandboxWake(() => chatProjectMemoryUpsert(body, { headers: { ...idempotencyHeaders(key), ...executionHeaders() } }), { workspaceId: input.workspaceId })); }
export async function deleteChatProjectMemory(input: { workspaceId: string; projectId: string; id: string; expectedRevision: number; idempotencyKey?: string }) { const { idempotencyKey, ...body } = input; const key = idempotencyKey ?? createRequestId(); return item<ChatProjectMemory>(await runWithCloudSandboxWake(() => chatProjectMemoryDelete(body, { headers: { ...idempotencyHeaders(key), ...executionHeaders() } }), { workspaceId: input.workspaceId })); }
export async function listChatProjectMemoryHistory(workspaceId: string, projectId: string, memoryId: string, query: { cursor?: string; size?: number } = {}, signal?: AbortSignal) { return (await chatProjectMemoryHistory({ workspaceId, projectId, memoryId, ...query }, { signal, headers: executionHeaders() })).data; }
export async function restoreChatProjectMemory(input: { workspaceId: string; projectId: string; id: string; revision: number; expectedRevision: number; idempotencyKey?: string }) { const { idempotencyKey, ...body } = input; const key = idempotencyKey ?? createRequestId(); return item<ChatProjectMemory>(await runWithCloudSandboxWake(() => chatProjectMemoryRestore(body, { headers: { ...idempotencyHeaders(key), ...executionHeaders() } }), { workspaceId: input.workspaceId })); }

export type { ThreadDispatchOperation } from "./generated/models";
function scopedDispatch(operation: ThreadDispatchOperation, scope: { workspaceId: string; projectId: string; parentConversationId: string }) {
  if (!operation || operation.workspaceId !== scope.workspaceId || operation.projectId !== scope.projectId || operation.parentConversationId !== scope.parentConversationId) throw new ApiClientError(502, "chat.dispatch_scope_mismatch", "Dispatch scope mismatch", null);
  return operation;
}
export async function listChatProjectDispatches(workspaceId: string, projectId: string, parentConversationId: string, environment?: ExecutionEnvironment) {
  const scope = { workspaceId, projectId, parentConversationId };
  const result = await chatProjectThreadDispatchList(scope, { headers: executionHeaders(environment) });
  return result.data.map(operation => scopedDispatch(operation, scope));
}
export async function decideChatProjectDispatch(input: ThreadDispatchDecision & { idempotencyKey?: string }, environment?: ExecutionEnvironment) {
  const { idempotencyKey, ...body } = input;
  const key = idempotencyKey ?? createRequestId();
  return scopedDispatch(item<ThreadDispatchOperation>(await runWithCloudSandboxWake(() => chatProjectThreadDispatchDecision(body, { headers: { ...executionHeaders(environment), ...idempotencyHeaders(key) } }), { environment, workspaceId: input.workspaceId })), body);
}
export async function cancelChatProjectDispatch(input: ThreadDispatchDecision & { idempotencyKey?: string }, environment?: ExecutionEnvironment) {
  const { idempotencyKey, ...body } = input;
  const key = idempotencyKey ?? createRequestId();
  return scopedDispatch(item<ThreadDispatchOperation>(await runWithCloudSandboxWake(() => chatProjectThreadDispatchCancel(body, { headers: { ...executionHeaders(environment), ...idempotencyHeaders(key) } }), { environment, workspaceId: input.workspaceId })), body);
}

export async function captureChatProjectDelivery(input: ThreadDeliveryCaptureRequest & { idempotencyKey?: string }, environment?: ExecutionEnvironment) {
  const { idempotencyKey, ...body } = input;
  const key = idempotencyKey ?? createRequestId();
  const delivery = item<ThreadDelivery>(await runWithCloudSandboxWake(() => chatProjectThreadDeliveryCapture(body, { headers: { ...executionHeaders(environment), ...idempotencyHeaders(key) } }), { environment, workspaceId: input.workspaceId }));
  if (!delivery || delivery.threadId !== input.conversationId) throw new ApiClientError(502, "chat.delivery_scope_mismatch", "Delivery scope mismatch", null);
  return delivery;
}

export async function purgeChatProject(input: { workspaceId: string; projectId: string; confirmName: string; expectedRevision: number; idempotencyKey: string }) {
  const { idempotencyKey, ...body } = input;
  const environment = { kind: "cloud" } as const;
  const result = item<{ projectId: string; purged: boolean }>(await runWithCloudSandboxWake(() => chatProjectPurge(body, { headers: { ...idempotencyHeaders(idempotencyKey), ...executionHeaders(environment) } }), { environment, workspaceId: input.workspaceId }));
  if (result?.projectId !== input.projectId || result.purged !== true) throw new ApiClientError(502, "chat.project_scope_mismatch", "Project purge response does not match the requested project.", null);
  return result;
}
