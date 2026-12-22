import type { ComponentType } from "react";
import { readChatLocation, type ChatLocation } from "../../lib/chat-location";
import type { listChatConversations } from "../../lib/http-api";
import type { Translator } from "../../lib/i18n";
import { knowledgeCatalogParams, readKnowledgeCatalog } from "../../lib/knowledge-catalog";
import { hasAnyPlatformPermission, hasAnyWorkspacePermission, type PermissionKey } from "../../lib/permissions";
import { readResourceScope } from "../../lib/resource-scope";
import type { AuthIdentity } from "../../lib/types";
import { formatWorkspaceName } from "../../lib/workspace-name";

export type PrimaryTab =
  | "overview"
  | "inbox"
  | "chat"
  | "employees"
  | "managedAgents"
  | "automations"
  | "machines"
  | "environments"
  | "profile"
  | "workflow"
  | "serverless"
  | "observability"
  | "knowledge"
  | "marketplace"
  | "connectors"
  | "team"
  | "platform";
export type ShellIcon = ComponentType<{ size?: number; className?: string }>;
export type ShellDestination = { id: string; label: string; labelEn: string; path: string; icon: ShellIcon; count?: number; keywords?: string; requiredPermissions?: readonly PermissionKey[]; requiredScope?: "workspace" | "platform" };
export type PrimaryDestination = ShellDestination & { id: PrimaryTab };
export type ContextNavigationGroup = { label: string; labelEn: string; description?: string; descriptionEn?: string; icon?: ShellIcon; items: ShellDestination[] };

export function isDestinationPermitted(identity: AuthIdentity | undefined, workspaceId: string, item: ShellDestination): boolean {
  if (!item.requiredPermissions?.length) return true;
  if (item.requiredScope === "platform") return hasAnyPlatformPermission(identity, item.requiredPermissions);
  return !identity || !workspaceId ? true : hasAnyWorkspacePermission(identity, workspaceId, item.requiredPermissions);
}

/** Determine whether the current user should see the Platform governance entry in the primary rail. */
export function hasPlatformGovernanceAccess(identity: AuthIdentity | undefined): boolean {
  if ((identity?.platformPermissions?.length ?? 0) > 0) return true;
  return identity?.platformRole ? identity.platformRole === "admin" || identity.platformRole === "operations" : Boolean(identity?.isAdmin || identity?.isSystemAdmin);
}

export function productShellGridClass(railExpanded: boolean, hasSidebar: boolean, assistantPinned: boolean) {
  if (hasSidebar && assistantPinned) {
    return railExpanded
      ? "grid-cols-[14.25rem_clamp(var(--shell-sidebar-min-width),var(--shell-sidebar-width),26vw)_minmax(0,1fr)_min(var(--assistant-panel-width),calc((100%_-_14.25rem_-_clamp(var(--shell-sidebar-min-width),var(--shell-sidebar-width),26vw))*0.4))]"
      : "grid-cols-[3.5rem_clamp(var(--shell-sidebar-min-width),var(--shell-sidebar-width),26vw)_minmax(0,1fr)_min(var(--assistant-panel-width),calc((100%_-_3.5rem_-_clamp(var(--shell-sidebar-min-width),var(--shell-sidebar-width),26vw))*0.4))]";
  }
  if (hasSidebar) {
    return railExpanded
      ? "grid-cols-[14.25rem_clamp(var(--shell-sidebar-min-width),var(--shell-sidebar-width),32vw)_minmax(0,1fr)]"
      : "grid-cols-[3.5rem_clamp(var(--shell-sidebar-min-width),var(--shell-sidebar-width),32vw)_minmax(0,1fr)]";
  }
  if (assistantPinned) {
    return railExpanded
      ? "grid-cols-[14.25rem_minmax(0,1fr)_min(var(--assistant-panel-width),calc((100%_-_14.25rem)*0.4))]"
      : "grid-cols-[3.5rem_minmax(0,1fr)_min(var(--assistant-panel-width),calc((100%_-_3.5rem)*0.4))]";
  }
  return railExpanded ? "grid-cols-[14.25rem_minmax(0,1fr)]" : "grid-cols-[3.5rem_minmax(0,1fr)]";
}

export type DisplayRole = "Member" | "Ops" | "Admin";
export type WorkspaceOption = { id: string; name: string; initials: string };
export type CoworkMode = "chat" | "workflow" | "staff";

/** Resolve active chat query state when the current route points to workspace chat. */
export function resolveChatLocation(workspaceId: string, pathname: string, search: string): ChatLocation | null {
  return pathname === `/w/${workspaceId}/chat` ? readChatLocation(new URLSearchParams(search)) : null;
}

