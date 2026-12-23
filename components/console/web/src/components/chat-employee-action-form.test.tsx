// @vitest-environment jsdom
import type { ComponentProps } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useEmployeeDraftBinding } from "./employee/employee-draft-context";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { AgentCreatePage } from "../pages/agent-create-page";
import { AgentPageContextProvider } from "./agent-page-context";
import { MarketplaceAgentDetailPage } from "../pages/marketplace-agent-detail-page";
import { employeeAvatarPresets } from "./employee/employee-avatar";
import type { FusionManagedRole } from "../pages/fusion-managed-role";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { completeChatActionForm, createMarketplaceAssetDraft, getCurrentIdentity, listManagedRoleModels, listCapabilities, listMarketplaceAssets, listSkillDrafts, getMarketplaceAsset, saveMarketplaceAssetDraft, requestHTTPEnvelope } from "../lib/http-api";
import { colleagueApi } from "../lib/colleague-api";
import type { Employee } from "../store/colleague-store";
import type { AuthIdentity, ChatActionProposal, MarketplaceAsset } from "../lib/types";
import { translate } from "../lib/i18n";
import { ConsolePreferencesProvider } from "./console-preferences";
import { EmployeeActionForm } from "./chat-employee-action-form";
import { visibleEmployeeActionProposals } from "./employee/employee-action-proposals";
import type { FusionManagedCapabilityRef } from "../pages/fusion-managed-role";

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn());
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", async importOriginal => ({ ...await importOriginal<typeof import("../lib/http-api")>(), completeChatActionForm: vi.fn(), createMarketplaceAssetDraft: vi.fn(), getCurrentIdentity: mockGetCurrentIdentity, listManagedRoleModels: vi.fn(), listCapabilities: vi.fn(), listMarketplaceAssets: vi.fn(), listSkillDrafts: vi.fn(), requestHTTPEnvelope: vi.fn(), getMarketplaceAsset: vi.fn(), saveMarketplaceAssetDraft: vi.fn() }));
vi.mock("../lib/colleague-api", () => ({ colleagueApi: { save: vi.fn() } }));
const model = { gatewayId: "personal", model: "code-model" };
const member: AuthIdentity = { userId: "owner", displayName: "Owner", isAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }] };
const savedEmployee: Employee = { id: "created", name: "调研专员", kind: "specialist", canTrain: true, responsibility: "", revision: 1, lifecycle: "active", status: "ready", reasons: [] };
const originalMatchMedia = window.matchMedia;
const proposal: ChatActionProposal = { id: "agent-proposal-1", conversationId: "c", turnId: "t", workspaceId: "ws", userId: "owner", kind: "employee.create", summary: "创建调研专员", payload: { workspaceId: "ws", assetName: "agent-0123456789ab", displayName: "调研专员", description: "做带来源的调研", instructions: "先拆问题，再逐项收集证据。" }, status: "pending", revision: 1, createdAt: "", updatedAt: "" };

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(listCapabilities).mockResolvedValue([]);
  vi.mocked(listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(listSkillDrafts).mockResolvedValue([]);
  vi.spyOn(window, "matchMedia").mockImplementation(query => ({ ...originalMatchMedia(query), matches: query === "(prefers-reduced-motion: reduce)" }));
  vi.mocked(getCurrentIdentity).mockResolvedValue(member);
  vi.mocked(requestHTTPEnvelope).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
  vi.mocked(listManagedRoleModels).mockResolvedValue({ models: [{ modelRef: model, displayName: "Coding" }], defaultModelRef: model });
  vi.mocked(createMarketplaceAssetDraft).mockResolvedValue({ id: "created-agent" } as MarketplaceAsset);
  vi.mocked(colleagueApi.save).mockResolvedValue(savedEmployee);
  vi.mocked(completeChatActionForm).mockResolvedValue({ ...proposal, status: "applied" });
});
afterEach(() => { vi.restoreAllMocks(); cleanup(); localStorage.clear(); });

