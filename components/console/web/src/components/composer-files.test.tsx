// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import * as projectAPI from "../api/chat-project-repositories";
import type { ExecutionEnvironment } from "../lib/execution-environment";
import type { ChatConversationDetail } from "../lib/types";
import { useComposerFiles } from "./composer-files";

vi.mock("../api/chat-project-repositories", () => ({ listProjectRepositories: vi.fn() }));
vi.mock("../lib/http-api", () => ({ listSessionRepositories: vi.fn(), prepareChatConversation: vi.fn() }));
vi.mock("./ui/dropdown-menu", () => ({ DropdownMenuItem: ({ children, disabled, onSelect }: { children: React.ReactNode; disabled?: boolean; onSelect: () => void }) => <button type="button" disabled={disabled} onClick={onSelect}>{children}</button> }));
vi.mock("./ui/file-upload", () => ({ FilePicker: ({ inputRef, directory, disabled, onFiles }: { inputRef?: React.Ref<HTMLInputElement>; directory?: boolean; disabled?: boolean; onFiles: (files: File[]) => void }) => <input ref={inputRef} aria-label={directory ? "选择文件夹" : "选择上传文件"} type="file" disabled={disabled} onChange={(event) => onFiles(Array.from(event.currentTarget.files ?? []))} /> }));
vi.mock("./ui/combobox", () => ({ ComboboxControl: ({ ariaLabel, value, options, disabled, action, onChange }: { ariaLabel: string; value: string; options: Array<{ value: string; label: string }>; disabled?: boolean; action?: { label: string; onSelect: () => void; disabled?: boolean }; onChange: (value: string) => void }) => <div aria-label={ariaLabel}>{options.map((option) => <button key={option.value} type="button" disabled={disabled} aria-pressed={value === option.value} onClick={() => onChange(option.value)}>{option.label}</button>)}{action && <button type="button" disabled={disabled || action.disabled} onClick={action.onSelect}>{action.label}</button>}</div> }));
vi.mock("./session-file-upload", () => ({ SessionFileUploadDialog: ({ conversationId, onUploaded }: { conversationId: string; onUploaded: (path: string) => Promise<unknown> }) => <div data-testid="upload-dialog" data-conversation={conversationId}><button type="button" onClick={() => void onUploaded("evidence/brief.md")}>完成模拟上传</button></div> }));
vi.mock("./session-repository-clone-dialog", () => ({ SessionRepositoryCloneDialog: ({ conversationId, onClose, onStarted }: { conversationId: string; onClose: () => void; onStarted: () => void }) => <div data-testid="clone-dialog" data-conversation={conversationId}><button type="button" onClick={onClose}>取消关联</button><button type="button" onClick={() => { onStarted(); onClose(); }}>完成模拟关联</button></div> }));
vi.mock("./session-repository-clone-jobs", () => ({ SessionRepositoryCloneJobs: () => null }));

afterEach(cleanup);

function detail(id: string) {
 return { conversation: { id, workspaceId: "w", userId: "u", type: "agent_session", title: "准备的会话", createdAt: "2026-09-15T00:00:00Z", updatedAt: "2026-09-15T00:00:00Z" } } as never;
}

