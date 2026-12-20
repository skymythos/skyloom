/** @vitest-environment jsdom */
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as projects from "../api/chat-projects";
import type { ChatProject } from "../api/chat-projects";
import * as repositories from "../api/chat-project-repositories";
import * as git from "../lib/http-api";
import { ProjectSettingsDialog } from "./chat-project-dialogs";
import { ProjectRepositoryList } from "./project-repository-list";

vi.mock("../api/chat-projects", () => ({ createChatProject: vi.fn(), updateChatProject: vi.fn(), setProjectRepositoryAssociation: vi.fn() }));
vi.mock("../api/chat-project-repositories", () => ({ listProjectRepositories: vi.fn(), listProjectRepositoryClones: vi.fn(), startProjectRepositoryClone: vi.fn() }));
vi.mock("../lib/http-api", () => ({ listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listGitRepositories: vi.fn() }));

const project: ChatProject = { id: "project-1", userId: "user-1", workspaceId: "workspace-1", name: "持续改进", rootPath: "/workspace/projects/one", revision: 2, archived: false, createdAt: "2026-10-17T00:00:00Z", updatedAt: "2026-10-17T00:00:00Z" };
const checkout = [{ name: "frontend", path: "frontend", head: "abc", branch: "main" }, { name: "backend", path: "backend", head: "def", branch: "develop" }];
let serverProject: ChatProject;
let serverRepositories: typeof checkout;
function Harness({ initial, onUpdated, onClose }: { initial: ChatProject; onUpdated: (value: ChatProject) => void; onClose: () => void }) {
  const [value, setValue] = useState(initial);
  return <ProjectSettingsDialog workspaceId={value.workspaceId} environmentKey="cloud" project={value} initialTab="repositories" onClose={onClose} onUpdated={next => { onUpdated(next); setValue(next); }} />;
}
function setup(initial: ChatProject = project) {
  serverProject = initial;
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const onUpdated = vi.fn(), onClose = vi.fn();
  render(<QueryClientProvider client={client}><Harness initial={initial} onUpdated={onUpdated} onClose={onClose} /></QueryClientProvider>);
  return { client, onUpdated, onClose, user: userEvent.setup() };
}

