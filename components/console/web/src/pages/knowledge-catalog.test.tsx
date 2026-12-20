// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import * as api from "../lib/http-api";
import type { ManagedKnowledgeBase } from "../lib/types";
import { KnowledgeHomePage } from "./knowledge-page";

vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", async () => {
  const actual = await vi.importActual<typeof import("../lib/http-api")>("../lib/http-api");
  return { ...actual, getCurrentIdentity: vi.fn(), listWorkspaceKnowledgeBases: vi.fn(), listAccessibleKnowledgeBases: vi.fn(), listWorkspaceResourceStates: vi.fn(), saveWorkspaceResourceState: vi.fn() };
});

const base: ManagedKnowledgeBase = { id: "kb-a", organizationId: "org", ownerWorkspaceId: "ws", scope: "workspace", name: "运行手册", description: "恢复服务", status: "active", revision: 1, createdBy: "owner", createdAt: "2026-09-20T00:00:00Z", updatedAt: "2026-09-21T00:00:00Z" };

function NavigationProbe() {
  const location = useLocation();
  const navigate = useNavigate();
  return <><output data-testid="catalog-path">{location.pathname}</output><output data-testid="catalog-search">{location.search}</output><button onClick={() => navigate(-1)}>返回</button><button onClick={() => navigate(1)}>前进</button></>;
}

function renderCatalog(route = "/w/ws/knowledge") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={[route]}><Routes><Route path="/w/:workspaceId/knowledge" element={<KnowledgeHomePage />} /><Route path="/w/:workspaceId/knowledge/search" element={<output data-testid="retrieval-page">retrieval</output>} /></Routes><NavigationProbe /></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
}

beforeEach(() => {
  vi.resetAllMocks();
  window.localStorage.setItem("fusion-language", "zh-CN");
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "owner", displayName: "Owner", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_admin" }] });
  vi.mocked(api.listWorkspaceKnowledgeBases).mockResolvedValue([base]);
  vi.mocked(api.listAccessibleKnowledgeBases).mockResolvedValue([base]);
  vi.mocked(api.listWorkspaceResourceStates).mockResolvedValue([]);
});

afterEach(() => { cleanup(); vi.restoreAllMocks(); });

it("uses the same table for all and scoped catalogs and filters real results", async () => {
  const view = renderCatalog();
  expect(await screen.findByRole("table")).toBeTruthy();
  expect(screen.getByRole("link", { name: "运行手册" })).toBeTruthy();
  fireEvent.change(screen.getByRole("textbox", { name: "搜索知识库" }), { target: { value: "不匹配" } });
  expect(screen.queryByRole("table")).toBeNull();
  expect(screen.getByText("没有匹配的知识库，调整搜索条件后重试。")).toBeTruthy();
  view.unmount();
  renderCatalog("/w/ws/knowledge?view=workspace");
  expect(await screen.findByRole("table")).toBeTruthy();
  expect(screen.queryByRole("article")).toBeNull();
});

it("shows a failed catalog query with an actionable retry", async () => {
  vi.mocked(api.listAccessibleKnowledgeBases).mockRejectedValueOnce(new Error("connection failed")).mockResolvedValueOnce([base]);
  renderCatalog();
  expect(await screen.findByRole("alert")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "重试" }));
  await waitFor(() => expect(screen.getByRole("table")).toBeTruthy());
});

it.each(["mine", "workspace", "shared", "public", "recent", "favorites"])(
  "%s keeps one page heading above a single catalog toolbar",
  async (view) => {
    renderCatalog(`/w/ws/knowledge?view=${view}`);
    expect(await screen.findByRole("textbox", { name: "搜索知识库" })).toBeTruthy();
    expect(screen.getAllByRole("heading")).toHaveLength(1);
    expect(screen.getByRole("heading", { level: 1 })).toBeTruthy();
    expect(screen.queryByText(/^(SELF|Self|WORKSPACE OWNED|Workspace owned|SHARED ACCESS|Shared access|ORG PUBLIC|Org public|PERSONAL|Personal)$/)).toBeNull();
    fireEvent.change(screen.getByRole("textbox", { name: "搜索知识库" }), { target: { value: "不匹配" } });
    await screen.findByText("0 个知识库");
    expect(screen.getByText("没有匹配的知识库，调整搜索条件后重试。")).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "清除筛选" })).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "清除筛选" }));
    expect((screen.getByRole("textbox", { name: "搜索知识库" }) as HTMLInputElement).value).toBe("");
  },
);


