// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { activeEdition } from "../../edition";
import { MyAiPage } from "./my-ai-page";
import { AgentCreatePage } from "../agent-create-page";
import { StaffNavigation } from "../../components/my-ai-navigation";
import { ConsolePreferencesProvider } from "../../components/console-preferences";
import { colleagueApi } from "../../lib/colleague-api";
import { createMarketplaceAssetDraft, listManagedRoleModels } from "../../lib/http-api";
import { colleagueQueryKey, type ColleagueApi, type Employee, type EmployeeDefinition, type FormationSource, type LearningOperation } from "../../store/colleague-store";
vi.mock("../../lib/employee-recalls", () => ({ listEmployeeRecalls: vi.fn().mockResolvedValue({ items: [], hasMore: false }) }));
vi.mock("../../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../../lib/http-api", () => ({ createMarketplaceAssetDraft: vi.fn(), getCurrentIdentity: vi.fn().mockResolvedValue({ userId: "alice", displayName: "Alice", workspaceMemberships: [] }), listMarketplaceAssets: vi.fn().mockResolvedValue([]), listSkillDrafts: vi.fn().mockResolvedValue([]), listChatConversations: vi.fn().mockResolvedValue([]), getChatConversation: vi.fn(), listChatQuestions: vi.fn().mockResolvedValue([]), listManagedRoleModels: vi.fn().mockResolvedValue({ models: [] }), listCapabilities: vi.fn().mockResolvedValue([]), listPersonalMemories: vi.fn().mockResolvedValue({ items: [], nextCursor: "" }), listPersonalMemoryRecalls: vi.fn().mockResolvedValue([]) }));
vi.mock("../../lib/colleague-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/colleague-api")>();
  return { ...actual, colleagueApi: { ...actual.colleagueApi, save: vi.fn(), preview: vi.fn() } };
});
afterEach(() => { cleanup(); vi.clearAllMocks(); localStorage.clear(); });
const scope = { ownerId: "alice", workspaceId: "ws1" };
const worker: Employee = { id: "worker", name: "发布员工", kind: "specialist", responsibility: "核对发布", revision: 1, lifecycle: "active", status: "ready", reasons: [], canTrain: true, agentAuthorUserId: "alice", configuration: {responsibility: "检查发布", instructions: "检查发布", capabilities: []}, templateId: "agent" };
const definition: EmployeeDefinition = { employeeId: "worker", displayName: "发布员工", configuration: {responsibility: "检查发布", instructions: "检查发布", capabilities: []} };
const source: FormationSource = { employeeId: "worker", entryId: "method", revision: 3, employeeName: "发布员工", title: "核对回滚路径", content: "核对回滚路径", kind: "method", state: "active", evidenceIds: [], available: true };
const preview: LearningOperation = { training: true, id: "op", employeeId: "worker", revision: 2, goal: "改进发布核对", stage: "等待确认", phase: "analysis", status: "awaiting_confirmation", coverage: "1/1", errors: [], outputs: [], retryable: false, sourceDetails: [source], plan: { name: "发布员工", responsibility: "改进核对", skills: [{ name: "回滚检查", description: "改进检查", sourceKeys: ["worker/method"] }] } };
function apiFor(employee = worker) {
  return { get: vi.fn().mockResolvedValue(employee), definition: vi.fn().mockResolvedValue(definition), list: vi.fn().mockResolvedValue({ items: [], total: 0, page: 1, size: 20 }), records: vi.fn().mockResolvedValue({ items: [], total: 0 }), experience: vi.fn().mockResolvedValue({ items: [], nextCursor: "" }), save: vi.fn(),  formationSources: vi.fn().mockResolvedValue({ items: [source], page: 1, size: 10, total: 1 }), form: vi.fn().mockResolvedValue(preview), learning: vi.fn().mockResolvedValue(preview), confirmFormation: vi.fn().mockResolvedValue({ ...preview, revision: 3, status: "completed", outputs: [] }), retry: vi.fn() } as unknown as ColleagueApi;
}
function setup(api: ColleagueApi, route = "/w/ws1/my-ai?section=employees&employee=worker") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  function Surface() { const location = useLocation(); const navigate = useNavigate(); return <><output aria-label="地址">{location.search}</output><button onClick={() => navigate("?section=employees&employee=other")}>切换员工</button><MyAiPage {...scope} api={api} onStartCollaboration={onStartCollaboration} /></>; }
  const onStartCollaboration = vi.fn();
  return { client, onStartCollaboration, user: userEvent.setup(), ...render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[route]}><Surface /></MemoryRouter></QueryClientProvider>) };
}
it("专业员工默认进入定义，三个页签覆盖定义、系统接入与经验训练，记录按需打开", async () => {
  const api = apiFor(); const { user } = setup(api);
  const hasTraining = activeEdition().capabilities.employeeAutonomousTraining;
  expect(await screen.findByRole("tab", { name: /定义/ })).toBeTruthy();
  expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  expect(screen.getByRole("heading", { level: 1, name: /发布员工/ })).toBeTruthy();
  expect(screen.getAllByRole("tab")).toHaveLength(hasTraining ? 3 : 2);
  expect(screen.getByRole("tab", { name: /系统接入/ })).toBeTruthy();
  if (hasTraining) {
    expect(screen.getByRole("tab", { name: /经验训练/ })).toBeTruthy();
  } else {
    expect(screen.queryByRole("tab", { name: /经验训练/ })).toBeNull();
  }
  expect(screen.queryByRole("tab", { name: /验收/ })).toBeNull();
  expect(screen.getByRole("button", { name: "基本信息" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "部署为托管代理" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "管理员工定义" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "工作与反馈" }));
  const dialog = await screen.findByRole("dialog", { name: "工作与反馈" });
  await waitFor(() => expect(api.records).toHaveBeenCalledWith(expect.objectContaining({ employeeId: "worker", size: 10 }), expect.any(AbortSignal)));
  expect(within(dialog).getByText("最近工作")).toBeTruthy();
  expect(within(dialog).getAllByText("暂无记录。")).toHaveLength(2);
});




