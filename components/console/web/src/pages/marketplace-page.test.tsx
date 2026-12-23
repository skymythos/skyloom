// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Link, MemoryRouter, Route, Routes, useLocation, useNavigationType } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Capability, MarketplaceAsset, SkillDraftView, SkillReleaseBundle } from "../lib/types";
import { createMarketplaceAssetDraft, createPlatformSkillDraft, deleteCapability, deleteSkillDraft, deleteSkillDraftFile, getCurrentIdentity, getMarketplaceAsset, getSkillDraft, getSkillReleaseBundle, listAccessibleKnowledgeBases, listAgentRuntimeCatalog, listCapabilities, listChatModels, listFlowDefinitions, listGitConnectors, listManagedRoleModels, listMarketplaceAssets, listSkillDrafts, listSkillSources, listWorkspaceKnowledgeBases, listWorkspaceResourceStates, restoreSkillDraft, saveSkillDraft, saveSkillDraftFile, saveSkillSource, saveWorkspaceResourceState, syncSkillSources, uploadSkillZip } from "../lib/http-api";
import { MarketplaceAgentDetailPage } from "./marketplace-agent-detail-page";
import { listBuiltinMCPPolicies, saveBuiltinMCPPolicy } from "../lib/builtin-mcp-policy-api";
import { MarketplaceCreationProvider, useMarketplaceCreation } from "../components/marketplace-creation-context";
import { MarketplacePage } from "./marketplace-page";
import { MarketplaceMCPDetailPage } from "./marketplace-mcp-detail-page";
import { MarketplaceSkillDetailPage } from "./marketplace-skill-detail-page";
import { ConsolePreferencesProvider, type ConsoleLanguage } from "../components/console-preferences";
import { officialMCPDescription } from "../lib/builtin-mcp-descriptions";
import { capabilityCardDescription } from "../lib/marketplace-catalog-helpers";
import type { Translator } from "../lib/i18n";

import { listWorkspaceMemberDirectory } from "../lib/workspace-access";

vi.mock("../lib/workspace-access", () => ({ listWorkspaceMemberDirectory: vi.fn().mockResolvedValue([]) }));
vi.mock("../lib/builtin-mcp-policy-api", () => ({ listBuiltinMCPPolicies: vi.fn(), saveBuiltinMCPPolicy: vi.fn() }));

vi.mock("../lib/mcp-assets-api", async importOriginal => ({ ...(await importOriginal<typeof import("../lib/mcp-assets-api")>()), createMCPAsset: vi.fn(), publishMCPAsset: vi.fn() }));

vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", () => ({
  getCurrentIdentity: vi.fn(),
  getMarketplaceAsset: vi.fn(),
  listCapabilities: vi.fn(),
  deleteCapability: vi.fn(),
  listGitConnectors: vi.fn(),
  listSkillSources: vi.fn(),
  saveSkillSource: vi.fn(),
  syncSkillSources: vi.fn(),
  createPlatformSkillDraft: vi.fn(),
  restoreSkillDraft: vi.fn(),
  listSkillDrafts: vi.fn(),
  deleteSkillDraft: vi.fn(),
  uploadSkillZip: vi.fn(),
  getSkillReleaseBundle: vi.fn(),
  getSkillDraft: vi.fn(),
  saveSkillDraft: vi.fn(),
  saveSkillDraftFile: vi.fn(),
  publishSkillDraft: vi.fn(),
  deleteSkillDraftFile: vi.fn(),
  listWorkspaceResourceStates: vi.fn(),
  saveWorkspaceResourceState: vi.fn(),
  listFlowDefinitions: vi.fn(),
  listMarketplaceAssets: vi.fn(),
  listWorkspaceKnowledgeBases: vi.fn(),
  listAccessibleKnowledgeBases: vi.fn(),
  listAgentRuntimeCatalog: vi.fn(),
  listChatModels: vi.fn(),
  listManagedRoleModels: vi.fn(),
  searchKnowledgeBases: vi.fn(),
  createManagedKnowledgeBase: vi.fn(),
  saveMarketplaceAssetDraft: vi.fn(),
  createMarketplaceAssetDraft: vi.fn(),
}));
vi.mock("../lib/environment-config-api", () => ({
  EnvironmentConfigClientError: class extends Error { status = 0; },
  getArtifactEnvironmentTemplate: vi.fn().mockResolvedValue({ artifactKind: "agent", artifactId: "agent-asset-1", artifactVersion: "1.4.0", content: {}, platformKeys: [], ownKeys: [], revision: 0, updatedAt: "2026-09-09T00:00:00Z" }),
  listLogicalEnvironments: vi.fn().mockResolvedValue([]),
  listArtifactEnvironmentValues: vi.fn().mockResolvedValue([]),
  saveArtifactEnvironmentValue: vi.fn(),
  previewArtifactEnvironment: vi.fn(),
}));

const skill: Capability = {
  id: "public:skill:skymythos-codegraph",
  scope: "public",
  workspaceId: "platform-engineering",
  kind: "skill",
  name: "skymythos-codegraph",
  displayName: "CodeGraph Navigator",
  owner: "Fusion",
  releases: [
    {
      version: "2.3.1",
      sha256: "a".repeat(64),
      manifestSha256: "b".repeat(64),
      size: 4096,
      publishedAt: "2026-08-11T02:30:00Z",
      manifest: { apiVersion: "fusion.io/v1alpha1", kind: "skill", name: "skymythos-codegraph", owner: "Fusion", version: "2.3.1", raw: "name: skymythos-codegraph\nversion: 2.3.1" },
    },
    {
      version: "2.2.0",
      sha256: "c".repeat(64),
      manifestSha256: "d".repeat(64),
      size: 2048,
      publishedAt: "2026-07-20T02:30:00Z",
      manifest: { apiVersion: "fusion.io/v1alpha1", kind: "skill", name: "skymythos-codegraph", owner: "Fusion", version: "2.2.0", raw: "name: skymythos-codegraph\nversion: 2.2.0" },
    },
  ],
  tags: { latest: "2.3.1", downloads: "1284", description: "定位实现、追踪调用链并评估代码变更影响。", categories: "Code,Architecture" },
  tagRevision: 2,
};

const mcp: Capability = {
  id: "workspace_private:platform-engineering:mcp:github",
  scope: "workspace_private",
  workspaceId: "platform-engineering",
  kind: "mcp",
  name: "github",
  displayName: "GitHub MCP",
  owner: "Platform Engineering",
  releases: [{
    version: "1.2.0",
    sha256: "e".repeat(64),
    manifestSha256: "e".repeat(64),
    size: 0,
    publishedAt: "2026-08-17T03:00:00Z",
    manifest: { apiVersion: "fusion.io/v1alpha1", kind: "mcp", name: "github", owner: "Platform Engineering", version: "1.2.0", raw: "apiVersion: fusion.io/v1alpha1\nkind: MCP\nmetadata:\n  name: github\nspec:\n  type: remote\n  url: https://mcp.example.com/mcp" },
  }],
  tags: { latest: "1.2.0" },
  tagRevision: 1,
};

afterEach(() => { cleanup(); vi.clearAllMocks(); });
beforeEach(() => {
  vi.mocked(listWorkspaceKnowledgeBases).mockResolvedValue([]);
  vi.mocked(listAccessibleKnowledgeBases).mockResolvedValue([]);
  vi.mocked(listSkillDrafts).mockResolvedValue([]);
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(listSkillSources).mockResolvedValue([]);
  vi.mocked(listGitConnectors).mockResolvedValue([]);
  vi.mocked(getCurrentIdentity).mockResolvedValue(admin);
  vi.mocked(listWorkspaceResourceStates).mockResolvedValue([]);
  vi.mocked(listFlowDefinitions).mockResolvedValue([]);
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(listAgentRuntimeCatalog).mockResolvedValue([]);
  vi.mocked(listChatModels).mockResolvedValue({ models: [] });
  vi.mocked(listManagedRoleModels).mockResolvedValue({ models: [] });
  vi.mocked(listWorkspaceMemberDirectory).mockResolvedValue([]);
});

