// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Capability, MarketplaceAsset, WorkNodeDefinition } from "../lib/types";
import { deleteWorkNode, listFlowDefinitions, getCurrentIdentity, getEmployeeWorkNodeDefinition, importWorkNodeArtifact, listAgentRuntimeCatalog, listAvailableModels, listCapabilities, listMarketplaceAssets, listWorkNodeDefinitions, saveWorkNodeDraft } from "../lib/http-api";
import { colleagueApi } from "../lib/colleague-api";
import { listWorkspaceMemberDirectory } from "../lib/workspace-access";
import { WorkNodesDetailPage, WorkNodesPage } from "./worknodes-page";
import { FlowsPage } from "./flows-page";
import { AgentPageContextProvider, useAgentDesignBinding } from "../components/agent-page-context";
import { ConsolePreferencesProvider, type ConsoleLanguage } from "../components/console-preferences";
import { AssistantAuthoringProvider } from "../components/assistant-authoring-context";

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
  getCurrentIdentity: vi.fn().mockResolvedValue({ userId: "admin", displayName: "Admin", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_admin" }] }),
  getEmployeeWorkNodeDefinition: vi.fn(),
  listWorkNodeDefinitions: vi.fn(),
  listFlowDefinitions: vi.fn().mockResolvedValue([]),
  listMarketplaceAssets: vi.fn().mockResolvedValue([]),
  importWorkNodeArtifact: vi.fn(),
  listCapabilities: vi.fn(),
  listAvailableModels: vi.fn(),
  listAgentRuntimeCatalog: vi.fn(),
  saveWorkNodeDraft: vi.fn(),
  deleteWorkNode: vi.fn(),
  applyWorkNodeDesignChanges: vi.fn(),
}));

vi.mock("../lib/colleague-api", () => ({ colleagueApi: { list: vi.fn(), hire: vi.fn() } }));
vi.mock("../lib/workspace-access", () => ({ listWorkspaceMemberDirectory: vi.fn().mockResolvedValue([]) }));

const definition: WorkNodeDefinition = {
  name: "implement-change",
  releases: [{
    version: "2.4.1",
    digest: "a".repeat(64),
    publishedAt: "2026-08-11T00:00:00Z",
    notes: "Stable implementation worknode",
    spec: { title: "实现代码", model: "gateway/GPT-5", agentRuntime: "codex", skills: ["tdd"], mcp: [], allowSubagents: false, subagents: [], unitGate: "test", timeout: "45 min", prompt: "Implement the requested change." },
  }],
  tags: { latest: "2.4.1" },
  tagRevision: 1,
};

const draftDefinition: WorkNodeDefinition = {
  ...definition,
  draft: {
    revision: 2,
    suggestedVersion: "2.4.2",
    updatedAt: "2026-08-16T15:00:00Z",
    spec: { ...definition.releases[0].spec, employee: { id: "employee-a" }, model: "", prompt: "", agentRuntime: "", skills: [], mcp: [] },
  },
};

afterEach(() => { cleanup(); localStorage.clear(); vi.clearAllMocks(); });

const capability = (kind: "skill" | "mcp", name: string, displayName: string): Capability => ({
  id: `public:${kind}:${name}`,
  scope: "public",
  kind,
  name,
  displayName,
  owner: "Fusion",
  releases: [{ version: "1.0.0", sha256: "a".repeat(64), manifest: { apiVersion: "fusion.io/v1alpha1", kind, name, owner: "Fusion", version: "1.0.0", raw: "" }, manifestSha256: "b".repeat(64), size: 1, publishedAt: "2026-08-11T00:00:00Z" }],
  tags: { latest: "1.0.0" },
  tagRevision: 1,
});

function mockCatalog() {
  vi.mocked(getEmployeeWorkNodeDefinition).mockResolvedValue({ employeeId: "employee-a", displayName: "测试员工",  spec: definition.releases[0].spec });
  vi.mocked(colleagueApi.list).mockResolvedValue({ items: [{ id: "employee-a", ownerUserId: "admin", name: "测试员工", kind: "specialist", responsibility: "实现与审查", revision: 1, lifecycle: "active", status: "ready", reasons: [], configuration: {responsibility: "检查发布", instructions: "检查发布", capabilities: []}, templateId: "role-a" }], page: 1, size: 20, total: 1 });
  vi.mocked(listCapabilities).mockImplementation(({ kind }) => Promise.resolve(kind === "skill" ? [capability("skill", "tdd", "Test driven development")] : [capability("mcp", "github", "GitHub MCP")]));
  vi.mocked(listAvailableModels).mockResolvedValue([{ gatewayId: "gateway", gatewayName: "Default", logicalName: "GPT-5", providerId: "openai", modelId: "gpt-5", protocol: "openai-responses" }]);
  vi.mocked(listAgentRuntimeCatalog).mockResolvedValue([
    { runtimeId: "claude", requiresTokenCapacities: false, displayName: "Claude Code", adapterPackage: "@agentclientprotocol/claude-agent-acp", adapterVersion: "0.84.0", acpProtocolVersion: 1, agentName: "Claude Agent SDK", agentVersion: "0.3.284", modelProtocols: ["anthropic-messages"] },
    { runtimeId: "codex", requiresTokenCapacities: false, displayName: "Codex CLI", adapterPackage: "@agentclientprotocol/codex-acp", adapterVersion: "1.2.0", acpProtocolVersion: 1, agentName: "Codex CLI", agentVersion: "0.147.0", modelProtocols: ["openai-responses"] },
  ]);
}

