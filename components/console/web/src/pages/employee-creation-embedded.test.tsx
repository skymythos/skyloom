// @vitest-environment jsdom
import { useState, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AgentCreatePage, EmployeeCreationFlow } from "./agent-create-page";
import { emptyFusionManagedRole } from "./fusion-managed-role";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { EmployeeDraftBindingProvider, useEmployeeDraftBinding, type EmployeeDraftPatch } from "../components/employee/employee-draft-context";
import { colleagueApi } from "../lib/colleague-api";
import { createMarketplaceAssetDraft, getCurrentIdentity, listCapabilities, listManagedRoleModels, listMarketplaceAssets, listSkillDrafts } from "../lib/http-api";
import type { Employee } from "../store/colleague-store";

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
vi.mock("../lib/http-api", () => ({ createMarketplaceAssetDraft: vi.fn(), getCurrentIdentity: vi.fn(), listManagedRoleModels: vi.fn(), listCapabilities: vi.fn(), listMarketplaceAssets: vi.fn(), listSkillDrafts: vi.fn() }));
vi.mock("../lib/colleague-api", async importOriginal => { const actual = await importOriginal<typeof import("../lib/colleague-api")>(); return { ...actual, colleagueApi: { ...actual.colleagueApi, save: vi.fn(), preview: vi.fn() } }; });

const originalMatchMedia = window.matchMedia;
const modelRef = { gatewayId: "personal", model: "code-model" };
const role = { ...emptyFusionManagedRole(), name: "draft", displayName: "提案员工", description: "分析任务", instructions: "按要求分析", defaultModel: modelRef };
const savedEmployee: Employee = { id: "real-employee-id", name: "人工编辑员工", kind: "specialist", responsibility: "分析任务", revision: 1, lifecycle: "active", status: "needs_capability", reasons: ["MCP 未连接"] };

beforeEach(() => {
  vi.resetAllMocks();
  vi.spyOn(window, "matchMedia").mockImplementation(query => ({ ...originalMatchMedia(query), matches: query === "(prefers-reduced-motion: reduce)" }));
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "owner", displayName: "Owner", isAdmin: false, workspaceMemberships: [] });
  vi.mocked(listManagedRoleModels).mockResolvedValue({ models: [{ modelRef, displayName: "Coding" }], defaultModelRef: modelRef });
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(listSkillDrafts).mockResolvedValue([]);
  vi.mocked(colleagueApi.save).mockResolvedValue(savedEmployee);
  vi.mocked(colleagueApi.preview!).mockResolvedValue({ output: "试做完成", model: "code-model", dependencies: [{ kind: "mcp", name: "服务", status: "not_connected" }], limitations: [], persisted: false });
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); localStorage.clear(); });

function Location() {
  const location = useLocation();
  return <output aria-label="当前位置">{location.pathname}{location.search}</output>;
}

function BindingState() {
  const binding = useEmployeeDraftBinding("ws");
  return <output aria-label="助手草稿">{binding?.read().displayName ?? "未绑定"}</output>;
}

function EmbeddedParent({ assetName = "proposal-a", workspaceId = "ws", onEmployeeCreated, onCancel, onBusyChange, onDraftChange }: { assetName?: string; workspaceId?: string; onEmployeeCreated: (employee: Employee) => void; onCancel: () => void; onBusyChange?: (busy: boolean) => void; onDraftChange?: (patch: EmployeeDraftPatch) => void }) {
  return <main><h1>任务配置</h1><Location /><section aria-label="创建依赖员工"><EmployeeCreationFlow workspaceId={workspaceId} initialRole={role} assetName={assetName} embedded onEmployeeCreated={onEmployeeCreated} onCancel={onCancel} onBusyChange={onBusyChange} onDraftChange={onDraftChange} /></section></main>;
}

function setup(child: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const view = render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/ws/tasks/new?step=parent"]}><EmployeeDraftBindingProvider>{child}</EmployeeDraftBindingProvider></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  return { ...view, client, user: userEvent.setup() };
}

