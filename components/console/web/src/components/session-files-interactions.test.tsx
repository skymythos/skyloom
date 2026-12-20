// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import type { ConversationFile, ConversationFileScope } from "../lib/types";
import { clearSessionEditorState } from "./session-editor-state";
import { SessionFilesPanel } from "./session-files-panel";

vi.mock("./session-code-editor", () => ({
 SessionCodeEditor: ({ value, onChange, readOnly }: { value: string; onChange: (value: string) => void; readOnly: boolean }) => <textarea aria-label="交互测试源码" value={value} readOnly={readOnly} onChange={(event) => onChange(event.target.value)} />,
}));
vi.mock("../lib/http-api", () => ({
 listSessionRepositories: vi.fn().mockResolvedValue({ repositories: [], truncated: false }),
 getSessionRepositoryChanges: vi.fn(), getSessionRepositoryDiff: vi.fn(), editChatSessionFile: vi.fn(),
 listChatSessionFiles: vi.fn(), readChatSessionFile: vi.fn(), startChatSessionRepositoryClone: vi.fn(),
 listChatSessionRepositoryClones: vi.fn().mockResolvedValue({ jobs: [] }),
 listGitConnectors: vi.fn().mockResolvedValue([]), getUserGitCredentials: vi.fn().mockResolvedValue([]), listGitRepositories: vi.fn(),
}));
const commandBoundary = vi.hoisted(() => ({ execute: vi.fn(), adoptCurrent: vi.fn() }));
vi.mock("./use-session-file-commands", () => ({ useSessionFileCommands: () => ({ commands: commandBoundary, connected: true }) }));

const clients: QueryClient[] = [];
const file = (path: string, directory = false): ConversationFile => ({ path, name: path.split("/").at(-1)!, kind: directory ? "directory" : "file", size: 10, modifiedAt: "", text: !directory });
const files = [file("A.ts"), file("B.ts"), file("C.ts"), file("folder", true), file("folder/child.ts")];

beforeEach(() => {
 vi.clearAllMocks();
 clearSessionEditorState();
 vi.mocked(api.listChatSessionFiles).mockResolvedValue({ files });
 vi.mocked(api.readChatSessionFile).mockImplementation(async (_workspace, _conversation, _scope, path) => ({
  file: files.find((item) => item.path === path) ?? file(path), contentBase64: btoa(`saved:${path}`), nextOffset: 10, eof: true, revision: `revision:${path}`,
 }));
 commandBoundary.execute.mockImplementation(async ({ path }: { path: string }) => ({ path, revision: "next-revision", phase: "completed" }));
});
afterEach(() => { cleanup(); clients.forEach((client) => client.clear()); clients.length = 0; clearSessionEditorState(); });

async function renderPanel(scope: ConversationFileScope = "repositories", readOnly = false) {
 const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
 clients.push(client);
 render(<QueryClientProvider client={client}><SessionFilesPanel workspaceId="w" conversationId="interactions" scope={scope} fixedScope embedded readOnly={readOnly} /></QueryClientProvider>);
 await screen.findByRole("tree");
}
async function openFile(name: string) {
 await userEvent.click(screen.getByRole("button", { name: `打开文件 ${name}` }));
 await waitFor(() => expect(screen.getByLabelText("交互测试源码")).toHaveProperty("value", `saved:${name === "child.ts" ? "folder/child.ts" : name}`));
}
async function selectMenu(target: HTMLElement, action: "rename" | "delete") {
 fireEvent.contextMenu(target, { button: 2, clientX: 20, clientY: 20 });
 await userEvent.click(await screen.findByRole("menuitem", { name: action === "rename" ? "重命名选中项" : "删除选中项" }));
 return screen.findByRole("dialog");
}
function expectActive(name: string) {
 expect(screen.getByRole("tab", { name })).toHaveProperty("ariaSelected", "true");
}

