// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import { SessionRepositoryCloneDialog } from "./session-repository-clone-dialog";

vi.mock("../lib/http-api", () => ({ startChatSessionRepositoryClone: vi.fn(), listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listGitRepositories: vi.fn() }));

afterEach(cleanup);

beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.listGitConnectors).mockResolvedValue([{ id: "github", name: "GitHub", enabled: true, provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", revision: 1 }]);
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 1 }]);
  vi.mocked(api.listGitRepositories).mockResolvedValue([{ connectorId: "github", fullName: "team/project", cloneUrl: "https://github.com/team/project.git", webUrl: "https://github.com/team/project", provider: "github", defaultBranch: "main", private: true }]);
  vi.mocked(api.startChatSessionRepositoryClone).mockResolvedValue({ id: "clone-1", path: "repositories/project", state: "queued", createdAt: "2026-09-07T00:00:00Z", updatedAt: "2026-09-07T00:00:00Z" });
});

function setup(retryInput?: api.RepositoryCloneJob["retryInput"], repositoryScope?: "project" | "conversation") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const invalidate = vi.spyOn(client, "invalidateQueries");
  const onStarted = vi.fn();
  const onClose = vi.fn();
  render(<QueryClientProvider client={client}><SessionRepositoryCloneDialog workspaceId="w" conversationId="c" retryInput={retryInput} repositoryScope={repositoryScope} onStarted={onStarted} onClose={onClose} /></QueryClientProvider>);
  return { user: userEvent.setup(), onStarted, onClose, invalidate, client };
}

async function enterURL(user: ReturnType<typeof userEvent.setup>, value = "git@example.com:team/project.git") {
  await user.click(screen.getByRole("tab", { name: "输入 URL" }));
  await user.type(screen.getByLabelText("Git URL"), value);
}

async function rewriteDirectory(user: ReturnType<typeof userEvent.setup>, value: string) {
  if (!screen.queryByLabelText("目录名（可选）")) await user.click(screen.getByRole("checkbox", { name: "重写仓库目录名" }));
  const input = screen.getByLabelText("目录名（可选）");
  await user.clear(input); if (value) await user.type(input, value);
}

