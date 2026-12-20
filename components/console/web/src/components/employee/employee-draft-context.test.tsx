// @vitest-environment jsdom
import { useEffect, useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useNavigate, useParams } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AgentCreateForm, AgentCreatePage } from "../../pages/agent-create-page";
import { ConsolePreferencesProvider } from "../console-preferences";
import { createMarketplaceAssetDraft, getCurrentIdentity, listCapabilities, listManagedRoleModels, listMarketplaceAssets, listSkillDrafts } from "../../lib/http-api";
import { colleagueApi } from "../../lib/colleague-api";
import type { Employee } from "../../store/colleague-store";
import { EmployeeDraftBindingProvider, useEmployeeDraftBinding, type EmployeeDraftBinding } from "./employee-draft-context";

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
vi.mock("../../lib/http-api", () => ({ createMarketplaceAssetDraft: vi.fn(), getCurrentIdentity: vi.fn(), listManagedRoleModels: vi.fn(), listCapabilities: vi.fn(), listMarketplaceAssets: vi.fn(), listSkillDrafts: vi.fn() }));
vi.mock("../../lib/colleague-api", async importOriginal => { const actual = await importOriginal<typeof import("../../lib/colleague-api")>(); return { ...actual, colleagueApi: { ...actual.colleagueApi, save: vi.fn() } }; });
const originalMatchMedia = window.matchMedia;
const createdEmployee: Employee = { id: "created", name: "正在保存的员工", kind: "specialist", canTrain: true, responsibility: "", revision: 1, lifecycle: "active", status: "ready", reasons: [] };
beforeEach(() => {
  vi.resetAllMocks();
  vi.spyOn(window, "matchMedia").mockImplementation(query => ({ ...originalMatchMedia(query), matches: query === "(prefers-reduced-motion: reduce)" }));
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "owner", displayName: "Owner", isAdmin: false, workspaceMemberships: [] });
  const modelRef = { gatewayId: "personal", model: "code-model" };
  vi.mocked(listManagedRoleModels).mockResolvedValue({ models: [{ modelRef, displayName: "Coding" }], defaultModelRef: modelRef });
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(listSkillDrafts).mockResolvedValue([]);
  vi.mocked(colleagueApi.save).mockResolvedValue(createdEmployee);
});
afterEach(() => { vi.restoreAllMocks(); cleanup(); localStorage.clear(); });
function BindingProbe({ receive }: { receive: (binding?: EmployeeDraftBinding) => void }) {
  const { workspaceId = "" } = useParams();
  const binding = useEmployeeDraftBinding(workspaceId);
  const navigate = useNavigate();
  useEffect(() => receive(binding), [binding, receive]);
  return <><output aria-label="助手当前草稿">{binding?.read().displayName}</output><button onClick={() => navigate("/w/other/my-ai/agents/new?step=teach")}>切换工作区</button></>;
}
function StackedForms() {
  const [open, setOpen] = useState(false);
  return <><AgentCreatePage /><button onClick={() => setOpen(value => !value)}>切换前景表单</button>{open && <section aria-label="前景表单"><AgentCreateForm workspaceId="ws" onCreated={() => undefined} /></section>}</>;
}
function setup(stacked = false) {
  let binding: EmployeeDraftBinding | undefined;
  const receive = (value?: EmployeeDraftBinding) => { binding = value; };
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const view = render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/ws/my-ai/agents/new?step=teach"]}><EmployeeDraftBindingProvider><Routes><Route path="/w/:workspaceId/my-ai/agents/new" element={<>{stacked ? <StackedForms /> : <AgentCreatePage />}<BindingProbe receive={receive} /></>} /></Routes></EmployeeDraftBindingProvider></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  return { ...view, binding: () => binding, user: userEvent.setup() };
}

