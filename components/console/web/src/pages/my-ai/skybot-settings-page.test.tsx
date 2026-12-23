// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { LegacyAboutMeRedirect } from "./my-ai-route";
import { SkyBotSettings, SkyBotSettingsPage } from "./skybot-settings-page";
import { colleagueQueryKey, type ColleagueApi, type Employee } from "../../store/colleague-store";
import { listChatConversations, listDevelopmentEnvironments, listPersonalMemories, startDevelopmentEnvironment } from "../../lib/http-api";
import { currentClientDraftScope } from "../../lib/client-draft-scope";
import { ApiClientError } from "../../api/errors";
import { deleteChatProjectMemory, listChatProjectMemories, listChatProjectMemoryHistory, listChatProjects, restoreChatProjectMemory, upsertChatProjectMemory } from "../../api/chat-projects";
import { personalInstructionsGet, personalInstructionsSave } from "../../api/generated/identity/identity";
import { skybotLocalConnectorClearImportStaging, skybotLocalConnectorGetImportStaging, skybotLocalConnectorStatus } from "../../api/generated/skybot-local-connector/skybot-local-connector";
import { listEmployeeRecalls } from "../../lib/employee-recalls";

vi.mock("../../api/generated/identity/identity", () => ({ personalInstructionsGet: vi.fn(), personalInstructionsSave: vi.fn() }));
vi.mock("../../api/generated/skybot-local-connector/skybot-local-connector", () => ({
  skybotLocalConnectorStatus: vi.fn(),
  skybotLocalConnectorGetImportStaging: vi.fn(),
  skybotLocalConnectorClearImportStaging: vi.fn(),
}));
vi.mock("../../api/chat-projects", () => ({ listChatProjects: vi.fn(), listChatProjectMemories: vi.fn(), upsertChatProjectMemory: vi.fn(), deleteChatProjectMemory: vi.fn(), listChatProjectMemoryHistory: vi.fn(), restoreChatProjectMemory: vi.fn() }));
// 浏览器回归覆盖 Monaco 引擎和 worker；此处保留真实 Markdown 控件与页面组合。
vi.mock("../../components/monaco-file-viewer", () => ({}));
vi.mock("@monaco-editor/react", () => ({ default: ({ value, onChange }: { value: string; onChange: (value: string) => void }) => <textarea aria-label="AGENTS.md" value={value} onChange={event => onChange(event.target.value)} />, loader: { config: vi.fn() } }));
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
vi.mock("../../lib/http-api", () => ({
  listChatConversations: vi.fn().mockResolvedValue([]),
  getChatConversation: vi.fn(),
  listChatQuestions: vi.fn().mockResolvedValue([]),
  listDevelopmentEnvironments: vi.fn().mockResolvedValue([]),
  startDevelopmentEnvironment: vi.fn(),
  getCurrentIdentity: vi
    .fn()
    .mockResolvedValue({
      userId: "alice",
      workspaceMemberships: [{ workspaceId: "ws1" }],
    }),
  listPersonalMemories: vi.fn().mockResolvedValue({items:[],nextCursor:""}),
  listPersonalMemoryRecalls: vi.fn().mockResolvedValue([]),
}));
afterEach(cleanup);
beforeEach(() => {
  window.localStorage.clear();
  vi.mocked(listChatConversations).mockReset().mockResolvedValue([]);
  vi.mocked(listDevelopmentEnvironments).mockReset().mockResolvedValue([]);
  vi.mocked(startDevelopmentEnvironment).mockReset();
  vi.mocked(listPersonalMemories).mockReset().mockResolvedValue({ items: [], nextCursor: "" });
  const draftScope = currentClientDraftScope("ws1");
  draftScope.clear(); draftScope.activate();
  vi.mocked(personalInstructionsGet).mockReset().mockResolvedValue({ code: "ok", info: "", data: { userId: "alice", text: "", enabled: false, revision: 0, updatedAt: "" } });
  vi.mocked(personalInstructionsSave).mockReset().mockImplementation(async input => ({ code: "ok", info: "", data: { userId: "alice", ...input, revision: input.expectedRevision + 1, updatedAt: "now" } }));
  vi.mocked(listChatProjects).mockReset().mockResolvedValue({ items: [], total: 0 });
  vi.mocked(listChatProjectMemories).mockReset().mockResolvedValue({ items: [], nextCursor: "" });
  vi.mocked(upsertChatProjectMemory).mockReset();
  vi.mocked(deleteChatProjectMemory).mockReset();
  vi.mocked(skybotLocalConnectorStatus).mockReset().mockResolvedValue({ code: "ok", info: "", data: { state: "unpaired", environmentTier: "companion", paired: false, online: false, revision: 0, dispatchedDirectories: [] } });
  vi.mocked(skybotLocalConnectorGetImportStaging).mockReset().mockResolvedValue({ code: "ok", info: "", data: { available: false } });
  vi.mocked(skybotLocalConnectorClearImportStaging).mockReset().mockResolvedValue({ code: "ok", info: "", data: { cleared: true } });
});
const scope = { ownerId: "alice", workspaceId: "ws1" };
const root: Employee = { id: "actual-root", name: "FusionBot", kind: "root", responsibility: "协调工作", revision: 1, lifecycle: "active", status: "ready", reasons: [] };
function fixture() {
  const api: ColleagueApi = {
    list: vi.fn().mockResolvedValue({ items: [root], total: 1, page: 1, size: 1 }),
    records: vi.fn().mockResolvedValue({ items: [], total: 0, page: 1, size: 20 }),
    experience: vi.fn().mockResolvedValue({ items: [], nextCursor: "" }),
    get: vi.fn(), save: vi.fn(),   retire: vi.fn(), restore: vi.fn(), history: vi.fn(), correct: vi.fn(), exclude: vi.fn(), form: vi.fn(), learning: vi.fn(), retry: vi.fn(), hire: vi.fn(),
  };
  return api;
}
function HistoryControls() {
  const navigate = useNavigate();
  return <><LocationProbe /><button onClick={() => navigate(-1)}>测试后退</button></>;
}
function renderSettings(api: ColleagueApi, search: string, history = false, previousSearch?: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const entries = [...(previousSearch ? [`/w/ws1/my-ai?${previousSearch}`] : []), `/w/ws1/my-ai?${search}`];
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={entries}><SkyBotSettings {...scope} api={api} />{history && <HistoryControls />}</MemoryRouter></QueryClientProvider>);
  return client;
}
function instructionPackage() {
  const name = new TextEncoder().encode("manifest.json");
  const body = new TextEncoder().encode(JSON.stringify({ schemaVersion: 1, items: [{ id: "a".repeat(64), kind: "instructions", source: "codex", name: "AGENTS.md", text: "本地指令" }] }));
  const directory = 30 + name.length + body.length;
  const end = directory + 46 + name.length;
  const bytes = new Uint8Array(end + 22);
  const view = new DataView(bytes.buffer);
  view.setUint32(0, 0x04034b50, true); view.setUint16(26, name.length, true);
  bytes.set(name, 30); bytes.set(body, 30 + name.length);
  view.setUint32(directory, 0x02014b50, true); view.setUint32(directory + 20, body.length, true); view.setUint32(directory + 24, body.length, true); view.setUint16(directory + 28, name.length, true); bytes.set(name, directory + 46);
  view.setUint32(end, 0x06054b50, true); view.setUint32(end + 8, 0x00010001, true); view.setUint32(end + 12, end - directory, true); view.setUint32(end + 16, directory, true);
  const file = new File([bytes], "skybot-import.zip", { type: "application/zip" });
  Object.defineProperty(file, "arrayBuffer", { value: async () => bytes.buffer });
  return file;
}
describe("SkyBot 员工", () => {
  it("默认显示工作概览，无外层页签并读取真实Root工作与经验", async () => {
    const api = fixture();
    renderSettings(api, "section=skybot");
    expect(await screen.findByRole("heading", { name: "最近协调的工作" })).toBeTruthy();
    expect(screen.queryByRole("tab")).toBeNull();
    expect(screen.getByRole("button", { name: "关于我" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "记住的事" })).toBeTruthy();
    expect(api.records).toHaveBeenCalledWith({ ...scope, employeeId: root.id, page: 1, size: 3 }, expect.any(AbortSignal));
  });

  it("跳过引导后仍可从个人指令进入本机迁移页", async () => {
    renderSettings(fixture(), "section=skybot");
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "暂时跳过" }));
    expect(screen.queryByRole("button", { name: "开始导入" })).toBeNull();
    await user.click(await screen.findByRole("button", { name: "关于我" }));
    await user.click(await screen.findByRole("button", { name: "开始导入" }));
    await screen.findByRole("heading", { name: "导入本机配置" });
    expect(screen.getByRole("button", { name: "导入所选" })).toHaveProperty("disabled", true);
    await user.click(screen.getByRole("button", { name: "关于我" }));
    await user.click(await screen.findByRole("button", { name: "SkyBot" }));
    expect(await screen.findByRole("heading", { name: "最近协调的工作" })).toBeTruthy();
  });

  it("首次引导开始导入，切换关于我后保留 ZIP 和勾选", async () => {
    renderSettings(fixture(), "section=skybot");
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "开始导入" }));
    await user.upload(await screen.findByLabelText("选择迁移包"), instructionPackage());
    const checkbox = await screen.findByRole("checkbox", { name: "AGENTS.md" });
    await waitFor(() => expect(checkbox.getAttribute("aria-checked")).toBe("true"));
    await user.click(checkbox);
    expect(checkbox.getAttribute("aria-checked")).toBe("false");
    await user.click(screen.getByRole("button", { name: "关于我" }));
    await user.click(await screen.findByRole("button", { name: "继续处理" }));
    expect((await screen.findByRole("checkbox", { name: "AGENTS.md" })).getAttribute("aria-checked")).toBe("false");
    expect(personalInstructionsSave).not.toHaveBeenCalled();
  });

  it("AGENTS 独立页面返回概览，保留个人记忆和召回入口", async () => {
    const api = fixture();
    const client = renderSettings(api, "section=skybot&tab=about");
    await screen.findByRole("textbox", { name: "AGENTS.md" });
    expect(api.list).not.toHaveBeenCalled();
    expect(client.getQueryCache().findAll({ queryKey: colleagueQueryKey(scope, "list") })).toHaveLength(0);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "SkyBot" }));
    await user.click(await screen.findByRole("button", { name: "记住的事" }));
    expect(await screen.findByRole("region", { name: "本人通用记忆" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "返回工作概览" }));
    await user.click(screen.getByRole("button", { name: "记忆召回" }));
    expect(await screen.findByRole("region", { name: "记忆与经验召回" })).toBeTruthy();
    expect(listEmployeeRecalls).toHaveBeenCalledWith({ workspaceId: "ws1", employeeId: "actual-root", size: 10 }, expect.any(AbortSignal));
  });

  it("未启用的存量内容只有用户显式保存后启用", async () => {
    vi.mocked(personalInstructionsGet).mockResolvedValue({ code: "ok", info: "", data: { userId: "alice", text: "旧规则", enabled: false, revision: 4, updatedAt: "now" } });
    renderSettings(fixture(), "section=skybot&tab=about");
    await screen.findByText("当前指令尚未启用，保存后启用。");
    expect(personalInstructionsSave).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(personalInstructionsSave).toHaveBeenCalledWith({ text: "旧规则", enabled: true, expectedRevision: 4 }, expect.anything()));
  });
  it("返回概览不会提交未保存草稿", async () => {
    renderSettings(fixture(), "section=skybot&tab=about");
    const editor = await screen.findByRole("textbox", { name: "AGENTS.md" });
    fireEvent.change(editor, { target: { value: "尚未保存" } });
    await userEvent.click(screen.getByRole("button", { name: "SkyBot" }));
    await screen.findByRole("heading", { name: "最近协调的工作" });
    expect(personalInstructionsSave).not.toHaveBeenCalled();
    const before = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(before);
    expect(before.defaultPrevented).toBe(true);
  });
  it("预览快捷键使用最新草稿并阻止浏览器另存，离开页面仍保护草稿", async () => {
    renderSettings(fixture(), "section=skybot&tab=about");
    const editor = await screen.findByRole("textbox", { name: "AGENTS.md" });
    fireEvent.change(editor, { target: { value: "快捷键草稿" } });
    const before = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(before);
    expect(before.defaultPrevented).toBe(true);
    await userEvent.click(screen.getByRole("tab", { name: "预览" }));
    const key = new KeyboardEvent("keydown", { key: "s", ctrlKey: true, bubbles: true, cancelable: true });
    window.dispatchEvent(key);
    expect(key.defaultPrevented).toBe(true);
    await waitFor(() => expect(personalInstructionsSave).toHaveBeenCalledWith({ text: "快捷键草稿", enabled: true, expectedRevision: 0 }, expect.anything()));
  });
  it("限制按 Unicode 码点计数，超限保留草稿且空正文可保存", async () => {
    renderSettings(fixture(), "section=skybot&tab=about");
    const editor = await screen.findByRole("textbox", { name: "AGENTS.md" });
    fireEvent.change(editor, { target: { value: "😀".repeat(6001) } });
    await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
    expect(screen.getByRole("alert").textContent).toContain("6000");
    expect(editor).toHaveProperty("value", "😀".repeat(6001));
    expect(personalInstructionsSave).not.toHaveBeenCalled();
    fireEvent.change(editor, { target: { value: "😀".repeat(6000) } });
    await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(personalInstructionsSave).toHaveBeenCalledTimes(1));
    fireEvent.change(editor, { target: { value: "" } });
    await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(personalInstructionsSave).toHaveBeenLastCalledWith({ text: "", enabled: true, expectedRevision: 1 }, expect.anything()));
  });
  it("冲突后必须读取最新版，保留草稿并以新 revision 再保存", async () => {
    vi.mocked(personalInstructionsSave).mockRejectedValueOnce(new ApiClientError(409, "conflict", "conflict", null));
    renderSettings(fixture(), "section=skybot&tab=about");
    const editor = await screen.findByRole("textbox", { name: "AGENTS.md" });
    fireEvent.change(editor, { target: { value: "我的草稿" } });
    await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
    await screen.findByRole("button", { name: "读取最新版本" });
    expect(screen.getByRole("button", { name: "保存设置" })).toHaveProperty("disabled", true);
    vi.mocked(personalInstructionsGet).mockResolvedValue({ code: "ok", info: "", data: { userId: "alice", text: "服务端", enabled: true, revision: 3, updatedAt: "now" } });
    await userEvent.click(screen.getByRole("button", { name: "读取最新版本" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "读取最新版本" })).toBeNull());
    expect(screen.queryByText("保存失败，请重试。")).toBeNull();
    expect(editor).toHaveProperty("value", "我的草稿");
    await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(personalInstructionsSave).toHaveBeenLastCalledWith({ text: "我的草稿", enabled: true, expectedRevision: 3 }, expect.anything()));
  });
  it("保存响应缺少用户身份时保留草稿并可重试", async () => {
    vi.mocked(personalInstructionsSave).mockResolvedValueOnce({ code: "ok", info: "", data: { text: "服务端", enabled: true, revision: 1, updatedAt: "now" } as never });
    renderSettings(fixture(), "section=skybot&tab=about");
    const editor = await screen.findByRole("textbox", { name: "AGENTS.md" });
    fireEvent.change(editor, { target: { value: "本地草稿" } });
    await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
    await screen.findByText("保存失败，请重试。");
    expect(editor).toHaveProperty("value", "本地草稿");
    await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(personalInstructionsSave).toHaveBeenCalledTimes(2));
    expect(personalInstructionsSave).toHaveBeenLastCalledWith({ text: "本地草稿", enabled: true, expectedRevision: 0 }, expect.anything());
  });
  it("初次读取失败不可保存，5xx 写失败保留草稿可重试", async () => {
    vi.mocked(personalInstructionsGet).mockRejectedValueOnce(new Error("offline"));
    vi.mocked(personalInstructionsSave).mockRejectedValueOnce(new Error("offline"));
    renderSettings(fixture(), "section=skybot&tab=about");
    await screen.findByRole("button", { name: "重试读取" });
    expect(screen.queryByRole("textbox", { name: "AGENTS.md" })).toBeNull();
    expect(screen.getByRole("button", { name: "保存设置" })).toHaveProperty("disabled", true);
    await userEvent.click(screen.getByRole("button", { name: "重试读取" }));
    const editor = await screen.findByRole("textbox", { name: "AGENTS.md" });
    fireEvent.change(editor, { target: { value: "未完成" } });
    await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
    await screen.findByText("保存失败，请重试。");
    expect(editor).toHaveProperty("value", "未完成");
    await userEvent.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(personalInstructionsSave).toHaveBeenCalledTimes(2));
  });
  it("工作记录深链读取Root工作，不再误跳到经验", async () => {
    const api = fixture();
    renderSettings(api, "section=skybot&tab=records", true);
    await screen.findByText("员工已就绪，开始协作即可。");
    expect(api.records).toHaveBeenCalledWith({ ...scope, employeeId: root.id, page: 1, size: 20 }, expect.any(AbortSignal));
    expect(screen.getByLabelText("规范地址").textContent).toBe("/w/ws1/my-ai?section=skybot&tab=records");
    expect(api.experience).not.toHaveBeenCalled();
  });
  it("概览进入 AGENTS，切换预览并保存，返回后保留草稿", async () => {
    renderSettings(fixture(), "section=skybot");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "关于我" }));
    const editor = await screen.findByRole("textbox", { name: "AGENTS.md" });
    fireEvent.change(editor, { target: { value: "# 指令\n保留尾随空格  \n" } });
    expect(screen.getAllByRole("tab")).toHaveLength(2);
    await user.click(screen.getByRole("tab", { name: "预览" }));
    await user.click(screen.getByRole("tab", { name: "源码" }));
    expect(screen.getByRole("textbox", { name: "AGENTS.md" })).toBe(editor);
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(personalInstructionsSave).toHaveBeenCalledWith({ text: "# 指令\n保留尾随空格  \n", enabled: true, expectedRevision: 0 }, expect.anything()));
    await user.click(screen.getByRole("button", { name: "SkyBot" }));
    await user.click(await screen.findByRole("button", { name: "关于我" }));
    expect(await screen.findByRole("textbox", { name: "AGENTS.md" })).toHaveProperty("value", "# 指令\n保留尾随空格  \n");
  });
  it("工作经验保留受限正文和真实范围，筛选无结果仍可清除", async () => {
    const api = fixture();
    vi.mocked(api.experience).mockImplementation(async input => ({
      items: input.status === "excluded" ? [] : [{
        id: "restricted", employeeId: root.id, title: "授权来源摘要", kind: "instruction", scope: "当前工作区", status: "effective", revision: 3,
        executionScope: { workspaceId: "ws1" }, gaps: [], evidenceRefs: [],
      }], nextCursor:"",
    }));
    renderSettings(api, "section=skybot&tab=memory");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", {name: "经验"}));
    expect(await screen.findByText("授权来源摘要")).toBeTruthy();
    expect(screen.queryByText("协作中积累的")).toBeNull();
    expect(screen.queryByRole("button", { name: "修改 授权来源摘要" })).toBeNull();
    expect(screen.getByRole("button", { name: "更多 授权来源摘要" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "忘记 授权来源摘要" })).toBeTruthy();
    await user.click(screen.getByRole("combobox", { name: "经验状态筛选" }));
    await user.click(screen.getByRole("option", { name: "已排除" }));
    expect(await screen.findByText("没有符合筛选的工作经验。")).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "经验状态筛选" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "清除筛选" }));
    expect(await screen.findByText("授权来源摘要")).toBeTruthy();
    expect(api.experience).toHaveBeenLastCalledWith(expect.objectContaining({ status: "all", cursor: "" }), expect.any(AbortSignal));
  });
  it("个人记忆读取失败保留错误和重试，仍可独立查看工作经验", async () => {
    vi.mocked(listPersonalMemories).mockRejectedValue(new Error("unavailable"));
    renderSettings(fixture(), "section=skybot&tab=memory");
    await screen.findByRole("button", { name: "重试读取" });
    expect(screen.queryByText(/^暂无通用记忆/)).toBeNull();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", {name: "经验"}));
    expect(await screen.findByText(/^暂无工作经验/)).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
  });
  it("子页签同次鼠标与焦点事件只写一次历史，后退一次回到记忆", async () => {
    renderSettings(fixture(), "section=skybot&tab=memory", true);
    expect(
      await screen.findByRole("region", { name: "本人通用记忆" }),
    ).toBeTruthy();
    await userEvent.setup().click(await screen.findByRole("tab", {name: "经验"}));
    expect(await screen.findByText(/^暂无工作经验/)).toBeTruthy();
    expect(screen.getByLabelText("规范地址").textContent).toBe("/w/ws1/my-ai?section=skybot&tab=memory&memorySource=experience");
    await userEvent.setup().click(screen.getByRole("button", { name: "测试后退" }));
    expect(
      await screen.findByRole("region", { name: "本人通用记忆" }),
    ).toBeTruthy();
    expect(
      screen
        .getByRole("tab", { name: "记忆" }).getAttribute("aria-selected") === "true"
        ? "true"
        : "false",
    ).toBe("true");
    expect(screen.getByLabelText("规范地址").textContent).toBe("/w/ws1/my-ai?section=skybot&tab=memory");
    expect(screen.queryByText(/^暂无工作经验/)).toBeNull();
  });
  it("独立历史视图可返回概览再进入召回，来源记忆查询保留浏览器历史", async () => {
    renderSettings(fixture(), "section=skybot&tab=memory&memoryId=entry", true);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", {name: "经验"}));
    await screen.findByText(/^暂无工作经验/);
    await user.click(screen.getByRole("button", { name: "返回工作概览" }));
    await user.click(screen.getByRole("button", { name: "记忆召回" }));
    await screen.findByRole("region", { name: "记忆与经验召回" });
    await user.click(screen.getByRole("button", { name: "测试后退" }));
    await screen.findByRole("heading", { name: "最近协调的工作" });
    await user.click(screen.getByRole("button", { name: "测试后退" }));
    expect(await screen.findByText(/^暂无工作经验/)).toBeTruthy();
  });
  it("没有 Root 时不借专业员工身份读取个人记忆", async () => {
    const api = fixture();
    vi.mocked(api.list).mockResolvedValue({ items: [{ ...root, id: "specialist", kind: "specialist" }], total: 1, page: 1, size: 1 });
    renderSettings(api, "section=skybot&tab=memory");
    expect(await screen.findByText("当前无法读取 SkyBot 身份")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "本人通用记忆" })).toBeNull();
    expect(api.experience).not.toHaveBeenCalled();
  });
  it("无 tab 的经验深链切回通用记忆时仍停留在记住的事，后退恢复经验", async () => {
    renderSettings(fixture(), "section=skybot&memorySource=experience", true);
    await screen.findByText(/^暂无工作经验/);
    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", {name: "记忆"}));
    expect(
      await screen.findByRole("region", { name: "本人通用记忆" }),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "返回工作概览" })).toBeTruthy();
    expect(screen.getByLabelText("规范地址").textContent).toContain("tab=memory");
    await user.click(screen.getByRole("button", { name: "测试后退" }));
    expect(await screen.findByText(/^暂无工作经验/)).toBeTruthy();
  });
});