describe("WorkNode Library list and detail navigation", () => {
  it("redirects /worknodes to unified Task Flow reusable nodes tab and explains legacy delete permission", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "member", displayName: "Member", isAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_member" }] });
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([{ ...definition, updatedAt: "invalid" }]);
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes");
    expect(await screen.findByRole("tab", { name: /可复用节点库/ })).toBeTruthy();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.getAllByText("维护可复用的任务节点，供 Task Flow 编排使用。")).toHaveLength(1);
    await user.click(await screen.findByRole("button", { name: "实现代码 更多操作" }));
    expect(document.querySelector('[data-slot="worknode-catalog-grid"]')).toBeTruthy();
    const menuDelete = screen.getByRole("menuitem", { name: "删除 WorkNode 实现代码" });
    expect(menuDelete.getAttribute("aria-disabled")).toBe("true");
    await user.keyboard("{Escape}");
    expect(deleteWorkNode).not.toHaveBeenCalled();

    await user.click(screen.getByRole("radio", { name: "列表" }));
    const table = await screen.findByRole("table", { name: "WorkNode 定义" });
    expect(table.closest('[data-slot="page-column"]')).toBeNull();
    expect(table.textContent).not.toContain("Invalid Date");
    const tableDelete = within(table).getByRole("button", { name: "删除 WorkNode 实现代码" });
    expect(tableDelete.getAttribute("aria-disabled")).toBe("true");
    tableDelete.focus();
    expect((await screen.findByRole("tooltip")).textContent).toContain("此历史资源未记录创建者");
  });

  it("shows the server creator and latest editor in table view and compact editor on cards", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([{ ...definition, createdBy: "node-creator", updatedBy: "node-editor" }]);
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes");
    await screen.findByText("node-editor");
    expect(screen.queryByRole("link", { name: "详情" })).toBeNull();
    await user.click(screen.getByRole("radio", { name: "列表" }));
    expect(await screen.findByText("node-creator")).toBeTruthy();
    expect(screen.getByText("创建者")).toBeTruthy();
    expect(screen.getByText("最近编辑者")).toBeTruthy();
  });

  it("keeps public nodes with the same name distinct and checks their source workspace permissions", async () => {
    const remote: WorkNodeDefinition = { ...draftDefinition, workspaceId: "source-workspace", scope: "public", draft: { ...draftDefinition.draft!, spec: { ...draftDefinition.draft!.spec, title: "公开实现" } } };
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([{ ...draftDefinition, workspaceId: "platform-engineering" }, remote]);
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes");
    expect((await screen.findByRole("link", { name: "查看 公开实现 详情" })).getAttribute("href")).toBe("/w/platform-engineering/worknodes/implement-change?sourceWorkspaceId=source-workspace");
    expect(screen.queryByRole("button", { name: "公开实现 更多操作" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "实现代码 更多操作" }));
    expect(screen.getByRole("menuitem", { name: "编辑 实现代码" })).toBeTruthy();
    expect(document.querySelectorAll('[data-slot="worknode-catalog-card"]')).toHaveLength(2);
  });

  it("loads foreign public nodes read-only using only the current workspace catalogs", async () => {
    const remote: WorkNodeDefinition = { ...definition, workspaceId: "source-workspace", scope: "public" };
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "reader", displayName: "Reader", isAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_member" }] });
    vi.mocked(listWorkNodeDefinitions).mockImplementation(async workspaceId => {
      if (workspaceId !== "platform-engineering") throw new Error("Forbidden source workspace");
      return [{ ...draftDefinition, workspaceId: "platform-engineering" }, remote];
    });
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change?sourceWorkspaceId=source-workspace&mode=edit");
    await screen.findByRole("heading", { name: "实现代码" });
    expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
    expect(saveWorkNodeDraft).not.toHaveBeenCalled();
    expect(screen.getByTestId("agent-design-binding").textContent).toBe("unbound");
    expect(listWorkNodeDefinitions).toHaveBeenCalledWith("platform-engineering");
    expect(listCapabilities).toHaveBeenCalledWith({ workspaceId: "platform-engineering", kind: "skill" });
    expect(listCapabilities).toHaveBeenCalledWith({ workspaceId: "platform-engineering", kind: "mcp" });
    expect(vi.mocked(listCapabilities).mock.calls.every(([input]) => input.workspaceId === "platform-engineering")).toBe(true);
    expect(listAvailableModels).toHaveBeenCalledWith("platform-engineering");
    expect(listAvailableModels).not.toHaveBeenCalledWith("source-workspace");
    expect(listAgentRuntimeCatalog).toHaveBeenCalledWith("platform-engineering");
    expect(listAgentRuntimeCatalog).not.toHaveBeenCalledWith("source-workspace");
  });

  it("reports ambiguous public names instead of selecting an arbitrary source", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue(["a", "b"].map(workspaceId => ({ ...draftDefinition, workspaceId, scope: "public" as const })));
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change");
    expect(await screen.findByText("存在多个同名公开资源，请返回列表选择来源工作空间。")).toBeTruthy();
    expect(saveWorkNodeDraft).not.toHaveBeenCalled();
  });

  it("registers an editable WorkNode Draft with the shell Agent Bot", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([draftDefinition]);
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change");

    await waitFor(() => expect(screen.getByTestId("agent-design-binding").textContent).toBe("worknode:implement-change:r2"));
  });

  it("presents real WorkNode definitions in adaptive cards under the unified Task Flow hub", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([definition]);
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/worknodes");

    expect(await screen.findByRole("heading", { name: "Task Flow" })).toBeTruthy();
    await screen.findByText("implement-change");
    expect(document.querySelectorAll('[data-slot="worknode-catalog-card"]')).toHaveLength(1);
  });

  it("keeps the explicit workflow context when a legacy Marketplace query is present", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([definition]);
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/worknodes?from=marketplace");

    expect(await screen.findByRole("heading", { name: "Task Flow" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "返回能力市场" })).toBeNull();
    expect((await screen.findByRole("link", { name: "查看 实现代码 详情" })).getAttribute("href")).toBe("/w/platform-engineering/worknodes/implement-change");
  });

  it("keeps Marketplace context through WorkNode detail navigation", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([definition]);
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/marketplace/worknodes");

    expect(await screen.findByRole("heading", { name: "WorkNode" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "返回能力市场" }).getAttribute("href")).toBe("/w/platform-engineering/marketplace?type=worknode");
    expect((await screen.findByRole("link", { name: "查看 实现代码 详情" })).getAttribute("href")).toBe("/w/platform-engineering/marketplace/worknodes/implement-change");
  });

  it("uses the dedicated Marketplace WorkNode detail route for return navigation", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([definition]);
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/marketplace/worknodes/implement-change");

    expect(await screen.findByRole("heading", { name: "实现代码" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "返回列表" }).getAttribute("href")).toBe("/w/platform-engineering/marketplace?type=worknode");
  });

  it("keeps standalone WorkNode detail return navigation pointed to unified nodes tab", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([definition]);
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change?from=marketplace");

    expect(await screen.findByRole("heading", { name: "实现代码" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "返回列表" }).getAttribute("href")).toBe("/w/platform-engineering/flows?tab=nodes");
  });

  it("supports switching between adaptive cards and full-width table view with lifecycle facts", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([definition]);
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes");
    await screen.findByText("implement-change");
    expect(screen.getByRole("tab", { name: "流程编排" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: /可复用节点库/ }).getAttribute("aria-selected")).toBe("true");
    expect((await screen.findByRole("button", { name: "新建 WorkNode" })).getAttribute("data-size")).toBe("default");
    await user.click(screen.getByRole("radio", { name: "列表" }));
    const list = await screen.findByRole("table", { name: "WorkNode 定义" });
    expect(list.textContent).toContain("名称与用途");
    expect(list.textContent).toContain("implement-change");
    expect(list.textContent).toContain("当前工作空间");
    expect(list.textContent).toContain("详情");
    expect(screen.queryByRole("link", { name: "发布 implement-change" })).toBeNull();
  });
  it("keeps WorkNode import, creation, and deletion hidden from Workspace viewers", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "member", displayName: "Member", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_viewer" }] });
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([definition]);
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/worknodes");
    expect(await screen.findByRole("link", { name: "查看 实现代码 详情" })).toBeTruthy();
    expect(screen.queryByLabelText("导入 WorkNode YAML")).toBeNull();
    expect(screen.queryByRole("button", { name: "新建 WorkNode" })).toBeNull();
    expect(screen.queryByRole("button", { name: /删除 WorkNode/ })).toBeNull();
    expect(screen.queryByRole("link", { name: "发布 implement-change" })).toBeNull();
  });

  it("saved nodes offer edit and delete without a publish action or version column", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([draftDefinition]);
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes");
    await user.click(await screen.findByRole("radio", { name: "列表" }));
    const table = await screen.findByRole("table", { name: "WorkNode 定义" });
    expect(within(table).queryByRole("columnheader", { name: "版本" })).toBeNull();
    expect(screen.getByRole("button", { name: "删除 WorkNode 实现代码" })).toBeTruthy();
    expect(screen.queryByRole("menuitem", { name: "发布" })).toBeNull();
    expect(screen.queryByRole("menuitem", { name: "删除" })).toBeNull();
  });

  it("keeps WorkNode lifecycle actions hidden in viewer detail view", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "member", displayName: "Member", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_viewer" }] });
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([definition]);
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change");
    expect(await screen.findByRole("heading", { name: "实现代码" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "创建草稿" })).toBeNull();
    expect(screen.queryByRole("combobox", { name: "WorkNode 版本" })).toBeNull();
    expect(screen.queryByRole("button", { name: "删除 WorkNode" })).toBeNull();
  });

  it("opens a WorkNode from the list in its full-height workbench detail", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([definition]);
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes");

    const viewAction = await screen.findByRole("link", { name: "查看 实现代码 详情" });
    expect(viewAction.getAttribute("href")).toBe("/w/platform-engineering/worknodes/implement-change");
    await user.click(viewAction);

    expect(await screen.findByRole("heading", { name: "实现代码", level: 1 })).toBeTruthy();
    expect(screen.getByRole("link", { name: /返回列表/ }).getAttribute("href")).toBe("/w/platform-engineering/flows?tab=nodes");
    expect(screen.queryByText("已发布 · 不可变")).toBeNull();
    expect(screen.queryByText("Runtime")).toBeNull();
    const publishedDefinition = screen.getByRole("region", { name: "引用节点的执行定义" });
    expect(publishedDefinition.querySelectorAll('[data-slot="page-field"]')).toHaveLength(8);
    expect(screen.getByRole("region", { name: "执行契约概览" })).toBeTruthy();
    expect(screen.getByLabelText("WorkNode YAML 定义")).toBeTruthy();
    expect(screen.queryByRole("separator")).toBeNull();
    expect(screen.queryByRole("region", { name: "WorkNode 结构" })).toBeNull();
    expect(screen.getByRole("tabpanel", { name: "节点定义" }).contains(publishedDefinition)).toBe(true);
    expect(screen.getByText("Codex CLI · ACP 1.2.0")).toBeTruthy();
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(screen.queryByRole("heading", { name: "发布说明" })).toBeNull();
  });

  it("allows the creator Member to delete a WorkNode after confirmation", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "member", displayName: "Member", isAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_member" }] });
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([{ ...definition, createdBy: "member" }]);
    vi.mocked(deleteWorkNode).mockResolvedValue();
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes");

    await user.click(await screen.findByRole("button", { name: "实现代码 更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "删除 WorkNode 实现代码" }));
    expect(screen.getByRole("dialog", { name: "删除 WorkNode implement-change" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "确认删除" }));

    expect(deleteWorkNode).toHaveBeenCalledWith({ workspaceId: "platform-engineering", name: "implement-change", expectedDraftRevision: 0, expectedTagRevision: 1 });
    expect(await screen.findByText("implement-change 已删除；既有 Task 的冻结快照不受影响")).toBeTruthy();
  });

  it("deletes the whole WorkNode from its detail page", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([definition]);
    vi.mocked(deleteWorkNode).mockResolvedValue();
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change");

    await user.click(await screen.findByRole("button", { name: "删除 WorkNode" }));
    await user.click(screen.getByRole("button", { name: "确认删除" }));

    expect(deleteWorkNode).toHaveBeenCalledWith({ workspaceId: "platform-engineering", name: "implement-change", expectedDraftRevision: 0, expectedTagRevision: 1 });
  });

  it("shows a recoverable state for an unknown WorkNode", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([definition]);
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/worknodes/missing");
    expect(await screen.findByRole("heading", { name: "没有找到这个 WorkNode" })).toBeTruthy();
  });

  it("Employee 选择统一清除历史内嵌能力和委派配置", async () => {
    const legacyDraft = { ...draftDefinition, draft: { ...draftDefinition.draft!, spec: { ...definition.releases[0].spec, allowSubagents: true, subagents: [{name:"reviewer",model:"gateway/GPT-5",prompt:"Review independently."}] } } };
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([legacyDraft]);
    vi.mocked(saveWorkNodeDraft).mockResolvedValue(draftDefinition);
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "雇佣员工" }));
    await user.click(await screen.findByRole("button", { name: "选择 Agent" }));
    await user.click(await screen.findByRole("radio", { name: "测试员工" }));
    await user.click(screen.getByRole("button", { name: "分配到节点" }));
    await user.click(screen.getByRole("button", { name: "保存" }));
    expect(saveWorkNodeDraft).toHaveBeenLastCalledWith(expect.objectContaining({spec:expect.objectContaining({employee:{id:"employee-a"},skills:[],mcp:[],allowSubagents:false,subagents:[],prompt:"",model:""})}));
    expect(screen.queryByRole("switch")).toBeNull();
  });

  it("在结构化表单雇佣员工并只保存引用，保留节点策略", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([draftDefinition]);
    vi.mocked(saveWorkNodeDraft).mockImplementation(async (input) => ({ ...draftDefinition, draft: { ...draftDefinition.draft!, spec: input.spec, revision: 3 } }));
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change");
    await user.click(await screen.findByRole("button", { name: "更换" }));
    await user.click(await screen.findByRole("radio", { name: "测试员工" }));
    await user.click(screen.getByRole("button", { name: "分配到节点" }));
    await screen.findByText("测试员工");
    expect(screen.queryByRole("textbox", { name: "Prompt" })).toBeNull();
    expect(screen.queryByRole("textbox", { name: "搜索 Skill" })).toBeNull();
    expect(screen.queryByRole("switch")).toBeNull();
    await user.click(screen.getByRole("button", { name: "保存" }));
    expect(saveWorkNodeDraft).toHaveBeenLastCalledWith(expect.objectContaining({ spec: expect.objectContaining({ employee: { id: "employee-a" }, model: "", prompt: "", agentRuntime: "", skills: [], mcp: [], subagents: [], allowSubagents: false, unitGate: "test", timeout: "45 min" }) }));
    await user.click(screen.getByRole("tab", { name: "源码" }));
    expect((screen.getByRole("textbox", { name: "编辑 WorkNode YAML" }) as HTMLTextAreaElement).value).toContain("id: employee-a");
  });

  it("雇佣定义显示员工配置，不能复制为内嵌或直接编辑指令", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([draftDefinition]);
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change");
    await screen.findByText("测试员工");
    expect(screen.queryByRole("radio", { name: "内嵌 Agent" })).toBeNull();
    expect(screen.queryByRole("button", { name: "创建内嵌副本" })).toBeNull();
    expect(screen.queryByRole("textbox", { name: "Prompt" })).toBeNull();
    expect(screen.getByRole("button", { name: "新建 Agent" })).toBeTruthy();
  });

  it("只读成员只能查看结构化表单与 YAML，不能编辑草稿", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "member", displayName: "Member", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_viewer" }] });
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([draftDefinition]);
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change");
    const name = await screen.findByRole("textbox", { name: "WorkNode 名称" }) as HTMLInputElement;
    expect(name.matches(":disabled")).toBe(true);
    expect(screen.queryByRole("button", { name: "更换" })).toBeNull();
    expect(screen.queryByRole("button", { name: "新建 Agent" })).toBeNull();
    expect(screen.queryByRole("dialog", { name: "选择雇佣 Agent" })).toBeNull();
    expect(screen.getByRole("tabpanel", { name: "节点定义" }).contains(name)).toBe(true);
    expect(screen.queryByRole("region", { name: "WorkNode 结构" })).toBeNull();
    expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
    await user.click(screen.getByRole("tab", { name: "源码" }));
    expect((screen.getByRole("textbox", { name: "编辑 WorkNode YAML" }) as HTMLTextAreaElement).disabled).toBe(true);
  });

  it("已发布的雇佣定义展示员工装配与执行指令只读透视，不展示可编辑 Prompt 输入框", async () => {
    const hired = { ...definition, releases: [{ ...definition.releases[0], spec: { ...definition.releases[0].spec, employee: { id: "employee-a" }, model: "", prompt: "", agentRuntime: "", skills: [], mcp: [] } }] };
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([hired]);
    mockCatalog(); renderWorkNodes("/w/platform-engineering/worknodes/implement-change");
    await waitFor(() => expect(screen.getAllByText("测试员工").length).toBeGreaterThan(0));
    expect(screen.queryByRole("button", { name: "更换" })).toBeNull();
    expect(screen.queryByRole("textbox", { name: "Prompt" })).toBeNull();
    expect(screen.getByRole("region", { name: "引用节点的执行定义" }).textContent).toContain("gateway/GPT-5");
    expect(screen.getByText("员工执行指令透视")).toBeTruthy();
    expect(screen.getByText("Implement the requested change.")).toBeTruthy();
    expect(screen.getByRole("link", { name: /前往员工主页维护/ }).getAttribute("href")).toBe("/w/platform-engineering/my-ai?section=employees&employee=employee-a");
  });

  it("节点定义、关联 Task Flow 与版本记录使用受控 Tabs 并支持切换", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([draftDefinition]);
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change");
    const defTab = await screen.findByRole("tab", { name: "节点定义" });
    await user.click(defTab); await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("tabpanel", { name: /关联 Task Flow/ })).toBeTruthy();
    await user.keyboard("{ArrowRight}");
    const releasesPanel = screen.getByRole("tabpanel", { name: /版本记录/ });
    expect(releasesPanel).toBeTruthy();
    expect(within(releasesPanel).getByText(/v2\.4\.1/)).toBeTruthy();
    await user.keyboard("{ArrowLeft}");
    await user.keyboard("{ArrowLeft}");
    expect(screen.getByRole("tabpanel", { name: "节点定义" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "更换" })).toBeTruthy();
    expect(screen.queryByRole("region", { name: "WorkNode 结构" })).toBeNull();
  });

  it.each(["zh-CN", "en"] as const)("%s WorkNode 编辑页保留单个 Agent 标题与 Employee 操作入口", async (language) => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([draftDefinition]);
    mockCatalog();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change", language);
    await screen.findByText("测试员工");
    const panel = screen.getByRole("tabpanel", { name: language === "en" ? "Node definition" : "节点定义" });
    expect(within(panel).getAllByRole("heading", { name: language === "en" ? "Primary Agent" : "主 Agent" })).toHaveLength(1);
    expect(within(panel).getByRole("button", { name: language === "en" ? "Create Agent" : "新建 Agent" })).toBeTruthy();
    expect(within(panel).queryByRole("textbox", { name: "Prompt" })).toBeNull();
    expect(screen.getAllByRole("button", { name: language === "en" ? "Save" : "保存" })).toHaveLength(1);
    expect(screen.queryByRole("separator")).toBeNull();
  });

  it("名称仅创建时输入，编辑只读且不覆盖历史展示文案", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([draftDefinition]);
    vi.mocked(saveWorkNodeDraft).mockResolvedValue(draftDefinition);
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change");
    const name = await screen.findByRole("textbox", { name: "WorkNode 名称" }) as HTMLInputElement;
    expect(name.readOnly).toBe(true);
    expect(name.disabled).toBe(false);
    expect(name.value).toBe("implement-change");
    expect(screen.queryByRole("textbox", { name: "显示名称" })).toBeNull();
    await user.type(name, "-renamed");
    expect(name.value).toBe("implement-change");
    await user.clear(screen.getByRole("textbox", { name: "单元门禁" }));
    await user.type(screen.getByRole("textbox", { name: "单元门禁" }), "regression");
    await user.click(screen.getByRole("button", { name: "保存" }));
    expect(saveWorkNodeDraft).toHaveBeenCalledWith(expect.objectContaining({ name: "implement-change", spec: expect.objectContaining({ title: "实现代码", unitGate: "regression" }) }));
  });

  it.each(["another-node", "", "[invalid"])("源码名称 %s 不得将编辑内容写到其他节点", async (sourceName) => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([draftDefinition]);
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change");
    await user.click(await screen.findByRole("tab", { name: "源码" }));
    const editor = screen.getByRole("textbox", { name: "编辑 WorkNode YAML" }) as HTMLTextAreaElement;
    const source = editor.value.replace("name: implement-change", `name: ${sourceName}`);
    await user.clear(editor);
    await user.paste(source);
    expect(screen.queryByRole("button", { name: "发布版本" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(importWorkNodeArtifact).not.toHaveBeenCalled());
    expect(saveWorkNodeDraft).not.toHaveBeenCalled();
    expect(editor.value).toBe(source);
    expect(screen.getByText(sourceName === "[invalid" ? /WorkNode Registry 操作失败/ : /请将 metadata.name 恢复为 implement-change/)).toBeTruthy();
  });

  it("provides a YAML view for a WorkNode Draft and imports that source through the revision fence", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([draftDefinition]);
    vi.mocked(importWorkNodeArtifact).mockResolvedValue({ definition: draftDefinition, suggestedVersion: "2.4.2", missingDependencies: [] });
    mockCatalog();
    const user = userEvent.setup();
    renderWorkNodes("/w/platform-engineering/worknodes/implement-change");

    await user.click(await screen.findByRole("tab", { name: "源码" }));
    const editor = screen.getByLabelText("编辑 WorkNode YAML") as HTMLTextAreaElement;
    expect(editor.value).toContain("kind: WorkNode");
    expect(editor.value).toContain("name: implement-change");
    await user.type(editor, "\n# source-only edit");
    expect(screen.getAllByRole("button", { name: "保存" })).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "保存" }));

    expect(importWorkNodeArtifact).toHaveBeenCalledWith("platform-engineering", expect.stringContaining("# source-only edit"), 2, { scope: "workspace_private" });
    expect(saveWorkNodeDraft).not.toHaveBeenCalled();
  });
});