function DraftProposal({ source, ...props }: ComponentProps<typeof EmployeeActionForm> & { source: "current" | "history" | "missing" }) {
  const draft = useEmployeeDraftBinding(props.workspaceId);
  return <EmployeeActionForm {...props} sourceDraftId={source === "current" ? draft?.draftId : source === "history" ? "previous-draft" : undefined} />;
}

function DraftProposals({ items, source, ...props }: Omit<ComponentProps<typeof EmployeeActionForm>, "proposal"> & { items: ChatActionProposal[]; source: "current" | "history" | "missing" }) {
  const draft = useEmployeeDraftBinding(props.workspaceId);
  return visibleEmployeeActionProposals(items, () => source === "current" ? draft?.draftId : undefined).map(item => <DraftProposal {...props} source={source} key={item.id} proposal={item} />);
}

function setup(value: ChatActionProposal | ChatActionProposal[] = proposal, page: "none" | "unbound" | "bound" | "editing" = "none", source: "current" | "history" | "missing" = "current") {
  const onReject = vi.fn();
  const onCompleted = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const proposals = Array.isArray(value) ? value : [value];
  const content = (items: ChatActionProposal[]) => <>{page === "editing" ? <MarketplaceAgentDetailPage /> : page !== "none" && <AgentCreatePage />}<DraftProposals items={items} source={source} workspaceId="ws" onReject={onReject} rejecting={false} onCompleted={onCompleted} /></>;
  const path = page === "editing" ? "/w/ws/my-ai/agents/existing" : "/w/ws/my-ai/agents/new?method=form";
  const tree = (items: ChatActionProposal[]) => <ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><Routes><Route path={page === "editing" ? "/w/:workspaceId/my-ai/agents/:assetId" : "/w/:workspaceId/my-ai/agents/new"} element={(page === "bound" || page === "editing") ? <AgentPageContextProvider>{content(items)}</AgentPageContextProvider> : content(items)} /></Routes></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>;
  const view = render(tree(proposals));
  return { user: userEvent.setup(), onReject, onCompleted, show: (items: ChatActionProposal[]) => view.rerender(tree(items)) };
}

it("最终教学详情只读展示完整定义，编辑弹窗读取原值且只有保存写入已有资产", async () => {
  const content: FusionManagedRole = { agentKind: "fusion_managed_role", schemaVersion: "v1", name: "persisted-agent", displayName: "已有员工", description: "原简介", version: "3.2.1", instructions: "原工作指令", avatarPreset: employeeAvatarPresets[0], roles: ["developer", "reviewer"], defaultModel: model, capabilityRefs: [{ kind: "skill", name: "review", assetId: "11111111-1111-4111-8111-111111111111", version: "2.1.0", digest: "sha256:" + "a".repeat(64) }] };
  const asset: MarketplaceAsset = { id: "existing", kind: "agent", name: "persisted-agent", displayName: "已有员工", scope: "workspace", maintenanceWorkspaceId: "ws", status: "active", authorUserId: "owner", maintainerUserIds: [], draft: { content, revision: 7, updatedBy: "owner", updatedAt: "2026-11-06T00:00:00Z" }, releases: [], revision: 7, tagRevision: 0, createdAt: "2026-11-06T00:00:00Z", updatedAt: "2026-11-06T00:00:00Z" };
  vi.mocked(getMarketplaceAsset).mockResolvedValue(asset);
  vi.mocked(saveMarketplaceAssetDraft).mockImplementation(async input => ({ ...asset, displayName: input.displayName ?? asset.displayName, revision: 8, draft: { ...asset.draft!, content: input.content, revision: 8 } }));
  const suggestedSkill = capabilityAsset("extra-review", "skill", "22222222-2222-4222-8222-222222222222");
  catalogAssets([suggestedSkill]);
  const suggestedRef = capabilityRef(suggestedSkill);
  const { user } = setup({ ...proposal, payload: { ...proposal.payload, capabilityRefs: [suggestedRef] } }, "editing");
  expect(await screen.findByRole("tab", { name: /教它做事/ })).toBeTruthy();
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe(content.instructions);
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).disabled).toBe(true);
  expect(screen.getByRole("button", { name: "审阅并创建" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "应用到当前草稿" })).toBeNull();
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(saveMarketplaceAssetDraft).not.toHaveBeenCalled();
  await user.click(await screen.findByRole("button", { name: "基本信息" }));
  const editor = await screen.findByRole("dialog", { name: "编辑 Agent" });
  expect((within(editor).getByLabelText("Prompt") as HTMLTextAreaElement).value).toBe(content.instructions);
  await user.type(within(editor).getByLabelText("Prompt"), "\n人工补充。");
  await user.click(within(editor).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(saveMarketplaceAssetDraft).toHaveBeenCalledOnce());
  expect(saveMarketplaceAssetDraft).toHaveBeenCalledWith({ assetId: "existing", scope: "workspace", targetScope: "workspace", workspaceId: "ws", expectedRevision: 7, displayName: "已有员工", content: { ...content, instructions: `${content.instructions}\n人工补充。` } });
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "编辑 Agent" })).toBeNull());
});

