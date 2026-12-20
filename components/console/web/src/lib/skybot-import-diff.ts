import type { ChatProject } from "../api/chat-projects";
import { canMaintainCapability, canMaintainWorkspaceResource } from "./access";
import { readMCPAssetContent, type MCPConnection } from "./mcp-assets-api";
import type { MCPParameterBindings } from "./mcp-value-bindings";
import { importMCPConnection, localAssetName, mergeLocalInstructions, type MCPImportOptions } from "./skybot-import";
import type { ProjectImportTarget } from "./skybot-import-draft";
import { openLocalSkillArchive } from "./skybot-import-skill-preview";
import { importItemScope, type LocalImportItem } from "./skybot-import-package";
import type { AuthIdentity, MarketplaceAsset, SkillDraftSummaryView, SkillDraftView } from "./types";

export const importCategories = ["instructions", "project-instructions", "skill", "mcp", "session"] as const;
export type ImportCategory = (typeof importCategories)[number];
export type ImportSyncStatus = "loading" | "new" | "updatable" | "unchanged" | "conflict" | "error";
export type SkillFileDiffStatus = "added" | "modified" | "removed" | "unchanged";

export type SkillComparison = {
  changed: boolean;
  fileStatuses: Record<string, SkillFileDiffStatus>;
  localTexts: Record<string, string>;
};

export type ItemDiffInfo = {
  status: ImportSyncStatus;
  existingSkillDraft?: SkillDraftSummaryView;
  remoteSkillDraft?: SkillDraftView;
  skillComparison?: SkillComparison;
  existingMCP?: MarketplaceAsset;
  matchedProject?: ChatProject;
  targetProject?: ProjectImportTarget;
  targetProjectObj?: ChatProject;
};

export function itemImportCategory(item: LocalImportItem): ImportCategory {
  if (item.kind === "instructions") {
    return importItemScope(item) === "project" ? "project-instructions" : "instructions";
  }
  return item.kind;
}

function normalizePath(value?: string): string {
  return value ? value.trim().replace(/[\\/]+$/, "") : "";
}

/** 按 rootPath 优先、其次按名称自动匹配未归档的目标 ChatProject。 */
export function matchChatProject(
  item: Pick<LocalImportItem, "name" | "projectName" | "projectPath">,
  projects: ChatProject[],
): ChatProject | undefined {
  const activeProjects = projects.filter(project => !project.archived);
  const targetPath = normalizePath(item.projectPath);
  if (targetPath) {
    const byPath = activeProjects.find(project => normalizePath(project.rootPath) === targetPath);
    if (byPath) return byPath;
  }
  const rawName = item.projectName?.trim() || item.name.trim();
  const targetName = rawName.toLowerCase();
  if (!targetName) return undefined;
  return activeProjects.find(project => project.name.trim() === rawName)
    ?? activeProjects.find(project => project.name.trim().toLowerCase() === targetName);
}

/** 判断已有 Skill 草稿是否可由当前用户在目标工作区原位更新。 */
export function canMaintainExistingSkillDraft(
  draft: SkillDraftSummaryView,
  identity: AuthIdentity | undefined,
  workspaceId: string,
): boolean {
  if (!identity) return false;
  if (draft.scope !== "workspace_private" || draft.workspaceId !== workspaceId) return false;
  return canMaintainCapability(identity, draft);
}

/** 判断已有 MCP 资产是否可由当前用户在工作区内原位更新连接定义。 */
export function canMaintainExistingMCPAsset(
  asset: MarketplaceAsset,
  identity: AuthIdentity | undefined,
): boolean {
  if (asset.builtin || !identity || asset.status !== "active") return false;
  if (asset.scope !== "workspace") return false;
  return canMaintainWorkspaceResource(identity, asset.maintenanceWorkspaceId || asset.originWorkspaceId, asset.authorUserId);
}

export function readExistingMCPConnection(asset: MarketplaceAsset, preferredName: string): MCPConnection | undefined {
  const content = readMCPAssetContent(
    asset.draft?.content ??
    asset.releases.find(release => release.version === asset.latestVersion)?.content ??
    asset.releases.at(-1)?.content,
  );
  if (!content) return undefined;
  return content.mcpServers[preferredName] ?? Object.values(content.mcpServers)[0];
}

