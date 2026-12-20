// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Link, MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AgentPageContextProvider } from "../components/agent-page-context";
import { TaskCreationProvider, useTaskCreationBinding, type TaskCreationBinding } from "../components/task-creation-context";
import { AssistantAuthoringProvider } from "../components/assistant-authoring-context";
import { ConsolePreferencesProvider, type ConsoleLanguage } from "../components/console-preferences";
import { colleagueApi } from "../lib/colleague-api";
import {
  getCurrentIdentity,
  getEmployeeWorkNodeDefinition,
  importWorkNodeArtifact,
  listAgentRuntimeCatalog,
  listAvailableModels,
  listCapabilities,
  listFlowDefinitions,
  listMarketplaceAssets,
  listWorkNodeDefinitions,
  saveWorkNodeDraft,
} from "../lib/http-api";
import type { Capability, WorkNodeDefinition } from "../lib/types";
import { WorkNodesDetailPage, WorkNodesPage } from "./worknodes-page";
import { FlowsPage } from "./flows-page";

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
  getEmployeeWorkNodeDefinition: vi.fn(),
  listFlowDefinitions: vi.fn().mockResolvedValue([]),
  listWorkNodeDefinitions: vi.fn(),
  listMarketplaceAssets: vi.fn(),
  importWorkNodeArtifact: vi.fn(),
  listCapabilities: vi.fn(),
  listAvailableModels: vi.fn(),
  listAgentRuntimeCatalog: vi.fn(),
  saveWorkNodeDraft: vi.fn(),
  deleteWorkNode: vi.fn(),
  applyWorkNodeDesignChanges: vi.fn(),
}));
vi.mock("../lib/colleague-api", () => ({ colleagueApi: { list: vi.fn(), hire: vi.fn() } }));

const workspaceId = "platform-engineering";
const listHref = `/w/${workspaceId}/worknodes`;
const marketplaceListHref = `/w/${workspaceId}/marketplace/worknodes`;
const administrator = {
  userId: "admin",
  displayName: "Admin",
  isAdmin: false,
  isSystemAdmin: false,
  workspaceMemberships: [{ workspaceId, role: "workspace_admin" as const }],
};
const savedDefinition: WorkNodeDefinition = {
  name: "security-review",
  releases: [],
  tags: {},
  tagRevision: 0,
  draft: {
    revision: 1,
    updatedAt: "2026-11-01T00:00:00Z",
    spec: {
      title: "安全审查",
      model: "gateway/GPT-5",
      agentRuntime: "codex",
      skills: [],
      mcp: [],
      allowSubagents: false,
      subagents: [],
      unitGate: "contract-check",
      timeout: "45 min",
      prompt: "Review the complete change.",
    },
  },
};
const capability = (kind: "skill" | "mcp", name: string, displayName: string): Capability => ({
  id: `public:${kind}:${name}`,
  scope: "public",
  kind,
  name,
  displayName,
  owner: "Fusion",
  releases: [
    {
      version: "1.0.0",
      sha256: "a".repeat(64),
      manifest: { apiVersion: "fusion.io/v1alpha1", kind, name, owner: "Fusion", version: "1.0.0", raw: "" },
      manifestSha256: "b".repeat(64),
      size: 1,
      publishedAt: "2026-08-11T00:00:00Z",
    },
  ],
  tags: { latest: "1.0.0" },
  tagRevision: 1,
});

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(getCurrentIdentity).mockResolvedValue(administrator);
  vi.mocked(listFlowDefinitions).mockResolvedValue([]);
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([]);
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(colleagueApi.list).mockImplementation(async (input) => ({
    items: [
      {
        id: "employee-a",
        ownerUserId: input.ownerId,
        name: "工程员工",
        kind: "specialist",
        responsibility: "检查变更",
        revision: 1,
        lifecycle: "active",
        status: "ready",
        reasons: [],
        configuration: {
          responsibility: "检查变更",
          instructions: "检查真实结果",
          capabilities: [],
          defaultModel: { gatewayId: "gateway", model: "GPT-5" },
        },
      },
    ],
    page: 1,
    size: 20,
    total: 1,
  }));
  vi.mocked(getEmployeeWorkNodeDefinition).mockResolvedValue({
    employeeId: "employee-a",
    displayName: "工程员工",
    spec: savedDefinition.draft!.spec,
  });
  vi.mocked(listCapabilities).mockImplementation(async ({ kind }) =>
    kind === "skill" ? [capability("skill", "tdd", "Test driven development")] : [capability("mcp", "github", "GitHub MCP")],
  );
  vi.mocked(listAvailableModels).mockResolvedValue([
    {
      gatewayId: "gateway",
      gatewayName: "Default",
      logicalName: "GPT-5",
      providerId: "openai",
      modelId: "gpt-5",
      protocol: "openai-responses",
    },
  ]);
  vi.mocked(listAgentRuntimeCatalog).mockResolvedValue([
    {
      runtimeId: "codex",
      requiresTokenCapacities: false,
      displayName: "Codex CLI",
      adapterPackage: "@agentclientprotocol/codex-acp",
      adapterVersion: "1.2.0",
      acpProtocolVersion: 1,
      agentName: "Codex CLI",
      agentVersion: "0.147.0",
      modelProtocols: ["openai-responses"],
    },
  ]);
  vi.mocked(saveWorkNodeDraft).mockImplementation(async (input) => {
    const saved = { ...savedDefinition, name: input.name, draft: { ...savedDefinition.draft!, spec: input.spec } };
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([saved]);
    return saved;
  });
});
afterEach(() => {
  cleanup();
  localStorage.clear();
});