it("restores workspace groups and full filter snapshots through history", async () => {
  vi.mocked(api.listAccessibleKnowledgeBases).mockResolvedValue([base, { ...base, id: "kb-shared", ownerWorkspaceId: "other", name: "共享运行手册" }]);
  renderCatalog("/w/ws/knowledge?view=workspace&keep=1&q=运行&category=team");
  await screen.findByRole("table");
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "其他工作区分享" }));
  expect(decodeURIComponent(screen.getByTestId("catalog-search").textContent ?? "")).toBe("?view=workspace&keep=1&q=运行&group=shared");
  expect(screen.getByRole("link", { name: "共享运行手册" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "运行手册" })).toBeNull();
  fireEvent.change(screen.getByRole("textbox", { name: "搜索知识库" }), { target: { value: "共享" } });
  await waitFor(() => expect(new URLSearchParams(screen.getByTestId("catalog-search").textContent ?? "").get("q")).toBe("共享"));
  await user.click(screen.getByRole("button", { name: "返回" }));
  expect(screen.getByRole("tab", { name: "自有" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getByRole("link", { name: "运行手册" })).toBeTruthy();
  expect(screen.getByRole("textbox", { name: "搜索知识库" })).toHaveProperty("value", "运行");
  await user.click(screen.getByRole("button", { name: "前进" }));
  expect(screen.getByRole("tab", { name: "其他工作区分享" }).getAttribute("aria-selected")).toBe("true");
  expect(screen.getByRole("textbox", { name: "搜索知识库" })).toHaveProperty("value", "共享");
  expect(screen.getByRole("link", { name: "共享运行手册" })).toBeTruthy();
  expect(api.listAccessibleKnowledgeBases).toHaveBeenCalledTimes(1);
  expect(api.listAccessibleKnowledgeBases).toHaveBeenCalledWith("ws");
});

it.each([
  ["/w/ws/knowledge?view=workspace", ["运行手册"]],
  ["/w/ws/knowledge?view=workspace&group=shared", ["外部团队手册"]],
  ["/w/ws/knowledge?view=public", ["公开规范", "本区公开规范"]],
  ["/w/ws/knowledge?category=personal", ["个人手册"]],
])("%s only shows its authorized knowledge group", async (route, names) => {
  const personal = { ...base, id: "self", scope: "self" as const, ownerSubjectId: "owner", name: "个人手册" };
  const foreignSelf = { ...personal, id: "foreign-self", ownerWorkspaceId: "other", name: "外区私人资料" };
  const otherSelf = { ...personal, id: "other-self", ownerSubjectId: "someone", name: "他人私人资料" };
  const localPublic = { ...base, id: "local-public", scope: "public" as const, name: "本区公开规范" };
  const shared = { ...base, id: "shared", ownerWorkspaceId: "other", name: "外部团队手册" };
  const publicBase = { ...shared, id: "public", scope: "public" as const, name: "公开规范" };
  vi.mocked(api.listWorkspaceKnowledgeBases).mockResolvedValue([base, personal, localPublic]);
  vi.mocked(api.listAccessibleKnowledgeBases).mockResolvedValue([base, personal, foreignSelf, otherSelf, localPublic, shared, publicBase]);
  renderCatalog(route);
  await screen.findByRole("table");
  for (const name of [base.name, personal.name, shared.name, publicBase.name, localPublic.name, foreignSelf.name, otherSelf.name]) {
    expect(Boolean(screen.queryByRole("link", { name }))).toBe(names.includes(name));
  }
  expect(screen.queryByRole("combobox", { name: "知识范围" })).toBeNull();
  expect(Boolean(screen.queryByRole("combobox", { name: "知识类别" }))).toBe(route.includes("category=personal"));
  expect(screen.queryByRole("link", { name: "知识质量" })).toBeNull();
});

it("combines category, search and favorites and persists applied input across remount", async () => {
  const personal = { ...base, id: "self", scope: "self" as const, ownerSubjectId: "owner", name: "个人运行笔记" };
  vi.mocked(api.listWorkspaceKnowledgeBases).mockResolvedValue([base, personal]);
  vi.mocked(api.listAccessibleKnowledgeBases).mockResolvedValue([base, personal]);
  vi.mocked(api.listWorkspaceResourceStates).mockResolvedValue([{ userId: "owner", workspaceId: "ws", kind: "knowledge", resourceId: personal.id, favorite: true, installed: false, revision: 1, updatedAt: base.updatedAt }]);
  const view = renderCatalog();
  await screen.findByRole("table");
  const user = userEvent.setup();
  await user.click(screen.getByRole("combobox", { name: "知识类别" }));
  await user.click(screen.getByRole("option", { name: "个人知识" }));
  await user.click(screen.getByRole("combobox", { name: "使用记录" }));
  await user.click(screen.getByRole("option", { name: "收藏" }));
  fireEvent.change(screen.getByRole("textbox", { name: "搜索知识库" }), { target: { value: "运行" } });
  await waitFor(() => expect(decodeURIComponent(screen.getByTestId("catalog-search").textContent ?? "")).toBe("?category=personal&activity=favorites&q=运行"));
  expect(screen.getByRole("link", { name: personal.name })).toBeTruthy();
  expect(screen.queryByRole("link", { name: base.name })).toBeNull();
  const route = `/w/ws/knowledge${screen.getByTestId("catalog-search").textContent}`;
  view.unmount();
  renderCatalog(route);
  await screen.findByRole("link", { name: personal.name });
  expect(screen.getByRole("textbox", { name: "搜索知识库" })).toHaveProperty("value", "运行");
  expect(screen.getByRole("combobox", { name: "知识类别" }).textContent).toContain("个人知识");
  expect(screen.getByRole("combobox", { name: "使用记录" }).textContent).toContain("收藏");
});