function renderWorkNodes(initialEntry: string, language: ConsoleLanguage = "zh-CN") {
  localStorage.setItem("fusion-language", language);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <ConsolePreferencesProvider><QueryClientProvider client={client}>
      <AgentPageContextProvider><MemoryRouter initialEntries={[initialEntry]}><AssistantAuthoringProvider>
        <AgentBindingObserver />
        <Routes>
          <Route path="/w/:workspaceId/flows" element={<FlowsPage context="workflow" />} />
          <Route path="/w/:workspaceId/worknodes" element={<WorkNodesPage context="workflow" />} />
          <Route path="/w/:workspaceId/worknodes/:worknodeName" element={<WorkNodesDetailPage context="workflow" />} />
          <Route path="/w/:workspaceId/marketplace/worknodes" element={<WorkNodesPage context="marketplace" />} />
          <Route path="/w/:workspaceId/marketplace/worknodes/:worknodeName" element={<WorkNodesDetailPage context="marketplace" />} />
        </Routes>
      </AssistantAuthoringProvider></MemoryRouter></AgentPageContextProvider>
    </QueryClientProvider></ConsolePreferencesProvider>,
  );
}

function AgentBindingObserver() {
  const binding = useAgentDesignBinding();
  return <output data-testid="agent-design-binding">{binding ? `${binding.assetKind}:${binding.assetName}:r${binding.baseRevision}` : "unbound"}</output>;
}