it("待确认时只展示草稿卡片，不创建员工；拒绝交给上层处理", async () => {
  const { user, onReject } = setup();
  expect(screen.getByText("调研专员")).toBeTruthy();
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  await waitFor(() => expect((screen.getByRole("button", { name: "拒绝" }) as HTMLButtonElement).disabled).toBe(false));
  await user.click(screen.getByRole("button", { name: "拒绝" }));
  expect(onReject).toHaveBeenCalledOnce();
});

it("用户审阅预填表单并提交后，以提案固定的资源名创建草稿并回传回执", async () => {
  const { user, onCompleted } = setup();
  await waitFor(() => expect((screen.getByRole("button", { name: "审阅并创建" }) as HTMLButtonElement).disabled).toBe(false));
  await user.click(screen.getByRole("button", { name: "审阅并创建" }));
  expect((screen.getByLabelText("名称 *") as HTMLInputElement).value).toBe("调研专员");
  expect((screen.getByLabelText("Prompt") as HTMLTextAreaElement).value).toBe("先拆问题，再逐项收集证据。");
  await waitFor(() => expect(screen.getByRole("combobox", { name: "模型" }).textContent).toContain("Coding"));
  await user.click(screen.getByRole("button", { name: "创建员工" }));
  await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledOnce());
  expect(vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0]).toMatchObject({ kind: "agent", name: "agent-0123456789ab", displayName: "调研专员" });
  expect(completeChatActionForm).toHaveBeenCalledWith("ws", "agent-proposal-1", 1, "action-form:agent-proposal-1:receipt", { resourceKind: "employee_definition", resourceId: "created-agent", link: "/w/ws/my-ai/agents/created-agent" });
  await waitFor(() => expect(onCompleted).toHaveBeenCalledOnce());
});

it("草稿已创建但回执失败时只重试回执，不再创建第二份草稿", async () => {
  vi.mocked(completeChatActionForm).mockRejectedValueOnce(new Error("offline"));
  const { user } = setup();
  await waitFor(() => expect((screen.getByRole("button", { name: "审阅并创建" }) as HTMLButtonElement).disabled).toBe(false));
  await user.click(screen.getByRole("button", { name: "审阅并创建" }));
  await waitFor(() => expect(screen.getByRole("combobox", { name: "模型" }).textContent).toContain("Coding"));
  await user.click(screen.getByRole("button", { name: "创建员工" }));
  await user.click(await screen.findByRole("button", { name: "重试确认" }));
  await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledTimes(2));
  expect(createMarketplaceAssetDraft).toHaveBeenCalledOnce();
});

