// @vitest-environment jsdom
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import * as localConnectorApi from "../lib/local-connector-api";
import type { ChatLocalDirectoryBinding } from "../lib/types";
import type { GitRepositoryDraft } from "./git-repositories-editor";
import { QuickChatRepositories, quickChatRepositoryBindings } from "./quick-chat-repositories";

vi.mock("../lib/http-api", async original => ({ ...await original<typeof api>(), listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listWorkspaceConnectorDefinitions: vi.fn(), listGitRepositories: vi.fn() }));
vi.mock("../lib/local-connector-api", async original => ({ ...await original<typeof localConnectorApi>(), getLocalConnectorStatus: vi.fn() }));
afterEach(cleanup);
const connectors = [
  { id: "github", name: "团队 GitHub", provider: "github", baseUrl: "https://github.test", enabled: true, revision: 1 },
  { id: "gitlab", name: "团队 GitLab", provider: "gitlab", baseUrl: "https://git.test", enabled: true, revision: 1 },
];
const remotes = ["Frontend", ".github", "backend"].map(name => ({ connectorId: "github", provider: "github", fullName: `Owner/${name}`, cloneUrl: `https://github.test/Owner/${name}.git`, webUrl: `https://github.test/Owner/${name}`, defaultBranch: "main", private: true }));
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.listGitConnectors).mockResolvedValue(connectors as never);
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 3 }]);
  vi.mocked(api.listWorkspaceConnectorDefinitions).mockResolvedValue([]);
  vi.mocked(api.listGitRepositories).mockResolvedValue(remotes as never);
});
function mount(initial: GitRepositoryDraft[] = []) {
  const validity = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  function Parent({ workspaceId, userId }: { workspaceId: string; userId: string }) {
    const [value, setValue] = useState(initial);
    return <><QuickChatRepositories workspaceId={workspaceId} userId={userId} value={value} onChange={setValue} onValidityChange={validity} /><output aria-label="仓库草稿">{JSON.stringify(value)}</output></>;
  }
  const tree = (workspaceId: string, userId: string) => <QueryClientProvider client={client}><MemoryRouter><Parent key={`${workspaceId}:${userId}`} workspaceId={workspaceId} userId={userId} /></MemoryRouter></QueryClientProvider>;
  const rendered = render(tree("w", "u"));
  return { client, validity, switchScope: (workspaceId: string, userId: string) => rendered.rerender(tree(workspaceId, userId)) };
}
const draft = () => JSON.parse(screen.getByLabelText("仓库草稿").textContent!) as GitRepositoryDraft[];
async function openPicker() {
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "关联代码仓库" }));
  return user;
}

it("默认不选仓库，目录读取失败也允许无仓库发送并可重试", async () => {
  vi.mocked(api.listWorkspaceConnectorDefinitions).mockRejectedValueOnce(new Error("offline"));
  const { validity } = mount();
  await waitFor(() => expect(validity).toHaveBeenLastCalledWith(true));
  expect(draft()).toEqual([]);
  expect(api.listGitRepositories).not.toHaveBeenCalled();
  const user = await openPicker();
  await screen.findByText("代码连接状态读取失败，请刷新重试。");
  expect(screen.queryByRole("checkbox")).toBeNull();
  await user.click(screen.getByRole("button", { name: "重试" }));
  await screen.findByRole("checkbox", { name: /Owner\/Frontend/ });
});

it("打开即聚焦搜索，连续勾选不关面板，支持取消与清空", async () => {
  const { validity } = mount();
  const user = await openPicker();
  await screen.findByRole("checkbox", { name: /Owner\/Frontend/ });
  expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "搜索代码仓库" }));
  await user.keyboard("front");
  expect(screen.queryByRole("checkbox", { name: /Owner\/backend/ })).toBeNull();
  await user.click(screen.getByRole("checkbox", { name: /Owner\/Frontend/ }));
  expect(screen.getByRole("textbox", { name: "搜索代码仓库" })).toBeTruthy();
  await user.clear(screen.getByRole("textbox", { name: "搜索代码仓库" }));
  const second = screen.getByRole("checkbox", { name: /Owner\/\.github/ });
  second.focus(); await user.keyboard(" ");
  expect(draft().map(row => row.repository)).toEqual([remotes[0]!.cloneUrl, remotes[1]!.cloneUrl]);
  expect(screen.getByRole("button", { name: "关联代码仓库" }).textContent).toContain("已关联 2 个仓库");
  await waitFor(() => expect(validity).toHaveBeenLastCalledWith(true));
  await user.click(screen.getByRole("checkbox", { name: /Owner\/Frontend/ }));
  expect(draft()).toHaveLength(1);
  await user.click(screen.getByRole("button", { name: "不关联仓库" }));
  expect(draft()).toEqual([]);
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("textbox", { name: "搜索代码仓库" })).toBeNull());
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "关联代码仓库" }));
});