it.each(["other-creator", undefined])("Member can edit a WorkNode created by %s but cannot delete it in list or detail", async createdBy => {
  vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "member", displayName: "Member", isAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_member" }] });
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([{ ...draftDefinition, createdBy, updatedBy: "last-editor" }]);
  mockCatalog();
  const user = userEvent.setup();
  renderWorkNodes("/w/platform-engineering/worknodes");
  await user.click(await screen.findByRole("button", { name: "实现代码 更多操作" }));
  expect(screen.getByRole("menuitem", { name: "删除 WorkNode 实现代码" }).getAttribute("aria-disabled")).toBe("true");
  await user.click(screen.getByRole("menuitem", { name: "编辑 实现代码" }));
  expect(await screen.findByRole("button", { name: "保存" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "更多操作" })).toBeNull();
  expect(screen.queryByRole("menuitem", { name: /删除/ })).toBeNull();
  expect(screen.queryByRole("button", { name: /删除 WorkNode/ })).toBeNull();
  expect(screen.getByLabelText("创建与编辑记录").textContent).toContain("last-editor");
  expect(deleteWorkNode).not.toHaveBeenCalled();
});

it("keeps WorkNode delete failure visible in the dialog and allows a successful retry", async () => {
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([definition]);
  vi.mocked(deleteWorkNode).mockRejectedValueOnce(Object.assign(new Error("conflict"), { status: 409, code: "revision_conflict" })).mockResolvedValueOnce();
  mockCatalog();
  const user = userEvent.setup();
  renderWorkNodes("/w/platform-engineering/worknodes");
  await user.click(await screen.findByRole("button", { name: "实现代码 更多操作" }));
  await user.click(screen.getByRole("menuitem", { name: "删除 WorkNode 实现代码" }));
  await user.click(screen.getByRole("button", { name: "确认删除" }));
  const dialog = screen.getByRole("dialog");
  expect((await within(dialog).findByRole("alert")).textContent).toBe("资源已更新，请刷新后重试。");
  expect(screen.getAllByRole("alert")).toHaveLength(1);
  expect(within(dialog).getByRole("button", { name: "刷新列表" })).toBeTruthy();
  await user.click(within(dialog).getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(deleteWorkNode).toHaveBeenCalledTimes(2);
});

it("opens real Flow references from unified node cards and detail workbench tabs", async () => {
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([{ ...definition, workspaceId: "platform-engineering" }]);
  vi.mocked(listFlowDefinitions).mockResolvedValue([{
    workspaceId: "platform-engineering", name: "delivery", scope: "workspace_private", releases: [], tags: {}, tagRevision: 0,
    draft: { revision: 3, updatedAt: "2026-11-09T00:00:00Z", spec: { title: "交付流程", worknodes: [{ id: "implement", title: "实现", template: { name: "implement-change" } }] } },
  }]);
  mockCatalog();
  const user = userEvent.setup();
  const listView = renderWorkNodes("/w/platform-engineering/worknodes");
  const refBadgeLink = await screen.findByRole("link", { name: "被 1 个 Flow 引用" });
  expect(refBadgeLink.getAttribute("href")).toBe("/w/platform-engineering/worknodes/implement-change?tab=flows");
  listView.unmount();

  renderWorkNodes("/w/platform-engineering/worknodes/implement-change");
  await user.click(await screen.findByRole("tab", { name: /关联 Task Flow \(1\)/ }));
  const flowLink = await screen.findByRole("link", { name: /交付流程/ });
  expect(flowLink.getAttribute("href")).toBe("/w/platform-engineering/flows/delivery?node=implement");
  expect(listFlowDefinitions).toHaveBeenCalledWith("platform-engineering");
});

it("renders a back link to the originating Flow when navigated from Flow Inspector", async () => {
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([definition]);
  mockCatalog();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <ConsolePreferencesProvider><QueryClientProvider client={client}>
      <AgentPageContextProvider><MemoryRouter initialEntries={[{ pathname: "/w/platform-engineering/worknodes/implement-change", state: { flowReturn: { workspaceId: "platform-engineering", flowId: "delivery", flowTitle: "交付流程", href: "/w/platform-engineering/flows/delivery?node=implement", nodeId: "implement" } } }]}><AssistantAuthoringProvider>
        <Routes>
          <Route path="/w/:workspaceId/worknodes/:worknodeName" element={<WorkNodesDetailPage context="workflow" />} />
        </Routes>
      </AssistantAuthoringProvider></MemoryRouter></AgentPageContextProvider>
    </QueryClientProvider></ConsolePreferencesProvider>,
  );
  const backToFlow = await screen.findByRole("link", { name: "返回 Flow · 交付流程" });
  expect(backToFlow.getAttribute("href")).toBe("/w/platform-engineering/flows/delivery?node=implement");
});

