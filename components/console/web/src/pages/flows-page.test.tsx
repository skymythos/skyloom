// @vitest-environment jsdom

import { parse } from "yaml";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { MarketplaceAsset, WorkNodeDefinition } from "../lib/types";
import { deleteFlowDefinition, applyFlowDesignChanges, extractFlowWorkNode, getCurrentIdentity, getEmployeeWorkNodeDefinition, getFlowDefinition, importFlowArtifact, listFlowDefinitions, listMarketplaceAssets, listWorkNodeDefinitions, type FlowDefinitionView } from "../lib/http-api";
import { listWorkspaceMemberDirectory } from "../lib/workspace-access";
import { FlowDetailPage, FlowsPage } from "./flows-page";
import { AgentPageContextProvider, useAgentDesignBinding } from "../components/agent-page-context";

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
vi.mock("../lib/http-api", () => ({ applyFlowDesignChanges: vi.fn(), deleteFlowDefinition: vi.fn(), extractFlowWorkNode: vi.fn(), getChatConversation: vi.fn(), getCurrentIdentity: vi.fn().mockResolvedValue({ userId: "admin", displayName: "Admin", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_admin" }] }), getFlowDefinition: vi.fn(), getEmployeeWorkNodeDefinition: vi.fn(), importFlowArtifact: vi.fn(), listFlowDefinitions: vi.fn(), listAvailableModels: vi.fn().mockResolvedValue([]), listAgentRuntimeCatalog: vi.fn().mockResolvedValue([]), listCapabilities: vi.fn().mockResolvedValue([]), listMarketplaceAssets: vi.fn(), listWorkNodeDefinitions: vi.fn(), sendChatMessage: vi.fn() }));
vi.mock("../lib/colleague-api", () => ({ colleagueApi: { list: vi.fn().mockResolvedValue({ items: [], total: 0 }) } }));
vi.mock("../lib/workspace-access", () => ({ listWorkspaceMemberDirectory: vi.fn().mockResolvedValue([]) }));

const definitions: WorkNodeDefinition[] = [
  worknode("understand-requirement", "理解需求", "1.2.0"),
  worknode("implement-change", "实现代码", "2.4.1"),
  worknode("independent-review", "独立审查", "1.8.0"),
  worknode("prepare-delivery", "整理交付", "1.3.2"),
];

const platformFlows: FlowDefinitionView[] = [
  flow("feature-delivery", "Feature Delivery", false, "2026-08-11T00:18:00Z"),
  flow("incident-fix", "Incident Fix", true, "2026-08-12T01:20:00Z"),
  flow("dependency-upgrade", "Dependency Upgrade", true, "2026-08-13T02:30:00Z"),
];

beforeEach(() => {
  vi.mocked(importFlowArtifact).mockReset();
  vi.mocked(deleteFlowDefinition).mockReset();
  vi.mocked(listFlowDefinitions).mockResolvedValue(platformFlows);
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(getFlowDefinition).mockImplementation(async (_workspaceId, name) => {
    const value = platformFlows.find((item) => item.name === name);
    if (!value) throw new Error("not found");
    return value;
  });
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue(definitions);
});

afterEach(() => {
  cleanup();
  window.localStorage.clear();
  vi.clearAllMocks();
});

describe("Flow list and detail navigation", () => {
  it("uses one catalog heading and description and handles an invalid legacy update date", async () => {
    vi.mocked(listFlowDefinitions).mockResolvedValue([{ ...platformFlows[1], updatedAt: "invalid" }]);
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows");
    const grid = await screen.findByText("Incident Fix");
    const card = grid.closest('[data-slot="flow-catalog-card"]') as HTMLElement;
    expect(card).toBeTruthy();
    expect(card.textContent).not.toContain("Invalid Date");
    expect(within(card).getByText("—")).toBeTruthy();
    expect(screen.getAllByText("编排 Task Node，定义任务的执行流程。")).toHaveLength(1);
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(card.closest('[data-slot="page-column"]')).toBeNull();
    expect(document.querySelector('[data-slot="page-count"]')).toBeNull();
    await user.click(screen.getByRole("radio", { name: "列表" }));
    const table = await screen.findByRole("table", { name: "Flow 模板" });
    expect(within(table).getByText("—")).toBeTruthy();
  });

  it("keeps Flow detail actions in the standard header without a knowledge-quality shortcut", async () => {
    renderFlows("/w/platform-engineering/flows/feature-delivery");
    const edit = await screen.findByRole("link", { name: "编辑" });
    expect(edit.getAttribute("data-variant")).toBe("outline");
    expect(edit.getAttribute("data-size")).toBe("default");
    expect(document.querySelector('a[href*="knowledge/quality"]')).toBeNull();
    expect(document.querySelector('[data-slot="page-frame"]')?.classList.contains("pb-5")).toBe(true);
  });

  it("shows the server creator and latest editor in table view and compact editor on cards", async () => {
    vi.mocked(listFlowDefinitions).mockResolvedValue([{ ...platformFlows[0], createdBy: "flow-creator", updatedBy: "flow-editor" }]);
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows");
    await screen.findByText("flow-editor");
    expect(screen.queryByRole("link", { name: "详情" })).toBeNull();
    await user.click(screen.getByRole("radio", { name: "列表" }));
    await screen.findByText("flow-creator");
    expect(screen.getByText("创建者")).toBeTruthy();
    expect(screen.getByText("最近编辑者")).toBeTruthy();
  });

  it("distinguishes public definitions with the same name and checks maintenance in their source workspace", async () => {
    const local = { ...platformFlows[1], workspaceId: "platform-engineering" };
    const remote: FlowDefinitionView = { ...local, workspaceId: "source-workspace", scope: "public", draft: { ...local.draft!, spec: { ...local.draft!.spec, title: "Public shadow" } } };
    vi.mocked(listFlowDefinitions).mockResolvedValue([local, remote]);
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows");
    expect((await screen.findByRole("link", { name: "通过名称查看 Public shadow 详情" })).getAttribute("href")).toBe("/w/platform-engineering/flows/incident-fix?sourceWorkspaceId=source-workspace");
    expect(screen.queryByRole("button", { name: "Public shadow 更多操作" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Incident Fix 更多操作" }));
    expect(screen.getByRole("menuitem", { name: "编辑 Incident Fix" })).toBeTruthy();
    expect(document.querySelectorAll('[data-slot="flow-catalog-card"]')).toHaveLength(2);
  });

  it("loads a foreign public definition through the current workspace catalog and keeps it read-only", async () => {
    const local = platformFlows[1];
    const remote: FlowDefinitionView = { ...local, workspaceId: "source-workspace", scope: "public", draft: undefined, releases: [{ ...local.releases[0], spec: { ...local.releases[0].spec, title: "Public source flow" } }] };
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "reader", displayName: "Reader", isAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_member" }] });
    vi.mocked(listFlowDefinitions).mockImplementation(async workspaceId => {
      if (workspaceId !== "platform-engineering") throw new Error("Forbidden source workspace");
      return [local, remote];
    });
    vi.mocked(getFlowDefinition).mockRejectedValue(new Error("Get is not available to foreign readers"));
    renderFlows("/w/platform-engineering/flows/incident-fix?sourceWorkspaceId=source-workspace&mode=edit");
    await screen.findByRole("heading", { name: "Public source flow" });
    expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
    expect(screen.queryByRole("link", { name: "编辑" })).toBeNull();
    expect(importFlowArtifact).not.toHaveBeenCalled();
    expect(getFlowDefinition).not.toHaveBeenCalled();
    expect(listFlowDefinitions).toHaveBeenCalledWith("platform-engineering");
    expect(screen.getByRole("link", { name: "返回列表" }).getAttribute("href")).toBe("/w/platform-engineering/flows");
  });

  it("reports an ambiguous public name and links back to the source list", async () => {
    vi.mocked(listFlowDefinitions).mockResolvedValue(["a", "b"].map(workspaceId => ({ ...platformFlows[1], name: "shared", workspaceId, scope: "public" })));
    renderFlows("/w/platform-engineering/flows/shared");
    expect(await screen.findByText("存在多个同名公开资源，请返回列表选择来源工作空间。")).toBeTruthy();
    expect(screen.getByRole("link", { name: "返回 Flows" }).getAttribute("href")).toBe("/w/platform-engineering/flows");
  });

  it("prefers a local definition over public sources with the same name", async () => {
    const local = platformFlows[1];
    vi.mocked(listFlowDefinitions).mockResolvedValue([...(["a", "b"].map(workspaceId => ({ ...local, workspaceId, scope: "public" as const, draft: undefined }))), local]);
    renderFlows("/w/platform-engineering/flows/incident-fix?mode=edit");
    await screen.findByRole("button", { name: "保存" });
    expect(getFlowDefinition).not.toHaveBeenCalled();
  });

  it("uses a unique public source when there is no local definition", async () => {
    vi.mocked(listFlowDefinitions).mockResolvedValue([{ ...platformFlows[1], workspaceId: "source-workspace", scope: "public", draft: undefined }]);
    renderFlows("/w/platform-engineering/flows/incident-fix?mode=edit");
    await screen.findByRole("heading", { name: "Incident Fix" });
    expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
    expect(getFlowDefinition).not.toHaveBeenCalled();
  });

  it("presents unified Flow and Task Node tabs with adaptive cards and run actions", async () => {
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows");

    expect(await screen.findByRole("heading", { name: "Task Flow" })).toBeTruthy();
    expect(await screen.findAllByRole("link", { name: /发起任务/ })).toHaveLength(3);
    expect(document.querySelectorAll('[data-slot="flow-catalog-card"]')).toHaveLength(3);
    expect(screen.queryByRole("link", { name: "工作区知识质量" })).toBeNull();
    expect((await screen.findByRole("button", { name: "新建 Flow Template" })).getAttribute("data-size")).toBe("default");
    expect(screen.getByRole("tab", { name: "流程编排" }).getAttribute("aria-selected")).toBe("true");
    await user.click(screen.getByRole("tab", { name: /可复用节点库/ }));
    expect(await screen.findByRole("button", { name: "新建 WorkNode" })).toBeTruthy();
    expect(document.querySelectorAll('[data-slot="worknode-catalog-card"]')).toHaveLength(4);
  });

  it("keeps the explicit workflow context when a legacy Marketplace query is present", async () => {
    renderFlows("/w/platform-engineering/flows?from=marketplace");

    expect(await screen.findByRole("heading", { name: "Task Flow" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "返回能力市场" })).toBeNull();
    expect((await screen.findByRole("link", { name: "通过名称查看 Feature Delivery 详情" })).getAttribute("href")).toBe("/w/platform-engineering/flows/feature-delivery");
  });

  it("keeps Marketplace context through the Flow registry list", async () => {
    renderFlows("/w/platform-engineering/marketplace/flows");

    expect(await screen.findByRole("heading", { name: "Flow 模板" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "返回能力市场" }).getAttribute("href")).toBe("/w/platform-engineering/marketplace?type=flow");
    expect((await screen.findByRole("link", { name: "通过名称查看 Feature Delivery 详情" })).getAttribute("href")).toBe("/w/platform-engineering/marketplace/flows/feature-delivery");
  });

  it("uses the dedicated Marketplace Flow detail route for return and edit navigation", async () => {
    renderFlows("/w/platform-engineering/marketplace/flows/feature-delivery");

    expect(await screen.findByRole("heading", { name: "Feature Delivery" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "返回列表" }).getAttribute("href")).toBe("/w/platform-engineering/marketplace?type=flow");
    expect(screen.getByRole("link", { name: "编辑" }).getAttribute("href")).toBe("/w/platform-engineering/marketplace/flows/feature-delivery?mode=edit");
  });

  it("keeps standalone Flow detail return and edit navigation outside Marketplace", async () => {
    renderFlows("/w/platform-engineering/flows/feature-delivery?from=marketplace");

    expect(await screen.findByRole("heading", { name: "Feature Delivery" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "返回列表" }).getAttribute("href")).toBe("/w/platform-engineering/flows");
    expect(screen.getByRole("link", { name: "编辑" }).getAttribute("href")).toBe("/w/platform-engineering/flows/feature-delivery?mode=edit");
  });

  it("keeps Flow import and mutations hidden from Workspace viewers", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "viewer", displayName: "Viewer", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_viewer" }] });
    renderFlows("/w/platform-engineering/flows");
    expect(await screen.findByRole("link", { name: "通过名称查看 Feature Delivery 详情" })).toBeTruthy();
    expect(screen.queryByLabelText("导入 Flow YAML")).toBeNull();
    expect(screen.queryByRole("button", { name: "Feature Delivery 更多操作" })).toBeNull();
    expect(screen.queryByRole("button", { name: "发布 Feature Delivery" })).toBeNull();
    expect(screen.queryByRole("button", { name: /删除 Task Flow/ })).toBeNull();
  });

  it("does not allow a Workspace viewer to force Flow edit mode through the URL", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "viewer", displayName: "Viewer", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_viewer" }] });
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue(definitions);
    renderFlows("/w/platform-engineering/flows/feature-delivery?mode=edit");
    expect(await screen.findByRole("heading", { name: "Feature Delivery" })).toBeTruthy();
    expect(screen.queryByLabelText("编辑 Flow YAML")).toBeNull();
    expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
    expect(screen.getByTestId("agent-design-binding").textContent).toBe("unbound");
  });

  it("registers the editable Flow Draft with the shell Agent Bot", async () => {
    renderFlows("/w/platform-engineering/flows/incident-fix?mode=edit");
    await waitFor(() => expect(screen.getByTestId("agent-design-binding").textContent).toBe("flow:incident-fix:r1"));
  });

  it("fills the detail viewport with one continuous Flow design surface", async () => {
    const { container } = renderFlows("/w/platform-engineering/flows/incident-fix?mode=edit");

    await screen.findByLabelText("Flow DAG 编辑画布");
    const page = container.querySelector('[data-slot="page-frame"]');
    const workbench = container.querySelector('[data-slot="flow-design-workbench"]');
    const content = container.querySelector('[data-slot="flow-design-content"]');
    const dagWorkspace = screen.getByLabelText("Flow DAG 编辑画布").parentElement;

    expect(page?.className).toMatch(/\bflex\b/);
    expect(page?.className).toMatch(/\bh-full\b/);
    expect(page?.className).toMatch(/\bmin-h-0\b/);
    expect(workbench?.className).toMatch(/\bflex-1\b/);
    expect(workbench?.className).toMatch(/\bmin-h-0\b/);
    expect(workbench?.className).not.toMatch(/rounded-2xl|shadow-/);
    expect(content?.className).toMatch(/\bflex-1\b/);
    expect(content?.className).toMatch(/\bmin-h-0\b/);
    expect(dagWorkspace?.className).toMatch(/\bw-full\b/);
    expect(dagWorkspace?.className).toMatch(/\bsize-full\b/);
    const separator = screen.getByRole("separator", { name: "调整 DAG 与节点详情宽度" });
    expect(separator.getAttribute("aria-valuemin")).toBe("60");
    expect(separator.getAttribute("aria-valuenow")).toBe("60");
  });

  it("preserves edits made while a Workspace member Flow save is in flight", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "member", displayName: "Member", isAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_member" }] });
    const user = userEvent.setup();
    const initial = platformFlows.find((item) => item.name === "incident-fix")!;
    const saved: FlowDefinitionView = { ...initial, draft: { ...initial.draft!, revision: 2 } };
    let finish!: (result: Awaited<ReturnType<typeof importFlowArtifact>>) => void;
    vi.mocked(importFlowArtifact).mockImplementationOnce(() => new Promise((resolve) => { finish = resolve; }));
    renderFlows("/w/platform-engineering/flows/incident-fix?mode=edit");
    await user.click(await screen.findByRole("tab", { name: "源码" }));
    const editor = screen.getByRole("textbox", { name: "编辑 Flow YAML" }) as HTMLTextAreaElement;
    const submitted = `${editor.value}\n# submitted`;
    fireEvent.change(editor, { target: { value: submitted } });
    await user.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(importFlowArtifact).toHaveBeenCalledTimes(1));
    const later = `${submitted}\n# keep typing during save`;
    fireEvent.change(editor, { target: { value: later } });
    vi.mocked(listFlowDefinitions).mockResolvedValue([saved]);
    finish({ definition: saved, suggestedVersion: "1.0.1", missingDependencies: [] });
    await waitFor(() => expect(screen.getByRole("button", { name: "保存" }).hasAttribute("disabled")).toBe(false));
    expect(editor.value).toBe(later);
  });

  it("loads an imported Flow YAML locally and creates only after explicit confirmation", async () => {
    const created = { scope: "workspace_private" as const, workspaceId: "platform-engineering", name: "backend-tdd", draft: { revision: 1, suggestedVersion: "1.0.0", updatedAt: "2026-08-16T00:00:00Z", spec: { title: "后台 TDD", worknodes: [] } }, releases: [], tags: {}, tagRevision: 0 };
    vi.mocked(importFlowArtifact).mockImplementation(async () => {
      vi.mocked(listFlowDefinitions).mockResolvedValue([created]);
      return { definition: created, suggestedVersion: "1.0.0", missingDependencies: ["WorkNode backend-requirement-analysis@1.0.0#abc"] };
    });
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows");
    const yaml = 'apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: backend-tdd\nspec:\n  title: 后台 TDD\n  worknodes: []\n';
    const file = new File([yaml], "backend-tdd.yaml", { type: "application/yaml" });
    Object.defineProperty(file, "text", { value: () => Promise.resolve(yaml) });

    await user.click(await screen.findByRole("button", { name: "新建 Flow Template" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    await user.click(await screen.findByRole("tab", { name: "表单自己创建" }));
    await user.upload(screen.getByLabelText("导入 Flow YAML"), file);
    expect((await screen.findByLabelText("Flow ID") as HTMLInputElement).value).toBe("backend-tdd");
    expect(importFlowArtifact).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "创建并编辑" }));
    await waitFor(() => expect(importFlowArtifact).toHaveBeenCalledWith("platform-engineering", expect.stringContaining("name: backend-tdd"), 0, { scope: "workspace_private" }));
    expect(await screen.findByText(/以下依赖不可用/)).toBeTruthy();
  });

  it("allows a Workspace member to create an empty Flow and enter the editor", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "member", displayName: "Member", isAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_member" }] });
    const created = flow("incident-response", "故障响应", true);
    vi.mocked(importFlowArtifact).mockImplementation(async () => {
      vi.mocked(listFlowDefinitions).mockResolvedValue([created]);
      return { definition: created, suggestedVersion: "0.1.0", missingDependencies: [] };
    });
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows");

    await user.click(await screen.findByRole("button", { name: "新建 Flow Template" }));
    await user.click(await screen.findByRole("tab", { name: "表单自己创建" }));
    await user.type(screen.getByLabelText("Flow ID"), "incident-response");
    await user.type(screen.getByLabelText("Flow 名称"), "故障响应");
    expect(importFlowArtifact).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "创建并编辑" }));

    await waitFor(() => expect(importFlowArtifact).toHaveBeenCalledWith("platform-engineering", expect.stringContaining("worknodes: []"), 0, { scope: "workspace_private" }));
  });

  it("opens a platform-maintained Flow in a read-only deep-linked detail", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue(definitions);
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows");

    expect(screen.getByLabelText("搜索 Flow")).toBeTruthy();
    await screen.findByText("Feature Delivery");
    expect(screen.queryByRole("navigation", { name: /分页/ })).toBeNull();
    expect(screen.queryByText("临时 Flow 可从 Task 详情固化 · 可管理已有 Flow")).toBeNull();
    expect(screen.queryByRole("button", { name: /创建 Flow/ })).toBeNull();
    expect(document.querySelectorAll('[data-slot="flow-catalog-card"]')).toHaveLength(3);
    await user.click(screen.getByRole("radio", { name: "列表" }));
    expect(screen.getByRole("table", { name: "Flow 模板" })).toBeTruthy();
    expect(screen.getAllByRole("row")).toHaveLength(4);
    const detailPath = "/w/platform-engineering/flows/feature-delivery";
    expect(screen.getByRole("link", { name: "通过名称查看 Feature Delivery 详情" }).getAttribute("href")).toBe(detailPath);
    expect(screen.getByRole("link", { name: "查看 Feature Delivery 详情" }).getAttribute("href")).toBe(detailPath);
    expect(screen.getByRole("button", { name: "Feature Delivery 更多操作" })).toBeTruthy();
    await user.click(screen.getByRole("link", { name: "通过名称查看 Feature Delivery 详情" }));

    expect(await screen.findByRole("heading", { name: "Feature Delivery" })).toBeTruthy();
    expect(screen.queryByLabelText("Flow YAML 定义")).toBeNull();
    await user.click(screen.getByRole("tab", { name: "源码" }));
    expect(screen.getByLabelText("Flow YAML 定义").tagName).toBe("PRE");
    expect(screen.queryByRole("button", { name: /保存草稿|Format|创建 Flow/ })).toBeNull();
    expect(screen.getByRole("link", { name: /返回列表/ }).getAttribute("href")).toBe("/w/platform-engineering/flows");
  });

  it("opens the same detail from the Flow name", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue(definitions);
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows");

    await user.click(await screen.findByRole("link", { name: "通过名称查看 Incident Fix 详情" }));

    expect(await screen.findByRole("heading", { name: "Incident Fix" })).toBeTruthy();
    expect(screen.queryByLabelText("Flow YAML 定义")).toBeNull();
  });

  it("renders imported Flow semantics as YAML and resolves WorkNodes imported later", async () => {
    const templates = [
      ["backend-requirement-analysis", "6ed5b70c80e28ae53be9b494496d832833f46c186e841cf5381afd1b42c52bb0"],
      ["backend-tdd-implementation", "125a7791194ade66ebf405578e8b152c9a5dae72267b175b674c257dd6d2dd94"],
      ["backend-independent-review", "8e594010a35b765f22b0bfcbbf62a52b6195d1b29ae4c200a6e4a5a28c14112d"],
      ["backend-e2e-verification", "fd53ce28143fd1a54ed742857a8b955dc6c84ca02023a582fd8fb119bde499d9"],
      ["backend-delivery", "d3583833c4ffff557ee7d6075ff8b32b7244ab199e816ae9b722310883f95108"],
    ] as const;
    vi.mocked(listFlowDefinitions).mockResolvedValue([{
      scope: "workspace_private",
      workspaceId: "platform-engineering",
      name: "backend-tdd",
      draft: {
        revision: 1,
        suggestedVersion: "1.0.0",
        updatedAt: "2026-08-16T15:28:58Z",
        spec: {
          title: "后台 TDD 开发",
          description: "同一实现 WorkNode 内完成红绿重构。",
          worknodes: templates.map(([name, digest], index) => ({
            id: ["scope", "implement", "review", "backend-e2e", "delivery"][index],
            title: name,
            kind: "template",
            template: { name, version: "1.0.0", digest },
            prompt: `Run ${name}`,
            model: "task-default",
            agentRuntime: "codex",
            dependsOn: index === 0 ? undefined : [["scope", "implement", "review", "backend-e2e"][index - 1]],
            inputs: [],
            outputs: ["evidence"],
            skills: [],
            mcp: [],
          })),
        },
      },
      releases: [],
      tags: {},
      tagRevision: 0,
    } as unknown as FlowDefinitionView]);
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue(templates.map(([name, digest]) => ({
      ...worknode(name, name, "1.0.0"),
      releases: [{ ...worknode(name, name, "1.0.0").releases[0], digest }],
    })));
    const user = userEvent.setup();

    renderFlows("/w/platform-engineering/flows/backend-tdd");

    expect(await screen.findByRole("heading", { name: "后台 TDD 开发" })).toBeTruthy();
    expect(await screen.findByLabelText("Flow DAG 编辑画布")).toBeTruthy();
    expect(screen.getByLabelText("WorkNode 检查器")).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "源码" }));
    const yaml = screen.getByLabelText("Flow YAML 定义").textContent ?? "";
    expect(yaml).toContain("apiVersion: fusion.io/v1alpha1");
    expect(yaml).toContain("kind: Flow");
    expect(yaml).toContain("name: backend-tdd");
    expect(yaml).not.toContain("version: 1.0.0");
    expect(yaml).toContain("name: backend-tdd-implementation");
    for (const [, digest] of templates) expect(yaml).toContain(`digest: ${digest}`);
    expect(yaml).not.toContain("agentRuntime:");
    expect(yaml).not.toContain("skills:");
  });

  it("opens a Registry Flow Release as an editable Draft clone", async () => {
    const published: FlowDefinitionView = {
      scope: "workspace_private",
      workspaceId: "platform-engineering",
      name: "payment-remediation",
      releases: [{ version: "1.2.3", digest: "a".repeat(64), publishedAt: "2026-08-16T00:00:00Z", notes: "published", spec: { title: "Payment remediation", worknodes: [{ id: "review", title: "Review", kind: "template", template: { name: "independent-review", version: "latest" }, model: "task-default", outputs: ["review"] }] } }],
      tags: { latest: "1.2.3" },
      tagRevision: 1,
    };
    vi.mocked(listFlowDefinitions).mockResolvedValue([published]);
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue(definitions);
    vi.mocked(importFlowArtifact).mockResolvedValue({ definition: { ...published, draft: { revision: 1, baseVersion: "1.2.3", suggestedVersion: "1.2.4", updatedAt: "2026-08-17T00:00:00Z", spec: published.releases[0].spec } }, suggestedVersion: "1.2.4", missingDependencies: [] });
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows/payment-remediation");

    expect(await screen.findByLabelText("Flow DAG 编辑画布")).toBeTruthy();
    await user.click(await screen.findByRole("link", { name: "编辑" }));
    await user.click(await screen.findByRole("tab", { name: "源码" }));
    const editor = await screen.findByLabelText("编辑 Flow YAML");
    expect((editor as HTMLTextAreaElement).value).not.toContain("version: 1.2.4");
    expect((editor as HTMLTextAreaElement).value).not.toContain("version: latest");
    await user.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(importFlowArtifact).toHaveBeenCalledWith("platform-engineering", expect.stringContaining("name: payment-remediation"), 0, { expectedName: "payment-remediation", scope: "workspace_private" }));
    expect(await screen.findByText("已保存")).toBeTruthy();
  });

  it("keeps Registry Flow editing hidden from Workspace viewers", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "viewer", displayName: "Viewer", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_viewer" }] });
    vi.mocked(listFlowDefinitions).mockResolvedValue([{
      scope: "workspace_private",
      workspaceId: "platform-engineering",
      name: "private-flow",
      releases: [{ version: "1.0.0", digest: "a".repeat(64), publishedAt: "2026-08-16T00:00:00Z", notes: "published", spec: { title: "Private flow", worknodes: [{ id: "run", title: "Run", kind: "generated", prompt: "Run", model: "task-default", outputs: ["result"] }] } }],
      tags: { latest: "1.0.0" },
      tagRevision: 1,
    }]);
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([]);
    renderFlows("/w/platform-engineering/flows/private-flow?mode=edit");

    expect(await screen.findByRole("heading", { name: "Private flow" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "编辑" })).toBeNull();
    expect(screen.queryByLabelText("编辑 Flow YAML")).toBeNull();
    expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  });

  it("edits an existing Flow and saves it as a server Draft", async () => {
    const savedDefinition = { ...platformFlows[0], draft: { revision: 1, updatedAt: "2026-11-05T00:00:00Z", spec: platformFlows[0].releases[0].spec } };
    vi.mocked(importFlowArtifact).mockImplementation(async () => {
      vi.mocked(listFlowDefinitions).mockResolvedValue([savedDefinition]);
      return { definition: savedDefinition, suggestedVersion: "1.0.1", missingDependencies: [] };
    });
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows");

    await user.click(await screen.findByRole("button", { name: "Feature Delivery 更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "编辑 Feature Delivery" }));
    await user.click(await screen.findByRole("tab", { name: "源码" }));
    const editor = await screen.findByLabelText("编辑 Flow YAML");
    expect(editor.tagName).toBe("TEXTAREA");
    await user.type(editor, "\n# server draft");
    await user.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(importFlowArtifact).toHaveBeenCalledWith("platform-engineering", expect.stringContaining("# server draft"), 0, { expectedName: "feature-delivery", scope: "workspace_private" }));
    expect(await screen.findByText("已保存")).toBeTruthy();
  });

  it("references the current WorkNode and exposes governed editing through the shell Agent Bot", async () => {
    const selected = definitions[0];
    const employeeId = "employee-requirements";
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([{
      ...selected,
      releases: selected.releases.map(release => ({ ...release, spec: { ...release.spec, employee: { id: employeeId }, model: "", agentRuntime: "", prompt: "" } })),
    }]);
    vi.mocked(getEmployeeWorkNodeDefinition).mockResolvedValue({ employeeId, displayName: "需求员工", spec: selected.releases[0].spec });
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows/incident-fix?mode=edit");

    await user.click(await screen.findByRole("button", { name: "添加节点" }));
    await user.click(screen.getByRole("menuitem", { name: /引用已有 Task Node/ }));
    expect(screen.getByText(/引用 Task Node 当前保存/)).toBeTruthy();
    expect(screen.queryByText(/不支持浮动/)).toBeNull();
    await user.click(screen.getByText("理解需求"));
    await user.click(screen.getByRole("button", { name: /^引用$/ }));
    expect(await within(screen.getByRole("complementary")).findByText("需求员工")).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "源码" }));
    const source = (screen.getByLabelText("编辑 Flow YAML") as HTMLTextAreaElement).value;
    expect(source).not.toContain("version: latest");
    expect(source).not.toContain("digest:");
    const inserted = parse(source).spec.worknodes.at(-1);
    expect(inserted.template).toEqual({ name: selected.name });
    for (const key of ["employee", "model", "prompt", "agentRuntime", "skills", "mcp"]) expect(inserted).not.toHaveProperty(key);

    expect(screen.getByTestId("agent-design-binding").textContent).toBe("flow:incident-fix:r1");
    expect(screen.queryByRole("button", { name: /AgentBot Design Session/ })).toBeNull();
  });

  it("deletes the entire saved Flow with revision fences and no publish step", async () => {
    vi.mocked(deleteFlowDefinition).mockResolvedValue();
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows");
    await user.click(await screen.findByRole("button", { name: "Incident Fix 更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "删除 Task Flow Incident Fix" }));
    expect(screen.queryByRole("menuitem", { name: "发布" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "确认删除" }));
    await waitFor(() => expect(deleteFlowDefinition).toHaveBeenCalledWith({ workspaceId: "platform-engineering", name: "incident-fix", expectedDraftRevision: 1, expectedTagRevision: 1 }));
  });

  it("copies a Flow into a new server Draft", async () => {
    vi.mocked(importFlowArtifact).mockResolvedValue({ definition: flow("feature-delivery-copy", "Feature Delivery Copy", true), suggestedVersion: "0.1.0", missingDependencies: [] });
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows");
    await user.click(await screen.findByRole("button", { name: "Feature Delivery 更多操作" }));
    await user.click(screen.getByRole("menuitem", { name: "创建副本" }));
    await user.clear(screen.getByLabelText("复制 Flow ID"));
    await user.type(screen.getByLabelText("复制 Flow ID"), "delivery-custom");
    await user.click(screen.getByRole("button", { name: "创建副本" }));
    await waitFor(() => expect(importFlowArtifact).toHaveBeenCalledWith("platform-engineering", expect.stringMatching(/name: delivery-custom/)));
  });

  it("opens a specific node from a Flow card pipeline stage pill and links to referencing Task Node detail", async () => {
    const user = userEvent.setup();
    renderFlows("/w/platform-engineering/flows");
    const [stageLink] = await screen.findAllByRole("link", { name: "Run" });
    expect(stageLink.getAttribute("href")).toContain("/w/platform-engineering/flows/");
    expect(stageLink.getAttribute("href")).toContain("node=run");
    await user.click(stageLink);
    expect(await screen.findByLabelText("WorkNode 检查器")).toBeTruthy();
    expect(within(screen.getByRole("complementary")).getByText("#run")).toBeTruthy();
    expect(within(screen.getByRole("complementary")).getByText("内联节点")).toBeTruthy();
  });

  it("shows a recoverable state for an unknown Flow", async () => {
    renderFlows("/w/platform-engineering/flows/missing");
    expect(await screen.findByRole("heading", { name: "没有找到这个 Flow" })).toBeTruthy();
    expect(screen.getByRole("link", { name: /返回 Flows/ }).getAttribute("href")).toBe("/w/platform-engineering/flows");
  });
});

function flow(name: string, title: string, draft: boolean, at = "2026-08-11T00:18:00Z"): FlowDefinitionView {
  const spec = { title, description: `${title} workflow`, worknodes: [{ id: "run", title: "Run", kind: "generated" as const, prompt: "Run", model: "task-default", outputs: ["result"] }] };
  return {
    scope: "workspace_private", workspaceId: "platform-engineering", name,
    draft: draft ? { revision: 1, suggestedVersion: "1.0.1", updatedAt: at, spec } : undefined,
    releases: draft ? [{ version: "1.0.0", digest: "a".repeat(64), publishedAt: at, notes: "published", spec }] : [{ version: "1.0.0", digest: "a".repeat(64), publishedAt: at, notes: "published", spec }],
    tags: { latest: "1.0.0" }, tagRevision: 1,
  };
}

function worknode(name: string, title: string, version: string): WorkNodeDefinition {
  return {
    name,
    releases: [{
      version,
      digest: "a".repeat(64),
      publishedAt: "2026-08-11T00:00:00Z",
      notes: "published",
      spec: { title, model: "task-default", agentRuntime: "codex", skills: [], mcp: [], allowSubagents: false, subagents: [], unitGate: "test", timeout: "45 min", prompt: "Complete the worknode." },
    }],
    tags: { latest: version },
    tagRevision: 1,
  };
}

function renderFlows(initialEntry: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <AgentPageContextProvider><MemoryRouter initialEntries={[initialEntry]}>
        <AgentBindingObserver />
        <Routes>
          <Route path="/w/:workspaceId/flows" element={<FlowsPage context="workflow" />} />
          <Route path="/w/:workspaceId/flows/:flowId" element={<FlowDetailPage context="workflow" />} />
          <Route path="/w/:workspaceId/marketplace/flows" element={<FlowsPage context="marketplace" />} />
          <Route path="/w/:workspaceId/marketplace/flows/:flowId" element={<FlowDetailPage context="marketplace" />} />
        </Routes>
      </MemoryRouter></AgentPageContextProvider>
    </QueryClientProvider>,
  );
}