it("选择面板取消单项保留其余草稿与原始目录重写，更多配置复用真实编辑器", async () => {
  const rows = [{ id: "one", connectorId: "github", repository: remotes[0]!.cloneUrl, directoryName: "SourceCode" }, { id: "two", connectorId: "github", repository: remotes[1]!.cloneUrl }];
  const { validity } = mount(rows);
  await waitFor(() => expect(validity).toHaveBeenLastCalledWith(true));
  const user = await openPicker();
  await user.click(screen.getByRole("button", { name: "更多配置" }));
  expect(screen.getByRole("dialog", { name: "更多仓库配置" })).toBeTruthy();
  expect(await screen.findByRole("combobox", { name: "仓库 1" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "配置连接" })).toBeTruthy();
  expect(screen.getByDisplayValue("SourceCode")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "完成选择" }));
  await user.click(screen.getByRole("button", { name: "关联代码仓库" }));
  await user.click(await screen.findByRole("checkbox", { name: /Owner\/\.github/ }));
  expect(draft()).toEqual([rows[0]]);
  expect(quickChatRepositoryBindings(draft())).toEqual([{ connectorId: "github", repositoryUrl: remotes[0]!.cloneUrl, directoryName: "SourceCode" }]);
});

it("只搜索已授权且工作区可见的连接，未授权和被隐藏的目录不能请求", async () => {
  vi.mocked(api.listWorkspaceConnectorDefinitions).mockResolvedValue([{ id: "git-github", exposed: false }] as never);
  const { validity } = mount([{ id: "one", connectorId: "github", repository: remotes[0]!.cloneUrl }]);
  await openPicker();
  await screen.findByText("暂无已授权的可选仓库，可在更多配置中管理连接或输入仓库 URL。");
  expect(api.listGitRepositories).not.toHaveBeenCalled();
  await waitFor(() => expect(validity).toHaveBeenLastCalledWith(false));
  expect(draft()).toHaveLength(1);
});

it("治理重读失败不能使用旧成功数据放行，清空仍恢复有效", async () => {
  const { client, validity } = mount([{ id: "one", connectorId: "github", repository: remotes[0]!.cloneUrl }]);
  await waitFor(() => expect(validity).toHaveBeenLastCalledWith(true));
  const user = await openPicker(); await screen.findByRole("checkbox", { name: /Owner\/Frontend/ });
  vi.mocked(api.listWorkspaceConnectorDefinitions).mockRejectedValue(new Error("permission denied"));
  await act(async () => { await client.refetchQueries({ queryKey: ["governance", "w", "connectors"] }); });
  await waitFor(() => expect(validity).toHaveBeenLastCalledWith(false));
  expect(screen.queryByRole("checkbox")).toBeNull();
  expect(draft()).toHaveLength(1);
  await user.click(screen.getByRole("button", { name: "不关联仓库" }));
  await waitFor(() => expect(validity).toHaveBeenLastCalledWith(true));
});

it("凭据状态读取失败不可选择，仓库查询失败支持原位重试", async () => {
  vi.mocked(api.getUserGitCredentials).mockRejectedValueOnce(new Error("offline"));
  mount(); await openPicker();
  await screen.findByText("代码连接状态读取失败，请刷新重试。");
  expect(api.listGitRepositories).not.toHaveBeenCalled();
  cleanup(); vi.mocked(api.listGitRepositories).mockRejectedValueOnce(new Error("offline"));
  mount(); const user = await openPicker();
  await screen.findByText("部分仓库列表读取失败，请重试，或在更多配置中输入完整 URL。");
  await user.click(screen.getByRole("button", { name: "重试" }));
  await screen.findByRole("checkbox", { name: /Owner\/Frontend/ });
});

it("父切换工作区与用户时关闭搜索和配置，旧结果不泄露到新范围", async () => {
  const { switchScope } = mount();
  const user = await openPicker(); await screen.findByRole("checkbox", { name: /Owner\/Frontend/ });
  await user.keyboard("Front");
  vi.mocked(api.listWorkspaceConnectorDefinitions).mockResolvedValue([{ id: "git-github", exposed: false }] as never);
  switchScope("other", "u");
  expect(screen.queryByRole("textbox", { name: "搜索代码仓库" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "关联代码仓库" }));
  await screen.findByText("暂无已授权的可选仓库，可在更多配置中管理连接或输入仓库 URL。");
  expect((screen.getByRole("textbox", { name: "搜索代码仓库" }) as HTMLInputElement).value).toBe("");
  expect(screen.queryByRole("checkbox")).toBeNull();
  await user.click(screen.getByRole("button", { name: "更多配置" }));
  expect(screen.getByRole("dialog", { name: "更多仓库配置" })).toBeTruthy();
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([]);
  switchScope("w", "other-user");
  expect(screen.queryByRole("dialog")).toBeNull();
  await user.click(screen.getByRole("button", { name: "关联代码仓库" }));
  await screen.findByText("暂无已授权的可选仓库，可在更多配置中管理连接或输入仓库 URL。");
  expect(screen.queryByRole("checkbox")).toBeNull();
  expect(draft()).toEqual([]);
});

