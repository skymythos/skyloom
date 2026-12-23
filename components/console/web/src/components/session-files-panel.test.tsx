// @vitest-environment jsdom

import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import { clearSessionEditorState } from "./session-editor-state";
import { clearSessionImagePreviewCache } from "../lib/session-image-preview";
import { SessionFilesPanel, type SessionFilesAccess } from "./session-files-panel";
import { SessionCodeEditor } from "./session-code-editor";
import { useSessionFileCommands } from "./use-session-file-commands";

vi.mock("./session-code-editor", () => ({ SessionCodeEditor: vi.fn(({ value, onChange, original, minimap, readOnly, onSave }: { value: string; onChange: (value: string) => void; original?: string; minimap: boolean; readOnly?: boolean; onSave?: () => void }) => <div data-testid="code-editor" data-minimap={minimap} data-original={original} data-readonly={readOnly}><pre>{value}</pre><textarea aria-label="测试源码" value={value} readOnly={readOnly} onChange={(event) => onChange(event.target.value)} onKeyDown={(event) => { if ((event.metaKey || event.ctrlKey) && event.key === "s") onSave?.(); }} /></div>) }));

vi.mock("../lib/http-api", () => ({ listSessionRepositories: vi.fn().mockResolvedValue({ repositories: [], truncated: false }), getSessionRepositoryChanges: vi.fn(), getSessionRepositoryDiff: vi.fn(), editChatSessionFile: vi.fn(), listChatSessionFiles: vi.fn(), readChatSessionFile: vi.fn(), startChatSessionRepositoryClone: vi.fn(), listChatSessionRepositoryClones: vi.fn(), listGitConnectors: vi.fn().mockResolvedValue([]), getUserGitCredentials: vi.fn().mockResolvedValue([]), listGitRepositories: vi.fn() }));
const fileCommandsMock = vi.hoisted(() => ({ execute: vi.fn(), adoptCurrent: vi.fn() }));
const uploadCommandMock = vi.hoisted(() => vi.fn());
vi.mock("../lib/session-file-commands", () => ({ editSessionWorkspaceFile: uploadCommandMock }));
vi.mock("./use-session-file-commands", () => ({ useSessionFileCommands: vi.fn(() => ({ commands: fileCommandsMock, connected: true })) }));

async function localFileAccess(): Promise<SessionFilesAccess> {
  const { SessionFileCommands } = await vi.importActual<typeof import("../lib/session-file-commands")>("../lib/session-file-commands");
  const file = { path: "thread.md", name: "thread.md", kind: "file" as const, size: 6, modifiedAt: "", text: true };
  return {
    list: vi.fn<typeof api.listChatSessionFiles>().mockResolvedValue({ files: [file] }),
    read: vi.fn<typeof api.readChatSessionFile>().mockResolvedValue({ file, contentBase64: btoa("# Thread"), nextOffset: 8, eof: true, revision: "local-v1" }),
    commands: new SessionFileCommands("w", "thread-a"),
    repository: {
      list: vi.fn<typeof api.listSessionRepositories>().mockResolvedValue({ repositories: [], truncated: false }),
      changes: vi.fn<typeof api.getSessionRepositoryChanges>(),
      diff: vi.fn<typeof api.getSessionRepositoryDiff>(),
    },
    cloneJobs: vi.fn<typeof api.listChatSessionRepositoryClones>().mockResolvedValue({ jobs: [] }),
  };
}


