// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { KnowledgeDocumentSummary, KnowledgeFolder, KnowledgeIndexProgress, ManagedKnowledgeBase } from "../lib/types";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import * as api from "../lib/http-api";
import { activeEdition } from "../edition";
import { KnowledgeBasePage } from "./knowledge-base-page";

vi.mock("../lib/http-api", async importOriginal => ({
  ...await importOriginal<typeof import("../lib/http-api")>(),
  getManagedKnowledgeBase: vi.fn(),
  getKnowledgeBaseMetadata: vi.fn(),
  listKnowledgeDocuments: vi.fn(),
  listKnowledgeFolders: vi.fn(),
  saveKnowledgeDocument: vi.fn(),
  saveKnowledgeGrant: vi.fn(),
  searchKnowledgeBase: vi.fn(),
  searchKnowledgeBases: vi.fn(),
}));

const base: ManagedKnowledgeBase = {
  id: "base-a", organizationId: "org", ownerWorkspaceId: "ws", scope: "workspace",
  name: "产品知识", description: "团队资料", status: "active", revision: 1,
  createdBy: "owner", createdAt: "2026-09-01T00:00:00Z", updatedAt: "2026-09-25T00:00:00Z",
};
const folders: KnowledgeFolder[] = [
  { id: "folder-a", knowledgeBaseId: base.id, path: "architecture", revision: 1, createdAt: "2026-09-01T00:00:00Z", updatedAt: "2026-09-01T00:00:00Z" },
  { id: "folder-b", knowledgeBaseId: base.id, path: "architecture/decisions", revision: 1, createdAt: "2026-09-01T00:00:00Z", updatedAt: "2026-09-01T00:00:00Z" },
];
const documents: KnowledgeDocumentSummary[] = [
  { id: "doc-root", knowledgeBaseId: base.id, folderPath: "", title: "根目录说明", kind: "document", sourceKind: "manual", contentType: "text/markdown", revision: 1, draftRevision: 1, draftDirty: false, publishedRevisionId: "rev-root", indexStatus: "ready", updatedAt: "2026-09-23T00:00:00Z" },
  { id: "doc-ready", knowledgeBaseId: base.id, folderPath: "architecture", title: "架构概览", kind: "document", sourceKind: "manual", contentType: "text/markdown", revision: 1, draftRevision: 1, draftDirty: false, publishedRevisionId: "rev-ready", indexStatus: "ready", indexing: { revisionId: "rev-ready", status: "ready", checkedAt: "2026-09-25T00:00:00Z", currentRevision: true }, updatedAt: "2026-09-25T00:00:00Z" },
  { id: "doc-unknown", knowledgeBaseId: base.id, folderPath: "architecture/decisions", title: "索引待确认", kind: "document", sourceKind: "upload", contentType: "text/markdown", revision: 1, draftRevision: 1, draftDirty: false, publishedRevisionId: "rev-unknown", indexStatus: "ready", updatedAt: "2026-09-24T00:00:00Z" },
];
const indexProgress: KnowledgeIndexProgress = {
  total: 231, ready: 1, pending: 229, processing: 1, failed: 0, unknown: 0, unpublished: 0,
  checkedAt: "2026-11-08T00:00:00Z",
};

function mockBaseDetail(detail: Awaited<ReturnType<typeof api.getManagedKnowledgeBase>>) {
  vi.mocked(api.getManagedKnowledgeBase).mockResolvedValue(detail);
  const { indexProgress: _progress, ...metadata } = detail;
  vi.mocked(api.getKnowledgeBaseMetadata).mockResolvedValue(metadata);
}

function expectMetric(label: string, value: string) {
  const overview = screen.getByRole("heading", { name: "内容与索引" }).parentElement!;
  expect(within(overview).getByText(label, { exact: true }).nextElementSibling?.textContent).toBe(value);
}

function DetailStub() {
  const location = useLocation();
  return <output data-testid="detail-route" data-navigation-state={JSON.stringify(location.state)}>{location.pathname}{location.search}</output>;
}
function renderPage(path: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><Routes>
    <Route path="/w/:workspaceId/knowledge/bases/:knowledgeBaseId" element={<KnowledgeBasePage />} />
    <Route path="/w/:workspaceId/knowledge/search" element={<DetailStub />} />
    <Route path="/w/:workspaceId/knowledge/bases/:knowledgeBaseId/documents/:documentId" element={<DetailStub />} />
  </Routes></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
}