const admin = { userId: "user-1", email: "owner@example.com", displayName: "Owner", isAdmin: true, isSystemAdmin: true, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_admin" as const }] };
const workspaceAdmin = { userId: "workspace-admin", email: "workspace-admin@example.com", displayName: "Workspace Admin", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_admin" as const }] };
const member = { userId: "member", email: "member@example.com", displayName: "Member", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_member" as const }] };
const platformDraft: SkillDraftView = { capabilityId: "workspace_private:skill:review", name: "review", displayName: "Review", scope: "workspace_private", workspaceId: "platform-engineering", revision: 1, files: [{ path: "SKILL.md", kind: "text", content: "# Review\n\nReview a change." }, { path: "references/checklist.md", kind: "text", content: "- tests" }] };
const publicDraftSummary = { capabilityId: "public::skill:review", name: "review", displayName: "Review", owner: "Platform", scope: "public" as const, workspaceId: "platform-engineering", revision: 1, updatedAt: "2026-08-17T07:00:00Z", source: { type: "zip" as const } };
const sampleAsset: MarketplaceAsset = { id: "asset-1", kind: "flow", name: "release-notes", displayName: "Release Notes", scope: "workspace", status: "active", authorUserId: "workspace-admin", maintainerUserIds: [], draft: { content: { steps: [] }, revision: 1, updatedBy: "workspace-admin", updatedAt: "2026-08-25T06:00:00Z" }, releases: [], tagRevision: 0, revision: 1, createdAt: "2026-08-25T06:00:00Z", updatedAt: "2026-08-25T06:00:00Z" };
const agentCard = { agentKind: "fusion_managed_role", schemaVersion: "v1", name: "security-reviewer", description: "审查代码变更并给出可追溯的安全建议。", version: "1.4.0", instructions: "Review the change.", roles: ["reviewer"], capabilityRefs: [] };

const agentAsset: MarketplaceAsset = { id: "agent-asset-1", kind: "agent", name: "security-reviewer", displayName: "Security Reviewer", scope: "public", status: "active", authorUserId: "publisher-1", maintainerUserIds: ["publisher-1"], releases: [{ id: "release-1", assetId: "agent-asset-1", version: "1.4.0", scope: "public", content: agentCard, digest: "sha256:" + "f".repeat(64), notes: "stable", publishedBy: "Fusion", publishedAt: "2026-09-01T08:00:00Z" }], latestVersion: "1.4.0", tagRevision: 1, revision: 2, createdAt: "2026-08-25T06:00:00Z", updatedAt: "2026-09-01T08:00:00Z" };

it.each(["", "&scope=workspace", "&scope=public"])("旧 Agent Hub 目录链接%s跳转员工市场并保留有效范围", async scope => {
  renderMarketplace(`/w/platform-engineering/marketplace?type=agent${scope}`);
  expect(await screen.findByTestId("employee-market-route")).toBeTruthy();
  expect(screen.getByTestId("market-location").textContent).toBe(`?section=market${scope || "&scope=workspace"}`);
  expect(listMarketplaceAssets).not.toHaveBeenCalled();
  expect(screen.queryByRole("button", { name: "新建 Agent" })).toBeNull();
});

it.each(["", "&scope=public", "&scope=workspace"])("旧 Environment 目录链接%s替换为同工作区 Automation 环境路由", async scope => {
  renderMarketplace(`/w/platform-engineering/marketplace?type=environment${scope}`);
  expect(await screen.findByTestId("automation-environments-route")).toBeTruthy();
  const location = screen.getByTestId("market-location");
  expect(location.getAttribute("data-pathname")).toBe("/w/platform-engineering/agents/environments");
  expect(location.getAttribute("data-navigation-type")).toBe("REPLACE");
  expect(location.textContent).toBe("");
  expect(screen.queryByRole("heading", { name: "能力市场" })).toBeNull();
  expect(listCapabilities).not.toHaveBeenCalled();
  expect(listMarketplaceAssets).not.toHaveBeenCalled();
});

it.each([
  ["mcp", "scope=self"],
  ["skill", "scope="],
  ["flow", "scope=unknown"],
  ["worknode", "scope=workspace&scope=public"],
  ["agent", "scope=workspace&scope=workspace"],
  ["environment", "scope=self"],
])("Marketplace %s 拒绝显式无效范围 %s 并保留原链接", async (type, query) => {
  const search = `?type=${type}&${query}`;
  renderMarketplace(`/w/platform-engineering/marketplace${search}`);
  expect((await screen.findByRole("alert")).textContent).toContain("能力市场范围无效");
  const location = screen.getByTestId("market-location");
  expect(location.getAttribute("data-pathname")).toBe("/w/platform-engineering/marketplace");
  expect(location.textContent).toBe(search);
  expect(screen.getByRole("link", { name: "打开目录" }).getAttribute("href")).toBe("/w/platform-engineering/marketplace");
  expect(getCurrentIdentity).not.toHaveBeenCalled();
  expect(listCapabilities).not.toHaveBeenCalled();
  expect(listMarketplaceAssets).not.toHaveBeenCalled();
  expect(listSkillDrafts).not.toHaveBeenCalled();
});

describe("Marketplace 共享目录", () => {
  it("falls back to MCP for an unknown category without exposing an environment catalog", async () => {
    renderMarketplace("/w/platform-engineering/marketplace?type=unknown");
    expect(await screen.findByRole("heading", { name: "能力市场" })).toBeTruthy();
    expect(screen.getByText("MCP 工具")).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "环境" })).toBeNull();
    expect(screen.queryByTestId("automation-environments-route")).toBeNull();
    expect(listMarketplaceAssets).toHaveBeenCalledWith(expect.objectContaining({ kind: "mcp" }));
  });

  it("MCP 目录管理员入口贯通真实开放管理与保存", async () => {
    const item = { assetId: "builtin", name: "skymythos-knowledge", displayName: "skymythos-knowledge", description: "知识查询", enabled: false, allowedTools: null, tools: ["search"], revision: 0 };
    vi.mocked(listBuiltinMCPPolicies).mockResolvedValue([item]);
    vi.mocked(saveBuiltinMCPPolicy).mockResolvedValue({ ...item, enabled: true, revision: 1 });
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=mcp&scope=public");
    await user.click(await screen.findByRole("button", { name: "官方远端 MCP 访问管理" }));
    const dialog = await screen.findByRole("dialog", { name: "官方远端 MCP 访问管理" });
    await user.click(await within(dialog).findByRole("button", { name: "配置 skymythos-knowledge" }));
    expect(within(dialog).getAllByRole("button", { name: "保存" })).toHaveLength(1);
    await user.click(within(dialog).getByRole("switch"));
    await user.click(within(dialog).getByRole("button", { name: "保存" }));
    expect(await within(dialog).findByText("已开放")).toBeTruthy();
    expect(saveBuiltinMCPPolicy).toHaveBeenCalledWith({ assetId: "builtin", enabled: true, allowedTools: null, expectedRevision: 0 });
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "官方远端 MCP 访问管理" }));
  });

  it("Flow Template 目录读取当前 Marketplace Flow 资产", async () => {
    renderMarketplace("/w/platform-engineering/marketplace?type=flow");
    expect(await screen.findByRole("heading", { name: "Task Flow" })).toBeTruthy();
    expect(screen.queryByRole("tab", { name: "Task Node" })).toBeNull();
    await waitFor(() => expect(listMarketplaceAssets).toHaveBeenCalledWith(expect.objectContaining({ kind: "flow" })));
  });

  it("MCP Registry 详情显示接入信息，不展示版本历史", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([mcp]);
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=mcp&scope=workspace");

    await user.click(await screen.findByRole("link", { name: "查看 GitHub MCP" }));
    expect(await screen.findByRole("heading", { name: "GitHub MCP" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "接入说明" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "关联员工" })).toBeTruthy();
    expect(screen.getByText("https://mcp.example.com/mcp")).toBeTruthy();
    expect(screen.queryByRole("tab", { name: "版本历史" })).toBeNull();
  });

  it.each(["public", "workspace"] as const)("Registry MCP 从 %s 详情返回对应目录，不切换资源范围", async scope => {
    vi.mocked(listCapabilities).mockResolvedValue([{ ...mcp, scope: scope === "public" ? "public" : "workspace_private" }]);
    const user = userEvent.setup();
    renderMarketplace(`/w/platform-engineering/marketplace?type=mcp&scope=${scope}`);
    await user.click(await screen.findByRole("link", { name: "查看 GitHub MCP" }));
    expect(await screen.findByRole("heading", { name: "GitHub MCP" })).toBeTruthy();
    await user.click(screen.getByRole("link", { name: "返回 MCP" }));
    expect(await screen.findByRole("link", { name: "查看 GitHub MCP" })).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "能力市场范围" }).textContent).toContain(scope === "public" ? "公开" : "工作区");
  });

  it("Registry MCP 旧 version 链接展示当前定义，连接入口不携带版本", async () => {
    const currentDefinition = "apiVersion: fusion.io/v1alpha1\nkind: MCP\nmetadata:\n  name: github\nspec:\n  type: remote\n  url: https://current.example.com/mcp";
    const oldDefinition = "spec:\n  type: remote\n  url: https://legacy.example.com/mcp";
    vi.mocked(listCapabilities).mockResolvedValue([{
      ...mcp,
      draft: { displayName: mcp.displayName, revision: 3, updatedAt: "2026-11-05T00:00:00Z", manifest: { ...mcp.releases[0].manifest, version: "", raw: currentDefinition } },
      releases: [...mcp.releases, { ...mcp.releases[0], version: "old", manifest: { ...mcp.releases[0].manifest, version: "old", raw: oldDefinition } }],
    }]);
    renderMarketplace(`/w/platform-engineering/marketplace/mcps/${encodeURIComponent(mcp.id)}?version=old`);

    expect(await screen.findByRole("heading", { name: "GitHub MCP" })).toBeTruthy();
    expect(screen.getByText("https://current.example.com/mcp")).toBeTruthy();
    expect(screen.queryByText("https://legacy.example.com/mcp")).toBeNull();
    expect(screen.queryByText("https://mcp.example.com/mcp")).toBeNull();
    expect(screen.getByRole("tabpanel").querySelector("pre")?.textContent).toBe(currentDefinition);
    const connection = screen.getByRole("link", { name: /连接/ });
    expect(connection.getAttribute("href")).toBe(`/w/platform-engineering/connectors/mcp/${encodeURIComponent(mcp.id)}`);
    expect(screen.queryByRole("tab", { name: "版本历史" })).toBeNull();
  });

  it("工作区管理员创建 MCP 进入独立接入页", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue(workspaceAdmin);
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=mcp&scope=workspace");
    await user.click(await screen.findByRole("button", { name: "新建 MCP" }));
    expect(await screen.findByTestId("mcp-create-route")).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: "新建 MCP" })).toBeNull();
  });

  it("公开 MCP 目录展示官方远端预设与作者「系统」，不显示 1970/1/1 日期，并支持按作者筛选", async () => {
    const makeBuiltin = (name: string): MarketplaceAsset => ({
      id: `builtin-${name}`, kind: "mcp", name, displayName: name, scope: "public", status: "active",
      builtin: true, authorUserId: "", maintainerUserIds: [], latestVersion: "1.0.0", revision: 1, tagRevision: 0,
      createdAt: "1970-01-01T00:00:00Z", updatedAt: "1970-01-01T00:00:00Z",
      releases: [{ id: `rel-${name}`, assetId: `builtin-${name}`, version: "1.0.0", scope: "public", digest: "a".repeat(64), notes: "", publishedBy: "", publishedAt: "1970-01-01T00:00:00Z", content: { description: `${name} description`, mcpServers: { [name]: { type: "remote_mcp", url: `https://${name}.example.com/mcp`, auth: { type: "none" } } } } }],
    });
    const communityAsset: MarketplaceAsset = {
      id: "community-mcp", kind: "mcp", name: "custom-weather", displayName: "custom-weather", scope: "public", status: "active",
      builtin: false, authorUserId: "publisher-1", authorDisplayName: "Alice", maintainerUserIds: [], latestVersion: "1.0.0", revision: 1, tagRevision: 0,
      createdAt: "2026-09-01T00:00:00Z", updatedAt: "2026-09-01T00:00:00Z",
      releases: [{ id: "rel-custom", assetId: "community-mcp", version: "1.0.0", scope: "public", digest: "b".repeat(64), notes: "", publishedBy: "publisher-1", publishedAt: "2026-09-01T00:00:00Z", content: { description: "Weather service", mcpServers: { "custom-weather": { type: "remote_mcp", url: "https://weather.example.com/mcp", auth: { type: "none" } } } } }],
    };
    vi.mocked(listMarketplaceAssets).mockImplementation(async query => query.scope === "public"
      ? [makeBuiltin("context7"), makeBuiltin("github"), makeBuiltin("linear"), communityAsset]
      : []);

    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=mcp&scope=public");
    const grid = await screen.findByRole("heading", { name: "context7" });
    expect(grid.closest('[data-slot="marketplace-capability-card"]')).toBeTruthy();
    for (const name of ["context7", "github", "linear", "custom-weather"]) {
      expect(screen.getByRole("link", { name })).toBeTruthy();
    }
    expect(screen.getAllByText("系统")).toHaveLength(3);
    expect(screen.queryByText(/1970/)).toBeNull();
    expect(screen.queryByText(/Fusion 官方内置|Fusion built-in|Fusion 任务|Fusion 知识文档|Fusion 项目|fusion-projects|fusion-knowledge|fusion-tasks/)).toBeNull();

    await user.click(screen.getByRole("combobox", { name: "作者" }));
    await user.click(screen.getByRole("option", { name: "系统" }));
    expect(screen.getByRole("link", { name: "context7" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "github" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "linear" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "custom-weather" })).toBeNull();
  });
});

