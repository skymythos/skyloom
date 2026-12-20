// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { parse } from "yaml";
import { AgentPageContextProvider, useAgentDesignBinding } from "../components/agent-page-context";
import { TaskCreationProvider, useTaskCreationBinding, type TaskCreationBinding } from "../components/task-creation-context";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { createdEmployeeReturn } from "../lib/employee-creation-return";
import { applyFlowDesignChanges, extractFlowWorkNode, getCurrentIdentity, getEmployeeWorkNodeDefinition, importFlowArtifact, listCapabilities, listFlowDefinitions, listWorkNodeDefinitions, type FlowDefinitionView } from "../lib/http-api";
import { FlowDetailPage, FlowsPage } from "./flows-page";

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
  applyFlowDesignChanges: vi.fn(), extractFlowWorkNode: vi.fn(), getCurrentIdentity: vi.fn(),
  getEmployeeWorkNodeDefinition: vi.fn(), importFlowArtifact: vi.fn(), listAgentRuntimeCatalog: vi.fn().mockResolvedValue([]),
  listAvailableModels: vi.fn().mockResolvedValue([]), listCapabilities: vi.fn().mockResolvedValue([]),
  listFlowDefinitions: vi.fn(), listMarketplaceAssets: vi.fn().mockResolvedValue([]), listWorkNodeDefinitions: vi.fn(),
}));
vi.mock("../lib/colleague-api", () => ({ colleagueApi: { list: vi.fn().mockResolvedValue({ items: [], total: 0 }) } }));

const scopes = new Map<string, ClientDraftScope>();
let activeBinding: TaskCreationBinding | undefined;
function ScopedPage({ detail = false, marketplace = false }: { detail?: boolean; marketplace?: boolean }) {
  const { workspaceId = "" } = useParams();
  let scope = scopes.get(workspaceId);
  if (!scope) { scope = new ClientDraftScope("owner", workspaceId); scopes.set(workspaceId, scope); }
  return <ClientDraftScopeContext.Provider value={scope}>
    <BindingObserver workspaceId={workspaceId} />
    {detail ? <FlowDetailPage context={marketplace ? "marketplace" : "workflow"} /> : <FlowsPage context={marketplace ? "marketplace" : "workflow"} />}
  </ClientDraftScopeContext.Provider>;
}
function BindingObserver({ workspaceId }: { workspaceId: string }) {
  const design = useAgentDesignBinding();
  const creation = useTaskCreationBinding(workspaceId);
  activeBinding = creation;
  return <><output data-testid="design-binding">{design?.assetName ?? "unbound"}</output><output data-testid="creation-binding">{creation?.kind ?? "unbound"}</output></>;
}
function Controls() {
  const location = useLocation();
  const navigate = useNavigate();
  return <><output data-testid="location">{location.pathname + location.search}</output><button onClick={() => navigate("/w/other/flows?create=1")}>Switch workspace</button><button onClick={() => navigate(-1)}>Back</button></>;
}
function EmployeeCreation() {
  const { workspaceId = "" } = useParams();
  const [params] = useSearchParams();
  const navigate = useNavigate();
  return <><p>Employee creation</p><button onClick={() => { const target = createdEmployeeReturn(workspaceId, params, "employee-1", 1); if (target) navigate(target); }}>Complete employee</button></>;
}
function mount(path = "/w/ws/flows") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: 60_000 } } });
  const view = render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><TaskCreationProvider><AgentPageContextProvider>
    <Controls /><Routes>
      <Route path="/w/:workspaceId/flows" element={<ScopedPage />} />
      <Route path="/w/:workspaceId/flows/:flowId" element={<ScopedPage detail />} />
      <Route path="/w/:workspaceId/marketplace/flows" element={<ScopedPage marketplace />} />
      <Route path="/w/:workspaceId/marketplace/flows/:flowId" element={<ScopedPage detail marketplace />} />
      <Route path="/w/:workspaceId/my-ai/agents/new" element={<EmployeeCreation />} />
    </Routes>
  </AgentPageContextProvider></TaskCreationProvider></MemoryRouter></QueryClientProvider>);
  return { ...view, client };
}
function savedFlow(): FlowDefinitionView {
  return { workspaceId: "ws", name: "incident-response", scope: "workspace_private", draft: { revision: 1, updatedAt: "2026-11-14T00:00:00Z", spec: { title: "故障响应", worknodes: [] } }, releases: [], tags: {}, tagRevision: 0 };
}
async function openCreate(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole("button", { name: "新建 Flow Template" }));
  await user.click(await screen.findByRole("tab", { name: "表单自己创建" }));
  await screen.findByLabelText("Flow ID");
}
async function fillBasic(user: ReturnType<typeof userEvent.setup>) {
  await user.type(screen.getByLabelText("Flow ID"), "incident-response");
  await user.type(screen.getByLabelText("Flow 名称"), "故障响应");
  await user.type(screen.getByLabelText("描述"), "保留故障信息");
}

