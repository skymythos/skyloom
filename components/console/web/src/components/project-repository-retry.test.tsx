// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as repositories from "../api/chat-project-repositories";
import * as git from "../lib/http-api";
import { ClientDraftScope, ClientDraftScopeContext } from "../lib/client-draft-scope";
import { ProjectRepositoryRetry } from "./project-repository-retry";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";

vi.mock("../api/chat-project-repositories", () => ({ startProjectRepositoryClone: vi.fn() }));
vi.mock("../lib/http-api", () => ({ listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn() }));

const cloneKey = ["project-repository-clones", "workspace-1", "machine:machine-1", "project-1"];
const job: git.RepositoryCloneJob = {
  id: "old-clone", path: "repositories/backend", state: "failed", createdAt: "2026-11-15T00:00:00Z", updatedAt: "2026-11-15T00:01:00Z",
  retryInput: { url: "https://github.com/team/backend.git", directory: "backend", branch: "develop", connectorId: "github" },
};
const accepted: git.RepositoryCloneJob = { ...job, id: "server-retry", state: "queued", createdAt: "2026-11-15T00:02:00Z", updatedAt: "2026-11-15T00:02:00Z" };
const form = () => within(screen.getByRole("form", { name: `重试 ${job.path}` }));

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
}

function setup(source = job, existingDirectories: string[] = []) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const scope = new ClientDraftScope("owner", "workspace-1");
  const onBusyChange = vi.fn();
  client.setQueryData(cloneKey, { jobs: [job] });
  const tree = (directories: string[]) => <QueryClientProvider client={client}><ClientDraftScopeContext.Provider value={scope}>
    <Dialog open title="项目仓库" onClose={() => undefined}>
      <ProjectRepositoryRetry workspaceId="workspace-1" projectId="project-1" environmentKey="machine:machine-1" job={source} existingDirectories={directories} disabled={false} onBusyChange={onBusyChange} />
      <label htmlFor="other-draft">其他草稿</label><Input id="other-draft" />
    </Dialog>
  </ClientDraftScopeContext.Provider></QueryClientProvider>;
  const view = render(tree(existingDirectories));
  return { client, scope, onBusyChange, user: userEvent.setup(), unmount: view.unmount, rerender: (directories: string[]) => view.rerender(tree(directories)) };
}

async function openEditor(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: `编辑并重试 ${job.path}` }));
  await waitFor(() => expect(form().getByRole("button", { name: "重新 clone" })).toHaveProperty("disabled", false));
}

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(git.listGitConnectors).mockResolvedValue([{ id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }]);
  vi.mocked(git.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 1 }]);
  vi.mocked(repositories.startProjectRepositoryClone).mockResolvedValue(accepted);
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