function Harness({ initialConversationId = "conversation-1", enabled = true, delayPreparedNavigation = false, initialProjectId, initialEnvironment = { kind: "cloud" }, repositoryScope, allowClone, onManageRepositories, prepareConversation, onPrepared, draftScope }: { initialConversationId?: string; enabled?: boolean; delayPreparedNavigation?: boolean; initialProjectId?: string; initialEnvironment?: ExecutionEnvironment; repositoryScope?: "project" | "conversation"; allowClone?: boolean; onManageRepositories?: () => void; prepareConversation?: (key: string) => Promise<ChatConversationDetail>; draftScope?: string; onPrepared?: (detail: ChatConversationDetail) => void }) {
 const [conversationId, setConversationId] = useState(initialConversationId);
 const [projectId, setProjectId] = useState(initialProjectId);
 const [environment, setEnvironment] = useState(initialEnvironment);
 const [preparedId, setPreparedId] = useState<string>();
 const [prompt, setPrompt] = useState("");
 const files = useComposerFiles({ workspaceId: "w", conversationId, runtimeId: "runtime-1", projectId, environment, enabled, draftScope, disabled: false, repositoryScope, allowClone, onManageRepositories, prepareConversation, onPrepared: (prepared) => { onPrepared?.(prepared); if (delayPreparedNavigation) setPreparedId(prepared.conversation.id); else setConversationId(prepared.conversation.id); } });
 return <>
  <p data-testid="conversation">{conversationId || "new"}</p>
  <div aria-label="文件资料菜单">{files.menuItems}</div>
  {files.repositoryControl}
  {files.panel}
  <button type="button" onClick={() => setProjectId("project-2")}>切换项目</button>
  <button type="button" onClick={() => setEnvironment({ kind: "machine", machineId: "machine-2" })}>切换执行环境</button>
  <button type="button" onClick={() => { files.moveContext("sent-1"); setConversationId("sent-1"); }}>首条发送完成</button>
  <button type="button" onClick={() => setConversationId("conversation-2")}>切换会话</button>
  <button type="button" onClick={() => setConversationId("")}>再次新建讨论</button>
  {preparedId && <button type="button" onClick={() => setConversationId(preparedId)}>导航到准备的会话</button>}
  <button type="button" onClick={() => files.clearPaths(["evidence/brief.md"])}>清理已发送资料</button>
  <button type="button" onClick={() => files.restorePaths(["evidence/brief.md"])}>恢复发送资料</button>
  <button type="button" onClick={() => { try { setPrompt(files.prompt("审查资料")); } catch (error) { setPrompt(error instanceof Error ? error.message : String(error)); } }}>生成任务提示</button>
  <button type="button" onClick={() => files.setRepository("missing")}>选择失效仓库</button>
  <output data-testid="prompt">{prompt}</output>
 </>;
}

function setup(props: Parameters<typeof Harness>[0] = {}) {
 const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
 const view = render(<QueryClientProvider client={client}><Harness {...props} /></QueryClientProvider>);
 return { ...view, client, user: userEvent.setup() };
}