it("已应用的提案链接到新建的员工，已拒绝的提案说明未创建", () => {
  setup({ ...proposal, status: "applied", result: { resourceKind: "employee_definition", resourceId: "created-agent", link: "/w/ws/my-ai/agents/created-agent" } });
  expect(screen.getByRole("link", { name: /查看员工/ }).getAttribute("href")).toBe("/w/ws/my-ai/agents/created-agent");
  cleanup();
  setup({ ...proposal, status: "rejected" });
  expect(screen.getByText("已拒绝，未创建员工。")).toBeTruthy();
});

const recovered = { id: "created-agent", kind: "agent", name: "agent-0123456789ab", authorUserId: "owner", status: "active" } as MarketplaceAsset;
function listing(data: MarketplaceAsset[], total: number) { return { code: "ok", info: "", data, total }; }

it.each(["创建响应丢失", "回执失败"])("%s后重新挂载恢复已有资源，仅由用户确认回执", async (failure) => {
  if (failure === "创建响应丢失") vi.mocked(createMarketplaceAssetDraft).mockRejectedValueOnce(new Error("offline"));
  else vi.mocked(completeChatActionForm).mockRejectedValueOnce(new Error("offline"));
  const first = setup();
  await waitFor(() => expect((screen.getByRole("button", { name: "审阅并创建" }) as HTMLButtonElement).disabled).toBe(false));
  await first.user.click(screen.getByRole("button", { name: "审阅并创建" }));
  await waitFor(() => expect(screen.getByRole("combobox", { name: "模型" }).textContent).toContain("Coding"));
  await first.user.click(screen.getByRole("button", { name: "创建员工" }));
  if (failure === "创建响应丢失") await screen.findByText(/创建失败/);
  else await screen.findByText(/确认记录失败/);
  cleanup();
  vi.mocked(requestHTTPEnvelope).mockImplementation(async (_alias, params) => listing(params.scope === "workspace" ? [recovered] : [], params.scope === "workspace" ? 1 : 0) as never);
  vi.mocked(completeChatActionForm).mockClear();
  const { user } = setup();
  const retry = await screen.findByRole("button", { name: "重试确认" });
  expect(screen.getByRole("link", { name: "查看员工" }).getAttribute("href")).toContain("created-agent");
  expect(completeChatActionForm).not.toHaveBeenCalled();
  await user.click(retry);
  await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledOnce());
  expect(createMarketplaceAssetDraft).toHaveBeenCalledOnce();
});

it("查找第二页且不绑定其他用户或名称的资源", async () => {
  const others = Array.from({ length: 100 }, (_, i) => ({ ...recovered, id: `other-${i}`, name: i === 0 ? recovered.name : `other-${i}`, authorUserId: "someone-else" }));
  vi.mocked(requestHTTPEnvelope).mockImplementation(async (_alias, params) => listing(params.scope === "public" ? params.page === 1 ? others : [recovered] : [], params.scope === "public" ? 101 : 0) as never);
  setup();
  expect(await screen.findByRole("button", { name: "重试确认" })).toBeTruthy();
  expect(vi.mocked(requestHTTPEnvelope).mock.calls.some(([, params]) => params.scope === "public" && params.page === 2)).toBe(true);
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
});

it("分页失败时阻止创建与拒绝，重试成功后才允许继续", async () => {
  const others = Array.from({ length: 100 }, (_, i) => ({ ...recovered, id: `other-${i}`, name: `other-${i}` }));
  vi.mocked(requestHTTPEnvelope).mockImplementation(async (_alias, params) => {
    if (params.scope === "workspace" && params.page === 1) return listing(others, 101) as never;
    if (params.scope === "workspace" && params.page === 2) throw new Error("offline");
    return listing([], 0) as never;
  });
  const { user } = setup();
  await screen.findByText(/无法确认员工草稿是否已创建/);
  expect((screen.getByRole("button", { name: "审阅并创建" }) as HTMLButtonElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: "拒绝" }) as HTMLButtonElement).disabled).toBe(true);
  vi.mocked(requestHTTPEnvelope).mockResolvedValue(listing([], 0) as never);
  await user.click(screen.getByRole("button", { name: "重试检查" }));
  await waitFor(() => expect((screen.getByRole("button", { name: "审阅并创建" }) as HTMLButtonElement).disabled).toBe(false));
});