describe("SessionFilesPanel", () => {
  afterEach(() => {
    cleanup();
    clearSessionImagePreviewCache();
    vi.restoreAllMocks();
  });
  beforeEach(() => {
    vi.clearAllMocks();
    fileCommandsMock.execute.mockImplementation(async (request: { path: string }) => ({ path: request.path, revision: "revision-2", phase: "completed", requestId: "request-1", resourceId: "resource-1", updatedAt: 1 }));
    uploadCommandMock.mockImplementation(async (request: { path: string }) => ({ path: request.path, revision: "revision-2", phase: "completed", requestId: "upload-request-1", resourceId: "resource-1", updatedAt: 1 }));
    clearSessionEditorState();
    vi.mocked(api.listChatSessionFiles).mockResolvedValue({ files: [
      { path: "brief", name: "brief", kind: "directory", size: 0, modifiedAt: "2026-09-03T00:00:00Z", text: false },
      { path: "brief/prd.md", name: "prd.md", kind: "file", size: 5, modifiedAt: "2026-09-03T00:00:00Z", mediaType: "text/markdown", text: true },
    ] });
    vi.mocked(api.readChatSessionFile).mockResolvedValue({ file: { path: "brief/prd.md", name: "prd.md", kind: "file", size: 5, modifiedAt: "2026-09-03T00:00:00Z", mediaType: "text/markdown", text: true }, contentBase64: "aGVsbG8=", nextOffset: 5, eof: true });
    vi.mocked(api.listChatSessionRepositoryClones).mockResolvedValue({ jobs: [] });
  });

  it.each(["index.html", "index.htm"])("%s 从已打开文件提供直接预览且保留编辑内容", async (name) => {
    const file = { path: `site/${name}`, name, kind: "file" as const, size: 14, modifiedAt: "", mediaType: "text/html", text: true };
    vi.mocked(api.listChatSessionFiles).mockResolvedValue({ files: [file] });
    vi.mocked(api.readChatSessionFile).mockResolvedValue({ file, contentBase64: btoa("<h1>Saved</h1>"), nextOffset: 14, eof: true, revision: "v1" });
    const onPreviewFile = vi.fn();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="c" scope="project" fixedScope onPreviewFile={onPreviewFile} /></QueryClientProvider>);
    await userEvent.click(await screen.findByRole("button", { name: `打开文件 ${name}` }));
    const source = await screen.findByLabelText("测试源码") as HTMLTextAreaElement;
    fireEvent.change(source, { target: { value: "<h1>Draft</h1>" } });
    await userEvent.click(screen.getByRole("button", { name: "预览 HTML" }));
    expect(onPreviewFile).toHaveBeenCalledWith("project", `site/${name}`);
    expect(source.value).toBe("<h1>Draft</h1>");
    expect(screen.getByRole("tab", { name: `${name} ●` })).toBeTruthy();
    client.clear();
  });

  it.each(["repositories", "inputs", "artifacts"] as const)("内嵌 %s 面板合并操作行，保留文件树与只读查看且默认模式不变", async (scope) => {
    const access = await localFileAccess();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const onAction = vi.fn();
    const onClose = vi.fn();
    const toolbarActions = <button type="button" onClick={onAction}>本地资料操作</button>;
    const panel = (embedded: boolean) => <QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="thread-a" scope={scope} access={access} readOnly fixedScope embedded={embedded} toolbarActions={toolbarActions} onClose={onClose} /></QueryClientProvider>;
    const view = render(panel(true));
    await screen.findByRole("tree");
    expect(screen.queryByRole("heading", { name: "会话文件" })).toBeNull();
    const collapse = screen.getByRole("button", { name: "收起文件树" });
    expect(collapse.closest("header")).toBeNull();
    expect(collapse.closest('[role="tablist"]')).toBeNull();
    const action = screen.getByRole("button", { name: "本地资料操作" });
    expect(action.closest('[role="tablist"]')).toBeNull();
    await userEvent.click(action);
    expect(onAction).toHaveBeenCalledTimes(1);
    const close = screen.getByRole("button", { name: "关闭会话文件" });
    expect(close.closest("header")).toBeNull();
    await userEvent.click(close);
    expect(onClose).toHaveBeenCalledTimes(1);
    await userEvent.click(collapse);
    await userEvent.click(screen.getByRole("button", { name: "展开文件树" }));
    expect(screen.getByRole("button", { name: "收起文件树" })).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "打开文件 thread.md" }));
    expect(await screen.findByLabelText("测试源码")).toHaveProperty("readOnly", true);
    expect(document.querySelector('input[type="file"]')).toBeNull();
    expect(fileCommandsMock.execute).not.toHaveBeenCalled();
    expect(uploadCommandMock).not.toHaveBeenCalled();
    if (scope === "repositories") {
      await userEvent.click(screen.getByRole("tab", { name: "仓库变更" }));
      await screen.findByText("尚无 Git 仓库");
      expect(screen.queryByRole("button", { name: "收起文件树" })).toBeNull();
      await userEvent.click(screen.getByRole("tab", { name: "文件浏览" }));
    }
    view.rerender(panel(false));
    expect(screen.getByRole("heading", { name: "会话文件" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "收起文件树" }).closest("header")).toBeTruthy();
    view.unmount(); client.clear();
  });

  it("内嵌资料面板由四项添加菜单上传，外部操作存在时不重复上传入口", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const panel = (toolbarActions?: React.ReactNode) => <QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="thread-a" scope="inputs" fixedScope embedded toolbarActions={toolbarActions} /></QueryClientProvider>;
    const view = render(panel());
    await screen.findByRole("tree");
    expect(screen.queryByRole("heading", { name: "会话文件" })).toBeNull();
    const addButton = screen.getByRole("button", { name: "添加文件或文件夹" });
    expect(addButton.textContent).toBe("添加");
    expect(addButton.getAttribute("data-variant")).toBe("outline");
    expect(addButton.getAttribute("data-size")).toBe("sm");
    await userEvent.click(screen.getByRole("button", { name: "添加文件或文件夹" }));
    for (const name of ["上传文件", "上传文件夹", "新建文件", "新建文件夹"]) expect(screen.getByRole("menuitem", { name })).toBeTruthy();
    await userEvent.click(screen.getByRole("menuitem", { name: "上传文件" }));
    await userEvent.upload(screen.getByLabelText("选择上传文件"), new File(["Thread inputs"], "browser-upload.md", { type: "text/markdown" }));
    await waitFor(() => expect(uploadCommandMock).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "w", conversationId: "thread-a", scope: "inputs", action: "upload", path: "browser-upload.md" })));
    await userEvent.click(await screen.findByRole("button", { name: "完成" }));
    view.rerender(panel(<span>已有资料操作</span>));
    await userEvent.click(screen.getByRole("button", { name: "添加文件或文件夹" }));
    expect(screen.queryByRole("menuitem", { name: "上传文件" })).toBeNull();
    expect(screen.getByRole("menuitem", { name: "新建文件" })).toBeTruthy();
    view.unmount(); client.clear();
  });

  it.each(["inputs", "artifacts"] as const)("%s 菜单新建与上传都写入当前目录", async (scope) => {
    const user = userEvent.setup();
    renderPanel(<SessionFilesPanel workspaceId="w" conversationId="c" scope={scope} embedded fixedScope />);
    await screen.findByRole("tree");
    expect(screen.queryByRole("button", { name: "新建文件" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "添加文件或文件夹" }));
    await user.click(screen.getByRole("menuitem", { name: "新建文件夹" }));
    await user.type(screen.getByRole("dialog").querySelector("input")!, "reports");
    await user.click(screen.getByRole("button", { name: "确认" }));
    await waitFor(() => expect(fileCommandsMock.execute).toHaveBeenCalledWith(expect.objectContaining({ action: "mkdir", scope, path: "reports" })));
    await user.click(screen.getByRole("button", { name: "添加文件或文件夹" }));
    await user.click(screen.getByRole("menuitem", { name: "上传文件" }));
    await user.upload(screen.getByLabelText("选择上传文件"), new File(["text"], "report.txt"));
    await waitFor(() => expect(uploadCommandMock).toHaveBeenCalledWith(expect.objectContaining({ action: "upload", scope, path: "report.txt" })));
    await user.click(screen.getByRole("button", { name: "完成" }));
    await user.click(screen.getByRole("button", { name: "添加文件或文件夹" }));
    await user.click(screen.getByRole("menuitem", { name: "新建文件" }));
    await user.type(screen.getByRole("dialog").querySelector("input")!, "note.md");
    await user.click(screen.getByRole("button", { name: "确认" }));
    await waitFor(() => expect(fileCommandsMock.execute).toHaveBeenCalledWith(expect.objectContaining({ action: "create", scope, path: "note.md" })));
    const folderFile = new File(["nested"], "nested.txt");
    Object.defineProperty(folderFile, "webkitRelativePath", { value: "proof/nested.txt" });
    await user.click(screen.getByRole("button", { name: "添加文件或文件夹" }));
    await user.click(screen.getByRole("menuitem", { name: "上传文件夹" }));
    await user.upload(screen.getByLabelText("选择文件夹"), folderFile);
    await waitFor(() => expect(uploadCommandMock).toHaveBeenCalledWith(expect.objectContaining({ action: "upload", scope, path: "proof/nested.txt" })));
    expect(api.listChatSessionFiles).toHaveBeenCalledWith("w", "c", scope);
  });

  it("内嵌目录将查看方式与图标操作合并到 Explorer 行", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const panel = (scope: "inputs" | "artifacts" | "repositories") => <QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="c" scope={scope} embedded fixedScope /></QueryClientProvider>;
    const view = render(panel("inputs"));
    await screen.findByRole("tree");
    expect(screen.getByRole("button", { name: "收起文件树" }).closest('[data-slot="explorer-toolbar"]')).toBeTruthy();
    view.rerender(panel("artifacts"));
    expect(screen.getByRole("button", { name: "收起文件树" }).closest('[data-slot="explorer-toolbar"]')).toBeTruthy();
    view.rerender(panel("repositories"));
    const collapse = screen.getByRole("button", { name: "收起文件树" });
    expect(collapse.title).toBe("收起文件树");
    await userEvent.click(collapse);
    expect(screen.getByRole("button", { name: "展开文件树" }).title).toBe("展开文件树");
    view.unmount(); client.clear();
  });

  it("文件管理动作仅归属右键菜单，不再占据顶部工具栏", async () => {
    renderPanel(<SessionFilesPanel workspaceId="w" conversationId="c" scope="inputs" embedded fixedScope />);
    const file = await screen.findByRole("button", { name: "打开文件 prd.md" });
    for (const name of ["重命名选中项", "删除选中项"]) expect(screen.queryByRole("button", { name })).toBeNull();
    fireEvent.contextMenu(file);
    expect(screen.getByRole("menuitem", { name: "重命名选中项" })).toBeTruthy();
    expect(screen.getByRole("menuitem", { name: "删除选中项" })).toBeTruthy();
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("只读访问层透传文件、Git 与克隆查询，保留预览而隐藏全部写入口", async () => {
    const access = await localFileAccess();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const panel = (scope: "inputs" | "repositories") => <QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="thread-a" scope={scope} access={access} readOnly /></QueryClientProvider>;
    const view = render(panel("inputs"));
    await userEvent.click(await screen.findByRole("button", { name: "打开文件 thread.md" }));
    expect(await screen.findByLabelText("测试源码")).toHaveProperty("readOnly", true);
    expect(screen.getByText("当前为只读预览，可查看内容或下载文件。")).toBeTruthy();
    expect(screen.queryByText(/Cmd\/Ctrl\+S/)).toBeNull();
    for (const name of ["新建文件", "新建文件夹", "重命名选中项", "删除选中项", "保存"]) expect(screen.queryByRole("button", { name })).toBeNull();
    expect(document.querySelector('input[type="file"]')).toBeNull();
    fireEvent.drop(screen.getByRole("tree", { name: /资料/ }), { dataTransfer: { files: [new File(["bad"], "bad.txt")] } });
    expect(screen.queryByRole("dialog")).toBeNull();
    await userEvent.click(screen.getByRole("tab", { name: "预览" }));
    expect(await screen.findByRole("heading", { name: "Thread" })).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "文件更多操作" }));
    expect(screen.getByRole("menuitem", { name: "下载当前文件" })).toBeTruthy();
    await userEvent.keyboard("{Escape}");
    expect(useSessionFileCommands).toHaveBeenLastCalledWith("w", "thread-a", false, access.commands);
    view.rerender(panel("repositories"));
    await waitFor(() => expect(access.cloneJobs).toHaveBeenCalledWith("w", "thread-a"));
    await userEvent.click(screen.getByRole("tab", { name: "仓库变更" }));
    expect(await screen.findByText("尚无 Git 仓库")).toBeTruthy();
    expect(access.repository!.list).toHaveBeenCalledWith("w", "thread-a");
    expect(api.listChatSessionFiles).not.toHaveBeenCalled();
    expect(api.readChatSessionFile).not.toHaveBeenCalled();
    expect(api.listChatSessionRepositoryClones).not.toHaveBeenCalled();
    expect(api.listSessionRepositories).not.toHaveBeenCalled();
    expect(fileCommandsMock.execute).not.toHaveBeenCalled();
    expect(uploadCommandMock).not.toHaveBeenCalled();
    view.unmount(); client.clear();
  });

  it("切为只读时缓存文档、旧编辑回调和保存快捷键均不可写，恢复可编辑后仍可保存", async () => {
    vi.mocked(api.readChatSessionFile).mockResolvedValue({ file: { path: "brief/prd.md", name: "prd.md", kind: "file", size: 5, modifiedAt: "", text: true }, contentBase64: btoa("hello"), nextOffset: 5, eof: true, revision: "v1" });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const panel = (readOnly: boolean) => <QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="c" scope="inputs" readOnly={readOnly} /></QueryClientProvider>;
    const view = render(panel(false));
    await userEvent.click(await screen.findByRole("button", { name: "打开文件 prd.md" }));
    fireEvent.change(await screen.findByLabelText("测试源码"), { target: { value: "# 保留草稿" } });
    const previous = vi.mocked(SessionCodeEditor).mock.calls.at(-1)![0];
    view.rerender(panel(true));
    expect(screen.getByTestId("code-editor").dataset.readonly).toBe("true");
    act(() => { previous.onChange("意外写入"); previous.onSave(); });
    fireEvent.keyDown(screen.getByLabelText("测试源码"), { key: "s", ctrlKey: true });
    expect(screen.getByLabelText("测试源码")).toHaveProperty("value", "# 保留草稿");
    expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
    expect(fileCommandsMock.execute).not.toHaveBeenCalled();
    await userEvent.click(screen.getByRole("tab", { name: "预览" }));
    expect(await screen.findByRole("heading", { name: "保留草稿" })).toBeTruthy();
    view.rerender(panel(false));
    await userEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(fileCommandsMock.execute).toHaveBeenCalledTimes(1));
    view.unmount(); client.clear();
  });

  it("重命名核对进行中切为只读后不得提交写命令，且不再显示克隆重试", async () => {
    const access = await localFileAccess();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const panel = (readOnly: boolean) => <QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="thread-a" scope="repositories" access={access} readOnly={readOnly} /></QueryClientProvider>;
    const view = render(panel(false));
    await userEvent.click(await screen.findByRole("button", { name: "打开文件 thread.md" }));
    await screen.findByLabelText("测试源码");
    const chunk = await access.read("w", "thread-a", "repositories", "thread.md", 0, 256 << 10);
    let resolve!: (value: typeof chunk) => void;
    vi.mocked(access.read).mockImplementationOnce(() => new Promise(done => { resolve = done; }));
    fireEvent.contextMenu(screen.getByRole("button", { name: "打开文件 thread.md" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "重命名选中项" }));
    await userEvent.click(screen.getByRole("button", { name: "确认" }));
    await waitFor(() => expect(resolve).toBeTypeOf("function"));
    view.rerender(panel(true));
    await act(async () => { resolve(chunk); });
    expect(fileCommandsMock.execute).not.toHaveBeenCalled();
    expect(screen.queryByRole("dialog")).toBeNull();
    vi.mocked(access.cloneJobs!).mockResolvedValue({ jobs: [{ id: "failed", path: "repo", state: "failed", createdAt: new Date().toISOString(), updatedAt: new Date().toISOString() }] });
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-session-repository-clones", "w", "thread-a"] }); });
    expect(await screen.findByLabelText("克隆任务 repo")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "重新填写并克隆" })).toBeNull();
    view.unmount(); client.clear();
  });

  it("只读空态只引导查看，默认可编辑模式仍保留编辑与克隆文案", async () => {
    vi.mocked(api.listChatSessionFiles).mockResolvedValue({ files: [] });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const panel = (readOnly: boolean) => <QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="c" scope="repositories" readOnly={readOnly} /></QueryClientProvider>;
    const view = render(panel(true));
    expect(await screen.findByText("当前没有可查看的仓库文件。")).toBeTruthy();
    expect(screen.getByText("打开文件查看内容")).toBeTruthy();
    expect(screen.getByText("从文件树选择文件，可查看内容或下载。")).toBeTruthy();
    expect(screen.getByText("只读浏览会话代码文件")).toBeTruthy();
    expect(screen.queryByText("打开文件开始编辑")).toBeNull();
    expect(screen.queryByText("请从输入框上方选择或克隆仓库。")).toBeNull();
    view.rerender(panel(false));
    expect(screen.getByText("浏览和编辑会话代码文件")).toBeTruthy();
    expect(screen.getByText("打开文件开始编辑")).toBeTruthy();
    expect(screen.getByText("请从输入框上方选择或克隆仓库。")).toBeTruthy();
    view.unmount(); client.clear();
  });

  it.each(["覆盖", "重试"])("已有上传弹窗的%s入口在面板切为只读时关闭", async (action) => {
    const access = await localFileAccess();
    const execute = vi.spyOn(access.commands, "execute").mockRejectedValue(new Error("offline"));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const panel = (readOnly: boolean) => <QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="thread-a" scope="inputs" access={access} readOnly={readOnly} /></QueryClientProvider>;
    const view = render(panel(false));
    const tree = await screen.findByRole("tree", { name: /资料/ });
    fireEvent.drop(tree, { dataTransfer: { files: [new File(["upload"], action === "覆盖" ? "thread.md" : "new.md")], items: [] } });
    await screen.findByRole("button", { name: action });
    const count = execute.mock.calls.length;
    view.rerender(panel(true));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("button", { name: action })).toBeNull();
    expect(execute).toHaveBeenCalledTimes(count);
    expect(uploadCommandMock).not.toHaveBeenCalled();
    view.unmount(); client.clear();
  });

  it("只读缓存重开校验版本，后台读取也能刷新同 Thread 的文件内容", async () => {
    const access = await localFileAccess();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const panel = (active: boolean) => <QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="thread-a" scope="inputs" access={access} readOnly active={active} /></QueryClientProvider>;
    const view = render(panel(true));
    await userEvent.click(await screen.findByRole("button", { name: "打开文件 thread.md" }));
    expect(await screen.findByLabelText("测试源码")).toHaveProperty("value", "# Thread");
    const original = await access.read("w", "thread-a", "inputs", "thread.md", 0, 256 << 10);
    vi.mocked(access.read).mockResolvedValue({ ...original, contentBase64: btoa("# Updated"), revision: "local-v2" });
    await userEvent.click(screen.getByRole("button", { name: "打开文件 thread.md" }));
    await waitFor(() => expect(screen.getByLabelText("测试源码")).toHaveProperty("value", "# Updated"));
    view.rerender(panel(false));
    vi.useFakeTimers();
    try {
      view.rerender(panel(true));
      vi.mocked(access.read).mockResolvedValue({ ...original, contentBase64: btoa("# Completed"), revision: "local-v3" });
      await act(async () => { await vi.advanceTimersByTimeAsync(5_100); });
      expect(screen.getByLabelText("测试源码")).toHaveProperty("value", "# Completed");
      expect(fileCommandsMock.execute).not.toHaveBeenCalled();
      expect(useSessionFileCommands).toHaveBeenLastCalledWith("w", "thread-a", false, access.commands);
    } finally { view.unmount(); client.clear(); vi.useRealTimers(); }
  });

  it("可编辑缓存经只读刷新丢失 revision 后，恢复可编辑模式仍禁止编辑与保存", async () => {
    const access = await localFileAccess();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const panel = (readOnly: boolean) => <QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="thread-a" scope="inputs" access={access} readOnly={readOnly} /></QueryClientProvider>;
    const view = render(panel(false));
    await userEvent.click(await screen.findByRole("button", { name: "打开文件 thread.md" }));
    expect(await screen.findByLabelText("测试源码")).toHaveProperty("readOnly", false);
    const original = await access.read("w", "thread-a", "inputs", "thread.md", 0, 256 << 10);
    vi.mocked(access.read).mockResolvedValue({ ...original, contentBase64: btoa("# Read only"), revision: undefined });
    view.rerender(panel(true));
    await userEvent.click(screen.getByRole("button", { name: "打开文件 thread.md" }));
    await waitFor(() => expect(screen.getByLabelText("测试源码")).toHaveProperty("value", "# Read only"));
    view.rerender(panel(false));
    expect(screen.getByLabelText("测试源码")).toHaveProperty("readOnly", true);
    expect(screen.getByRole("button", { name: "保存" })).toHaveProperty("disabled", true);
    fireEvent.change(screen.getByLabelText("测试源码"), { target: { value: "# Cannot save" } });
    fireEvent.keyDown(screen.getByLabelText("测试源码"), { key: "s", ctrlKey: true });
    expect(fileCommandsMock.execute).not.toHaveBeenCalled();
    view.unmount(); client.clear();
  });

  it("只读刷新不会覆盖从可编辑面板保留的未保存草稿", async () => {
    const access = await localFileAccess();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const panel = (readOnly: boolean) => <QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="thread-a" scope="inputs" access={access} readOnly={readOnly} /></QueryClientProvider>;
    const view = render(panel(false));
    await userEvent.click(await screen.findByRole("button", { name: "打开文件 thread.md" }));
    fireEvent.change(await screen.findByLabelText("测试源码"), { target: { value: "# Local draft" } });
    const original = await access.read("w", "thread-a", "inputs", "thread.md", 0, 256 << 10);
    vi.mocked(access.read).mockResolvedValue({ ...original, contentBase64: btoa("# New disk"), revision: "local-v2" });
    view.rerender(panel(true));
    await userEvent.click(screen.getByRole("button", { name: "打开文件 thread.md" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "比较磁盘与草稿" })).toBeTruthy());
    expect(screen.getByLabelText("测试源码")).toHaveProperty("value", "# Local draft");
    expect(fileCommandsMock.execute).not.toHaveBeenCalled();
    view.unmount(); client.clear();
  });

  it("未传projectId的固定项目来源可显示空目录且保持project请求", async () => {
    vi.mocked(api.listChatSessionFiles).mockResolvedValue({ files: [] });
    renderPanel(<SessionFilesPanel workspaceId="w" conversationId="c" scope="project" fixedScope />);
    expect(await screen.findByText("项目文件目录为空")).toBeTruthy();
    expect(api.listChatSessionFiles).toHaveBeenCalledWith("w", "c", "project");
    expect(api.readChatSessionFile).not.toHaveBeenCalled();
    expect(screen.queryByRole("tab", { name: "项目文件" })).toBeNull();
  });

  it("未传projectId的固定项目来源可显示文件树并读取project文件", async () => {
    renderPanel(<SessionFilesPanel workspaceId="w" conversationId="c" scope="project" fixedScope />);
    expect(await screen.findByRole("tree", { name: /项目文件/ })).toBeTruthy();
    await userEvent.click(screen.getByRole("button", { name: "打开文件 prd.md" }));
    expect(await screen.findByLabelText("测试源码")).toHaveProperty("value", "hello");
    expect(api.listChatSessionFiles).toHaveBeenCalledWith("w", "c", "project");
    expect(api.readChatSessionFile).toHaveBeenCalledWith("w", "c", "project", "brief/prd.md", 0, 256 << 10);
  });

  it("面板与页面隐藏后停止目录和磁盘轮询，恢复后继续检查", async () => {
    vi.mocked(api.readChatSessionFile).mockResolvedValue({ file: { path: "brief/prd.md", name: "prd.md", kind: "file", size: 5, modifiedAt: "2026-09-03T00:00:00Z", mediaType: "text/markdown", text: true }, contentBase64: "aGVsbG8=", nextOffset: 5, eof: true, revision: "v1" });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const panel = (active: boolean) => <QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="c" scope="inputs" active={active} /></QueryClientProvider>;
    const view = render(panel(true));
    await userEvent.click(await screen.findByRole("button", { name: "打开文件 prd.md" }));
    await screen.findByLabelText("测试源码");
    fireEvent.change(screen.getByLabelText("测试源码"), { target: { value: "未保存草稿" } });
    view.rerender(panel(false));
    vi.useFakeTimers();
    const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(false);
    try {
      view.rerender(panel(true));
      vi.mocked(api.readChatSessionFile).mockClear();
      await act(async () => { await vi.advanceTimersByTimeAsync(5_100); });
      expect(api.readChatSessionFile).toHaveBeenCalled();
      view.rerender(panel(false));
      vi.mocked(api.readChatSessionFile).mockClear();
      vi.mocked(api.listChatSessionFiles).mockClear();
      await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
      expect(api.readChatSessionFile).not.toHaveBeenCalled();
      expect(api.listChatSessionFiles).not.toHaveBeenCalled();
      view.rerender(panel(true));
      act(() => { hidden.mockReturnValue(true); document.dispatchEvent(new Event("visibilitychange")); });
      vi.mocked(api.readChatSessionFile).mockClear();
      vi.mocked(api.listChatSessionFiles).mockClear();
      await act(async () => { await vi.advanceTimersByTimeAsync(10_000); });
      expect(api.readChatSessionFile).not.toHaveBeenCalled();
      expect(api.listChatSessionFiles).not.toHaveBeenCalled();
      expect(screen.getByLabelText("测试源码")).toHaveProperty("value", "未保存草稿");
    } finally {
      view.unmount();
      hidden.mockRestore();
      vi.useRealTimers();
      client.clear();
    }
  });

  it("代码目录可切到仓库变更，返回文件浏览保留未保存草稿", async () => {
    const user = userEvent.setup();
    renderPanel(<SessionFilesPanel workspaceId="w" conversationId="c" scope="repositories" />);
    await user.click(await screen.findByRole("button", { name: "打开文件 prd.md" }));
    fireEvent.change(await screen.findByLabelText("测试源码"), { target: { value: "我的未保存草稿" } });
    await user.click(screen.getByRole("tab", { name: "仓库变更" }));
    expect(await screen.findByText("尚无 Git 仓库")).toBeTruthy();
    expect(api.listSessionRepositories).toHaveBeenCalledWith("w", "c");
    await user.click(screen.getByRole("tab", { name: "文件浏览" }));
    expect(screen.getByLabelText("测试源码")).toHaveProperty("value", "我的未保存草稿");
    expect(fileCommandsMock.execute).not.toHaveBeenCalled();
  });

  it("变更定位请求 repositories 范围，多次触发仍保留同一文件编辑草稿", async () => {
    const user = userEvent.setup();
    const repository = { path: "service", name: "service", branch: "main", head: "1234567890" };
    const changedFile = { path: "src/app.ts", status: "modified" as const };
    vi.mocked(api.listSessionRepositories).mockResolvedValueOnce({ repositories: [repository], truncated: false });
    vi.mocked(api.getSessionRepositoryChanges).mockResolvedValueOnce({ repository, files: [changedFile], truncated: false });
    vi.mocked(api.getSessionRepositoryDiff).mockResolvedValueOnce({ ...changedFile, original: "before", modified: "定位后的真实变更内容", binary: false, truncated: false });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const onScopeChange = vi.fn();
    function Panel({ revealChanges }: { revealChanges?: number }) {
      const [scope, setScope] = useState<"inputs" | "repositories">("inputs");
      return <SessionFilesPanel workspaceId="w" conversationId="c" scope={scope} revealChanges={revealChanges} onScopeChange={next => { onScopeChange(next); setScope(next as "inputs" | "repositories"); }} />;
    }
    const panel = (nonce?: number) => <QueryClientProvider client={client}><Panel revealChanges={nonce} /></QueryClientProvider>;
    const view = render(panel());
    await user.click(await screen.findByRole("button", { name: "打开文件 prd.md" }));
    const editor = await screen.findByLabelText("测试源码");
    fireEvent.change(editor, { target: { value: "变更定位仍保留草稿" } });
    view.rerender(panel(1));
    expect(await screen.findByText("定位后的真实变更内容", { selector: "pre" })).toBeTruthy();
    expect(api.getSessionRepositoryDiff).toHaveBeenCalledWith("w", "c", "service", "src/app.ts");
    expect(onScopeChange).toHaveBeenCalledWith("repositories");
    expect(api.listChatSessionFiles).toHaveBeenCalledWith("w", "c", "repositories");
    expect(api.listSessionRepositories).toHaveBeenCalledWith("w", "c");
    await user.click(screen.getByRole("tab", { name: "文件浏览" }));
    expect(screen.getByLabelText("测试源码")).toBe(editor);
    expect(editor).toHaveProperty("value", "变更定位仍保留草稿");
    view.rerender(panel(1));
    expect(screen.getByRole("tab", { name: "文件浏览" }).getAttribute("aria-selected")).toBe("true");
    view.rerender(panel(2));
    expect(await screen.findByRole("tab", { name: "仓库变更", selected: true })).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "文件浏览" }));
    expect(screen.getByLabelText("测试源码")).toBe(editor);
    expect(editor).toHaveProperty("value", "变更定位仍保留草稿");
    expect(fileCommandsMock.execute).not.toHaveBeenCalled();
  });

  it("Markdown 预览与分屏读取未保存草稿，返回源码和变更比较不丢失内容", async () => {
    const user = userEvent.setup();
    renderPanel(<SessionFilesPanel workspaceId="w" conversationId="c" scope="inputs" />);
    await user.click(await screen.findByRole("button", { name: "打开文件 prd.md" }));
    fireEvent.change(await screen.findByLabelText("测试源码"), { target: { value: "# 草稿标题" } });
    await user.click(screen.getByRole("tab", { name: "预览" }));
    expect(await screen.findByRole("heading", { name: "草稿标题" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "文件更多操作" }));
    expect(screen.getByRole("menuitem", { name: "隐藏缩略图" }).getAttribute("aria-disabled")).toBe("true");
    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("tab", { name: "分屏" }));
    expect(screen.getByLabelText("测试源码")).toHaveProperty("value", "# 草稿标题");
    expect(screen.getByRole("heading", { name: "草稿标题" })).toBeTruthy();
    await editorAction("隐藏缩略图");
    expect(screen.getByTestId("code-editor").dataset.minimap).toBe("false");
    await editorAction("草稿变更");
    expect(screen.queryByLabelText("Markdown 预览")).toBeNull();
    expect(screen.getByTestId("code-editor").dataset.original).toBe("hello");
    await editorAction("继续编辑");
    expect(screen.getByLabelText("测试源码")).toHaveProperty("value", "# 草稿标题");
    expect(fileCommandsMock.execute).not.toHaveBeenCalled();
  });

  it("全屏使用同一编辑器实例，退出恢复焦点且保留草稿", async () => {
    const user = userEvent.setup();
    renderPanel(<SessionFilesPanel workspaceId="w" conversationId="c" scope="inputs" />);
    await user.click(await screen.findByRole("button", { name: "打开文件 prd.md" }));
    const source = await screen.findByLabelText("测试源码");
    fireEvent.change(source, { target: { value: "未保存草稿" } });
    const pane = document.querySelector('[data-slot="session-file-editor"]')!;
    Object.defineProperty(pane, "requestFullscreen", { configurable: true, value: vi.fn(async () => {
      Object.defineProperty(document, "fullscreenElement", { configurable: true, value: pane });
      document.dispatchEvent(new Event("fullscreenchange"));
    }) });
    Object.defineProperty(document, "exitFullscreen", { configurable: true, value: vi.fn(async () => {
      Object.defineProperty(document, "fullscreenElement", { configurable: true, value: null });
      document.dispatchEvent(new Event("fullscreenchange"));
    }) });
    await editorAction("全屏编辑器");
    expect(screen.getByLabelText("测试源码")).toBe(source);
    await editorAction("退出全屏");
    expect(source).toHaveProperty("value", "未保存草稿");
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "文件更多操作" }));
    await editorAction("全屏编辑器");
    await user.click(screen.getByRole("button", { name: "关闭文件 prd.md" }));
    expect(document.fullscreenElement).toBeNull();
    expect(await screen.findByRole("dialog", { name: "文件尚未保存" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "继续编辑" }));
    expect(screen.getByLabelText("测试源码")).toHaveProperty("value", "未保存草稿");
  });

  it("不提供克隆主入口，失败任务仍可重新填写", async () => {
    vi.mocked(api.listChatSessionFiles).mockResolvedValue({ files: [] });
    vi.mocked(api.listChatSessionRepositoryClones).mockResolvedValue({ jobs: [{ id: "clone-1", path: "repositories/project", state: "failed", errorCode: "chat.repository_clone_network", createdAt: "2026-09-07T00:00:00Z", updatedAt: new Date().toISOString() }] });
    const user = userEvent.setup();
    renderPanel(<SessionFilesPanel workspaceId="workspace-1" conversationId="conversation-1" scope="repositories" />);
    expect(await screen.findByText("代码目录为空")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "克隆仓库" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "重新填写并克隆" }));
    expect(await screen.findByRole("dialog")).toBeTruthy();
  });

  it("重新填写克隆不会携带到另一会话", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const panel = (conversationId: string) => <QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId={conversationId} scope="repositories" /></QueryClientProvider>;
    vi.mocked(api.listChatSessionRepositoryClones).mockResolvedValue({ jobs: [{ id: "clone-1", path: "repositories/project", state: "failed", errorCode: "chat.repository_clone_network", createdAt: "2026-09-07T00:00:00Z", updatedAt: new Date().toISOString() }] });
    const view = render(panel("first"));
    await userEvent.click(await screen.findByRole("button", { name: "重新填写并克隆" }));
    expect(await screen.findByRole("dialog")).toBeTruthy();
    view.rerender(panel("second"));
    expect(screen.queryByRole("dialog")).toBeNull();
    await waitFor(() => expect(api.listChatSessionFiles).toHaveBeenCalledWith("w", "second", "repositories"));
    await waitFor(() => expect(api.listChatSessionRepositoryClones).toHaveBeenCalledWith("w", "second"));
  });

  it("首次观察到克隆成功时刷新代码目录，失败与中断保留白名单错误原因", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const invalidate = vi.spyOn(client, "invalidateQueries");
    vi.mocked(api.listChatSessionRepositoryClones).mockResolvedValue({ jobs: [
      { id: "done", path: "repositories/done", state: "succeeded", createdAt: "2026-09-07T00:00:00Z", updatedAt: new Date().toISOString() },
      { id: "failed", path: "repositories/failed", state: "failed", errorCode: "chat.repository_clone_existing", createdAt: "2026-09-07T00:00:00Z", updatedAt: new Date().toISOString() },
      { id: "interrupted", path: "repositories/interrupted", state: "interrupted", createdAt: "2026-09-07T00:00:00Z", updatedAt: new Date().toISOString() },
      { id: "upgrade", path: "repositories/upgrade", state: "failed", errorCode: "chat.repository_clone_runtime_upgrade_required", createdAt: "2026-09-07T00:00:00Z", updatedAt: new Date().toISOString() },
      { id: "authentication", path: "repositories/authentication", state: "failed", errorCode: "chat.repository_clone_authentication", createdAt: "2026-09-07T00:00:00Z", updatedAt: new Date().toISOString() },
      { id: "network", path: "repositories/network", state: "failed", errorCode: "chat.repository_clone_network", createdAt: "2026-09-07T00:00:00Z", updatedAt: new Date().toISOString() },
      { id: "timeout", path: "repositories/timeout", state: "failed", errorCode: "chat.repository_clone_timeout", createdAt: "2026-09-07T00:00:00Z", updatedAt: new Date().toISOString() },
    ] });
    render(<QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="c" scope="repositories" /></QueryClientProvider>);
    expect(await screen.findByText("克隆完成。")).toBeTruthy();
    expect(screen.getByText("克隆被中断，代码目录可能未完整写入。")).toBeTruthy();
    expect(screen.getByText(/云电脑需要更新后才能访问 Git 服务/)).toBeTruthy();
    expect(screen.getByText(/仓库认证失败或没有访问权限/)).toBeTruthy();
    expect(screen.getByText(/Git 连接或数据传输失败/)).toBeTruthy();
    expect(screen.getByText(/克隆超时/)).toBeTruthy();
    await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: ["chat-session-files", "w", "c", "repositories"] }));
  });

  it("任务状态刷新失败时保留已知的活跃任务，并提供重试", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    vi.mocked(api.listChatSessionRepositoryClones).mockResolvedValueOnce({ jobs: [{ id: "running", path: "repositories/project", state: "running", createdAt: "2026-09-07T00:00:00Z", updatedAt: new Date().toISOString() }] }).mockRejectedValueOnce(new Error("network"));
    render(<QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="c" scope="repositories" /></QueryClientProvider>);
    expect(await screen.findByText("正在从远程仓库拉取代码。")).toBeTruthy();
    await act(async () => { await client.invalidateQueries({ queryKey: ["chat-session-repository-clones", "w", "c"] }); });
    expect(await screen.findByRole("alert")).toHaveProperty("textContent", expect.stringContaining("后台克隆任务状态暂时无法读取"));
    expect(screen.getByText("正在从远程仓库拉取代码。")).toBeTruthy();
  });

  it("maps three product tabs to the three session directories", async () => {
    const user = userEvent.setup();
    const onScopeChange = vi.fn();
    renderPanel(<SessionFilesPanel workspaceId="workspace-1" conversationId="conversation-1" scope="inputs" onScopeChange={onScopeChange} />);
    expect(screen.getByRole("tab", { name: /资料/ }).getAttribute("data-state")).toBe("active");
    expect(await screen.findByRole("button", { name: "打开文件 prd.md" })).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: /代码/ }));
    expect(onScopeChange).toHaveBeenCalledWith("repositories");
    expect(api.listChatSessionFiles).toHaveBeenCalledWith("workspace-1", "conversation-1", "inputs");
  });

  it("previews text from the real file endpoint", async () => {
    renderPanel(<SessionFilesPanel workspaceId="workspace-1" conversationId="conversation-1" scope="inputs" />);
    fireEvent.click(await screen.findByRole("button", { name: "打开文件 prd.md" }));
    expect(await screen.findByLabelText("测试源码")).toHaveProperty("value", "hello");
    expect(api.readChatSessionFile).toHaveBeenCalledWith("workspace-1", "conversation-1", "inputs", "brief/prd.md", 0, 262144);
  });

  it("在文件树、搜索结果和打开标签中显示同一文件类型图标，而不改变可访问名称", async () => {
    const user = userEvent.setup();
    renderPanel(<SessionFilesPanel workspaceId="workspace-1" conversationId="conversation-1" scope="inputs" />);

    const treeFile = await screen.findByRole("button", { name: "打开文件 prd.md" });
    expect(treeFile.querySelector("[data-file-icon]")?.getAttribute("data-file-icon")).toBe("markdown");
    const folder = screen.getByRole("button", { name: "折叠文件夹 brief" });
    expect(folder.querySelector("[data-file-icon]")).toBeNull();
    expect(folder.querySelector("svg.text-warning")).toBeTruthy();

    await user.type(screen.getByLabelText("按文件名查找"), "prd");
    const searchFile = screen.getByRole("button", { name: "brief/prd.md" });
    expect(searchFile.querySelector("[data-file-icon]")?.getAttribute("data-file-icon")).toBe("markdown");

    await user.click(searchFile);
    const openTab = await screen.findByRole("tab", { name: "prd.md" });
    expect(openTab.querySelector("[data-file-icon]")?.getAttribute("data-file-icon")).toBe("markdown");
  });

  it("代码范围按所选仓库目录的精确边界过滤文件树和搜索", async () => {
    vi.mocked(api.listChatSessionFiles).mockResolvedValue({ files: [
      { path: "project", name: "project", kind: "directory", size: 0, modifiedAt: "2026-09-03T00:00:00Z", text: false },
      { path: "project/src", name: "src", kind: "directory", size: 0, modifiedAt: "2026-09-03T00:00:00Z", text: false },
      { path: "project/src/main.ts", name: "main.ts", kind: "file", size: 5, modifiedAt: "2026-09-03T00:00:00Z", text: true },
      { path: "project-copy/readme.md", name: "readme.md", kind: "file", size: 5, modifiedAt: "2026-09-03T00:00:00Z", text: true },
    ] });
    const user = userEvent.setup();
    renderPanel(<SessionFilesPanel workspaceId="workspace-1" conversationId="conversation-1" scope="repositories" selectedRepository="project" />);

    expect(await screen.findByRole("button", { name: "折叠文件夹 project" })).toBeTruthy();
    expect(screen.queryByText("readme.md")).toBeNull();
    await user.type(screen.getByLabelText("按文件名查找"), "project");
    expect(screen.getByRole("button", { name: "project/src/main.ts" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "project-copy/readme.md" })).toBeNull();
  });

  it("上传覆盖已打开的文本文件为二进制后，清除旧编辑器内容并切换到二进制提示", async () => {
    vi.mocked(api.readChatSessionFile)
      .mockResolvedValueOnce({ file: { path: "brief/prd.md", name: "prd.md", kind: "file", size: 5, modifiedAt: "2026-09-03T00:00:00Z", mediaType: "text/markdown", text: true }, contentBase64: "aGVsbG8=", nextOffset: 5, eof: true, revision: "revision-1" })
      .mockResolvedValueOnce({ revision: "revision-1" } as never)
      .mockResolvedValueOnce({ file: { path: "brief/prd.md", name: "prd.md", kind: "file", size: 2, modifiedAt: "2026-09-03T00:01:00Z", mediaType: "application/octet-stream", text: false }, contentBase64: "AAE=", nextOffset: 2, eof: true, revision: "revision-2" });
    const user = userEvent.setup();
    renderPanel(<SessionFilesPanel workspaceId="workspace-1" conversationId="conversation-1" scope="inputs" />);
    await user.click(await screen.findByRole("button", { name: "打开文件 prd.md" }));
    expect(await screen.findByLabelText("测试源码")).toHaveProperty("value", "hello");

    const binary = new File([new Uint8Array([0, 1]).buffer as ArrayBuffer], "prd.md", { type: "application/octet-stream" });
    Object.defineProperty(binary, "webkitRelativePath", { value: "brief/prd.md" });
    const panel = screen.getByLabelText("按文件名查找").parentElement?.parentElement?.parentElement!;
    fireEvent.dragOver(panel, { dataTransfer: { files: [binary], items: [], types: ["Files"] } });
    fireEvent.drop(panel, { dataTransfer: { files: [binary], items: [], types: ["Files"] } });
    await user.click(await screen.findByRole("button", { name: "覆盖" }));

    expect(await screen.findByText("此文件不支持文本预览")).toBeTruthy();
    expect(screen.queryByLabelText("测试源码")).toBeNull();
    expect(screen.queryByText("hello")).toBeNull();
    await waitFor(() => expect(api.readChatSessionFile).toHaveBeenLastCalledWith("workspace-1", "conversation-1", "inputs", "brief/prd.md", 0, 262144));
  });

  it("does not misreport every file API failure as a stopped development environment", async () => {
    vi.mocked(api.listChatSessionFiles).mockRejectedValueOnce(Object.assign(new Error("forbidden"), { code: "chat.session_files_forbidden" }));
    renderPanel(<SessionFilesPanel workspaceId="workspace-1" conversationId="conversation-1" scope="inputs" />);

    expect(await screen.findByText("无权访问会话文件")).toBeTruthy();
    expect(screen.queryByText("个人开发机尚不可用")).toBeNull();
  });

  it("非文本二进制文件直接在空态和工具栏展示下载按钮", async () => {
    const binFile = { path: "report.pdf", name: "report.pdf", kind: "file" as const, size: 12, modifiedAt: "", mediaType: "application/pdf", text: false };
    vi.mocked(api.listChatSessionFiles).mockResolvedValue({ files: [binFile] });
    vi.mocked(api.readChatSessionFile).mockResolvedValue({ file: binFile, contentBase64: btoa("PDF"), nextOffset: 3, eof: true });
    renderPanel(<SessionFilesPanel workspaceId="w" conversationId="c" scope="artifacts" fixedScope />);
    await userEvent.click(await screen.findByRole("button", { name: "打开文件 report.pdf" }));
    const downloadButtons = await screen.findAllByRole("button", { name: "下载当前文件" });
    expect(downloadButtons.length).toBeGreaterThanOrEqual(2);
  });

  it("文本文件在编辑器工具栏直接提供下载按钮，且只读文件树支持右键直接下载", async () => {
    const createObjectURL = vi.spyOn(URL, "createObjectURL").mockReturnValue("blob:text-file");
    const revokeObjectURL = vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
    const anchorClick = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    const mdFile = { path: "summary.md", name: "summary.md", kind: "file" as const, size: 10, modifiedAt: "", mediaType: "text/markdown", text: true };
    vi.mocked(api.listChatSessionFiles).mockResolvedValue({ files: [mdFile] });
    vi.mocked(api.readChatSessionFile).mockResolvedValue({ file: mdFile, contentBase64: btoa("# Summary"), nextOffset: 9, eof: true });

    renderPanel(<SessionFilesPanel workspaceId="w" conversationId="c" scope="artifacts" fixedScope readOnly />);
    const fileItem = await screen.findByRole("button", { name: "打开文件 summary.md" });
    await userEvent.pointer({ keys: "[MouseRight]", target: fileItem });
    const contextDownload = await screen.findByRole("menuitem", { name: "下载当前文件" });
    await userEvent.click(contextDownload);
    await waitFor(() => expect(createObjectURL).toHaveBeenCalledTimes(1));

    await userEvent.click(fileItem);
    const toolbarDownload = await screen.findByRole("button", { name: "下载当前文件" });
    expect(toolbarDownload.closest('[data-slot="explorer-editor-toolbar"]')).toBeTruthy();
    await userEvent.click(toolbarDownload);
    await waitFor(() => expect(createObjectURL).toHaveBeenCalledTimes(2));

    createObjectURL.mockRestore();
    revokeObjectURL.mockRestore();
    anchorClick.mockRestore();
  });

  it("offers retry for an unavailable workspace API instead of navigating away", async () => {
    vi.mocked(api.listChatSessionFiles).mockRejectedValueOnce(Object.assign(new Error("unavailable"), { code: "chat.session_files_unavailable" }));
    const onOpenEnvironment = vi.fn();
    renderPanel(<SessionFilesPanel workspaceId="workspace-1" conversationId="conversation-1" scope="inputs" onOpenEnvironment={onOpenEnvironment} />);

    expect(await screen.findByText("云电脑文件服务不可用")).toBeTruthy();
    const callsBeforeRetry = vi.mocked(api.listChatSessionFiles).mock.calls.length;
    await userEvent.click(screen.getAllByRole("button", { name: "重试" })[0]);
    expect(onOpenEnvironment).not.toHaveBeenCalled();
    await waitFor(() => expect(vi.mocked(api.listChatSessionFiles).mock.calls.length).toBeGreaterThan(callsBeforeRetry));
  });

  it("打开位图图片直接内嵌预览且不重复请求小图分片，支持放大灯箱；超限图片显示提示并保留下载", async () => {
    const createObjectURL = vi.spyOn(URL, "createObjectURL").mockReturnValue("blob:panel-img");
    const revokeObjectURL = vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
    const pngFile = { path: "diagram.png", name: "diagram.png", kind: "file" as const, size: 4, modifiedAt: "", mediaType: "image/png", text: false, revision: "r-img-1" };
    const hugeFile = { path: "huge.png", name: "huge.png", kind: "file" as const, size: 9 << 20, modifiedAt: "", mediaType: "image/png", text: false, revision: "r-huge-1" };
    vi.mocked(api.listChatSessionFiles).mockResolvedValue({ files: [pngFile, hugeFile] });
    vi.mocked(api.readChatSessionFile).mockImplementation(async (_ws, _conv, _scope, path) => {
      if (path === "huge.png") {
        return { file: hugeFile, contentBase64: btoa("A"), nextOffset: 1, eof: false, revision: "r-huge-1" };
      }
      return { file: pngFile, contentBase64: btoa("PNG!"), nextOffset: 4, eof: true, revision: "r-img-1" };
    });

    const user = userEvent.setup();
    const view = renderPanel(<SessionFilesPanel workspaceId="w" conversationId="c" scope="artifacts" fixedScope />);

    await user.click(await screen.findByRole("button", { name: "打开文件 diagram.png" }));
    const img = await screen.findByRole("img", { name: "diagram.png" });
    expect(img).toHaveProperty("src", "blob:panel-img");
    expect(screen.queryByText("此文件不支持文本预览")).toBeNull();
    // openFile 已拿到完整 eof chunk，图片查看器直接复用 initialChunk，不重复读取
    expect(api.readChatSessionFile).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole("button", { name: "放大预览 diagram.png" }));
    expect(await screen.findByRole("dialog", { name: "diagram.png" })).toBeTruthy();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    await user.click(screen.getByRole("button", { name: "打开文件 huge.png" }));
    expect(await screen.findByText("图片超过 8 MB 预览限制，请下载后查看")).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "下载当前文件" }).length).toBeGreaterThanOrEqual(2);
    expect(createObjectURL).toHaveBeenCalled();
    view.unmount();
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:panel-img");
  });
});