beforeEach(() => {
  vi.resetAllMocks();
  mockBaseDetail({ knowledgeBase: base, grants: [], canManage: true });
  vi.mocked(api.listKnowledgeDocuments).mockResolvedValue(documents);
  vi.mocked(api.listKnowledgeFolders).mockResolvedValue(folders);
  vi.mocked(api.searchKnowledgeBase).mockResolvedValue([]);
  vi.spyOn(window, "matchMedia").mockImplementation(query => ({
    matches: false, media: query, onchange: null, addListener: vi.fn(), removeListener: vi.fn(),
    addEventListener: vi.fn(), removeEventListener: vi.fn(), dispatchEvent: vi.fn(),
  }));
});
afterEach(() => { cleanup(); vi.useRealTimers(); vi.restoreAllMocks(); });

describe("KnowledgeBasePage 正式单库工作台", () => {
  it.each([
    ["feishu", "飞书文档"], ["github_wiki", "GitHub Wiki"], ["api", "业务 API 导入"],
  ] as const)("shows and filters synchronized %s documents", async (sourceKind, sourceLabel) => {
    const user = userEvent.setup();
    vi.mocked(api.listKnowledgeDocuments).mockResolvedValue([...documents, { ...documents[0], id: "synchronized", title: "同步文档", sourceKind }]);
    renderPage("/w/ws/knowledge/bases/base-a?tab=documents");
    const row = await screen.findByRole("row", { name: /同步文档/ });
    expect(within(row).getByText(sourceLabel)).toBeTruthy();
    await user.click(screen.getByRole("combobox", { name: "文档来源" }));
    await user.click(screen.getByRole("option", { name: sourceLabel }));
    expect(screen.getByRole("row", { name: /同步文档/ })).toBeTruthy();
    expect(screen.queryByRole("row", { name: /根目录说明/ })).toBeNull();
  });

  it("文档工作台固定高度，范围邻接名称且根目录与子目录仅有一个选中项", async () => {
    const user = userEvent.setup();
    renderPage("/w/ws/knowledge/bases/base-a?tab=documents");
    const heading = await screen.findByRole("heading", { name: /^产品知识/ });
    expect(within(heading).getByText("工作区").getAttribute("data-slot")).toBe("badge");
    const panel = screen.getByRole("tabpanel", { name: "文档" });
    expect(panel.closest('[data-slot="page-frame"]')?.getAttribute("data-variant")).toBe("workbench");
    expect(panel.className).toContain("min-h-0");
    expect(panel.querySelector('[data-slot="page-toolbar"]')).toBeTruthy();
    expect(panel.querySelector('[data-slot="knowledge-document-list"]')?.className).toContain("overflow-auto");
    const tree = screen.getByRole("navigation", { name: "知识库目录" });
    expect(tree.className).toContain("overflow-auto");
    const root = within(tree).getByRole("button", { name: "根目录" });
    expect(root.getAttribute("aria-current")).toBe("page");
    await user.click(await within(tree).findByRole("button", { name: "architecture" }));
    expect(root.getAttribute("aria-current")).toBeNull();
    expect(tree.querySelectorAll('[aria-current="page"]')).toHaveLength(1);
    expect(within(tree).getByRole("button", { name: "architecture" }).getAttribute("title")).toBe("architecture");
    await user.click(screen.getByRole("tab", { name: "概览" }));
    expect(heading.closest('[data-slot="page-frame"]')?.getAttribute("data-variant")).toBe("catalog");
  });

  it.each([
    ["文档", ["根目录说明", "架构概览", "排队文档", "处理中文档", "失败文档"]],
    ["可检索", ["架构概览"]],
    ["索引处理中", ["排队文档", "处理中文档"]],
    ["索引失败", ["失败文档"]],
  ])("概览的%s数字清除旧筛选并打开全目录内获准阅读的匹配文档", async (label, titles) => {
    const user = userEvent.setup();
    const stateDocuments = [
      ...documents.slice(0, 2),
      ...(["pending", "processing", "failed"] as const).map((status, i) => ({
        ...documents[1], id: `state-${status}`, title: ["排队文档", "处理中文档", "失败文档"][i],
        folderPath: "architecture/decisions", indexStatus: status,
        indexing: { revisionId: "rev-ready", status, currentRevision: true },
      })),
    ];
    vi.mocked(api.listKnowledgeDocuments).mockResolvedValue(stateDocuments);
    mockBaseDetail({ knowledgeBase: base, grants: [], canManage: false, indexProgress });
    renderPage("/w/ws/knowledge/bases/base-a?tab=overview&folder=architecture&q=旧搜索&source=lark&state=unknown");
    const overview = await screen.findByRole("tabpanel", { name: "概览" });
    await user.click(await within(overview).findByRole("button", { name: new RegExp(`^${label} \\d+$`) }));
    const panel = screen.getByRole("tabpanel", { name: "文档" });
    await waitFor(() => expect(within(panel).getAllByRole("row").slice(1).map(row => row.textContent).length).toBe(titles.length));
    for (const title of titles) expect(within(panel).getByRole("button", { name: title })).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "搜索文档" }).getAttribute("value")).toBe("");
    await user.click(within(panel).getByRole("button", { name: titles.at(-1)! }));
    const navigation = JSON.parse(screen.getByTestId("detail-route").getAttribute("data-navigation-state")!);
    expect(navigation.consoleListReturn.search).toContain("allFolders=1");
    expect(navigation.consoleListReturn.search).not.toContain("source=");
    expect(navigation.consoleListReturn.search).not.toContain("q=");
  });

  it("概览同名文档用目录区分，完整名称和目录可访问", async () => {
    vi.mocked(api.listKnowledgeDocuments).mockResolvedValue([
      { ...documents[2], title: "development-workflow.md", folderPath: "technical/standards" },
      { ...documents[2], id: "duplicate", title: "development-workflow.md", folderPath: "quality/standards" },
    ]);
    renderPage("/w/ws/knowledge/bases/base-a");
    const pending = (await screen.findByRole("heading", { name: "待处理" })).parentElement!;
    for (const path of ["technical/standards", "quality/standards"]) {
      const row = await within(pending).findByRole("button", { name: name => name.includes("development-workflow.md") && name.includes(path) });
      expect(within(row).getByText(path).getAttribute("title")).toBe(path);
      expect(within(row).getByText("development-workflow.md").getAttribute("title")).toBe("development-workflow.md");
    }
  });

  it("全库索引核验未完成时先打开页面并允许浏览文档，不把未加载的统计显示为零", async () => {
    let resolveProgress!: (value: Awaited<ReturnType<typeof api.getManagedKnowledgeBase>>) => void;
    vi.mocked(api.getManagedKnowledgeBase).mockReturnValue(new Promise(resolve => { resolveProgress = resolve; }));
    const user = userEvent.setup();
    renderPage("/w/ws/knowledge/bases/base-a");
    await screen.findByRole("heading", { name: /^产品知识/ });
    expect(screen.getByText("正在读取文档统计…")).toBeTruthy();
    expect(screen.queryByText("当前没有待处理的索引事项。")).toBeNull();
    expect(api.getKnowledgeBaseMetadata).toHaveBeenCalledWith("base-a");
    await user.click(screen.getByRole("tab", { name: "文档" }));
    expect(await screen.findByRole("row", { name: /根目录说明/ })).toBeTruthy();
    await act(async () => { resolveProgress({ knowledgeBase: base, grants: [], canManage: true, indexProgress }); });
    await user.click(screen.getByRole("tab", { name: "概览" }));
    await waitFor(() => expectMetric("文档", "231"));
  });

  it("首次统计依赖故障只影响统计区域，目录仍可浏览且不报告空库", async () => {
    vi.mocked(api.getManagedKnowledgeBase).mockRejectedValue(new api.HTTPClientError(503, "knowledge.backend_unavailable", "Dependency unavailable"));
    const user = userEvent.setup();
    renderPage("/w/ws/knowledge/bases/base-a");
    await screen.findByRole("heading", { name: /^产品知识/ });
    expect(await screen.findByText("无法读取内容状态")).toBeTruthy();
    expect(screen.queryByText("无法打开知识库", { exact: true })).toBeNull();
    await user.click(screen.getByRole("tab", { name: "文档" }));
    expect(await screen.findByRole("row", { name: /根目录说明/ })).toBeTruthy();
  });

  it("基本信息鉴权失败时不启动全库索引统计", async () => {
    vi.mocked(api.getKnowledgeBaseMetadata).mockRejectedValue(new api.HTTPClientError(403, "knowledge.forbidden", "Access denied"));
    renderPage("/w/ws/knowledge/bases/base-a");
    expect(await screen.findByText("无法打开知识库", { exact: true })).toBeTruthy();
    expect(api.getManagedKnowledgeBase).not.toHaveBeenCalled();
    expect(screen.queryByRole("heading", { name: /^产品知识/ })).toBeNull();
  });

  it("统计刷新中的权限变化同步关闭旧写入口", async () => {
    vi.useFakeTimers();
    vi.mocked(api.getManagedKnowledgeBase)
      .mockResolvedValueOnce({ knowledgeBase: base, grants: [], canManage: true, indexProgress })
      .mockResolvedValue({ knowledgeBase: base, grants: [], canManage: false, indexProgress: { ...indexProgress, pending: 0, processing: 0, ready: 231 } });
    renderPage("/w/ws/knowledge/bases/base-a?tab=documents");
    await act(async () => { await vi.advanceTimersByTimeAsync(100); });
    expect(screen.getByRole("button", { name: "在根目录中新建内容" })).toBeTruthy();
    await act(async () => { await vi.advanceTimersByTimeAsync(8100); });
    expect(screen.queryByRole("button", { name: "在根目录中新建内容" })).toBeNull();
    expect(screen.getByRole("row", { name: /根目录说明/ })).toBeTruthy();
  });

  it("只读成员能看全库导入统计，最近更新仍只展示获准阅读的文档", async () => {
    mockBaseDetail({ knowledgeBase: base, grants: [], canManage: false, indexProgress });
    vi.mocked(api.listKnowledgeDocuments).mockResolvedValue([documents[1]]);
    renderPage("/w/ws/knowledge/bases/base-a");
    await screen.findByRole("heading", { name: "内容与索引" });
    await waitFor(() => expectMetric("文档", "231"));
    expectMetric("可检索", "1");
    expectMetric("索引处理中", "230");
    expectMetric("索引失败", "0");
    expect(await screen.findByRole("button", { name: /架构概览/ })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /索引待确认/ })).toBeNull();
    expect(screen.getByText("文档正在排队或建立索引，完成后可用于检索。")).toBeTruthy();
    expect(screen.queryByText("当前没有待处理的索引事项。")).toBeNull();
    expect(screen.queryByRole("button", { name: "新建文档" })).toBeNull();
  });

  it.each(["loading", "failed"])("文档列表%s时仍展示独立索引统计", async (state) => {
    mockBaseDetail({ knowledgeBase: base, grants: [], canManage: false, indexProgress });
    if (state === "loading") vi.mocked(api.listKnowledgeDocuments).mockReturnValue(new Promise(() => {}));
    else vi.mocked(api.listKnowledgeDocuments).mockRejectedValue(new Error("文档读取失败"));
    renderPage("/w/ws/knowledge/bases/base-a");
    await screen.findByRole("heading", { name: "内容与索引" });
    await waitFor(() => expectMetric("文档", "231"));
    expectMetric("索引处理中", "230");
    expect(await screen.findByText(state === "loading" ? "正在读取最近更新…" : "无法读取最近更新")).toBeTruthy();
    expect(screen.queryByText("还没有文档，从文档目录新建或上传内容。")).toBeNull();
  });

  it("外部只读者没有全库统计时只统计其可见的文档", async () => {
    mockBaseDetail({ knowledgeBase: base, grants: [], canManage: false });
    vi.mocked(api.listKnowledgeDocuments).mockResolvedValue([documents[1]]);
    renderPage("/w/ws/knowledge/bases/base-a");
    await screen.findByRole("heading", { name: "内容与索引" });
    await waitFor(() => expectMetric("文档", "1"));
    expectMetric("索引处理中", "0");
    expect(screen.queryByText("231")).toBeNull();
    expect(screen.getByText("当前没有待处理的索引事项。")).toBeTruthy();
  });

  it("完整进度从待处理变为未知后继续轮询，恢复就绪才停止并刷新可见文档", async () => {
    vi.useFakeTimers();
    vi.mocked(api.getManagedKnowledgeBase)
      .mockResolvedValueOnce({ knowledgeBase: base, grants: [], canManage: false, indexProgress })
      .mockResolvedValueOnce({ knowledgeBase: base, grants: [], canManage: false, indexProgress: { ...indexProgress, ready: 0, pending: 0, processing: 0, unknown: 231 } })
      .mockResolvedValue({ knowledgeBase: base, grants: [], canManage: false, indexProgress: { ...indexProgress, ready: 231, pending: 0, processing: 0 } });
    vi.mocked(api.listKnowledgeDocuments).mockResolvedValue([documents[1]]);
    renderPage("/w/ws/knowledge/bases/base-a");
    await act(async () => { await vi.advanceTimersByTimeAsync(100); });
    expectMetric("索引处理中", "230");
    expect(api.getManagedKnowledgeBase).toHaveBeenCalledTimes(1);
    await act(async () => { await vi.advanceTimersByTimeAsync(8100); });
    expectMetric("可检索", "0");
    expectMetric("索引处理中", "0");
    expect(api.getManagedKnowledgeBase).toHaveBeenCalledTimes(2);
    expect(screen.queryByText("当前没有待处理的索引事项。")).toBeNull();
    await act(async () => { await vi.advanceTimersByTimeAsync(8100); });
    expectMetric("可检索", "231");
    expectMetric("索引处理中", "0");
    expect(api.getManagedKnowledgeBase).toHaveBeenCalledTimes(3);
    expect(api.listKnowledgeDocuments).toHaveBeenCalledTimes(3);
    expect(api.listKnowledgeFolders).toHaveBeenCalledTimes(3);
    await act(async () => { await vi.advanceTimersByTimeAsync(16000); });
    expect(api.getManagedKnowledgeBase).toHaveBeenCalledTimes(3);
  });

  it.each([
    ["network", new TypeError("Failed to fetch")],
    ["HTTP 0", new api.HTTPClientError(0, "http.network_error", "Network unavailable")],
    ["HTTP 503", new api.HTTPClientError(503, "knowledge.backend_unavailable", "Dependency unavailable")],
  ])("索引进度遇到%s时保留上次统计，并提示当前不是新结果", async (_kind, error) => {
    vi.useFakeTimers();
    vi.mocked(api.getManagedKnowledgeBase)
      .mockResolvedValueOnce({ knowledgeBase: base, grants: [], canManage: false, indexProgress })
      .mockRejectedValue(error);
    vi.mocked(api.listKnowledgeDocuments).mockResolvedValue([documents[1]]);
    renderPage("/w/ws/knowledge/bases/base-a");
    await act(async () => { await vi.advanceTimersByTimeAsync(100); });
    await act(async () => { await vi.advanceTimersByTimeAsync(8100); });
    expectMetric("文档", "231");
    expectMetric("索引处理中", "230");
    expect(screen.getByRole("alert").textContent).toContain("索引进度刷新失败，当前显示上次读取的结果。");
    expect(screen.queryByText("无法打开知识库", { exact: true })).toBeNull();
  });

  it.each([401, 403, 404])("详情刷新返回HTTP %s后关闭旧统计、正文入口和写操作并停止轮询", async (status) => {
    vi.useFakeTimers();
    vi.mocked(api.getManagedKnowledgeBase)
      .mockResolvedValueOnce({ knowledgeBase: base, grants: [], canManage: true, indexProgress })
      .mockRejectedValue(new api.HTTPClientError(status, `http.${status}`, "Access is unavailable"));
    vi.mocked(api.listKnowledgeDocuments).mockResolvedValue([
      { ...documents[0], indexStatus: "processing", indexing: { revisionId: "pending-rev", status: "processing", currentRevision: false } },
    ]);
    renderPage("/w/ws/knowledge/bases/base-a");
    await act(async () => { await vi.advanceTimersByTimeAsync(100); });
    expectMetric("文档", "231");
    await act(async () => {
      fireEvent.keyDown(screen.getByRole("tab", { name: "文档" }), { key: "Enter" });
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByRole("button", { name: "在根目录中新建内容" })).toBeTruthy();
    expect(screen.getByRole("row", { name: /根目录说明/ })).toBeTruthy();
    await act(async () => { await vi.advanceTimersByTimeAsync(8100); });
    expect(screen.getByRole("alert").textContent).toContain("无法打开知识库");
    expect(screen.queryByRole("heading", { name: /^产品知识/ })).toBeNull();
    expect(screen.queryByRole("heading", { name: "内容与索引" })).toBeNull();
    expect(screen.queryByText("231")).toBeNull();
    expect(screen.queryByRole("row", { name: /根目录说明/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "在根目录中新建内容" })).toBeNull();
    const requestsAtClosure = [vi.mocked(api.getManagedKnowledgeBase).mock.calls.length, vi.mocked(api.listKnowledgeDocuments).mock.calls.length, vi.mocked(api.listKnowledgeFolders).mock.calls.length];
    await act(async () => { await vi.advanceTimersByTimeAsync(16000); });
    expect([vi.mocked(api.getManagedKnowledgeBase).mock.calls.length, vi.mocked(api.listKnowledgeDocuments).mock.calls.length, vi.mocked(api.listKnowledgeFolders).mock.calls.length]).toEqual(requestsAtClosure);
  });

  it("只读文档列表不含故障草稿时，仍提示全库存在待处理事项", async () => {
    mockBaseDetail({ knowledgeBase: base, grants: [], canManage: false, indexProgress: { ...indexProgress, total: 2, pending: 0, processing: 0, failed: 1 } });
    vi.mocked(api.listKnowledgeDocuments).mockResolvedValue([documents[1]]);
    renderPage("/w/ws/knowledge/bases/base-a");
    await screen.findByRole("heading", { name: "内容与索引" });
    await waitFor(() => expectMetric("索引失败", "1"));
    expect(screen.getByText("部分文档索引失败、状态待确认或尚未建立索引，请联系知识库维护者处理。")).toBeTruthy();
    expect(screen.queryByText("当前没有待处理的索引事项。")).toBeNull();
  });

  it("概览只把有当前索引证据的文档计为可检索，未知状态保留待处理", async () => {
    renderPage("/w/ws/knowledge/bases/base-a");
    expect(await screen.findByRole("heading", { name: /^产品知识/ })).toBeTruthy();
    const overview = screen.getByRole("heading", { name: "内容与索引" }).parentElement!;
    await waitFor(() => expect(within(overview).getByText("可检索").nextElementSibling?.textContent).toBe("1"));
    expect(within(overview).getAllByText("状态待确认").length).toBeGreaterThan(0);
    expect(within(overview).getAllByText("索引待确认").length).toBeGreaterThan(0);
    expect(api.getManagedKnowledgeBase).toHaveBeenCalledWith("base-a");
  });

  it("目录保留层级；输入筛选后在全库范围查找文档", async () => {
    renderPage("/w/ws/knowledge/bases/base-a?tab=documents");
    const tree = await screen.findByRole("navigation", { name: "知识库目录" });
    const user = userEvent.setup();
    await user.click(await within(tree).findByRole("button", { name: "architecture" }));
    expect(screen.getByRole("navigation", { name: "当前目录" }).textContent).toContain("architecture");
    expect(screen.getByRole("row", { name: /架构概览/ })).toBeTruthy();
    expect(screen.queryByRole("row", { name: /索引待确认/ })).toBeNull();
    await user.click(within(tree).getByRole("button", { name: "decisions" }));
    expect(screen.getByRole("row", { name: /索引待确认/ })).toBeTruthy();
    await user.type(screen.getByRole("textbox", { name: "搜索文档" }), "根目录说明");
    expect(screen.getByRole("row", { name: /根目录说明/ })).toBeTruthy();
    expect(screen.getByText("全库筛选 · 1 篇文档")).toBeTruthy();
  });

  it.each(["overview", "documents", "search"])("%s 只保留页头检索按钮并进入统一双模检索工作台", async tab => {
    renderPage(`/w/ws/knowledge/bases/base-a?tab=${tab}`);
    if (tab === "search") {
      const route = await screen.findByTestId("detail-route");
      expect(route.textContent).toBe("/w/ws/knowledge/search?knowledgeBaseId=base-a");
      expect(api.searchKnowledgeBase).not.toHaveBeenCalled();
      expect(api.searchKnowledgeBases).not.toHaveBeenCalled();
      return;
    }
    const button = await screen.findByRole("button", { name: "测试检索" });
    expect(button.closest('[data-slot="page-header"]')).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "测试检索" })).toHaveLength(1);
    const expectedTabs = activeEdition().capabilities.knowledgeGovernance
      ? ["概览", "文档", "知识图谱", "质量与使用", "OpenAPI 对接", "设置"]
      : ["概览", "文档", "知识图谱", "OpenAPI 对接", "设置"];
    expect(screen.getAllByRole("tab").map(item => item.textContent)).toEqual(expectedTabs);
    expect(screen.queryByRole("textbox", { name: "检索问题" })).toBeNull();
    expect(screen.queryByRole("button", { name: "在助手中打开问题" })).toBeNull();
    await userEvent.setup().click(button);
    const route = await screen.findByTestId("detail-route");
    expect(route.textContent).toBe("/w/ws/knowledge/search?knowledgeBaseId=base-a");
    expect(api.searchKnowledgeBase).not.toHaveBeenCalled();
    expect(api.searchKnowledgeBases).not.toHaveBeenCalled();
  });

  it("旧 documentId 与 revisionId 引用直达独立文档详情", async () => {
    renderPage("/w/ws/knowledge/bases/base-a?tab=graph&documentId=doc-ready&revisionId=rev-ready");
    const route = await screen.findByTestId("detail-route");
    expect(route.textContent).toBe("/w/ws/knowledge/bases/base-a/documents/doc-ready?revisionId=rev-ready");
    expect(JSON.parse(route.getAttribute("data-navigation-state")!)).toEqual({
      consoleListReturn: { pathname: "/w/ws/knowledge/bases/base-a", search: "tab=graph" },
    });
  });

  it("创建请求进行中锁定输入，失败后保留提交内容", async () => {
    let rejectSave!: (error: Error) => void;
    vi.mocked(api.saveKnowledgeDocument).mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectSave = reject; }));
    renderPage("/w/ws/knowledge/bases/base-a?tab=documents&folder=architecture");
    const user = userEvent.setup();
    await screen.findByRole("navigation", { name: "知识库目录" });
    await user.click(await screen.findByRole("button", { name: "在目录 architecture 中新建内容" }));
    await user.click(screen.getByRole("menuitem", { name: "新建文档" }));
    const title = screen.getByRole("textbox", { name: "文档标题" }) as HTMLInputElement;
    const content = screen.getByRole("textbox", { name: "正文" }) as HTMLTextAreaElement;
    await user.type(title, "提交标题");
    await user.type(content, "提交正文");
    await user.click(screen.getByRole("button", { name: "创建文档" }));
    await waitFor(() => expect(api.saveKnowledgeDocument).toHaveBeenCalledWith({
      knowledgeBaseId: "base-a", destinationFolderId: "folder-a", title: "提交标题",
      content: "提交正文", contentType: "text/markdown", expectedRevision: 0,
    }));
    expect(title.disabled).toBe(true);
    expect(content.disabled).toBe(true);
    await user.type(title, "不应输入");
    await user.type(content, "不应输入");
    expect(title.value).toBe("提交标题");
    expect(content.value).toBe("提交正文");
    rejectSave(new Error("创建失败"));
    expect(await screen.findByRole("alert")).toBeTruthy();
    expect(title.disabled).toBe(false);
    expect(content.disabled).toBe(false);
    expect(title.value).toBe("提交标题");
    expect(content.value).toBe("提交正文");
  });

  it("新建文档只提交稳定目录 ID；只读成员没有创建入口", async () => {
    vi.mocked(api.saveKnowledgeDocument).mockResolvedValue({ ...documents[1], id: "doc-new", title: "新资料", content: "# 新资料\n", canManage: true });
    const first = renderPage("/w/ws/knowledge/bases/base-a?tab=documents&folder=architecture");
    const user = userEvent.setup();
    await screen.findByRole("navigation", { name: "知识库目录" });
    await user.click(await screen.findByRole("button", { name: "在目录 architecture 中新建内容" }));
    await user.click(screen.getByRole("menuitem", { name: "新建文档" }));
    await user.type(screen.getByRole("textbox", { name: "文档标题" }), "新资料");
    expect(api.saveKnowledgeDocument).not.toHaveBeenCalled();
    await user.type(screen.getByRole("textbox", { name: "正文" }), "实际正文");
    await user.click(screen.getByRole("button", { name: "创建文档" }));
    await waitFor(() => expect(api.saveKnowledgeDocument).toHaveBeenCalledWith({
      knowledgeBaseId: "base-a", destinationFolderId: "folder-a", title: "新资料",
      content: "实际正文", contentType: "text/markdown", expectedRevision: 0,
    }));
    const submitted = vi.mocked(api.saveKnowledgeDocument).mock.calls[0][0];
    expect("path" in submitted).toBe(false);
    expect((await screen.findByTestId("detail-route")).textContent).toContain("/documents/doc-new");
    first.unmount();

    mockBaseDetail({ knowledgeBase: base, grants: [], canManage: false });
    renderPage("/w/ws/knowledge/bases/base-a?tab=documents");
    await screen.findByRole("navigation", { name: "知识库目录" });
    expect(screen.queryByRole("button", { name: "在根目录中新建内容" })).toBeNull();
    expect(screen.queryByRole("button", { name: "在目录 architecture 中新建内容" })).toBeNull();
  });
});


