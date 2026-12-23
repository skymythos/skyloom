/** @vitest-environment jsdom */
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as projects from "../api/chat-projects";
import type { ChatProject } from "../api/chat-projects";
import * as repositoryApi from "../api/chat-project-repositories";
import * as git from "../lib/http-api";
import type { RepositoryCloneJob } from "../lib/http-api";
import { ApiClientError } from "../api/errors";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { ProjectSettingsDialog } from "./chat-project-dialogs";

vi.mock("@monaco-editor/react", () => ({
  default: ({ value, onChange }: { value: string; onChange: (value: string) => void }) => (
    <textarea aria-label="项目 AGENTS.md 编辑器" value={value} onChange={event => onChange(event.target.value)} />
  ),
  loader: { config: vi.fn() },
}));

vi.mock("../api/chat-projects", () => ({ updateChatProject: vi.fn(), setProjectRepositoryAssociation: vi.fn() }));
vi.mock("../api/chat-project-repositories", () => ({ listProjectRepositories: vi.fn(), listProjectRepositoryClones: vi.fn(), startProjectRepositoryClone: vi.fn() }));
vi.mock("../lib/http-api", () => ({ listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listGitRepositories: vi.fn(), listWorkspaceConnectorDefinitions: vi.fn() }));
const original: ChatProject = { id: "project", userId: "owner", workspaceId: "workspace", kind: "project", name: "持续改进", instructions: "保留重要结论", rootPath: "/workspace/project", revision: 3, archived: false, createdAt: "2026-11-15T00:00:00Z", updatedAt: "2026-11-15T00:00:00Z" };
let jobs: RepositoryCloneJob[];
function Host({ onUpdated, onClose }: { onUpdated: (project: ChatProject) => void; onClose: () => void }) {
  const [open, setOpen] = useState(false);
  const [project, setProject] = useState(original);
  return <><button onClick={() => setOpen(true)}>打开项目设置</button>{open && <ProjectSettingsDialog workspaceId="workspace" project={project} environmentKey="machine:one" initialTab="repositories" onClose={() => { onClose(); setOpen(false); }} onUpdated={next => { onUpdated(next); setProject(next); }} />}</>;
}
async function setup() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const scope = new ClientDraftScope("owner", "workspace");
  const onUpdated = vi.fn(), onClose = vi.fn(), user = userEvent.setup();
  render(<QueryClientProvider client={client}><ClientDraftScopeContext.Provider value={scope}><Host onUpdated={onUpdated} onClose={onClose} /></ClientDraftScopeContext.Provider></QueryClientProvider>);
  await user.click(screen.getByRole("button", { name: "打开项目设置" }));
  await screen.findByText("frontend", { exact: true });
  return { client, scope, user, onUpdated, onClose };
}
async function addURL(user: ReturnType<typeof userEvent.setup>, value = "https://github.com/team/backend.git") {
  await user.click(screen.getByRole("button", { name: "添加仓库" }));
  await user.click(screen.getByRole("tab", { name: "输入 URL" }));
  await user.type(screen.getByRole("textbox", { name: /每行/ }), value);
}
beforeEach(() => {
  vi.resetAllMocks(); jobs = [];
  vi.mocked(repositoryApi.listProjectRepositories).mockResolvedValue({ repositories: [{ name: "frontend", path: "frontend", branch: "main", head: "abc" }], truncated: false });
  vi.mocked(repositoryApi.listProjectRepositoryClones).mockImplementation(async () => ({ jobs }));
  vi.mocked(repositoryApi.startProjectRepositoryClone).mockImplementation(async input => {
    const job: RepositoryCloneJob = { id: input.requestId, path: `repositories/${input.directory}`, state: "queued", retryInput: { ...input, directory: input.directory! }, createdAt: "2026-11-15T01:00:00Z", updatedAt: "2026-11-15T01:00:00Z" };
    jobs = [...jobs, job]; return job;
  });
  vi.mocked(git.listGitConnectors).mockResolvedValue([]);
  vi.mocked(git.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(git.listWorkspaceConnectorDefinitions).mockResolvedValue([]);
  vi.mocked(projects.updateChatProject).mockImplementation(async input => ({ ...original, name: input.name, instructions: input.instructions, revision: 4 }));
});
afterEach(cleanup);

describe("项目设置的真实父子组合", () => {
  it("默认以仓库列表为主，添加按需展开，唯一提交动作归属 Dialog footer", async () => {
    const { user } = await setup();
    expect(screen.getAllByRole("dialog")).toHaveLength(1);
    expect(screen.queryByRole("tab", { name: "输入 URL" })).toBeNull();
    expect(screen.queryByText("已提交", { exact: true })).toBeNull();
    await addURL(user);
    const action = screen.getByRole("button", { name: "添加并克隆 1 个仓库" });
    expect(action.closest('[data-slot="dialog-footer"]')).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "添加并克隆 1 个仓库" })).toHaveLength(1);
    expect(action.closest('[data-slot="dialog-body"]')).toBeNull();
    expect(screen.queryByRole("button", { name: /解析仓库/ })).toBeNull();
    expect(repositoryApi.startProjectRepositoryClone).not.toHaveBeenCalled();
  });

  it("页签切换及关闭重开保留仓库草稿，高级配置不被重建", async () => {
    const { user } = await setup();
    await addURL(user);
    await user.click(screen.getByRole("button", { name: /高级选项$/ }));
    const branch = screen.getByRole("textbox", { name: /分支/ });
    await user.type(branch, "develop");
    await user.click(screen.getByRole("tab", { name: "基本设置" }));
    expect(screen.queryByRole("button", { name: /添加并克隆/ })).toBeNull();
    expect(screen.getByRole("button", { name: "保存设置" }).hasAttribute("disabled")).toBe(true);
    await user.click(screen.getByRole("tab", { name: "Git 仓库" }));
    expect(screen.getByRole("textbox", { name: /分支/ })).toHaveProperty("value", "develop");
    await user.click(screen.getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "打开项目设置" }));
    await user.click(screen.getByRole("button", { name: "打开项目设置" }));
    expect(screen.getByRole("textbox", { name: /分支/ })).toHaveProperty("value", "develop");
    expect(screen.getByRole("textbox", { name: /每行/ })).toHaveProperty("value", "https://github.com/team/backend.git");
    expect(repositoryApi.startProjectRepositoryClone).not.toHaveBeenCalled();
  });

  it("受理期间锁住内外关闭和重复提交，随后从草稿迁入唯一真实任务行", async () => {
    let release!: (value: RepositoryCloneJob) => void;
    vi.mocked(repositoryApi.startProjectRepositoryClone).mockImplementation(() => new Promise(resolve => { release = resolve; }));
    const { user, onClose } = await setup();
    await addURL(user);
    await user.dblClick(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }));
    await waitFor(() => expect(repositoryApi.startProjectRepositoryClone).toHaveBeenCalledTimes(1));
    expect(screen.getByRole("button", { name: "关闭" }).hasAttribute("disabled")).toBe(true);
    await user.keyboard("{Escape}");
    expect(onClose).not.toHaveBeenCalled();
    const input = vi.mocked(repositoryApi.startProjectRepositoryClone).mock.calls[0][0];
    jobs = [{ id: input.requestId, path: "repositories/backend", state: "queued", retryInput: { ...input, directory: input.directory! }, createdAt: "2026-11-15T01:00:00Z", updatedAt: "2026-11-15T01:00:00Z" }];
    await act(async () => release(jobs[0]));
    await screen.findByText("backend", { exact: true });
    expect(screen.queryByRole("button", { name: /添加并克隆/ })).toBeNull();
    expect(screen.getAllByText("repositories/backend")).toHaveLength(1);
    expect(screen.queryByText("已提交", { exact: true })).toBeNull();
    expect(screen.queryByText("尚未添加 Git 仓库。")).toBeNull();
    expect(repositoryApi.startProjectRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "workspace", projectId: "project" }), "machine:one");
    expect(screen.getByRole("button", { name: "关闭" }).hasAttribute("disabled")).toBe(false);
  });

  it("配置失败保留草稿和幂等键，统一保存成功后更新外层项目", async () => {
    const { user, onUpdated } = await setup();
    await user.click(screen.getByRole("tab", { name: "基本设置" }));
    await user.clear(screen.getByRole("textbox", { name: "名称" }));
    await user.type(screen.getByRole("textbox", { name: "名称" }), "新的项目名");
    vi.mocked(projects.updateChatProject).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ ...original, name: "新的项目名", revision: 4 });
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    await screen.findByRole("alert");
    expect(screen.getByRole("textbox", { name: "名称" })).toHaveProperty("value", "新的项目名");
    expect(onUpdated).not.toHaveBeenCalled();
    const first = vi.mocked(projects.updateChatProject).mock.calls[0][0];
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(onUpdated).toHaveBeenCalledTimes(1));
    expect(vi.mocked(projects.updateChatProject).mock.calls[1][0]).toEqual(first);
    expect(await screen.findByRole("dialog", { name: "新的项目名 设置" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "保存设置" }).hasAttribute("disabled")).toBe(true);
  });

  it("repository 类型项目同样解锁 AGENTS.md 编辑保存，并在 409 冲突后重读版本保存", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const scope = new ClientDraftScope("owner", "workspace");
    const onUpdated = vi.fn();
    const user = userEvent.setup();
    const repoProject: ChatProject = { ...original, id: "repo-proj", kind: "repository", name: "文档仓库", instructions: "旧规则", revision: 2 };
    function RepoHost() {
      const [current, setCurrent] = useState(repoProject);
      return (
        <ProjectSettingsDialog
          workspaceId="workspace"
          environmentKey="machine:one"
          project={current}
          initialTab="agents"
          onClose={() => {}}
          onUpdated={next => { onUpdated(next); setCurrent(next); }}
          onReloadProject={async () => ({ ...current, revision: 6 })}
        />
      );
    }
    render(<QueryClientProvider client={client}><ClientDraftScopeContext.Provider value={scope}><RepoHost /></ClientDraftScopeContext.Provider></QueryClientProvider>);
    const editor = await screen.findByRole("textbox", { name: "项目 AGENTS.md 编辑器" });
    await user.clear(editor);
    await user.type(editor, "新项目级规范");
    vi.mocked(projects.updateChatProject)
      .mockRejectedValueOnce(new ApiClientError(409, "conflict", "Revision conflict", null))
      .mockResolvedValueOnce({ ...repoProject, instructions: "新项目级规范", revision: 7 });
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    await screen.findByRole("alert");
    expect((editor as HTMLTextAreaElement).value).toBe("新项目级规范");
    await user.click(screen.getByRole("button", { name: "重读最新项目版本" }));
    await user.click(screen.getByRole("button", { name: "保存设置" }));
    await waitFor(() => expect(projects.updateChatProject).toHaveBeenLastCalledWith(expect.objectContaining({
      projectId: "repo-proj",
      instructions: "新项目级规范",
      expectedRevision: 6,
    })));
    expect(onUpdated).toHaveBeenLastCalledWith(expect.objectContaining({ revision: 7, instructions: "新项目级规范" }));
  });
});