/** Determine the cowork navigation surface active for the current workspace route. */
export function coworkModeFor(pathname: string): CoworkMode {
  if (/^\/w\/[^/]+\/skybot\/schedules(?:\/|$)/.test(pathname)) return "chat";
  if (/^\/w\/[^/]+\/skybot(?:\/|$)/.test(pathname)) return "staff";
  if (/^\/w\/[^/]+\/(my-ai|my-memory)(?:\/|$)/.test(pathname)) return "staff";
  if (/^\/w\/[^/]+\/(tasks|flows|worknodes)(?:\/|$)/.test(pathname)) return "workflow";
  return "chat";
}

/** Map the current router pathname and query string to its primary rail destination id. */
export function resolvePrimaryTab(pathname: string, search: string): PrimaryTab {
  if (pathname.startsWith("/account/") || /^\/w\/[^/]+\/personal-environment(?:\/|$)/.test(pathname)) return "profile";
  if (/^\/w\/[^/]+\/overview(?:\/|$)/.test(pathname)) return "overview";
  if (/^\/w\/[^/]+\/inbox(?:\/|$)/.test(pathname)) return "inbox";
  if (pathname.includes("/workspace-settings") || /^\/w\/[^/]+\/openapi-keys(?:\/|$)/.test(pathname)) return "team";
  if (/^\/w\/[^/]+\/(development-environments|group-chats)(?:\/|$)/.test(pathname)) return "machines";
  if (/^\/w\/[^/]+\/agents\/(?:managed|managed-agents|sessions)(?:\/|$)/.test(pathname)) return "managedAgents";
  if (/^\/w\/[^/]+\/agents\/environments(?:\/|$)/.test(pathname)) return "environments";
  if (pathname.includes("/cowork") || pathname.includes("/agent-runs") || /^\/w\/[^/]+\/agents(?:\/|$)/.test(pathname)) return "automations";
  if (pathname.includes("/knowledge")) return "knowledge";
  if (/^\/w\/[^/]+\/skybot\/schedules(?:\/|$)/.test(pathname)) return "chat";
  if (/\/(my-memory|my-ai|skybot)(?:\/|$)/.test(pathname)) return "employees";
  if (pathname.includes("/marketplace")) return "marketplace";
  if (pathname.includes("/connectors")) return "connectors";
  if (/^\/w\/[^/]+\/observability(?:\/|$)/.test(pathname)) return "observability";
  if (pathname.includes("/flows") || pathname.includes("/worknodes")) return "workflow";
  if (pathname.includes("/tasks")) return "workflow";
  if (pathname.includes("/observability")) return "observability";
  if (pathname.includes("/runtimes")) return "platform";
  if (pathname.includes("/settings")) {
    if (pathname.includes("/settings/enterprise-im/") || pathname.endsWith("/settings/environments")) return "platform";
    const params = new URLSearchParams(search);
    if (params.get("organization")) return "team";
    return /section=(platform-|gateways|git|sandbox)/.test(search) ? "platform" : "team";
  }
  return "chat";
}

/** Check whether a secondary contextual navigation item matches the active route. */
export function contextDestinationActive(pathname: string, search: string, path: string) {
  const [route, query = ""] = path.split("?");
  if (route === "flows") return /^\/w\/[^/]+\/(?:flows|worknodes)(?:\/|$)/.test(pathname);
  if (route === "tasks") return /^\/w\/[^/]+\/tasks(?:\/|$)/.test(pathname);
  if (route === "knowledge" && (pathname.includes("/knowledge/quality") || pathname.includes("/knowledge/sync") || pathname.includes("/knowledge/search"))) return false;
  const routeActive = pathname.endsWith(`/${route}`) || pathname.includes(`/${route}/`);
  if (!routeActive) return false;
  const current = new URLSearchParams(search);
  const expected = new URLSearchParams(query);
  if (route === "knowledge") {
    const view = current.get("view");
    const normalized = view === "shared" ? "workspace" : view === "workspace" || view === "public" ? view : "all";
    return (expected.get("view") ?? "all") === normalized;
  }
  if (route === "connectors" || route === "group-chats") return true;
  if (route === "observability" && pathname.includes("/observability/session/")) {
    return expected.get("scope") === "runs";
  }
  if (route === "observability" && pathname.includes("/observability/")) {
    return expected.get("scope") === "runs";
  }
  if (route === "marketplace" && expected.has("type")) {
    const segment = pathname.split("/marketplace/")[1]?.split("/")[0];
    const type = ({ agents: "agent", mcps: "mcp", skills: "skill", flows: "flow", worknodes: "worknode" } as Record<string, string>)[segment ?? ""];
    if (type) return expected.get("type") === type;
    if (!["mcp", "skill", "flow", "worknode"].includes(current.get("type") ?? "")) return expected.get("type") === "mcp";
  }
  if (expected.get("section") === "platform-workspaces" && current.get("section")?.startsWith("platform-workspace-")) return true;
  if (expected.get("section") === "platform-connectors" && (current.get("section") === "platform-git" || current.get("section") === "git" && !current.get("organization"))) return true;
  if (!query) return !["section", "view", "type", "scope"].some((key) => current.has(key));
  if (expected.get("section") === "platform-ai-gateway" && ["platform-ai-gateway", "platform-llm", "platform-embedding", "embedding", "platform-knowledge-models", "knowledge-models", "platform-voice", "gateways"].includes(current.get("section") ?? "")) return !current.get("organization");
  if (
    expected.get("section") === "platform-sandbox" &&
    expected.get("runtimeTab") === "clusters" &&
    current.get("section") === "platform-sandbox" &&
    !current.has("runtimeTab")
  ) {
    return true;
  }
  return [...expected.entries()].every(([key, value]) => current.get(key) === value);
}