describe("Marketplace 正式目录与 Skill 详情", () => {
  it("支持卡片视图与紧凑列表视图展示授权 Skill，并提供范围下拉与单一新建入口", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([skill]);
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=public");

    expect(await screen.findByRole("article", { name: "CodeGraph Navigator" })).toBeTruthy();
    expect(screen.getByText("1 个资源")).toBeTruthy();
    expect(screen.getByRole("button", { name: "新建 Skill" })).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "能力市场范围" }).textContent).toContain("公开");

    await user.click(screen.getByRole("radio", { name: "列表" }));
    const table = await screen.findByRole("table", { name: "能力目录" });
    expect(within(table).getByRole("columnheader", { name: "资源名称" })).toBeTruthy();
    expect(within(table).getByRole("columnheader", { name: "用途说明" })).toBeTruthy();
    expect(within(table).queryByRole("columnheader", { name: "版本" })).toBeNull();
    expect(within(table).getByRole("link", { name: "查看 CodeGraph Navigator" })).toBeTruthy();
    expect(within(table).queryByText("v2.3.1")).toBeNull();
  });

  it("Public Skill 可直接使用，不产生安装状态或虚构下载数", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([{ ...skill, tags: { latest: "2.3.1" } }]);
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=public");

    expect(await screen.findByRole("link", { name: "查看 CodeGraph Navigator" })).toBeTruthy();
    expect(saveWorkspaceResourceState).not.toHaveBeenCalled();
    expect(listWorkspaceResourceStates).not.toHaveBeenCalled();
    expect(screen.queryByText(/次下载/)).toBeNull();
  });

  it.each(["mcp", "skill"] as const)("%s 缺省默认全部范围并合并工作区与公开资源，支持范围下拉过滤", async kind => {
    const user = userEvent.setup();
    vi.mocked(getCurrentIdentity).mockResolvedValue(member);
    vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) => [{
      ...sampleAsset,
      id: `asset-${scope}`,
      kind,
      scope,
      displayName: scope === "workspace" ? "Workspace resource" : "Public resource",
    }]);
    renderMarketplace(`/w/platform-engineering/marketplace?type=${kind}&q=resource&sort=name&page=2&pageSize=20`);

    expect(await screen.findByRole("link", { name: "Workspace resource" })).toBeTruthy();
    expect(await screen.findByRole("link", { name: "Public resource" })).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "能力市场范围" }).textContent).toContain("全部范围");
    expect(screen.queryByRole("link", { name: "导入本机配置" })).toBeNull();

    await user.click(screen.getByRole("combobox", { name: "能力市场范围" }));
    await user.click(screen.getByRole("option", { name: "公开" }));
    expect(await screen.findByRole("link", { name: "Public resource" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Workspace resource" })).toBeNull();
    expect(listMarketplaceAssets).toHaveBeenCalledWith({ kind, scope: "workspace", workspaceId: "platform-engineering" });
    expect(listMarketplaceAssets).toHaveBeenCalledWith({ kind, scope: "public" });
  });

  it("Skill 当前内容与历史 Registry 记录合并成同一卡片与表格行，且不展示草稿状态", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([{ ...skill, id: publicDraftSummary.capabilityId, name: "review", displayName: "Review" }]);
    vi.mocked(listSkillDrafts).mockResolvedValue([
      publicDraftSummary,
      { ...publicDraftSummary, capabilityId: "public:skill:legacy-saved", name: "legacy-saved", displayName: "Legacy Saved" },
    ]);
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=public");

    expect(await screen.findAllByRole("article")).toHaveLength(2);
    expect(within(screen.getByRole("article", { name: "Review" })).queryByText(/^(草稿|Draft)$/)).toBeNull();
    expect(within(screen.getByRole("article", { name: "Legacy Saved" })).queryByText(/^(草稿|Draft)$/)).toBeNull();
    await user.click(screen.getByRole("radio", { name: "列表" }));
    const table = await screen.findByRole("table", { name: "能力目录" });
    expect(within(table).getAllByRole("row")).toHaveLength(3);
    expect(within(table).getByRole("link", { name: "查看 Review" })).toBeTruthy();
    expect(within(table).getByRole("button", { name: "编辑 Review" })).toBeTruthy();
  });

  it("来源工作区的普通成员可创建编辑但不能删除他人公开 Skill", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue(member);
    vi.mocked(listCapabilities).mockResolvedValue([{ ...skill, ownerUserId: "someone-else" }]);
    vi.mocked(listSkillDrafts).mockResolvedValue([{ ...publicDraftSummary, ownerUserId: "someone-else" }]);
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=public");

    expect(await screen.findByRole("link", { name: "查看 CodeGraph Navigator" })).toBeTruthy();
    expect(await screen.findByRole("button", { name: "新建 Skill" })).toBeTruthy();
    expect(await screen.findByRole("button", { name: "编辑 CodeGraph Navigator" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "CodeGraph Navigator 更多操作" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Review 更多操作" })).toBeNull();
    expect(deleteCapability).not.toHaveBeenCalled();
  });

  it("普通作者可编辑公开 Skill，历史目录记录从当前摘要继承来源与作者", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue(member);
    vi.mocked(listCapabilities).mockResolvedValue([{ ...skill, workspaceId: undefined, ownerUserId: undefined }]);
    vi.mocked(listSkillDrafts).mockResolvedValue([{ ...publicDraftSummary, capabilityId: skill.id, ownerUserId: "member" }]);
    vi.mocked(getSkillDraft).mockResolvedValue({ ...platformDraft, capabilityId: skill.id, scope: "public", ownerUserId: "member" });
    vi.mocked(getSkillReleaseBundle).mockResolvedValue(releaseBundle("2.3.1", "a".repeat(64), []));
    const user = userEvent.setup();
    renderMarketplace("/w/viewer-workspace/marketplace?type=skill&scope=public");

    const edit = await screen.findByRole("button", { name: "编辑 CodeGraph Navigator" });
    expect(screen.queryByRole("button", { name: "新建 Skill" })).toBeNull();
    await user.click(edit);
    const editor = await screen.findByLabelText("Skill 文件工作区");
    expect(within(editor).getAllByRole("button", { name: "保存" })).toHaveLength(1);
    expect(getSkillDraft).toHaveBeenCalledWith({ workspaceId: "platform-engineering", capabilityId: skill.id });
    expect(restoreSkillDraft).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "新建 Skill" })).toBeNull();
  });

  it("当前工作区可新建 Skill，外部来源资源在目录与详情仍只读", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue({ ...member, workspaceMemberships: [{ workspaceId: "viewer-workspace", role: "workspace_member" }] });
    vi.mocked(listCapabilities).mockResolvedValue([{ ...skill, ownerUserId: "member" }]);
    vi.mocked(listSkillDrafts).mockResolvedValue([{ ...publicDraftSummary, capabilityId: skill.id, ownerUserId: "member" }]);
    vi.mocked(getSkillDraft).mockResolvedValue({ ...platformDraft, capabilityId: skill.id, scope: "public", ownerUserId: "member" });
    vi.mocked(getSkillReleaseBundle).mockResolvedValue(releaseBundle("2.3.1", "a".repeat(64), []));
    const user = userEvent.setup();
    renderMarketplace("/w/viewer-workspace/marketplace?type=skill&scope=public");

    const details = await screen.findByRole("link", { name: "查看 CodeGraph Navigator" });
    expect(screen.queryByRole("button", { name: "编辑 CodeGraph Navigator" })).toBeNull();
    expect(screen.queryByRole("button", { name: "CodeGraph Navigator 更多操作" })).toBeNull();
    expect(await screen.findByRole("button", { name: "新建 Skill" })).toBeTruthy();
    await user.click(details);
    expect(await screen.findByRole("heading", { name: "CodeGraph Navigator" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /编辑|保存/ })).toBeNull();
    expect(screen.queryByLabelText("Skill 文件工作区")).toBeNull();
    expect(restoreSkillDraft).not.toHaveBeenCalled();
  });

  it("公开 Skill 作者离开来源工作区后直接访问编辑链接仍只读", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue({ ...member, workspaceMemberships: [{ workspaceId: "viewer-workspace", role: "workspace_member" }] });
    vi.mocked(listCapabilities).mockResolvedValue([{ ...skill, ownerUserId: "member" }]);
    vi.mocked(listSkillDrafts).mockResolvedValue([{ ...publicDraftSummary, capabilityId: skill.id, ownerUserId: "member" }]);
    vi.mocked(getSkillDraft).mockResolvedValue({ ...platformDraft, capabilityId: skill.id, scope: "public", ownerUserId: "member" });
    vi.mocked(getSkillReleaseBundle).mockResolvedValue(releaseBundle("2.3.1", "a".repeat(64), []));
    renderMarketplace(`/w/viewer-workspace/marketplace/skills/${skill.id}?edit=1`);

    expect(await screen.findByRole("heading", { name: "CodeGraph Navigator" })).toBeTruthy();
    expect(await screen.findByRole("navigation", { name: "Skill 文件目录" })).toBeTruthy();
    expect(screen.queryByLabelText("Skill 文件工作区")).toBeNull();
    expect(screen.queryByRole("button", { name: /编辑|保存|发布/ })).toBeNull();
    expect(restoreSkillDraft).not.toHaveBeenCalled();
  });

  it("工作区管理员创建 Skill 时只可选择工作区或公开可见性", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue(workspaceAdmin);
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=workspace");

    await user.click(await screen.findByRole("button", { name: "新建 Skill" }));
    expect(screen.getByRole("tablist", { name: "创建方式" })).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "表单自己创建" }));
    const scope = await screen.findByRole("combobox", { name: "能力市场范围" });
    expect(scope.textContent).toContain("工作区");
    await user.click(scope);
    expect(screen.getAllByRole("option").map(option => option.textContent)).toEqual(["工作区", "公开"]);
  });

  it.each(["skill", "mcp"])("普通成员在 %s 工作区与公开目录均可创建", async type => {
    vi.mocked(getCurrentIdentity).mockResolvedValue(member);
    const user = userEvent.setup();
    renderMarketplace(`/w/platform-engineering/marketplace?type=${type}&scope=workspace`);

    const scopeBox = await screen.findByRole("combobox", { name: "能力市场范围" });
    expect(scopeBox.textContent).toContain("工作区");
    await waitFor(() => expect(getCurrentIdentity).toHaveBeenCalled());
    expect(await screen.findByRole("button", { name: /^新建/ })).toBeTruthy();
    await user.click(scopeBox);
    await user.click(screen.getByRole("option", { name: "公开" }));
    expect(screen.getByRole("combobox", { name: "能力市场范围" }).textContent).toContain("公开");
    expect(screen.getByRole("button", { name: /^新建/ })).toBeTruthy();
  });

  it("打开 Skill 详情后直接展示文件与指令并关联员工，移除静态使用指南和版本历史", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([skill]);
    vi.mocked(getSkillReleaseBundle).mockResolvedValue(releaseBundle("2.3.1", "a".repeat(64), [
      { path: "SKILL.md", size: 31, kind: "file", mode: 0o644, text: true, content: "# CodeGraph Navigator\n\nTrace code." },
    ]));
    renderMarketplace(`/w/platform-engineering/marketplace/skills/${skill.id}`);

    expect(await screen.findByRole("heading", { name: "CodeGraph Navigator" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "文件与指令" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("tab", { name: "关联员工" })).toBeTruthy();
    expect(screen.queryByRole("tab", { name: "使用指南" })).toBeNull();
    expect(await screen.findByRole("navigation", { name: "Skill 文件目录" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "预览" })).toBeTruthy();
    expect(screen.queryByRole("tab", { name: "版本历史" })).toBeNull();
    expect(getSkillReleaseBundle).toHaveBeenCalledWith({ workspaceId: "platform-engineering", capabilityId: skill.id, version: "2.3.1" });
  });

  it("文件树可折叠，Markdown 可切源码，脚本和二进制文件分别展示", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([skill]);
    vi.mocked(getSkillReleaseBundle).mockResolvedValue(releaseBundle("2.3.1", "a".repeat(64), [
      { path: "SKILL.md", size: 30, kind: "file", mode: 0o644, text: true, content: "# CodeGraph Navigator" },
      { path: "scripts/verify.sh", size: 22, kind: "file", mode: 0o755, text: true, content: "#!/bin/sh\necho ok" },
      { path: "assets/graph.bin", size: 2048, kind: "file", mode: 0o644, text: false },
    ]));
    const user = userEvent.setup();
    renderMarketplace(`/w/platform-engineering/marketplace/skills/${skill.id}`);

    const tree = await screen.findByRole("navigation", { name: "Skill 文件目录" });
    expect(within(tree).getByRole("button", { name: "scripts" })).toBeTruthy();
    await user.click(within(tree).getByRole("button", { name: "scripts" }));
    expect(within(tree).queryByRole("button", { name: "verify.sh" })).toBeNull();
    await user.click(within(tree).getByRole("button", { name: "scripts" }));
    await user.click(within(tree).getByRole("button", { name: "verify.sh" }));
    expect(await screen.findByText("shell · UTF-8")).toBeTruthy();
    await user.click(within(tree).getByRole("button", { name: "graph.bin" }));
    expect(screen.getByText("二进制文件 · 2,048 B")).toBeTruthy();
    await user.click(within(tree).getByRole("button", { name: "SKILL.md" }));
    await user.click(screen.getByRole("tab", { name: "源码" }));
    expect(await screen.findByText("markdown · UTF-8")).toBeTruthy();
  });

  it("来源工作区管理员可在公开 Skill 详情打开编辑且只显示一个保存动作", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([skill]);
    vi.mocked(getCurrentIdentity).mockResolvedValue(workspaceAdmin);
    vi.mocked(restoreSkillDraft).mockResolvedValue({ ...platformDraft, capabilityId: skill.id, name: skill.name, displayName: skill.displayName, scope: "public" });
    const user = userEvent.setup();
    renderMarketplace(`/w/platform-engineering/marketplace/skills/${skill.id}`);

    await user.click(await screen.findByRole("button", { name: "编辑" }));
    expect(restoreSkillDraft).toHaveBeenCalledWith({ workspaceId: "platform-engineering", scope: "public", name: skill.name });
    expect(await screen.findByLabelText("Skill 文件工作区")).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "保存" })).toHaveLength(1);
    expect(screen.queryByRole("button", { name: /检查内容/ })).toBeNull();
  });

  it("无来源工作区权限时直接访问公开 Skill 编辑链接仍只读", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue({ ...member, workspaceMemberships: [{ workspaceId: "viewer-workspace", role: "workspace_member" }] });
    vi.mocked(listCapabilities).mockResolvedValue([skill]);
    vi.mocked(listSkillDrafts).mockResolvedValue([{ ...publicDraftSummary, capabilityId: skill.id, displayName: skill.displayName }]);
    vi.mocked(getSkillDraft).mockResolvedValue({ ...platformDraft, capabilityId: skill.id, scope: "public" });
    renderMarketplace(`/w/platform-engineering/marketplace/skills/${skill.id}?edit=1`);

    expect(await screen.findByRole("heading", { name: "CodeGraph Navigator" })).toBeTruthy();
    expect(await screen.findByRole("navigation", { name: "Skill 文件目录" })).toBeTruthy();
    expect(screen.queryByLabelText("Skill 文件工作区")).toBeNull();
    expect(screen.queryByRole("button", { name: /编辑|保存|发布/ })).toBeNull();
    expect(restoreSkillDraft).not.toHaveBeenCalled();
  });

  it("不存在或无权访问的 Skill 给出可返回的状态", async () => {
    renderMarketplace("/w/platform-engineering/marketplace/skills/missing-skill");
    expect((await screen.findByRole("alert")).textContent).toContain("无法读取 Skill，可能不存在或你没有访问权限。");
    expect(screen.getByRole("link", { name: "返回 Skill" })).toBeTruthy();
  });
});