describe("useComposerFiles", () => {
 beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(projectAPI.listProjectRepositories).mockResolvedValue({ repositories: [], truncated: false });
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [], truncated: false });
  vi.mocked(api.prepareChatConversation).mockResolvedValue(detail("prepared-1"));
 });


 it("新讨论上传使用独立准备键，同次失败重试复用原键", async () => {
  const prepare = vi.fn<(key: string) => Promise<ChatConversationDetail>>().mockRejectedValueOnce(new Error("offline")).mockResolvedValue(detail("discussion-1"));
  const first = setup({ initialConversationId: "", initialProjectId: "project-1", draftScope: "discussion", prepareConversation: prepare });
  const upload = () => fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [new File(["brief"], "brief.md")] } });
  upload();
  await screen.findByRole("alert");
  upload();
  await screen.findByTestId("upload-dialog");
  const firstKey = prepare.mock.calls[0][0];
  expect(firstKey).toBeTruthy();
  expect(prepare.mock.calls[1][0]).toBe(firstKey);
  await first.user.click(screen.getByRole("button", { name: "再次新建讨论" }));
  upload();
  await screen.findByTestId("upload-dialog");
  expect(prepare.mock.calls[2][0]).not.toBe(firstKey);
 });

 it("多仓库选择、取消和新增关联保留原有列表及当前工作范围", async () => {
  const associated = [{ path: "api", name: "api", branch: "main", head: "api-head" }, { path: "console", name: "console", branch: "develop", head: "console-head" }];
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: associated, truncated: false });
  const { user } = setup();
  await user.click(await screen.findByRole("button", { name: "api · main" }));
  await user.click(screen.getByRole("button", { name: "新增关联仓库" }));
  expect((await screen.findByTestId("clone-dialog")).getAttribute("data-conversation")).toBe("conversation-1");
  await user.click(screen.getByRole("button", { name: "取消关联" }));
  expect(screen.getByRole("button", { name: "api · main" }).getAttribute("aria-pressed")).toBe("true");
  await user.click(screen.getByRole("button", { name: "新增关联仓库" }));
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [...associated, { path: "worker", name: "worker", branch: "main", head: "worker-head" }], truncated: false });
  await user.click(await screen.findByRole("button", { name: "完成模拟关联" }));
  expect(await screen.findByRole("button", { name: "worker · main" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "api · main" }).getAttribute("aria-pressed")).toBe("true");
  await user.click(screen.getByRole("button", { name: "生成任务提示" }));
  expect(screen.getByTestId("prompt").textContent).toContain('"workingRepository":"repositories/api"');
  await user.click(screen.getByRole("button", { name: "console · develop" }));
  await user.click(screen.getByRole("button", { name: "生成任务提示" }));
  expect(screen.getByTestId("prompt").textContent).toContain('"workingRepository":"repositories/console"');
  await user.click(screen.getByRole("button", { name: "全部仓库" }));
  await user.click(screen.getByRole("button", { name: "生成任务提示" }));
  expect(screen.getByTestId("prompt").textContent).toBe("审查资料");
  for (const name of ["api · main", "console · develop", "worker · main"]) expect(screen.getByRole("button", { name })).toBeTruthy();
  expect(api.prepareChatConversation).not.toHaveBeenCalled();
 });

 it("项目新会话无需创建会话即可读取并选择已克隆仓库，发送完成保留选择", async () => {
  vi.mocked(projectAPI.listProjectRepositories).mockResolvedValue({ repositories: [{ path: "easy-filebeat", name: "easy-filebeat", branch: "main", head: "abc123" }], truncated: false });
  const { user } = setup({ initialConversationId: "", initialProjectId: "project-1" });
  expect(screen.queryByText("项目代码上下文")).toBeNull();
  await user.click(await screen.findByRole("button", { name: "easy-filebeat · main" }));
  expect(projectAPI.listProjectRepositories).toHaveBeenCalledWith("w", "project-1", "cloud");
  expect(api.listSessionRepositories).not.toHaveBeenCalled();
  expect(api.prepareChatConversation).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "生成任务提示" }));
  expect(screen.getByTestId("prompt").textContent).toContain('"workingRepository":"repositories/easy-filebeat"');
  await user.click(screen.getByRole("button", { name: "首条发送完成" }));
  expect(screen.getByRole("button", { name: "easy-filebeat · main" }).getAttribute("aria-pressed")).toBe("true");
 });

 it("已绑定项目的会话仍读取项目仓库；环境与项目切换隔离仓库选择", async () => {
  vi.mocked(projectAPI.listProjectRepositories).mockImplementation(async (_workspaceId, projectId, environmentKey) => ({ repositories: [{ path: `${projectId}-${environmentKey}`, name: projectId, branch: "main", head: "abc" }], truncated: false }));
  const { user } = setup({ initialProjectId: "project-1" });
  await user.click(await screen.findByRole("button", { name: "project-1-cloud · main" }));
  await user.click(screen.getByRole("button", { name: "切换项目" }));
  expect((await screen.findByRole("button", { name: "全部仓库" })).getAttribute("aria-pressed")).toBe("true");
  expect(screen.queryByRole("button", { name: "project-1-cloud · main" })).toBeNull();
  await user.click(await screen.findByRole("button", { name: "project-2-cloud · main" }));
  await user.click(screen.getByRole("button", { name: "切换执行环境" }));
  expect((await screen.findByRole("button", { name: "全部仓库" })).getAttribute("aria-pressed")).toBe("true");
  expect(projectAPI.listProjectRepositories).toHaveBeenLastCalledWith("w", "project-2", "machine:machine-2");
  expect(api.listSessionRepositories).not.toHaveBeenCalled();
 });

 it("在项目新会话上传文件时，准备请求绑定项目和执行环境并保留仓库选择", async () => {
  vi.mocked(projectAPI.listProjectRepositories).mockResolvedValue({ repositories: [{ path: "api", name: "api", branch: "main", head: "abc" }], truncated: false });
  const { user } = setup({ initialConversationId: "", initialProjectId: "project-1", initialEnvironment: { kind: "machine", machineId: "machine-1" } });
  await user.click(await screen.findByRole("button", { name: "api · main" }));
  fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [new File(["brief"], "brief.md")] } });
  expect((await screen.findByTestId("upload-dialog")).getAttribute("data-conversation")).toBe("prepared-1");
  expect(api.prepareChatConversation).toHaveBeenCalledWith("w", expect.any(String), "runtime-1", "project-1", { kind: "machine", machineId: "machine-1" });
  expect(screen.getByRole("button", { name: "api · main" }).getAttribute("aria-pressed")).toBe("true");
 });

 it("项目只允许选择仍关联的仓库，取消已有选择后拒绝发送但保留上下文", async () => {
  const repositories = [{ path: "api", name: "api", branch: "main", head: "abc" }, { path: "detached", name: "detached", branch: "main", head: "def" }];
  vi.mocked(projectAPI.listProjectRepositories).mockResolvedValue({ repositories, detachedRepositories: ["detached"], truncated: false });
  const { client, user } = setup({ initialProjectId: "project-1" });
  await user.click(await screen.findByRole("button", { name: "api · main" }));
  expect(screen.queryByRole("button", { name: "detached · main" })).toBeNull();
  await act(async () => { client.setQueryData(["project-repositories", "w", "cloud", "project-1"], { repositories, detachedRepositories: ["api", "detached"], truncated: false }); });
  await waitFor(() => expect(screen.queryByRole("button", { name: "api · main" })).toBeNull());
  await user.click(screen.getByRole("button", { name: "生成任务提示" }));
  expect(screen.getByTestId("prompt").textContent).not.toContain("workingRepository");
  expect(screen.getByRole("alert").textContent).toBeTruthy();
  await act(async () => { client.setQueryData(["project-repositories", "w", "cloud", "project-1"], { repositories, detachedRepositories: ["detached"], truncated: false }); });
  expect((await screen.findByRole("button", { name: "api · main" })).getAttribute("aria-pressed")).toBe("true");
  await user.click(screen.getByRole("button", { name: "生成任务提示" }));
  expect(screen.getByTestId("prompt").textContent).toContain('"workingRepository":"repositories/api"');
 });

 it("Thread 按冻结会话仓库选择，不随项目取消关联过滤", async () => {
  vi.mocked(projectAPI.listProjectRepositories).mockResolvedValue({ repositories: [], detachedRepositories: ["api"], truncated: false });
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [{ path: "api", name: "api", branch: "skybot/thread", head: "abc" }], truncated: false });
  const { user } = setup({ initialProjectId: "project-1", repositoryScope: "conversation", allowClone: false });
  await user.click(await screen.findByRole("button", { name: "api · skybot/thread" }));
  expect(projectAPI.listProjectRepositories).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "生成任务提示" }));
  expect(screen.getByTestId("prompt").textContent).toContain('"workingRepository":"repositories/api"');
 });

 it("项目仓库请求失败明确展示错误，重试后能选择仓库", async () => {
  vi.mocked(projectAPI.listProjectRepositories).mockRejectedValueOnce(new Error("network")).mockResolvedValue({ repositories: [{ path: "api", name: "api", branch: "main", head: "abc" }], truncated: false });
  const { user } = setup({ initialConversationId: "", initialProjectId: "project-1" });
  expect(await screen.findByText("无法读取仓库。")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "重试读取仓库" }));
  expect(await screen.findByRole("button", { name: "api · main" })).toBeTruthy();
 });

 it("切换项目后旧准备结果不能导航或打开上传框", async () => {
  let resolvePrepared: (value: ReturnType<typeof detail>) => void = () => undefined;
  vi.mocked(api.prepareChatConversation).mockImplementation(() => new Promise((resolve) => { resolvePrepared = resolve as typeof resolvePrepared; }));
  const { user } = setup({ initialConversationId: "", initialProjectId: "project-1" });
  fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [new File(["brief"], "brief.md")] } });
  await user.click(screen.getByRole("button", { name: "切换项目" }));
  await act(async () => { resolvePrepared(detail("stale-conversation")); });
  expect(screen.getByTestId("conversation").textContent).toBe("new");
  expect(screen.queryByTestId("upload-dialog")).toBeNull();
 });

 it("Project模式下添加与新增关联仓库触发项目设置管理，不发起会话准备或会话克隆", async () => {
  const onManageRepositories = vi.fn();
  const { user, rerender, client } = setup({ initialConversationId: "", initialProjectId: "project-1", repositoryScope: "project", allowClone: true, onManageRepositories });
  await user.click(await screen.findByRole("button", { name: "关联代码仓库" }));
  expect(onManageRepositories).toHaveBeenCalledTimes(1);
  expect(api.prepareChatConversation).not.toHaveBeenCalled();
  expect(api.listSessionRepositories).not.toHaveBeenCalled();
  expect(screen.queryByTestId("clone-dialog")).toBeNull();

  vi.mocked(projectAPI.listProjectRepositories).mockResolvedValue({ repositories: [{ path: "api", name: "api", branch: "main", head: "abc" }], truncated: false });
  await act(async () => { await client.invalidateQueries({ queryKey: ["project-repositories"] }); });
  await user.click(await screen.findByRole("button", { name: "新增关联仓库" }));
  expect(onManageRepositories).toHaveBeenCalledTimes(2);
  expect(screen.queryByTestId("clone-dialog")).toBeNull();

  rerender(<QueryClientProvider client={client}><Harness initialConversationId="project-main" initialProjectId="project-1" repositoryScope="project" allowClone /></QueryClientProvider>);
  expect(screen.queryByRole("button", { name: /关联.*仓库|新增关联仓库/ })).toBeNull();
 });

 it("Execution Thread读取冻结会话仓库，且支持通过项目设置回调添加仓库而不弹会话克隆框", async () => {
  const onManageRepositories = vi.fn();
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [], truncated: false });
  const { user, client } = setup({ initialConversationId: "thread-1", initialProjectId: "project-1", repositoryScope: "conversation", allowClone: false, onManageRepositories });
  await user.click(await screen.findByRole("button", { name: "关联代码仓库" }));
  expect(onManageRepositories).toHaveBeenCalledTimes(1);
  expect(projectAPI.listProjectRepositories).not.toHaveBeenCalled();
  expect(screen.queryByTestId("clone-dialog")).toBeNull();

  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [{ path: "api", name: "api", branch: "skybot/thread-1", head: "abc" }], truncated: false });
  await act(async () => { await client.invalidateQueries({ queryKey: ["chat-session-git"] }); });
  await user.click(await screen.findByRole("button", { name: "api · skybot/thread-1" }));
  await user.click(screen.getByRole("button", { name: "新增关联仓库" }));
  expect(onManageRepositories).toHaveBeenCalledTimes(2);
  expect(screen.queryByTestId("clone-dialog")).toBeNull();
 });

 it("代码入口独立为胶囊，文件资料菜单仅提供上传操作", () => {
  setup();
  expect(screen.getByRole("button", { name: "上传文件" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "上传文件夹" })).toBeTruthy();
  const code = screen.getByRole("button", { name: "关联代码仓库" });
  expect(code.closest('[data-slot="composer-code"]')).toBeTruthy();
  expect(code.closest('[aria-label="文件资料菜单"]')).toBeNull();
  expect(screen.queryByRole("button", { name: /克隆/ })).toBeNull();
 });

 it("取消文件选择不会准备新会话", async () => {
  const { user } = setup({ initialConversationId: "" });
  await user.click(screen.getByRole("button", { name: "上传文件" }));
  fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [] } });
  expect(api.prepareChatConversation).not.toHaveBeenCalled();
  expect(screen.queryByTestId("upload-dialog")).toBeNull();
 });

 it("新会话准备完成后，将文件上传绑定到准备出的会话", async () => {
  const { user } = setup({ initialConversationId: "" });
  const file = new File(["brief"], "brief.md", { type: "text/markdown" });
  await user.click(screen.getByRole("button", { name: "上传文件" }));
  fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [file] } });

  await waitFor(() => expect(api.prepareChatConversation).toHaveBeenCalledWith("w", expect.any(String), "runtime-1", undefined, { kind: "cloud" }));
  expect((await screen.findByTestId("upload-dialog")).getAttribute("data-conversation")).toBe("prepared-1");
  await user.click(screen.getByRole("button", { name: "完成模拟上传" }));
  expect((await screen.findByLabelText("已上传的任务资料")).textContent).toContain("evidence/brief.md");
 });

 it("准备回调延后一轮导航时，保留上传目标并在新会话完成上传", async () => {
  const { user } = setup({ initialConversationId: "", delayPreparedNavigation: true });
  const file = new File(["brief"], "brief.md", { type: "text/markdown" });
  await user.click(screen.getByRole("button", { name: "上传文件" }));
  fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [file] } });

  await waitFor(() => expect(api.prepareChatConversation).toHaveBeenCalledTimes(1));
  expect(screen.getByTestId("conversation").textContent).toBe("new");
  expect(screen.queryByTestId("upload-dialog")).toBeNull();
  await user.click(screen.getByRole("button", { name: "导航到准备的会话" }));
  expect((await screen.findByTestId("upload-dialog")).getAttribute("data-conversation")).toBe("prepared-1");
  await user.click(screen.getByRole("button", { name: "完成模拟上传" }));
  expect((await screen.findByLabelText("已上传的任务资料")).textContent).toContain("evidence/brief.md");
 });

 it("所选仓库会写入任务提示的 workingRepository 路径", async () => {
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [{ path: "project-a", name: "project-a", branch: "main", head: "abc123" }], truncated: false });
  const { user } = setup();
  await user.click(await screen.findByRole("button", { name: "project-a · main" }));
  await user.click(screen.getByRole("button", { name: "生成任务提示" }));
  expect(screen.getByTestId("prompt").textContent).toContain('"workingRepository":"repositories/project-a"');
 });

 it("仓库 API 失败或选择已失效时，阻止生成带仓库上下文的提示", async () => {
  vi.mocked(api.listSessionRepositories).mockRejectedValue(new Error("network"));
  const { user } = setup();
  await user.click(screen.getByRole("button", { name: "选择失效仓库" }));
  await user.click(screen.getByRole("button", { name: "生成任务提示" }));
  expect(screen.getByTestId("prompt").textContent).toContain("chat.composerFiles.theSelectedRepositoryIsTemporarilyUnavailablePlease_d83b9f");
 });

 it("会话切换后不显示上一会话上传完成的资料", async () => {
  const { user } = setup();
  const file = new File(["brief"], "brief.md", { type: "text/markdown" });
  await user.click(screen.getByRole("button", { name: "上传文件" }));
  fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [file] } });
  await user.click(await screen.findByRole("button", { name: "完成模拟上传" }));
  expect((await screen.findByLabelText("已上传的任务资料")).textContent).toContain("evidence/brief.md");

  await user.click(screen.getByRole("button", { name: "切换会话" }));
  expect(screen.getByTestId("conversation").textContent).toContain("conversation-2");
  expect(screen.queryByLabelText("已上传的任务资料")).toBeNull();
 });

 it("准备期间切换会话时，旧请求结果不会打开新会话的克隆框", async () => {
  let resolvePrepared: (value: ReturnType<typeof detail>) => void = () => undefined;
  vi.mocked(api.prepareChatConversation).mockImplementation(() => new Promise((resolve) => { resolvePrepared = resolve as typeof resolvePrepared; }));
  const { user } = setup({ initialConversationId: "" });
  await user.click(screen.getByRole("button", { name: "关联代码仓库" }));
  await user.click(screen.getByRole("button", { name: "切换会话" }));
  await act(async () => { resolvePrepared(detail("stale-conversation")); });

  expect(screen.getByTestId("conversation").textContent).toContain("conversation-2");
  expect(screen.queryByTestId("clone-dialog")).toBeNull();
 });

 it("Thread conversation作用域读取session仓库，绝不回退到项目根仓库", async () => {
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [{ path: "console", name: "console", branch: "thread/work", head: "abc" }], truncated: false });
  const { user } = setup({ initialConversationId: "thread-1", initialProjectId: "project-1", repositoryScope: "conversation", allowClone: false, initialEnvironment: { kind: "machine", machineId: "machine-1" } });
  await user.click(await screen.findByRole("button", { name: "console · thread/work" }));
  expect(api.listSessionRepositories).toHaveBeenCalledWith("w", "thread-1", { kind: "machine", machineId: "machine-1" });
  expect(projectAPI.listProjectRepositories).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "生成任务提示" }));
  expect(screen.getByTestId("prompt").textContent).toContain('"workingRepository":"repositories/console"');
  expect(screen.queryByRole("button", { name: /关联.*仓库|克隆/ })).toBeNull();
 });

 it("allowClone=false隐藏所有克隆入口，但已有Thread的上传仍可用", async () => {
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [{ path: "console", name: "console", branch: "main", head: "abc" }], truncated: false });
  const { user } = setup({ initialConversationId: "thread-1", initialProjectId: "project-1", repositoryScope: "conversation", allowClone: false });
  await screen.findByRole("button", { name: "console · main" });
  expect(screen.queryByRole("button", { name: /关联.*仓库|克隆/ })).toBeNull();
  expect(screen.getByRole("button", { name: "上传文件" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "上传文件夹" })).toBeTruthy();
  fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [new File(["brief"], "brief.md")] } });
  expect((await screen.findByTestId("upload-dialog")).getAttribute("data-conversation")).toBe("thread-1");
  await user.click(screen.getByRole("button", { name: "完成模拟上传" }));
  expect((await screen.findByLabelText("已上传的任务资料")).textContent).toContain("evidence/brief.md");
  expect(api.prepareChatConversation).not.toHaveBeenCalled();
 });

 it("注入prepareConversation完成主会话绑定，不能绕回默认prepare", async () => {
  const prepareConversation = vi.fn(async () => detail("bound-main"));
  setup({ initialConversationId: "", initialProjectId: "project-1", prepareConversation, allowClone: false });
  fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [new File(["brief"], "brief.md")] } });
  expect((await screen.findByTestId("upload-dialog")).getAttribute("data-conversation")).toBe("bound-main");
  expect(prepareConversation).toHaveBeenCalledOnce();
  expect(api.prepareChatConversation).not.toHaveBeenCalled();
 });

 it("主会话准备失败不fallback、不打开上传，保留用户可见错误", async () => {
  const prepareConversation = vi.fn(async () => { throw new Error("main bind failed"); });
  setup({ initialConversationId: "", initialProjectId: "project-1", prepareConversation });
  fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [new File(["brief"], "brief.md")] } });
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(prepareConversation).toHaveBeenCalledOnce();
  expect(api.prepareChatConversation).not.toHaveBeenCalled();
  expect(screen.queryByTestId("upload-dialog")).toBeNull();
 });

 it("enabled=false时残留菜单不能准备、克隆或打开上传", async () => {
  const prepareConversation = vi.fn(async () => detail("unexpected"));
  const props = { initialConversationId: "", initialProjectId: "project-1", prepareConversation };
  const { user, rerender, client } = setup(props);
  rerender(<QueryClientProvider client={client}><Harness {...props} enabled={false} /></QueryClientProvider>);
  expect(screen.queryByRole("button", { name: "关联代码仓库" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "上传文件" }));
  await user.click(screen.getByRole("button", { name: "上传文件夹" }));
  expect(screen.queryByLabelText("选择上传文件")).toBeNull();
  expect(screen.queryByTestId("upload-dialog")).toBeNull();
  expect(screen.queryByTestId("clone-dialog")).toBeNull();
  expect(prepareConversation).not.toHaveBeenCalled();
  expect(api.prepareChatConversation).not.toHaveBeenCalled();
 });

 it("准备期间禁用后，晚到结果不能绑定主会话或打开写入面板", async () => {
  let resolve!: (value: ChatConversationDetail) => void;
  const prepareConversation = vi.fn(() => new Promise<ChatConversationDetail>(done => { resolve = done; }));
  const onPrepared = vi.fn();
  const props = { initialConversationId: "", initialProjectId: "project-1", prepareConversation, onPrepared };
  const { rerender, client } = setup(props);
  fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [new File(["brief"], "brief.md")] } });
  await waitFor(() => expect(prepareConversation).toHaveBeenCalledOnce());
  rerender(<QueryClientProvider client={client}><Harness {...props} enabled={false} /></QueryClientProvider>);
  await act(async () => resolve({ conversation: { id: "late-main", workspaceId: "w", userId: "u", projectId: "project-1", title: "main", createdAt: "2026-10-17T00:00:00Z", updatedAt: "2026-10-17T00:00:00Z" }, messages: [] }));
  expect(onPrepared).not.toHaveBeenCalled();
  expect(screen.getByTestId("conversation").textContent).toBe("new");
  expect(screen.queryByTestId("upload-dialog")).toBeNull();
  expect(api.prepareChatConversation).not.toHaveBeenCalled();
 });

 it("clearPaths 清空已发送文件胶囊并保留所选仓库，restorePaths 可恢复", async () => {
  vi.mocked(api.listSessionRepositories).mockResolvedValue({ repositories: [{ path: "project-a", name: "project-a", branch: "main", head: "abc123" }], truncated: false });
  const { user } = setup();
  await user.click(await screen.findByRole("button", { name: "project-a · main" }));
  fireEvent.change(screen.getByLabelText("选择上传文件"), { target: { files: [new File(["brief"], "brief.md")] } });
  await user.click(await screen.findByRole("button", { name: "完成模拟上传" }));
  expect((await screen.findByLabelText("已上传的任务资料")).textContent).toContain("evidence/brief.md");

  await user.click(screen.getByRole("button", { name: "清理已发送资料" }));
  expect(screen.queryByLabelText("已上传的任务资料")).toBeNull();
  await user.click(screen.getByRole("button", { name: "生成任务提示" }));
  expect(screen.getByTestId("prompt").textContent).toContain('"workingRepository":"repositories/project-a"');
  expect(screen.getByTestId("prompt").textContent).not.toContain("evidence/brief.md");

  await user.click(screen.getByRole("button", { name: "恢复发送资料" }));
  expect((await screen.findByLabelText("已上传的任务资料")).textContent).toContain("evidence/brief.md");
  await user.click(screen.getByRole("button", { name: "生成任务提示" }));
  expect(screen.getByTestId("prompt").textContent).toContain('"workingRepository":"repositories/project-a"');
  expect(screen.getByTestId("prompt").textContent).toContain('"materials":["inputs/evidence/brief.md"]');
 });
});
