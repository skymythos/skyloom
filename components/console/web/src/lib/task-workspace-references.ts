import { useSyncExternalStore } from "react";
import { LocalizedError } from "./i18n-errors";
import { currentClientDraftScope, type ClientDraftScope, useClientDraftScope } from "./client-draft-scope";
import { taskWorkspaceRequest, taskTargetKey, type TaskWorkspaceArea, type TaskWorkspaceTarget } from "./task-workspace-api";
import type { FileReference } from "../components/session-editor-state";

export interface TaskWorkspaceReference {
  target: TaskWorkspaceTarget; area: TaskWorkspaceArea; path: string; revision: string;
  content: string; sha256: string; startLine?: number; endLine?: number; unsaved?: boolean; useSnapshot?: boolean;
}
const drafts = new Map<ClientDraftScope, Map<string, TaskWorkspaceReference[]>>();
const owners = new WeakMap<TaskWorkspaceReference, () => boolean>();
const listeners = new Set<() => void>();
const empty: TaskWorkspaceReference[] = [];
const notify = () => listeners.forEach(listener => listener());
function partitionFor(scope: ClientDraftScope) {
  let partition = drafts.get(scope);
  if (!partition) {
    partition = new Map(); drafts.set(scope, partition);
    scope.onClear(() => { drafts.delete(scope); notify(); });
  }
  return partition;
}

export async function addTaskWorkspaceReference(target: TaskWorkspaceTarget, area: TaskWorkspaceArea, value: FileReference) {
  const scope = currentClientDraftScope(target.workspaceId), valid = scope.capture();
  scope.assertCurrent(valid);
  const bytes = new TextEncoder().encode(value.content);
  if (!value.revision || bytes.length > 24 << 10) throw new LocalizedError("taskWorkspace.referenceUnavailable");
  const hash = await crypto.subtle.digest("SHA-256", bytes);
  scope.assertCurrent(valid);
  const reference: TaskWorkspaceReference = { target: { ...target }, area, path: value.path, revision: value.revision, content: value.content,
    sha256: [...new Uint8Array(hash)].map(byte => byte.toString(16).padStart(2, "0")).join(""), startLine: value.startLine, endLine: value.endLine, unsaved: value.unsaved };
  const key = taskTargetKey(target), partition = partitionFor(scope);
  const previous = partition.get(key) ?? [];
  if (previous.length >= 8 || previous.reduce((size, row) => size + new TextEncoder().encode(row.content).length, bytes.length) > 64 << 10) throw new LocalizedError("taskWorkspace.referenceLimit");
  owners.set(reference, valid);
  partition.set(key, [...previous, reference]); notify();
}

export function useTaskWorkspaceReferences(target?: TaskWorkspaceTarget) {
  const scope = useClientDraftScope(target?.workspaceId ?? "");
  const key = target ? taskTargetKey(target) : "", valid = scope.capture();
  const references = useSyncExternalStore(listener => { listeners.add(listener); return () => { listeners.delete(listener); }; }, () => drafts.get(scope)?.get(key) ?? empty);
  const update = (change: (current: TaskWorkspaceReference[]) => TaskWorkspaceReference[]) => {
    if (!target || scope.workspaceId !== target.workspaceId || !valid()) return;
    const partition = partitionFor(scope);
    partition.set(key, change(partition.get(key) ?? empty)); notify();
  };
  return { references,
    useSnapshot: (index: number, value: boolean) => update(current => current.map((row, item) => {
      if (item !== index) return row;
      const next = { ...row, useSnapshot: value }; owners.set(next, valid); return next;
    })),
    remove: (index: number) => update(current => current.filter((_, item) => item !== index)),
    clearSent: (sent: TaskWorkspaceReference[]) => update(current => current.filter(row => !sent.includes(row))) };
}

// 仅校验当前版本；明确选用已选版本时保留原字节，不以最新文件替换引用。
export async function validateTaskWorkspaceReferences(references: TaskWorkspaceReference[] = []) {
  for (const reference of references) {
    const scope = currentClientDraftScope(reference.target.workspaceId), valid = owners.get(reference) ?? scope.capture();
    scope.assertCurrent(valid);
    if (reference.useSnapshot) continue;
    try {
      const current = await taskWorkspaceRequest<{ revision?: string }>(reference.target, reference.area, "read", { path: reference.path, offset: 0, limit: 1 });
      scope.assertCurrent(valid);
      if (current.payload.revision !== reference.revision) throw new LocalizedError("taskWorkspace.referenceChanged");
    } catch (cause) { scope.assertCurrent(valid); throw new LocalizedError("taskWorkspace.referenceChanged", { path: reference.path }, { cause }); }
  }
}