describe("Marketplace Skill 创建与生命周期", () => {
  async function selectSkillAction(user: ReturnType<typeof userEvent.setup>, name: string, action: string) {
    await user.click(await screen.findByRole("button", { name: `${name} 更多操作` }));
    await user.click(await screen.findByRole("menuitem", { name: action }));
  }

  it("新建直接进入居中 Stage 1 胶囊创建，Git 与 ZIP 收敛至导入同步菜单", async () => {
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=public");
    await user.click(await screen.findByRole("button", { name: "导入 / 同步" }));
    expect(screen.getByRole("menuitem", { name: "Git 同步" })).toBeTruthy();
    expect(screen.getByRole("menuitem", { name: "ZIP 导入" })).toBeTruthy();
    await user.keyboard("{Escape}");

    await user.click(await screen.findByRole("button", { name: "新建 Skill" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByRole("tablist", { name: "创建方式" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "Assistant 对话创建" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("tab", { name: "表单自己创建" })).toBeTruthy();
    expect(JSON.parse(screen.getByTestId("creation-task").textContent!)).toEqual(expect.objectContaining({ kind: "skill", scope: "public", workspaceId: "platform-engineering", source: "" }));
    expect(createPlatformSkillDraft).not.toHaveBeenCalled();
    expect(saveSkillDraftFile).not.toHaveBeenCalled();
  });

  it("Skill 用当前 revision CAS 删除", async () => {
    let drafts = [publicDraftSummary];
    vi.mocked(listSkillDrafts).mockImplementation(async () => drafts);
    vi.mocked(deleteSkillDraft).mockImplementation(async () => { drafts = []; return { deleted: true }; });
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=public");

    await selectSkillAction(user, "Review", "删除");
    expect(screen.getByRole("dialog", { name: "删除 Review" }).textContent).toContain("从能力市场移除");
    await user.click(screen.getByRole("button", { name: "确认删除" }));
    await waitFor(() => expect(deleteSkillDraft).toHaveBeenCalledWith({ workspaceId: "platform-engineering", capabilityId: publicDraftSummary.capabilityId, expectedRevision: 1 }));
    expect(deleteCapability).not.toHaveBeenCalled();
  });

  it("删除 revision 冲突后保留确认弹窗并可重试", async () => {
    vi.mocked(listSkillDrafts).mockResolvedValue([publicDraftSummary]);
    vi.mocked(deleteSkillDraft).mockRejectedValueOnce(new Error("revision conflict")).mockResolvedValueOnce({ deleted: true });
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=public");

    await selectSkillAction(user, "Review", "删除");
    const dialog = screen.getByRole("dialog", { name: "删除 Review" });
    await user.click(within(dialog).getByRole("button", { name: "确认删除" }));
    expect(await within(dialog).findByRole("alert")).toBeTruthy();
    expect(screen.getByRole("link", { name: "查看 Review", hidden: true })).toBeTruthy();
    await user.click(within(dialog).getByRole("button", { name: "确认删除" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "删除 Review" })).toBeNull());
    expect(deleteSkillDraft).toHaveBeenCalledTimes(2);
    expect(deleteSkillDraft).toHaveBeenLastCalledWith({ workspaceId: "platform-engineering", capabilityId: publicDraftSummary.capabilityId, expectedRevision: 1 });
  });

  it("含旧版本记录的 Skill 仍统一用当前内容 revision 删除", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([{ ...skill, id: publicDraftSummary.capabilityId, name: "review", displayName: "Review" }]);
    vi.mocked(listSkillDrafts).mockResolvedValue([{ ...publicDraftSummary, revision: 3 }]);
    vi.mocked(deleteSkillDraft).mockResolvedValue({ deleted: true });
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=public");

    await selectSkillAction(user, "Review", "删除");
    expect(screen.getByRole("dialog", { name: "删除 Review" }).textContent).toContain("从能力市场移除");
    expect(screen.queryByRole("menuitem", { name: "下架" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "确认删除" }));
    await waitFor(() => expect(deleteSkillDraft).toHaveBeenCalledWith({ workspaceId: "platform-engineering", capabilityId: publicDraftSummary.capabilityId, expectedRevision: 3 }));
    expect(deleteCapability).not.toHaveBeenCalled();
  });

  it("已有自定义 Skill 文件增删仅在点击唯一保存按钮时提交", async () => {
    const addedFile = { path: "scripts/check.sh", kind: "text" as const, content: "" };
    const created = { ...platformDraft, revision: 2 };
    const added = { ...created, revision: 3, files: [...created.files, addedFile] };
    const saved = { ...added, revision: 4 };
    const removed = { ...created, revision: 5 };
    vi.mocked(getCurrentIdentity).mockResolvedValue(workspaceAdmin);
    vi.mocked(createPlatformSkillDraft).mockResolvedValue(platformDraft);
    vi.mocked(listSkillDrafts).mockResolvedValue([{ ...publicDraftSummary, capabilityId: platformDraft.capabilityId, scope: "workspace_private", revision: 2 }]);
    vi.mocked(getSkillDraft).mockResolvedValue(created);
    vi.mocked(saveSkillDraftFile).mockResolvedValueOnce(added);
    vi.mocked(saveSkillDraft).mockResolvedValueOnce(saved).mockResolvedValueOnce({ ...removed, revision: 6 });
    vi.mocked(deleteSkillDraftFile).mockResolvedValue(removed);
    const user = userEvent.setup();
    renderMarketplace(`/w/platform-engineering/marketplace/skills/${platformDraft.capabilityId}?edit=1`);

    const editor = await screen.findByLabelText("Skill 文件工作区");
    expect(within(editor).getAllByRole("button", { name: "保存" })).toHaveLength(1);
    await user.click(within(editor).getByRole("button", { name: "新建文件或文件夹" }));
    await user.type(within(editor).getByLabelText("新文件路径"), "scripts/check.sh");
    await user.click(within(editor).getByRole("button", { name: "添加" }));
    expect(saveSkillDraftFile).not.toHaveBeenCalled();
    expect(saveSkillDraft).not.toHaveBeenCalled();
    await user.click(within(editor).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(saveSkillDraftFile).toHaveBeenCalledWith(expect.objectContaining({ path: "scripts/check.sh", expectedRevision: 2 })));
    await waitFor(() => expect(saveSkillDraft).toHaveBeenCalledWith({ workspaceId: "platform-engineering", capabilityId: platformDraft.capabilityId, expectedRevision: 3, scope: "workspace_private" }));
    await waitFor(() => expect((within(editor).getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true));
    await user.click(within(editor).getByRole("button", { name: "删除 scripts/check.sh" }));
    expect(deleteSkillDraftFile).not.toHaveBeenCalled();
    await user.click(within(editor).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(deleteSkillDraftFile).toHaveBeenCalledWith({ workspaceId: "platform-engineering", capabilityId: platformDraft.capabilityId, path: "scripts/check.sh", expectedRevision: 4 }));
    await waitFor(() => expect(saveSkillDraft).toHaveBeenCalledWith({ workspaceId: "platform-engineering", capabilityId: platformDraft.capabilityId, expectedRevision: 5, scope: "workspace_private" }));
  });

  it("ZIP 多文件按顺序逐包导入，单包失败不阻断且保留汇总", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue(workspaceAdmin);
    vi.mocked(uploadSkillZip).mockResolvedValueOnce(platformDraft).mockRejectedValueOnce(Object.assign(new Error("private diagnostic"), { code: "skill.import_invalid_bundle" })).mockResolvedValueOnce({ ...platformDraft, capabilityId: "workspace_private:skill:delivery", name: "delivery", displayName: "Delivery" });
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=workspace");

    await user.click(await screen.findByRole("button", { name: "导入 / 同步" }));
    await user.click(await screen.findByRole("menuitem", { name: "ZIP 导入" }));
    const input = screen.getByLabelText("Skill ZIP 文件") as HTMLInputElement;
    expect(input.multiple).toBe(true);
    const files = [new File(["a"], "review.zip"), new File(["b"], "broken.zip"), new File(["c"], "delivery.zip")];
    await user.upload(input, files);
    expect(uploadSkillZip).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "导入所选 ZIP" }));
    await waitFor(() => expect(uploadSkillZip).toHaveBeenCalledTimes(3));
    expect(vi.mocked(uploadSkillZip).mock.calls.map(([request]) => request.file.name)).toEqual(["review.zip", "broken.zip", "delivery.zip"]);
    for (const file of files) expect(uploadSkillZip).toHaveBeenCalledWith({ workspaceId: "platform-engineering", scope: "workspace_private", file });
    expect(await screen.findByText("2 成功 · 1 失败")).toBeTruthy();
    expect(screen.getByRole("region", { name: "ZIP 导入结果" }).textContent).toContain("3 个文件");
    expect(await screen.findByText(/ZIP 内容不符合 Skill Bundle 规范/)).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "编辑" })).toHaveLength(2);
    vi.mocked(uploadSkillZip).mockResolvedValue({ ...platformDraft, capabilityId: "workspace_private:skill:repaired", name: "repaired" });
    await user.click(screen.getByRole("button", { name: "导入所选 ZIP" }));
    expect(await screen.findByText("3 成功 · 0 失败")).toBeTruthy();
    expect(vi.mocked(uploadSkillZip).mock.calls.map(([request]) => request.file.name)).toEqual(["review.zip", "broken.zip", "delivery.zip", "broken.zip"]);
  });

  it("ZIP 导入未完成时无法关闭，失败后可恢复关闭", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue(workspaceAdmin);
    let rejectUpload!: (error: Error) => void;
    vi.mocked(uploadSkillZip).mockImplementation(() => new Promise((_, reject) => { rejectUpload = reject; }));
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=workspace");

    await user.click(await screen.findByRole("button", { name: "导入 / 同步" }));
    await user.click(await screen.findByRole("menuitem", { name: "ZIP 导入" }));
    await user.upload(screen.getByLabelText("Skill ZIP 文件"), new File(["bad"], "review.zip"));
    await user.click(screen.getByRole("button", { name: "导入所选 ZIP" }));
    await waitFor(() => expect(uploadSkillZip).toHaveBeenCalledTimes(1));
    expect((screen.getByRole("button", { name: "完成" }) as HTMLButtonElement).disabled).toBe(true);
    await user.keyboard("{Escape}");
    expect(screen.getByRole("dialog", { name: "导入 / 同步" })).toBeTruthy();
    await act(async () => rejectUpload(new Error("读取失败")));
    expect(await screen.findByText("0 成功 · 1 失败")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "完成" }));
    expect(screen.queryByRole("dialog", { name: "导入 / 同步" })).toBeNull();
  });

  it("公开 ZIP 导入使用公开 scope，成功后进入对应详情草稿", async () => {
    vi.mocked(uploadSkillZip).mockResolvedValue({ ...platformDraft, capabilityId: "public:skill:review", scope: "public" });
    vi.mocked(listSkillDrafts).mockResolvedValue([{ ...publicDraftSummary, capabilityId: "public:skill:review" }]);
    vi.mocked(getSkillDraft).mockResolvedValue({ ...platformDraft, capabilityId: "public:skill:review", scope: "public" });
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=public");

    await user.click(await screen.findByRole("button", { name: "导入 / 同步" }));
    await user.click(await screen.findByRole("menuitem", { name: "ZIP 导入" }));
    const file = new File(["zip"], "review.zip", { type: "application/zip" });
    await user.upload(screen.getByLabelText("Skill ZIP 文件"), file);
    expect(uploadSkillZip).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "导入所选 ZIP" }));
    await waitFor(() => expect(uploadSkillZip).toHaveBeenCalledWith({ workspaceId: "platform-engineering", scope: "public", file }));
    await user.click(await screen.findByRole("button", { name: "编辑" }));
    expect(await screen.findByLabelText("Skill 文件工作区")).toBeTruthy();
  });

  it("工作区管理员从工作区目录导入 ZIP 时使用工作区可见性", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue(workspaceAdmin);
    vi.mocked(uploadSkillZip).mockResolvedValue(platformDraft);
    vi.mocked(listSkillDrafts).mockResolvedValue([{ ...publicDraftSummary, capabilityId: platformDraft.capabilityId, scope: "workspace_private" }]);
    vi.mocked(getSkillDraft).mockResolvedValue(platformDraft);
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=workspace");

    await user.click(await screen.findByRole("button", { name: "导入 / 同步" }));
    await user.click(await screen.findByRole("menuitem", { name: "ZIP 导入" }));
    const file = new File(["zip"], "review.zip", { type: "application/zip" });
    await user.upload(screen.getByLabelText("Skill ZIP 文件"), file);
    expect(uploadSkillZip).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "导入所选 ZIP" }));
    await waitFor(() => expect(uploadSkillZip).toHaveBeenCalledWith({ workspaceId: "platform-engineering", scope: "workspace_private", file }));
    await user.click(await screen.findByRole("button", { name: "编辑" }));
    expect(await screen.findByLabelText("Skill 文件工作区")).toBeTruthy();
  });

  it("Git 来源记录 service、仓库、ref、目录及周期，再触发首次同步", async () => {
    vi.mocked(listGitConnectors).mockResolvedValue([{ id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }]);
    vi.mocked(saveSkillSource).mockResolvedValue({ id: "source-1" });
    vi.mocked(syncSkillSources).mockResolvedValue({});
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=public");

    await user.click(await screen.findByRole("button", { name: "导入 / 同步" }));
    await user.click(await screen.findByRole("menuitem", { name: "Git 同步" }));
    await user.click(screen.getByLabelText("Git 服务"));
    await user.click(await screen.findByRole("option", { name: "GitHub" }));
    await user.type(screen.getByLabelText("Git 仓库"), "org/skills");
    await user.clear(screen.getByLabelText("Git ref"));
    await user.type(screen.getByLabelText("Git ref"), "release");
    await user.clear(screen.getByLabelText("发现目录"));
    await user.type(screen.getByLabelText("发现目录"), "skills/review");
    await user.click(screen.getByRole("button", { name: "同步" }));
    await waitFor(() => expect(saveSkillSource).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "platform-engineering", scope: "public", serviceId: "github", repository: "org/skills", ref: "release", discoveryRoot: "skills/review", scheduleMinutes: 15 })));
    expect(syncSkillSources).toHaveBeenCalledWith({ workspaceId: "platform-engineering", sourceIds: ["source-1"] });
  });

  it("Git 来源保存失败后保留输入，修复后可重试同步", async () => {
    vi.mocked(listGitConnectors).mockResolvedValue([{ id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }]);
    vi.mocked(saveSkillSource).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ id: "source-retry" });
    vi.mocked(syncSkillSources).mockResolvedValue({});
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=public");

    await user.click(await screen.findByRole("button", { name: "导入 / 同步" }));
    await user.click(await screen.findByRole("menuitem", { name: "Git 同步" }));
    await user.click(screen.getByLabelText("Git 服务"));
    await user.click(await screen.findByRole("option", { name: "GitHub" }));
    await user.type(screen.getByLabelText("Git 仓库"), "org/skills");
    await user.click(screen.getByRole("button", { name: "同步" }));
    const dialog = screen.getByRole("dialog", { name: "导入 / 同步" });
    expect(await within(dialog).findByRole("alert")).toBeTruthy();
    expect((within(dialog).getByLabelText("Git 仓库") as HTMLInputElement).value).toBe("org/skills");
    expect(syncSkillSources).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "同步" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "导入 / 同步" })).toBeNull());
    expect(saveSkillSource).toHaveBeenCalledTimes(2);
    expect(saveSkillSource).toHaveBeenLastCalledWith(expect.objectContaining({ scope: "public", credentialSource: "anonymous", repository: "org/skills" }));
    expect(syncSkillSources).toHaveBeenCalledWith({ workspaceId: "platform-engineering", sourceIds: ["source-retry"] });
  });

  it("Git 关联的 Skill 在详情只提供同步与来源说明", async () => {
    vi.mocked(listCapabilities).mockResolvedValue([skill]);
    vi.mocked(listSkillSources).mockResolvedValue([{ id: "source-1", capabilityId: skill.id, type: "git", repository: "org/skills", ref: "main", discoveryRoot: "skills/review", status: "Synced" }]);
    vi.mocked(syncSkillSources).mockResolvedValue({});
    const user = userEvent.setup();
    renderMarketplace(`/w/platform-engineering/marketplace/skills/${skill.id}`);

    expect(await screen.findByRole("button", { name: "同步仓库" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "编辑" })).toBeNull();
    expect(screen.queryByRole("tab", { name: "版本历史" })).toBeNull();
    expect(screen.getByText(/Git 来源：org\/skills/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "同步仓库" }));
    expect(syncSkillSources).toHaveBeenCalledWith({ workspaceId: "platform-engineering", sourceIds: ["source-1"] });
  });
});