it("treats auto-saved 0.0.0-save snapshot WorkNodes as saved read-only detail and resolves actor UUIDs", async () => {
  const digest = "bc98022519b42ee076e8528fc5a14e5b05050b4e172625163f5f3e6a957fb6a94";
  const adminUUID = "4d5f4d4c-ab15-4c22-84f2-ddfe9ddae4a4";
  const syncedSpec = { ...definition.releases[0].spec, employee: { id: "employee-a" }, model: "", prompt: "", agentRuntime: "", skills: [], mcp: [] };
  vi.mocked(listWorkspaceMemberDirectory).mockResolvedValue([
    { userId: adminUUID, displayName: "harness-admin", kind: "human", status: "active" },
  ]);
  const savedNode: WorkNodeDefinition = {
    name: "qa-verify-node",
    workspaceId: "platform-engineering",
    scope: "workspace_private",
    createdBy: adminUUID,
    updatedBy: adminUUID,
    updatedAt: "2026-11-23T09:00:00Z",
    draft: { revision: 1, updatedAt: "2026-11-23T09:00:00Z", spec: syncedSpec },
    releases: [{ version: `0.0.0-save.h${digest}`, digest, publishedAt: "2026-11-23T09:00:00Z", notes: "保存内容快照", spec: syncedSpec }],
    tags: { latest: `0.0.0-save.h${digest}` },
    tagRevision: 1,
  };
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([savedNode]);
  mockCatalog();
  const user = userEvent.setup();
  const listView = renderWorkNodes("/w/platform-engineering/worknodes");
  const card = (await screen.findByText("实现代码")).closest('[data-slot="worknode-catalog-card"]') as HTMLElement;
  expect(await within(card).findByText("harness-admin")).toBeTruthy();
  expect(card.textContent).not.toContain("0.0.0-save");
  expect(card.textContent).not.toContain(adminUUID);
  expect(within(card).queryByText("草稿")).toBeNull();
  listView.unmount();

  renderWorkNodes("/w/platform-engineering/worknodes/qa-verify-node");
  await waitFor(() => expect(screen.getByText("员工执行指令透视")).toBeTruthy());
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  expect(screen.queryByText(/0\.0\.0-save/)).toBeNull();
  expect(screen.queryByText("草稿")).toBeNull();
  expect(screen.getAllByText("harness-admin")).toHaveLength(2);
  await user.click(screen.getByRole("tab", { name: /版本记录/ }));
  expect(await screen.findByText("快照 #bc980225")).toBeTruthy();
});