function LocationObserver() {
  const location = useLocation();
  return (
    <>
      <output data-testid="location">
        {location.pathname}
        {location.search}
      </output>
      <Link to="/w/other-workspace/worknodes?create=1">切换工作区</Link>
    </>
  );
}

let creationBinding: TaskCreationBinding | undefined;
function CreationBindingProbe() { creationBinding = useTaskCreationBinding(workspaceId); return null; }

function renderWorkNodes(initialEntry = listHref, language: ConsoleLanguage = "zh-CN") {
  localStorage.setItem("fusion-language", language);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const view = render(
    <ConsolePreferencesProvider>
      <QueryClientProvider client={client}>
        <AgentPageContextProvider>
          <MemoryRouter initialEntries={[initialEntry]}>
            <AssistantAuthoringProvider><TaskCreationProvider><CreationBindingProbe />
              <LocationObserver />
              <Routes>
                <Route path="/w/:workspaceId/flows" element={<FlowsPage context="workflow" />} />
                <Route path="/w/:workspaceId/worknodes" element={<WorkNodesPage context="workflow" />} />
                <Route path="/w/:workspaceId/worknodes/:worknodeName" element={<WorkNodesDetailPage context="workflow" />} />
                <Route path="/w/:workspaceId/marketplace/worknodes" element={<WorkNodesPage context="marketplace" />} />
                <Route path="/w/:workspaceId/marketplace/worknodes/:worknodeName" element={<WorkNodesDetailPage context="marketplace" />} />
                <Route path="/w/:workspaceId/marketplace" element={<p>Marketplace</p>} />
              </Routes>
            </TaskCreationProvider></AssistantAuthoringProvider>
          </MemoryRouter>
        </AgentPageContextProvider>
      </QueryClientProvider>
    </ConsolePreferencesProvider>,
  );
  return { ...view, client };
}

function expectNoCreationWrites() {
  expect(saveWorkNodeDraft).not.toHaveBeenCalled();
  expect(importWorkNodeArtifact).not.toHaveBeenCalled();
  expect(colleagueApi.hire).not.toHaveBeenCalled();
}

async function openManualForm(user: ReturnType<typeof userEvent.setup>, language: ConsoleLanguage = "zh-CN") {
  await user.click(await screen.findByRole("tab", { name: language === "en" ? "Create with form" : "表单自己创建" }));
}

async function fillRequired(user: ReturnType<typeof userEvent.setup>) {
  await user.type(await screen.findByRole("textbox", { name: "WorkNode 名称" }), "security-review");
  await chooseEmployee(user);
}