it("候选去重并排除其他连接或含凭据的异常仓库 URL", async () => {
  vi.mocked(api.listGitRepositories).mockResolvedValue([
    remotes[0], remotes[0],
    { ...remotes[1], connectorId: "other", fullName: "other/hidden" },
    { ...remotes[1], cloneUrl: "https://token:secret@github.test/Owner/private.git", fullName: "Owner/private" },
  ] as never);
  mount(); const user = await openPicker();
  await screen.findByRole("checkbox", { name: /Owner\/Frontend/ });
  expect(screen.getAllByRole("checkbox")).toHaveLength(1);
  expect(screen.queryByText("Owner/private")).toBeNull();
  await user.keyboard("missing");
  expect(screen.getByText("没有匹配的仓库。")).toBeTruthy();
});

it("请求转换保留大小写与特殊仓库原名，拒绝非法目录且空列表合法", () => {
  expect(quickChatRepositoryBindings([])).toEqual([]);
  expect(quickChatRepositoryBindings([{ id: "default", connectorId: "github", repository: remotes[0]!.cloneUrl }])).toEqual([{ connectorId: "github", repositoryUrl: remotes[0]!.cloneUrl }]);
  expect(quickChatRepositoryBindings([{ id: "one", connectorId: "github", repository: ` ${remotes[1]!.cloneUrl} `, directoryName: "DotFiles" }])).toEqual([{ connectorId: "github", repositoryUrl: remotes[1]!.cloneUrl, directoryName: "DotFiles" }]);
  expect(() => quickChatRepositoryBindings([{ id: "one", connectorId: "github", repository: remotes[0]!.cloneUrl, directoryName: "../escape" }])).toThrow();
  expect(() => quickChatRepositoryBindings([{ id: "one", connectorId: "github", repository: "" }])).toThrow();
});

it("关联多个长名称仓库时顶部只保留数量入口，名称由选择面板承载", async () => {
  const rows = remotes.map((item, index) => ({ id: String(index), connectorId: "github", repository: item.cloneUrl }));
  mount(rows);
  const trigger = screen.getByRole("button", { name: "关联代码仓库" });
  expect(trigger.textContent).toContain("已关联 3 个仓库");
  const summary = trigger.closest('[data-slot="quick-chat-repositories"]')!;
  expect(summary.querySelectorAll("button")).toHaveLength(1);
  expect(summary.textContent).not.toContain("Owner/");
  await userEvent.click(trigger);
  expect(await screen.findByRole("checkbox", { name: /Owner\/Frontend/ })).toBeTruthy();
  expect(screen.getAllByRole("checkbox")).toHaveLength(3);
});

it("在 Quick Chat 面板中支持勾选本机授权目录并与按钮文案联动", async () => {
  vi.mocked(localConnectorApi.getLocalConnectorStatus).mockResolvedValue({
    environmentTier: "companion",
    state: "online",
    paired: true,
    online: true,
    deviceName: "MacBook-Pro",
    os: "darwin",
    arch: "arm64",
    revision: 1,
    dispatchedDirectories: [{ id: "ws-loop", path: "/Users/alice/Github/LoopForge", label: "LoopForge", branch: "main" }],
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  function Host() {
    const [repos, setRepos] = useState<GitRepositoryDraft[]>([]);
    const [dirs, setDirs] = useState<ChatLocalDirectoryBinding[]>([]);
    return (
      <>
        <QuickChatRepositories workspaceId="w" userId="u" value={repos} onChange={setRepos} localDirectories={dirs} onLocalDirectoriesChange={setDirs} />
        <output aria-label="本机目录草稿">{JSON.stringify(dirs)}</output>
      </>
    );
  }
  render(<QueryClientProvider client={client}><MemoryRouter><Host /></MemoryRouter></QueryClientProvider>);
  const user = userEvent.setup();
  const trigger = screen.getByRole("button", { name: "关联代码仓库" });
  await user.click(trigger);
  await user.click(await screen.findByRole("checkbox", { name: /LoopForge/ }));
  expect(JSON.parse(screen.getByLabelText("本机目录草稿").textContent!)).toEqual([
    { id: "ws-loop", path: "/Users/alice/Github/LoopForge", label: "LoopForge", branch: "main" },
  ]);
  expect(trigger.textContent).toContain("已关联 1 个本机目录");
});