describe("会话仓库克隆", () => {
  it.each([".github", "_Repo", "-Repo", "MaaS-SSO"])("合法仓库原名 %s 默认可直接克隆", async name => {
    const { user } = setup();
    await enterURL(user, `https://github.com/Owner/${name}.git`);
    expect(screen.getByText(`默认目录：${name}`)).toBeTruthy();
    expect(screen.queryByLabelText("目录名（可选）")).toBeNull();
    await user.click(screen.getByRole("button", { name: "开始克隆" }));
    expect(api.startChatSessionRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({ directory: name }));
  });

  it("非法默认名与空白重写都不能提交，取消重写恢复Git原名", async () => {
    const { user } = setup(); await enterURL(user, "https://github.com/Owner/.fusion.git");
    const start = screen.getByRole("button", { name: "开始克隆" });
    expect(start).toHaveProperty("disabled", true); expect(screen.getByRole("alert").textContent).toContain("不能为");
    await rewriteDirectory(user, "Config"); expect(start).toHaveProperty("disabled", false);
    await rewriteDirectory(user, ""); expect(start).toHaveProperty("disabled", true);
    await user.keyboard("{Enter}"); expect(api.startChatSessionRepositoryClone).not.toHaveBeenCalled();
    await rewriteDirectory(user, " Config "); expect(start).toHaveProperty("disabled", true);
    await rewriteDirectory(user, "MyConfig"); await user.click(start);
    expect(api.startChatSessionRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({ directory: "MyConfig", url: "https://github.com/Owner/.fusion.git" }));
  });

  it("关闭目录重写清除非法值并恢复默认名", async () => {
    const { user } = setup(); await enterURL(user, "https://github.com/Owner/.github.git");
    await rewriteDirectory(user, "../escape");
    expect(screen.getByRole("button", { name: "开始克隆" })).toHaveProperty("disabled", true);
    await user.click(screen.getByRole("checkbox", { name: "重写仓库目录名" }));
    expect(screen.getByRole("button", { name: "开始克隆" })).toHaveProperty("disabled", false);
    await user.click(screen.getByRole("button", { name: "开始克隆" }));
    expect(api.startChatSessionRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({ directory: ".github" }));
  });
  it("通过当前个人授权选择仓库，并使用默认分支", async () => {
    const { user, onStarted, onClose, invalidate } = setup();
    await waitFor(() => expect(api.listGitRepositories).toHaveBeenCalledWith("github"));
    const chooser = await screen.findByRole("combobox", { name: "代码仓库" });
    await waitFor(() => expect(chooser.hasAttribute("disabled")).toBe(false));
    await user.click(chooser);
    await user.type(screen.getByRole("combobox", { name: "搜索代码仓库" }), "project");
    await user.click(screen.getByRole("option", { name: "team/project" }));
    await user.click(screen.getByRole("button", { name: "开始克隆" }));
    expect(api.startChatSessionRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "w", conversationId: "c", connectorId: "github", url: "https://github.com/team/project.git", directory: "project", requestId: expect.any(String) }));
    await waitFor(() => expect(onStarted).toHaveBeenCalledWith(expect.objectContaining({ state: "queued" })));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["chat-session-repository-clones", "w", "c"] });
  });

  it("支持 SSH URL、自定义分支和目录，提交期间禁止重复提交但允许关闭", async () => {
    let resolve!: (result: { id: string; path: string; state: "queued"; createdAt: string; updatedAt: string }) => void;
    vi.mocked(api.startChatSessionRepositoryClone).mockImplementation(() => new Promise((done) => { resolve = done; }));
    const { user, onStarted, onClose } = setup();
    await enterURL(user);
    expect(screen.queryByLabelText("分支（可选）")).toBeNull();
    await user.click(screen.getByRole("button", { name: "克隆选项" }));
    await user.type(screen.getByLabelText("分支（可选）"), "feature/clone");
    await rewriteDirectory(user, "project-copy");
    await user.click(screen.getByRole("button", { name: "开始克隆" }));
    expect(screen.getByRole("button", { name: "正在提交…" }).hasAttribute("disabled")).toBe(true);
    expect(screen.getByRole("button", { name: "取消" }).hasAttribute("disabled")).toBe(false);
    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(api.startChatSessionRepositoryClone).toHaveBeenCalledTimes(1);
    expect(api.startChatSessionRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "w", conversationId: "c", url: "git@example.com:team/project.git", branch: "feature/clone", directory: "project-copy", requestId: expect.any(String) }));
    await act(async () => resolve({ id: "clone-2", path: "repositories/project-copy", state: "queued", createdAt: "2026-09-07T00:00:00Z", updatedAt: "2026-09-07T00:00:00Z" }));
    await waitFor(() => expect(onStarted).toHaveBeenCalledWith(expect.objectContaining({ path: "repositories/project-copy" })));
  });

  it.each(["https://user:token@example.com/team/project.git", "file:///tmp/repo", "https://example.com/team/project.git?token=secret"])("拒绝危险或携带凭据的 URL：%s", async (value) => {
    const { user } = setup();
    await enterURL(user, value);
    expect(screen.getByRole("button", { name: "开始克隆" }).hasAttribute("disabled")).toBe(true);
    expect(api.startChatSessionRepositoryClone).not.toHaveBeenCalled();
  });

  it("同名失败保留输入，修改目录后可重试", async () => {
    vi.mocked(api.startChatSessionRepositoryClone).mockRejectedValueOnce(Object.assign(new Error("conflict"), { code: "chat.repository_clone_existing" }));
    const { user, onStarted } = setup();
    await enterURL(user, "https://example.com/team/project.git");
    await user.click(screen.getByRole("button", { name: "开始克隆" }));
    expect(await screen.findByRole("alert")).toHaveProperty("textContent", expect.stringContaining("目标目录已存在"));
    expect(screen.getByLabelText("Git URL")).toHaveProperty("value", "https://example.com/team/project.git");
    expect(onStarted).not.toHaveBeenCalled();
    await rewriteDirectory(user, "another");
    await user.click(screen.getByRole("button", { name: "开始克隆" }));
    await waitFor(() => expect(onStarted).toHaveBeenCalled());
    expect(api.startChatSessionRepositoryClone).toHaveBeenLastCalledWith(expect.objectContaining({ workspaceId: "w", conversationId: "c", url: "https://example.com/team/project.git", directory: "another", requestId: expect.any(String) }));
  });

  it("没有个人授权时仍可输入公开仓库地址，不读取平台仓库目录", async () => {
    vi.mocked(api.getUserGitCredentials).mockResolvedValue([]);
    const { user } = setup();
    expect(await screen.findByRole("link", { name: "配置个人 Git 授权" })).toHaveProperty("href", expect.stringContaining("/w/w/connectors"));
    expect(api.listGitRepositories).not.toHaveBeenCalled();
    await enterURL(user, "https://example.com/team/project.git");
    expect(screen.getByRole("button", { name: "开始克隆" }).hasAttribute("disabled")).toBe(false);
  });

  it("键盘可切换克隆方式，目录不能穿越会话边界", async () => {
    const { user } = setup();
    await act(async () => screen.getByRole("tab", { name: "选择仓库" }).focus());
    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: "输入 URL" }).getAttribute("aria-selected")).toBe("true");
    await user.type(screen.getByLabelText("Git URL"), "ssh://git@example.com/team/project.git");
    await user.click(screen.getByRole("button", { name: "克隆选项" }));
    await rewriteDirectory(user, "../escape");
    expect(screen.getByRole("button", { name: "开始克隆" }).hasAttribute("disabled")).toBe(true);
  });
});