it("redirects /worknodes/new to the reusable node creation view instead of showing not found", async () => {
  mockCatalog();
  renderWorkNodes("/w/platform-engineering/worknodes/new");
  await waitFor(() => expect(screen.queryByText("没有找到这个 WorkNode")).toBeNull());
  expect(await screen.findByRole("heading", { name: /新建 WorkNode|创建 WorkNode|WorkNode/ })).toBeTruthy();
});

it("skips getEmployeeWorkNodeDefinition on catalog cards when the referenced employee is retired", async () => {
  mockCatalog();
  vi.mocked(colleagueApi.list).mockResolvedValue({
    items: [{ id: "employee-retired", ownerUserId: "admin", name: "已退休员工", kind: "specialist", responsibility: "历史工作职责", revision: 1, lifecycle: "retired", status: "ready", reasons: [], configuration: { responsibility: "历史工作职责", instructions: "", capabilities: [] } }],
    page: 1,
    size: 100,
    total: 1,
  });
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([{
    name: "retired-employee-node",
    workspaceId: "platform-engineering",
    scope: "workspace_private",
    releases: [{
      version: "1.0.0",
      digest: "a".repeat(64),
      publishedAt: "2026-08-11T00:00:00Z",
      notes: "Retired employee node",
      spec: { ...definition.releases[0].spec, title: "已退休节点", employee: { id: "employee-retired" }, prompt: "", model: "", agentRuntime: "", skills: [], mcp: [] },
    }],
    tags: { latest: "1.0.0" },
    tagRevision: 1,
  }]);
  renderWorkNodes("/w/platform-engineering/worknodes");
  expect(await screen.findByText("已退休节点")).toBeTruthy();
  await waitFor(() => expect(colleagueApi.list).toHaveBeenCalled());
  expect(getEmployeeWorkNodeDefinition).not.toHaveBeenCalled();
});