function LocationProbe() { const location = useLocation(); return <output aria-label="规范地址">{location.pathname}{location.search}</output>; }
it.each([
  ["about-me", "/w/ws1/my-ai?section=skybot&tab=about"],
  ["memory&tab=unknown", "/w/ws1/my-ai?section=skybot&tab=memory"],
  ["memory&tab=recalls&memoryId=entry", "/w/ws1/my-ai?section=skybot&tab=recalls&memoryId=entry"],
])("旧 SkyBot 地址 %s 保留页签和条目定位", async (search, target) => {
  render(<MemoryRouter initialEntries={[`/w/ws1/skybot?section=${search}`]}><Routes><Route path="/w/:workspaceId/skybot" element={<SkyBotSettingsPage />} /><Route path="/w/:workspaceId/my-ai" element={<LocationProbe />} /></Routes></MemoryRouter>);
  await waitFor(() => expect(screen.getByLabelText("规范地址").textContent).toBe(target));
});

it("旧个人记忆条目链接保留定位参数", async () => {
  const client = new QueryClient();
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/ws1/my-memory?memoryId=m1"]}><Routes><Route path="/w/:workspaceId/my-memory" element={<LegacyAboutMeRedirect />} /><Route path="/w/:workspaceId/my-ai" element={<LocationProbe />} /></Routes></MemoryRouter></QueryClientProvider>);
  const address = await screen.findByLabelText("规范地址");
  const url = new URL(address.textContent!, "http://localhost");
  expect(url.searchParams.get("section")).toBe("skybot");
  expect(url.searchParams.get("tab")).toBe("memory");
  expect(url.searchParams.get("memoryId")).toBe("m1");
});