async function goToTrial(user: ReturnType<typeof userEvent.setup>) {
  await waitFor(() => expect(screen.getByRole("combobox", { name: "使用模型" }).textContent).toContain("Coding"));
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(await screen.findByRole("button", { name: "选择 MCP" }));
  expect(screen.getByRole("textbox", { name: "搜索 MCP" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "取消" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
}

it("内嵌完整三步和可选试做，只有明确完成创建才回传真实员工", async () => {
  const onCreated = vi.fn();
  const view = setup(<EmbeddedParent onEmployeeCreated={onCreated} onCancel={vi.fn()} />);
  const section = screen.getByRole("region", { name: "创建依赖员工" });
  expect(within(section).queryByRole("heading", { level: 1 })).toBeNull();
  expect(section.querySelector('[data-slot="page-header"]')).toBeNull();
  expect(section.querySelector('[data-slot="page-frame"]')).toBeNull();
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("提案员工");
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe("按要求分析");
  await view.user.clear(screen.getByLabelText("员工名称"));
  await view.user.type(screen.getByLabelText("员工名称"), "人工编辑员工");
  await goToTrial(view.user);
  expect(screen.getByLabelText("当前位置").textContent).toBe("/w/ws/tasks/new?step=parent");
  expect(colleagueApi.save).not.toHaveBeenCalled();
  expect(onCreated).not.toHaveBeenCalled();
  await view.user.click(screen.getByRole("button", { name: "试做一次" }));
  expect(await screen.findByText("试做完成")).toBeTruthy();
  expect(screen.getByText("这次试做没有创建员工，也没有写入任何记录。")).toBeTruthy();
  expect(screen.getByText("未连接")).toBeTruthy();
  expect(colleagueApi.save).not.toHaveBeenCalled();
  expect(onCreated).not.toHaveBeenCalled();
  await view.user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(onCreated).toHaveBeenCalledWith(savedEmployee));
  expect(colleagueApi.save).toHaveBeenCalledOnce();
  expect(colleagueApi.save).toHaveBeenCalledWith(expect.objectContaining({ ownerId: "owner", workspaceId: "ws", expectedRevision: 0, displayName: "人工编辑员工", configuration: expect.objectContaining({ instructions: "按要求分析", defaultModel: modelRef }), idempotencyKey: "employee-create:ws:proposal-a" }));
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(screen.getByLabelText("当前位置").textContent).toBe("/w/ws/tasks/new?step=parent");
  expect(onCreated.mock.calls[0][0].status).toBe("needs_capability");
});

it("放弃内嵌草稿只回调取消，不写入或跳转，也不声称保存草稿", async () => {
  const onCancel = vi.fn();
  const view = setup(<EmbeddedParent onEmployeeCreated={vi.fn()} onCancel={onCancel} />);
  await view.user.click(screen.getByRole("button", { name: "退出创建" }));
  const dialog = screen.getByRole("dialog", { name: "退出本次创建？" });
  expect(within(dialog).queryByRole("button", { name: "保存草稿并退出" })).toBeNull();
  await view.user.click(within(dialog).getByRole("button", { name: "放弃草稿" }));
  expect(onCancel).toHaveBeenCalledOnce();
  expect(colleagueApi.save).not.toHaveBeenCalled();
  expect(screen.getByLabelText("当前位置").textContent).toBe("/w/ws/tasks/new?step=parent");
});

it.each(["成功", "失败"])("提交%s前锁定退出，并向宿主报告忙碌与完成", async result => {
  let resolve!: (employee: Employee) => void;
  let reject!: (error: Error) => void;
  vi.mocked(colleagueApi.save).mockReturnValueOnce(new Promise((done, fail) => { resolve = done; reject = fail; }));
  const onCreated = vi.fn();
  const onCancel = vi.fn();
  const onBusyChange = vi.fn();
  const view = setup(<EmbeddedParent onEmployeeCreated={onCreated} onCancel={onCancel} onBusyChange={onBusyChange} />);
  await goToTrial(view.user);
  await view.user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(colleagueApi.save).toHaveBeenCalledOnce());
  expect(onBusyChange.mock.calls).toEqual([[true]]);
  const exit = screen.getByRole("button", { name: "退出创建" }) as HTMLButtonElement;
  expect(exit.disabled).toBe(true);
  await view.user.click(exit);
  expect(onCancel).not.toHaveBeenCalled();
  expect(screen.queryByRole("dialog", { name: "退出本次创建？" })).toBeNull();
  await act(async () => { if (result === "成功") resolve(savedEmployee); else reject(new Error("offline")); });
  await waitFor(() => expect(onBusyChange.mock.calls).toEqual([[true], [false]]));
  if (result === "成功") expect(onCreated).toHaveBeenCalledWith(savedEmployee);
  else {
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(onCreated).not.toHaveBeenCalled();
    expect(exit.disabled).toBe(false);
  }
});

function DraftReportingParent({ report, onEmployeeCreated }: { report: (patch: EmployeeDraftPatch) => void; onEmployeeCreated: (employee: Employee) => void }) {
  const [renders, setRenders] = useState(0);
  return <><button onClick={() => setRenders(value => value + 1)}>刷新宿主 {renders}</button><EmbeddedParent onEmployeeCreated={onEmployeeCreated} onCancel={() => undefined} onDraftChange={patch => { report(patch); setRenders(value => value + 1); }} /></>;
}

it("草稿只按字段变化通知宿主，回调身份变化和创建后的清空不覆盖快照", async () => {
  const onDraftChange = vi.fn();
  const onCreated = vi.fn();
  const view = setup(<DraftReportingParent report={onDraftChange} onEmployeeCreated={onCreated} />);
  const initial = { displayName: "提案员工", description: "分析任务", instructions: "按要求分析", capabilityRefs: [], defaultModel: modelRef };
  await waitFor(() => expect(onDraftChange).toHaveBeenCalledWith(initial));
  expect(onDraftChange).toHaveBeenCalledOnce();
  await view.user.click(screen.getByRole("button", { name: "刷新宿主 1" }));
  expect(onDraftChange).toHaveBeenCalledOnce();
  await view.user.clear(screen.getByLabelText("员工名称"));
  await view.user.paste("新员工");
  await view.user.clear(screen.getByLabelText("负责的工作"));
  await view.user.paste("人工职责");
  await view.user.clear(screen.getByLabelText("角色 Prompt"));
  await view.user.paste("人工工作指令");
  const latest = { displayName: "新员工", description: "人工职责", instructions: "人工工作指令", capabilityRefs: [], defaultModel: modelRef };
  await waitFor(() => expect(onDraftChange).toHaveBeenLastCalledWith(latest));
  const count = onDraftChange.mock.calls.length;
  await goToTrial(view.user);
  await view.user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(onCreated).toHaveBeenCalledWith(savedEmployee));
  expect(onDraftChange).toHaveBeenCalledTimes(count);
  expect(onDraftChange).toHaveBeenLastCalledWith(latest);
});

