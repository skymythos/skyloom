// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as projectApi from "../api/chat-project-repositories";
import type { ChatProject } from "../api/chat-projects";
import * as gitApi from "../lib/http-api";
import { ProjectRepositories } from "./project-repositories";

vi.mock("../api/chat-project-repositories", () => ({ listProjectRepositories: vi.fn(), listProjectRepositoryClones: vi.fn(), startProjectRepositoryClone: vi.fn() }));
vi.mock("../lib/http-api", () => ({ listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listGitRepositories: vi.fn(), listWorkspaceConnectorDefinitions: vi.fn() }));

function renderRepositories(archived = false, project?: ChatProject) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const onBusyChange = vi.fn();
  render(<QueryClientProvider client={client}><ProjectRepositories workspaceId="workspace-1" projectId="project-1" environmentKey="machine:machine-1" project={project} archived={archived} onBusyChange={onBusyChange} /></QueryClientProvider>);
  return { user: userEvent.setup(), onBusyChange, client };
}

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(projectApi.startProjectRepositoryClone).mockResolvedValue({ id: "new-clone", path: "repositories/backend", state: "queued", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" });
  vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [], truncated: false });
  vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [] });
  vi.mocked(gitApi.listGitConnectors).mockResolvedValue([]);
  vi.mocked(gitApi.getUserGitCredentials).mockResolvedValue([]);
  vi.mocked(gitApi.listWorkspaceConnectorDefinitions).mockResolvedValue([]);
});
afterEach(cleanup);

