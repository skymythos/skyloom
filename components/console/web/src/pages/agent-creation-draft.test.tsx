// @vitest-environment jsdom
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AgentCreatePage } from "./agent-create-page";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { createMarketplaceAssetDraft, getCurrentIdentity, listCapabilities, listManagedRoleModels, listMarketplaceAssets, listSkillDrafts } from "../lib/http-api";
import { colleagueApi } from "../lib/colleague-api";
import type { Employee } from "../store/colleague-store";
import type { MarketplaceAsset } from "../lib/types";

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
vi.mock("../lib/colleague-api", async importOriginal => { const actual = await importOriginal<typeof import("../lib/colleague-api")>(); return { ...actual, colleagueApi: { ...actual.colleagueApi, save: vi.fn() } }; });
const originalMatchMedia = window.matchMedia;
const modelRef = { gatewayId: "personal", model: "code-model" };
const savedEmployee: Employee = { id: "created", name: "路由保留员工", kind: "specialist", canTrain: true, responsibility: "人工简介", revision: 1, lifecycle: "active", status: "ready", reasons: [] };
beforeEach(() => {
  vi.resetAllMocks();
  vi.spyOn(window, "matchMedia").mockImplementation(query => ({ ...originalMatchMedia(query), matches: query === "(prefers-reduced-motion: reduce)" }));
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "owner", displayName: "Owner", isAdmin: false, workspaceMemberships: [] });
  vi.mocked(listManagedRoleModels).mockResolvedValue({ models: [{ modelRef, displayName: "Coding" }], defaultModelRef: modelRef });
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(listSkillDrafts).mockResolvedValue([]);
  vi.mocked(createMarketplaceAssetDraft).mockResolvedValue({ id: "created" } as MarketplaceAsset);
  vi.mocked(colleagueApi.save).mockResolvedValue(savedEmployee);
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); localStorage.clear(); });

function ScopedPages() {
  const [scope, setScope] = useState(() => new ClientDraftScope("owner", "ws"));
  const navigate = useNavigate();
  const location = useLocation();
  function replaceScope(userId: string, workspaceId: string) {
    scope.clear(); setScope(new ClientDraftScope(userId, workspaceId));
    navigate(`/w/${workspaceId}/my-ai/agents/new`);
  }
  return <ClientDraftScopeContext.Provider value={scope}>
    <button onClick={() => navigate(`/w/${scope.workspaceId}/my-ai?section=employees`)}>到已雇佣</button>
    <button onClick={() => navigate(`/w/${scope.workspaceId}/my-ai/agents/new`)}>回员工创建</button>
    <button onClick={() => replaceScope(scope.userId === "owner" ? "other-owner" : "owner", scope.workspaceId)}>切换用户</button>
    <button onClick={() => replaceScope(scope.userId, scope.workspaceId === "ws" ? "other" : "ws")}>切换工作区</button>
    <button onClick={() => replaceScope("", scope.workspaceId)}>退出</button>
    <output data-testid="location">{location.pathname}{location.search}</output>
    <Routes><Route path="/w/:workspaceId/my-ai/agents/new" element={<AgentCreatePage />} /><Route path="*" element={<div />} /></Routes>
  </ClientDraftScopeContext.Provider>;
}
function setup() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/ws/my-ai/agents/new"]}><ScopedPages /></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  return userEvent.setup();
}
async function goTeach(user: ReturnType<typeof userEvent.setup>) {
  const manualTab = screen.queryByRole("tab", { name: "表单自己创建" });
  if (manualTab) await user.click(manualTab);
  await user.click(screen.getByRole("tab", { name: /教它做事/ }));
}
async function fillTeach(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByLabelText("员工名称"));
  await user.paste("路由保留员工");
  await user.click(screen.getByLabelText("角色 Prompt"));
  await user.paste("完整工作指令");
  await waitFor(() => expect(screen.getByRole("combobox", { name: "使用模型" }).textContent).toContain("Coding"));
}
async function fill(user: ReturnType<typeof userEvent.setup>) {
  await goTeach(user);
  await fillTeach(user);
}
async function finish(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await user.click(screen.getByRole("button", { name: "完成创建" }));
}