async function chooseEmployee(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("tab", { name: "雇佣员工" }));
  await user.click(screen.getByRole("button", { name: "选择 Agent" }));
  await user.click(await screen.findByRole("radio", { name: "工程员工" }));
  await user.click(screen.getByRole("button", { name: "分配到节点" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
}

async function replaceText(user: ReturnType<typeof userEvent.setup>, name: string, value: string) {
  const field = screen.getByRole("textbox", { name });
  await user.clear(field);
  await user.type(field, value);
}

describe("WorkNode list → real creation page → real definition form", () => {
  it("Assistant省略执行策略时保留当前策略，确认后提交服务端必需的Unit Gate", async () => {
    renderWorkNodes(`${listHref}?create=1`);
    await waitFor(() => expect((creationBinding?.read().inventory as { status?: string })?.status).toBe("ready"));
    const source = 'apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: ai-review\nspec:\n  title: AI Review\n  employee:\n    id: employee-a\n';
    await act(async () => creationBinding!.receive(JSON.stringify({ stage: "worknode", source }), creationBinding!.read().revision, "policy-turn"));
    await waitFor(() => expect((screen.getByRole("textbox", { name: "WorkNode 名称" }) as HTMLInputElement).value).toBe("ai-review"));
    expect((screen.getByRole("textbox", { name: "单元门禁" }) as HTMLInputElement).value).toBe("contract-check");
    expect(saveWorkNodeDraft).not.toHaveBeenCalled();
    await userEvent.setup().click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(saveWorkNodeDraft).toHaveBeenCalledOnce());
    expect(vi.mocked(saveWorkNodeDraft).mock.calls[0][0].spec).toEqual(expect.objectContaining({ unitGate: "contract-check", employee: { id: "employee-a" } }));
  });
  it.each([
    [listHref, `/w/${workspaceId}/flows?tab=nodes`, `/w/${workspaceId}/flows?tab=nodes&create=1&method=form`],
    [marketplaceListHref, `/w/${workspaceId}/marketplace?type=worknode`, `${marketplaceListHref}?create=1&method=form`],
  ])("%s 新建默认进入 Stage 1 胶囊，切到“表单自己创建”后进入完整表单且填写和取消都不创建草稿", async (entry, returnHref, createLocation) => {
    const user = userEvent.setup();
    renderWorkNodes(entry);
    await user.click(await screen.findByRole("button", { name: "新建 WorkNode" }));
    expect(screen.getByRole("tablist", { name: "创建方式" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "Assistant 对话创建" }).getAttribute("aria-selected")).toBe("true");
    await openManualForm(user);
    await screen.findByRole("textbox", { name: "WorkNode 名称" });
    expect(screen.queryByRole("tab", { name: "表单自己创建" })).toBeNull();
    expect(screen.getByTestId("location").textContent).toBe(createLocation);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("button", { name: "创建 Draft" })).toBeNull();
    expect(screen.queryByRole("region", { name: "WorkNode 结构" })).toBeNull();
    expect(screen.queryByRole("separator")).toBeNull();
    expect(screen.queryByRole("complementary")).toBeNull();
    expect(screen.getAllByRole("heading", { name: "新建 WorkNode" })).toHaveLength(1);
    expectNoCreationWrites();
    await fillRequired(user);
    expectNoCreationWrites();
    await user.click(screen.getByRole("link", { name: "取消" }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(returnHref));
    expect(screen.queryByRole("textbox", { name: "Prompt" })).toBeNull();
    expectNoCreationWrites();
  });

  it.each(["zh-CN", "en"] as const)("%s 新建采用居中单列上下布局，默认直接配置且可切换雇佣员工", async (language) => {
    const user = userEvent.setup();
    const { container } = renderWorkNodes(`${listHref}?create=1`, language);
    await openManualForm(user, language);
    const name = await screen.findByRole("textbox", { name: language === "en" ? "WorkNode name" : "WorkNode 名称" });
    const form = screen.getByRole("region", { name: language === "en" ? "Task Node configuration form" : "Task Node 配置表单" });
    expect(form.contains(name)).toBe(true);
    expect(within(form).getAllByRole("heading", { name: language === "en" ? "Primary Agent" : "主 Agent" })).toHaveLength(1);
    expect(within(form).queryByRole("heading", { name: language === "en" ? "Embedded Agent" : "内嵌 Agent" })).toBeNull();
    expect(within(form).getByRole("textbox", { name: "Prompt" })).toBeTruthy();
    await user.click(within(form).getByRole("button", { name: language === "en" ? "Capabilities" : "扩展能力" }));
    expect(screen.getByRole("tab", { name: /Skills/ })).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: /MCP/ }));
    await user.click(screen.getByRole("button", { name: language === "en" ? "Cancel" : "取消" }));
    expect(container.querySelector('[data-slot="page-column"]')?.className).not.toContain("max-w-none");
    await user.click(within(form).getByRole("tab", { name: language === "en" ? "Hire employee" : "雇佣员工" }));
    expect(within(form).queryByRole("textbox", { name: "Prompt" })).toBeNull();
    expect(within(form).getByRole("button", { name: language === "en" ? "Create Agent" : "新建 Agent" })).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: language === "en" ? "Display name" : "显示名称" })).toBeNull();
    expect(within(form).getAllByRole("textbox", { name: language === "en" ? "WorkNode name" : "WorkNode 名称" })).toHaveLength(1);
    expect(screen.getAllByRole("button", { name: language === "en" ? "Save" : "保存" })).toHaveLength(1);
    expectNoCreationWrites();
  });

  it("只填写名称前不能保存，填写直配 Prompt 或选择 Employee 均可保存", async () => {
    const user = userEvent.setup();
    renderWorkNodes(`${listHref}?create=1`);
    await openManualForm(user);
    const save = await screen.findByRole("button", { name: "保存" });
    expect((save as HTMLButtonElement).disabled).toBe(true);
    await user.type(screen.getByRole("textbox", { name: "WorkNode 名称" }), "security-review");
    expect((save as HTMLButtonElement).disabled).toBe(true);
    await user.type(screen.getByRole("textbox", { name: "Prompt" }), "Inspect release health");
    expect((save as HTMLButtonElement).disabled).toBe(false);
    await user.clear(screen.getByRole("textbox", { name: "Prompt" }));
    expect((save as HTMLButtonElement).disabled).toBe(true);
    await user.click(save);
    expectNoCreationWrites();
    await chooseEmployee(user);
    expect((save as HTMLButtonElement).disabled).toBe(false);
    expectNoCreationWrites();
  });

  it("默认直接配置可直接填写 Prompt、模型并保存免 Employee 的 Task Node", async () => {
    const user = userEvent.setup();
    renderWorkNodes(`${listHref}?create=1`);
    await openManualForm(user);
    await user.type(await screen.findByRole("textbox", { name: "WorkNode 名称" }), "direct-audit");
    await user.type(screen.getByRole("textbox", { name: "Prompt" }), "Check health logs and summarize.");
    await user.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(saveWorkNodeDraft).toHaveBeenCalledTimes(1));
    const submitted = vi.mocked(saveWorkNodeDraft).mock.calls[0][0];
    expect(submitted.name).toBe("direct-audit");
    expect(submitted.spec.employee).toBeUndefined();
    expect(submitted.spec.prompt).toBe("Check health logs and summarize.");
    expect(submitted.spec.model).toBe("gateway/GPT-5");
    expect(submitted.spec.agentRuntime).toBe("codex");
  });

  it("普通成员一次显式保存完整定义与 expectedRevision 0，再进入真实详情页", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue({
      ...administrator,
      userId: "member",
      workspaceMemberships: [{ workspaceId, role: "workspace_member" }],
    });
    const user = userEvent.setup();
    renderWorkNodes();
    await user.click(await screen.findByRole("button", { name: "新建 WorkNode" }));
    await openManualForm(user);
    await fillRequired(user);
    await replaceText(user, "单元门禁", "security-tests");
    await replaceText(user, "超时", "30 min");
    expect(screen.queryByRole("button", { name: "Skill" })).toBeNull();
    expect(screen.queryByRole("textbox", { name: "Prompt" })).toBeNull();
    expectNoCreationWrites();
    await user.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(saveWorkNodeDraft).toHaveBeenCalledTimes(1));
    expect(saveWorkNodeDraft).toHaveBeenCalledWith({
      workspaceId,
      name: "security-review",
      expectedRevision: 0,
      scope: "workspace_private",
      spec: expect.objectContaining({
        title: "security-review",
        employee: { id: "employee-a" },
        model: "",
        prompt: "",
        skills: [],
        mcp: [],
        allowSubagents: false,
        subagents: [],
        unitGate: "security-tests",
        timeout: "30 min",
      }),
    });
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(`${listHref}/security-review`));
    expect(await screen.findByRole("heading", { name: "security-review", level: 1 })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "节点定义" })).toBeTruthy();
    expect(importWorkNodeArtifact).not.toHaveBeenCalled();
    expect(colleagueApi.hire).not.toHaveBeenCalled();
  });

  it("保存失败保留全部输入，可原地重试且仍使用创建 CAS", async () => {
    vi.mocked(saveWorkNodeDraft).mockRejectedValueOnce(new Error("Save failed; retry later"));
    const user = userEvent.setup();
    renderWorkNodes(`${listHref}?create=1`);
    await openManualForm(user);
    await fillRequired(user);
    await replaceText(user, "单元门禁", "security-tests");
    await replaceText(user, "超时", "30 min");
    await user.click(screen.getByRole("button", { name: "保存" }));
    expect((await screen.findByRole("alert")).textContent).toContain("WorkNode Registry 操作失败");
    for (const [name, value] of [
      ["WorkNode 名称", "security-review"],
      ["单元门禁", "security-tests"],
      ["超时", "30 min"],
    ]) {
      expect((screen.getByRole("textbox", { name }) as HTMLInputElement).value).toBe(value);
    }
    expect(screen.getByTestId("location").textContent).toBe(`${listHref}?create=1&method=form`);
    expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(false);
    const firstRequest = vi.mocked(saveWorkNodeDraft).mock.calls[0][0];
    await user.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(`${listHref}/security-review`));
    expect(saveWorkNodeDraft).toHaveBeenCalledTimes(2);
    expect(vi.mocked(saveWorkNodeDraft).mock.calls[1][0]).toEqual(firstRequest);
    expect(firstRequest.expectedRevision).toBe(0);
  });

  it("保存进行中禁用重复提交和字段，并阻止取消导航", async () => {
    let resolveSave!: (definition: WorkNodeDefinition) => void;
    const pendingSave = new Promise<WorkNodeDefinition>((resolve) => {
      resolveSave = resolve;
    });
    vi.mocked(saveWorkNodeDraft).mockReturnValueOnce(pendingSave);
    const user = userEvent.setup();
    renderWorkNodes(`${listHref}?create=1`);
    await openManualForm(user);
    await fillRequired(user);
    const save = screen.getByRole("button", { name: "保存" }) as HTMLButtonElement;
    try {
      await user.dblClick(save);
      expect(saveWorkNodeDraft).toHaveBeenCalledTimes(1);
      expect(save.disabled).toBe(true);
      expect(screen.getByRole("textbox", { name: "WorkNode 名称" }).matches(":disabled")).toBe(true);
      expect((screen.getByLabelText("导入 WorkNode YAML") as HTMLInputElement).disabled).toBe(true);
      await user.click(save);
      await user.click(screen.getByRole("link", { name: "取消" }));
      expect(saveWorkNodeDraft).toHaveBeenCalledTimes(1);
      expect(screen.getByTestId("location").textContent).toBe(`${listHref}?create=1&method=form`);
    } finally {
      vi.mocked(listWorkNodeDefinitions).mockResolvedValue([savedDefinition]);
      resolveSave(savedDefinition);
    }
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(`${listHref}/security-review`));
  });

  it("只读成员直接打开创建 URL 也不能看到表单或触发写入", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue({
      ...administrator,
      workspaceMemberships: [{ workspaceId, role: "workspace_viewer" }],
    });
    renderWorkNodes(`${listHref}?create=1`);
    expect(await screen.findByText("需要当前工作区的管理员权限")).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: "WorkNode 名称" })).toBeNull();
    expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
    expect(screen.queryByLabelText("导入 WorkNode YAML")).toBeNull();
    expectNoCreationWrites();
  });

  it("重名就地提示并禁止保存，改名后恢复且不提前写入", async () => {
    vi.mocked(listWorkNodeDefinitions).mockResolvedValue([savedDefinition]);
    const user = userEvent.setup();
    renderWorkNodes(`${listHref}?create=1`);
    await openManualForm(user);
    await fillRequired(user);
    const name = screen.getByRole("textbox", { name: "WorkNode 名称" });
    expect((await screen.findByRole("alert")).textContent).toContain("该 WorkNode name 已存在");
    expect(name.getAttribute("aria-invalid")).toBe("true");
    const save = screen.getByRole("button", { name: "保存" }) as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    await user.click(save);
    expectNoCreationWrites();
    await replaceText(user, "WorkNode 名称", "security-review-copy");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(save.disabled).toBe(false);
    expectNoCreationWrites();
  });

  it.each([
    ["身份", getCurrentIdentity],
    ["定义目录", listWorkNodeDefinitions],
    ["模型目录", listAvailableModels],
    ["Runtime 目录", listAgentRuntimeCatalog],
  ] as const)("%s 加载失败时关闭创建入口，重试成功才展示完整表单", async (_name, load) => {
    vi.mocked(load).mockRejectedValueOnce(new Error("Catalog unavailable"));
    const user = userEvent.setup();
    renderWorkNodes(`${listHref}?create=1`);
    expect(await screen.findByText("无法加载内容")).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: "WorkNode 名称" })).toBeNull();
    expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
    expectNoCreationWrites();
    const failedAttempts = vi.mocked(load).mock.calls.length;
    await user.click(screen.getByRole("button", { name: "重试" }));
    await openManualForm(user);
    expect(await screen.findByRole("textbox", { name: "WorkNode 名称" })).toBeTruthy();
    expect(vi.mocked(load).mock.calls.length).toBeGreaterThan(failedAttempts);
    expect(screen.queryByText("无法加载内容")).toBeNull();
    expectNoCreationWrites();
  });

  it("切换工作区后旧保存响应不导航、不更新目录，也不覆盖新草稿", async () => {
    vi.mocked(getCurrentIdentity).mockResolvedValue({
      ...administrator,
      workspaceMemberships: [...administrator.workspaceMemberships, { workspaceId: "other-workspace", role: "workspace_admin" }],
    });
    let resolveSave!: (definition: WorkNodeDefinition) => void;
    const pendingSave = new Promise<WorkNodeDefinition>((resolve) => {
      resolveSave = resolve;
    });
    vi.mocked(saveWorkNodeDraft).mockReturnValueOnce(pendingSave);
    const user = userEvent.setup();
    const { client } = renderWorkNodes(`${listHref}?create=1`);
    await openManualForm(user);
    try {
      await fillRequired(user);
      await user.click(screen.getByRole("button", { name: "保存" }));
      await waitFor(() => expect(saveWorkNodeDraft).toHaveBeenCalledTimes(1));
      await user.click(screen.getByRole("link", { name: "切换工作区" }));
      await openManualForm(user);
      await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/other-workspace/worknodes?create=1&method=form"));
      const title = await screen.findByRole("textbox", { name: "WorkNode 名称" });
      expect((title as HTMLInputElement).value).toBe("");
      await user.type(title, "新工作区草稿");
    } finally {
      resolveSave(savedDefinition);
    }
    await waitFor(() => expect(client.isMutating()).toBe(0));
    expect(screen.getByTestId("location").textContent).toBe("/w/other-workspace/worknodes?create=1&method=form");
    expect((screen.getByRole("textbox", { name: "WorkNode 名称" }) as HTMLInputElement).value).toBe("新工作区草稿");
    expect(client.getQueryData(["worknode-definitions", workspaceId])).toEqual([]);
    expect(listWorkNodeDefinitions).toHaveBeenCalledTimes(2);
    expect(vi.mocked(saveWorkNodeDraft).mock.calls[0][0].workspaceId).toBe(workspaceId);
  });

  it("新建页显式导入 YAML 不调用空定义保存，并在真实详情显示缺失依赖", async () => {
    const imported = {
      ...savedDefinition,
      name: "backend-requirement-analysis",
      draft: { ...savedDefinition.draft!, spec: { ...savedDefinition.draft!.spec, title: "理解后台需求", skills: ["product-spec@1.0.0"] } },
    };
    vi.mocked(importWorkNodeArtifact).mockImplementation(async () => {
      vi.mocked(listWorkNodeDefinitions).mockResolvedValue([imported]);
      return { definition: imported, suggestedVersion: "1.0.0", missingDependencies: ["Skill product-spec@1.0.0"] };
    });
    const user = userEvent.setup();
    renderWorkNodes();
    const file = new File(["kind: WorkNode"], "backend-requirement-analysis.yaml", { type: "application/yaml" });
    Object.defineProperty(file, "text", { value: () => Promise.resolve("kind: WorkNode") });
    await user.click(await screen.findByRole("button", { name: "新建 WorkNode" }));
    await openManualForm(user);
    await user.upload(await screen.findByLabelText("导入 WorkNode YAML"), file);
    expect(importWorkNodeArtifact).toHaveBeenCalledExactlyOnceWith(workspaceId, "kind: WorkNode", 0, { scope: "workspace_private" });
    expect(await screen.findByText(/以下依赖不可用/)).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toBe(`${listHref}/backend-requirement-analysis`);
    expect(saveWorkNodeDraft).not.toHaveBeenCalled();
  });

  it("支持单独编辑 WorkNode 标题而不被名称覆盖", async () => {
    const user = userEvent.setup();
    renderWorkNodes(`${listHref}?create=1`);
    await openManualForm(user);
    await fillRequired(user);
    await replaceText(user, "WorkNode 标题", "安全审查节点");
    await replaceText(user, "WorkNode 名称", "security-review-v2");
    await replaceText(user, "单元门禁", "security-tests");
    await replaceText(user, "超时", "30 min");
    await user.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(saveWorkNodeDraft).toHaveBeenCalledTimes(1));
    expect(vi.mocked(saveWorkNodeDraft).mock.calls[0][0].spec.title).toBe("安全审查节点");
  });
});
