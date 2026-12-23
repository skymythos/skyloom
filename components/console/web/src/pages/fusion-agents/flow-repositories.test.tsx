// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import * as http from "../../lib/http-api";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { FlowWorkMaterialDialog } from "./flow-work-material-dialog";
import { FusionAgentsRoutes } from "./routes";

beforeAll(() => import("./flow-editor-page"), 30_000);

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn(async () => ({ userId: "member", displayName: "Member", isAdmin: false })));
vi.mock("../../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../../lib/http-api", async original => ({ ...await original<typeof http>(), getCurrentIdentity: mockGetCurrentIdentity, listEnterpriseConnections: vi.fn(async () => []), listGitConnectors: vi.fn(), getUserGitCredentials: vi.fn(), listGitRepositories: vi.fn(), listGitBranches: vi.fn() }));
afterEach(cleanup);
const repositories = ["a", "b"].map(name => ({ connectorId: "github", provider: "github" as const, fullName: `o/${name}`, cloneUrl: `https://github.com/o/${name}.git`, webUrl: `https://github.com/o/${name}`, defaultBranch: name === "a" ? "main" : "trunk", private: true }));
beforeEach(() => {
  vi.clearAllMocks();
  vi.mocked(http.listGitConnectors).mockResolvedValue([{ id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }]);
  vi.mocked(http.getUserGitCredentials).mockResolvedValue([{ connectorId: "github", configured: true, revision: 1 }]);
  vi.mocked(http.listGitRepositories).mockResolvedValue(repositories);
  vi.mocked(http.listGitBranches).mockResolvedValue([{ name: "main", protected: true }, { name: "develop", protected: false }, { name: "trunk", protected: false }]);
});

function mount(api: MockFusionAgentsApi, id: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[`/w/w1/agents/flows/${id}`]}><Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes></MemoryRouter></QueryClientProvider>);
}

async function openDialog(user: ReturnType<typeof userEvent.setup>, name: string) {
  const trigger = await screen.findByRole("button", { name }) as HTMLButtonElement;
  await waitFor(() => expect(trigger.disabled).toBe(false));
  await user.click(trigger);
  return within(await screen.findByRole("dialog"));
}

async function chooseRepository(user: ReturnType<typeof userEvent.setup>, dialog: ReturnType<typeof within>, name: RegExp) {
  const trigger = dialog.getByRole("combobox", { name: "仓库" }) as HTMLButtonElement;
  await waitFor(() => expect(trigger.disabled).toBe(false));
  await user.click(trigger);
  await user.click(await screen.findByRole("option", { name }));
}

it("默认空态说明用途，只提供一个添加入口", async () => {
  mount(new MockFusionAgentsApi({ stepMs: 0 }), "daily-release");
  const heading = await screen.findByRole("heading", { name: /工作资料/ });
  expect(heading.textContent).toContain("工作资料（可选）");
  expect(screen.getByText("提供 Agent 工作时需要的代码、工程规范和参考文档。")).toBeTruthy();
  expect(screen.getByText("尚未添加工作资料。可以添加一个或多个 Git 仓库，也可以留空。")).toBeTruthy();
  const add = screen.getByRole("button", { name: "添加 Git 仓库" }) as HTMLButtonElement;
  await waitFor(() => expect(add.disabled).toBe(false));
  expect(screen.queryByText("代码仓库（可选）")).toBeNull();
});