it("经验深链接加载目标员工的方法并能返回其工作台", async () => {
  const api = apiFor();
  vi.mocked(api.experience).mockResolvedValue({
    items: [{ id: "reviewed", employeeId: "worker", title: "交付后核对摘要", content: "读回交付文件", kind: "accumulated", scope: "private", status: "effective", revision: 2, gaps: [], evidenceRefs: [] }],
    nextCursor: "",
  });
  const { user } = setup(api, "/w/ws1/my-ai?section=employees&employee=worker&tab=memory");
  expect(await screen.findByText("交付后核对摘要")).toBeTruthy();
  expect(api.experience).toHaveBeenCalledWith(expect.objectContaining({ employeeId: "worker" }), expect.any(AbortSignal));
  await user.click(screen.getByRole("link", { name: "返回员工定义" }));
  await screen.findByRole("tab", { name: /定义/ });
  expect(screen.getByLabelText("地址").textContent).toContain("employee=worker&tab=teach");
});

it("员工读取失败后原位重试仍保留员工定位并恢复工作面", async () => {
  const api = apiFor();
  vi.mocked(api.get).mockRejectedValueOnce(new Error("fixture unavailable"));
  const { user } = setup(api);
  await screen.findByRole("alert");
  expect(screen.getByLabelText("地址").textContent).toContain("employee=worker");
  await user.click(screen.getByRole("button", { name: "重试读取" }));
  await screen.findByRole("tab", { name: /定义/ });
  expect(api.get).toHaveBeenCalledTimes(2);
  expect(screen.queryByRole("alert")).toBeNull();
  expect(api.save).not.toHaveBeenCalled();
});