it("恢复层级目录时保留仓库原名与完整父目录，不改写为哈希名", async () => {
  const directory = "repo-a19fa19fa19fa19f/MaaS-SSO";
  const { user } = setup({ url: "https://github.com/team/MaaS-SSO.git", directory, connectorId: "github" });
  expect(screen.getByLabelText("目录名（可选）")).toHaveProperty("value", directory);
  await user.click(screen.getByRole("button", { name: "开始克隆" }));
  await waitFor(() => expect(api.startChatSessionRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({ directory, url: "https://github.com/team/MaaS-SSO.git" })));
});

it.each(["../escape", "source/../escape", "source//MaaS-SSO", "/source/MaaS-SSO", "source/.git", "source/..", "source\\escape", "source-a19f/MaaS-SSO", "repo-a19fa19fa19fa19f/extra/MaaS-SSO", "repo-a19fa19fa19fa19f/../MaaS-SSO", "repo-a19fa19fa19fa19f/.git", `repo-a19fa19fa19fa19f/${"a".repeat(129)}`])("层级重试目录 %s 不符合后端安全路径合同", async directory => {
  const { user } = setup({ url: "https://github.com/team/MaaS-SSO.git", directory });
  const start = screen.getByRole("button", { name: "开始克隆" });
  expect(start).toHaveProperty("disabled", true);
  await user.click(start);
  expect(api.startChatSessionRepositoryClone).not.toHaveBeenCalled();
});

it("恢复任务预填原地址、分支、哈希目录和个人连接，编辑后用新请求重试", async () => {
  const { user } = setup({ url: "git@github.com:team/project.git", directory: "repo-a19f", branch: "feature/original", connectorId: "github" });
  expect(screen.getByLabelText("Git URL")).toHaveProperty("value", "git@github.com:team/project.git");
  expect(screen.getByLabelText("目录名（可选）")).toHaveProperty("value", "repo-a19f");
  expect(screen.getByLabelText("分支（可选）")).toHaveProperty("value", "feature/original");
  expect(await screen.findByText("使用原代码连接：GitHub")).toBeTruthy();
  await user.clear(screen.getByLabelText("分支（可选）"));
  await user.type(screen.getByLabelText("分支（可选）"), "feature/retry");
  await user.click(screen.getByRole("button", { name: "开始克隆" }));
  expect(api.startChatSessionRepositoryClone).toHaveBeenCalledWith(expect.objectContaining({ connectorId: "github", url: "git@github.com:team/project.git", directory: "repo-a19f", branch: "feature/retry", requestId: expect.any(String) }));
});