function renderPanel(component: React.ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}>{component}</QueryClientProvider>);
}


it("Single 哈希仓库中断持续可见，真实恢复弹窗原地重试携带个人连接", async () => {
  const retryInput = { url: "git@github.com:team/project.git", directory: "repo-f81ab", branch: "main", connectorId: "github" };
  const old = { id: "old-request", path: "repositories/repo-f81ab", state: "interrupted" as const, createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z", retryInput };
  vi.mocked(api.listChatSessionRepositoryClones).mockResolvedValue({ jobs: [old] });
  vi.mocked(api.startChatSessionRepositoryClone).mockImplementation(async () => {
    const queued = { ...old, id: "new-request", state: "queued" as const, createdAt: new Date().toISOString(), updatedAt: new Date().toISOString() };
    vi.mocked(api.listChatSessionRepositoryClones).mockResolvedValue({ jobs: [old, queued] });
    return queued;
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="thread-a" scope="repositories" /></QueryClientProvider>);
  await userEvent.click(await screen.findByRole("button", { name: "重新填写并克隆" }));
  expect(screen.getByLabelText("Git URL")).toHaveProperty("value", retryInput.url);
  expect(screen.getByLabelText("目录名（可选）")).toHaveProperty("value", retryInput.directory);
  await userEvent.click(screen.getByRole("button", { name: "开始克隆" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(api.startChatSessionRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "w", conversationId: "thread-a", ...retryInput, requestId: expect.any(String) }));
  expect(vi.mocked(api.startChatSessionRepositoryClone).mock.calls[0][0].requestId).not.toBe(old.id);
  await waitFor(() => expect(screen.queryByRole("button", { name: "重新填写并克隆" })).toBeNull());
  expect(screen.getByLabelText("克隆任务 repositories/repo-f81ab")).toBeTruthy();
  client.clear();
});

async function editorAction(name: string) {
  await userEvent.click(screen.getByRole("button", { name: "文件更多操作" }));
  await userEvent.click(screen.getByRole("menuitem", { name }));
}