function AgentBindingObserver() {
  const binding = useAgentDesignBinding();
  return <output data-testid="agent-design-binding">{binding ? `${binding.assetKind}:${binding.assetName}:r${binding.baseRevision}` : "unbound"}</output>;
}


it.each(["other-creator", undefined])("Member can edit Flow created by %s while delete stays denied", async createdBy => {
  vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "member", displayName: "Member", isAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_member" }] });
  vi.mocked(listFlowDefinitions).mockResolvedValue([{ ...platformFlows[1], createdBy, updatedBy: "last-editor" }]);
  const user = userEvent.setup();
  renderFlows("/w/platform-engineering/flows");
  await user.click(await screen.findByRole("button", { name: "Incident Fix 更多操作" }));
  expect(screen.getByRole("menuitem", { name: "创建副本" })).toBeTruthy();
  expect(screen.getByRole("menuitem", { name: "删除 Task Flow Incident Fix" }).getAttribute("aria-disabled")).toBe("true");
  await user.click(screen.getByRole("menuitem", { name: "编辑 Incident Fix" }));
  expect(await screen.findByRole("button", { name: "保存" })).toBeTruthy();
  expect(screen.getByLabelText("创建与编辑记录").textContent).toContain("last-editor");
  expect(deleteFlowDefinition).not.toHaveBeenCalled();
});