it("添加和取消都在对话框中完成，只有确认才更新流程", async () => {
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  mount(api, "daily-release");
  const user = userEvent.setup();
  const add = await screen.findByRole("button", { name: "添加 Git 仓库" }) as HTMLButtonElement;
  await waitFor(() => expect(add.disabled).toBe(false));

  let dialog = await openDialog(user, "添加 Git 仓库");
  await chooseRepository(user, dialog, /o\/a/);
  await waitFor(() => expect((dialog.getByRole("button", { name: "添加资料" }) as HTMLButtonElement).disabled).toBe(false));
  await user.click(dialog.getByRole("button", { name: "取消" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect((await api.getFlow("daily-release")).repositories).toBeUndefined();
  await waitFor(() => expect(document.activeElement).toBe(add));

  dialog = await openDialog(user, "添加 Git 仓库");
  await chooseRepository(user, dialog, /o\/a/);
  await waitFor(() => expect((dialog.getByRole("button", { name: "添加资料" }) as HTMLButtonElement).disabled).toBe(false));
  await user.click(dialog.getByRole("button", { name: "添加资料" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect((await api.getFlow("daily-release")).repositories).toBeUndefined();
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => expect((await api.getFlow("daily-release")).repositories).toEqual([{ connectorId: "github", url: "https://github.com/o/a.git", baseBranch: "main" }]));
});

it("从账号可访问目录直接选择事件仓库并保存工作资料，已有绑定不重复添加", async () => {
  const [connector] = await http.listGitConnectors();
  vi.mocked(http.listGitConnectors).mockResolvedValue([connector, { ...connector, id: "other", name: "Other GitHub" }]);
  vi.mocked(http.getUserGitCredentials).mockResolvedValue(["github", "other"].map(connectorId => ({ connectorId, configured: true, revision: 1 })));
  vi.mocked(http.listGitRepositories).mockImplementation(async id => id === "other" ? [{ ...repositories[0], connectorId: "other", fullName: "foreign/repo", cloneUrl: "https://github.com/foreign/repo.git" }] : repositories);
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  api.listEventConnectors = async () => [{ id: "github", name: "GitHub", provider: "github", ready: true }];
  const initial = await api.getFlow("daily-release");
  const preserved = { connectorId: "other", url: "https://github.com/other/keep.git", baseBranch: "trunk", write: true };
  const trigger = { kind: "event" as const, connectorId: "github", eventTypes: ["github.push"], subject: "", filters: { branch: "main", label: "urgent" } };
  await api.saveFlow({ ...initial, repositories: [preserved], trigger }, { draftOnly: true });
  mount(api, initial.id);
  const user = userEvent.setup();
  const section = within(await screen.findByRole("region", { name: "Connector 事件" }));
  const select = await section.findByRole("combobox", { name: "工作资料仓库" }) as HTMLButtonElement;
  await waitFor(() => expect(select.disabled).toBe(false));
  await user.click(select);
  expect(screen.queryByRole("option", { name: /foreign\/repo/ })).toBeNull();
  await user.keyboard("{Escape}");
  await waitFor(() => expect(document.activeElement).toBe(select));
  expect((await api.getFlow(initial.id)).repositories).toEqual([preserved]);
  expect((await api.getFlow(initial.id)).trigger).toEqual(trigger);
  await user.click(select);
  await user.keyboard("o/a");
  await user.click(await screen.findByRole("option", { name: "o/a" }));
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => {
    const saved = await api.getFlow(initial.id);
    expect(saved.repositories).toEqual([preserved, { connectorId: "github", url: "https://github.com/o/a.git", baseBranch: "main" }]);
    expect(saved.trigger).toEqual({ ...trigger, subject: "o/a" });
  });
  expect(screen.getByRole("region", { name: "工作资料" }).textContent).toContain("o/a");
  expect(section.queryByRole("button", { name: "添加 Git 仓库" })).toBeNull();
  await user.click(select);
  await user.click(await screen.findByRole("option", { name: "o/a" }));
  await waitFor(() => expect(document.activeElement).toBe(select));
  expect((await api.getFlow(initial.id)).repositories).toHaveLength(2);
});

it("编辑保留既有 write 标记并更新分支，移除后流程不再包含仓库", async () => {
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  const initial = await api.getFlow("daily-release");
  await api.saveFlow({ ...initial, repositories: [{ connectorId: "github", url: "https://github.com/o/a.git", baseBranch: "main", write: true }] });
  mount(api, initial.id);
  const user = userEvent.setup();
  expect(await screen.findByText("分支：main")).toBeTruthy();
  const edit = await screen.findByRole("button", { name: "编辑资料 o/a" }) as HTMLButtonElement;
  await user.click(edit);
  const dialog = within(await screen.findByRole("dialog"));
  const branch = dialog.getByRole("combobox", { name: "基线分支" });
  await waitFor(() => expect(branch.textContent).toContain("main"));
  await user.click(branch);
  await user.click(await screen.findByRole("option", { name: /develop/ }));
  const save = dialog.getByRole("button", { name: "保存资料" }) as HTMLButtonElement;
  await waitFor(() => expect(save.disabled).toBe(false));
  await user.click(save);
  expect(screen.getByText("分支：develop")).toBeTruthy();
  await waitFor(() => expect(document.activeElement).toBe(edit));
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => expect((await api.getFlow(initial.id)).repositories).toEqual([{ connectorId: "github", url: "https://github.com/o/a.git", baseBranch: "develop", write: true }]));

  await user.click(screen.getByRole("button", { name: "移除资料 o/a" }));
  expect(screen.getByText("尚未添加工作资料。可以添加一个或多个 Git 仓库，也可以留空。")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => expect((await api.getFlow(initial.id)).repositories).toEqual([]));
});

it("目录读取失败时保留对话框，可从重试入口恢复", async () => {
  vi.mocked(http.listGitRepositories).mockRejectedValueOnce(new Error("offline"));
  mount(new MockFusionAgentsApi({ stepMs: 0 }), "daily-release");
  const user = userEvent.setup();
  const add = await screen.findByRole("button", { name: "添加 Git 仓库" }) as HTMLButtonElement;
  await waitFor(() => expect(add.disabled).toBe(false));
  const dialog = await openDialog(user, "添加 Git 仓库");
  expect((await dialog.findByRole("alert")).textContent).toContain("工作资料目录读取失败。");
  await user.click(dialog.getByRole("button", { name: "重试资料目录" }));
  await waitFor(() => expect(dialog.queryByText("工作资料目录读取失败。")).toBeNull());
  await chooseRepository(user, dialog, /o\/b/);
  expect(dialog.getByRole("combobox", { name: "仓库" }).textContent).toContain("o/b");
});

it("分支读取失败时保留已选仓库，刷新后仍可保存原分支", async () => {
  vi.mocked(http.listGitBranches).mockRejectedValueOnce(new Error("offline"));
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  const initial = await api.getFlow("daily-release");
  await api.saveFlow({ ...initial, repositories: [{ connectorId: "github", url: "https://github.com/o/a.git", baseBranch: "develop" }] });
  mount(api, initial.id);
  const user = userEvent.setup();
  const dialog = await openDialog(user, "编辑资料 o/a");
  expect((await dialog.findByRole("alert")).textContent).toContain("分支读取失败。");
  const save = dialog.getByRole("button", { name: "保存资料" }) as HTMLButtonElement;
  expect(save.disabled).toBe(true);
  await user.click(dialog.getByRole("button", { name: "重试分支" }));
  await waitFor(() => expect(save.disabled).toBe(false));
  await user.click(save);
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(async () => expect((await api.getFlow(initial.id)).repositories).toEqual([{ connectorId: "github", url: "https://github.com/o/a.git", baseBranch: "develop" }]));
});

it("重复的仓库分支和不可用的旧绑定都禁用保存并保留原值", async () => {
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  const initial = await api.getFlow("daily-release");
  const saved = [{ connectorId: "github", url: "https://github.com/o/a.git", baseBranch: "main" }, { connectorId: "github", url: "https://github.com/o/gone.git", baseBranch: "trunk" }];
  await api.saveFlow({ ...initial, repositories: saved });
  mount(api, initial.id);
  const user = userEvent.setup();
  expect(await screen.findByText("已不可用")).toBeTruthy();

  let dialog = await openDialog(user, "添加 Git 仓库");
  await chooseRepository(user, dialog, /o\/a/);
  expect(await dialog.findByText("这个仓库和分支已添加，请选择其他仓库或分支。")).toBeTruthy();
  expect((dialog.getByRole("button", { name: "添加资料" }) as HTMLButtonElement).disabled).toBe(true);
  await user.click(dialog.getByRole("button", { name: "取消" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  dialog = await openDialog(user, "编辑资料 o/gone");
  expect((await dialog.findByRole("alert")).textContent).toContain("这个仓库已不可用，请重新选择仓库和分支。");
  expect(dialog.getByText("https://github.com/o/gone.git")).toBeTruthy();
  expect((dialog.getByRole("button", { name: "保存资料" }) as HTMLButtonElement).disabled).toBe(true);
  await user.click(dialog.getByRole("button", { name: "取消" }));
  await waitFor(async () => expect((await api.getFlow(initial.id)).repositories).toEqual(saved));
});

it("旧绑定未写分支时按仓库默认分支识别重复并禁用保存", async () => {
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  const initial = await api.getFlow("daily-release");
  await api.saveFlow({ ...initial, repositories: [{ connectorId: "github", url: "https://github.com/o/a.git" }] });
  mount(api, initial.id);
  const user = userEvent.setup();
  const dialog = await openDialog(user, "添加 Git 仓库");
  await chooseRepository(user, dialog, /o\/a/);
  expect(await dialog.findByText("这个仓库和分支已添加，请选择其他仓库或分支。")).toBeTruthy();
  expect((dialog.getByRole("button", { name: "添加资料" }) as HTMLButtonElement).disabled).toBe(true);
});

it("目录读取失败时即使缓存了已选仓库也禁用确认", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const repository = { connectorId: "github", url: "https://github.com/o/a.git", baseBranch: "main" };
  render(<QueryClientProvider client={client}>
    <FlowWorkMaterialDialog editing={{ index: 0, repository }} repositories={[repository]} fallbackFocusRef={{ current: null }} onSave={vi.fn()} onClose={vi.fn()}
      available={[{ id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }]}
      catalog={{ repositories: [{ connectorId: "github", provider: "github", fullName: "o/a", cloneUrl: "https://github.com/o/a.git", webUrl: "https://github.com/o/a", defaultBranch: "main", private: true }], isLoading: false, isFetching: false, isError: true, refetch: vi.fn() }}
      loading={false} failed={false} ready={false} retry={vi.fn()} />
  </QueryClientProvider>);
  const dialog = within(await screen.findByRole("dialog"));
  expect(dialog.getByRole("alert").textContent).toContain("工作资料目录读取失败。");
  expect((dialog.getByRole("button", { name: "保存资料" }) as HTMLButtonElement).disabled).toBe(true);
});

it("GitHub 连接地址带 .git 时不会被当作官方主机放行", async () => {
  vi.mocked(http.listGitConnectors).mockResolvedValue([{ id: "github", name: "GitHub", provider: "github", baseUrl: "https://github.com.git", apiBaseUrl: "https://api.github.com", enabled: true, revision: 1 }]);
  mount(new MockFusionAgentsApi({ stepMs: 0 }), "daily-release");
  expect(await screen.findByText("如需添加工作资料，请先配置代码连接；也可留空。")).toBeTruthy();
  const add = screen.getByRole("button", { name: "添加 Git 仓库" }) as HTMLButtonElement;
  await waitFor(() => expect(add.disabled).toBe(true));
  expect(http.listGitRepositories).not.toHaveBeenCalled();
});

it("没有可用代码连接时说明原因并禁用添加入口", async () => {
  vi.mocked(http.getUserGitCredentials).mockResolvedValue([]);
  mount(new MockFusionAgentsApi({ stepMs: 0 }), "daily-release");
  expect(await screen.findByText("如需添加工作资料，请先配置代码连接；也可留空。")).toBeTruthy();
  const add = screen.getByRole("button", { name: "添加 Git 仓库" }) as HTMLButtonElement;
  await waitFor(() => expect(add.disabled).toBe(true));
});

it("达到 32 个仓库后禁用添加入口并说明上限", async () => {
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  const initial = await api.getFlow("daily-release");
  await api.saveFlow({ ...initial, repositories: Array.from({ length: 32 }, (_, index) => ({ connectorId: "github", url: `https://github.com/o/repo-${index}.git`, baseBranch: "main" })) });
  mount(api, initial.id);
  expect(await screen.findByText("最多添加 32 个仓库。")).toBeTruthy();
  const add = screen.getByRole("button", { name: "添加 Git 仓库" }) as HTMLButtonElement;
  await waitFor(() => expect(add.disabled).toBe(true));
});