it("同名其他作者与不同名称不绑定", async () => {
  vi.mocked(requestHTTPEnvelope).mockImplementation(async (_alias, params) => listing(params.scope === "workspace" ? [{ ...recovered, authorUserId: "other" }, { ...recovered, id: "other-name", name: "different" }] : [], params.scope === "workspace" ? 2 : 0) as never);
  setup();
  await waitFor(() => expect((screen.getByRole("button", { name: "审阅并创建" }) as HTMLButtonElement).disabled).toBe(false));
  expect(screen.queryByRole("button", { name: "重试确认" })).toBeNull();
});

it.each(["total缺失", "total变化", "重复ID"])("%s时无法证明完整，阻止创建和拒绝", async mode => {
  const first = Array.from({ length: 100 }, (_, i) => ({ ...recovered, id: `asset-${i}`, name: `asset-${i}` }));
  vi.mocked(requestHTTPEnvelope).mockImplementation(async (_alias, params) => {
    if (params.scope !== "workspace") return listing([], 0) as never;
    if (mode === "total缺失") return { code: "ok", info: "", data: [] } as never;
    if (params.page === 1) return listing(first, 101) as never;
    return listing([mode === "重复ID" ? first[0] : { ...recovered, id: "next", name: "next" }], mode === "total变化" ? 102 : 101) as never;
  });
  setup();
  await screen.findByText(/无法确认员工草稿是否已创建/);
  expect((screen.getByRole("button", { name: "审阅并创建" }) as HTMLButtonElement).disabled).toBe(true);
  expect((screen.getByRole("button", { name: "拒绝" }) as HTMLButtonElement).disabled).toBe(true);
});


it("真实创建页与 Assistant 弹窗并存时提交按钮只关联自己的表单", async () => {
  const { user } = setup(proposal, "unbound");
  await user.click(screen.getByRole("tab", { name: /教它做事/ }));
  await user.type(screen.getByLabelText("员工名称"), "页面原有草稿");
  await user.type(screen.getByLabelText("角色 Prompt"), "保留页面原有工作指令");
  const review = screen.getByRole("button", { name: "审阅并创建" });
  await waitFor(() => expect((review as HTMLButtonElement).disabled).toBe(false));
  await user.click(review);
  const dialog = screen.getByRole("dialog", { name: "创建员工" });
  const save = within(dialog).getByRole("button", { name: "创建员工" }) as HTMLButtonElement;
  const dialogForm = within(dialog).getByLabelText("名称 *").closest("form");
  expect(save.form).toBe(dialogForm);
  const ids = [...document.querySelectorAll("[id]")].map(element => element.id);
  expect(new Set(ids).size).toBe(ids.length);
  await waitFor(() => expect(within(dialog).getByRole("combobox", { name: "模型" }).textContent).toContain("Coding"));
  await user.click(save);
  await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledOnce());
  expect(createMarketplaceAssetDraft).toHaveBeenCalledOnce();
  expect(vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0]).toMatchObject({ displayName: "调研专员", content: { instructions: "先拆问题，再逐项收集证据。" } });
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("页面原有草稿");
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe("保留页面原有工作指令");
});

it.each(["history", "missing"] as const)("%s 来源的员工提案不得自动覆盖当前草稿，明确应用后才回填", async source => {
  const { user, show } = setup([], "bound", source);
  await user.click(screen.getByRole("tab", { name: /教它做事/ }));
  await user.type(screen.getByLabelText("员工名称"), "当前手写员工");
  await user.type(screen.getByLabelText("角色 Prompt"), "保留当前手写指令");
  show([proposal]);
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("当前手写员工");
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe("保留当前手写指令");
  expect(completeChatActionForm).not.toHaveBeenCalled();expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "应用到当前草稿" }));
  await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledOnce());
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("调研专员");
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe(proposal.payload.instructions);
});