function DraftIsolationParent() {
  const [embedded, setEmbedded] = useState(false);
  const [proposal, setProposal] = useState("proposal-a");
  const [workspaceId, setWorkspaceId] = useState("ws");
  return <><button onClick={() => setEmbedded(value => !value)}>切换创建入口</button><button onClick={() => setProposal("proposal-b")}>切换提案</button><button onClick={() => setWorkspaceId("other")}>切换工作区</button><BindingState />{embedded ? <EmployeeCreationFlow embedded workspaceId={workspaceId} assetName={proposal} initialRole={{ ...role, displayName: `${workspaceId}-${proposal}` }} onCancel={() => setEmbedded(false)} /> : <AgentCreatePage />}</>;
}

it("独立页、提案和工作区各自持有草稿，内嵌编辑不占用助手绑定", async () => {
  const view = setup(<Routes><Route path="/w/:workspaceId/tasks/new" element={<DraftIsolationParent />} /></Routes>);
  await view.user.type(screen.getByLabelText("员工名称"), "独立页草稿");
  await waitFor(() => expect(screen.getByLabelText("助手草稿").textContent).toBe("独立页草稿"));
  await view.user.click(screen.getByRole("button", { name: "切换创建入口" }));
  await waitFor(() => expect(screen.getByLabelText("助手草稿").textContent).toBe("未绑定"));
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("ws-proposal-a");
  await view.user.type(screen.getByLabelText("员工名称"), "人工改动");
  await view.user.click(screen.getByRole("button", { name: "切换提案" }));
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("ws-proposal-b");
  await view.user.type(screen.getByLabelText("员工名称"), "另一个改动");
  await view.user.click(screen.getByRole("button", { name: "切换工作区" }));
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("other-proposal-b");
  await view.user.click(screen.getByRole("button", { name: "切换创建入口" }));
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("独立页草稿");
  await waitFor(() => expect(screen.getByLabelText("助手草稿").textContent).toBe("独立页草稿"));
});