beforeEach(() => {
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "owner", displayName: "Owner", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_admin" }, { workspaceId: "other", role: "workspace_admin" }] });
  vi.mocked(listFlowDefinitions).mockResolvedValue([]);
  vi.mocked(listWorkNodeDefinitions).mockResolvedValue([]);
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(getEmployeeWorkNodeDefinition).mockResolvedValue({ employeeId: "employee-1", displayName: "新员工", spec: { title: "新员工", model: "task-default", agentRuntime: "codex", prompt: "", skills: [], mcp: [], allowSubagents: false, subagents: [], unitGate: "", timeout: "" } });
});
afterEach(() => { cleanup(); scopes.clear(); activeBinding = undefined; vi.clearAllMocks(); window.localStorage.clear(); });

it.each([
  ["/w/ws/flows?from=marketplace", "/w/ws/flows?from=marketplace&create=1&method=form"],
  ["/w/ws/marketplace/flows?origin=library", "/w/ws/marketplace/flows?origin=library&create=1&method=form"],
])("列表 %s 新建默认进入居中 Stage 1 胶囊页，切到“表单自己创建”后打开完整工作台且不创建记录", async (path, expected) => {
  const user = userEvent.setup();
  mount(path);
  await user.click(await screen.findByRole("button", { name: "新建 Flow Template" }));
  expect(screen.getByRole("tablist", { name: "创建方式" })).toBeTruthy();
  expect(screen.getByRole("tab", { name: "Assistant 对话创建" }).getAttribute("aria-selected")).toBe("true");
  await user.click(screen.getByRole("tab", { name: "表单自己创建" }));
  await screen.findByLabelText("Flow ID");
  expect(screen.getByTestId("location").textContent).toBe(expected);
  expect(screen.queryByRole("tab", { name: "表单自己创建" })).toBeNull();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByRole("heading", { name: "新建 Flow Template" })).toBeTruthy();
  expect(screen.getByLabelText("Flow DAG 编辑画布")).toBeTruthy();
  expect(screen.getByRole("tab", { name: "源码" })).toBeTruthy();
  expect(screen.getByLabelText("可见范围")).toBeTruthy();
  expect(screen.getAllByRole("button", { name: "创建并编辑" })).toHaveLength(1);
  await waitFor(() => expect(screen.getByTestId("creation-binding").textContent).toBe("flow"));
  expect(screen.getByTestId("design-binding").textContent).toBe("unbound");
  expect(importFlowArtifact).not.toHaveBeenCalled();
});