describe("项目仓库原位重试", () => {
  it("未提交的重试条目卸载时，不清空宿主其它操作的忙碌状态", () => {
    const { onBusyChange, unmount } = setup();
    unmount();
    expect(onBusyChange).not.toHaveBeenCalled();
  });

  it("保留原字段与嵌套目录，受理后立即写真实回执且不抢走其他草稿焦点", async () => {
    const source = { ...job, retryInput: { ...job.retryInput!, directory: "repo-0123456789abcdef/MyRepo" } };
    const response = deferred<git.RepositoryCloneJob>();
    vi.mocked(repositories.startProjectRepositoryClone).mockReturnValue(response.promise);
    const { user, client, onBusyChange } = setup(source);
    await openEditor(user);
    expect(document.activeElement).toBe(form().getByRole("textbox", { name: "仓库地址" }));
    expect(form().getByRole("textbox", { name: "目录名" })).toHaveProperty("value", source.retryInput.directory);
    expect(form().getByRole("textbox", { name: "分支（可选）" })).toHaveProperty("value", "develop");
    await user.dblClick(form().getByRole("button", { name: "重新 clone" }));
    expect(repositories.startProjectRepositoryClone).toHaveBeenCalledTimes(1);
    expect(repositories.startProjectRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({
      workspaceId: "workspace-1", projectId: "project-1", url: job.retryInput!.url, directory: source.retryInput.directory, connectorId: "github", branch: "develop", requestId: expect.any(String),
    }), "machine:machine-1");
    expect(form().getByRole("textbox", { name: "仓库地址" })).toHaveProperty("disabled", true);
    expect(screen.getByRole("button", { name: `收起编辑 ${job.path}` })).toHaveProperty("disabled", true);
    expect(onBusyChange).toHaveBeenLastCalledWith(true);
    const other = screen.getByRole("textbox", { name: "其他草稿" });
    await user.click(other);
    const receipt = { ...accepted, path: `repositories/${source.retryInput.directory}` };
    await act(async () => response.resolve(receipt));
    expect(await screen.findByText("重试已提交，请查看最新克隆任务。")).toBeTruthy();
    expect(client.getQueryData(cloneKey)).toEqual({ jobs: [job, receipt] });
    expect(document.activeElement).toBe(other);
    expect(onBusyChange).toHaveBeenLastCalledWith(false);
  });

  it("未知结果保留编辑草稿和请求身份，修改参数后才使用新身份", async () => {
    vi.mocked(repositories.startProjectRepositoryClone).mockRejectedValue(new Error("response lost"));
    const { user } = setup();
    await openEditor(user);
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await screen.findByText(/提交结果未确认/);
    const requestId = vi.mocked(repositories.startProjectRepositoryClone).mock.calls[0][0].requestId;
    await user.click(screen.getByRole("button", { name: `收起编辑 ${job.path}` }));
    await openEditor(user);
    expect(form().getByRole("textbox", { name: "仓库地址" })).toHaveProperty("value", job.retryInput!.url);
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await waitFor(() => expect(repositories.startProjectRepositoryClone).toHaveBeenCalledTimes(2));
    expect(vi.mocked(repositories.startProjectRepositoryClone).mock.calls[1][0].requestId).toBe(requestId);
    await user.clear(form().getByRole("textbox", { name: "分支（可选）" }));
    await user.type(form().getByRole("textbox", { name: "分支（可选）" }), "main");
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await waitFor(() => expect(repositories.startProjectRepositoryClone).toHaveBeenCalledTimes(3));
    expect(vi.mocked(repositories.startProjectRepositoryClone).mock.calls[2][0].requestId).not.toBe(requestId);
  });

  it("未知回执后目录已出现时仍能用原请求身份取回受理结果", async () => {
    vi.mocked(repositories.startProjectRepositoryClone).mockRejectedValueOnce(new Error("response lost")).mockResolvedValueOnce(accepted);
    const { user, rerender, client } = setup();
    await openEditor(user);
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await screen.findByText(/提交结果未确认/);
    const original = vi.mocked(repositories.startProjectRepositoryClone).mock.calls[0][0];
    const other = screen.getByRole("textbox", { name: "其他草稿" });
    await user.click(other);
    rerender(["backend"]);
    expect(document.activeElement).toBe(other);
    expect(form().getByRole("textbox", { name: "目录名" }).getAttribute("aria-invalid")).toBeNull();
    expect(form().getByRole("button", { name: "重新 clone" })).toHaveProperty("disabled", false);
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await screen.findByText("重试已提交，请查看最新克隆任务。");
    expect(vi.mocked(repositories.startProjectRepositoryClone).mock.calls[1][0]).toEqual(original);
    expect(client.getQueryData(cloneKey)).toEqual({ jobs: [job, accepted] });
  });

  it.each(["url", "branch", "directory", "connector"] as const)("未知结果后修改 %s 不再豁免已存在目录", async field => {
    vi.mocked(repositories.startProjectRepositoryClone).mockRejectedValueOnce(new Error("response lost"));
    const { user, rerender } = setup();
    await openEditor(user);
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await screen.findByText(/提交结果未确认/);
    rerender(["backend", "taken"]);
    expect(form().getByRole("button", { name: "重新 clone" })).toHaveProperty("disabled", false);
    if (field === "connector") {
      await user.click(form().getByRole("combobox", { name: "重试 Git 连接" }));
      await user.click(screen.getByRole("option", { name: "自动匹配授权 / 云电脑 SSH" }));
    } else {
      const names = { url: "仓库地址", branch: "分支（可选）", directory: "目录名" };
      const values = { url: "https://github.com/team/backend-fixed.git", branch: "main", directory: "taken" };
      const input = form().getByRole("textbox", { name: names[field] });
      await user.clear(input);
      await user.type(input, values[field]);
    }
    const directory = form().getByRole("textbox", { name: "目录名" });
    expect(directory.getAttribute("aria-invalid")).toBe("true");
    expect(document.getElementById(directory.getAttribute("aria-describedby")!)?.textContent).toContain("项目内已有该目录");
    expect(form().getByRole("button", { name: "重新 clone" })).toHaveProperty("disabled", true);
    expect(repositories.startProjectRepositoryClone).toHaveBeenCalledTimes(1);
  });

  it("明确拒绝的响应清除未知状态，不再允许存在目录回取", async () => {
    vi.mocked(repositories.startProjectRepositoryClone).mockRejectedValueOnce(new Error("response lost")).mockRejectedValueOnce({ code: "chat.repository_clone_invalid", message: "invalid input" });
    const { user, rerender } = setup();
    await openEditor(user);
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await screen.findByText(/提交结果未确认/);
    rerender(["backend"]);
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await waitFor(() => expect(form().getByRole("textbox", { name: "目录名" }).getAttribute("aria-invalid")).toBe("true"));
    expect(form().getByRole("button", { name: "重新 clone" })).toHaveProperty("disabled", true);
    expect(repositories.startProjectRepositoryClone).toHaveBeenCalledTimes(2);
  });

  it("目录冲突和保留名阻止写入，修正后才可提交且错误关联到字段", async () => {
    const { user } = setup(job, ["frontend"]);
    await openEditor(user);
    const directory = form().getByRole("textbox", { name: "目录名" });
    await user.clear(directory);
    await user.type(directory, "frontend");
    expect(form().getByRole("button", { name: "重新 clone" })).toHaveProperty("disabled", true);
    expect(directory.getAttribute("aria-invalid")).toBe("true");
    const description = document.getElementById(directory.getAttribute("aria-describedby")!);
    expect(description?.textContent).toContain("项目内已有该目录");
    await user.clear(directory);
    await user.type(directory, ".git");
    expect(form().getByRole("button", { name: "重新 clone" })).toHaveProperty("disabled", true);
    expect(repositories.startProjectRepositoryClone).not.toHaveBeenCalled();
    await user.clear(directory);
    await user.type(directory, "backend-fixed");
    expect(directory.getAttribute("aria-invalid")).toBeNull();
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await waitFor(() => expect(repositories.startProjectRepositoryClone).toHaveBeenCalledTimes(1));
    expect(vi.mocked(repositories.startProjectRepositoryClone).mock.calls[0][0].directory).toBe("backend-fixed");
  });

  it("原连接失效时保留字段并阻止写入，明确切回自动授权后才重试", async () => {
    vi.mocked(git.getUserGitCredentials).mockResolvedValue([]);
    const { user } = setup();
    await user.click(screen.getByRole("button", { name: `编辑并重试 ${job.path}` }));
    await screen.findByText(/原 Git 连接尚未就绪或已无授权/);
    expect(form().getByRole("button", { name: "重新 clone" })).toHaveProperty("disabled", true);
    expect(form().getByRole("textbox", { name: "仓库地址" })).toHaveProperty("value", job.retryInput!.url);
    expect(repositories.startProjectRepositoryClone).not.toHaveBeenCalled();
    await user.click(form().getByRole("combobox", { name: "重试 Git 连接" }));
    await user.click(screen.getByRole("option", { name: "自动匹配授权 / 云电脑 SSH" }));
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await waitFor(() => expect(repositories.startProjectRepositoryClone).toHaveBeenCalledTimes(1));
    expect(vi.mocked(repositories.startProjectRepositoryClone).mock.calls[0][0]).not.toHaveProperty("connectorId");
  });

  it("身份作用域清理后，迟到回执不恢复已清除的任务缓存或提交状态", async () => {
    const response = deferred<git.RepositoryCloneJob>();
    vi.mocked(repositories.startProjectRepositoryClone).mockReturnValue(response.promise);
    const { user, scope, client } = setup();
    await openEditor(user);
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    const invalidation = vi.spyOn(client, "invalidateQueries");
    act(() => { scope.clear(); client.removeQueries({ queryKey: cloneKey }); });
    await act(async () => response.resolve(accepted));
    expect(client.getQueryData(cloneKey)).toBeUndefined();
    expect(screen.queryByText("重试已提交，请查看最新克隆任务。")).toBeNull();
    expect(invalidation).not.toHaveBeenCalled();
  });

  it("取消旧任务查询期间身份清理，取消结束后仍不重建旧身份缓存", async () => {
    const cancellation = deferred<void>();
    const { user, scope, client } = setup();
    await openEditor(user);
    const cancel = vi.spyOn(client, "cancelQueries").mockReturnValueOnce(cancellation.promise);
    await user.click(form().getByRole("button", { name: "重新 clone" }));
    await waitFor(() => expect(cancel).toHaveBeenCalledWith({ queryKey: cloneKey }));
    act(() => { scope.clear(); client.removeQueries({ queryKey: cloneKey }); });
    await act(async () => cancellation.resolve());
    expect(client.getQueryData(cloneKey)).toBeUndefined();
    expect(screen.queryByText("重试已提交，请查看最新克隆任务。")).toBeNull();
  });
});