it.each([
  { label: "提案", assetName: "proposal-b", workspaceId: "ws", key: "employee-create:ws:proposal-b" },
  { label: "工作区", assetName: "proposal-a", workspaceId: "other", key: "employee-create:other:proposal-a" },
])("切换$label后旧创建请求的迟到结果不会回调新宿主", async ({ assetName, workspaceId, key }) => {
  let resolve!: (employee: Employee) => void;
  vi.mocked(colleagueApi.save).mockReturnValueOnce(new Promise(done => { resolve = done; }));
  const onCreated = vi.fn();
  const onCancel = vi.fn();
  const onBusyChange = vi.fn();
  const view = setup(<EmbeddedParent assetName="proposal-a" onEmployeeCreated={onCreated} onCancel={onCancel} onBusyChange={onBusyChange} />);
  await goToTrial(view.user);
  await view.user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(colleagueApi.save).toHaveBeenCalledOnce());
  view.rerender(<ConsolePreferencesProvider><QueryClientProvider client={view.client}><MemoryRouter initialEntries={["/w/ws/tasks/new?step=parent"]}><EmployeeDraftBindingProvider><EmbeddedParent assetName={assetName} workspaceId={workspaceId} onEmployeeCreated={onCreated} onCancel={onCancel} onBusyChange={onBusyChange} /></EmployeeDraftBindingProvider></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  onBusyChange.mockClear();
  await act(async () => resolve(savedEmployee));
  expect(onCreated).not.toHaveBeenCalled();
  expect(onBusyChange).not.toHaveBeenCalled();
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("提案员工");
  await goToTrial(view.user);
  await view.user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(onCreated).toHaveBeenCalledOnce());
  expect(onBusyChange.mock.calls).toEqual([[true], [false]]);
  expect(vi.mocked(colleagueApi.save).mock.calls[0][0].idempotencyKey).toBe("employee-create:ws:proposal-a");
  expect(vi.mocked(colleagueApi.save).mock.calls[1][0].idempotencyKey).toBe(key);
});
it("同一草稿的创建回调冻结在请求发起时，宿主重渲染不会改写回执归属", async () => {
  let resolve!: (employee: Employee) => void;
  vi.mocked(colleagueApi.save).mockReturnValueOnce(new Promise(done => { resolve = done; }));
  const original = vi.fn(); const replacement = vi.fn();
  const view = setup(<EmbeddedParent onEmployeeCreated={original} onCancel={vi.fn()} />);
  await goToTrial(view.user);
  await view.user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(colleagueApi.save).toHaveBeenCalledOnce());
  view.rerender(<ConsolePreferencesProvider><QueryClientProvider client={view.client}><MemoryRouter initialEntries={["/w/ws/tasks/new?step=parent"]}><EmployeeDraftBindingProvider><EmbeddedParent onEmployeeCreated={replacement} onCancel={vi.fn()} /></EmployeeDraftBindingProvider></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  await act(async () => resolve(savedEmployee));
  expect(original).toHaveBeenCalledOnce();
  expect(replacement).not.toHaveBeenCalled();
});