it.each(["/w/ws/flows", "/w/ws/marketplace/flows"])("%s 添加节点后可进入正式新建 Agent，完成后返回并选择员工", async path => {
  const user = userEvent.setup();
  mount(path);
  await openCreate(user);
  await fillBasic(user);
  await user.click(screen.getByRole("button", { name: "添加节点" }));
  await user.click(screen.getByRole("menuitem", { name: /直接创建/ }));
  await user.click(screen.getByRole("tab", { name: "雇佣员工" }));
  expect(screen.getByRole("button", { name: "新建 Agent" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "提取为 WorkNode" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "新建 Agent" }));
  expect(screen.getByText("Employee creation")).toBeTruthy();
  expect(screen.getByTestId("location").textContent).toContain("/w/ws/my-ai/agents/new?returnTo=");
  await user.click(screen.getByRole("button", { name: "Complete employee" }));
  expect((await screen.findByLabelText("Flow ID") as HTMLInputElement).value).toBe("incident-response");
  expect((screen.getByLabelText("描述") as HTMLTextAreaElement).value).toBe("保留故障信息");
  expect(screen.getByRole("button", { name: "新建 Agent" })).toBeTruthy();
  expect((await screen.findAllByText("新员工")).length).toBeGreaterThan(0);
  await user.click(screen.getByRole("tab", { name: "源码" }));
  expect(parse((screen.getByLabelText("编辑 Flow YAML") as HTMLTextAreaElement).value).spec.worknodes[0].employee.id).toBe("employee-1");
  expect(importFlowArtifact).not.toHaveBeenCalled();
  expect(extractFlowWorkNode).not.toHaveBeenCalled();
});

it("Assistant 候选从 Stage 1 自动进入表单并回填同一 YAML，重复回执不覆盖手工修改", async () => {
  const user = userEvent.setup();
  mount();
  await user.click(await screen.findByRole("button", { name: "新建 Flow Template" }));
  await screen.findByRole("tab", { name: "表单自己创建" });
  await waitFor(() => expect((activeBinding?.read().inventory as { status?: string })?.status).toBe("ready"));
  const source = 'apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: suggested-flow\nspec:\n  title: Assistant Draft\n  description: suggested description\n  worknodes: []\n';
  const revision = activeBinding!.read().revision;
  act(() => activeBinding!.receive(JSON.stringify({ stage: "flow", source }), revision, "turn-1"));
  expect((screen.getByLabelText("Flow ID") as HTMLInputElement).value).toBe("suggested-flow");
  expect((screen.getByLabelText("Flow 名称") as HTMLInputElement).value).toBe("Assistant Draft");
  expect(screen.queryByRole("tab", { name: "表单自己创建" })).toBeNull();
  fireEvent.change(screen.getByLabelText("Flow 名称"), { target: { value: "人工修改" } });
  act(() => activeBinding!.receive(JSON.stringify({ stage: "flow", source }), revision, "turn-1"));
  expect((screen.getByLabelText("Flow 名称") as HTMLInputElement).value).toBe("人工修改");
  await user.click(screen.getByRole("tab", { name: "源码" }));
  expect(parse((screen.getByLabelText("编辑 Flow YAML") as HTMLTextAreaElement).value).spec.title).toBe("人工修改");
  expect(importFlowArtifact).not.toHaveBeenCalled();
});