it.each([true, false])("knowledge folder edit permission does not imply archive: canDelete=%s", async canDelete => {
  mockBaseDetail({ knowledgeBase: base, grants: [], canManage: true, canDelete });
  const user = userEvent.setup();
  renderPage("/w/ws/knowledge/bases/base-a?tab=documents");
  await user.click(await screen.findByRole("button", { name: "目录 architecture 更多操作" }));
  expect(screen.getByRole("menuitem", { name: "重命名或移动" })).toBeTruthy();
  expect(Boolean(screen.queryByRole("menuitem", { name: "归档目录" }))).toBe(canDelete);
  await user.keyboard("{Escape}");
  await user.click(screen.getByRole("tab", { name: "设置" }));
  expect(Boolean(screen.queryByRole("button", { name: "归档知识库" }))).toBe(canDelete);
  expect(screen.getByLabelText("创建与编辑记录").textContent).toContain("owner");
});

it("文档列表使用响应式横向滚动容器并隔离设置页授权错误不串扰其他标签", async () => {
  mockBaseDetail({ knowledgeBase: base, grants: [], canManage: true, canDelete: true });
  vi.mocked(api.saveKnowledgeGrant).mockRejectedValueOnce(new Error("Workspace not found"));
  const user = userEvent.setup();
  const view = renderPage("/w/ws/knowledge/bases/base-a?tab=documents");
  const table = await screen.findByRole("table");
  expect(table.className).toContain("w-full");
  expect(table.className).not.toContain("min-w-xl");
  expect(table.parentElement?.className).toContain("overflow-x-auto");

  await user.click(screen.getByRole("tab", { name: "设置" }));
  await user.type(screen.getByRole("textbox", { name: "授权工作区ID" }), "ws-missing");
  await user.click(screen.getByRole("button", { name: "添加只读授权" }));
  const alert = await screen.findByRole("alert");
  expect(alert.closest('[role="tabpanel"]')?.getAttribute("data-state")).toBe("active");

  await user.click(screen.getByRole("tab", { name: "概览" }));
  expect(view.container.querySelector('[role="alert"]')).toBeNull();
});