describe("Skill 详情路由", () => {
  it.each(["public", "workspace"] as const)("%s 旧 Skill 投影复用 Registry 行并打开真实文件详情", async scope => {
    const capability = { ...skill, scope: scope === "public" ? "public" as const : "workspace_private" as const };
    vi.mocked(listCapabilities).mockResolvedValue([capability]);
    vi.mocked(listMarketplaceAssets).mockImplementation(async input => input.scope === scope ? [{ ...sampleAsset, id: "legacy-skill-alias", kind: "skill", name: skill.name, displayName: skill.displayName!, scope, registryCapabilityId: "workspace_private:ws:skill:review" }] : []);
    vi.mocked(getSkillReleaseBundle).mockResolvedValue(releaseBundle("2.3.1", "a".repeat(64), [{ path: "SKILL.md", kind: "file", text: true, content: "# Registry Skill Instructions", mode: 420, size: 29 }]));
    const user = userEvent.setup();
    renderMarketplace(`/w/platform-engineering/marketplace?type=skill&scope=${scope}`);
    expect(await screen.findAllByRole("article")).toHaveLength(1);
    const detail = screen.getByRole("link", { name: "详情" });
    expect(detail.getAttribute("href")).toBe(`/w/platform-engineering/marketplace/skills/${encodeURIComponent(skill.id)}`);
    expect(screen.getByText("1 个资源")).toBeTruthy();
    await user.click(detail);
    expect(await screen.findByRole("heading", { name: "CodeGraph Navigator" })).toBeTruthy();
    expect(await screen.findByRole("heading", { name: "Registry Skill Instructions" })).toBeTruthy();
    expect(getMarketplaceAsset).not.toHaveBeenCalled();
    expect(listCapabilities).not.toHaveBeenCalledWith(expect.objectContaining({ kind: "mcp" }));
    await user.click(screen.getByRole("link", { name: "返回 Skill" }));
    expect(await screen.findByRole("article", { name: "CodeGraph Navigator" })).toBeTruthy();
  });

  it("独立 Skill 包的名称和详情链接进入 Skill 包页面，保留删除且不提供 MCP 编辑", async () => {
    const asset: MarketplaceAsset = { ...sampleAsset, id: "skill-package", kind: "skill", name: "review", displayName: "Review Package", scope: "workspace", authorUserId: admin.userId, originWorkspaceId: "platform-engineering", draft: { ...sampleAsset.draft!, content: { digest: "e".repeat(64), size: 2048, fileCount: 3, description: "Review package description", version: "2.0.0" } } };
    vi.mocked(listMarketplaceAssets).mockImplementation(async input => input.scope === "workspace" ? [asset] : []);
    vi.mocked(getMarketplaceAsset).mockResolvedValue(asset);
    const user = userEvent.setup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill");
    const name = await screen.findByRole("link", { name: "Review Package" });
    const detail = screen.getByRole("link", { name: "详情" });
    expect(name.getAttribute("href")).toBe("/w/platform-engineering/marketplace/skills/skill-package");
    expect(detail.getAttribute("href")).toBe(name.getAttribute("href"));
    expect(screen.queryByRole("link", { name: "编辑 Review Package" })).toBeNull();
    await user.click(detail);
    expect(await screen.findByRole("heading", { name: "Review Package" })).toBeTruthy();
    expect(screen.getByText("Review package description")).toBeTruthy();
    expect(screen.getByText("2,048 B")).toBeTruthy();
    expect(screen.getByText("e".repeat(64))).toBeTruthy();
    expect(screen.getByRole("button", { name: "Review Package 更多操作" })).toBeTruthy();
    expect(getMarketplaceAsset).toHaveBeenCalledWith("skill-package");
    expect(listCapabilities).not.toHaveBeenCalledWith(expect.objectContaining({ kind: "mcp" }));
  });

  it("直接打开 Skill 包深链按 latestVersion 读取快照，版本来自发布记录", async () => {
    vi.mocked(getMarketplaceAsset).mockResolvedValue({ ...sampleAsset, kind: "skill", displayName: "Released Skill", scope: "public", draft: undefined, latestVersion: "market-v2", releases: [
      { id: "r2", assetId: sampleAsset.id, version: "market-v2", scope: "public", content: { digest: "2".repeat(64), size: 2048, version: "bundle-v1" }, digest: "2".repeat(64), notes: "", publishedBy: "Publisher", publishedAt: "now" },
      { id: "r1", assetId: sampleAsset.id, version: "old-v1", scope: "public", content: { digest: "1".repeat(64), size: 1024 }, digest: "1".repeat(64), notes: "", publishedBy: "Publisher", publishedAt: "now" },
    ] });
    renderMarketplace(`/w/platform-engineering/marketplace/skills/${sampleAsset.id}`);
    expect(await screen.findByRole("heading", { name: "Released Skill" })).toBeTruthy();
    expect(screen.getByText("market-v2")).toBeTruthy();
    expect(screen.queryByText("bundle-v1")).toBeNull();
    expect(screen.getByText("2".repeat(64))).toBeTruthy();
    expect(screen.getByRole("link", { name: "返回 Skill" }).getAttribute("href")).toContain("type=skill&scope=public");
  });

  it.each(["empty", "wrong-kind", "error"])("Skill 包 %s 状态不渲染 MCP 配置或错误包内容", async state => {
    if (state === "error") vi.mocked(getMarketplaceAsset).mockRejectedValue(new Error("offline"));
    else vi.mocked(getMarketplaceAsset).mockResolvedValue({ ...sampleAsset, kind: state === "wrong-kind" ? "mcp" : "skill", draft: { ...sampleAsset.draft!, content: {} } });
    renderMarketplace(`/w/platform-engineering/marketplace/skills/${sampleAsset.id}`);
    if (state === "empty") expect(await screen.findByText("尚未上传 Skill 包。")).toBeTruthy();
    else expect(await screen.findByText("无法读取 Skill，可能不存在或你没有访问权限。")).toBeTruthy();
    expect(screen.queryByText("配置连接")).toBeNull();
  });
});