it("前景表单优先接收 Assistant 应用，后方输入不抢占且关闭前景后恢复原草稿", async () => {
  const view = setup(true);
  const background = screen.getByLabelText("员工名称");
  await view.user.type(background, "后方草稿");
  await view.user.click(screen.getByRole("button", { name: "切换前景表单" }));
  const foreground = screen.getByRole("region", { name: "前景表单" });
  await view.user.type(within(foreground).getByLabelText("名称 *"), "前景草稿");
  await view.user.type(background, "补充");
  expect(view.binding()?.read().displayName).toBe("前景草稿");
  const previous = view.binding()!;
  act(() => { expect(previous.apply({ instructions: "前景建议" })).toBe(true); });
  expect((within(foreground).getByLabelText("Prompt") as HTMLTextAreaElement).value).toBe("前景建议");
  await view.user.click(screen.getByRole("button", { name: "切换前景表单" }));
  await waitFor(() => expect(view.binding()?.read().displayName).toBe("后方草稿补充"));
  expect(previous.apply({ displayName: "迟到的前景建议" })).toBe(false);
  act(() => { expect(view.binding()?.apply({ instructions: "恢复后方建议" })).toBe(true); });
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe("恢复后方建议");
});

it("真实页面切换工作区后旧 Assistant 回调失效，草稿与新工作区分离", async () => {
  const view = setup();
  await view.user.type(screen.getByLabelText("员工名称"), "原工作区草稿");
  await waitFor(() => expect(view.binding()?.read().displayName).toBe("原工作区草稿"));
  const previous = view.binding()!;
  await view.user.click(screen.getByRole("button", { name: "切换工作区" }));
  await waitFor(() => expect(view.binding()?.workspaceId).toBe("other"));
  expect(previous.apply({ displayName: "迟到结果" })).toBe(false);
  expect(previous.applyGenerated?.("late-proposal", { displayName: "迟到生成结果" })).toBe(false);
  await view.user.click(screen.getByRole("tab", { name: /教它做事/ }));
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("");
  const current = view.binding()!;
  view.unmount();
  expect(current.apply({ instructions: "已离开页面的建议" })).toBe(false);
});

it("人工连续编辑会刷新助手上下文，同时保留当前草稿绑定供撤销使用", async () => {
  const view = setup();
  await waitFor(() => expect(view.binding()).toBeTruthy());
  const original = view.binding();
  await view.user.type(screen.getByLabelText("员工名称"), "最新人工名称");
  expect(screen.getByLabelText("助手当前草稿").textContent).toBe("最新人工名称");
  expect(view.binding()).toBe(original);
  await view.user.clear(screen.getByLabelText("员工名称"));
  expect(screen.getByLabelText("助手当前草稿").textContent).toBe("");
  expect(view.binding()).toBe(original);
});

it("创建请求在途时 Assistant 不能覆盖提交中的真实表单", async () => {
  let reject!: (error: Error) => void;
  vi.mocked(colleagueApi.save).mockReturnValueOnce(new Promise((_, fail) => { reject = fail; }));
  const view = setup();
  await view.user.type(screen.getByLabelText("员工名称"), "正在保存的员工");
  await view.user.type(screen.getByLabelText("角色 Prompt"), "人工定义");
  await waitFor(() => expect(screen.getByRole("combobox", { name: "使用模型" }).textContent).toContain("Coding"));
  await view.user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await view.user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await view.user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(colleagueApi.save).toHaveBeenCalledOnce());
  expect(view.binding()?.apply({ displayName: "不应写入", instructions: "迟到建议" })).toBe(false);
  expect(view.binding()?.applyGenerated?.("busy-proposal", { displayName: "不应生成" })).toBe(false);
  await view.user.click(screen.getByRole("tab", { name: /教它做事/ }));
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("正在保存的员工");
  await act(async () => reject(new Error("offline")));
  expect(await screen.findByRole("alert")).toBeTruthy();
  act(() => { expect(view.binding()?.apply({ instructions: "失败后明确应用的新建议" })).toBe(true); });
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe("失败后明确应用的新建议");
});
