// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { StrictMode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as projectApi from "../api/chat-project-repositories";
import * as gitApi from "../lib/http-api";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { ProjectRepositoryAddPanel } from "./project-repository-add-panel";

vi.mock("../api/chat-project-repositories", () => ({ startProjectRepositoryClone: vi.fn() }));
vi.mock("../lib/http-api", () => ({ listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listGitRepositories: vi.fn() }));

const frontend = "https://github.com/team/frontend.git";
const backend = "https://github.com/team/backend.git";
const anotherBackend = "https://git.example.com/other/backend.git";
const cloneJob = { id: "clone-1", path: "repositories/frontend", state: "queued" as const, createdAt: "2026-09-26T00:00:00Z", updatedAt: "2026-09-26T00:00:00Z" };
const jobsKey = ["project-repository-clones", "workspace-1", "machine:machine-1", "project-1"];

type Target = { scope?: ClientDraftScope; userId?: string; environmentKey?: string; projectId?: string };
function renderPanel(existingDirectories: string[] = [], containers: { triggerContainer?: HTMLElement; actionContainer?: HTMLElement } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const scope = new ClientDraftScope("owner-1", "workspace-1");
  const onBusyChange = vi.fn();
  const tree = (target: Target = {}) => <QueryClientProvider client={client}><ClientDraftScopeContext value={target.scope ?? scope}><ProjectRepositoryAddPanel workspaceId="workspace-1" userId={target.userId ?? "owner-1"} projectId={target.projectId ?? "project-1"} environmentKey={target.environmentKey ?? "machine:machine-1"} existingDirectories={existingDirectories} onBusyChange={onBusyChange} {...containers} /></ClientDraftScopeContext></QueryClientProvider>;
  const view = render(tree());
  return { user: userEvent.setup(), onBusyChange, client, scope, view, tree };
}
async function openAdd(user: ReturnType<typeof userEvent.setup>) {
  const trigger = screen.queryByRole("button", { name: "添加仓库" });
  if (trigger) await user.click(trigger);
}
async function addURLs(user: ReturnType<typeof userEvent.setup>, value: string) {
  await openAdd(user);
  await user.click(screen.getByRole("tab", { name: "输入 URL" }));
  await user.type(screen.getByRole("textbox", { name: /Git 仓库地址/ }), value);
}
async function chooseConnection(user: ReturnType<typeof userEvent.setup>, name = "GitHub") {
  await openAdd(user);
  await user.click(await screen.findByRole("combobox", { name: "Git 连接" }));
  await user.click(screen.getByRole("option", { name }));
  const chooser = await screen.findByRole("button", { name: "代码仓库" });
  await waitFor(() => expect(chooser.hasAttribute("disabled")).toBe(false));
  return chooser;
}
async function openAdvanced(user: ReturnType<typeof userEvent.setup>, url: string) {
  await user.click(screen.getByRole("button", { name: `${url} 的高级选项` }));
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(gitApi.listGitConnectors).mockResolvedValue([{ id: "github", name: "GitHub", enabled: true, provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", revision: 1 }]);
  vi.mocked(gitApi.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 1 }]);
  vi.mocked(gitApi.listGitRepositories).mockResolvedValue([
    { connectorId: "github", fullName: "team/frontend", cloneUrl: frontend, webUrl: "https://github.com/team/frontend", provider: "github", defaultBranch: "main", private: true },
    { connectorId: "github", fullName: "team/backend", cloneUrl: backend, webUrl: "https://github.com/team/backend", provider: "github", defaultBranch: "main", private: true },
  ]);
  vi.mocked(projectApi.startProjectRepositoryClone).mockResolvedValue(cloneJob);
});
afterEach(cleanup);