function sortedBindingGroup(group?: Record<string, { kind: string; key?: string; value?: string; secret?: boolean }>) {
  if (!group) return undefined;
  const entries = Object.entries(group).sort(([a], [b]) => a.localeCompare(b));
  return entries.length ? entries : undefined;
}

function normalizeBindings(bindings?: MCPParameterBindings) {
  if (!bindings) return undefined;
  const normalized = {
    headers: sortedBindingGroup(bindings.headers),
    query: sortedBindingGroup(bindings.query),
    env: sortedBindingGroup(bindings.env),
  };
  return !normalized.headers && !normalized.query && !normalized.env ? undefined : normalized;
}

function normalizeMCPConnection(conn: MCPConnection) {
  return {
    type: conn.type ?? "remote_mcp",
    url: (conn.url ?? "").trim(),
    transport: conn.type === "local_mcp" ? "" : (conn.transport || "streamable-http"),
    command: conn.command ?? "",
    args: conn.args ?? [],
    authType: conn.auth?.type ?? "none",
    bindings: normalizeBindings(conn.parameterBindings),
  };
}

export function isMCPConnectionEqual(incoming: MCPConnection, existing: MCPConnection | undefined): boolean {
  if (!existing) return false;
  return JSON.stringify(normalizeMCPConnection(incoming)) === JSON.stringify(normalizeMCPConnection(existing));
}

/** 对比本机 Skill ZIP 与线上 SkillDraftView 文件差异。 */
export async function compareLocalSkillWithDraft(
  archiveBase64: string,
  remote: SkillDraftView,
): Promise<SkillComparison> {
  const archive = openLocalSkillArchive(archiveBase64);
  const remoteMap = new Map(remote.files.map(file => [file.path, file]));
  const localPaths = new Set(archive.files.map(file => file.path));
  const fileStatuses: Record<string, SkillFileDiffStatus> = {};
  const localTexts: Record<string, string> = {};
  let changed = false;

  for (const file of archive.files) {
    const remoteFile = remoteMap.get(file.path);
    const content = await archive.readText(file.path);
    if (content.status === "text") localTexts[file.path] = content.text;
    if (!remoteFile) {
      fileStatuses[file.path] = "added";
      changed = true;
      continue;
    }
    if (content.status === "text" && remoteFile.kind === "text") {
      if ((remoteFile.content ?? "") === content.text) fileStatuses[file.path] = "unchanged";
      else { fileStatuses[file.path] = "modified"; changed = true; }
    } else if (content.status === "binary" && remoteFile.kind === "binary" && remoteFile.size === file.size) {
      fileStatuses[file.path] = "unchanged";
    } else {
      fileStatuses[file.path] = "modified";
      changed = true;
    }
  }
  for (const remoteFile of remote.files) {
    if (!localPaths.has(remoteFile.path)) {
      fileStatuses[remoteFile.path] = "removed";
      changed = true;
    }
  }
  return { changed, fileStatuses, localTexts };
}

export type ComputeImportDiffsInput = {
  items: LocalImportItem[];
  workspaceId: string;
  identity: { data?: AuthIdentity; isPending: boolean; isError: boolean };
  instructions: { data?: { text: string; enabled: boolean }; isPending: boolean; isError: boolean };
  chatProjects: { data?: { items: ChatProject[] }; isPending: boolean; isError: boolean };
  skillDrafts: { data?: SkillDraftSummaryView[]; isPending: boolean; isError: boolean };
  skillDetailMap: Map<string, { data?: SkillDraftView; isPending: boolean; isError: boolean }>;
  skillComparisonMap: Map<string, { data?: SkillComparison; isPending: boolean; isError: boolean }>;
  mcpAssets: { data?: MarketplaceAsset[]; isPending: boolean; isError: boolean };
  projectTargets: Record<string, ProjectImportTarget>;
  options: Record<string, MCPImportOptions>;
};