it("旧任务缺少完整输入时保留空白选择入口", () => {
  setup({ url: "https://github.com/team/project.git" } as api.RepositoryCloneJob["retryInput"]);
  expect(screen.getByRole("tab", { name: "选择仓库" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.queryByLabelText("Git URL")).toBeNull();
});


it("多个授权连接需要明确选择，切换来源保留输入", async () => {
  vi.mocked(api.listGitConnectors).mockResolvedValue([
    { id: "github", name: "GitHub", enabled: true, provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", revision: 1 },
    { id: "other", name: "Other", enabled: true, provider: "github", baseUrl: "https://example.com", apiBaseUrl: "https://example.com/api", revision: 1 },
  ]);
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 1 }, { connectorId: "other", configured: true, revision: 1 }]);
  const { user } = setup();
  await waitFor(() => expect(screen.getByRole("combobox", { name: "代码仓库" }).hasAttribute("disabled")).toBe(true));
  expect(api.listGitRepositories).not.toHaveBeenCalled();
  await user.click(screen.getByRole("combobox", { name: "Git 连接" }));
  await user.click(screen.getByRole("option", { name: "GitHub" }));
  await waitFor(() => expect(api.listGitRepositories).toHaveBeenCalledWith("github"));
  await enterURL(user);
  await user.click(screen.getByRole("tab", { name: "选择仓库" }));
  await user.click(screen.getByRole("tab", { name: "输入 URL" }));
  expect(screen.getByLabelText("Git URL")).toHaveProperty("value", "git@example.com:team/project.git");
});

it("显示项目作用域", () => {
  setup(undefined, "project");
  expect(screen.getByText(/克隆到当前项目的代码目录/)).toBeTruthy();
});

it("连接读取失败时仍保留字段并可重试", async () => {
  vi.mocked(api.listGitConnectors).mockRejectedValueOnce(new Error("offline"));
  const { user } = setup();
  expect((await screen.findByRole("alert")).textContent).toContain("无法读取 Git 连接");
  expect(screen.getByRole("combobox", { name: "代码仓库" }).hasAttribute("disabled")).toBe(true);
  await user.click(screen.getByRole("button", { name: "重试读取连接" }));
  await waitFor(() => expect(api.listGitRepositories).toHaveBeenCalledWith("github"));
});

it("结果未知时重试保留请求身份", async () => {
  vi.mocked(api.startChatSessionRepositoryClone).mockRejectedValueOnce(new Error("offline"));
  const { user } = setup();
  await enterURL(user);
  await user.click(screen.getByRole("button", { name: "开始克隆" }));
  await screen.findByRole("alert");
  await user.click(screen.getByRole("button", { name: "开始克隆" }));
  await waitFor(() => expect(api.startChatSessionRepositoryClone).toHaveBeenCalledTimes(2));
  expect(vi.mocked(api.startChatSessionRepositoryClone).mock.calls[0][0].requestId).toBe(vi.mocked(api.startChatSessionRepositoryClone).mock.calls[1][0].requestId);
});