it("编辑与导入不自动保存，显式创建只发送一次并清空成功草稿", async () => {
  const user = userEvent.setup();
  const { client } = mount();
  let finish!: (value: Awaited<ReturnType<typeof importFlowArtifact>>) => void;
  vi.mocked(importFlowArtifact).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  await openCreate(user);
  await waitFor(() => expect(activeBinding).toBeDefined());
  const firstAssistantId = activeBinding!.id;
  const source = 'apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: imported-flow\nspec:\n  title: Imported\n  description: imported description\n  worknodes: []\n';
  const file = new File([source], "flow.yaml", { type: "application/yaml" });
  Object.defineProperty(file, "text", { value: () => Promise.resolve(source) });
  await user.upload(screen.getByLabelText("导入 Flow YAML"), file);
  await waitFor(() => expect((screen.getByLabelText("Flow ID") as HTMLInputElement).value).toBe("imported-flow"));
  await user.clear(screen.getByLabelText("Flow ID"));
  await user.type(screen.getByLabelText("Flow ID"), "incident-response");
  await user.clear(screen.getByLabelText("Flow 名称"));
  await user.type(screen.getByLabelText("Flow 名称"), "故障响应");
  await user.click(screen.getByRole("combobox", { name: "可见范围" }));
  await user.click(screen.getByRole("option", { name: "公开" }));
  await user.click(screen.getByRole("tab", { name: "源码" }));
  expect((screen.getByLabelText("编辑 Flow YAML") as HTMLTextAreaElement).value).toContain("description: imported description");
  await new Promise(resolve => window.setTimeout(resolve, 1400));
  expect(importFlowArtifact).not.toHaveBeenCalled();
  expect(applyFlowDesignChanges).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "创建并编辑" }));
  expect((screen.getByRole("button", { name: "正在创建…" }) as HTMLButtonElement).disabled).toBe(true);
  await user.click(screen.getByRole("button", { name: "正在创建…" }));
  expect(importFlowArtifact).toHaveBeenCalledTimes(1);
  const [workspace, yaml, revision, options] = vi.mocked(importFlowArtifact).mock.calls[0];
  expect([workspace, revision, options]).toEqual(["ws", 0, { scope: "public" }]);
  expect(parse(yaml)).toMatchObject({ metadata: { name: "incident-response" }, spec: { title: "故障响应", description: "imported description", worknodes: [] } });
  const definition = savedFlow();
  vi.mocked(listFlowDefinitions).mockResolvedValue([definition]);
  finish({ definition, suggestedVersion: "1.0.0", missingDependencies: [] });
  await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/ws/flows/incident-response?mode=edit"));
  expect(client.getQueryData(["flow", "ws", "incident-response", null])).toEqual(definition);
  await user.click(screen.getByRole("link", { name: "返回列表" }));
  await openCreate(user);
  expect((screen.getByLabelText("Flow ID") as HTMLInputElement).value).toBe("");
  await waitFor(() => expect(activeBinding?.id).not.toBe(firstAssistantId));
});

it("创建失败保留表单和 YAML，可再次提交", async () => {
  const user = userEvent.setup();
  mount();
  vi.mocked(importFlowArtifact).mockRejectedValueOnce(new Error("failure"));
  await openCreate(user);
  await fillBasic(user);
  await user.click(screen.getByRole("button", { name: "创建并编辑" }));
  expect((await screen.findByRole("alert")).textContent).toContain("Flow Draft 创建失败");
  expect((screen.getByLabelText("Flow ID") as HTMLInputElement).value).toBe("incident-response");
  expect((screen.getByLabelText("Flow 名称") as HTMLInputElement).value).toBe("故障响应");
  expect((screen.getByLabelText("描述") as HTMLTextAreaElement).value).toBe("保留故障信息");
  expect((screen.getByRole("button", { name: "创建并编辑" }) as HTMLButtonElement).disabled).toBe(false);
  expect(importFlowArtifact).toHaveBeenCalledTimes(1);
});

it("切换工作区后旧创建回调不能导航、覆盖缓存或清空新草稿", async () => {
  const user = userEvent.setup();
  const { client } = mount();
  let finish!: (value: Awaited<ReturnType<typeof importFlowArtifact>>) => void;
  vi.mocked(importFlowArtifact).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  await openCreate(user);
  await fillBasic(user);
  await user.click(screen.getByRole("button", { name: "创建并编辑" }));
  await user.click(screen.getByRole("button", { name: "Switch workspace" }));
  await user.click(await screen.findByRole("tab", { name: "表单自己创建" }));
  const id = await screen.findByLabelText("Flow ID") as HTMLInputElement;
  await user.type(id, "other-draft");
  finish({ definition: savedFlow(), suggestedVersion: "1.0.0", missingDependencies: [] });
  await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/other/flows?create=1&method=form"));
  expect(id.value).toBe("other-draft");
  expect(client.getQueryData(["flow", "ws", "incident-response", null])).toBeUndefined();
});