it("清理旧目录后员工仍可切换工作页签并发起协作", async () => {
  const api = apiFor();
  const { user, onStartCollaboration } = setup(api);
  await screen.findByRole("tab", { name: /定义/ });
  await user.click(screen.getByRole("tab", { name: /系统接入/ }));
  expect(screen.getByRole("tab", { name: /系统接入/ }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getByLabelText("地址").textContent).toContain("tab=mcp");
  await user.click(screen.getByRole("button", { name: "开始协作" }));
  expect(onStartCollaboration).toHaveBeenCalledWith(worker);
  expect(api.save).not.toHaveBeenCalled();
});

it("训练分析确认并恢复operation始终绑定同员工，完成可返回定义", async () => {
  const api = apiFor(); const { user } = setup(api, "/w/ws1/my-ai?section=employees&train=worker");
  await user.type(await screen.findByRole("textbox", { name: "训练目标" }), "改进发布核对");
  await user.click(await screen.findByRole("checkbox", { name: "选择 核对回滚路径" }));
  await user.click(screen.getByRole("button", { name: "分析训练方案" }));
  await screen.findByRole("button", { name: "确认训练并保存成果" });
  expect(api.form).toHaveBeenCalledWith(expect.objectContaining({ ...scope, employeeId: "worker", training: true, expectedEmployeeRevision: 1, goal: "改进发布核对" }));
  expect(screen.getByLabelText("地址").textContent).toContain("train=worker");
  expect(screen.getByLabelText("地址").textContent).toContain("operationEmployee=worker");
  vi.mocked(api.learning).mockResolvedValue({ ...preview, revision: 3, status: "completed", outputs: [] });
  await user.click(screen.getByRole("button", { name: "确认训练并保存成果" }));
  await screen.findByText("训练成果已保存。");
  expect(api.confirmFormation).toHaveBeenCalledWith(expect.objectContaining({ employeeId: "worker", operationId: "op", expectedRevision: 2 }));
  expect(screen.getByRole("link", { name: "返回员工定义" }).getAttribute("href")).toBe("/w/ws1/my-ai?section=employees&employee=worker&tab=overview");
});
it("无训练权限的深链不发送训练命令", async () => {
  const api = apiFor({ ...worker, canTrain: false,  }); setup(api, "/w/ws1/my-ai?section=employees&train=worker");
  await screen.findByText("当前员工不可训练，请检查启用状态和访问权限。"); expect(api.form).not.toHaveBeenCalled(); expect(api.formationSources).not.toHaveBeenCalled();
});


it("历史训练操作深链保留目标并加载服务端operation，不提交创建命令", async () => {
  const api = apiFor();
  setup(api, "/w/ws1/my-ai?section=employees&train=worker&operation=op&operationEmployee=worker");
  await screen.findByRole("button", { name: "确认训练并保存成果" });
  expect(api.learning).toHaveBeenCalledWith({ ...scope, employeeId: "worker", operationId: "op" }, expect.any(AbortSignal));
  expect(api.form).not.toHaveBeenCalled();
});
it("旧操作深链按服务端训练标识归一目标，不显示创建确认", async () => {
  const api = apiFor(); setup(api, "/w/ws1/my-ai?section=employees&create=experience&operation=op&operationEmployee=worker");
  await screen.findByRole("button", { name: "确认训练并保存成果" });
  expect(screen.getByLabelText("地址").textContent).toContain("train=worker");
  expect(screen.queryByRole("button", { name: "确认创建员工" })).toBeNull(); expect(api.form).not.toHaveBeenCalled();
});
it("未指定员工与旧目录路由都默认进入SkyBot", async () => {
  const api = apiFor(); vi.mocked(api.list).mockResolvedValue({ items: [{ ...worker, id: "root", kind: "root" }], total: 1, page: 1, size: 20 });
  const view = setup(api, "/w/ws1/my-ai");
  await screen.findByRole("heading", { level: 1, name: /^SkyBot/ });
  expect(screen.getByLabelText("地址").textContent).toBe("?section=skybot"); view.unmount();
  setup(api, "/w/ws1/my-ai?section=employees");
  expect(await screen.findByRole("heading", { level: 1, name: /^SkyBot/ })).toBeTruthy();
  expect(screen.queryByRole("heading", { name: "员工平台" })).toBeNull();
});
it("人为给创建operation添加train参数不会把它显示为训练确认", async () => {
  const api = apiFor(); vi.mocked(api.learning).mockResolvedValue({ ...preview, training: false });
  setup(api, "/w/ws1/my-ai?section=employees&train=worker&operation=op&operationEmployee=worker");
  await screen.findByRole("heading", { level: 1, name: "从工作经验创建员工" });
  expect(screen.getByLabelText("地址").textContent).not.toContain("train=");
  expect(screen.queryByRole("button", { name: "确认训练并保存成果" })).toBeNull();
  expect(api.form).not.toHaveBeenCalled();
});



it.each(["ws1", "other-workspace"])("侧栏创建员工进入 %s 的正式三步创建页", async workspaceId => {
  const api = apiFor();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  function Surface() {
    const location = useLocation();
    return <><StaffNavigation ownerId="alice" workspaceId={workspaceId} api={api} search={location.search} /><output aria-label="创建地址">{location.pathname}{location.search}</output><Routes>
      <Route path="/w/:workspaceId/my-ai" element={<MyAiPage ownerId="alice" workspaceId={workspaceId} api={api} onStartCollaboration={vi.fn()} />} />
      <Route path="/w/:workspaceId/my-ai/agents/new" element={<AgentCreatePage />} />
    </Routes></>;
  }
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/${workspaceId}/my-ai?section=skybot`]}><Surface /></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  await userEvent.click(screen.getByRole("link", { name: "创建员工" }));
  expect(screen.getByLabelText("创建地址").textContent).toBe(`/w/${workspaceId}/my-ai/agents/new`);
  await userEvent.click(await screen.findByRole("tab", { name: "表单自己创建" }));
  await screen.findByRole("tab", { name: /定义/ });
  expect(screen.getAllByRole("tab").filter(tab => /定义|系统接入|验收/.test(tab.textContent ?? "")).map(tab => tab.textContent)).toEqual([
    expect.stringContaining("定义"), expect.stringContaining("系统接入"), expect.stringContaining("验收"),
  ]);
  expect(screen.getByRole("tab", { name: /定义/ }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getByRole("tab", { name: "员工市场" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getByLabelText("创建地址").textContent).toBe(`/w/${workspaceId}/my-ai/agents/new?method=form`);
  expect(screen.queryByRole("button", { name: "保存员工" })).toBeNull();
  await waitFor(() => expect(listManagedRoleModels).toHaveBeenCalledWith(workspaceId));
  expect(api.save).not.toHaveBeenCalled();
  expect(colleagueApi.save).not.toHaveBeenCalled();
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
});

it.each(["employee", "unknown"])("无效创建参数 %s 按普通默认页进入 SkyBot", async create => {
  const api = apiFor();
  setup(api, `/w/ws1/my-ai?section=employees&create=${create}`);
  await screen.findByRole("heading", { level: 1, name: /^SkyBot/ });
  expect(screen.getByLabelText("地址").textContent).toBe("?section=skybot");
  expect(screen.queryByRole("heading", { level: 1, name: "Employees" })).toBeNull();
  expect(screen.queryByRole("heading", { level: 1, name: "创建员工" })).toBeNull();
  expect(screen.queryByRole("button", { name: "保存员工" })).toBeNull();
  expect(api.save).not.toHaveBeenCalled();
  expect(colleagueApi.save).not.toHaveBeenCalled();
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
});
