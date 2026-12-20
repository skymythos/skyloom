// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { Link, MemoryRouter, useLocation, useNavigate } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { activeEdition } from "../edition";
import type { SessionCreationInitial } from "./session-creation-dialog";
import { SessionCreationDialog } from "./session-creation-dialog";
import type { ChatProject } from "../api/chat-projects";
import * as projects from "../api/chat-projects";
import * as api from "../lib/http-api";
import * as preparationApi from "../api/chat-conversation-preparation";
import { listGroupChats } from "../lib/groupchat-api";
import { conversationPreparationKey } from "./session-preparation";
import type { ChatConversation, ChatConversationDetail, GitConnector } from "../lib/types";

vi.mock("../api/chat-projects", async original => ({ ...(await original<typeof import("../api/chat-projects")>()), listChatProjects: vi.fn(), createChatProject: vi.fn(), bindChatProjectMain: vi.fn() }));
vi.mock("../lib/http-api", async original => ({ ...(await original<typeof import("../lib/http-api")>()), listChatConversations: vi.fn(), getRoleIMIdentityStatus: vi.fn(), prepareChatConversation: vi.fn(), getChatConversation: vi.fn(), renameChatConversation: vi.fn(), listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listWorkspaceConnectorDefinitions: vi.fn(), listGitRepositories: vi.fn(), beginGitAuthorization: vi.fn() }));
vi.mock("../lib/groupchat-api", async original => ({ ...(await original<typeof import("../lib/groupchat-api")>()), listGroupChats: vi.fn() }));
vi.mock("../api/chat-conversation-preparation", () => ({ getChatConversationPreparation: vi.fn() }));
const project: ChatProject = { id: "project-1", userId: "user-1", workspaceId: "workspace-1", name: "控制台", kind: "project", mainConversationId: "main-1", rootPath: "/projects/p1", archived: false, revision: 1, createdAt: "2026-10-19", updatedAt: "2026-10-19" };
const workspace: ChatProject = { ...project, id: "repository-1", name: "日常研发", kind: "repository", mainConversationId: undefined };
const github: GitConnector = { id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 };
const gitlab: GitConnector = { ...github, id: "gitlab", name: "Internal GitLab", provider: "gitlab", baseUrl: "https://git.example.com", apiBaseUrl: "https://git.example.com/api/v4" };
let resources: ChatProject[];
function conversation(id: string, projectId?: string): ChatConversation { return { id, userId: "user-1", workspaceId: "workspace-1", type: "agent_session", title: "新会话", projectId, createdAt: "2026-10-19", updatedAt: "2026-10-19" }; }
function detail(id: string, projectId?: string): ChatConversationDetail { return { conversation: conversation(id, projectId), messages: [] }; }
function Navigation({ owner = "user-1" }: { owner?: string }) {
  const location = useLocation(); const navigate = useNavigate(); const workspaceId = location.pathname.split("/")[2] ?? "workspace-1";
  const scope = `${owner}:${workspaceId}`;
  const [state, setState] = useState<{ scope: string; initial: SessionCreationInitial | null }>({ scope, initial: null });
  const initial = state.scope === scope ? state.initial : null; const setInitial = (initial: SessionCreationInitial | null) => setState({ scope, initial });
  return <><Link to="/w/workspace-2/chat">切换工作区</Link>
    <button onClick={() => setInitial({ scene: "single" })}>新建会话</button><button onClick={() => setInitial({ scene: "project" })}>新建项目</button><button onClick={() => setInitial({ scene: "repositories" })}>新建仓库分组</button>
    <button onClick={() => setInitial({ scene: "repositories", projectId: "repository-1" })}>在日常研发中新建会话</button>
    {initial && <SessionCreationDialog workspaceId={workspaceId} userId={owner} projects={resources} initial={initial} onClose={() => setInitial(null)} onCreated={target => { setInitial(null); if (target.conversation) navigate(target.href); }} />}<output data-testid="location">{location.pathname}{location.search}</output></>;
}
function mount() { const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } }); const view = (owner = "user-1") => <QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-1/chat"]}><Navigation owner={owner} /></MemoryRouter></QueryClientProvider>; const rendered = render(view()); return { client, changeOwner: (owner: string) => rendered.rerender(view(owner)) }; }
const creationLabels = { Single: "新建会话", Project: "新建项目", Repositories: "新建仓库分组" } as const;
async function start(user: ReturnType<typeof userEvent.setup>, mode: keyof typeof creationLabels = "Single") {
  const label = creationLabels[mode];
  await user.click(await screen.findByRole("button", { name: label }));
  const dialog = screen.getByRole("dialog", { name: label });
  expect(within(dialog).queryByRole("radio")).toBeNull();
  expect(within(dialog).queryByRole("radiogroup")).toBeNull();
}
function GroupCreation() {
  const location = useLocation(); const navigate = useNavigate(); const [open, setOpen] = useState(true);
  return <>{open && <SessionCreationDialog workspaceId="workspace-1" userId="user-1" projects={[]} initial={{ scene: "group" }} onClose={() => setOpen(false)} onCreated={target => { setOpen(false); navigate(target.href); }} />}<output data-testid="location">{location.pathname}{location.search}</output></>;
}
function mountGroup() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-1/chat"]}><GroupCreation /></MemoryRouter></QueryClientProvider>);
}
async function choose(user: ReturnType<typeof userEvent.setup>, label: string, option: string) { await user.click(screen.getByRole("combobox", { name: label })); await user.click(screen.getByRole("option", { name: option })); }