it.each([
  ["/account/ai-work-preferences", "about"],
  ["/w/ws1/ai-work-preferences", "about"],
  ["/account/ai-work-preferences?memoryId=m1", "memory"],
  ["/account/ai-work-preferences?tab=recalls", "recalls"],
])("个人设置入口 %s 保持正确默认页签", async (entry, tab) => {
  const client = new QueryClient();
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[entry]}><Routes>
    <Route path="/account/ai-work-preferences" element={<LegacyAboutMeRedirect />} />
    <Route path="/w/:workspaceId/ai-work-preferences" element={<LegacyAboutMeRedirect />} />
    <Route path="/w/:workspaceId/my-ai" element={<LocationProbe />} />
  </Routes></MemoryRouter></QueryClientProvider>);
  const address = await screen.findByLabelText("规范地址");
  const url = new URL(address.textContent!, "http://localhost");
  expect(url.searchParams.get("tab")).toBe(tab);
});

it("记住的事支持记忆/项目记忆/经验三页签与按项目草稿隔离，409 重读后可保存", async () => {
  vi.mocked(listChatProjects).mockResolvedValue({
    total: 2,
    items: [
      { id: "proj-a", userId: "alice", workspaceId: "ws1", kind: "project", name: "项目 A", rootPath: "/repo/a", mainConversationId: "chat-a", revision: 1, archived: false, createdAt: "2026-11-16T00:00:00Z", updatedAt: "2026-11-16T00:00:00Z" },
      { id: "proj-b", userId: "alice", workspaceId: "ws1", kind: "repository", name: "仓库 B", rootPath: "/repo/b", mainConversationId: "chat-b", revision: 2, archived: false, createdAt: "2026-11-16T00:00:00Z", updatedAt: "2026-11-16T00:00:00Z" },
    ],
  });
  vi.mocked(listChatProjectMemories).mockImplementation(async (_ws, projectId) => ({
    nextCursor: "",
    items: projectId === "proj-a"
      ? [{ id: "pm-1", projectId: "proj-a", title: "旧标题", content: "旧结论", sourceStatus: "manual", revision: 1, disabled: false, createdAt: "2026-11-16T00:00:00Z", updatedAt: "2026-11-16T00:00:00Z" }]
      : [{ id: "pm-2", projectId: "proj-b", title: "仓库规则", content: "只读保护", sourceStatus: "manual", revision: 1, disabled: false, createdAt: "2026-11-16T00:00:00Z", updatedAt: "2026-11-16T00:00:00Z" }],
  }));
  renderSettings(fixture(), "section=skybot&tab=memory", true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("tab", { name: "项目记忆" }));
  expect(await screen.findByText("旧标题")).toBeTruthy();
  expect(screen.getByLabelText("规范地址").textContent).toContain("memorySource=project");
  const projectChat = await screen.findByRole("link", { name: "返回 项目 A 会话" });
  expect(projectChat.getAttribute("href")).toBe("/w/ws1/chat?mode=agent&project=proj-a&conversation=chat-a");
  await user.click(screen.getByRole("button", { name: "编辑" }));
  const contentBox = screen.getByRole("textbox", { name: "记忆内容" });
  await user.clear(contentBox);
  await user.type(contentBox, "项目 A 的草稿内容");
  await user.click(screen.getByRole("tab", { name: "仓库 B" }));
  await screen.findByText("仓库规则");
  expect((screen.getByRole("textbox", { name: "记忆内容" }) as HTMLTextAreaElement).value).toBe("");
  await user.click(screen.getByRole("tab", { name: "项目 A" }));
  expect((screen.getByRole("textbox", { name: "记忆内容" }) as HTMLTextAreaElement).value).toBe("项目 A 的草稿内容");
  vi.mocked(upsertChatProjectMemory).mockRejectedValueOnce(new ApiClientError(409, "conflict", "Revision conflict", null));
  await user.click(screen.getByRole("button", { name: "保存修改" }));
  await screen.findByRole("alert");
  expect((screen.getByRole("textbox", { name: "记忆内容" }) as HTMLTextAreaElement).value).toBe("项目 A 的草稿内容");
  vi.mocked(listChatProjectMemories).mockResolvedValueOnce({
    nextCursor: "",
    items: [{ id: "pm-1", projectId: "proj-a", title: "旧标题", content: "服务端新版本", sourceStatus: "manual", revision: 4, disabled: false, createdAt: "2026-11-16T00:00:00Z", updatedAt: "2026-11-16T00:00:00Z" }],
  });
  vi.mocked(upsertChatProjectMemory).mockResolvedValueOnce({ id: "pm-1", projectId: "proj-a", title: "旧标题", content: "项目 A 的草稿内容", sourceStatus: "manual", revision: 5, disabled: false, createdAt: "2026-11-16T00:00:00Z", updatedAt: "2026-11-16T00:00:00Z" });
  await user.click(screen.getByRole("button", { name: "重读当前版本" }));
  await user.click(screen.getByRole("button", { name: "保存修改" }));
  await waitFor(() => expect(upsertChatProjectMemory).toHaveBeenLastCalledWith(expect.objectContaining({ projectId: "proj-a", id: "pm-1", content: "项目 A 的草稿内容", expectedRevision: 4 })));
});