describe("项目仓库批量添加", () => {
  it("默认折叠，打开后才加载个人授权和仓库，并在父标题和 footer 保留唯一入口", async () => {
    const header = document.createElement("header");
    const footer = document.createElement("footer");
    document.body.append(header, footer);
    try {
      const { user } = renderPanel([], { triggerContainer: header, actionContainer: footer });
      expect(screen.queryByRole("tab", { name: "输入 URL" })).toBeNull();
      expect(within(header).getByRole("button", { name: "添加仓库" })).toBeTruthy();
      expect(gitApi.listGitConnectors).not.toHaveBeenCalled();
      await addURLs(user, frontend);
      expect(screen.getAllByRole("button", { name: "添加并克隆 1 个仓库" })).toHaveLength(1);
      expect(within(footer).getByRole("button", { name: "添加并克隆 1 个仓库" })).toBeTruthy();
      await user.click(screen.getByRole("button", { name: "收起添加" }));
      expect(screen.queryByRole("button", { name: "添加并克隆 1 个仓库" })).toBeNull();
      await openAdd(user);
      expect(screen.getByRole("button", { name: "添加并克隆 1 个仓库" })).toBeTruthy();
      expect(projectApi.startProjectRepositoryClone).not.toHaveBeenCalled();
    } finally { header.remove(); footer.remove(); }
  });

  it("多行 URL 自动形成去重草稿，受理的真实 job 立即进入列表缓存并清掉原始行", async () => {
    const secondJob = { ...cloneJob, id: "clone-2", path: "repositories/backend" };
    vi.mocked(projectApi.startProjectRepositoryClone).mockResolvedValueOnce(cloneJob).mockResolvedValueOnce(secondJob);
    const { user, client } = renderPanel();
    await addURLs(user, `${frontend}\n ${backend} \n${frontend}`);
    const list = screen.getByRole("region", { name: "待添加仓库" });
    expect(within(list).getAllByRole("button", { name: /^移除 / })).toHaveLength(2);
    expect(screen.queryByRole("textbox", { name: `${frontend} 分支` })).toBeNull();
    expect(screen.queryByRole("checkbox", { name: "重写仓库目录名 1" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "添加并克隆 2 个仓库" }));
    await screen.findByRole("button", { name: "添加仓库" });
    expect(projectApi.startProjectRepositoryClone).toHaveBeenNthCalledWith(1, expect.objectContaining({ workspaceId: "workspace-1", projectId: "project-1", url: frontend, directory: "frontend", requestId: expect.any(String) }), "machine:machine-1");
    expect(projectApi.startProjectRepositoryClone).toHaveBeenNthCalledWith(2, expect.objectContaining({ url: backend, directory: "backend" }), "machine:machine-1");
    expect(client.getQueryData(jobsKey)).toEqual({ jobs: [cloneJob, secondJob] });
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "添加仓库" }));
    expect(screen.queryByRole("region", { name: "待添加仓库" })).toBeNull();
    expect(screen.queryByText(/已提交/)).toBeNull();
    await openAdd(user);
    expect(screen.getByRole("textbox", { name: /Git 仓库地址/ })).toHaveProperty("value", "");
    expect(screen.queryByRole("button", { name: "解析仓库地址" })).toBeNull();
  });

  it("勾选直接形成草稿，确认前不克隆；受理后成功项不再出现在候选中", async () => {
    const { user } = renderPanel();
    const chooser = await chooseConnection(user);
    await user.click(chooser);
    await user.click(screen.getByRole("checkbox", { name: "team/frontend" }));
    expect(screen.getByText("默认目录：frontend")).toBeTruthy();
    await user.click(screen.getByRole("checkbox", { name: "team/backend" }));
    expect(screen.getByRole("button", { name: "添加并克隆 2 个仓库" })).toBeTruthy();
    expect(projectApi.startProjectRepositoryClone).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "完成选择" }));
    await user.click(screen.getByRole("button", { name: "添加并克隆 2 个仓库" }));
    await screen.findByRole("button", { name: "添加仓库" });
    for (const [input] of vi.mocked(projectApi.startProjectRepositoryClone).mock.calls) expect(input.connectorId).toBe("github");
    await openAdd(user);
    await user.click(await screen.findByRole("button", { name: "代码仓库" }));
    expect(screen.queryByRole("checkbox", { name: "team/frontend" })).toBeNull();
    expect(screen.queryByRole("checkbox", { name: "team/backend" })).toBeNull();
    expect(screen.getByRole("button", { name: "添加并克隆" }).hasAttribute("disabled")).toBe(true);
  });

  it("取消勾选与移除同步选择，保留其他草稿的目录及分支", async () => {
    const { user } = renderPanel();
    const chooser = await chooseConnection(user);
    await user.click(chooser);
    await user.click(screen.getByRole("checkbox", { name: "team/frontend" }));
    await user.click(screen.getByRole("button", { name: "完成选择" }));
    await openAdvanced(user, frontend);
    await user.click(screen.getByRole("checkbox", { name: "重写仓库目录名 1" }));
    await user.clear(screen.getByRole("textbox", { name: `${frontend} 目录名` }));
    await user.type(screen.getByRole("textbox", { name: `${frontend} 目录名` }), "web-ui");
    await user.type(screen.getByRole("textbox", { name: `${frontend} 分支` }), "release");
    await user.click(chooser);
    await user.click(screen.getByRole("checkbox", { name: "team/backend" }));
    await user.click(screen.getByRole("checkbox", { name: "team/backend" }));
    expect(screen.getByRole("textbox", { name: `${frontend} 目录名` })).toHaveProperty("value", "web-ui");
    expect(screen.getByRole("textbox", { name: `${frontend} 分支` })).toHaveProperty("value", "release");
    await user.click(screen.getByRole("checkbox", { name: "team/backend" }));
    await user.click(screen.getByRole("button", { name: "完成选择" }));
    await user.click(screen.getByRole("button", { name: `移除 ${backend}` }));
    await user.click(chooser);
    expect(screen.getByRole("checkbox", { name: "team/backend" }).getAttribute("aria-checked")).toBe("false");
    expect(screen.getByRole("checkbox", { name: "team/frontend" }).getAttribute("aria-checked")).toBe("true");
    await user.click(screen.getByRole("button", { name: "完成选择" }));
    await user.click(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }));
    await waitFor(() => expect(projectApi.startProjectRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({ url: frontend, directory: "web-ui", branch: "release" }), "machine:machine-1"));
  });

  it("目录冲突自动展开高级选项，修复所有错误后才允许提交", async () => {
    const { user } = renderPanel(["existing"]);
    await addURLs(user, `${backend}\n${anotherBackend}`);
    expect(screen.getAllByText("列表中有同名目录，请修改目录名。")).toHaveLength(2);
    expect(screen.getByRole("button", { name: "添加并克隆 2 个仓库" }).hasAttribute("disabled")).toBe(true);
    await user.click(screen.getByRole("checkbox", { name: "重写仓库目录名 2" }));
    await user.clear(screen.getByRole("textbox", { name: `${anotherBackend} 目录名` }));
    await user.type(screen.getByRole("textbox", { name: `${anotherBackend} 目录名` }), "existing");
    expect(screen.getByText(/项目内已有该目录/)).toBeTruthy();
    await user.clear(screen.getByRole("textbox", { name: `${anotherBackend} 目录名` }));
    await user.type(screen.getByRole("textbox", { name: `${anotherBackend} 目录名` }), "other-backend");
    expect(screen.getByRole("button", { name: "添加并克隆 2 个仓库" }).hasAttribute("disabled")).toBe(false);
    expect(projectApi.startProjectRepositoryClone).not.toHaveBeenCalled();
  });

  it("跨连接保留各自选择，URL 来源的相同仓库不会重复成为候选", async () => {
    vi.mocked(gitApi.listGitConnectors).mockResolvedValue([
      { id: "github", name: "GitHub", enabled: true, provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", revision: 1 },
      { id: "gitlab", name: "GitLab", enabled: true, provider: "gitlab", baseUrl: "https://git.example.com", apiBaseUrl: "https://git.example.com/api/v4", revision: 1 },
    ]);
    vi.mocked(gitApi.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 1 }, { connectorId: "gitlab", configured: true, revision: 1 }]);
    vi.mocked(gitApi.listGitRepositories).mockImplementation(async id => id === "github" ? [
      { connectorId: id, fullName: "team/frontend", cloneUrl: frontend, webUrl: frontend, provider: "github", defaultBranch: "main", private: true },
      { connectorId: id, fullName: "team/backend", cloneUrl: backend, webUrl: backend, provider: "github", defaultBranch: "main", private: true },
    ] : [{ connectorId: id, fullName: "other/backend", cloneUrl: anotherBackend, webUrl: anotherBackend, provider: "gitlab", defaultBranch: "main", private: true }]);
    const { user } = renderPanel();
    await addURLs(user, backend);
    await user.click(screen.getByRole("tab", { name: "选择仓库" }));
    await user.click(await chooseConnection(user));
    expect(screen.queryByRole("checkbox", { name: "team/backend" })).toBeNull();
    await user.click(screen.getByRole("checkbox", { name: "team/frontend" }));
    await user.click(screen.getByRole("button", { name: "完成选择" }));
    await user.click(await chooseConnection(user, "GitLab"));
    await user.click(screen.getByRole("checkbox", { name: "other/backend" }));
    await user.click(screen.getByRole("button", { name: "完成选择" }));
    await user.click(await chooseConnection(user));
    expect(screen.getByRole("checkbox", { name: "team/frontend" }).getAttribute("aria-checked")).toBe("true");
    expect(screen.getByRole("button", { name: "添加并克隆 3 个仓库" })).toBeTruthy();
    expect(projectApi.startProjectRepositoryClone).not.toHaveBeenCalled();
  });

  it("URL 语法错误保留原文，并阻止形成无效草稿", async () => {
    const { user } = renderPanel();
    await openAdd(user);
    await user.click(screen.getByRole("tab", { name: "输入 URL" }));
    await user.type(screen.getByRole("textbox", { name: /Git 仓库地址/ }), "https://github.com/team/frontend.git?token=secret");
    expect(screen.getByRole("alert")).toBeTruthy();
    expect(screen.getByRole("button", { name: "添加并克隆" }).hasAttribute("disabled")).toBe(true);
    expect(screen.queryByRole("button", { name: "解析仓库地址" })).toBeNull();
    expect(screen.queryByRole("region", { name: "待添加仓库" })).toBeNull();
  });

  it("非法 URL 行跨来源页签仍阻止提交，并可原位切回修正", async () => {
    const { user } = renderPanel();
    await addURLs(user, `${frontend}\ninvalid-repository`);
    expect(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }).hasAttribute("disabled")).toBe(true);
    await user.click(screen.getByRole("tab", { name: "选择仓库" }));
    expect(screen.getByRole("alert")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "修正 URL" }));
    const input = screen.getByRole("textbox", { name: /Git 仓库地址/ });
    expect(document.activeElement).toBe(input);
    expect(input).toHaveProperty("value", `${frontend}\ninvalid-repository`);
    await user.clear(input);
    await user.type(input, frontend);
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }).hasAttribute("disabled")).toBe(false);
    expect(projectApi.startProjectRepositoryClone).not.toHaveBeenCalled();
  });

  it("部分失败保留草稿，关闭重开后未知结果复用身份且不重复成功项", async () => {
    vi.mocked(projectApi.startProjectRepositoryClone).mockResolvedValueOnce(cloneJob).mockRejectedValueOnce(new Error("response lost")).mockResolvedValueOnce({ ...cloneJob, id: "clone-2", path: "repositories/backend" });
    const { user, view, tree, client } = renderPanel();
    await addURLs(user, `${frontend}\n${backend}`);
    await user.click(screen.getByRole("button", { name: "添加并克隆 2 个仓库" }));
    await screen.findByText(/提交结果未确认/);
    expect(screen.getByRole("textbox", { name: /Git 仓库地址/ })).toHaveProperty("value", backend);
    expect(screen.queryByRole("button", { name: `移除 ${frontend}` })).toBeNull();
    expect(client.getQueryData(jobsKey)).toEqual({ jobs: [cloneJob] });
    const requestId = vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[1][0].requestId;
    view.unmount();
    render(tree());
    expect(screen.getByText(/提交结果未确认/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }));
    await screen.findByRole("button", { name: "添加仓库" });
    expect(vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[2][0]).toEqual(expect.objectContaining({ url: backend, requestId }));
    expect(vi.mocked(projectApi.startProjectRepositoryClone).mock.calls.filter(([input]) => input.url === frontend)).toHaveLength(1);
  });

  it("未知结果后修改分支会创建新的请求身份", async () => {
    vi.mocked(projectApi.startProjectRepositoryClone).mockRejectedValueOnce(new Error("response lost")).mockResolvedValueOnce(cloneJob);
    const { user } = renderPanel();
    await addURLs(user, frontend);
    await user.click(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }));
    await screen.findByText(/提交结果未确认/);
    const requestId = vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[0][0].requestId;
    await openAdvanced(user, frontend);
    await user.type(screen.getByRole("textbox", { name: `${frontend} 分支` }), "release");
    await user.click(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }));
    await screen.findByRole("button", { name: "添加仓库" });
    expect(vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[1][0].requestId).not.toBe(requestId);
  });

  it("部分失败后重粘贴完整批次只重试未确认项，且沿用原请求身份", async () => {
    vi.mocked(projectApi.startProjectRepositoryClone).mockResolvedValueOnce(cloneJob).mockRejectedValueOnce(new Error("response lost")).mockResolvedValueOnce({ ...cloneJob, id: "clone-2", path: "repositories/backend" });
    const { user } = renderPanel();
    await addURLs(user, `${frontend}\n${backend}`);
    await user.click(screen.getByRole("button", { name: "添加并克隆 2 个仓库" }));
    await screen.findByText(/提交结果未确认/);
    const requestId = vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[1][0].requestId;
    const input = screen.getByRole("textbox", { name: /Git 仓库地址/ });
    await user.click(input);
    await user.keyboard("{Control>}a{/Control}");
    await user.paste(`${frontend}\n${backend}`);
    expect(input).toHaveProperty("value", `${frontend}\n${backend}`);
    expect(screen.queryByRole("button", { name: `移除 ${frontend}` })).toBeNull();
    await user.click(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }));
    await screen.findByRole("button", { name: "添加仓库" });
    expect(projectApi.startProjectRepositoryClone).toHaveBeenCalledTimes(3);
    expect(vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[2][0]).toEqual(expect.objectContaining({ url: backend, requestId }));
    expect(vi.mocked(projectApi.startProjectRepositoryClone).mock.calls.filter(([value]) => value.url === frontend)).toHaveLength(1);
    await openAdd(user);
    expect(screen.getByRole("textbox", { name: /Git 仓库地址/ })).toHaveProperty("value", "");
  });

  it("回执未知但目录已出现时，仍允许原请求身份取回已受理任务", async () => {
    vi.mocked(projectApi.startProjectRepositoryClone).mockRejectedValueOnce(new Error("response lost")).mockResolvedValueOnce(cloneJob);
    const existing: string[] = [];
    const { user, view, tree } = renderPanel(existing);
    await addURLs(user, frontend);
    await user.click(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }));
    await screen.findByText(/提交结果未确认/);
    const requestId = vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[0][0].requestId;
    existing.push("frontend");
    view.rerender(tree());
    expect(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }).hasAttribute("disabled")).toBe(false);
    await user.click(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }));
    await screen.findByRole("button", { name: "添加仓库" });
    expect(vi.mocked(projectApi.startProjectRepositoryClone).mock.calls[1][0].requestId).toBe(requestId);
  });

  it("提交中禁用重复操作，并将真实受理状态报告给父弹窗", async () => {
    let release!: (value: typeof cloneJob) => void;
    vi.mocked(projectApi.startProjectRepositoryClone).mockImplementation(() => new Promise(resolve => { release = resolve; }));
    const { user, onBusyChange } = renderPanel();
    await addURLs(user, frontend);
    await openAdvanced(user, frontend);
    await user.click(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }));
    await waitFor(() => expect(projectApi.startProjectRepositoryClone).toHaveBeenCalledTimes(1));
    expect(screen.getAllByRole("button", { name: "正在提交…" })[0].hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("checkbox", { name: "重写仓库目录名 1" }).hasAttribute("disabled")).toBe(true);
    expect(onBusyChange).toHaveBeenLastCalledWith(true);
    await act(async () => release(cloneJob));
    expect(onBusyChange).toHaveBeenLastCalledWith(false);
    expect(screen.getByRole("button", { name: "添加仓库" })).toBeTruthy();
  });

  it("不同用户、环境和项目不共享草稿，同一作用域切回后恢复", async () => {
    const { user, view, tree } = renderPanel();
    await addURLs(user, frontend);
    view.rerender(tree({ environmentKey: "cloud" }));
    expect(screen.queryByRole("region", { name: "待添加仓库" })).toBeNull();
    await addURLs(user, backend);
    view.rerender(tree());
    expect(screen.getByRole("button", { name: `移除 ${frontend}` })).toBeTruthy();
    expect(screen.queryByRole("button", { name: `移除 ${backend}` })).toBeNull();
    view.rerender(tree({ userId: "another-owner" }));
    expect(screen.queryByRole("region", { name: "待添加仓库" })).toBeNull();
    view.rerender(tree({ projectId: "another-project" }));
    expect(screen.queryByRole("region", { name: "待添加仓库" })).toBeNull();
    view.rerender(tree());
    expect(screen.getByRole("button", { name: `移除 ${frontend}` })).toBeTruthy();
  });

  it("退出清空草稿并忽略迟到响应，不回填缓存也不继续批量提交", async () => {
    let release!: (value: typeof cloneJob) => void;
    vi.mocked(projectApi.startProjectRepositoryClone).mockImplementation(() => new Promise(resolve => { release = resolve; }));
    const { user, scope, client } = renderPanel();
    await addURLs(user, `${frontend}\n${backend}`);
    await user.click(screen.getByRole("button", { name: "添加并克隆 2 个仓库" }));
    await act(async () => { scope.clear(); release(cloneJob); });
    expect(screen.queryByRole("region", { name: "待添加仓库" })).toBeNull();
    expect(client.getQueryData(jobsKey)).toBeUndefined();
    expect(projectApi.startProjectRepositoryClone).toHaveBeenCalledTimes(1);
    act(() => scope.activate());
    await addURLs(user, frontend);
    expect(screen.getByRole("button", { name: `移除 ${frontend}` })).toBeTruthy();
  });

  it("无登录作用域的独立入口在 StrictMode 下仍可编辑与提交", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<StrictMode><QueryClientProvider client={client}><ProjectRepositoryAddPanel workspaceId="standalone-workspace" projectId="project" environmentKey="cloud" existingDirectories={[]} onBusyChange={() => {}} /></QueryClientProvider></StrictMode>);
    const user = userEvent.setup();
    await addURLs(user, frontend);
    await user.click(screen.getByRole("button", { name: "添加并克隆 1 个仓库" }));
    await screen.findByRole("button", { name: "添加仓库" });
    expect(projectApi.startProjectRepositoryClone).toHaveBeenCalledTimes(1);
  });
});
