// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import github from "../assets/connectors/github.svg";
import gitlab from "../assets/connectors/gitlab.svg";
import * as api from "../lib/http-api";
import { GitRepositoriesEditor, GitRepositoriesSummary, type GitRepositoryDraft } from "./git-repositories-editor";
import { Dialog } from "./ui/dialog";

vi.mock("../lib/http-api", async original => ({ ...await original<typeof api>(), listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listWorkspaceConnectorDefinitions: vi.fn(), listGitRepositories: vi.fn(), beginGitAuthorization: vi.fn(), deleteUserGitCredential: vi.fn() }));
afterEach(() => { cleanup(); vi.restoreAllMocks(); });
const connectors = [
  { id: "github", name: "自托管 A", provider: "github", baseUrl: "https://github.test", enabled: true, revision: 1 },
  { id: "gitlab", name: "公司 Git", provider: "gitlab", baseUrl: "https://git.test/platform", enabled: true, revision: 1 },
];
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(api.listGitConnectors).mockResolvedValue(connectors as never);
  vi.mocked(api.getUserGitCredentials).mockResolvedValue(connectors.map(item => ({ connectorId: item.id, configured: true, revision: 3 })));
  vi.mocked(api.listWorkspaceConnectorDefinitions).mockResolvedValue([]);
  vi.mocked(api.listGitRepositories).mockResolvedValue([{ connectorId: "github", provider: "github", fullName: "org/frontend", cloneUrl: "https://github.test/org/frontend.git" }] as never);
  vi.mocked(api.beginGitAuthorization).mockResolvedValue({ authorizationUrl: "https://git.test/oauth", expiresAt: "2099-01-01" });
});
function mount(initial: GitRepositoryDraft[] = [], onValidityChange = vi.fn()) {
  function Parent() {
    const [value, setValue] = useState(initial);
    return <Dialog open title="创建会话" onClose={vi.fn()}><GitRepositoriesEditor workspaceId="w" userId="u" value={value} onChange={setValue} onValidityChange={onValidityChange} /><output aria-label="草稿">{JSON.stringify(value)}</output></Dialog>;
  }
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter><Parent /></MemoryRouter></QueryClientProvider>);
  return client;
}
async function addRepository() {
  const add = screen.getByRole("button", { name: "添加仓库" });
  await waitFor(() => expect(add.hasAttribute("disabled")).toBe(false)); fireEvent.click(add);
  return screen.findByRole("combobox", { name: "仓库 1" });
}
it("绑定摘要显示实际克隆目录别名而不改写仓库身份", async () => {
  const client = new QueryClient();
  render(<QueryClientProvider client={client}><GitRepositoriesSummary workspaceId="w" userId="u" bindings={[{ connectorId: "github", repositoryUrl: "https://github.test/Owner/.github.git", fullName: "Owner/.github", directoryName: "MyConfig", directory: "repo-0123456789abcdef/MyConfig" }]} /></QueryClientProvider>);
  expect(await screen.findByText("克隆目录：MyConfig")).toBeTruthy(); expect(screen.getByText("Owner/.github")).toBeTruthy();
});

it("读取连接期间显示加载状态而不是成功空态，完成后恢复可选说明", async () => {
  let finish!: (value: Awaited<ReturnType<typeof api.getUserGitCredentials>>) => void;
  vi.mocked(api.getUserGitCredentials).mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
  mount();
  const editor = within(screen.getByRole("region", { name: "代码仓库（可选）" }));
  expect(editor.getByRole("status").textContent).toBe("正在读取代码连接…");
  expect(screen.queryByText("按需添加一个或多个仓库，也可留空。")).toBeNull();
  expect(screen.getByRole("button", { name: "添加仓库" }).hasAttribute("disabled")).toBe(true);
  await act(async () => finish([{ connectorId: "github", configured: true, revision: 3 }]));
  await screen.findByText("按需添加一个或多个仓库，也可留空。");
  expect(editor.queryByRole("status")).toBeNull();
});

