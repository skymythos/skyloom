import { importChatConversation } from "../api/chat-import";
import { createChatProject, updateChatProject, type ChatProject } from "../api/chat-projects";
import { createMarketplaceAssetDraft, saveMarketplaceAssetDraft, uploadSkillDraftArchive } from "./http-api";
import { LocalizedError } from "./i18n-errors";
import { readMCPAssetContent, type MCPAssetContent, type MCPConnection } from "./mcp-assets-api";
import { mcpVariableKey, type MCPParameterGroup, type MCPValueBinding } from "./mcp-value-bindings";
import { createRequestId } from "./request-id";
import type { LocalImportItem, LocalMCP } from "./skybot-import-package";
import type { MarketplaceAsset } from "./types";

type ImportAsset = Extract<LocalImportItem, { kind: "skill" | "mcp" }>;
type ImportSession = Extract<LocalImportItem, { kind: "session" }>;
export type MCPImportOptions = { endpoint?: string; auth?: "header" | "query" };
export type AssetImportProgress = { createKey?: string };

export function localAssetName(item: ImportAsset) {
  if (item.kind === "skill") return item.name.trim();
  const slug = item.name.toLowerCase().replace(/[^a-z0-9-]+/g, "-").replace(/^-+|-+$/g, "");
  const name = /^[a-z]/.test(slug) ? slug : `mcp-${slug || "local"}`;
  return name.slice(0, 63).replace(/-+$/, "");
}

export function mergeLocalInstructions(current: string, selected: string[]) {
  const separator = "\n\n---\n\n";
  const parts = current.trim() ? [current] : [];
  for (const text of selected.map(value => value.trim())) {
    if (text && !parts.some(part => `${separator}${part.trim()}${separator}`.includes(`${separator}${text}${separator}`))) parts.push(text);
  }
  return parts.join(separator);
}

function envGroup(name: string, group: MCPParameterGroup, fields: string[]): Record<string, MCPValueBinding> {
  return Object.fromEntries(fields.map((field, index) => {
    const label = field.toUpperCase().replace(/[^A-Z0-9_]/g, "_").slice(0, 42);
    const key = mcpVariableKey(name, `${group}_${index + 1}_${label}`);
    return [field, { kind: "envRef", key, secret: true }];
  }));
}

function mcpEndpoint(endpoint: string) {
  try {
    const url = new URL(endpoint);
    if (["http:", "https:"].includes(url.protocol) && !url.username && !url.password && !url.search && !url.hash) return url.href;
  } catch { /* Invalid URL is an import validation error. */ }
  throw new LocalizedError("skybot.import.invalidEndpoint");
}

export function importMCPConnection(name: string, data: LocalMCP, options?: MCPImportOptions): MCPConnection {
  if (data.transport === "stdio") return importStdio(name, data);
  const headers = data.headerNames ?? [];
  const query = data.queryNames ?? [];
  const auth = options?.auth ?? (headers.length ? "header" : query.length ? "query" : "none");
  if (headers.length && query.length && !options?.auth) throw new LocalizedError("skybot.import.chooseAuth");
  const url = mcpEndpoint((options?.endpoint ?? data.url ?? "").trim());
  return {
    type: "remote_mcp", url, transport: data.transport === "sse" ? "sse" : "streamable-http", auth: { type: auth },
    ...(auth === "header" ? { parameterBindings: { headers: envGroup(name, "headers", headers) } } : {}),
    ...(auth === "query" ? { parameterBindings: { query: envGroup(name, "query", query) } } : {}),
  };
}

function importStdio(name: string, data: LocalMCP): MCPConnection {
  const [flag, packageName, ...extra] = data.args ?? [];
  const validPackage = /^(@[a-z0-9][a-z0-9_.-]*\/)?[a-z0-9][a-z0-9_.-]*$/i;
  const args = data.args ?? [];
  const safeNpx = data.command === "npx" && (args.length === 1 && validPackage.test(flag) || args.length === 2 && (flag === "-y" || flag === "--yes") && validPackage.test(packageName));
  const safeUvx = data.command === "uvx" && args.length === 1 && validPackage.test(flag);
  if (extra.length || (!safeNpx && !safeUvx)) throw new LocalizedError("skybot.import.stdioReview");
  return {
    type: "local_mcp", url: "", command: data.command, args, auth: { type: "none" },
    ...(data.envNames?.length ? { parameterBindings: { env: envGroup(name, "env", data.envNames) } } : {}),
  };
}