/** Preserve relevant query parameters (knowledge filter, target workspace, marketplace scope) when building secondary nav links. */
export function contextDestinationPath(activeTab: PrimaryTab, path: string, search: string) {
  if (activeTab === "knowledge" && path.split("?")[0] === "knowledge") {
    const [route, query = ""] = path.split("?");
    const current = readKnowledgeCatalog(new URLSearchParams(search));
    const target = new URLSearchParams(query);
    const location = { ...readKnowledgeCatalog(target), query: current.query, activity: current.activity };
    const next = knowledgeCatalogParams(target, location);
    return `${route}${next.size ? `?${next}` : ""}`;
  }
  if (activeTab === "platform" && path.startsWith("settings?section=platform-workspace-")) {
    const targetWorkspace = new URLSearchParams(search).get("targetWorkspace");
    if (!targetWorkspace) return path;
    const [route, query = ""] = path.split("?");
    const params = new URLSearchParams(query);
    params.set("targetWorkspace", targetWorkspace);
    return `${route}?${params.toString()}`;
  }
  if (activeTab !== "marketplace" || !path.startsWith("marketplace?")) return path;
  const current = new URLSearchParams(search);
  const scope = readResourceScope(current);
  if (!current.has("scope") || scope === null) return path;
  const [route, query = ""] = path.split("?");
  const params = new URLSearchParams(query);
  params.set("scope", scope);
  return `${route}?${params.toString()}`;
}

/** Compute two-letter initials for avatar fallbacks. */
export function initialsFor(displayName?: string) {
  const clean = (displayName || "DL").replace(/\s*\([^)]*\)\s*$/, "").trim() || "DL";
  return clean.split(/\s+/).map((part) => part[0]).join("").slice(0, 2).toUpperCase();
}

/** Normalize workspace membership options for the shell workspace switcher. */
export function identityWorkspaces(t: Translator, identity: AuthIdentity | undefined, currentWorkspaceId: string): WorkspaceOption[] {
  const memberships = identity?.workspaceMemberships?.filter((membership) => membership.workspaceId) ?? [];
  const values = memberships.length ? memberships : [{ workspaceId: currentWorkspaceId, workspaceName: "", workspacePublic: false }];
  const unique = new Map(values.map((membership) => [membership.workspaceId, membership]));
  return [...unique.values()].map((membership) => {
    const fallback = membership.workspaceId.split(/[-_]/).filter(Boolean).map((part) => `${part[0]?.toUpperCase() ?? ""}${part.slice(1)}`).join(" ") || membership.workspaceId;
    const name = formatWorkspaceName(t, membership.workspaceName, membership.workspacePublic) || fallback;
    return { id: membership.workspaceId, name, initials: name.split(/\s+/).map((part) => part[0]).join("").slice(0, 2).toUpperCase() };
  });
}

/** Determine default display role badge from governance capabilities. */
export function defaultDisplayRole(canGovernTeam: boolean, canManagePlatform: boolean): DisplayRole {
  return canGovernTeam ? "Admin" : canManagePlatform ? "Ops" : "Member";
}

/** Group chat conversation history items into Today / This week / Earlier sections. */
export function groupChatConversations(t: Translator, items: Awaited<ReturnType<typeof listChatConversations>>) {
  const now = new Date();
  const startToday = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const startWeek = startToday - 6 * 24 * 60 * 60 * 1000;
  const groups = [
    { label: t("catalog.paired.productShell.today"), items: [] as typeof items },
    { label: t("catalog.paired.productShell.thisWeek"), items: [] as typeof items },
    { label: t("catalog.paired.productShell.earlier"), items: [] as typeof items },
  ];
  for (const item of items) {
    const timestamp = Date.parse(item.updatedAt);
    groups[timestamp >= startToday ? 0 : timestamp >= startWeek ? 1 : 2].items.push(item);
  }
  return groups.filter((group) => group.items.length > 0);
}
