import { HTTPClientError } from "../lib/http-error";
import { createRequestId } from "../lib/request-id";
import type { Translator } from "../lib/i18n";
import type { MarketplaceAsset } from "../lib/types";
import { createMarketplaceAssetDraft } from "../lib/http-api";
import { listArtifactEnvironmentValues, saveArtifactEnvironmentValue } from "../lib/environment-config-api";
import { beginMCPOAuth, MCPAssetError, type MCPAssetContent } from "../lib/mcp-assets-api";

export interface MCPCreationSubmission { name: string; displayName: string; content: MCPAssetContent; personalValues: Record<string, string>; requestId: string; oauth: boolean; scope?: "workspace" | "public" }
export interface MCPCreationProgress { asset?: MarketplaceAsset; savedKeys: Set<string>; createKey?: string; }
/** 每个成功步骤落在页面内进度中；网络失败重试复用相同幂等键和已完成步骤。 */
export async function completeMCPCreation(t: Translator, workspaceId: string, submission: MCPCreationSubmission, progress: MCPCreationProgress, onProgress: () => void, onSecretStored: (key: string) => void): Promise<string> {
  if (!progress.asset) {
    progress.createKey ??= submission.requestId;
    try { progress.asset = await createMarketplaceAssetDraft({ kind: "mcp", name: submission.name, displayName: submission.displayName, content: submission.content, scope: submission.scope ?? "workspace", workspaceId, idempotencyKey: progress.createKey }); }
    catch (cause) { if (isMCPBusinessFailure(cause)) progress.createKey = createRequestId(); throw cause; }
    onProgress();
  }
  const binding = { workspaceId, assetId: progress.asset.id, version: "current", environmentId: "default" };
  const values = Object.entries(submission.personalValues).filter(([key]) => !progress.savedKeys.has(key));
  if (values.length) {
    const input = { artifactKind: "mcp" as const, artifactId: progress.asset.id, artifactVersion: "current", workspaceId, environmentId: "default" };
    const statuses = await listArtifactEnvironmentValues(input);
    for (const [key, value] of values) {
      await saveArtifactEnvironmentValue({ ...input, key, value, expectedRevision: statuses.find(item => item.key === key)?.revision ?? 0 });
      progress.savedKeys.add(key); delete submission.personalValues[key]; onSecretStored(key); onProgress();
    }
  }
  const detail = `/w/${encodeURIComponent(workspaceId)}/marketplace/mcps/${encodeURIComponent(progress.asset.id)}`;
  if (!submission.oauth) return detail;
  const returnTo = `/w/${encodeURIComponent(workspaceId)}/connectors/mcp/${encodeURIComponent(progress.asset.id)}`;
  return (await beginMCPOAuth(t, { ...binding, returnTo }, createRequestId())).url;
}

/** 仅业务信封确认的失败可换幂等键；网络异常与无法解析的响应继续原请求。 */
function isMCPBusinessFailure(cause: unknown): boolean {
  if (cause instanceof Error && "code" in cause && typeof cause.code === "string" && /idempotency_(in_progress|unavailable|conflict)$/.test(cause.code)) return false;
  return cause instanceof MCPAssetError && !cause.code.startsWith("http.") || cause instanceof HTTPClientError && cause.status >= 400 && !/^(http|response)\./.test(cause.code);
}
export function isMCPDefinitionRejection(cause: unknown): boolean {
  return isMCPBusinessFailure(cause) && cause instanceof Error && "code" in cause && typeof cause.code === "string" && /invalid|forbidden|unauthorized|name_exists/.test(cause.code);
}
