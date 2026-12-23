// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { AgentPageContextProvider } from "../components/agent-page-context";
import { createMarketplaceAssetDraft, getCurrentIdentity, listCapabilities, listManagedRoleModels, listMarketplaceAssets, listSkillDrafts } from "../lib/http-api";
import { employeesList } from "../api/generated/employee/employee";
import { employeeForm, employeeFormationConfirm, employeeFormationGet, employeeFormationSources } from "../api/generated/employee-learning/employee-learning";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";
import { AgentCreateForm } from "./agent-create-page";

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
vi.mock("../api/generated/employee/employee", () => ({ employeesList: vi.fn() }));
vi.mock("../api/generated/employee-learning/employee-learning", () => ({ employeeForm: vi.fn(), employeeFormationConfirm: vi.fn(), employeeFormationGet: vi.fn(), employeeFormationSources: vi.fn() }));
const model = { gatewayId: "personal", model: "code-model" };
const source = { employeeId: "source-employee", entryId: "entry-1", revision: 3, employeeName: "质量同事", title: "回滚检查", content: "先确认失败边界，再检查回滚步骤和验证结果。", kind: "method", state: "active", evidenceIds: ["evidence-1"], available: true, workspaceId: "ws" };
const preview = { id: "analysis-1", employeeId: "root", revision: 2, state: "awaiting_confirmation", stage: "planning", request: { name: "质量验收", intent: "质量验收", requireConfirmation: true, workspaceId: "ws" }, plan: { name: "验收员工", responsibility: "负责检查交付质量", methodGroups: [["source-employee/entry-1"]] }, sourceDetails: [source], experienceRefs: [{ employeeId: source.employeeId, entryId: source.entryId, revision: source.revision }], artifacts: [] };
const originalMatchMedia = window.matchMedia;
beforeEach(() => {
  vi.resetAllMocks();
  vi.spyOn(window, "matchMedia").mockImplementation(query => ({ ...originalMatchMedia(query), matches: query === "(prefers-reduced-motion: reduce)" }));
  vi.mocked(getCurrentIdentity).mockResolvedValue({ userId: "owner", displayName: "Owner", workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }] } as AuthIdentity);
  vi.mocked(listManagedRoleModels).mockResolvedValue({ models: [{ modelRef: model, displayName: "Coding" }], defaultModelRef: model });
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(listSkillDrafts).mockResolvedValue([]);
  vi.mocked(createMarketplaceAssetDraft).mockResolvedValue({ id: "created-agent" } as MarketplaceAsset);
  vi.mocked(employeesList).mockResolvedValue({ data: [{ employeeId: "root", revision: 1, kind: "root", lifecycle: "active", readiness: { state: "ready" } }] } as never);
  vi.mocked(employeeFormationSources).mockResolvedValue({ data: { items: [source], page: 1, size: 10, total: 1 } } as never);
  vi.mocked(employeeForm).mockResolvedValue({ data: preview } as never);
  vi.mocked(employeeFormationGet).mockResolvedValue({ data: preview } as never);
});
afterEach(() => { vi.restoreAllMocks(); cleanup(); localStorage.clear(); });
function setup(search = "") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/ws/my-ai/agents/new${search}`]}><AgentPageContextProvider><Routes><Route path="/w/:workspaceId/my-ai/agents/new" element={<AgentCreateForm workspaceId="ws" />} /><Route path="*" element={<div />} /></Routes></AgentPageContextProvider></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
  return userEvent.setup();
}
async function analyze(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("tab", { name: "从工作经验学习" }));
  await user.type(await screen.findByRole("textbox", { name: "员工负责什么" }), "质量验收");
  await user.click(await screen.findByRole("checkbox", { name: "选择 回滚检查" }));
  await user.click(screen.getByRole("button", { name: "分析所选经验" }));
  await waitFor(() => { const alert = screen.queryByRole("alert"); if (alert) throw new Error(alert.textContent ?? "analysis failed"); expect(screen.queryByRole("heading", { name: "学习方案已就绪" })).toBeTruthy(); });
}

it("真实经验分析确认后只填入同一正式表单，保存前不发布、雇佣或确认形成", async () => {
  const user = setup();
  await analyze(user);
  expect(employeeForm).toHaveBeenCalledWith(expect.objectContaining({ requireConfirmation: true, experienceRefs: [{ employeeId: source.employeeId, entryId: source.entryId, revision: 3 }] }), expect.anything());
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(employeeFormationConfirm).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "使用方案，编辑员工" }));
  expect((screen.getByLabelText("名称 *") as HTMLInputElement).value).toBe("验收员工");
  expect((screen.getByLabelText("简介 选填") as HTMLInputElement).value).toBe("负责检查交付质量");
  expect((screen.getByLabelText("Prompt") as HTMLTextAreaElement).value).toBe(`负责检查交付质量\n\n回滚检查\n${source.content}`);
  expect(screen.getAllByRole("button", { name: "创建员工" })).toHaveLength(1);
  await user.type(screen.getByLabelText("Prompt"), " 人工确认输出要求。");
  await user.click(screen.getByRole("button", { name: "创建员工" }));
  await waitFor(() => expect(createMarketplaceAssetDraft).toHaveBeenCalledOnce());
  expect(vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0]).toMatchObject({ content: { displayName: "验收员工", defaultModel: model, instructions: expect.stringContaining("人工确认输出要求。") } });
  expect(employeeFormationConfirm).not.toHaveBeenCalled();
});

it("切换保留已有定义，采用学习方案需确认且保留模型、头像和范围", async () => {
  const user = setup();
  await user.type(screen.getByLabelText("名称 *"), "手写草稿");
  await user.type(screen.getByLabelText("Prompt"), "手写职责");
  const avatar = document.querySelector("[data-avatar-preset]")?.getAttribute("data-avatar-preset");
  await analyze(user);
  await user.click(screen.getByRole("tab", { name: "自定义员工" }));
  expect((screen.getByLabelText("名称 *") as HTMLInputElement).value).toBe("手写草稿");
  await user.click(screen.getByRole("tab", { name: "从工作经验学习" }));
  await user.click(screen.getByRole("button", { name: "使用方案，编辑员工" }));
  expect(screen.getByRole("dialog", { name: "更新当前员工草稿？" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "取消" }));
  await user.click(screen.getByRole("tab", { name: "自定义员工" }));
  expect((screen.getByLabelText("Prompt") as HTMLTextAreaElement).value).toBe("手写职责");
  await user.click(screen.getByRole("tab", { name: "从工作经验学习" }));
  await user.click(screen.getByRole("button", { name: "使用方案，编辑员工" }));
  await user.click(screen.getByRole("button", { name: "使用学习方案" }));
  expect((screen.getByLabelText("名称 *") as HTMLInputElement).value).toBe("验收员工");
  expect(document.querySelector("[data-avatar-preset]")?.getAttribute("data-avatar-preset")).toBe(avatar);
  expect(screen.getByRole("combobox", { name: "模型" }).textContent).toContain("Coding");
  expect(screen.getByRole("combobox", { name: "可见范围" }).textContent).toContain("当前工作区");
  expect(employeeForm).toHaveBeenCalledOnce();
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
});

it("旧经验创建意图进入统一学习入口，来源读取失败可重试", async () => {
  vi.mocked(employeeFormationSources).mockRejectedValueOnce({ status: 503 });
  const user = setup("?create=experience");
  expect(screen.getByRole("tab", { name: "从工作经验学习" }).getAttribute("aria-selected")).toBe("true");
  await screen.findByText("工作经验读取失败");
  await user.click(screen.getByRole("button", { name: "重新读取" }));
  expect(await screen.findByRole("checkbox", { name: "选择 回滚检查" })).toBeTruthy();
  expect(employeeForm).not.toHaveBeenCalled();
});


it("迟到的分析响应保留当前表单页签和人工草稿", async () => {
  let finish!: (value: never) => void;
  vi.mocked(employeeForm).mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
  const user = setup();
  await user.click(screen.getByRole("tab", { name: "从工作经验学习" }));
  await user.type(await screen.findByRole("textbox", { name: "员工负责什么" }), "质量验收");
  await user.click(await screen.findByRole("checkbox", { name: "选择 回滚检查" }));
  await user.click(screen.getByRole("button", { name: "分析所选经验" }));
  await waitFor(() => expect(employeeForm).toHaveBeenCalledOnce());
  await user.click(screen.getByRole("tab", { name: "自定义员工" }));
  await user.type(screen.getByLabelText("名称 *"), "手写草稿");
  await act(async () => finish({ data: preview } as never));
  await waitFor(() => expect(screen.getByRole("tab", { name: "自定义员工" }).getAttribute("aria-selected")).toBe("true"));
  expect((screen.getByLabelText("名称 *") as HTMLInputElement).value).toBe("手写草稿");
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
});

it.each(["来源已变化", "已有员工训练"])("恢复%s的方案时阻止填入新草稿", async mode => {
  vi.mocked(employeeFormationGet).mockResolvedValue({ data: { ...preview, ...(mode === "已有员工训练" ? { request: { ...preview.request, training: true } } : { sourceDetails: [{ ...source, available: false, unavailableReason: "revision_changed" }] }) } } as never);
  setup("?method=experience&operation=analysis-1&operationEmployee=root");
  await screen.findByText("当前方案无法用于创建草稿，请重新选择经验并分析。");
  expect(screen.queryByRole("button", { name: "使用方案，编辑员工" })).toBeNull();
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(employeeFormationConfirm).not.toHaveBeenCalled();
});