function MarketLocation() { const location = useLocation(); const navigationType = useNavigationType(); return <span data-testid="market-location" data-pathname={location.pathname} data-navigation-type={navigationType}>{location.search}</span>; }

function CreationProbe() { const creation = useMarketplaceCreation(); return <output data-testid="creation-task">{JSON.stringify(creation?.task)}</output>; }

function renderMarketplace(initialEntry: string, language: ConsoleLanguage = "zh-CN") {
  window.localStorage.setItem("fusion-language", language);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<ConsolePreferencesProvider><QueryClientProvider client={queryClient}><MemoryRouter initialEntries={[initialEntry]}><MarketplaceCreationProvider userId="user-1" workspaceId={initialEntry.split("/")[2]}><CreationProbe /><MarketLocation /><Link to="/w/platform-engineering/marketplace?type=skill">切换 skill</Link><Link to="/w/platform-engineering/marketplace?type=mcp">切换 mcp</Link><Routes>
    <Route path="/w/:workspaceId/marketplace" element={<MarketplacePage />} />
    <Route path="/w/:workspaceId/agents/environments" element={<div data-testid="automation-environments-route" />} />
    <Route path="/w/:workspaceId/my-ai" element={<div data-testid="employee-market-route" />} />
    <Route path="/w/:workspaceId/marketplace/agents/new" element={<div data-testid="agent-create-route" />} />
    <Route path="/w/:workspaceId/marketplace/mcps/new" element={<div data-testid="mcp-create-route" />} />
    <Route path="/w/:workspaceId/marketplace/agents/:assetId" element={<MarketplaceAgentDetailPage />} />
    <Route path="/w/:workspaceId/marketplace/skills/:capabilityId" element={<MarketplaceSkillDetailPage />} />
    <Route path="/w/:workspaceId/marketplace/mcps/:capabilityId" element={<MarketplaceMCPDetailPage />} />
  </Routes></MarketplaceCreationProvider></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
}