it("层级划分说明 Popover 非模态展示并在一键跳转后切入全局 AGENTS.md", async () => {
  renderSettings(fixture(), "section=skybot&tab=overview", true);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "层级划分说明" }));
  expect(screen.getByText("SkyBot 能力与作用域边界")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "管理全局 AGENTS.md" }));
  expect(await screen.findByRole("textbox", { name: "AGENTS.md" })).toBeTruthy();
  expect(screen.getByLabelText("规范地址").textContent).toBe("/w/ws1/my-ai?section=skybot&tab=about");
});

describe("SkyBot 个人 Sandbox 离线状态收敛与原位启动", () => {
  const stoppedEnv = {
    id: "env-1",
    name: "personal-sandbox",
    status: "stopped",
    desiredState: "stopped",
    ready: false,
    generation: 0,
    managedServices: [],
  } as unknown as Awaited<ReturnType<typeof listDevelopmentEnvironments>>[number];

  const readyEnv = {
    ...stoppedEnv,
    status: "running",
    desiredState: "running",
    ready: true,
    generation: 1,
    managedServices: [{ id: "workspace-api", health: { state: "healthy", checkedAt: new Date().toISOString() } }],
  } as unknown as Awaited<ReturnType<typeof listDevelopmentEnvironments>>[number];

  it("Sandbox 已停止时收敛三处报错为单条启动横幅，保留 Task 与指令记录，点击启动后自动加载", async () => {
    const offlineRoot: Employee = { ...root, status: "needs_capability", reasons: ["execution_environment_unavailable"] };
    let currentEnv = stoppedEnv;
    vi.mocked(listDevelopmentEnvironments).mockImplementation(async () => [currentEnv]);
    vi.mocked(startDevelopmentEnvironment).mockImplementation(async () => {
      currentEnv = readyEnv;
      return readyEnv;
    });
    const api = fixture();
    vi.mocked(api.list)
      .mockResolvedValueOnce({ items: [offlineRoot], total: 1, page: 1, size: 1 })
      .mockResolvedValue({ items: [root], total: 1, page: 1, size: 1 });
    vi.mocked(api.records).mockResolvedValue({
      items: [{ id: "task-rec", goal: "定时巡检任务", status: "success", contribution: "", details: [], taskHref: "/w/ws1/tasks/t-1" }],
      total: 1,
      page: 1,
      size: 3,
      unavailableSources: ["personal_sandbox"],
    });
    vi.mocked(api.experience).mockResolvedValue({
      items: [{ id: "exp-instr", employeeId: root.id, title: "交付前核对清单", content: "必须先跑完检查", revision: 1, kind: "instruction", scope: "当前工作区", status: "effective", gaps: [], evidenceRefs: [] }],
      nextCursor: "",
      unavailableSources: ["personal_sandbox"],
    });

    renderSettings(api, "section=skybot");

    const banner = await screen.findByRole("status", { name: "个人云电脑状态" });
    expect(within(banner).getByText("个人云电脑已停止")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.queryByText("服务暂不可用，请稍后重试。")).toBeNull();
    expect(screen.queryByText(/无法读取来源会话/)).toBeNull();
    expect(listChatConversations).not.toHaveBeenCalled();

    expect(screen.getByText("个人云电脑启动后，将自动检查最近会话中的待确认或待答复事项。")).toBeTruthy();
    expect(screen.getByText("定时巡检任务")).toBeTruthy();
    expect(screen.getByText("来自个人会话的工作记录将在个人云电脑启动后一并显示。")).toBeTruthy();
    expect(screen.getByText("交付前核对清单")).toBeTruthy();
    expect(screen.getByText("来自个人会话的经验将在个人云电脑启动后一并显示。")).toBeTruthy();

    const user = userEvent.setup();
    await user.click(within(banner).getByRole("button", { name: "启动云电脑" }));
    await waitFor(() => expect(startDevelopmentEnvironment).toHaveBeenCalledWith("env-1"));
    await waitFor(() => expect(screen.queryByRole("status", { name: "个人云电脑状态" })).toBeNull());
    await waitFor(() => expect(listChatConversations).toHaveBeenCalledWith("ws1", "agent_session"));
    expect(await screen.findByText("已检查的会话中暂无待确认或待答复事项。")).toBeTruthy();
  });

  it("Sandbox 已停止且无可展示非会话记录时，不误报完全为空", async () => {
    const offlineRoot: Employee = { ...root, status: "needs_capability", reasons: ["execution_environment_unavailable"] };
    vi.mocked(listDevelopmentEnvironments).mockResolvedValue([stoppedEnv]);
    const api = fixture();
    vi.mocked(api.list).mockResolvedValue({ items: [offlineRoot], total: 1, page: 1, size: 1 });
    vi.mocked(api.records).mockResolvedValue({ items: [], total: 0, page: 1, size: 3, unavailableSources: ["personal_sandbox"] });
    vi.mocked(api.experience).mockResolvedValue({ items: [], nextCursor: "", unavailableSources: ["personal_sandbox"] });

    renderSettings(api, "section=skybot");

    await screen.findByRole("status", { name: "个人云电脑状态" });
    expect(screen.getByText("暂无非会话来源的工作记录；个人会话中的记录将在个人云电脑启动后显示。")).toBeTruthy();
    expect(screen.getByText("暂无非会话来源的经验；从个人会话提炼的经验将在个人云电脑启动后显示。")).toBeTruthy();
    expect(screen.queryByText(/还没有工作记录/)).toBeNull();
    expect(screen.queryByText(/有用的方法会逐步沉淀在这里/)).toBeNull();
  });

  it("尚未创建个人 Sandbox 时提供前往个人 Sandbox 链接，且不阻塞关于我与记住的事", async () => {
    const offlineRoot: Employee = { ...root, status: "needs_capability", reasons: ["execution_environment_unavailable"] };
    vi.mocked(listDevelopmentEnvironments).mockResolvedValue([]);
    const api = fixture();
    vi.mocked(api.list).mockResolvedValue({ items: [offlineRoot], total: 1, page: 1, size: 1 });

    renderSettings(api, "section=skybot");

    const banner = await screen.findByRole("status", { name: "个人云电脑状态" });
    expect(within(banner).getByText("尚未准备个人云电脑")).toBeTruthy();
    expect(within(banner).getByRole("link", { name: "前往个人云电脑" }).getAttribute("href")).toBe("/w/ws1/development-environments");

    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "记住的事" }));
    expect(await screen.findByRole("tab", { name: "记忆" })).toBeTruthy();
    expect(screen.queryByRole("status", { name: "个人云电脑状态" })).toBeNull();

    await user.click(screen.getByRole("button", { name: "返回工作概览" }));
    await screen.findByRole("status", { name: "个人云电脑状态" });
    await user.click(screen.getByRole("button", { name: "关于我" }));
    expect(await screen.findByRole("textbox", { name: "AGENTS.md" })).toBeTruthy();
    expect(screen.queryByRole("status", { name: "个人云电脑状态" })).toBeNull();
  });

  it("普通服务端故障继续显示红色错误与重试按钮", async () => {
    const api = fixture();
    vi.mocked(api.records).mockRejectedValue(new ApiClientError(500, "employee.operation_failed", "Server error", null));
    renderSettings(api, "section=skybot");
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(screen.getByRole("button", { name: "重试读取" })).toBeTruthy();
    expect(screen.queryByRole("status", { name: "个人云电脑状态" })).toBeNull();
  });

  it("真实父子组合进入工作区协作召回时以手风琴列表替代下拉并支持切换展开", async () => {
    vi.mocked(listEmployeeRecalls).mockResolvedValue({
      items: [
        {
          id: "r-1",
          employeeId: root.id,
          workspaceId: "ws1",
          conversationId: "conv-1",
          turnId: "turn-1",
          query: "[E2E Echo API](fusion-capability://mcp/e2e-r6-openapi-mcp) Reply only OK",
          createdAt: "2026-12-01T10:21:00Z",
          memoryStatus: "recorded",
          experienceStatus: "recorded",
          selected: [{ kind: "memory", id: "mem-1", revision: 1, title: "仅输出精确文本", content: "按指令只回 OK" }],
        },
        {
          id: "r-2",
          employeeId: root.id,
          workspaceId: "ws1",
          conversationId: "conv-2",
          turnId: "turn-2",
          query: "第二条协作召回指令",
          createdAt: "2026-12-01T10:04:00Z",
          memoryStatus: "recorded",
          experienceStatus: "recorded",
          selected: [],
        },
      ],
      hasMore: false,
    });
    renderSettings(fixture(), "section=skybot&tab=recalls", true);
    expect(await screen.findByRole("region", { name: "记忆与经验召回" })).toBeTruthy();
    expect(screen.getAllByRole("heading", { level: 1, name: /SkyBot/ })).toHaveLength(1);
    expect(screen.getByRole("button", { name: "返回工作概览" })).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "刷新记录" })).toHaveLength(1);
    expect(screen.queryByRole("combobox")).toBeNull();
    const firstRow = await screen.findByRole("button", { name: /Reply only OK/, expanded: true });
    expect(within(firstRow).getByText("MCP · E2E Echo API")).toBeTruthy();
    const secondRow = screen.getByRole("button", { name: /第二条协作召回指令/, expanded: false });
    await userEvent.setup().click(secondRow);
    await waitFor(() => expect(screen.getByRole("button", { name: /第二条协作召回指令/, expanded: true })).toBeTruthy());
    expect(screen.getByLabelText("规范地址").textContent).toContain("recallId=r-2");
  });

  it("从个人设置入口携带 from=account 进入 SkyBot 时保留返回个人设置链接", async () => {
    vi.mocked(personalInstructionsGet).mockResolvedValue({ code: "ok", info: "", data: { userId: "alice", text: "# 全局指令", enabled: true, revision: 1, updatedAt: "2026-11-16T00:00:00Z" } });
    const user = userEvent.setup();
    renderSettings(fixture(), "section=skybot&tab=about&from=account");
    const backLink = await screen.findByRole("link", { name: "返回个人设置" });
    expect(backLink.getAttribute("href")).toBe("/account/profile");
    await user.click(screen.getByRole("button", { name: "SkyBot" }));
    const overviewBack = await screen.findByRole("link", { name: "返回个人设置" });
    expect(overviewBack.getAttribute("href")).toBe("/account/profile");
  });

  it("项目记忆面板展示已停用条目并支持重新启用与版本历史恢复", async () => {
    vi.mocked(listChatProjects).mockResolvedValue({
      total: 1,
      items: [{ id: "proj-a", userId: "alice", workspaceId: "ws1", kind: "project", name: "项目 A", rootPath: "/repo/a", mainConversationId: "chat-a", revision: 1, archived: false, createdAt: "2026-11-16T00:00:00Z", updatedAt: "2026-11-16T00:00:00Z" }],
    });
    const disabledItem = { id: "pm-disabled", projectId: "proj-a", title: "停用规则", content: "当前停用正文", sourceStatus: "manual" as const, revision: 3, disabled: true, createdAt: "2026-11-16T00:00:00Z", updatedAt: "2026-11-16T00:00:00Z" };
    vi.mocked(listChatProjectMemories).mockResolvedValue({ items: [disabledItem], nextCursor: "" });
    vi.mocked(upsertChatProjectMemory).mockResolvedValueOnce({ ...disabledItem, disabled: false, revision: 4 });
    vi.mocked(listChatProjectMemoryHistory).mockResolvedValueOnce({
      items: [{ id: "v1", revision: 1, title: "初版规则", content: "恢复后的初版正文", event: "ADD", updatedAt: "2026-11-16T00:00:00Z" }],
      nextCursor: "",
    });
    vi.mocked(restoreChatProjectMemory).mockResolvedValueOnce({ ...disabledItem, title: "初版规则", content: "恢复后的初版正文", revision: 5 });

    const user = userEvent.setup();
    renderSettings(fixture(), "section=skybot&tab=memory", true);
    await user.click(await screen.findByRole("tab", { name: "项目记忆" }));
    expect(await screen.findByText("停用规则")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "启用" }));
    await waitFor(() => expect(upsertChatProjectMemory).toHaveBeenCalledWith(expect.objectContaining({
      id: "pm-disabled",
      disabled: false,
      expectedRevision: 3,
    })));

    await user.click(screen.getByRole("button", { name: "历史记录" }));
    const historyDialog = await screen.findByRole("dialog", { name: "历史记录" });
    await user.click(await within(historyDialog).findByRole("radio", { name: "历史记录 1" }));
    await user.click(within(historyDialog).getByRole("button", { name: "恢复所选版本" }));
    await waitFor(() => expect(restoreChatProjectMemory).toHaveBeenCalledWith(expect.objectContaining({
      workspaceId: "ws1",
      projectId: "proj-a",
      id: "pm-disabled",
      revision: 1,
      expectedRevision: 3,
    })));
  });
});