it("自动连接选定仓库后，授权被替换不会切换到新连接", async () => {
  const { user, client } = setup();
  const chooser = await screen.findByRole("combobox", { name: "代码仓库" });
  await waitFor(() => expect(chooser.hasAttribute("disabled")).toBe(false));
  await user.click(chooser);
  await user.click(screen.getByRole("option", { name: "team/project" }));
  await act(async () => {
    client.setQueryData(["git-connectors", "available"], [{ id: "other", name: "Other", enabled: true, provider: "github", baseUrl: "https://example.com", apiBaseUrl: "https://example.com/api", revision: 1 }]);
    client.setQueryData(["user", "git-credentials"], [{ connectorId: "other", configured: true, revision: 1 }]);
  });
  await waitFor(() => expect(screen.getByRole("combobox", { name: "代码仓库" }).hasAttribute("disabled")).toBe(true));
  expect(screen.getByRole("button", { name: "开始克隆" }).hasAttribute("disabled")).toBe(true);
  expect(api.listGitRepositories).not.toHaveBeenCalledWith("other");
});

it("连接刷新失败时缓存不可用于选择或提交，URL 仍可用", async () => {
  const { user, client } = setup();
  const chooser = await screen.findByRole("combobox", { name: "代码仓库" });
  await waitFor(() => expect(chooser.hasAttribute("disabled")).toBe(false));
  await user.click(chooser);
  await user.click(screen.getByRole("option", { name: "team/project" }));
  vi.mocked(api.listGitConnectors).mockRejectedValueOnce(new Error("offline"));
  await act(async () => { await client.refetchQueries({ queryKey: ["git-connectors", "available"] }); });
  expect(await screen.findByRole("alert")).toBeTruthy();
  expect(screen.getByRole("combobox", { name: "Git 连接" }).hasAttribute("disabled")).toBe(true);
  expect(screen.getByRole("combobox", { name: "代码仓库" }).hasAttribute("disabled")).toBe(true);
  expect(screen.getByRole("button", { name: "开始克隆" }).hasAttribute("disabled")).toBe(true);
  await enterURL(user);
  expect(screen.getByRole("button", { name: "开始克隆" }).hasAttribute("disabled")).toBe(false);
});


it("推导目录无效时，连续修正目录保留焦点和完整输入", async () => {
  const { user } = setup();
  await enterURL(user, "https://github.com/team/.fusion.git");
  await rewriteDirectory(user, "project-copy");
  const directory = screen.getByLabelText("目录名（可选）");
  expect(screen.getByLabelText("目录名（可选）")).toHaveProperty("value", "project-copy");
  expect(document.activeElement).toBe(directory);
  expect(screen.getByRole("button", { name: "开始克隆" }).hasAttribute("disabled")).toBe(false);
});


it("重写目录在分支选项折叠后仍可见，草稿保留", async () => {
  const { user } = setup();
  await enterURL(user);
  const toggle = screen.getByRole("button", { name: "克隆选项" });
  await user.click(toggle);
  await rewriteDirectory(user, "project-copy");
  await user.click(toggle);
  expect(screen.getByLabelText("目录名（可选）")).toHaveProperty("value", "project-copy");
  await user.click(toggle);
  expect(screen.getByLabelText("目录名（可选）")).toHaveProperty("value", "project-copy");
});


it("仓库列表刷新失败时禁止提交缓存仓库，URL 模式仍可用", async () => {
  const { user, client } = setup();
  const chooser = await screen.findByRole("combobox", { name: "代码仓库" });
  await waitFor(() => expect(chooser.hasAttribute("disabled")).toBe(false));
  await user.click(chooser);
  await user.click(screen.getByRole("option", { name: "team/project" }));
  vi.mocked(api.listGitRepositories).mockRejectedValueOnce(new Error("offline"));
  await act(async () => { await client.refetchQueries({ queryKey: ["git-repositories", "github"] }); });
  expect((await screen.findByRole("alert")).textContent).toContain("仓库列表读取失败");
  expect(screen.getByRole("combobox", { name: "代码仓库" }).hasAttribute("disabled")).toBe(true);
  expect(screen.getAllByText("team/project").length).toBeGreaterThan(0);
  expect(screen.getByRole("button", { name: "开始克隆" }).hasAttribute("disabled")).toBe(true);
  await enterURL(user);
  expect(screen.getByRole("button", { name: "开始克隆" }).hasAttribute("disabled")).toBe(false);
});