it("跨导航保留完整草稿，创建响应丢失后返回重试复用原配置与幂等键", async () => {
  vi.mocked(colleagueApi.save).mockRejectedValueOnce(new Error("response lost"));
  const user = setup();
  await fill(user);
  await user.type(screen.getByLabelText("负责的工作"), "人工简介");
  await finish(user);
  await screen.findByRole("alert");
  const original = vi.mocked(colleagueApi.save).mock.calls[0][0];
  await user.click(screen.getByRole("button", { name: "到已雇佣" }));
  await user.click(screen.getByRole("button", { name: "回员工创建" }));
  await goTeach(user);
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("路由保留员工");
  expect((screen.getByLabelText("负责的工作") as HTMLInputElement).value).toBe("人工简介");
  expect(screen.getByTestId("location").textContent).not.toContain("路由保留员工");
  expect(JSON.stringify(localStorage)).not.toContain("完整工作指令");
  await finish(user);
  await waitFor(() => expect(colleagueApi.save).toHaveBeenCalledTimes(2));
  expect(vi.mocked(colleagueApi.save).mock.calls[1][0]).toEqual(original);
});

it.each(["取消", "保存成功"])("%s 后再次进入开始空草稿并生成新幂等身份", async action => {
  if (action === "取消") vi.mocked(colleagueApi.save).mockRejectedValueOnce(new Error("response lost"));
  const user = setup();
  await fill(user);
  await finish(user);
  if (action === "取消") {
    await screen.findByRole("alert");
    await user.click(screen.getByRole("button", { name: "退出创建" }));
    await user.click(screen.getByRole("button", { name: "放弃草稿" }));
  } else await waitFor(() => expect(screen.getByTestId("location").textContent).toContain("section=employees"));
  const original = vi.mocked(colleagueApi.save).mock.calls[0][0];
  await user.click(screen.getByRole("button", { name: "回员工创建" }));
  await goTeach(user);
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("");
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe("");
  await fillTeach(user);
  await finish(user);
  await waitFor(() => expect(colleagueApi.save).toHaveBeenCalledTimes(2));
  const next = vi.mocked(colleagueApi.save).mock.calls[1][0];
  expect(next.idempotencyKey).not.toBe(original.idempotencyKey);
});

it("在途请求离开再返回保持禁用，离开时成功清理草稿且不抢走导航", async () => {
  let finish!: (employee: Employee) => void;
  vi.mocked(colleagueApi.save).mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
  const user = setup();
  await fill(user);
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await user.click(screen.getByRole("button", { name: "完成创建" }));
  await user.click(screen.getByRole("button", { name: "到已雇佣" }));
  await user.click(screen.getByRole("button", { name: "回员工创建" }));
  await user.click(screen.getByRole("tab", { name: /验收/ }));
  expect((screen.getByRole("button", { name: "正在创建…" }) as HTMLButtonElement).disabled).toBe(true);
  expect(colleagueApi.save).toHaveBeenCalledOnce();
  await user.click(screen.getByRole("button", { name: "到已雇佣" }));
  await act(async () => finish(savedEmployee));
  await waitFor(() => expect(screen.getByTestId("location").textContent).toContain("section=employees"));
  await user.click(screen.getByRole("button", { name: "回员工创建" }));
  await goTeach(user);
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("");
});

it.each(["切换用户", "切换工作区", "退出"])("%s 清理私有草稿并使旧在途结果失效", async action => {
  let resolveCreate!: (employee: Employee) => void;
  vi.mocked(colleagueApi.save).mockReturnValueOnce(new Promise(resolve => { resolveCreate = resolve; }));
  const user = setup();
  await fill(user);
  await finish(user);
  await user.click(screen.getByRole("button", { name: action }));
  await goTeach(user);
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("");
  await act(async () => resolveCreate({ ...savedEmployee, id: "old-owner-result" }));
  expect(screen.getByTestId("location").textContent).not.toContain("old-owner-result");
  if (action !== "退出") {
    await user.click(screen.getByRole("button", { name: action }));
    await goTeach(user);
    expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("");
  }
});