it("当前创建页自动填入 Assistant 生成内容，无弹窗且唯一页面保存才创建", async () => {
  const skill = { id: "11111111-1111-4111-8111-111111111111", kind: "skill", name: "review", displayName: "真实审查技能", scope: "workspace", status: "active", authorUserId: "owner", latestVersion: "2.1.0", releases: [{ version: "2.1.0", digest: "sha256:" + "a".repeat(64), content: {} }] } as MarketplaceAsset;
  vi.mocked(listMarketplaceAssets).mockImplementation(async input => input.kind === "skill" && input.scope === "workspace" ? [skill] : []);
  const { user, show } = setup([], "bound");
  await user.click(screen.getByRole("tab", { name: /教它做事/ }));
  await user.click(screen.getByRole("button", { name: "选择 Skills" }));
  await user.click(await screen.findByRole("checkbox", { name: "真实审查技能" }));
  await user.click(screen.getByRole("button", { name: "完成" }));
  await user.type(screen.getByLabelText("员工名称"), "已有员工草稿");
  await user.type(screen.getByLabelText("角色 Prompt"), "原有工作指令");
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  show([proposal]);
  await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledOnce());
  expect(screen.queryByRole("dialog")).toBeNull();
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("调研专员");
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe("先拆问题，再逐项收集证据。");
  await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledWith("ws", proposal.id, proposal.revision, `action-form:${proposal.id}:receipt`, { resourceKind: "employee_draft", resourceId: proposal.id }));
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  await user.type(screen.getByLabelText("角色 Prompt"), " 保留人工调整。");
  await waitFor(() => expect(screen.getByRole("combobox", { name: "使用模型" }).textContent).toContain("Coding"));
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(colleagueApi.save).toHaveBeenCalledOnce());
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(vi.mocked(colleagueApi.save).mock.calls[0][0]).toMatchObject({ displayName: "调研专员", configuration: { defaultModel: model, capabilities: [{ kind: "skill", assetId: skill.id, name: "review", version: "2.1.0", digest: "sha256:" + "a".repeat(64) }], instructions: "先拆问题，再逐项收集证据。 保留人工调整。" } });
});


it("连续应用两份 Assistant 调整，各自确认草稿应用且最终只保存最新表单一次", async () => {
  const second = { ...proposal, id: "proposal-2", summary: "补充工作边界", payload: { ...proposal.payload, assetName: "agent-second", instructions: "先拆问题，再逐项收集证据。外部发布前先确认。" } };
  const { user, show } = setup([proposal], "bound");
  await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledTimes(1));
  await user.type(screen.getByLabelText("负责的工作"), "人工补充");
  show([proposal, second]);
  await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledTimes(2));
  expect(vi.mocked(completeChatActionForm).mock.calls.map(call => call[4])).toEqual([{ resourceKind: "employee_draft", resourceId: proposal.id }, { resourceKind: "employee_draft", resourceId: second.id }]);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe(second.payload.instructions);
  expect(screen.getAllByText("建议已应用到编辑草稿")).toHaveLength(1);
  expect(screen.getAllByRole("button", { name: "撤销本次应用" })).toHaveLength(1);
  await user.click(screen.getByRole("button", { name: "下一步，选择 MCP" }));
  await user.click(screen.getByRole("button", { name: "下一步，试做验收" }));
  await user.click(screen.getByRole("button", { name: "完成创建" }));
  await waitFor(() => expect(colleagueApi.save).toHaveBeenCalledOnce());
  expect(vi.mocked(colleagueApi.save).mock.calls[0][0].configuration).toMatchObject({ instructions: second.payload.instructions, defaultModel: model });
});

