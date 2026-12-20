import { chatProjectWorkbenchAnalytics, chatProjectWorkbenchEvents, chatProjectWorkbenchSnapshot } from "./generated/chat/chat";
import type {
  ProjectAnalytics,
  ProjectWorkItem, ProjectWorkbenchEvent, ProjectWorkbenchEvents, ProjectWorkbenchScope,
  ProjectWorkbenchSnapshot,
} from "./generated/models";
import { ApiClientError } from "./errors";
import type { ExecutionEnvironment } from "../lib/execution-environment";

export type WorkbenchScopeInput = { workspaceId: string; projectId: string; parentConversationId: string; environment: ExecutionEnvironment };
export type WorkbenchScope = ProjectWorkbenchScope;
export type { ProjectWorkItem, ProjectAnalytics };
export type WorkbenchSnapshot = ProjectWorkbenchSnapshot;
export type WorkbenchEvent = ProjectWorkbenchEvent;
export type WorkbenchEvents = ProjectWorkbenchEvents;

function params(input: WorkbenchScopeInput) {
  return { workspaceId: input.workspaceId, projectId: input.projectId, parentConversationId: input.parentConversationId };
}
function headers(input: WorkbenchScopeInput) {
  return { "X-Fusion-Machine-ID": input.environment.kind === "machine" ? input.environment.machineId : "" };
}
export function validWorkbenchScope(scope: WorkbenchScope | undefined, input: WorkbenchScopeInput): scope is WorkbenchScope {
  return Boolean(scope?.key && scope.workspaceId === input.workspaceId && scope.projectId === input.projectId && scope.parentConversationId === input.parentConversationId
    && (scope.machineId ?? "") === (input.environment.kind === "machine" ? input.environment.machineId : ""));
}
export function validWorkbenchSnapshot(value: WorkbenchSnapshot, input: WorkbenchScopeInput) {
  return value.schemaVersion === 1 && validWorkbenchScope(value.scope, input)
    && Array.isArray(value.threads) && value.threads.every(thread => thread.workspaceId === input.workspaceId && thread.projectId === input.projectId && thread.parentConversationId === input.parentConversationId);
}
function checked<T extends { schemaVersion: number; scope: WorkbenchScope }>(value: T, input: WorkbenchScopeInput): T {
  if (!value || value.schemaVersion !== 1 || !validWorkbenchScope(value.scope, input)) throw new ApiClientError(502, "chat.workbench_invalid_scope", "Project workbench response has an unknown schema or scope.", null);
  return value;
}
export async function getProjectWorkbenchSnapshot(input: WorkbenchScopeInput, signal?: AbortSignal): Promise<WorkbenchSnapshot> {
  const response = await chatProjectWorkbenchSnapshot(params(input), { headers: headers(input), signal });
  const result = checked(response.data, input);
  if (!validWorkbenchSnapshot(result, input)) throw new ApiClientError(502, "chat.workbench_invalid_threads", "Project workbench contains threads outside the requested scope.", null);
  return result;
}
export async function getProjectWorkbenchEvents(input: WorkbenchScopeInput, afterCursor: number, signal?: AbortSignal): Promise<WorkbenchEvents> {
  const response = await chatProjectWorkbenchEvents({ ...params(input), afterCursor, limit: 100 }, {
    headers: { ...headers(input), "X-Fusion-Workbench-View": "projection-v1" }, signal,
  });
  return checked(response.data, input);
}
export async function getProjectWorkbenchAnalytics(input: WorkbenchScopeInput, from?: string, to?: string, signal?: AbortSignal): Promise<ProjectAnalytics> {
  const response = await chatProjectWorkbenchAnalytics({ ...params(input), from, to }, { headers: headers(input), signal });
  return response.data;
}