function releaseBundle(version: string, sha256: string, files: SkillReleaseBundle["files"]): SkillReleaseBundle {
  const release = skill.releases.find((item) => item.version === version)!;
  return { capabilityId: skill.id, scope: "public", name: skill.name, displayName: skill.displayName, release, summary: { entryCount: files.length, fileCount: files.filter((file) => file.kind === "file").length, totalBytes: files.reduce((sum, file) => sum + file.size, 0), sha256, metadata: { name: skill.name, description: "Trace code", version } }, files };
}

it("目录初始失败展示不可用提示并允许重试，不展示空目录建议", async () => {
  vi.mocked(listMarketplaceAssets).mockRejectedValue(new Error("offline"));
  renderMarketplace("/w/platform-engineering/marketplace?type=skill");
  const retry = await screen.findByRole("button", { name: "重试" });
  expect(screen.queryByText("调整筛选条件或创建一个资源")).toBeNull();
  expect(screen.getByRole("alert")).toBeTruthy();
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  await userEvent.click(retry);
  await waitFor(() => expect(screen.queryByRole("button", { name: "重试" })).toBeNull());
});

it("MCP 与 Skill 目录卡片展示关联员工计数并在详情关联员工页签渲染数字员工卡片", async () => {
  const referencingAgent: MarketplaceAsset = {
    ...agentAsset,
    releases: [{
      ...agentAsset.releases[0],
      content: {
        ...agentCard,
        capabilityRefs: [{ kind: "skill", assetId: skill.id, name: skill.name, version: "2.3.1", digest: `sha256:${"a".repeat(64)}` }],
      },
    }],
  };
  vi.mocked(listCapabilities).mockResolvedValue([skill]);
  vi.mocked(listMarketplaceAssets).mockImplementation(async ({ kind }) => (kind === "agent" ? [referencingAgent] : []));
  vi.mocked(getSkillReleaseBundle).mockResolvedValue(releaseBundle("2.3.1", "a".repeat(64), [
    { path: "SKILL.md", size: 20, kind: "file", mode: 0o644, text: true, content: "# Skill" },
  ]));
  const user = userEvent.setup();
  renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=public");

  const refLink = await screen.findByRole("link", { name: "1 位员工引用" });
  expect(refLink).toBeTruthy();
  await user.click(refLink);
  expect(await screen.findByRole("tab", { name: /关联员工/ })).toBeTruthy();
  expect(await screen.findByRole("article", { name: "Security Reviewer" })).toBeTruthy();
  expect(screen.getByRole("link", { name: "查看员工" }).getAttribute("href")).toContain("/w/platform-engineering/my-ai/agents/agent-asset-1?from=market");
});

it("切换目录后不消费已禁用 Skill 来源的失败缓存", async () => {
  vi.mocked(listCapabilities).mockImplementation(async ({ kind }) => { if (kind === "skill") throw new Error("offline"); return []; });
  renderMarketplace("/w/platform-engineering/marketplace?type=skill");
  await screen.findByRole("button", { name: "重试" });
  await userEvent.click(screen.getByRole("link", { name: "切换 mcp" }));
  await waitFor(() => expect(screen.queryByRole("button", { name: "重试" })).toBeNull());
});

it("restores applied marketplace search and sort from the same URL as pagination", async () => {
  renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=public&q=missing-resource&sort=name&page=3&pageSize=20");
  await waitFor(() => expect(screen.getByRole("textbox", { name: "搜索 Skill" })).toBeTruthy());
  expect((screen.getByRole("textbox", { name: "搜索 Skill" }) as HTMLInputElement).value).toBe("missing-resource");
  expect(screen.getByTestId("market-location").textContent).toContain("sort=name&page=3&pageSize=20");
  expect(screen.queryByRole("link", { name: "CodeGraph Navigator" })).toBeNull();
});

it("全部范围下展示当前分类专属副标题，且英文模式本地化官方预置 MCP 描述", async () => {
  const officialContext7: MarketplaceAsset = {
    id: "ctx7-id",
    kind: "mcp",
    name: "context7",
    displayName: "Context7",
    scope: "public",
    status: "active",
    builtin: true,
    authorUserId: "system",
    maintainerUserIds: [],
    latestVersion: "1.0.0",
    releases: [{
      id: "r-ctx7",
      assetId: "ctx7-id",
      version: "1.0.0",
      scope: "public",
      digest: "a".repeat(64),
      notes: "",
      publishedBy: "system",
      publishedAt: "2026-10-01T00:00:00Z",
      content: { description: "检索开源库与框架的最新文档和代码示例。使用 Context7 官方免密钥服务，受其公共额度限制；查询内容会发送至 Context7。" },
    }],
    tagRevision: 1,
    revision: 1,
    createdAt: "2026-10-01T00:00:00Z",
    updatedAt: "2026-10-01T00:00:00Z",
  };
  const customNamedGithub: MarketplaceAsset = {
    ...officialContext7,
    id: "custom-gh-id",
    name: "github",
    displayName: "Team GitHub Custom",
    scope: "workspace",
    builtin: false,
    releases: [{
      ...officialContext7.releases[0],
      id: "r-cgh",
      assetId: "custom-gh-id",
      scope: "workspace",
      content: { description: "Custom internal GitHub enterprise connector" },
    }],
  };
  vi.mocked(listMarketplaceAssets).mockImplementation(async ({ scope }) =>
    scope === "public" ? [officialContext7] : [customNamedGithub],
  );
  window.localStorage.setItem("fusion-language", "en");
  try {
    renderMarketplace("/w/platform-engineering/marketplace?type=mcp", "en");
    expect(await screen.findByText(/Search up-to-date documentation and code examples/)).toBeTruthy();
    expect(screen.getByText("Custom internal GitHub enterprise connector")).toBeTruthy();
    expect(screen.getByText("Manage MCP tools and data services imported or published for your workspace and organization for Agents.")).toBeTruthy();
    cleanup();
    renderMarketplace("/w/platform-engineering/marketplace?type=skill", "en");
    expect(await screen.findByText(/Manage workspace and organization Agent Skills/)).toBeTruthy();
  } finally {
    window.localStorage.removeItem("fusion-language");
  }
});