it("草稿应用回执失败后重试仅确认，保留应用后人工编辑", async () => {
  vi.mocked(completeChatActionForm).mockRejectedValueOnce(new Error("offline"));
  const { user } = setup(proposal, "bound");
  await screen.findByText("内容已填入草稿，但确认记录失败。重试确认不会再次覆盖表单。");
  await user.type(screen.getByLabelText("角色 Prompt"), " 保留手写补充。");
  await user.click(screen.getByRole("button", { name: "重试确认" }));
  await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledTimes(2));
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe("先拆问题，再逐项收集证据。 保留手写补充。");
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
});

it("自动填入无预览确认，撤销仅恢复 Assistant 修改后未再手改的字段", async () => {
  const { user, show } = setup([], "bound");
  await user.click(screen.getByRole("tab", { name: /教它做事/ }));
  await user.type(screen.getByLabelText("员工名称"), "手写名称");
  await user.type(screen.getByLabelText("负责的工作"), "手写简介");
  await user.type(screen.getByLabelText("角色 Prompt"), "手写指令");
  show([proposal]);
  await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledOnce());
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.queryByRole("button", { name: "预览建议" })).toBeNull();
  await user.type(screen.getByLabelText("角色 Prompt"), "人工补充");
  await user.click(screen.getByRole("button", { name: "撤销本次应用" }));
  expect((screen.getByLabelText("员工名称") as HTMLInputElement).value).toBe("手写名称");
  expect((screen.getByLabelText("负责的工作") as HTMLInputElement).value).toBe("手写简介");
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe("先拆问题，再逐项收集证据。人工补充");
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(completeChatActionForm).toHaveBeenCalledOnce();
});

it("草稿应用的历史回执明确尚待页面保存，不生成不存在的员工详情链接", () => {
  setup({ ...proposal, status: "applied", result: { resourceKind: "employee_draft", resourceId: proposal.id } });
  expect(screen.getByText("建议已应用到编辑草稿")).toBeTruthy();
  expect(screen.queryByRole("link", { name: "查看员工" })).toBeNull();
  expect(screen.queryByText("员工草稿已创建：调研专员")).toBeNull();
});

it("回执失败后关闭重开助手不重复填入，保留人工编辑并仅重试回执", async () => {
  vi.mocked(completeChatActionForm).mockRejectedValueOnce(new Error("offline"));
  const { user, show } = setup(proposal, "bound");
  await screen.findByText("内容已填入草稿，但确认记录失败。重试确认不会再次覆盖表单。");
  await user.type(screen.getByLabelText("角色 Prompt"), " 保留手写内容。");
  show([]);
  show([proposal]);
  await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledTimes(2));
  expect((screen.getByLabelText("角色 Prompt") as HTMLTextAreaElement).value).toBe(`${proposal.payload.instructions} 保留手写内容。`);
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
  expect(screen.queryByRole("dialog")).toBeNull();
});

function capabilityAsset(name: string, kind: "skill" | "mcp", id: string): MarketplaceAsset {
  return { id, kind, name, displayName: name, scope: "workspace", status: "active", authorUserId: "owner", latestVersion: "1.0.0", releases: [{ version: "1.0.0", digest: "sha256:" + "a".repeat(64), content: kind === "mcp" ? { mcpServers: { docs: { type: "remote", url: "https://docs.example.test/mcp" } } } : {} }] } as MarketplaceAsset;
}
const capabilityRef = (asset: MarketplaceAsset): FusionManagedCapabilityRef => ({ kind: asset.kind as "skill" | "mcp", assetId: asset.id, name: asset.name, version: "1.0.0", digest: "sha256:" + "a".repeat(64) });
function catalogAssets(assets: MarketplaceAsset[]) {
  vi.mocked(listMarketplaceAssets).mockImplementation(async input => input.scope === "workspace" ? assets.filter(asset => asset.kind === input.kind) : []);
}

