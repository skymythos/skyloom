import { requestHTTP } from "./http-api";

export type KnowledgeSyncSource = "feishu" | "lark" | "slack" | "dingtalk" | "wecom" | "github_wiki" | "api";
export type KnowledgeSyncPhase = "ready" | "partial" | "failed" | "expired" | "paused" | "running" | "waiting" | "blocked";
export type KnowledgeSyncSelection = { include: string[]; exclude: string[]; rules?: { id: string; include: boolean }[]; labels?: Record<string, string> };
export interface KnowledgeSyncCapability {
  sourceType: KnowledgeSyncSource; connectorId: string; name: string; enabled: boolean; exposed: boolean;
  documentSyncEnabled: boolean; available: boolean; blockedReason?: string; revision: number;
  authorization?: { id: string; name: string; status: "ready" | "expired" | "missing" };
}
export interface KnowledgeSyncCatalog {
  canManage: boolean; canManageCapabilities: boolean; sources: KnowledgeSyncCapability[];
  knowledgeBases: { id: string; name: string; description?: string; scope: string; ownerWorkspaceId: string }[];
}
export interface KnowledgeSyncTask {
  id: string; workspaceId: string; name: string; sourceType: KnowledgeSyncSource; connectorId: string;
  authorizationId?: string; ownerUserId: string; knowledgeBaseId: string; folderPath: string; repository?: string;
  apiSourceName?: string; selection: KnowledgeSyncSelection; frequency: "15" | "60" | "1440" | "manual" | "push";
  phase: KnowledgeSyncPhase; paused: boolean; documents: number; failed: number; lastSyncAt?: string;
  lastSuccessAt?: string; lastError?: string; blockedReason?: string; source: string; revision: number; canManage: boolean;
}
export interface KnowledgeSyncRun {
  id: string; rootId: string; status: "running" | "succeeded" | "partial" | "failed" | "authorization_failed" | "stopped";
  startedAt: string; finishedAt?: string; failure?: string;
  items: { externalDocumentId: string; documentId?: string; path?: string;
    status: "imported" | "updated" | "unchanged" | "moved" | "quarantined" | "archived" | "failed"; reason?: string; error?: string }[];
}
export interface KnowledgeSyncNode {
  id: string; parentId?: string; name: string; path: string; url?: string;
  kind: "space" | "folder" | "document" | "repository"; hasChildren: boolean; selectable: boolean; unsupportedReason?: string;
}
export type KnowledgeSyncSave = Pick<KnowledgeSyncTask, "workspaceId" | "name" | "sourceType" | "connectorId" | "authorizationId" | "knowledgeBaseId" | "folderPath" | "repository" | "apiSourceName" | "selection" | "frequency"> & { taskId?: string; expectedRevision: number };
export type KnowledgeSyncSourceQuery = { workspaceId: string; connectorId: string; authorizationId?: string; repository?: string; parentId?: string; cursor?: string };
export const knowledgeSyncKeys = {
  all: ["knowledge-sync"] as const,
  catalog: (workspaceId: string, userId: string) => ["knowledge-sync", workspaceId, userId, "catalog"] as const,
  list: (workspaceId: string, userId: string) => ["knowledge-sync", workspaceId, userId, "list"] as const,
  task: (workspaceId: string, taskId: string, userId: string) => ["knowledge-sync", workspaceId, userId, "task", taskId] as const,
};
export const getKnowledgeSyncCatalog = (workspaceId: string) => requestHTTP<KnowledgeSyncCatalog>("knowledgeSync.catalog", { workspaceId });
export const listKnowledgeSyncTasks = (workspaceId: string) => requestHTTP<KnowledgeSyncTask[]>("knowledgeSync.list", { workspaceId });
export const getKnowledgeSyncTask = (workspaceId: string, taskId: string) => requestHTTP<KnowledgeSyncTask>("knowledgeSync.get", { workspaceId, taskId });
export const listKnowledgeSyncRuns = (workspaceId: string, taskId: string) => requestHTTP<KnowledgeSyncRun[]>("knowledgeSync.runs", { workspaceId, taskId });
export const listKnowledgeSyncSources = (input: KnowledgeSyncSourceQuery) => requestHTTP<{ nodes: KnowledgeSyncNode[]; nextCursor?: string }>("knowledgeSync.sources", input);
export const resolveKnowledgeSyncSource = (input: { workspaceId: string; connectorId: string; authorizationId?: string; url: string }) => requestHTTP<KnowledgeSyncNode>("knowledgeSync.resolve", input);
export const saveKnowledgeSyncTask = (input: KnowledgeSyncSave) => requestHTTP<KnowledgeSyncTask>("knowledgeSync.save", input);
export const controlKnowledgeSyncTask = (input: { workspaceId: string; taskId: string; expectedRevision: number; action: "pause" | "resume" }) => requestHTTP<KnowledgeSyncTask>("knowledgeSync.control", input);
export const deleteKnowledgeSyncTask = (input: { workspaceId: string; taskId: string; expectedRevision: number }) => requestHTTP<object>("knowledgeSync.delete", input);
export const runKnowledgeSyncTask = (input: { workspaceId: string; taskId: string; expectedRevision: number }) => requestHTTP<KnowledgeSyncRun>("knowledgeSync.run", input);
export const saveKnowledgeSyncCapability = (input: { workspaceId: string; connectorId: string; documentSyncEnabled: boolean; expectedRevision: number }) => requestHTTP<KnowledgeSyncCapability>("knowledgeSync.capability.save", input);