beforeEach(() => {
  vi.resetAllMocks(); window.localStorage.clear(); resources = [project, workspace];
  HTMLElement.prototype.hasPointerCapture = vi.fn(() => false); HTMLElement.prototype.setPointerCapture = vi.fn(); HTMLElement.prototype.scrollIntoView = vi.fn();
  vi.mocked(projects.listChatProjects).mockImplementation(async () => ({ items: [...resources], total: resources.length }));
  vi.mocked(projects.createChatProject).mockImplementation(async input => { const next = { ...project, id: "created", name: input.name, kind: input.kind, mainConversationId: undefined, repositories: input.repositories }; resources = [...resources, next]; return next; });
  vi.mocked(projects.bindChatProjectMain).mockImplementation(async input => { const next = { ...resources.find(item => item.id === input.projectId)!, mainConversationId: input.conversationId }; resources = resources.map(item => item.id === next.id ? next : item); return next; });
  vi.mocked(api.prepareChatConversation).mockImplementation(async (_ws, _key, _runtime, projectId) => detail("prepared", projectId));
  vi.mocked(preparationApi.getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: [{ id: "environment", kind: "environment", name: "environment", state: "ready" }, { id: "workspace", kind: "workspace", name: "workspace", state: "ready" }] });
  vi.mocked(api.getChatConversation).mockImplementation(async (_ws, id) => detail(id, "project-1"));
  vi.mocked(api.renameChatConversation).mockImplementation(async (_ws, id, title) => ({ ...conversation(id), title }));
  vi.mocked(api.listChatConversations).mockResolvedValue([]); vi.mocked(api.getRoleIMIdentityStatus).mockResolvedValue({ bound: false });
  vi.mocked(api.listGitConnectors).mockResolvedValue([github, gitlab]); vi.mocked(api.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 1 }, { connectorId: "gitlab", configured: true, revision: 2 }]);
  vi.mocked(api.listWorkspaceConnectorDefinitions).mockResolvedValue([]); vi.mocked(api.listGitRepositories).mockResolvedValue([]); vi.mocked(listGroupChats).mockResolvedValue({ items: [], total: 0 });
});
afterEach(cleanup);