it("建议累加真实 Skill/MCP、保留手选能力，撤销只移除本次新增且保留后续手选", async () => {
  const assets = [capabilityAsset("existing-skill", "skill", "11111111-1111-4111-8111-111111111111"), capabilityAsset("suggested-skill", "skill", "22222222-2222-4222-8222-222222222222"), capabilityAsset("suggested-mcp", "mcp", "33333333-3333-4333-8333-333333333333"), capabilityAsset("manual-mcp", "mcp", "44444444-4444-4444-8444-444444444444")];
  catalogAssets(assets);
  const { user, show } = setup([], "bound");
  await user.click(screen.getByRole("tab", { name: /教它做事/ }));
  await user.click(screen.getByRole("button", { name: "选择 Skills" }));
  await user.click(await screen.findByRole("checkbox", { name: "existing-skill" }));
  await user.click(screen.getByRole("button", { name: "完成" }));
  const refs = assets.slice(0, 3).map(capabilityRef);
  show([{ ...proposal, payload: { ...proposal.payload, capabilityRefs: [...refs, refs[1]] } }]);
  await waitFor(() => expect(completeChatActionForm).toHaveBeenCalledOnce());
  expect(screen.getByText("existing-skill")).toBeTruthy();
  expect(screen.getAllByText("suggested-skill")).toHaveLength(1);
  await user.click(screen.getByRole("tab", { name: /接入系统/ }));
  await user.click(screen.getByRole("button", { name: "选择 MCP" }));
  expect((await screen.findByRole("checkbox", { name: "suggested-mcp" })).getAttribute("aria-checked")).toBe("true");
  await user.click(screen.getByRole("checkbox", { name: "manual-mcp" }));
  await user.click(screen.getByRole("button", { name: "完成" }));
  await user.click(screen.getByRole("button", { name: "撤销本次应用" }));
  await user.click(screen.getByRole("tab", { name: /教它做事/ }));
  expect(screen.queryByText("suggested-skill")).toBeNull();
  expect(screen.getByText("existing-skill")).toBeTruthy();
  await user.click(screen.getByRole("tab", { name: /接入系统/ }));
  await user.click(screen.getByRole("button", { name: "选择 MCP" }));
  expect((await screen.findByRole("checkbox", { name: "suggested-mcp" })).getAttribute("aria-checked")).toBe("false");
  expect(screen.getByRole("checkbox", { name: "manual-mcp" }).getAttribute("aria-checked")).toBe("true");
  expect(createMarketplaceAssetDraft).not.toHaveBeenCalled();
});

it("独立审阅表单预填建议能力，唯一提交同时保存两个 Skill 和两个 MCP", async () => {
  const assets = [capabilityAsset("skill-one", "skill", "11111111-1111-4111-8111-111111111111"), capabilityAsset("skill-two", "skill", "22222222-2222-4222-8222-222222222222"), capabilityAsset("mcp-one", "mcp", "33333333-3333-4333-8333-333333333333"), capabilityAsset("mcp-two", "mcp", "44444444-4444-4444-8444-444444444444")];
  catalogAssets(assets);
  const capabilityRefs = assets.map(capabilityRef);
  const { user } = setup({ ...proposal, payload: { ...proposal.payload, capabilityRefs } });
  const review = screen.getByRole("button", { name: "审阅并创建" });
  await waitFor(() => expect((review as HTMLButtonElement).disabled).toBe(false));
  await user.click(review);
  await waitFor(() => expect(screen.getByRole("combobox", { name: "模型" }).textContent).toContain("Coding"));
  await user.click(screen.getByRole("button", { name: "创建员工" }));
  await waitFor(() => expect(createMarketplaceAssetDraft).toHaveBeenCalledOnce());
  expect(vi.mocked(createMarketplaceAssetDraft).mock.calls[0][0].content).toMatchObject({ capabilityRefs });
});