it("关闭后台标签不切换当前文件，关闭当前标签选择右邻，最后一个关闭后可重新打开", async () => {
 await renderPanel();
 for (const name of ["A.ts", "B.ts", "C.ts"]) await openFile(name);
 await userEvent.click(screen.getByRole("button", { name: "关闭文件 B.ts" }));
 expect(screen.queryByRole("tab", { name: "B.ts" })).toBeNull();
 expectActive("C.ts");
 expect(screen.getByLabelText("交互测试源码")).toHaveProperty("value", "saved:C.ts");
 await userEvent.click(screen.getByRole("tab", { name: "A.ts" }));
 await userEvent.click(screen.getByRole("button", { name: "关闭文件 A.ts" }));
 expectActive("C.ts");
 await userEvent.click(screen.getByRole("button", { name: "关闭文件 C.ts" }));
 expect(screen.getByText("打开文件开始编辑")).toBeTruthy();
 expect(screen.queryByLabelText("交互测试源码")).toBeNull();
 await openFile("A.ts");
 expectActive("A.ts");
 expect(api.readChatSessionFile).toHaveBeenCalledTimes(4);
});

it("关闭未保存文件可继续编辑保留草稿，放弃后重新打开读取磁盘", async () => {
 await renderPanel();
 await openFile("A.ts");
 fireEvent.change(screen.getByLabelText("交互测试源码"), { target: { value: "unsaved A" } });
 await userEvent.click(screen.getByRole("button", { name: "关闭文件 A.ts" }));
 expect(screen.getByRole("dialog", { name: "文件尚未保存" })).toBeTruthy();
 await userEvent.click(screen.getByRole("button", { name: "继续编辑" }));
 expectActive("A.ts ●");
 expect(screen.getByLabelText("交互测试源码")).toHaveProperty("value", "unsaved A");
 await userEvent.click(screen.getByRole("button", { name: "关闭文件 A.ts" }));
 await userEvent.click(screen.getByRole("button", { name: "放弃修改并关闭" }));
 expect(screen.queryByRole("tab", { name: "A.ts ●" })).toBeNull();
 expect(screen.getByText("打开文件开始编辑")).toBeTruthy();
 await openFile("A.ts");
 expect(commandBoundary.execute).not.toHaveBeenCalled();
});

it("保存期间禁用标签关闭，保存完成后恢复关闭", async () => {
 let finish!: (value: { path: string; revision: string }) => void;
 commandBoundary.execute.mockReturnValueOnce(new Promise((resolve) => { finish = resolve; }));
 await renderPanel();
 await openFile("A.ts");
 fireEvent.change(screen.getByLabelText("交互测试源码"), { target: { value: "saved edit" } });
 await userEvent.click(screen.getByRole("button", { name: "保存" }));
 const close = screen.getByRole("button", { name: "关闭文件 A.ts" });
 expect(close).toHaveProperty("disabled", true);
 await userEvent.click(close);
 expectActive("A.ts ●");
 expect(screen.queryByRole("dialog")).toBeNull();
 await act(async () => finish({ path: "A.ts", revision: "saved-revision" }));
 expect(close).toHaveProperty("disabled", false);
 await userEvent.click(close);
 expect(screen.queryByRole("tab", { name: "A.ts" })).toBeNull();
});

it.each(["repositories", "inputs", "artifacts"] as const)("%s 右键后台文件固定删除对象和命令作用域，保留正在编辑的文件", async (scope) => {
 await renderPanel(scope);
 await openFile("A.ts");
 const dialog = await selectMenu(screen.getByRole("button", { name: "打开文件 B.ts" }), "delete");
 expect(within(dialog).getByText("删除 B.ts？目录必须为空，删除后无法从此面板撤销。")).toBeTruthy();
 await userEvent.click(within(dialog).getByRole("button", { name: "确认" }));
 await waitFor(() => expect(commandBoundary.execute).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "w", conversationId: "interactions", action: "delete", scope, path: "B.ts", revision: "revision:B.ts" })));
 expect(api.readChatSessionFile).toHaveBeenLastCalledWith("w", "interactions", scope, "B.ts", 0, 256 << 10);
 expectActive("A.ts");
 expect(screen.getByLabelText("交互测试源码")).toHaveProperty("value", "saved:A.ts");
});

