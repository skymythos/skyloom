import { requestHTTP } from "./http-api";
import { SessionFileCommands, type SessionFileTransport } from "./session-file-commands";
import type { SessionFilesAccess } from "../components/session-files-panel";
import type { TaskWorkspaceScope, ChatSessionFileEditControl, ChatSessionFileEditResult } from "../api/generated/models";

export type TaskWorkspaceTarget = TaskWorkspaceScope;
export type TaskWorkspaceArea = "inputs" | "code" | "artifacts";
type Operation = "close_ide" | "resolve" | "list" | "read" | "control" | "edit" | "status" | "reconcile" | "changes" | "diff";
type Envelope<T> = { target: TaskWorkspaceTarget; area: TaskWorkspaceArea; payload: T };

export function taskTargetKey(target: TaskWorkspaceTarget) {
  return JSON.stringify([target.workspaceId, target.taskId, target.workNodeId, target.attempt, target.executionGeneration, target.runtimeGeneration, target.sessionId]);
}

export async function taskWorkspaceRequest<T>(target: TaskWorkspaceTarget, area: TaskWorkspaceArea, operation: Operation, payload: object): Promise<Envelope<T>> {
  const value = await requestHTTP<Envelope<T>>("task.workspace", { target, area, operation, payload });
  const bound = operation === "resolve"
    ? value.target.workspaceId === target.workspaceId && value.target.taskId === target.taskId && value.target.workNodeId === target.workNodeId
    : taskTargetKey(value.target) === taskTargetKey(target);
  if (!bound || value.area !== area || value.target.attempt < 1 || value.target.executionGeneration < 1 || value.target.runtimeGeneration < 1) throw new Error("task_workspace.target_changed");
  return value;
}

export async function resolveTaskWorkspace(workspaceId: string, taskId: string, workNodeId: string) {
  const query = { workspaceId, taskId, workNodeId, attempt: 1, executionGeneration: 1, runtimeGeneration: 1, sessionId: "" };
  return (await taskWorkspaceRequest(query, "code", "resolve", {})).target;
}

const access = new Map<string, SessionFilesAccess>();
export function taskWorkspaceAccess(target: TaskWorkspaceTarget, area: TaskWorkspaceArea): SessionFilesAccess {
  const identity = `task:${taskTargetKey(target)}:${area}`;
  const existing = access.get(identity);
  if (existing) return existing;
  const call = async <T,>(operation: Operation, value: object) => (await taskWorkspaceRequest<T>(target, area, operation, value)).payload;
  const transport: SessionFileTransport = {
    getControl: value => call<ChatSessionFileEditControl>("control", { clientId: value.clientId }),
    edit: value => { const { workspaceId: _ws, conversationId: _conversation, scope: _scope, ...body } = value; return call<ChatSessionFileEditResult>("edit", body); },
    status: value => call<ChatSessionFileEditResult>("status", { clientId: value.clientId, requestId: value.requestId }),
    reconcile: value => { const { workspaceId: _ws, conversationId: _conversation, scope: _scope, ...body } = value; return call<ChatSessionFileEditResult>("reconcile", body); },
  };
  const result: SessionFilesAccess = {
    commands: new SessionFileCommands(target.workspaceId, identity, transport),
    list: () => call("list", {}),
    read: (_ws, _conversation, _scope, path, offset, limit = 256 << 10) => call("read", { path, offset, limit }),
  };
  access.set(identity, result);
  return result;
}