it("新建文档与归档知识库弹窗使用统一轨道、标准控件高度与安全确认按钮", async () => {
  mockBaseDetail({ knowledgeBase: base, grants: [], canManage: true, canDelete: true });
  const user = userEvent.setup();
  renderPage("/w/ws/knowledge/bases/base-a?tab=documents&folder=architecture");
  await screen.findByRole("navigation", { name: "知识库目录" });

  await user.click(await screen.findByRole("button", { name: "在目录 architecture 中新建内容" }));
  await user.click(screen.getByRole("menuitem", { name: "新建文档" }));
  const createDialog = screen.getByRole("dialog", { name: "新建文档" });
  expect(createDialog.querySelector('[data-slot="dialog-body"]')?.className).not.toContain("p-0");
  expect(within(createDialog).getByRole("textbox", { name: "文档标题" }).className).not.toContain("h-11");
  expect(within(createDialog).getByRole("button", { name: "取消" }).className).toContain("t-button--variant-outline");
  await user.click(within(createDialog).getByRole("button", { name: "取消" }));

  await user.click(screen.getByRole("tab", { name: "设置" }));
  await user.click(screen.getByRole("button", { name: "归档知识库" }));
  const archiveDialog = screen.getByRole("dialog", { name: "归档知识库" });
  const cancelButton = within(archiveDialog).getByRole("button", { name: "取消" });
  const confirmButton = within(archiveDialog).getByRole("button", { name: "确认归档" });
  expect(cancelButton.className).toContain("t-button--variant-outline");
  expect(confirmButton.className).toContain("t-button--theme-danger");
  await waitFor(() => expect(document.activeElement).toBe(cancelButton));
});

it("已归档知识库不请求文档与目录列表以避免 409", async () => {
  vi.mocked(api.getKnowledgeBaseMetadata).mockResolvedValue({ knowledgeBase: { ...base, status: "archived" }, grants: [], canManage: true, canDelete: true });
  vi.mocked(api.getManagedKnowledgeBase).mockResolvedValue({ knowledgeBase: { ...base, status: "archived" }, grants: [], canManage: true, canDelete: true });
  vi.mocked(api.listKnowledgeDocuments).mockClear();
  vi.mocked(api.listKnowledgeFolders).mockClear();
  renderPage("/w/ws/knowledge/bases/base-a?tab=settings");
  expect(await screen.findByText("已归档")).toBeTruthy();
  expect(api.listKnowledgeDocuments).not.toHaveBeenCalled();
  expect(api.listKnowledgeFolders).not.toHaveBeenCalled();
});