/** 不确定网络结果复用原幂等键，明确服务端 5xx 回执允许换新键重试；已有可编辑同名 MCP 时更新连接定义。 */
export async function importLocalAsset(
  item: ImportAsset,
  workspaceId: string,
  progress: AssetImportProgress,
  assertCurrent: () => void,
  options?: MCPImportOptions,
  owner?: string,
  existingMCP?: MarketplaceAsset,
) {
  const name = localAssetName(item);
  assertCurrent();
  if (item.kind === "skill") {
    progress.createKey ??= createRequestId();
    const resolvedOwner = owner?.trim() || name;
    try {
      const draft = await uploadSkillDraftArchive({
        workspaceId,
        scope: "workspace_private",
        name,
        displayName: name,
        owner: resolvedOwner,
        filename: `${name}.zip`,
        archiveBase64: item.archiveBase64,
        idempotencyKey: progress.createKey,
      });
      assertCurrent();
      return draft.capabilityId;
    } catch (error) {
      if (recordedServerFailure(error)) progress.createKey = undefined;
      throw error;
    }
  }
  const existingContent = existingMCP
    ? readMCPAssetContent(
      existingMCP.draft?.content ??
      existingMCP.releases.find(release => release.version === existingMCP.latestVersion)?.content ??
      existingMCP.releases.at(-1)?.content,
    )
    : undefined;
  const content: MCPAssetContent = {
    ...(existingContent?.description ? { description: existingContent.description } : {}),
    mcpServers: { [name]: importMCPConnection(name, item.mcp, options) },
  };
  assertCurrent();
  if (existingMCP) {
    const asset = await saveMarketplaceAssetDraft({
      assetId: existingMCP.id,
      scope: existingMCP.scope,
      targetScope: existingMCP.scope === "public" ? "public" : "workspace",
      workspaceId: existingMCP.maintenanceWorkspaceId ?? existingMCP.originWorkspaceId ?? workspaceId,
      displayName: item.name,
      content,
      expectedRevision: existingMCP.revision,
    });
    assertCurrent();
    return asset.id;
  }
  progress.createKey ??= createRequestId();
  try {
    const asset = await createMarketplaceAssetDraft({ kind: "mcp", name, displayName: item.name, content, scope: "workspace", workspaceId, idempotencyKey: progress.createKey });
    assertCurrent();
    return asset.id;
  } catch (error) {
    if (recordedServerFailure(error)) progress.createKey = undefined;
    throw error;
  }
}

export async function saveProjectInstructions(input: {
  workspaceId: string;
  project?: ChatProject;
  createName?: string;
  instructions: string;
  progress: AssetImportProgress;
  assertCurrent: () => void;
}): Promise<ChatProject> {
  input.assertCurrent();
  input.progress.createKey ??= createRequestId();
  try {
    const project = input.project
      ? await updateChatProject({
        workspaceId: input.workspaceId,
        projectId: input.project.id,
        name: input.project.name,
        instructions: input.instructions,
        archived: input.project.archived,
        expectedRevision: input.project.revision,
        idempotencyKey: input.progress.createKey,
      })
      : await createChatProject({
        workspaceId: input.workspaceId,
        name: input.createName?.trim() || "Project",
        kind: "project",
        instructions: input.instructions,
        idempotencyKey: input.progress.createKey,
      });
    input.assertCurrent();
    return project;
  } catch (error) {
    if (recordedServerFailure(error)) input.progress.createKey = undefined;
    throw error;
  }
}

export async function importLocalSession(
  item: ImportSession,
  workspaceId: string,
  progress: AssetImportProgress,
  assertCurrent: () => void,
  projectId?: string,
): Promise<string> {
  assertCurrent();
  progress.createKey ??= createRequestId();
  try {
    const detail = await importChatConversation({
      workspaceId,
      title: item.session.title || item.name,
      source: item.source,
      externalSessionId: item.session.sessionId,
      projectId: projectId?.trim() || undefined,
      runtimeId: item.source,
      messages: item.session.messages,
      idempotencyKey: progress.createKey,
    });
    assertCurrent();
    return detail.conversation.id;
  } catch (error) {
    if (recordedServerFailure(error)) progress.createKey = undefined;
    throw error;
  }
}

function recordedServerFailure(error: unknown) {
  return typeof error === "object" && error !== null && "status" in error && typeof error.status === "number" && error.status >= 500 &&
    "code" in error && typeof error.code === "string" && !/^(http|response)\.|idempotency/.test(error.code);
}
