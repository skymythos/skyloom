// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { BrowserPreviewPanel } from "./browser-preview-panel";
import { ProjectIDEWorkspace } from "./project-ide-workspace";
import { clearSessionEditorState } from "./session-editor-state";
import { type BrowserPreviewCommand, type BrowserPreviewEnvironment, type BrowserPreviewStatus } from "../lib/browser-preview-api";
import { SessionFileCommands } from "../lib/session-file-commands";
import type { SessionFilesAccess } from "./session-files-panel";
import { type ProjectIDEAPI } from "../lib/project-ide-api";

const environment = { id: "environment", ownerId: "owner", generation: 7 };
const clients: QueryClient[] = [];
const initial = (extra: Partial<BrowserPreviewStatus> = {}): BrowserPreviewStatus => ({ state: "stopped", generation: 7, revision: 2, installed: true, downloadedBytes: 0, totalBytes: 0, updatedAt: "2026-11-13T00:00:00Z", ...extra });
const running = (extra: Partial<BrowserPreviewStatus> = {}) => {
  const base = "/api/v1/browser-preview/environment/view/7/session/";
  return initial({ state: "running", revision: 3, sessionId: "session", viewUrl: `${base}vnc.html?autoconnect=true&path=${encodeURIComponent(base.slice(1) + "websockify")}`, ...extra });
};
const ok = (data: unknown) => new Response(JSON.stringify({ code: "ok", info: "", data }), { headers: { "Content-Type": "application/json" } });
let state: BrowserPreviewStatus;
let commands: BrowserPreviewCommand[];
let control: (command: BrowserPreviewCommand) => Promise<Response>;
let status: (url: string) => Promise<Response>;
function mount(element: React.ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } }); clients.push(client);
  const tree = (children: React.ReactNode) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
  const view = render(tree(element));
  return { ...view, client, rerender: (next: React.ReactNode) => view.rerender(tree(next)) };
}
const panel = (env: BrowserPreviewEnvironment = environment, active = true) => <BrowserPreviewPanel environment={env} workspaceId="workspace" conversationId="conversation" active={active} />;
async function stopBrowser() {
  await userEvent.click(screen.getByRole("button", { name: "更多浏览器操作" }));
  await userEvent.click(screen.getByRole("menuitem", { name: "关闭浏览器" }));
}
beforeEach(() => {
  state = initial(); commands = [];
  control = async command => { state = command.action === "stop" ? initial({ revision: 4 }) : command.action === "start" ? running() : state; return ok(state); };
  status = async () => ok(state);
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (url.endsWith("/control")) { const command = JSON.parse(String(init?.body)) as BrowserPreviewCommand; commands.push(command); return control(command); }
    if (url.includes("browser-preview")) return status(url);
    if (url.includes("session-files-list")) return ok({ files: [] });
    if (url.includes("clone-list")) return ok({ jobs: [] });
    if (url.includes("repositories")) return ok({ repositories: [], truncated: false });
    return ok({});
  }));
});
afterEach(() => { cleanup(); clients.forEach(client => client.clear()); clients.length = 0; clearSessionEditorState(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

describe("真实工作区与浏览器面板", () => {
  it("接管失败后保持只读与接管入口，重试成功才恢复人工操作", async () => {
    state = running({ agentSupported: true, agentControl: true, agentViewOnly: true, viewUrl: running().viewUrl + "&view_only=true" });
    let failed = true;
    control = async command => {
      if (command.action === "agent-disable" && failed) {
        failed = false;
        state = running({ revision: 4, agentSupported: true, agentControl: false, agentViewOnly: true, viewUrl: running().viewUrl + "&view_only=true" });
        return new Response(JSON.stringify({ code: "unavailable", data: null }), { status: 502 });
      }
      state = running({ revision: 5, agentSupported: true, agentControl: false, agentViewOnly: false });
      return ok(state);
    };
    mount(panel()); await screen.findByText("Skybot 控制已开启");
    await userEvent.click(screen.getByRole("button", { name: "接管浏览器" }));
    await screen.findByText("请接管浏览器以恢复人工操作");
    expect(screen.getByRole("button", { name: "输入文字" }).getAttribute("aria-disabled")).toBe("true");
    await userEvent.click(screen.getByRole("button", { name: "输入文字" }));
    expect(screen.queryByRole("dialog", { name: "输入文字" })).toBeNull();
    expect(screen.getByTitle("云电脑浏览器画面").getAttribute("src")).toContain("view_only=true");
    await userEvent.click(screen.getByRole("button", { name: "接管浏览器" }));
    await screen.findByText("浏览器运行中");
    expect(commands.map(command => command.action)).toEqual(["agent-disable", "agent-disable"]);
    expect(commands[1]).toMatchObject({ expectedRevision: 4, sessionId: "session" });
    expect(screen.getByRole("button", { name: "输入文字" }).getAttribute("aria-disabled")).toBeNull();
    expect(screen.getByTitle("云电脑浏览器画面").getAttribute("src")).not.toContain("view_only=true");
  });
  it("允许 Skybot 后切换只读画面，其他会话可接管并恢复人工输入", async () => {
    state = running({ agentSupported: true });
    control = async command => {
      if (command.action === "agent-enable") state = running({ revision: 4, agentSupported: true, agentControl: true, agentWorkspaceId: command.workspaceId, agentConversationId: command.conversationId, viewUrl: running().viewUrl + "&view_only=true" });
      if (command.action === "agent-disable") state = running({ revision: 5, agentSupported: true, agentControl: false });
      return ok(state);
    };
    const view = mount(panel()); await screen.findByText("浏览器运行中");
    await userEvent.click(screen.getByRole("button", { name: "允许 Skybot 操作" }));
    await screen.findByText("Skybot 控制已开启");
    expect(commands[0]).toMatchObject({ action: "agent-enable", workspaceId: "workspace", conversationId: "conversation", generation: 7, sessionId: "session", expectedRevision: 3 });
    expect(screen.getByTitle("云电脑浏览器画面").getAttribute("src")).toContain("view_only=true");
    expect(screen.getByRole("button", { name: "输入文字" }).getAttribute("aria-disabled")).toBe("true");
    await userEvent.click(screen.getByRole("button", { name: "输入文字" }));
    expect(screen.queryByRole("dialog", { name: "输入文字" })).toBeNull();
    view.rerender(<BrowserPreviewPanel environment={environment} workspaceId="workspace" conversationId="other" active />);
    await userEvent.click(screen.getByRole("button", { name: "接管浏览器" }));
    await screen.findByText("浏览器运行中");
    expect(commands[1]).toMatchObject({ action: "agent-disable", generation: 7, sessionId: "session", expectedRevision: 4 });
    expect(commands[1].workspaceId).toBeUndefined(); expect(commands[1].conversationId).toBeUndefined();
    expect(screen.getByTitle("云电脑浏览器画面").getAttribute("src")).not.toContain("view_only=true");
    expect(screen.getByRole("button", { name: "输入文字" }).getAttribute("aria-disabled")).toBeNull();
  });
  it("旧运行时提示更新且不发送接管命令；失败保持原状态", async () => {
    state = running(); const view = mount(panel()); await screen.findByText("浏览器运行中");
    await userEvent.click(screen.getByRole("button", { name: "允许 Skybot 操作" }));
    await screen.findByText("当前云电脑不支持 Skybot 控制，请更新运行时。");
    expect(commands).toEqual([]);
    state = running({ agentSupported: true });
    await act(async () => { await view.client.invalidateQueries({ queryKey: ["browser-preview"] }); });
    control = async () => new Response(JSON.stringify({ code: "unavailable", data: null }), { status: 502 });
    await userEvent.click(screen.getByRole("button", { name: "允许 Skybot 操作" }));
    await screen.findByText("浏览器暂不可用，请检查个人环境后重试。");
    expect(screen.getByRole("button", { name: "允许 Skybot 操作" })).toBeTruthy();
    expect(screen.queryByText("Skybot 控制已开启")).toBeNull();
  });
  it("切换会话期间迟到的启用请求保留发起会话并允许新会话接管", async () => {
    state = running({ agentSupported: true }); let finish!: (response: Response) => void;
    control = command => command.action === "agent-enable" ? new Promise(resolve => { finish = resolve; }) : Promise.resolve(ok(running({ revision: 5, agentSupported: true })));
    const view = mount(panel()); await screen.findByText("浏览器运行中");
    await userEvent.click(screen.getByRole("button", { name: "允许 Skybot 操作" }));
    view.rerender(<BrowserPreviewPanel environment={environment} workspaceId="workspace" conversationId="other" active />);
    state = running({ revision: 4, agentSupported: true, agentControl: true, agentWorkspaceId: "workspace", agentConversationId: "conversation", viewUrl: running().viewUrl + "&view_only=true" });
    await act(async () => { finish(ok(state)); });
    await screen.findByText("Skybot 控制已开启");
    expect(commands[0].conversationId).toBe("conversation");
    await userEvent.click(screen.getByRole("button", { name: "接管浏览器" }));
    await screen.findByText("浏览器运行中");
    expect(commands[1].action).toBe("agent-disable");
  });
  it("从工作区浏览器页签读取状态，未点击开启不启动下载或服务", async () => {
    const ide: ProjectIDEAPI = { status: vi.fn().mockResolvedValue({ running: false, generation: 7, previewAvailable: false }), open: vi.fn(), command: vi.fn(), events: vi.fn(), listPreviews: vi.fn().mockResolvedValue([]), registerPreview: vi.fn(), revokePreview: vi.fn() };
    mount(<ProjectIDEWorkspace workspaceId="workspace" conversationId="conversation" projectId="project" active browserEnvironment={environment} api={ide} />);
    await userEvent.click(screen.getByRole("tab", { name: "浏览器" }));
    await screen.findByText("浏览器已关闭");
    expect(commands).toEqual([]);
    expect(ide.open).not.toHaveBeenCalled();
    expect(ide.listPreviews).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("button", { name: "打开浏览器" }));
    await screen.findByTitle("云电脑浏览器画面");
    expect(commands[0]).toMatchObject({ action: "start", generation: 7, expectedRevision: 2, workspaceId: "workspace", conversationId: "conversation" });
  });
  it("明确开启关闭使用状态快照CAS，重连只换画面不再start", async () => {
    mount(panel()); await screen.findByText("浏览器已关闭");
    await userEvent.click(screen.getByRole("button", { name: "打开浏览器" }));
    const frame = await screen.findByTitle("云电脑浏览器画面");
    await userEvent.click(screen.getByRole("button", { name: "重新连接画面" }));
    await waitFor(() => expect(screen.getByTitle("云电脑浏览器画面")).not.toBe(frame));
    expect(commands.filter(x => x.action === "start")).toHaveLength(1);
    await stopBrowser();
    await screen.findByText("浏览器已关闭");
    expect(commands.at(-1)).toMatchObject({ action: "stop", generation: 7, expectedRevision: 3, sessionId: "session" });
    expect(screen.queryByTitle("云电脑浏览器画面")).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "打开浏览器" })));
  });
  it.each(["downloading", "starting"] as const)("%s 展示真实进度/阶段，只允许关闭", async value => {
    state = initial({ state: value, downloadedBytes: 1048576, totalBytes: 2097152 }); mount(panel());
    await screen.findByText(value === "downloading" ? "正在下载浏览器" : "正在启动浏览器…");
    expect(screen.queryByRole("button", { name: "打开浏览器" })).toBeNull();
    expect(screen.queryByRole("button", { name: "关闭浏览器" })).toBeNull();
    if (value === "downloading") expect(screen.getByText("已下载 1 MiB / 2 MiB")).toBeTruthy();
    expect(commands).toHaveLength(0);
    await stopBrowser();
    expect(commands[0]).toMatchObject({ action: "stop", generation: 7, expectedRevision: 2 });
  });
  it("共享工具栏按组提供画面操作，方向键导航且输入关闭后回到原操作", async () => {
    state = running(); mount(panel()); await screen.findByText("浏览器运行中");
    const toolbar = screen.getByRole("toolbar", { name: "浏览器工具栏" });
    const buttons = within(toolbar).getAllByRole("button");
    expect(buttons.map(button => button.getAttribute("aria-label"))).toEqual(["重新连接画面", "输入文字", "在新窗口打开浏览器画面", "允许 Skybot 操作", "更多浏览器操作"]);
    expect(within(toolbar).getByRole("group", { name: "浏览器画面操作" }).contains(buttons[1])).toBe(true);
    expect(toolbar.getAttribute("aria-controls")).toBe(screen.getByTitle("云电脑浏览器画面").id);
    expect(within(toolbar).queryByRole("button", { name: "关闭浏览器" })).toBeNull();
    expect(buttons.every(button => button.title)).toBe(true);
    expect(buttons.filter((_, index) => index !== 3).every(button => button.querySelector('svg[aria-hidden="true"]'))).toBe(true);
    const user = userEvent.setup();
    buttons[0].focus(); await user.keyboard("{ArrowRight}");
    expect(document.activeElement).toBe(buttons[1]);
    await user.keyboard("{Enter}");
    const dialog = await screen.findByRole("dialog", { name: "输入文字" });
    expect(dialog.contains(screen.getByLabelText("要输入的文字"))).toBe(true);
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(buttons[1]));
    await user.keyboard("{ArrowRight}{ArrowRight}");
    expect(document.activeElement).toBe(buttons[3]);
    await user.keyboard("{End}");
    expect(document.activeElement).toBe(buttons[4]);
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("menuitem", { name: "关闭浏览器" })).toBeTruthy();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(buttons[4]));
    expect(commands).toHaveLength(0);
  });
  it("新窗口复用已授权画面，非法画面地址禁用外跳", async () => {
    state = running();
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    const view = mount(panel()); await screen.findByText("浏览器运行中");
    const external = screen.getByRole("button", { name: "在新窗口打开浏览器画面" });
    await userEvent.click(external);
    expect(open).toHaveBeenCalledWith(state.viewUrl, "_blank", "noopener,noreferrer");
    state = running({ viewUrl: "https://invalid.test/view" });
    await act(async () => { await view.client.invalidateQueries({ queryKey: ["browser-preview"] }); });
    await screen.findByText("浏览器画面地址已失效，请重新读取状态。");
    expect(external.getAttribute("aria-disabled")).toBe("true");
    await userEvent.click(external);
    expect(open).toHaveBeenCalledTimes(1);
    expect(commands).toHaveLength(0);
    open.mockRestore();
  });
  it("中文文本失败保留输入，成功后清空并完整传输", async () => {
    state = running(); let failed = true;
    control = async command => command.action === "text" && failed ? new Response(JSON.stringify({ code: "unavailable", info: "private", data: null }), { status: 502 }) : ok(state);
    mount(panel()); await screen.findByText("浏览器运行中");
    await userEvent.click(screen.getByRole("button", { name: "输入文字" }));
    const input = await screen.findByLabelText("要输入的文字");
    fireEvent.change(input, { target: { value: "中文🙂\n第二行" } });
    await userEvent.click(screen.getByRole("button", { name: "发送到浏览器" }));
    await screen.findAllByText("浏览器暂不可用，请检查个人环境后重试。");
    expect(input).toHaveProperty("value", "中文🙂\n第二行");
    failed = false; await userEvent.click(screen.getByRole("button", { name: "发送到浏览器" }));
    await waitFor(() => expect(input).toHaveProperty("value", ""));
    expect(commands.filter(x => x.action === "text").map(x => x.text)).toEqual(["中文🙂\n第二行", "中文🙂\n第二行"]);
  });
  it("显式HTML意图先start再file，收起重开不重复启动", async () => {
    const { browserPreviewScope } = await import("../lib/browser-preview-api");
    const file = { environmentScope: browserPreviewScope(environment), workspaceId: "workspace", conversationId: "conversation", scope: "artifacts" as const, path: "site/index.html", nonce: 1 };
    const element = (active: boolean) => <BrowserPreviewPanel environment={environment} workspaceId="workspace" conversationId="conversation" active={active} file={file} />;
    const view = mount(element(true));
    await waitFor(() => expect(commands.map(x => x.action)).toEqual(["start", "file"]));
    expect(commands[1]).toMatchObject({ action: "file", sessionId: "session", generation: 7, expectedRevision: 3, path: "site/index.html" });
    view.rerender(element(false));
    expect(screen.getByTitle("云电脑浏览器画面").getAttribute("src")).toBeNull();
    view.rerender(element(true)); await screen.findByTitle("云电脑浏览器画面");
    expect(commands.map(x => x.action)).toEqual(["start", "file"]);
  });
  it.each([
    ["ASCII", "a".repeat(16384)],
    ["中文", "中".repeat(5461) + "a"],
    ["emoji", "🙂".repeat(4096)],
    ["多行", "中🙂\n".repeat(2048)],
  ])("%s按16KiB UTF-8预算拒绝超限并保留输入，缩短后恢复发送", async (_kind, limit) => {
    state = running(); mount(panel()); await screen.findByText("浏览器运行中");
    await userEvent.click(screen.getByRole("button", { name: "输入文字" }));
    const input = screen.getByLabelText("要输入的文字");
    const send = screen.getByRole("button", { name: "发送到浏览器" });
    const overLimit = limit + "a";
    fireEvent.change(input, { target: { value: overLimit } });
    const message = screen.getByText("文字超出 16 KiB（UTF-8）上限，请缩短后发送。");
    expect(input).toHaveProperty("value", overLimit);
    expect(input.getAttribute("aria-invalid")).toBe("true");
    expect(input.getAttribute("aria-describedby")).toBe(message.id);
    expect(send).toHaveProperty("disabled", true);
    await userEvent.click(send); expect(commands).toEqual([]);
    fireEvent.change(input, { target: { value: limit } });
    expect(screen.queryByText("文字超出 16 KiB（UTF-8）上限，请缩短后发送。")).toBeNull();
    expect(input.getAttribute("aria-invalid")).toBeNull();
    expect(send).toHaveProperty("disabled", false);
    await userEvent.click(send);
    await waitFor(() => expect(input).toHaveProperty("value", ""));
    expect(commands).toHaveLength(1); expect(commands[0].text).toBe(limit);
  });
  it.each(["id", "ownerId", "generation"] as const)("切换%s隔离旧start迟到结果", async field => {
    let finish!: (response: Response) => void;
    control = () => new Promise(resolve => { finish = resolve; });
    const view = mount(panel()); await screen.findByText("浏览器已关闭");
    await userEvent.click(screen.getByRole("button", { name: "打开浏览器" }));
    await waitFor(() => expect(commands).toHaveLength(1));
    const next = { ...environment, [field]: field === "generation" ? 8 : "other" };
    state = initial({ generation: next.generation });
    view.rerender(panel(next)); await screen.findByText("浏览器已关闭");
    await act(async () => { finish(ok(running())); });
    expect(screen.queryByTitle("云电脑浏览器画面")).toBeNull();
    expect(commands).toHaveLength(1);
  });
  it("非法画面地址与权限错误不显示iframe", async () => {
    state = running({ viewUrl: "https://evil.test/vnc.html" });
    const view = mount(panel()); await screen.findByText("浏览器画面地址已失效，请重新读取状态。");
    expect(screen.queryByTitle("云电脑浏览器画面")).toBeNull();
    status = async () => new Response(JSON.stringify({ code: "forbidden", data: null }), { status: 403 });
    view.client.invalidateQueries({ queryKey: ["browser-preview"] });
    await screen.findByText("无权访问此浏览器或文件。");
    expect(screen.queryByTitle("云电脑浏览器画面")).toBeNull();
  });
  it("状态代际与个人环境不同则等待元数据刷新，不能以旧环境发命令", async () => {
    state = running({ generation: 8 });
    const view = mount(panel());
    const invalidation = vi.spyOn(view.client, "invalidateQueries");
    await screen.findByText("浏览器运行中");
    await waitFor(() => expect(invalidation).toHaveBeenCalledWith({ queryKey: ["personal-development-environment"] }));
    const start = screen.getByRole("button", { name: "打开浏览器" });
    expect(start.getAttribute("aria-disabled")).toBe("true");
    await userEvent.click(start);
    expect(commands).toEqual([]);
    expect(screen.queryByTitle("云电脑浏览器画面")).toBeNull();
  });
  it("过期画面错误可重读状态，重试不会自行启动新会话", async () => {
    status = async () => new Response(JSON.stringify({ code: "session_expired", data: null }), { status: 410 });
    mount(panel());
    await screen.findByText("浏览器暂不可用，请检查个人环境后重试。");
    expect(screen.getByRole("button", { name: "打开浏览器" }).getAttribute("aria-disabled")).toBe("true");
    status = async () => ok(initial());
    await userEvent.click(screen.getByRole("button", { name: "重试" }));
    await screen.findByText("浏览器已关闭");
    expect(commands).toEqual([]);
  });
  it("真实HTML文件按钮经工作区发start再file，保留已读文件", async () => {
    const file = { path: "index.html", name: "index.html", kind: "file" as const, size: 14, modifiedAt: "", text: true };
    const access: SessionFilesAccess = { list: vi.fn().mockResolvedValue({ files: [file] }), read: vi.fn().mockResolvedValue({ file, contentBase64: btoa("<h1>Saved</h1>"), eof: true, nextOffset: 14, revision: "v1" }), commands: new SessionFileCommands("workspace", "conversation"), cloneJobs: vi.fn().mockResolvedValue({ jobs: [] }) };
    const ide: ProjectIDEAPI = { status: vi.fn().mockResolvedValue({ running: false, generation: 7, previewAvailable: false }), open: vi.fn(), command: vi.fn(), events: vi.fn(), listPreviews: vi.fn().mockResolvedValue([]), registerPreview: vi.fn(), revokePreview: vi.fn() };
    mount(<ProjectIDEWorkspace workspaceId="workspace" conversationId="conversation" initialScope="artifacts" active browserEnvironment={environment} api={ide} filesAccess={access} />);
    await userEvent.click(await screen.findByRole("button", { name: "打开文件 index.html" }));
    await userEvent.click(await screen.findByRole("button", { name: "预览 HTML" }));
    await waitFor(() => expect(commands.map(x => x.action)).toEqual(["start", "file"]));
    expect(commands[1]).toMatchObject({ scope: "artifacts", path: "index.html", workspaceId: "workspace", conversationId: "conversation" });
    await userEvent.click(screen.getByRole("tab", { name: "产物" }));
    expect(screen.getByRole("tab", { name: "index.html" })).toBeTruthy();
  });
  it("切换会话后不执行前会话未完成的HTML导航意图", async () => {
    const { browserPreviewScope } = await import("../lib/browser-preview-api");
    let finish!: (response: Response) => void;
    control = command => command.action === "start" ? new Promise(resolve => { finish = resolve; }) : Promise.resolve(ok(running()));
    const file = { environmentScope: browserPreviewScope(environment), workspaceId: "workspace", conversationId: "conversation", scope: "artifacts" as const, path: "old.html", nonce: 1 };
    const view = mount(<BrowserPreviewPanel environment={environment} workspaceId="workspace" conversationId="conversation" active file={file} />);
    await waitFor(() => expect(commands.map(x => x.action)).toEqual(["start"]));
    view.rerender(<BrowserPreviewPanel environment={environment} workspaceId="workspace" conversationId="new-conversation" active />);
    await act(async () => { finish(ok(running())); });
    await screen.findByText("浏览器运行中");
    expect(commands.map(x => x.action)).toEqual(["start"]);
  });

  it("只读工作区保留既有预览，不挂载可写浏览器功能", async () => {
    const ide: ProjectIDEAPI = { status: vi.fn().mockResolvedValue({ running: false, generation: 7, previewAvailable: false }), open: vi.fn(), command: vi.fn(), events: vi.fn(), listPreviews: vi.fn().mockResolvedValue([]), registerPreview: vi.fn(), revokePreview: vi.fn() };
    mount(<ProjectIDEWorkspace workspaceId="workspace" conversationId="conversation" active readOnly browserEnvironment={environment} api={ide} />);
    expect(screen.queryByRole("tab", { name: "浏览器" })).toBeNull();
    await userEvent.click(screen.getByRole("tab", { name: "预览" }));
    expect(screen.queryByRole("button", { name: "打开浏览器" })).toBeNull();
    expect(commands).toEqual([]);
    expect(vi.mocked(fetch).mock.calls.some(([url]) => String(url).includes("browser-preview"))).toBe(false);
  });

  it("支持动态分辨率时人工模式使用 resize=remote，Skybot 控制切回 resize=scale", async () => {
    const remoteView = `${"/api/v1/browser-preview/environment/view/7/session/"}vnc.html?autoconnect=true&resize=remote&path=${encodeURIComponent("api/v1/browser-preview/environment/view/7/session/websockify")}`;
    const scaleView = remoteView.replace("resize=remote", "resize=scale") + "&view_only=true";
    state = running({ agentSupported: true, resizeSupported: true, viewUrl: remoteView });
    control = async command => {
      if (command.action === "agent-enable") state = running({ revision: 4, agentSupported: true, resizeSupported: true, agentControl: true, agentWorkspaceId: command.workspaceId, agentConversationId: command.conversationId, viewUrl: scaleView });
      if (command.action === "agent-disable") state = running({ revision: 5, agentSupported: true, resizeSupported: true, agentControl: false, viewUrl: remoteView });
      return ok(state);
    };
    mount(panel()); await screen.findByText("浏览器运行中");
    expect(screen.getByTitle("云电脑浏览器画面").getAttribute("src")).toContain("resize=remote");
    await userEvent.click(screen.getByRole("button", { name: "允许 Skybot 操作" }));
    await screen.findByText("Skybot 控制已开启");
    expect(screen.getByTitle("云电脑浏览器画面").getAttribute("src")).toContain("resize=scale");
    expect(screen.getByTitle("云电脑浏览器画面").getAttribute("src")).toContain("view_only=true");
    await userEvent.click(screen.getByRole("button", { name: "接管浏览器" }));
    await screen.findByText("浏览器运行中");
    expect(screen.getByTitle("云电脑浏览器画面").getAttribute("src")).toContain("resize=remote");
    expect(screen.getByTitle("云电脑浏览器画面").getAttribute("src")).not.toContain("view_only=true");
  });

});