export function computeImportDiffs(input: ComputeImportDiffsInput): Map<string, ItemDiffInfo> {
  const map = new Map<string, ItemDiffInfo>();
  for (const item of input.items) {
    if (item.kind === "instructions" && item.scope !== "project") {
      if (input.instructions.isPending) map.set(item.id, { status: "loading" });
      else if (input.instructions.isError || !input.instructions.data) map.set(item.id, { status: "error" });
      else if (!input.instructions.data.text.trim()) map.set(item.id, { status: "new" });
      else if (mergeLocalInstructions(input.instructions.data.text, [item.text]) === input.instructions.data.text && input.instructions.data.enabled) map.set(item.id, { status: "unchanged" });
      else map.set(item.id, { status: "updatable" });
    } else if (item.kind === "instructions") {
      if (input.chatProjects.isPending) map.set(item.id, { status: "loading" });
      else if (input.chatProjects.isError || !input.chatProjects.data) map.set(item.id, { status: "error" });
      else {
        const matchedProject = matchChatProject(item, input.chatProjects.data.items);
        const targetProject = input.projectTargets[item.id] ?? (matchedProject
          ? { mode: "existing", projectId: matchedProject.id }
          : { mode: "create", projectName: item.projectName?.trim() || item.name });
        const targetProjectObj = targetProject.mode === "existing"
          ? input.chatProjects.data.items.find(project => project.id === targetProject.projectId)
          : undefined;
        const existingText = targetProjectObj?.instructions ?? "";
        const status: ImportSyncStatus = !targetProjectObj
          ? "new"
          : !existingText.trim()
            ? "updatable"
            : mergeLocalInstructions(existingText, [item.text]) === existingText
              ? "unchanged"
              : "updatable";
        map.set(item.id, { status, matchedProject, targetProject, targetProjectObj });
      }
    } else if (item.kind === "skill") {
      if (input.skillDrafts.isPending || input.identity.isPending) map.set(item.id, { status: "loading" });
      else if (input.skillDrafts.isError || input.identity.isError || !input.skillDrafts.data) map.set(item.id, { status: "error" });
      else {
        const summary = input.skillDrafts.data.find(draft => draft.name === localAssetName(item));
        if (!summary) map.set(item.id, { status: "new" });
        else if (!canMaintainExistingSkillDraft(summary, input.identity.data, input.workspaceId)) {
          map.set(item.id, { status: "conflict", existingSkillDraft: summary });
        } else {
          const detailEntry = input.skillDetailMap.get(summary.capabilityId);
          const comparisonEntry = input.skillComparisonMap.get(item.id);
          if (detailEntry?.isError || comparisonEntry?.isError) {
            map.set(item.id, { status: "updatable", existingSkillDraft: summary, remoteSkillDraft: detailEntry?.data });
          } else if (!detailEntry?.data || !comparisonEntry?.data) {
            map.set(item.id, { status: "loading", existingSkillDraft: summary });
          } else {
            map.set(item.id, {
              status: comparisonEntry.data.changed ? "updatable" : "unchanged",
              existingSkillDraft: summary,
              remoteSkillDraft: detailEntry.data,
              skillComparison: comparisonEntry.data,
            });
          }
        }
      }
    } else if (item.kind === "mcp") {
      if (input.mcpAssets.isPending || input.identity.isPending) map.set(item.id, { status: "loading" });
      else if (input.mcpAssets.isError || input.identity.isError || !input.mcpAssets.data) map.set(item.id, { status: "error" });
      else {
        const name = localAssetName(item);
        const existingMCP = input.mcpAssets.data.find(asset => asset.name === name || asset.name.toLowerCase() === name.toLowerCase());
        if (!existingMCP) map.set(item.id, { status: "new" });
        else if (!canMaintainExistingMCPAsset(existingMCP, input.identity.data)) {
          map.set(item.id, { status: "conflict", existingMCP });
        } else {
          let status: ImportSyncStatus = "updatable";
          try {
            const incomingConn = importMCPConnection(name, item.mcp, input.options[item.id]);
            const existingConn = readExistingMCPConnection(existingMCP, name);
            status = isMCPConnectionEqual(incomingConn, existingConn) ? "unchanged" : "updatable";
          } catch {
            status = "updatable";
          }
          map.set(item.id, { status, existingMCP });
        }
      }
    } else if (item.kind === "session") {
      if (input.chatProjects.isPending) map.set(item.id, { status: "loading" });
      else {
        const matchedProject = input.chatProjects.data
          ? matchChatProject({ name: item.name, projectName: item.projectName, projectPath: item.session.cwd || item.projectPath }, input.chatProjects.data.items)
          : undefined;
        map.set(item.id, { status: "new", matchedProject });
      }
    }
  }
  return map;
}