beforeEach(() => {
  vi.resetAllMocks();
  serverProject = project;
  serverRepositories = checkout;
  vi.mocked(repositories.listProjectRepositories).mockImplementation(async () => ({ repositories: serverRepositories, detachedRepositories: serverProject.detachedRepositories ?? [], truncated: false }));
  vi.mocked(repositories.listProjectRepositoryClones).mockResolvedValue({ jobs: [] });
  vi.mocked(git.listGitConnectors).mockResolvedValue([]);
  vi.mocked(git.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(projects.setProjectRepositoryAssociation).mockImplementation(async input => {
    const detached = new Set(serverProject.detachedRepositories ?? []);
    if (input.associated) detached.delete(input.repositoryPath); else detached.add(input.repositoryPath);
    serverProject = { ...serverProject, revision: serverProject.revision + 1, detachedRepositories: [...detached] };
    return serverProject;
  });
});
afterEach(cleanup);

describe("仓库的非破坏性关联", () => {
  it("默认关联已有 checkout，取消确认不写入，Escape 只关闭内层并恢复焦点", async () => {
    const { user, onClose, onUpdated } = setup();
    const trigger = await screen.findByRole("button", { name: "取消关联 frontend" });
    await user.click(trigger);
    expect(screen.getByRole("dialog", { name: "取消关联 frontend" })).toBeTruthy();
    expect(screen.getByText(/仓库文件、分支、提交及已有 Thread 的冻结上下文都保留/)).toBeTruthy();
    expect(projects.setProjectRepositoryAssociation).not.toHaveBeenCalled();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "取消关联 frontend" })).toBeNull());
    expect(screen.getByRole("dialog", { name: "持续改进 设置" })).toBeTruthy();
    expect(document.activeElement).toBe(trigger);
    expect(onClose).not.toHaveBeenCalled();
    expect(onUpdated).not.toHaveBeenCalled();
    expect(projects.setProjectRepositoryAssociation).not.toHaveBeenCalled();
  });

  it.each(["project", "repository"] as const)("%s 可以取消所有关联，再恢复现有仓库而不克隆", async kind => {
    const { user, onUpdated } = setup({ ...project, kind });
    for (const [index, name] of ["frontend", "backend"].entries()) {
      await user.click(await screen.findByRole("button", { name: `取消关联 ${name}` }));
      await user.click(within(screen.getByRole("dialog", { name: `取消关联 ${name}` })).getByRole("button", { name: "取消关联" }));
      await screen.findByRole("button", { name: `恢复关联 ${name}` });
      expect(vi.mocked(projects.setProjectRepositoryAssociation).mock.calls[index][0]).toEqual(expect.objectContaining({ workspaceId: "workspace-1", projectId: "project-1", repositoryPath: name, associated: false, expectedRevision: 2 + index }));
    }
    expect(screen.getByText("当前未关联仓库，仍可直接开始会话。")).toBeTruthy();
    expect(within(screen.getByRole("region", { name: "未关联仓库" })).getAllByRole("button", { name: /恢复关联/ })).toHaveLength(2);
    expect(onUpdated).toHaveBeenLastCalledWith(expect.objectContaining({ detachedRepositories: ["frontend", "backend"], revision: 4 }));
    expect(document.activeElement).toBe(screen.getByRole("heading", { name: "已关联仓库" }));
    await user.click(screen.getByRole("button", { name: "恢复关联 frontend" }));
    const confirmation = screen.getByRole("dialog", { name: "恢复关联 frontend" });
    expect(within(confirmation).getByText(/不重复克隆/)).toBeTruthy();
    expect(projects.setProjectRepositoryAssociation).toHaveBeenCalledTimes(2);
    await user.click(within(confirmation).getByRole("button", { name: "恢复关联" }));
    await screen.findByRole("button", { name: "取消关联 frontend" });
    expect(vi.mocked(projects.setProjectRepositoryAssociation).mock.calls[2][0]).toEqual(expect.objectContaining({ repositoryPath: "frontend", associated: true, expectedRevision: 4 }));
    expect(repositories.startProjectRepositoryClone).not.toHaveBeenCalled();
    expect(serverRepositories).toEqual(checkout);
  });

  it("提交失败保留原关联，重试复用身份，取消后不会报告成功", async () => {
    const { user, onUpdated } = setup();
    vi.mocked(projects.setProjectRepositoryAssociation).mockRejectedValue(new Error("response lost"));
    await user.click(await screen.findByRole("button", { name: "取消关联 frontend" }));
    const confirmation = screen.getByRole("dialog", { name: "取消关联 frontend" });
    await user.click(within(confirmation).getByRole("button", { name: "取消关联" }));
    await screen.findByRole("alert");
    const first = vi.mocked(projects.setProjectRepositoryAssociation).mock.calls[0][0];
    await user.click(within(confirmation).getByRole("button", { name: "取消关联" }));
    await waitFor(() => expect(projects.setProjectRepositoryAssociation).toHaveBeenCalledTimes(2));
    expect(vi.mocked(projects.setProjectRepositoryAssociation).mock.calls[1][0]).toEqual(first);
    expect(onUpdated).not.toHaveBeenCalled();
    await user.click(within(confirmation).getByRole("button", { name: "取消" }));
    await screen.findByRole("button", { name: "取消关联 frontend" });
    expect(within(screen.getByRole("region", { name: "已关联仓库" })).getAllByRole("button", { name: /取消关联/ })).toHaveLength(2);
    expect(screen.queryByRole("region", { name: "未关联仓库" })).toBeNull();
  });

  it("提交中锁住内外弹窗和重复点击，服务确认前不移动仓库", async () => {
    const { user, onClose, onUpdated } = setup();
    let release!: (value: ChatProject) => void;
    vi.mocked(projects.setProjectRepositoryAssociation).mockImplementation(() => new Promise(resolve => { release = resolve; }));
    await user.click(await screen.findByRole("button", { name: "取消关联 frontend" }));
    const confirm = within(screen.getByRole("dialog", { name: "取消关联 frontend" }));
    await user.dblClick(confirm.getByRole("button", { name: "取消关联" }));
    await waitFor(() => expect(projects.setProjectRepositoryAssociation).toHaveBeenCalledTimes(1));
    expect(confirm.getByRole("button", { name: "取消关联" }).hasAttribute("disabled")).toBe(true);
    expect(confirm.getByRole("button", { name: "取消" }).hasAttribute("disabled")).toBe(true);
    await user.keyboard("{Escape}");
    expect(screen.getByRole("dialog", { name: "取消关联 frontend" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "恢复关联 frontend", hidden: true })).toBeNull();
    expect(onClose).not.toHaveBeenCalled();
    expect(onUpdated).not.toHaveBeenCalled();
    serverProject = { ...project, revision: 3, detachedRepositories: ["frontend"] };
    await act(async () => release(serverProject));
    expect(await screen.findByRole("button", { name: "恢复关联 frontend" })).toBeTruthy();
  });

  it("归档资源保留未关联记录，不提供取消或恢复写入口", async () => {
    setup({ ...project, archived: true, detachedRepositories: ["frontend"] });
    expect(await screen.findByRole("region", { name: "未关联仓库" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /取消关联|恢复关联/ })).toBeNull();
    expect(projects.setProjectRepositoryAssociation).not.toHaveBeenCalled();
  });

  it("打开确认后列表或版本刷新，提交仍固定原仓库和原版本", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const onUpdated = vi.fn(), onBusyChange = vi.fn();
    const content = (value: ChatProject, list = checkout) => <QueryClientProvider client={client}><ProjectRepositoryList workspaceId="workspace-1" projectId="project-1" environmentKey="cloud" repositories={list} detachedRepositories={[]} project={value} onUpdated={onUpdated} onBusyChange={onBusyChange} disabled={false} renderStatus={() => null} /></QueryClientProvider>;
    const view = render(content(project));
    const user = userEvent.setup();
    vi.mocked(projects.setProjectRepositoryAssociation).mockRejectedValue(new Error("revision conflict"));
    await user.click(screen.getByRole("button", { name: "取消关联 frontend" }));
    view.rerender(content({ ...project, revision: 90, name: "刷新后的名称" }, [checkout[1]]));
    const confirmation = screen.getByRole("dialog", { name: "取消关联 frontend" });
    expect(within(confirmation).getByText("持续改进 / frontend")).toBeTruthy();
    await user.click(within(confirmation).getByRole("button", { name: "取消关联" }));
    await screen.findByRole("alert");
    expect(projects.setProjectRepositoryAssociation).toHaveBeenCalledWith(expect.objectContaining({ repositoryPath: "frontend", expectedRevision: 2 }));
    expect(onUpdated).not.toHaveBeenCalled();
    expect(onBusyChange).toHaveBeenLastCalledWith(false);
  });

  it("旧仓库查询晚到不覆盖已提交的关联结果", async () => {
    const { user, client } = setup();
    await screen.findByRole("button", { name: "取消关联 frontend" });
    let release!: (value: Awaited<ReturnType<typeof repositories.listProjectRepositories>>) => void;
    vi.mocked(repositories.listProjectRepositories).mockImplementationOnce(() => new Promise(resolve => { release = resolve; }));
    await act(async () => { void client.invalidateQueries({ queryKey: ["project-repositories", "workspace-1", "cloud", "project-1"] }); });
    await user.click(screen.getByRole("button", { name: "取消关联 frontend" }));
    await user.click(within(screen.getByRole("dialog", { name: "取消关联 frontend" })).getByRole("button", { name: "取消关联" }));
    await screen.findByRole("button", { name: "恢复关联 frontend" });
    await act(async () => release({ repositories: checkout, detachedRepositories: [], truncated: false }));
    expect(screen.getByRole("button", { name: "恢复关联 frontend" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "取消关联 frontend" })).toBeNull();
  });
});