it("其他会话入口打开固定Single表单，立即保存会话且不创建Project", async () => {
  const user = userEvent.setup(); mount(); await start(user);
  expect(screen.getAllByRole("dialog")).toHaveLength(1); expect(screen.queryByRole("radio", { name: "Group" })).toBeNull();
  await user.type(screen.getByRole("textbox", { name: "会话名称（可选）" }), "讨论接口");
  await user.click(screen.getByRole("button", { name: "创建会话" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(api.prepareChatConversation).toHaveBeenCalledWith("workspace-1", expect.any(String), undefined, undefined, { kind: "cloud" }, []);
  expect(projects.createChatProject).not.toHaveBeenCalled(); expect(api.renameChatConversation).toHaveBeenCalledWith("workspace-1", "prepared", "讨论接口", { kind: "cloud" });
  await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/w/workspace-1/chat?mode=agent&conversation=prepared"));
  expect(screen.queryByRole("button", { name: "创建项目" })).toBeNull(); expect(screen.queryByRole("button", { name: "新建 Agent 会话" })).toBeNull();
});

it("创建成功立即进入会话路由，资源准备交给页面且不打开准备弹窗", async () => {
  vi.mocked(preparationApi.getChatConversationPreparation).mockImplementation(() => new Promise(() => {}));
  const user = userEvent.setup(); const { client } = mount();
  const key = conversationPreparationKey("user-1", "workspace-1", "cloud", "prepared");
  client.setQueryData(key, { state: "ready" });
  await start(user);
  await user.click(screen.getByRole("button", { name: "创建会话" }));
  await waitFor(() => expect(screen.getByTestId("location").textContent).toContain("conversation=prepared"));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  expect(preparationApi.getChatConversationPreparation).not.toHaveBeenCalled();
  expect(api.prepareChatConversation).toHaveBeenCalledOnce();
});

it.each(["Project", "Repositories"] as const)("新建%s遵守项目与会话的独立创建边界", async mode => {
  const user = userEvent.setup(); mount(); await start(user, mode);
  await user.type(screen.getByRole("textbox", { name: mode === "Project" ? "项目名称" : "工作区名称" }), "新空间");
  expect(screen.queryByLabelText("授权目录（可选）")).toBeNull();
  await user.click(screen.getByRole("button", { name: mode === "Project" ? "创建项目" : "创建工作区并开始会话" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(projects.createChatProject).toHaveBeenCalledWith({ workspaceId: "workspace-1", name: "新空间", kind: mode === "Project" ? "project" : "repository", repositories: [], idempotencyKey: expect.any(String) });
  if (mode === "Project") {
    expect(api.prepareChatConversation).not.toHaveBeenCalled();
    expect(screen.getByTestId("location").textContent).toBe("/w/workspace-1/chat");
  } else {
    expect(api.prepareChatConversation).toHaveBeenCalledWith("workspace-1", expect.any(String), undefined, "created", { kind: "cloud" }, undefined);
    await waitFor(() => expect(screen.getByTestId("location").textContent).toContain("project=created"));
  }
  expect(projects.bindChatProjectMain).not.toHaveBeenCalled();
});

it("新建项目仅显示名称及可选资源，分组有间距且辅助配置不挤占主操作", async () => {
  const user = userEvent.setup(); mount(); await start(user, "Project");
  const dialog = screen.getByRole("dialog", { name: "新建项目" });
  const name = within(dialog).getByRole("textbox", { name: "项目名称" });
  const repositories = within(dialog).getByRole("region", { name: "代码仓库（可选）" });
  expect(screen.queryByRole("combobox", { name: "项目" })).toBeNull();
  expect(screen.queryByRole("textbox", { name: "会话名称（可选）" })).toBeNull();
  expect(name.closest("form")?.className).toContain("grid min-w-0 gap-6");
  expect(dialog.className).toContain("max-w-2xl");
  expect(document.activeElement).toBe(name);
  expect(within(dialog).getAllByText("代码仓库（可选）")).toHaveLength(1);
  await within(repositories).findByText("按需添加一个或多个仓库，也可留空。");
  const add = within(repositories).getByRole("button", { name: "添加仓库" });
  const configure = within(repositories).getByRole("button", { name: "配置连接" });
  expect(add.parentElement?.contains(configure)).toBe(false);
  expect(within(dialog).getAllByRole("button", { name: "创建项目" })).toHaveLength(1);
  await user.type(name, "MaaS-SSO");
  await user.click(add);
  expect(within(repositories).queryByText("按需添加一个或多个仓库，也可留空。")).toBeNull();
  expect(within(dialog).getByRole("button", { name: "创建项目" }).hasAttribute("disabled")).toBe(true);
  await user.click(within(repositories).getByRole("button", { name: "移除仓库 1" }));
  expect(within(repositories).getByText("按需添加一个或多个仓库，也可留空。")).toBeTruthy();
  await user.click(within(dialog).getByRole("button", { name: "创建项目" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(projects.createChatProject).toHaveBeenCalledWith(expect.objectContaining({ name: "MaaS-SSO", repositories: [] }));
});

it("没有已配置连接仍可零仓库创建项目，禁用添加时说明下一步", async () => {
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([]);
  const user = userEvent.setup(); mount(); await start(user, "Project");
  await screen.findByText("如需添加仓库，请先配置代码连接；也可留空。");
  expect(screen.getByRole("button", { name: "添加仓库" }).hasAttribute("disabled")).toBe(true);
  expect(screen.getByRole("button", { name: "配置连接" }).hasAttribute("disabled")).toBe(false);
  await user.type(screen.getByRole("textbox", { name: "项目名称" }), "非代码项目");
  await user.click(screen.getByRole("button", { name: "创建项目" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(projects.createChatProject).toHaveBeenCalledWith(expect.objectContaining({ name: "非代码项目", repositories: [] }));
});

it("仓库分组内的加号打开预选分组的固定表单，并保存独立会话", async () => {
  const user = userEvent.setup(); mount(); await user.click(await screen.findByRole("button", { name: "在日常研发中新建会话" }));
  expect(screen.getByRole("dialog", { name: "新建会话" })).toBeTruthy();
  expect(screen.queryByRole("radio")).toBeNull();
  expect(screen.getByRole("combobox", { name: "工作区" }).textContent).toContain("日常研发");
  await user.click(screen.getByRole("button", { name: "创建会话" }));
  await waitFor(() => expect(screen.getByTestId("location").textContent).toContain("project=repository-1"));
  expect(projects.createChatProject).not.toHaveBeenCalled(); expect(projects.bindChatProjectMain).not.toHaveBeenCalled();
});

it("Single的多个不同Connector仓库只随prepare提交，失败保留草稿与幂等身份", async () => {
  vi.mocked(api.prepareChatConversation).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce(detail("prepared"));
  const user = userEvent.setup(); mount(); await start(user);
  await user.click(screen.getByRole("button", { name: "添加仓库" })); await user.type(screen.getByRole("combobox", { name: "仓库 1" }), "https://github.com/org/one.git");
  await user.click(screen.getByRole("button", { name: "添加仓库" })); await choose(user, "代码连接 2", "Internal GitLab"); await user.type(screen.getByRole("combobox", { name: "仓库 2" }), "git@git.example.com:team/two.git");
  expect((screen.getByRole("combobox", { name: "仓库 1" }) as HTMLInputElement).value).toBe("https://github.com/org/one.git");
  expect((screen.getByRole("combobox", { name: "仓库 2" }) as HTMLInputElement).value).toBe("git@git.example.com:team/two.git");
  await waitFor(() => expect(screen.getByRole("button", { name: "创建会话" }).hasAttribute("disabled")).toBe(false));
  await user.click(screen.getByRole("button", { name: "创建会话" })); await screen.findByRole("alert");
  await user.click(screen.getByRole("button", { name: "重试" })); await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(api.prepareChatConversation).toHaveBeenCalledWith("workspace-1", expect.any(String), undefined, undefined, { kind: "cloud" }, [{ connectorId: "github", repositoryUrl: "https://github.com/org/one.git" }, { connectorId: "gitlab", repositoryUrl: "git@git.example.com:team/two.git" }]);
  expect(vi.mocked(api.prepareChatConversation).mock.calls[0][1]).toBe(vi.mocked(api.prepareChatConversation).mock.calls[1][1]);
  expect(projects.createChatProject).not.toHaveBeenCalled();
});

it("新建会话的长仓库候选允许滚轮并保留输入焦点和父弹窗背景锁", async () => {
  vi.mocked(api.listGitRepositories).mockResolvedValue(Array.from({ length: 40 }, (_, index) => ({ connectorId: "github", provider: "github" as const, fullName: `org/repo-${index}`, cloneUrl: `https://github.com/org/repo-${index}.git`, webUrl: `https://github.com/org/repo-${index}`, private: false, defaultBranch: "main" })));
  const user = userEvent.setup(); mount(); await start(user);
  await user.click(screen.getByRole("button", { name: "添加仓库" }));
  const input = screen.getByRole("combobox", { name: "仓库 1" });
  await user.click(input); await user.keyboard("org");
  const list = await screen.findByRole("listbox", { name: "仓库 1" });
  await waitFor(() => expect(within(list).getAllByRole("option")).toHaveLength(40));
  Object.defineProperties(list, { clientHeight: { value: 200 }, scrollHeight: { value: 1200 } });
  list.style.overflowY = "auto";
  const wheel = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY: 120 });
  within(list).getAllByRole("option")[0].dispatchEvent(wheel);
  expect(wheel.defaultPrevented).toBe(false);
  const dialog = screen.getByRole("dialog", { name: "新建会话" });
  expect(dialog.contains(list)).toBe(true);
  expect(document.activeElement).toBe(input);
  const backgroundWheel = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY: 120 });
  document.body.dispatchEvent(backgroundWheel); expect(backgroundWheel.defaultPrevented).toBe(true);
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("listbox")).toBeNull(); expect(dialog.isConnected).toBe(true);
  await user.click(input);
  await user.click(await screen.findByRole("option", { name: "org/repo-0" }));
  expect((input as HTMLInputElement).value).toBe("https://github.com/org/repo-0.git");
  expect(document.activeElement).toBe(input);
  await user.click(screen.getByRole("button", { name: "取消" }));
  const releasedWheel = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY: 120 });
  document.body.dispatchEvent(releasedWheel); expect(releasedWheel.defaultPrevented).toBe(false);
  expect(api.prepareChatConversation).not.toHaveBeenCalled();
});

it("资源创建成功但prepare失败后，重试沿用资源且不重复创建", async () => {
  vi.mocked(api.prepareChatConversation).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce(detail("prepared", "created"));
  const user = userEvent.setup(); mount(); await start(user, "Repositories"); await user.type(screen.getByRole("textbox", { name: "工作区名称" }), "重试空间");
  await user.click(screen.getByRole("button", { name: "创建工作区并开始会话" })); await screen.findByRole("alert");
  await user.click(screen.getByRole("button", { name: "重试" })); await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(projects.createChatProject).toHaveBeenCalledOnce(); expect(api.prepareChatConversation).toHaveBeenCalledTimes(2);
});

it.runIf(activeEdition().capabilities.groupCollaboration)("固定Group表单完整分页选择已有群，不在Web创建群", async () => {
  vi.mocked(api.getRoleIMIdentityStatus).mockResolvedValue({ bound: true });
  const groups = Array.from({ length: 101 }, (_, index) => ({ groupChatId: `group-${index}`, topicId: "main", name: `群 ${index}`, membership: { workspaceId: "workspace-1" } }));
  groups[0] = { ...groups[0]!, name: "其他工作区群", membership: { workspaceId: "workspace-2" } };
  vi.mocked(listGroupChats).mockImplementation(async ({ page }) => ({ items: groups.slice((page - 1) * 100, page * 100), total: groups.length }) as never);
  const user = userEvent.setup(); mountGroup();
  expect(screen.queryByRole("radio")).toBeNull();
  await waitFor(() => expect(listGroupChats).toHaveBeenCalledTimes(2));
  await user.click(screen.getByRole("combobox", { name: "企业 IM 群" }));
  expect(screen.queryByRole("option", { name: "其他工作区群" })).toBeNull();
  await user.click(screen.getByRole("option", { name: "群 100" }));
  await user.click(screen.getByRole("button", { name: "进入群会话" })); await waitFor(() => expect(screen.getByTestId("location").textContent).toContain("groupChat=group-100"));
  expect(api.prepareChatConversation).not.toHaveBeenCalled(); expect(projects.createChatProject).not.toHaveBeenCalled();
});

it.runIf(activeEdition().capabilities.groupCollaboration)("固定Group表单在IM已绑定但尚无群时提供真实群目录入口", async () => {
  vi.mocked(api.getRoleIMIdentityStatus).mockResolvedValue({ bound: true });
  const user = userEvent.setup(); mountGroup();
  expect(screen.queryByRole("radio")).toBeNull();
  await screen.findByText(/尚无可读取的群/); await user.click(screen.getByRole("button", { name: "查看群目录" }));
  expect(screen.getByTestId("location").textContent).toBe("/w/workspace-1/group-chats");
});

it("授权请求进行中不能重复发起，返回保留固定项目与仓库草稿", async () => {
  let finish!: (value: { authorizationUrl: string; expiresAt: string }) => void;
  vi.mocked(api.beginGitAuthorization).mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
  const popup = { closed: false, location: { href: "" }, close: vi.fn(), focus: vi.fn() };
  const open = vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
  const user = userEvent.setup(); mount(); await start(user, "Project"); await user.type(screen.getByRole("textbox", { name: "项目名称" }), "保留名称");
  await user.click(screen.getByRole("button", { name: "添加仓库" }));
  await user.type(screen.getByRole("combobox", { name: "仓库 1" }), "https://github.com/org/draft.git");
  await user.click(screen.getByRole("button", { name: "管理凭据" }));
  await user.click(await screen.findByRole("button", { name: "重新授权" }));
  expect(screen.getByRole("button", { name: "正在打开授权页面…" }).hasAttribute("disabled")).toBe(true);
  expect(api.beginGitAuthorization).toHaveBeenCalledTimes(1);
  await act(async () => finish({ authorizationUrl: "https://github.com/oauth", expiresAt: "2099-01-01" }));
  popup.closed = true;
  await waitFor(() => expect(api.getUserGitCredentials).toHaveBeenCalledTimes(2));
  await user.click(screen.getByRole("button", { name: "取消" }));
  expect((screen.getByRole("textbox", { name: "项目名称" }) as HTMLInputElement).value).toBe("保留名称");
  expect((screen.getByRole("combobox", { name: "仓库 1" }) as HTMLInputElement).value).toBe("https://github.com/org/draft.git");
  open.mockRestore();
});

it.each(["account", "workspace"])("%s切换后，创建资源晚到响应不继续prepare或导航", async scope => {
  let finish!: (value: ChatProject) => void;
  vi.mocked(projects.createChatProject).mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
  const user = userEvent.setup(); const page = mount(); await start(user, "Project");
  await user.type(screen.getByRole("textbox", { name: "项目名称" }), "旧账号项目"); await user.click(screen.getByRole("button", { name: "创建项目" }));
  if (scope === "account") page.changeOwner("user-2");
  else fireEvent.click(screen.getByRole("link", { name: "切换工作区", hidden: true }));
  await act(async () => finish({ ...project, id: "old-created", mainConversationId: undefined }));
  expect(screen.queryByRole("dialog")).toBeNull(); expect(api.prepareChatConversation).not.toHaveBeenCalled(); expect(projects.bindChatProjectMain).not.toHaveBeenCalled();
  expect(screen.getByTestId("location").textContent).toBe(scope === "account" ? "/w/workspace-1/chat" : "/w/workspace-2/chat"); expect(page.client.getQueryData(["chat", "workspace-1", "prepared"])).toBeUndefined();
});

it("已有资源保留历史仓库binding，Connector删除时摘要标不可用", async () => {
  resources = [{ ...workspace, repositories: [{ connectorId: "deleted", repositoryUrl: "https://old.example/org/repo.git", fullName: "org/repo", provider: "gitlab", directory: "repo" }] }];
  const user = userEvent.setup(); mount(); await start(user, "Repositories"); await choose(user, "工作区", "日常研发");
  const summary = await screen.findByRole("list", { name: "关联仓库" });
  expect(within(summary).getByText("org/repo")).toBeTruthy();
  expect(within(summary).getByText("https://old.example/org/repo.git")).toBeTruthy();
  await within(summary).findByText("连接不可用");
  expect(screen.queryByRole("button", { name: "添加仓库" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "创建会话" }));
  await waitFor(() => expect(screen.getByTestId("location").textContent).toContain("conversation=prepared"));
  expect(resources[0]!.repositories).toHaveLength(1); expect(projects.createChatProject).not.toHaveBeenCalled();
});

it("项目创建失败保留名称和命令身份，空资源重试不会创建会话", async () => {
  vi.mocked(projects.createChatProject).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ ...project, id: "created", mainConversationId: undefined });
  const user = userEvent.setup(); mount(); await start(user, "Project");
  await user.type(screen.getByRole("textbox", { name: "项目名称" }), "保留项目");
  await user.click(screen.getByRole("button", { name: "创建项目" }));
  await screen.findByRole("alert");
  expect((screen.getByRole("textbox", { name: "项目名称" }) as HTMLInputElement).value).toBe("保留项目");
  await user.click(screen.getByRole("button", { name: "重试" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(vi.mocked(projects.createChatProject).mock.calls[0][0].idempotencyKey).toBe(vi.mocked(projects.createChatProject).mock.calls[1][0].idempotencyKey);
  expect(api.prepareChatConversation).not.toHaveBeenCalled();
  expect(projects.bindChatProjectMain).not.toHaveBeenCalled();
});