describe("项目 Git 仓库", () => {
  it("项目设置保留已移除 Connector 的真实仓库关联并显示不可用", async () => {
    vi.mocked(gitApi.listWorkspaceConnectorDefinitions).mockResolvedValue([]);
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const project = { id: "project-1", userId: "owner", workspaceId: "workspace-1", name: "Project", rootPath: "/workspace/project", revision: 1, archived: false, createdAt: "now", updatedAt: "now", repositories: [{ connectorId: "removed", repositoryUrl: "https://git.company.test/team/app.git", fullName: "team/app", directory: "repo-app" }] };
    render(<QueryClientProvider client={client}><ProjectRepositories workspaceId="workspace-1" projectId={project.id} environmentKey="cloud" project={project} archived={false} onBusyChange={() => {}} /></QueryClientProvider>);
    const summary = await screen.findByRole("list", { name: "已关联仓库" });
    expect(within(summary).getByText("team/app")).toBeTruthy();
    expect(await within(summary).findByText("连接不可用")).toBeTruthy();
    expect(project.repositories).toHaveLength(1);
  });
  it("进行中的已落盘仓库随进度更新阶段，100% 仍保持目标分支和进行中状态", async () => {
    const job = { id: "clone-1", path: "repositories/backend", state: "running" as const, retryInput: { url: "https://github.com/team/backend.git", directory: "backend", branch: "develop" }, createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" };
    const repository = { name: "backend", path: "backend", branch: "master", head: "" };
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [job] });
    vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [repository], cloneProgress: [{ id: job.id, path: job.path, stage: "receiving", percent: 62 }], truncated: false });
    const { client } = renderRepositories();
    expect(await screen.findByText("接收对象 62%")).toBeTruthy();
    expect(screen.getByRole("progressbar", { name: "backend：接收对象进度" }).getAttribute("value")).toBe("62");
    expect(screen.getAllByText(job.path)).toHaveLength(1);
    expect(screen.getByText("目标分支：develop")).toBeTruthy();
    await act(async () => client.setQueryData(["project-repositories", "workspace-1", "machine:machine-1", "project-1"], { repositories: [repository], cloneProgress: [{ id: job.id, path: job.path, stage: "checkout", percent: 100 }], truncated: false }));
    expect(await screen.findByText("检出文件 100%")).toBeTruthy();
    expect(screen.getByRole("progressbar", { name: "backend：检出文件进度" }).getAttribute("value")).toBe("100");
    expect(screen.queryByText("接收对象 62%")).toBeNull();
    expect(screen.queryByText("克隆完成")).toBeNull();
    expect(screen.queryByText("master", { exact: true })).toBeNull();
  });

  it("无百分比显示阶段，0% 是有效阶段百分比；旧运行时缺少进度仍显示原状态", async () => {
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [
      { id: "connecting", path: "repositories/connecting", state: "queued", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" },
      { id: "counting", path: "repositories/counting", state: "running", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" },
      { id: "legacy", path: "repositories/legacy", state: "running", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" },
    ] });
    vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [], cloneProgress: [
      { id: "connecting", path: "repositories/connecting", stage: "connecting" },
      { id: "counting", path: "repositories/counting", stage: "counting", percent: 0 },
    ], truncated: false });
    renderRepositories();
    expect(await screen.findByText("连接中")).toBeTruthy();
    expect(screen.getByText("统计对象 0%")).toBeTruthy();
    expect(screen.getAllByText("克隆中")).toHaveLength(2);
    expect(screen.getByRole("progressbar", { name: "connecting：连接中进度" }).hasAttribute("value")).toBe(false);
    expect(screen.getByRole("progressbar", { name: "counting：统计对象进度" }).getAttribute("value")).toBe("0");
    expect(screen.getByRole("progressbar", { name: "legacy：克隆中进度" }).hasAttribute("value")).toBe(false);
  });

  it("重试后旧任务和同 ID 异路径进度不能污染新任务，失败和成功不显示残留进度", async () => {
    const old = { id: "old", path: "repositories/backend", state: "failed" as const, createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:01:00Z" };
    const current = { id: "retry", path: old.path, state: "running" as const, createdAt: "2026-09-26T01:00:00Z", updatedAt: "2026-09-26T01:00:00Z" };
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [old, current] });
    vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [], cloneProgress: [
      { id: old.id, path: old.path, stage: "receiving", percent: 90 },
      { id: current.id, path: "repositories/other", stage: "checkout", percent: 85 },
    ], truncated: false });
    const { client } = renderRepositories();
    expect(await screen.findByText("克隆中")).toBeTruthy();
    expect(screen.getAllByText(old.path)).toHaveLength(1);
    expect(screen.queryByText(/接收对象|检出文件/)).toBeNull();
    await act(async () => client.setQueryData(["project-repositories", "workspace-1", "machine:machine-1", "project-1"], { repositories: [], cloneProgress: [{ id: current.id, path: current.path, stage: "checkout", percent: 85 }], truncated: false }));
    expect(await screen.findByText("检出文件 85%")).toBeTruthy();
    expect(screen.getByRole("progressbar", { name: "backend：检出文件进度" }).getAttribute("value")).toBe("85");
    await act(async () => client.setQueryData(["project-repository-clones", "workspace-1", "machine:machine-1", "project-1"], { jobs: [old, { ...current, state: "failed" }] }));
    expect(await screen.findByText("克隆失败")).toBeTruthy();
    expect(screen.queryByText("检出文件 85%")).toBeNull();
    expect(screen.getByRole("button", { name: "编辑并重试 repositories/backend" })).toBeTruthy();
    await act(async () => client.setQueryData(["project-repository-clones", "workspace-1", "machine:machine-1", "project-1"], { jobs: [old, { ...current, state: "succeeded" }] }));
    expect(await screen.findByText("克隆完成")).toBeTruthy();
    expect(screen.queryByText("检出文件 85%")).toBeNull();
    expect(screen.queryByRole("button", { name: "编辑并重试 repositories/backend" })).toBeNull();
    await act(async () => client.setQueryData(["project-repositories", "workspace-1", "machine:machine-1", "project-1"], { repositories: [{ name: "backend", path: "backend", branch: "develop", head: "abc" }], truncated: false }));
    expect(await screen.findByText("develop", { exact: true })).toBeTruthy();
    expect(screen.getAllByText(old.path)).toHaveLength(1);
    expect(screen.queryByText("克隆完成")).toBeNull();
  });

  it.each(["queued", "running"] as const)("%s 阶段显示请求目标分支，不把初始化 HEAD 当作已克隆分支", async (state) => {
    vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [{ name: "specification", path: "specification", branch: "master", head: "" }], truncated: false });
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [{ id: "clone", path: "repositories/specification", state, retryInput: { url: "https://github.com/team/specification.git", directory: "specification", branch: "develop" }, createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" }] });
    renderRepositories();
    expect(await screen.findByText("目标分支：develop")).toBeTruthy();
    expect(screen.queryByText("master", { exact: true })).toBeNull();
    expect(screen.getAllByText("repositories/specification")).toHaveLength(1);
  });

  it("克隆完成并读取到提交后显示实际分支；初始化目录不能提前显示默认 HEAD", async () => {
    vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [{ name: "specification", path: "specification", branch: "master", head: "" }], truncated: false });
    const { client } = renderRepositories();
    await screen.findByText("尚无提交");
    expect(screen.queryByText("master", { exact: true })).toBeNull();
    await act(async () => client.setQueryData(["project-repositories", "workspace-1", "machine:machine-1", "project-1"], { repositories: [{ name: "specification", path: "specification", branch: "develop", head: "abc" }], truncated: false }));
    expect(await screen.findByText("develop", { exact: true })).toBeTruthy();
    expect(screen.queryByText(/目标分支/)).toBeNull();
  });

  it("目标未指定、历史请求未知和目录尚未出现时也不猜测实际分支", async () => {
    vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [{ name: "legacy", path: "legacy", branch: "master", head: "" }], truncated: false });
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [
      { id: "legacy", path: "repositories/legacy", state: "running", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" },
      { id: "default", path: "repositories/default", state: "queued", retryInput: { url: "https://github.com/team/default.git", directory: "default" }, createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" },
    ] });
    renderRepositories();
    expect(await screen.findByText("目标分支：仓库默认分支")).toBeTruthy();
    expect(screen.getByText("目标分支待确认")).toBeTruthy();
    expect(screen.queryByText("master", { exact: true })).toBeNull();
  });

  it("已落盘仓库只显示一行，旧失败和完成任务不再残留，进行中状态合入仓库行", async () => {
    vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [
      { name: "backend", path: "backend", branch: "main", head: "abc" },
      { name: "specification", path: "specification", branch: "master", head: "def" },
    ], truncated: false });
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [
      { id: "old", path: "repositories/backend", state: "failed", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" },
      { id: "done", path: "repositories/backend", state: "succeeded", createdAt: "2026-09-26T01:00:00Z", updatedAt: "2026-09-26T01:01:00Z" },
      { id: "old-spec", path: "repositories/specification", state: "failed", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" },
      { id: "running", path: "repositories/specification", state: "running", createdAt: "2026-09-26T01:00:00Z", updatedAt: "2026-09-26T01:00:00Z" },
    ] });
    renderRepositories();
    await screen.findByText("backend");
    expect(screen.getAllByText("repositories/backend")).toHaveLength(1);
    expect(screen.getAllByText("repositories/specification")).toHaveLength(1);
    expect(screen.getByText("克隆中")).toBeTruthy();
    expect(screen.queryByText("克隆完成")).toBeNull();
    expect(screen.queryByText("克隆失败")).toBeNull();
    expect(screen.queryByRole("button", { name: /编辑并重试/ })).toBeNull();
  });

  it("仓库列表尚未更新时只显示最新尝试，落盘后收起完成状态", async () => {
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [
      { id: "old", path: "repositories/backend", state: "failed", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T02:00:00Z" },
      { id: "done", path: "repositories/backend", state: "succeeded", createdAt: "2026-09-26T01:00:00Z", updatedAt: "2026-09-26T01:01:00Z" },
    ] });
    const { client } = renderRepositories();
    await screen.findByText("克隆完成");
    expect(screen.getAllByText("repositories/backend")).toHaveLength(1);
    expect(screen.queryByText("克隆失败")).toBeNull();
    await act(async () => client.setQueryData(["project-repositories", "workspace-1", "machine:machine-1", "project-1"], { repositories: [{ name: "backend", path: "backend", branch: "main", head: "abc" }], truncated: false }));
    await screen.findByText("backend");
    expect(screen.getAllByText("repositories/backend")).toHaveLength(1);
    expect(screen.queryByText("克隆完成")).toBeNull();
    expect(screen.queryByRole("list", { name: "项目仓库克隆状态" })).toBeNull();
  });

  it("最新尝试失败时保留可编辑错误，不被旧成功记录掩盖", async () => {
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [
      { id: "old", path: "repositories/backend", state: "succeeded", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" },
      { id: "new", path: "repositories/backend", state: "failed", createdAt: "2026-09-26T01:00:00Z", updatedAt: "2026-09-26T01:01:00Z" },
    ] });
    renderRepositories();
    await screen.findByRole("button", { name: "编辑并重试 repositories/backend" });
    expect(screen.getAllByText("repositories/backend")).toHaveLength(1);
    expect(screen.queryByText("克隆完成")).toBeNull();
  });

  it("失败和中断的克隆提供编辑重试入口", async () => {
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [
      { id: "failed-1", path: "repositories/backend", state: "failed", errorCode: "chat.repository_clone_invalid", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" },
      { id: "interrupted-1", path: "repositories/frontend", state: "interrupted", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" },
    ] });
    renderRepositories();
    expect(await screen.findByRole("button", { name: "编辑并重试 repositories/backend" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "编辑并重试 repositories/frontend" })).toBeTruthy();
  });

  it("回填失败请求并编辑地址、分支、目录和连接后创建新任务", async () => {
    const job = { id: "old-clone", path: "repositories/backend", state: "failed" as const, retryInput: { url: "https://github.com/team/backend.git", branch: "missing", directory: "backend", connectorId: "github" }, createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" };
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [job] });
    vi.mocked(gitApi.listGitConnectors).mockResolvedValue([{ id: "github", name: "GitHub", enabled: true, provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", revision: 1 }]);
    vi.mocked(gitApi.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 1 }]);
    const { user } = renderRepositories();
    await user.click(await screen.findByRole("button", { name: "编辑并重试 repositories/backend" }));
    const form = within(screen.getByRole("form", { name: "重试 repositories/backend" }));
    expect(form.getByRole("textbox", { name: "仓库地址" })).toHaveProperty("value", job.retryInput.url);
    expect(form.getByRole("textbox", { name: "分支（可选）" })).toHaveProperty("value", "missing");
    expect(form.getByRole("textbox", { name: "目录名" })).toHaveProperty("value", "backend");
    await user.clear(form.getByRole("textbox", { name: "仓库地址" }));
    await user.type(form.getByRole("textbox", { name: "仓库地址" }), "https://github.com/team/backend-fixed.git");
    await user.clear(form.getByRole("textbox", { name: "分支（可选）" }));
    await user.type(form.getByRole("textbox", { name: "分支（可选）" }), "main");
    await user.clear(form.getByRole("textbox", { name: "目录名" }));
    await user.type(form.getByRole("textbox", { name: "目录名" }), "backend-fixed");
    await user.click(form.getByRole("combobox", { name: "重试 Git 连接" }));
    await user.click(screen.getByRole("option", { name: "自动匹配授权 / 云电脑 SSH" }));
    await user.click(form.getByRole("button", { name: "重新 clone" }));
    await waitFor(() => expect(projectApi.startProjectRepositoryClone).toHaveBeenCalledTimes(1));
    expect(projectApi.startProjectRepositoryClone).toHaveBeenCalledWith({ workspaceId: "workspace-1", projectId: "project-1", url: "https://github.com/team/backend-fixed.git", branch: "main", directory: "backend-fixed", requestId: expect.any(String) }, "machine:machine-1");
    expect(vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[0][0].requestId).not.toBe(job.id);
    expect(await screen.findByText("重试已提交，请查看最新克隆任务。")).toBeTruthy();
  });

  it("历史记录手动补全参数，未知结果保留请求身份，改动参数后使用新身份", async () => {
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [{ id: "old-clone", path: "repositories/backend", state: "failed", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" }] });
    vi.mocked(projectApi.startProjectRepositoryClone).mockRejectedValue(new Error("response lost"));
    const { user } = renderRepositories();
    const trigger = await screen.findByRole("button", { name: "编辑并重试 repositories/backend" });
    await user.click(trigger);
    const form = () => within(screen.getByRole("form", { name: "重试 repositories/backend" }));
    expect(form().getByRole("button", { name: "重新 clone" }).hasAttribute("disabled")).toBe(true);
    await user.type(form().getByRole("textbox", { name: "仓库地址" }), "https://github.com/team/backend.git");
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await screen.findByText(/提交结果未确认/);
    const original = vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[0][0].requestId;
    await user.click(trigger);
    await user.click(trigger);
    expect(form().getByRole("textbox", { name: "仓库地址" })).toHaveProperty("value", "https://github.com/team/backend.git");
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await waitFor(() => expect(projectApi.startProjectRepositoryClone).toHaveBeenCalledTimes(2));
    expect(vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[1][0].requestId).toBe(original);
    await user.type(form().getByRole("textbox", { name: "分支（可选）" }), "main");
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await waitFor(() => expect(projectApi.startProjectRepositoryClone).toHaveBeenCalledTimes(3));
    expect(vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[2][0].requestId).not.toBe(original);
  });

  it("重试期间锁定批量添加和编辑，目录冲突必须先修改", async () => {
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [{ id: "old-clone", path: "repositories/backend", state: "failed", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" }] });
    vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [{ name: "frontend", path: "frontend", branch: "main", head: "abc" }], truncated: false });
    let release!: (job: Awaited<ReturnType<typeof projectApi.startProjectRepositoryClone>>) => void;
    vi.mocked(projectApi.startProjectRepositoryClone).mockImplementation(() => new Promise((resolve) => { release = resolve; }));
    const { user, onBusyChange } = renderRepositories();
    await user.click(await screen.findByRole("button", { name: "添加仓库" }));
    await user.click(await screen.findByRole("button", { name: "编辑并重试 repositories/backend" }));
    const form = within(screen.getByRole("form", { name: "重试 repositories/backend" }));
    await user.type(form.getByRole("textbox", { name: "仓库地址" }), "https://github.com/team/backend.git");
    await user.clear(form.getByRole("textbox", { name: "目录名" }));
    await user.type(form.getByRole("textbox", { name: "目录名" }), "frontend");
    expect(form.getByRole("button", { name: "重新 clone" }).hasAttribute("disabled")).toBe(true);
    await user.clear(form.getByRole("textbox", { name: "目录名" }));
    await user.type(form.getByRole("textbox", { name: "目录名" }), "backend-retry");
    await user.click(form.getByRole("button", { name: "重新 clone" }));
    expect(onBusyChange).toHaveBeenLastCalledWith(true);
    expect(screen.getByRole("tab", { name: "输入 URL" }).hasAttribute("disabled")).toBe(true);
    expect(form.getByRole("textbox", { name: "仓库地址" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "收起编辑 repositories/backend" }).hasAttribute("disabled")).toBe(true);
    await act(async () => release({ id: "retry-1", path: "repositories/backend-retry", state: "queued", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" }));
    expect(onBusyChange).toHaveBeenLastCalledWith(false);
  });

  it("归档项目禁止添加，但仍显示已有仓库和克隆状态", async () => {
    vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [{ name: "frontend", path: "frontend", branch: "main", head: "abc123" }], truncated: false });
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [{ id: "clone-1", path: "repositories/backend", state: "failed", createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" }] });
    renderRepositories(true);
    expect(await screen.findByText("repositories/frontend")).toBeTruthy();
    expect(screen.getByText("repositories/backend")).toBeTruthy();
    expect(screen.getByText("克隆失败")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /编辑并重试/ })).toBeNull();
    expect(screen.queryByRole("region", { name: "批量添加 Git 仓库" })).toBeNull();
  });

  it("仓库查询失败显示重试入口，不显示成功空态；恢复后才显示空态", async () => {
    vi.mocked(projectApi.listProjectRepositories).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ repositories: [], truncated: false });
    const { user } = renderRepositories();
    expect(await screen.findByText("仓库读取失败。")).toBeTruthy();
    expect(screen.queryByText("尚未添加 Git 仓库。")).toBeNull();
    await user.click(screen.getByRole("button", { name: "重试读取仓库" }));
    expect(await screen.findByText("尚未添加 Git 仓库。")).toBeTruthy();
    await waitFor(() => expect(projectApi.listProjectRepositories).toHaveBeenCalledTimes(2));
  });

  it("克隆状态查询失败独立提示，已有仓库仍正常显示", async () => {
    vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [{ name: "frontend", path: "frontend", branch: "main", head: "abc123" }], truncated: false });
    vi.mocked(projectApi.listProjectRepositoryClones).mockRejectedValue(new Error("offline"));
    renderRepositories();
    expect(await screen.findByText("repositories/frontend")).toBeTruthy();
    expect(await screen.findByText(/克隆状态读取失败/)).toBeTruthy();
    expect(screen.queryByText("仓库读取失败。")).toBeNull();
    expect(screen.getByRole("button", { name: "重试读取状态" })).toBeTruthy();
  });

  it("目录为空但已有克隆任务时不显示未添加空态，阶段 0% 不冒充已完成", async () => {
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [{ id: "active", path: "repositories/backend", state: "running", createdAt: "2026-11-15T00:00:00Z", updatedAt: "2026-11-15T00:00:00Z" }] });
    vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [], truncated: false, cloneProgress: [{ id: "active", path: "repositories/backend", stage: "receiving", percent: 0 }] });
    renderRepositories();
    expect(await screen.findByText("接收对象 0%")).toBeTruthy();
    expect(screen.queryByText("尚未添加 Git 仓库。")).toBeNull();
    expect(screen.queryByText("可用", { exact: true })).toBeNull();
    expect(screen.getByRole("progressbar").getAttribute("value")).toBe("0");
    expect(screen.getByText(/关闭弹窗后，克隆仍会继续/)).toBeTruthy();
  });

  it("克隆查询尚未返回或失败时不提前显示成功空态", async () => {
    let reject!: (error: Error) => void;
    vi.mocked(projectApi.listProjectRepositoryClones).mockImplementation(() => new Promise((_resolve, fail) => { reject = fail; }));
    renderRepositories();
    await screen.findByRole("status");
    expect(screen.queryByText("尚未添加 Git 仓库。")).toBeNull();
    await act(async () => reject(new Error("offline")));
    await screen.findByText(/克隆状态读取失败/);
    expect(screen.queryByText("尚未添加 Git 仓库。")).toBeNull();
  });

  it("配置、目录和任务按完整隔离目录合并，同名仓库与旧绑定不被吞并", async () => {
    const project: ChatProject = { id: "project-1", userId: "owner", workspaceId: "workspace-1", name: "Project", rootPath: "/workspace/project", revision: 1, archived: false, createdAt: "now", updatedAt: "now", repositories: [
      { connectorId: "removed", repositoryUrl: "https://github.com/team-a/app.git", fullName: "team-a/app", directory: "repo-1111111111111111/app" },
      { connectorId: "removed", repositoryUrl: "https://github.com/team-b/app.git", fullName: "team-b/app", directory: "repo-2222222222222222/app" },
      { connectorId: "removed", repositoryUrl: "https://github.com/team-a/app.git", fullName: "legacy/app" },
    ] };
    vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [{ name: "app", path: "repo-1111111111111111/app", branch: "main", head: "abc" }], truncated: false });
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [{ id: "active", path: "repositories/repo-2222222222222222/app", state: "running", createdAt: "2026-11-15T00:00:00Z", updatedAt: "2026-11-15T00:00:00Z" }] });
    renderRepositories(false, project);
    await screen.findByText("legacy/app");
    await screen.findByText("可用", { exact: true });
    expect(document.querySelectorAll('[data-slot="project-repository-row"]')).toHaveLength(3);
    expect(screen.getAllByText("repositories/repo-1111111111111111/app")).toHaveLength(1);
    expect(screen.getAllByText("repositories/repo-2222222222222222/app")).toHaveLength(1);
    expect(screen.getAllByText("连接不可用")).toHaveLength(3);
    expect(screen.queryByRole("button", { name: /取消关联|恢复关联/ })).toBeNull();
    expect(screen.queryByText("尚未添加 Git 仓库。")).toBeNull();
  });

  it("有实际目录的最新失败仍显示错误和恢复入口，不被旧提交掩盖", async () => {
    vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [{ name: "backend", path: "backend", branch: "main", head: "old-commit" }], truncated: false });
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [
      { id: "old", path: "repositories/backend", state: "succeeded", createdAt: "2026-11-14T00:00:00Z", updatedAt: "2026-11-14T00:00:00Z" },
      { id: "new", path: "repositories/backend", state: "failed", createdAt: "2026-11-15T00:00:00Z", updatedAt: "2026-11-15T00:00:00Z" },
    ] });
    renderRepositories();
    expect(await screen.findByRole("button", { name: "编辑并重试 repositories/backend" })).toBeTruthy();
    expect(screen.getByText("克隆失败", { exact: true })).toBeTruthy();
    expect(screen.queryByText("可用", { exact: true })).toBeNull();
    expect(screen.getAllByText("repositories/backend")).toHaveLength(1);
  });

  it.each(["loading", "failed", "truncated"] as const)("%s 查询下未读到的绑定只表达已配置，不推断准备结果", async state => {
    let release: (() => void) | undefined;
    if (state === "loading") vi.mocked(projectApi.listProjectRepositories).mockImplementation(() => new Promise(resolve => { release = () => resolve({ repositories: [], truncated: false }); }));
    if (state === "failed") vi.mocked(projectApi.listProjectRepositories).mockRejectedValue(new Error("offline"));
    if (state === "truncated") vi.mocked(projectApi.listProjectRepositories).mockResolvedValue({ repositories: [], truncated: true });
    const project: ChatProject = { id: "project-1", userId: "owner", workspaceId: "workspace-1", name: "Project", rootPath: "/workspace/project", revision: 1, archived: false, createdAt: "now", updatedAt: "now", repositories: [{ connectorId: "github", repositoryUrl: "https://github.com/team/app.git", fullName: "team/app", directory: "repo-1111111111111111/app" }] };
    renderRepositories(false, project);
    expect(await screen.findByText("已配置")).toBeTruthy();
    expect(screen.queryByText("尚未就绪")).toBeNull();
    expect(screen.queryByText("可用", { exact: true })).toBeNull();
    expect(screen.queryByText("尚未添加 Git 仓库。")).toBeNull();
    if (state === "failed") await screen.findByText("仓库读取失败。");
    if (state === "truncated") await screen.findByText(/仅显示部分结果/);
    if (release) await act(async () => release!());
  });

  it("未知重试回执后目录出现，单行归并保留编辑字段和请求身份并可取回原回执", async () => {
    const old = { id: "old", path: "repositories/backend", state: "failed" as const, retryInput: { url: "https://github.com/team/backend.git", directory: "backend", branch: "missing" }, createdAt: "2026-11-14T00:00:00Z", updatedAt: "2026-11-14T00:00:00Z" };
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [old] });
    vi.mocked(projectApi.startProjectRepositoryClone).mockRejectedValueOnce(new Error("response lost"));
    const { user, client } = renderRepositories();
    await user.click(await screen.findByRole("button", { name: "编辑并重试 repositories/backend" }));
    const form = screen.getByRole("form", { name: "重试 repositories/backend" });
    const branch = within(form).getByRole("textbox", { name: "分支（可选）" });
    await user.clear(branch);
    await user.type(branch, "develop");
    await user.click(within(form).getByRole("button", { name: "重新 clone" }));
    await screen.findByText(/提交结果未确认/);
    const request = vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[0][0];
    await act(async () => client.setQueryData(["project-repositories", "workspace-1", "machine:machine-1", "project-1"], { repositories: [{ name: "backend", path: "backend", branch: "master", head: "" }], truncated: false }));
    expect(screen.getByRole("form", { name: "重试 repositories/backend" })).toBe(form);
    expect(within(form).getByRole("textbox", { name: "分支（可选）" })).toBe(branch);
    expect(branch).toHaveProperty("value", "develop");
    expect(within(form).getByRole("button", { name: "重新 clone" }).hasAttribute("disabled")).toBe(false);
    expect(document.querySelectorAll('[data-slot="project-repository-row"]')).toHaveLength(1);
    const accepted = { id: request.requestId, path: old.path, state: "queued" as const, retryInput: { ...old.retryInput, branch: "develop" }, createdAt: "2026-11-15T00:00:00Z", updatedAt: "2026-11-15T00:00:00Z" };
    vi.mocked(projectApi.startProjectRepositoryClone).mockResolvedValueOnce(accepted);
    vi.mocked(projectApi.listProjectRepositoryClones).mockResolvedValue({ jobs: [old, accepted] });
    await user.click(within(form).getByRole("button", { name: "重新 clone" }));
    await waitFor(() => expect(projectApi.startProjectRepositoryClone).toHaveBeenCalledTimes(2));
    expect(vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[1][0]).toEqual(request);
    await waitFor(() => expect(screen.queryByRole("form", { name: "重试 repositories/backend" })).toBeNull());
    expect(document.querySelectorAll('[data-slot="project-repository-row"]')).toHaveLength(1);
    expect(screen.getByText("目标分支：develop")).toBeTruthy();
    expect(screen.queryByText("master", { exact: true })).toBeNull();
  });
});