it("0..N仓库可选，单行30/70字段及provider真实SVG，移除后有效", async () => {
  const valid = vi.fn(); mount([], valid);
  await waitFor(() => expect(valid).toHaveBeenLastCalledWith(true));
  const input = await addRepository();
  expect(input.closest('[class*="grid-cols-"]')?.className).toContain("grid-cols-[minmax(0,3fr)_minmax(0,7fr)]");
  expect(input.closest('[cmdk-root]')?.parentElement?.className).toContain("content-start");
  expect(document.querySelector('img[data-provider="github"]')?.getAttribute("src")).toBe(github);
  await waitFor(() => expect(valid).toHaveBeenLastCalledWith(false));
  fireEvent.click(screen.getByRole("button", { name: "移除仓库 1" }));
  await waitFor(() => expect(valid).toHaveBeenLastCalledWith(true));
});
it("搜索选择回填cloneURL，正常搜索不提前显示错误", async () => {
  const user = userEvent.setup(); const valid = vi.fn(); mount([], valid);
  const input = await addRepository();
  await user.click(input); await user.type(input, "front");
  expect(screen.queryByRole("alert")).toBeNull();
  await user.click(await screen.findByRole("option", { name: /org\/frontend/ }));
  expect((input as HTMLInputElement).value).toBe("https://github.test/org/frontend.git");
  await waitFor(() => expect(valid).toHaveBeenLastCalledWith(true));
});
it("完整URL支持GitLab多级组；更换连接清仓库并切换provider标识", async () => {
  const user = userEvent.setup(); const valid = vi.fn(); mount([], valid);
  await addRepository();
  await user.click(screen.getByRole("combobox", { name: "代码连接 1" }));
  await user.click(screen.getByRole("option", { name: "公司 Git" }));
  expect((screen.getByRole("combobox", { name: "仓库 1" }) as HTMLInputElement).value).toBe("");
  expect(document.querySelector('img[data-provider="gitlab"]')?.getAttribute("src")).toBe(gitlab);
  const input = screen.getByRole("combobox", { name: "仓库 1" });
  await user.click(input); await user.type(input, "ssh://git@git.test/platform/group/sub/repo.git");
  await user.keyboard("{Tab}");
  await waitFor(() => expect(valid).toHaveBeenLastCalledWith(true));
});
it("错误关联到字段且阻止提交；https/ssh/.git等价地址去重", async () => {
  const valid = vi.fn(); mount([{ id: "a", connectorId: "github", repository: "https://github.test/org/repo.git" }, { id: "b", connectorId: "github", repository: "git@github.test:org/repo" }], valid);
  await screen.findAllByText("此仓库已在列表中。");
  expect(screen.getAllByRole("alert")).toHaveLength(2);
  const input = screen.getByRole("combobox", { name: "仓库 1" });
  expect(input.getAttribute("aria-invalid")).toBe("true");
  expect(document.getElementById(input.getAttribute("aria-describedby")!)?.textContent).toBe("此仓库已在列表中。");
  await waitFor(() => expect(valid).toHaveBeenLastCalledWith(false));
});
it("目录失效或隐藏禁用不让草稿换目标，未知状态不能写凭据", async () => {
  const valid = vi.fn(); const client = mount([{ id: "a", connectorId: "github", repository: "https://github.test/org/repo" }], valid);
  await waitFor(() => expect(valid).toHaveBeenLastCalledWith(true));
  await act(async () => client.setQueryData(["governance", "w", "connectors"], [{ id: "git-github", exposed: false }]));
  await waitFor(() => expect(valid).toHaveBeenLastCalledWith(false));
  expect((screen.getByRole("combobox", { name: "仓库 1" }) as HTMLInputElement).value).toBe("https://github.test/org/repo");
  expect(screen.getByRole("combobox", { name: "仓库 1" }).hasAttribute("disabled")).toBe(true);
});
it("未配置凭据就地嵌套真实Dialog，Escape只关闭内层并恢复按钮焦点", async () => {
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([]);
  const user = userEvent.setup(); mount([{ id: "a", connectorId: "github", repository: "https://github.test/org/repo" }]);
  const configure = await screen.findByRole("button", { name: "配置凭据" });
  await user.click(configure);
  const inner = await screen.findByRole("dialog", { name: "自托管 A" });
  expect(inner.closest('[data-slot="dialog-positioner"]')?.className).toContain("z-[130]");
  expect(within(inner).queryByLabelText("访问令牌")).toBeNull();
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "自托管 A" })).toBeNull());
  expect(screen.getByRole("dialog", { name: "创建会话" })).toBeTruthy();
  await waitFor(() => expect(document.activeElement).toBe(configure));
  expect((screen.getByRole("combobox", { name: "仓库 1" }) as HTMLInputElement).value).toBe("https://github.test/org/repo");
  await user.click(configure); expect(screen.queryByLabelText("访问令牌")).toBeNull();
});
it("授权窗口关闭后回读用户状态，父仓库草稿保留且变为有效", async () => {
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: false, revision: 3 }]);
  const popup = { closed: false, location: { href: "" }, close: vi.fn(), focus: vi.fn() };
  vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
  const user = userEvent.setup(); const valid = vi.fn(); mount([{ id: "a", connectorId: "github", repository: "https://github.test/org/repo" }], valid);
  await user.click(await screen.findByRole("button", { name: "配置凭据" }));
  await user.click(await screen.findByRole("button", { name: "前往授权" }));
  await waitFor(() => expect(api.beginGitAuthorization).toHaveBeenCalledWith({ connectorId: "github", returnTo: "/w/w/connectors?connector=git%3Agithub&authorizationReturn=1" }));
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 4 }]);
  popup.closed = true;
  await waitFor(() => expect(valid).toHaveBeenLastCalledWith(true));
  expect(screen.getByLabelText("草稿").textContent).toContain("https://github.test/org/repo");
});
it("Tooltip通过Portal同时支持hover与键盘focus，使用真实host与安装路径", async () => {
  const user = userEvent.setup(); mount([{ id: "a", connectorId: "gitlab", repository: "" }]);
  const trigger = await screen.findByRole("button", { name: "支持的仓库地址格式" });
  await user.hover(trigger);
  let tooltip = await screen.findByRole("tooltip");
  expect(tooltip.textContent).toContain("https://git.test/platform/group/repository.git");
  expect(tooltip.textContent).toContain("git@git.test:platform/group/repository.git");
  expect(tooltip.textContent).toContain("ssh://git@git.test/platform/group/repository");
  expect(screen.getByRole("dialog", { name: "创建会话" }).contains(tooltip)).toBe(false);
  fireEvent.pointerLeave(trigger); fireEvent.blur(trigger);
  trigger.focus(); tooltip = await screen.findByRole("tooltip"); expect(tooltip.textContent).toContain(".git 可省略");
});
it("历史绑定摘要保留已删除连接与原始URL，显示不可用", async () => {
  const client = new QueryClient();
  render(<QueryClientProvider client={client}><GitRepositoriesSummary workspaceId="w" userId="u" bindings={[{ connectorId: "removed", repositoryUrl: "https://old.test/team/repo.git", fullName: "team/repo" }]} /></QueryClientProvider>);
  expect(await screen.findByText("连接不可用")).toBeTruthy();
  expect(screen.getByText("team/repo")).toBeTruthy(); expect(screen.getByText("https://old.test/team/repo.git")).toBeTruthy();
});
it("未配置连接不在候选中；授权回读后成为可选服务", async () => {
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([{ connectorId: "gitlab", configured: true, revision: 3 }]);
  const popup = { closed: false, location: { href: "" }, close: vi.fn(), focus: vi.fn() };
  vi.spyOn(window, "open").mockReturnValue(popup as unknown as Window);
  const user = userEvent.setup(); mount(); await addRepository();
  await user.click(screen.getByRole("combobox", { name: "代码连接 1" }));
  expect(screen.queryByRole("option", { name: "自托管 A" })).toBeNull();
  await user.keyboard("{Escape}"); await user.click(screen.getByRole("button", { name: "配置连接" }));
  await user.click(within(await screen.findByRole("dialog", { name: "自托管 A" })).getByRole("button", { name: "前往授权" }));
  await waitFor(() => expect(popup.location.href).toBe("https://git.test/oauth"));
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 4 }, { connectorId: "gitlab", configured: true, revision: 3 }]);
  popup.closed = true;
  await waitFor(() => expect(api.getUserGitCredentials).toHaveBeenCalledTimes(2));
  await user.click(screen.getByRole("button", { name: "取消" }));
  await user.click(screen.getByRole("combobox", { name: "代码连接 1" }));
  expect(await screen.findByRole("option", { name: "自托管 A" })).toBeTruthy();
});
it("所有连接均未配置时可切换目标，取消恢复焦点", async () => {
  vi.mocked(api.getUserGitCredentials).mockResolvedValue([]);
  vi.spyOn(window, "open").mockReturnValue(null);
  const user = userEvent.setup(); mount();
  const configure = screen.getByRole("button", { name: "配置连接" });
  await waitFor(() => expect(configure.hasAttribute("disabled")).toBe(false));
  expect(screen.getByRole("button", { name: "添加仓库" }).hasAttribute("disabled")).toBe(true);
  await user.click(configure);
  await user.click(await screen.findByRole("combobox", { name: "选择连接" }));
  await user.click(screen.getByRole("option", { name: "公司 Git" }));
  expect(screen.queryByLabelText("访问令牌")).toBeNull();
  await user.click(await screen.findByRole("button", { name: "前往授权" }));
  await waitFor(() => expect(api.beginGitAuthorization).toHaveBeenCalledWith({ connectorId: "gitlab", returnTo: "/w/w/connectors?connector=git%3Agitlab&authorizationReturn=1" }));
  await user.click(screen.getByRole("button", { name: "取消" }));
  await waitFor(() => expect(document.activeElement).toBe(configure));
});
it("目录失败可重试；凭据未知不当成未配置，也不允许输入和提交", async () => {
  vi.mocked(api.listGitConnectors).mockRejectedValueOnce(new Error("offline"));
  const user = userEvent.setup(); const valid = vi.fn(); mount([{ id: "a", connectorId: "github", repository: "https://github.test/org/repo" }], valid);
  await screen.findByText("代码连接状态读取失败，请刷新重试。");
  await user.click(screen.getByRole("button", { name: "重试" }));
  await waitFor(() => expect(valid).toHaveBeenLastCalledWith(true));
  vi.mocked(api.getUserGitCredentials).mockRejectedValueOnce(new Error("offline"));
  cleanup(); mount([{ id: "a", connectorId: "github", repository: "https://github.test/org/repo" }], valid);
  await screen.findByText("连接状态未知，请刷新后再试。");
  expect(screen.getByRole("combobox", { name: "仓库 1" }).hasAttribute("disabled")).toBe(true);
  expect(screen.getByRole("button", { name: "配置凭据" }).hasAttribute("disabled")).toBe(true);
  await waitFor(() => expect(valid).toHaveBeenLastCalledWith(false));
});
it("空目录与禁用服务不提供候选，空绑定摘要不制造空列表", async () => {
  vi.mocked(api.listGitConnectors).mockResolvedValue(connectors.map(item => ({ ...item, enabled: false })) as never);
  mount(); await screen.findByText("暂无可用代码连接，请联系管理员。");
  expect(screen.getByRole("button", { name: "配置连接" }).hasAttribute("disabled")).toBe(true);
  cleanup(); const client = new QueryClient();
  render(<QueryClientProvider client={client}><GitRepositoriesSummary workspaceId="w" userId="u" bindings={[]} /></QueryClientProvider>);
  expect(screen.queryByRole("list")).toBeNull();
});
it("字段格式错误在失焦后关联显示，修正地址恢复有效；列表失败仍支持URL", async () => {
  vi.mocked(api.listGitRepositories).mockRejectedValue(new Error("offline"));
  const user = userEvent.setup(); const valid = vi.fn(); mount([], valid);
  const input = await addRepository(); await user.type(input, "front");
  expect(screen.queryByText("请输入完整的 HTTPS、SSH 或 git@ 仓库地址。")).toBeNull();
  await user.keyboard("{Tab}");
  expect(await screen.findByText("请输入完整的 HTTPS、SSH 或 git@ 仓库地址。")).toBeTruthy();
  await user.clear(input); await user.type(input, "https://github.test/org/repo"); await user.keyboard("{Tab}");
  await waitFor(() => expect(valid).toHaveBeenLastCalledWith(true));
  expect(screen.queryByText("请输入完整的 HTTPS、SSH 或 git@ 仓库地址。")).toBeNull();
  expect(screen.getByText("仓库列表读取失败，仍可输入完整 URL。")).toBeTruthy();
});
it("已配置历史摘要显示真实连接与当前状态，不请求非Git目录", async () => {
  const client = new QueryClient();
  render(<QueryClientProvider client={client}><GitRepositoriesSummary workspaceId="w" userId="u" bindings={[{ connectorId: "gitlab", repositoryUrl: "https://git.test/platform/group/sub/repo", fullName: "group/sub/repo" }]} /></QueryClientProvider>);
  expect(await screen.findByText("公司 Git")).toBeTruthy(); expect(screen.getByText("已连接")).toBeTruthy();
  expect(screen.getByText("group/sub/repo")).toBeTruthy();
});