it("在仅加载英文词条的生产模式下仍将中文内置 MCP 描述本地化为英文", () => {
  const enOnlyTranslator: Translator = (key) => {
    const map: Partial<Record<string, string>> = {
      "builtinMcp.description.context7": "Search up-to-date documentation and code examples for open-source libraries and frameworks via Context7's public service.",
      "builtinMcp.description.github": "Query repositories, issues, and pull requests via GitHub's official read-only MCP after completing OAuth authorization.",
    };
    return map[key] ?? "English fallback";
  };
  expect(officialMCPDescription(enOnlyTranslator, "context7", "检索开源库与框架的最新文档和代码示例。", { builtin: true }))
    .toBe("Search up-to-date documentation and code examples for open-source libraries and frameworks via Context7's public service.");
  expect(officialMCPDescription(enOnlyTranslator, "github", "Custom English GitHub integration", { builtin: false }))
    .toBe("Custom English GitHub integration");
  expect(capabilityCardDescription(enOnlyTranslator, {
    id: "builtin-github",
    scope: "public",
    kind: "mcp",
    name: "github",
    displayName: "GitHub MCP",
    owner: "system",
    releases: [],
    tags: { description: "通过 GitHub 官方只读 MCP 查询仓库、Issue 与 Pull Request。" },
    tagRevision: 0,
  })).toBe("Query repositories, issues, and pull requests via GitHub's official read-only MCP after completing OAuth authorization.");
});

it("Skill 详情页将最近编辑者 UUID 解析为工作区成员可读姓名", async () => {
  const editorId = "e50b22b0-774d-4e57-b807-8073e5d293d7";
  vi.mocked(listWorkspaceMemberDirectory).mockResolvedValue([{ userId: editorId, displayName: "Alice", kind: "human", status: "active" }]);
  vi.mocked(listCapabilities).mockResolvedValue([{
    ...skill,
    id: "workspace_private:platform-engineering:skill:grafana-readonly",
    scope: "workspace_private",
    name: "grafana-readonly",
    displayName: "grafana-readonly",
    updatedBy: editorId,
    updatedAt: "2026-12-13T10:00:00Z",
    createdAt: "2026-12-13T09:00:00Z",
  }]);
  vi.mocked(listSkillDrafts).mockResolvedValue([{
    ...publicDraftSummary,
    capabilityId: "workspace_private:platform-engineering:skill:grafana-readonly",
    name: "grafana-readonly",
    displayName: "grafana-readonly",
    scope: "workspace_private",
    updatedBy: editorId,
  }]);
  vi.mocked(getSkillReleaseBundle).mockResolvedValue({ capabilityId: "workspace_private:platform-engineering:skill:grafana-readonly", version: "2.3.1", files: [{ path: "SKILL.md", content: "# Grafana", kind: "text" }] } as never);
  renderMarketplace("/w/platform-engineering/marketplace/skills/workspace_private%3Aplatform-engineering%3Askill%3Agrafana-readonly");
  expect(await screen.findByText("Alice")).toBeTruthy();
  expect(screen.queryByText(editorId)).toBeNull();
});

it("能力市场默认过滤员工训练或经验形成自动生成的内部 Skill", async () => {
  vi.mocked(listCapabilities).mockResolvedValue([
    {
      ...skill,
      id: "workspace_private:platform-engineering:skill:grafana-readonly",
      scope: "workspace_private",
      name: "grafana-readonly",
      displayName: "grafana-readonly",
    },
    {
      ...skill,
      id: "workspace_private:platform-engineering:skill:employee-12345678-cultivation-abcdef123456",
      scope: "workspace_private",
      name: "employee-12345678-cultivation-abcdef123456",
      displayName: "Grafana 只读数据查询与回答流程",
    },
    {
      ...skill,
      id: "workspace_private:platform-engineering:skill:formed-0123456789abcdef01234567",
      scope: "workspace_private",
      name: "formed-0123456789abcdef01234567",
      displayName: "经验沉淀方法",
    },
    {
      ...skill,
      id: "workspace_private:platform-engineering:skill:tagged-internal-skill",
      scope: "workspace_private",
      name: "tagged-internal-skill",
      displayName: "带标记内部方法",
      releases: [{
        ...skill.releases[0],
        manifest: {
          ...skill.releases[0].manifest,
          raw: "apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: tagged-internal-skill\n  owner: u1\n  version: 1.0.0\n  origin: employee_internal\n",
        },
      }],
    },
    {
      ...skill,
      id: "workspace_private:platform-engineering:skill:legacy-owner-internal",
      scope: "workspace_private",
      name: "legacy-owner-internal",
      displayName: "历史员工归属内部方法",
      owner: "employee-2604d362",
    },
  ]);
  renderMarketplace("/w/platform-engineering/marketplace?type=skill&scope=workspace");
  expect(await screen.findByText("grafana-readonly")).toBeTruthy();
  expect(screen.queryByText("Grafana 只读数据查询与回答流程")).toBeNull();
  expect(screen.queryByText("经验沉淀方法")).toBeNull();
  expect(screen.queryByText("带标记内部方法")).toBeNull();
  expect(screen.queryByText("历史员工归属内部方法")).toBeNull();
});

it("Skill 详情页优先展示服务端返回的跨工作区编辑者与归属者可读名称", async () => {
  const crossWsAdminId = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee";
  const crossWsOwnerId = "11111111-2222-4333-8444-555555555555";
  vi.mocked(listCapabilities).mockResolvedValue([{
    ...skill,
    id: "public::skill:cross-ws-skill",
    scope: "public",
    name: "cross-ws-skill",
    displayName: "跨工作区 Skill",
    owner: crossWsOwnerId,
    ownerUserId: crossWsOwnerId,
    ownerDisplayName: "平台作者",
    updatedBy: crossWsAdminId,
    updatedByDisplayName: "跨区管理员",
    updatedAt: "2026-12-13T10:00:00Z",
    createdAt: "2026-12-13T09:00:00Z",
  }]);
  vi.mocked(listSkillDrafts).mockResolvedValue([]);
  vi.mocked(getSkillReleaseBundle).mockResolvedValue({ capabilityId: "public::skill:cross-ws-skill", version: "2.3.1", files: [{ path: "SKILL.md", content: "# Cross", kind: "text" }] } as never);

  renderMarketplace("/w/platform-engineering/marketplace/skills/public%3A%3Askill%3Across-ws-skill");
  expect(await screen.findByText("跨区管理员")).toBeTruthy();
  expect(screen.getByText(/平台作者/)).toBeTruthy();
  expect(screen.queryByText("aaaaaaaa")).toBeNull();
  expect(screen.queryByText("11111111")).toBeNull();
});

it("官方内置 Lark MCP 详情页可正常读取展示，不报无法读取错误", async () => {
  const larkId = "1f00aefa-1b21-5500-85b7-5630ebcdf5dd";
  const larkAsset: MarketplaceAsset = {
    id: larkId,
    kind: "mcp",
    name: "lark",
    displayName: "Lark",
    scope: "public",
    status: "active",
    builtin: true,
    authorUserId: "",
    maintainerUserIds: [],
    latestVersion: "1.0.0",
    revision: 0,
    tagRevision: 0,
    createdAt: "1970-01-01T00:00:00Z",
    updatedAt: "1970-01-01T00:00:00Z",
    releases: [{
      id: "rel-lark",
      assetId: larkId,
      version: "1.0.0",
      scope: "public",
      digest: "a".repeat(64),
      notes: "",
      publishedBy: "",
      publishedAt: "1970-01-01T00:00:00Z",
      content: {
        description: "通过平台内置 Lark/Feishu MCP 按需访问当前工作区已授权的企业 Lark/Feishu 个人连接、云文档、表格、多维表格、日历、任务与消息工具。",
        mcpServers: {
          lark: {
            type: "remote_mcp",
            url: "https://open.larksuite.com/mcp",
            transport: "streamable-http",
            auth: { type: "enterprise_connector" },
          },
        },
      },
    }],
  };
  vi.mocked(getMarketplaceAsset).mockResolvedValue(larkAsset);

  renderMarketplace(`/w/platform-engineering/marketplace/mcps/${larkId}`);

  expect(await screen.findByRole("heading", { name: "Lark" })).toBeTruthy();
  expect(screen.queryByText("无法读取 MCP，可能不存在或你没有访问权限。")).toBeNull();
  expect(screen.getByText(/Lark\/Feishu MCP/)).toBeTruthy();
  expect(screen.getByRole("link", { name: "配置连接" }).getAttribute("href")).toBe(`/w/platform-engineering/connectors/mcp/${larkId}`);
});
