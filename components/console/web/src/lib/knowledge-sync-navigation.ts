import type { KnowledgeSyncCapability } from "./knowledge-sync-api";

export function knowledgeSyncAuthorizationHref(workspaceId: string, source: KnowledgeSyncCapability, taskId = "new", userId?: string) {
  const connector = source.sourceType === "github_wiki" ? `git:${source.connectorId.replace(/^git-/, "")}` : `enterprise:${source.sourceType}`;
  const params = new URLSearchParams({ connector, syncTask: taskId, syncSource: source.sourceType, syncConnector: source.connectorId });
  if (userId) params.set("syncUser", userId);
  return `/w/${encodeURIComponent(workspaceId)}/connectors?${params}`;
}
/** 返回地址只由当前工作区和已验证的任务身份构造，不接受任意 returnTo。 */
export function knowledgeSyncReturn(workspaceId: string, userId: string, params: URLSearchParams) {
  const taskId = params.get("syncTask"), connectorId = params.get("syncConnector"), sourceType = params.get("syncSource");
  if (!taskId || !/^[a-zA-Z0-9_-]{1,128}$/.test(taskId) || params.get("syncUser") !== userId) return undefined;
  if (sourceType === "feishu" && connectorId !== "enterprise-feishu" || sourceType === "lark" && connectorId !== "enterprise-lark" || sourceType === "github_wiki" && !/^git-[a-zA-Z0-9_-]+$/.test(connectorId ?? "")) return undefined;
  if (!["feishu", "lark", "github_wiki"].includes(sourceType ?? "")) return undefined;
  return { connectorId: connectorId!, taskId, to: `/w/${encodeURIComponent(workspaceId)}/knowledge/sync/${taskId === "new" ? "new" : `tasks/${encodeURIComponent(taskId)}/edit`}` };
}