it("搜索结果右键重命名绑定结果路径，失败时保留输入供重试", async () => {
 await renderPanel("inputs");
 await openFile("A.ts");
 fireEvent.change(screen.getByRole("textbox", { name: "按文件名查找" }), { target: { value: "child" } });
 const dialog = await selectMenu(screen.getByRole("button", { name: "folder/child.ts" }), "rename");
 const path = within(dialog).getByRole("textbox");
 expect(path).toHaveProperty("value", "folder/child.ts");
 fireEvent.change(path, { target: { value: "folder/renamed.ts" } });
 commandBoundary.execute.mockRejectedValueOnce(new Error("disk rejected"));
 await userEvent.click(within(dialog).getByRole("button", { name: "确认" }));
 expect(await within(dialog).findByRole("alert")).toBeTruthy();
 expect(path).toHaveProperty("value", "folder/renamed.ts");
 await userEvent.click(within(dialog).getByRole("button", { name: "确认" }));
 await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
 expect(commandBoundary.execute).toHaveBeenNthCalledWith(2, expect.objectContaining({ action: "rename", scope: "inputs", path: "folder/child.ts", destination: "folder/renamed.ts", revision: "revision:folder/child.ts" }));
 expectActive("A.ts");
});

it.each(["rename", "delete"] as const)("文件夹右键 %s 提交目录对象，不读取当前文件作为目标", async (action) => {
 await renderPanel("artifacts");
 await openFile("A.ts");
 const dialog = await selectMenu(screen.getByRole("button", { name: "折叠文件夹 folder" }), action);
 if (action === "rename") fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "renamed-folder" } });
 await userEvent.click(within(dialog).getByRole("button", { name: "确认" }));
 await waitFor(() => expect(commandBoundary.execute).toHaveBeenCalledWith(expect.objectContaining({ action, scope: "artifacts", path: "folder", destination: action === "rename" ? "renamed-folder" : undefined })));
 expect(api.readChatSessionFile).toHaveBeenCalledTimes(1);
 expectActive("A.ts");
});

it.each(["rename", "delete"] as const)("文件夹 %s 被未保存后代保护，取消后保留草稿", async (action) => {
 await renderPanel();
 await openFile("child.ts");
 fireEvent.change(screen.getByLabelText("交互测试源码"), { target: { value: "draft child" } });
 const dialog = await selectMenu(screen.getByRole("button", { name: "折叠文件夹 folder" }), action);
 if (action === "rename") fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "other-folder" } });
 await userEvent.click(within(dialog).getByRole("button", { name: "确认" }));
 expect(await within(dialog).findByRole("alert")).toHaveProperty("textContent", "该文件或目录中有未保存内容，请先保存或关闭对应标签。");
 expect(commandBoundary.execute).not.toHaveBeenCalled();
 await userEvent.click(within(dialog).getByRole("button", { name: "取消" }));
 expectActive("child.ts ●");
 expect(screen.getByLabelText("交互测试源码")).toHaveProperty("value", "draft child");
});

it("只读面板的文件、目录和搜索结果右键均不暴露写菜单", async () => {
 await renderPanel("inputs", true);
 await openFile("A.ts");
 fireEvent.contextMenu(screen.getByRole("button", { name: "折叠文件夹 folder" }), { button: 2 });
 expect(screen.queryByRole("menu")).toBeNull();
 fireEvent.contextMenu(screen.getByRole("button", { name: "打开文件 B.ts" }), { button: 2 });
 expect(screen.getAllByRole("menuitem").map((item) => item.textContent?.trim())).toEqual(["下载当前文件"]);
 fireEvent.keyDown(document.body, { key: "Escape" });
 fireEvent.change(screen.getByRole("textbox", { name: "按文件名查找" }), { target: { value: "child" } });
 fireEvent.contextMenu(screen.getByRole("button", { name: "folder/child.ts" }), { button: 2 });
 expect(screen.getAllByRole("menuitem").map((item) => item.textContent?.trim())).toEqual(["下载当前文件"]);
 expect(screen.queryByRole("button", { name: "添加文件或文件夹" })).toBeNull();
 expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
 expect(screen.getByLabelText("交互测试源码")).toHaveProperty("readOnly", true);
 expect(commandBoundary.execute).not.toHaveBeenCalled();
});