it.each(["mine", "workspace"])("%s keeps its create dialog and retrieval navigation ready", async (view) => {
  renderCatalog(`/w/ws/knowledge?view=${view}`);
  await screen.findByText(view === "mine" ? "0 个知识库" : "1 个知识库");
  fireEvent.click(screen.getAllByRole("button", { name: "新建知识库" })[0]);
  expect(screen.getByRole("dialog", { name: "新建知识库" })).toBeTruthy();
  expect(screen.getByRole("combobox", { name: "可见范围" }).textContent)
    .toContain("Workspace · 当前空间");
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  fireEvent.click(screen.getByRole("button", { name: "检索知识内容" }));
  expect(await screen.findByTestId("retrieval-page")).toBeTruthy();
  expect(screen.getByTestId("catalog-path").textContent).toBe("/w/ws/knowledge/search");
});

it("keeps the heading, scope and search action visible while loading and after failure", async () => {
  let reject!: (reason: Error) => void;
  vi.mocked(api.listAccessibleKnowledgeBases).mockReturnValue(new Promise((_, fail) => { reject = fail; }));
  renderCatalog("/w/ws/knowledge?view=shared");
  expect(screen.getByRole("heading", { name: "Knowledge", level: 1 })).toBeTruthy();
  expect(screen.getByText("正在读取 Knowledge Base…").textContent).toContain("正在读取");
  expect(screen.getByRole("tab", { name: "其他工作区分享" }).getAttribute("aria-selected")).toBe("true");
  reject(new Error("connection failed"));
  await screen.findByRole("alert");
  expect(screen.getByRole("heading", { name: "Knowledge", level: 1 })).toBeTruthy();
  expect(screen.getByRole("button", { name: "检索知识内容" })).toBeTruthy();
});

it("allows a workspace member to create through a deep link and the catalog action", async () => {
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "member", displayName: "Member", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_member" }] });
  renderCatalog("/w/ws/knowledge?view=workspace&create=1");
  expect(await screen.findByRole("dialog", { name: "新建知识库" })).toBeTruthy();
  expect(screen.getByRole("combobox", { name: "可见范围" }).textContent).toContain("Workspace · 当前空间");
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "取消" }));
  expect(screen.queryByRole("dialog", { name: "新建知识库" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "新建知识库" }));
  expect(screen.getByRole("dialog", { name: "新建知识库" })).toBeTruthy();
});

it("does not expose creation through a deep link to a workspace viewer", async () => {
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "viewer", displayName: "Viewer", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "ws", role: "workspace_viewer" }] });
  renderCatalog("/w/ws/knowledge?view=workspace&create=1");
  await screen.findByRole("table");
  expect(screen.queryByRole("dialog", { name: "新建知识库" })).toBeNull();
  expect(screen.queryByRole("button", { name: "新建知识库" })).toBeNull();
});

it.each(["favorites", "fav"])("%s preserves favorite filtering and normalizes the range control", async (view) => {
  vi.mocked(api.listWorkspaceKnowledgeBases).mockResolvedValue([base, { ...base, id: "kb-other", name: "未收藏资料" }]);
  vi.mocked(api.listWorkspaceResourceStates).mockResolvedValue([{ userId: "owner", workspaceId: "ws", kind: "knowledge", resourceId: base.id, favorite: true, installed: false, revision: 1, updatedAt: base.updatedAt }]);
  renderCatalog(`/w/ws/knowledge?view=${view}`);
  expect(await screen.findByRole("link", { name: "运行手册" })).toBeTruthy();
  expect(screen.queryByRole("link", { name: "未收藏资料" })).toBeNull();
  expect(screen.getByRole("combobox", { name: "使用记录" }).textContent).toContain("收藏");
});