it("creator Member can delete its Flow using immutable createdBy", async () => {
  vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "member", displayName: "Member", isAdmin: false, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_member" }] });
  vi.mocked(listFlowDefinitions).mockResolvedValue([{ ...platformFlows[1], createdBy: "member", updatedBy: "someone-else" }]);
  vi.mocked(deleteFlowDefinition).mockResolvedValue();
  const user = userEvent.setup();
  renderFlows("/w/platform-engineering/flows");
  await user.click(await screen.findByRole("button", { name: "Incident Fix 更多操作" }));
  await user.click(screen.getByRole("menuitem", { name: "删除 Task Flow Incident Fix" }));
  await user.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(deleteFlowDefinition).toHaveBeenCalledWith(expect.objectContaining({ name: "incident-fix", workspaceId: "platform-engineering" })));
});

it("keeps Flow delete failures inside the dialog, blocks duplicate requests, and supports retry", async () => {
  let rejectRequest!: (error: unknown) => void;
  vi.mocked(deleteFlowDefinition).mockImplementationOnce(() => new Promise((_, reject) => { rejectRequest = reject; })).mockResolvedValueOnce();
  const user = userEvent.setup();
  renderFlows("/w/platform-engineering/flows");
  await user.click(await screen.findByRole("button", { name: "Incident Fix 更多操作" }));
  await user.click(screen.getByRole("menuitem", { name: "删除 Task Flow Incident Fix" }));
  await user.click(screen.getByRole("button", { name: "确认删除" }));
  const pending = screen.getByRole("button", { name: "正在删除…" });
  expect((pending as HTMLButtonElement).disabled).toBe(true);
  await user.click(pending);
  await user.keyboard("{Escape}");
  expect(screen.getByRole("dialog").getAttribute("aria-busy")).toBe("true");
  expect(deleteFlowDefinition).toHaveBeenCalledTimes(1);
  rejectRequest(Object.assign(new Error("conflict"), { status: 409, code: "revision_conflict" }));
  const dialog = screen.getByRole("dialog");
  expect((await within(dialog).findByRole("alert")).textContent).toBe("资源已更新，请刷新后重试。");
  expect(screen.queryByRole("status")).toBeNull();
  expect(within(dialog).getByRole("button", { name: "刷新列表" })).toBeTruthy();
  await user.click(within(dialog).getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(deleteFlowDefinition).toHaveBeenCalledTimes(2);
});

it("requires fresh confirmation with updated revision fences after a Flow delete conflict", async () => {
  const original = platformFlows[1];
  vi.mocked(listFlowDefinitions).mockResolvedValueOnce([original]).mockResolvedValue([{ ...original, draft: { ...original.draft!, revision: 2 }, tagRevision: 3 }]);
  vi.mocked(deleteFlowDefinition).mockRejectedValueOnce(Object.assign(new Error("conflict"), { code: "workflow.revision_conflict", status: 409 })).mockResolvedValueOnce();
  const user = userEvent.setup();
  renderFlows("/w/platform-engineering/flows");
  await user.click(await screen.findByRole("button", { name: "Incident Fix 更多操作" }));
  await user.click(screen.getByRole("menuitem", { name: "删除 Task Flow Incident Fix" }));
  await user.click(screen.getByRole("button", { name: "确认删除" }));
  await screen.findByRole("alert");
  await user.click(screen.getByRole("button", { name: "刷新列表" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(deleteFlowDefinition).toHaveBeenCalledTimes(1);
  await user.click(screen.getByRole("button", { name: "Incident Fix 更多操作" }));
  await user.click(screen.getByRole("menuitem", { name: "删除 Task Flow Incident Fix" }));
  await user.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(deleteFlowDefinition).toHaveBeenLastCalledWith({ workspaceId: "platform-engineering", name: "incident-fix", expectedDraftRevision: 2, expectedTagRevision: 3 }));
});

it("hides internal 0.0.0-save snapshots, resolves member UUIDs to display names, and renders pagination with valid pageSize only when needed", async () => {
  const digest = "bc98022519b42ee076e8528fc5a14e5b05050b4e172625163f5f3e6a957fb6a94";
  const adminUUID = "4d5f4d4c-ab15-4c22-84f2-ddfe9ddae4a4";
  const syncedSpec = {
    title: "Fusion QA 1123 Task Flow",
    description: "复用工作区验收节点",
    worknodes: [{ id: "qa-node", title: "验收节点", kind: "generated" as const, prompt: "Run", model: "task-default", outputs: ["result"] }],
  };
  vi.mocked(listWorkspaceMemberDirectory).mockResolvedValue([
    { userId: adminUUID, displayName: "harness-admin", kind: "human", status: "active" },
  ]);
  const singleSaved: FlowDefinitionView = {
    scope: "workspace_private",
    workspaceId: "platform-engineering",
    name: "fusion-qa-1123-task-flow",
    createdBy: adminUUID,
    updatedBy: adminUUID,
    updatedAt: "2026-11-23T09:00:00Z",
    draft: { revision: 1, updatedAt: "2026-11-23T09:00:00Z", spec: syncedSpec },
    releases: [{ version: `0.0.0-save.h${digest}`, digest, publishedAt: "2026-11-23T09:00:00Z", notes: "保存内容快照", spec: syncedSpec }],
    tags: { latest: `0.0.0-save.h${digest}` },
    tagRevision: 1,
  };
  vi.mocked(listFlowDefinitions).mockResolvedValue([singleSaved]);
  const firstView = renderFlows("/w/platform-engineering/flows");
  const card = (await screen.findByText("Fusion QA 1123 Task Flow")).closest('[data-slot="flow-catalog-card"]') as HTMLElement;
  expect(await within(card).findByText("harness-admin")).toBeTruthy();
  expect(card.textContent).not.toContain("0.0.0-save");
  expect(card.textContent).not.toContain(adminUUID);
  expect(within(card).queryByText("草稿")).toBeNull();
  expect(screen.queryByRole("navigation", { name: /分页/ })).toBeNull();
  firstView.unmount();

  vi.mocked(listFlowDefinitions).mockResolvedValue(
    Array.from({ length: 21 }, (_, index) => ({
      ...singleSaved,
      name: `flow-${index + 1}`,
      releases: [{ ...singleSaved.releases[0], spec: { ...syncedSpec, title: `Flow ${index + 1}` } }],
      draft: { ...singleSaved.draft!, spec: { ...syncedSpec, title: `Flow ${index + 1}` } },
    })),
  );
  renderFlows("/w/platform-engineering/flows");
  await screen.findByText("Flow 1");
  expect(screen.getByText("共 21 条 · 1–20 条")).toBeTruthy();
  expect(screen.getByRole("combobox", { name: /每页/ }).textContent).toContain("20");
});

it("redirects /flows/new to the flow creation view instead of showing not found", async () => {
  renderFlows("/w/platform-engineering/flows/new");
  await waitFor(() => expect(screen.queryByText("没有找到这个 Flow")).toBeNull());
  expect(await screen.findByRole("heading", { name: /创建 Task Flow|新建 Task Flow|Task Flow/ })).toBeTruthy();
});
