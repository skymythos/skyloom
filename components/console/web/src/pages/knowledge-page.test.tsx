import { Fragment, StrictMode } from "react";
import userEvent from "@testing-library/user-event";
// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as rpc from "../lib/http-api";
import type { ManagedKnowledgeBase } from "../lib/types";
import { ConsolePreferencesProvider, type ConsoleLanguage } from "../components/console-preferences";
import { KnowledgeGraphPanel } from "../components/knowledge-graph";
import { KnowledgeBasePage, KnowledgeHomePage, KnowledgeProjectPage } from "./knowledge-page";
import { KnowledgeDocumentPage } from "./knowledge-document-page";
import { KnowledgeRetrievalPage } from "./knowledge-retrieval-page";

vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({
        queryKey: ["auth", "me"],
        queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
        staleTime: 60_000,
        retry: false,
        ...options,
      }),
  };
});
vi.mock("../lib/http-api", async () => {
  const actual = await vi.importActual<typeof import("../lib/http-api")>("../lib/http-api");
  return { ...actual,
  getCurrentIdentity: vi.fn(),
  listWorkspaceKnowledgeBases: vi.fn(), listAccessibleKnowledgeBases: vi.fn(), getManagedKnowledgeBase: vi.fn(), getKnowledgeBaseMetadata: vi.fn(),
  createManagedKnowledgeBase: vi.fn(), uploadKnowledgeDocument: vi.fn(),
  listKnowledgeDocuments: vi.fn(), listKnowledgeFolders: vi.fn(), getKnowledgeDocument: vi.fn(), listKnowledgeDocumentHistory: vi.fn(), getKnowledgeDocumentRevision: vi.fn(), saveKnowledgeDocument: vi.fn(), publishKnowledgeDocument: vi.fn(), retryKnowledgeDocumentIndex: vi.fn(), restoreKnowledgeDocumentRevision: vi.fn(), createKnowledgeFolder: vi.fn(), archiveKnowledgeDocument: vi.fn(),
  saveKnowledgeGrant: vi.fn(), revokeKnowledgeGrant: vi.fn(),
  archiveManagedKnowledgeBase: vi.fn(), searchKnowledgeBases: vi.fn(), searchKnowledgeBase: vi.fn(),
  listChatConversations: vi.fn(), listChatModels: vi.fn(), listAgentRuntimeCatalog: vi.fn(), listDevelopmentEnvironments: vi.fn(), listCapabilities: vi.fn(), listMarketplaceAssets: vi.fn(), getChatConversation: vi.fn(), sendChatMessage: vi.fn(),
  listWorkspaceResourceStates: vi.fn(), saveWorkspaceResourceState: vi.fn(), getKnowledgeGraph: vi.fn(),
  };
});

vi.mock("../components/knowledge-monaco-preview", () => ({ KnowledgeMonacoPreview: ({ value, path }: { value: string; path: string }) => <pre data-testid="monaco-file-viewer" data-path={path}>{value}</pre> }));
vi.mock("../components/knowledge-rich-markdown", () => ({ KnowledgeRichMarkdown: ({ content }: { content: string }) => <div data-testid="markdown-preview">{content}</div> }));

const publicWorkspaceId = "3aa58a2f-12b7-4e73-a98c-fd07e6cf8754";
const owned: ManagedKnowledgeBase = { id: "base-a", organizationId: "org-a", ownerWorkspaceId: "workspace-a", ownerSubjectId: "admin", scope: "self", name: "Runbooks", description: "Operations", status: "active", revision: 3, createdBy: "admin", createdAt: "2026-08-13T08:00:00Z", updatedAt: "2026-08-13T09:00:00Z" };
const shared: ManagedKnowledgeBase = { ...owned, id: "base-public", ownerWorkspaceId: publicWorkspaceId, scope: "public", name: "Public Standards" };

function mockBaseDetail(detail: Awaited<ReturnType<typeof rpc.getManagedKnowledgeBase>>) {
  vi.mocked(rpc.getManagedKnowledgeBase).mockResolvedValue(detail);
  const { indexProgress: _progress, ...metadata } = detail;
  vi.mocked(rpc.getKnowledgeBaseMetadata).mockResolvedValue(metadata);
}

function graphRect(width: number, height: number) {
  return { x: 0, y: 0, top: 0, left: 0, right: width, bottom: height, width, height, toJSON: () => ({}) } as DOMRect;
}

function graphElementSize(element: HTMLElement) {
  if (element.classList.contains("react-flow__node")) return { width: 156, height: 56 };
  if (element.classList.contains("react-flow__handle")) return { width: 8, height: 8 };
  return { width: 960, height: 512 };
}

class GraphResizeObserver {
  constructor(private readonly callback: ResizeObserverCallback) {}
  observe(target: Element) {
    const element = target as HTMLElement;
    const { width, height } = graphElementSize(element);
    this.callback([{ target, contentRect: graphRect(width, height) } as ResizeObserverEntry], this as unknown as ResizeObserver);
  }
  unobserve() {}
  disconnect() {}
}

class GraphDOMMatrixReadOnly {
  readonly m22 = 1;
}

beforeEach(() => {
  vi.resetAllMocks();
  vi.spyOn(window, "matchMedia").mockImplementation(query => ({ matches: query === "(min-width: 1280px)", media: query, onchange: null, addListener: vi.fn(), removeListener: vi.fn(), addEventListener: vi.fn(), removeEventListener: vi.fn(), dispatchEvent: vi.fn() }));
  vi.stubGlobal("ResizeObserver", GraphResizeObserver);
  vi.stubGlobal("DOMMatrixReadOnly", GraphDOMMatrixReadOnly);
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) { const { width, height } = graphElementSize(this); return graphRect(width, height); });
  vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockImplementation(function (this: HTMLElement) { return graphElementSize(this).width; });
  vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockImplementation(function (this: HTMLElement) { return graphElementSize(this).height; });
  vi.mocked(rpc.getCurrentIdentity).mockResolvedValue({ userId: "admin", displayName: "Admin", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: "workspace-a", role: "workspace_admin" }, { workspaceId: publicWorkspaceId, workspaceName: "Public", workspacePublic: true, role: "workspace_member" }] });
  vi.mocked(rpc.listWorkspaceKnowledgeBases).mockResolvedValue([owned]);
  vi.mocked(rpc.listAccessibleKnowledgeBases).mockResolvedValue([owned, shared]);
  vi.mocked(rpc.searchKnowledgeBases).mockResolvedValue([]);
  vi.mocked(rpc.searchKnowledgeBase).mockResolvedValue([]);
  vi.mocked(rpc.listChatConversations).mockResolvedValue([]);
  vi.mocked(rpc.listChatModels).mockResolvedValue({ models: [], defaultModelRef: undefined });
  vi.mocked(rpc.listAgentRuntimeCatalog).mockResolvedValue([]);
  vi.mocked(rpc.listDevelopmentEnvironments).mockResolvedValue([]);
  vi.mocked(rpc.listCapabilities).mockResolvedValue([]);
  vi.mocked(rpc.listMarketplaceAssets).mockResolvedValue([]);
  vi.mocked(rpc.listWorkspaceResourceStates).mockResolvedValue([]);
  vi.mocked(rpc.listKnowledgeFolders).mockResolvedValue([{ id: "folder-architecture", knowledgeBaseId: "base-a", path: "architecture", revision: 1, createdBy: "admin", createdAt: "2026-08-13T08:00:00Z", updatedBy: "admin", updatedAt: "2026-08-13T09:00:00Z" }]);
  vi.mocked(rpc.listKnowledgeDocuments).mockResolvedValue([{ id: "doc-1", knowledgeBaseId: "base-a", path: "architecture/overview.md", title: "Guide", kind: "document", contentType: "text/markdown", revision: 2, draftRevision: 2, publishedRevisionId: "revision-1", draftDirty: true, indexStatus: "ready", updatedBy: "admin", updatedAt: "2026-08-13T09:00:00Z" }]);
  vi.mocked(rpc.getKnowledgeDocument).mockResolvedValue({ id: "doc-1", knowledgeBaseId: "base-a", path: "architecture/overview.md", title: "Guide", kind: "document", contentType: "text/markdown", revision: 2, draftRevision: 2, publishedRevisionId: "revision-1", draftDirty: true, indexStatus: "ready", updatedBy: "admin", updatedAt: "2026-08-13T09:00:00Z", content: "# Old Guide", canManage: true });
  vi.mocked(rpc.listKnowledgeDocumentHistory).mockResolvedValue([{ id: "revision-1", documentId: "doc-1", revisionNumber: 1, path: "architecture/overview.md", title: "Guide", content: "# Published Guide", contentType: "text/markdown", status: "ready", createdBy: "admin", publishedBy: "admin", createdAt: "2026-08-13T08:00:00Z", readyAt: "2026-08-13T08:01:00Z" }]);
  vi.mocked(rpc.getKnowledgeDocumentRevision).mockResolvedValue({ id: "revision-1", documentId: "doc-1", revisionNumber: 1, path: "architecture/overview.md", title: "Guide", content: "# Published Guide", contentType: "text/markdown", status: "ready", createdBy: "admin", publishedBy: "admin", createdAt: "2026-08-13T08:00:00Z", readyAt: "2026-08-13T08:01:00Z" });
  vi.mocked(rpc.createKnowledgeFolder).mockResolvedValue({ id: "folder-new", knowledgeBaseId: "base-a", path: "new-folder", revision: 1, createdBy: "admin", createdAt: "2026-08-31T00:00:00Z", updatedBy: "admin", updatedAt: "2026-08-31T00:00:00Z" });
  vi.mocked(rpc.uploadKnowledgeDocument).mockResolvedValue({ id: "doc-upload", knowledgeBaseId: "base-a", path: "upload.md", title: "Upload", kind: "document", contentType: "text/markdown", revision: 1, draftRevision: 1, draftDirty: true, indexStatus: "pending", updatedBy: "admin", updatedAt: "2026-08-31T00:00:00Z" });
  vi.mocked(rpc.getKnowledgeGraph).mockResolvedValue({ nodes: [], edges: [], isTruncated: false });
});

afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

function renderKnowledge(path: string, language: ConsoleLanguage = "zh-CN", strict = false) {
  const Mode = strict ? StrictMode : Fragment;
  window.localStorage.setItem("fusion-language", language);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const view = render(<Mode><ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><Routes>
    <Route path="/w/:workspaceId/knowledge" element={<KnowledgeHomePage />} />
    <Route path="/w/:workspaceId/knowledge/search" element={<KnowledgeRetrievalPage />} />
    <Route path="/w/:workspaceId/knowledge/bases/:knowledgeBaseId" element={<KnowledgeBasePage />} />
    <Route path="/w/:workspaceId/knowledge/bases/:knowledgeBaseId/documents/:documentId" element={<KnowledgeDocumentPage />} />
    <Route path="/w/:workspaceId/knowledge/projects/:projectId" element={<KnowledgeProjectPage />} />
  </Routes><LocationProbe /></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider></Mode>);
  return { ...view, client };
}

function LocationProbe() {
  const location = useLocation();
  return (
    <>
      <output data-testid="knowledge-location-pathname">{location.pathname}</output>
      <output data-testid="knowledge-location-search">{location.search}</output>
    </>
  );
}

describe("LightRAG Knowledge Console", () => {
  it("renders the Knowledge home surface from the shared English catalog", async () => {
    renderKnowledge("/w/workspace-a/knowledge", "en");
    expect(await screen.findByRole("heading", { name: "Knowledge" })).toBeTruthy();
    expect(screen.getByRole("textbox", { name: "Search knowledge" })).toBeTruthy();
  });

  it("以单一资源筛选组织首页，点击检索进入全画布双模工作台", async () => {
    vi.mocked(rpc.listWorkspaceResourceStates).mockResolvedValue([{ userId: "admin", workspaceId: "workspace-a", kind: "knowledge", resourceId: shared.id, favorite: false, installed: true, revision: 1, updatedAt: "2026-08-13T10:00:00Z" }]);
    renderKnowledge("/w/workspace-a/knowledge");

    expect(await screen.findByRole("heading", { name: "Knowledge" })).toBeTruthy();
    await waitFor(() => expect(rpc.listWorkspaceKnowledgeBases).toHaveBeenCalledWith("workspace-a"));
    expect(screen.getByText(/检索使用已发布且索引就绪的文档/)).toBeTruthy();
    expect(await screen.findByRole("link", { name: "查看 Runbooks" })).toBeTruthy();
    expect(screen.queryByText(/订阅/)).toBeNull();
    expect(screen.queryByRole("button", { name: "搜索文档" })).toBeNull();
    const resourceSearch = screen.getByRole("textbox", { name: "搜索知识库" });
    expect(resourceSearch.closest('[data-slot="page-search"]')).toBeTruthy();
    const createButton = screen.getByRole("button", { name: "新建知识库" });
    fireEvent.click(createButton);
    const createDialog = screen.getByRole("dialog", { name: "新建知识库" });
    const createForm = within(createDialog).getByRole("textbox", { name: "知识库名称" }).closest("form");
    expect(within(createDialog).getByRole("button", { name: "创建知识库" }).getAttribute("form")).toBe(createForm?.id);
    fireEvent.click(screen.getByRole("button", { name: "取消" }));
    expect(screen.getAllByRole("row")).toHaveLength(3);

    fireEvent.click(screen.getByRole("button", { name: "检索知识内容" }));
    expect(await screen.findByRole("heading", { name: "你想检索什么知识？" })).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: "检索知识内容" })).toBeNull();
    expect(document.querySelector('[data-avatar-identity="assistant"]')).toBeTruthy();
    expect(screen.getByTestId("knowledge-location-pathname").textContent).toBe("/w/workspace-a/knowledge/search");
    expect(screen.getByTestId("knowledge-location-search").textContent).toBe("");
    expect(rpc.searchKnowledgeBases).not.toHaveBeenCalled();
  });

  it("资源筛选不触发远端检索；切到直接片段检索后显式提交调用 Hybrid Search 并支持并排预览原文", async () => {
    vi.mocked(rpc.searchKnowledgeBases).mockResolvedValue([
      {
        knowledgeBaseId: owned.id,
        documentId: "doc-1",
        documentRevisionId: "revision-1",
        chunkId: "chunk-1",
        title: "sandbox-gateway-design.md",
        content: "本节定义测试环境隔离网关的流量路由与并发上限。",
        score: 0.95,
      },
      {
        knowledgeBaseId: shared.id,
        documentId: "doc-2",
        documentRevisionId: "revision-2",
        chunkId: "chunk-2",
        title: "E2E 质量门禁规范",
        content: "提交前必须通过本地自动化测试门禁与桌面视口验收。",
        score: 0.91,
      },
    ]);
    const user = userEvent.setup();
    renderKnowledge("/w/workspace-a/knowledge");

    fireEvent.change(await screen.findByRole("textbox", { name: "搜索知识库" }), { target: { value: "Public" } });
    expect(screen.queryByText("Runbooks")).toBeNull();
    expect(screen.getByText("Public Standards")).toBeTruthy();
    expect(rpc.searchKnowledgeBases).not.toHaveBeenCalled();

    await user.click(screen.getByRole("button", { name: "检索知识内容" }));
    await user.click(await screen.findByRole("tab", { name: "直接片段检索" }));
    await user.type(screen.getByRole("textbox", { name: "检索已发布知识" }), "隔离网关");
    await user.click(screen.getByRole("button", { name: "检索" }));
    await waitFor(() => expect(rpc.searchKnowledgeBases).toHaveBeenCalledWith("隔离网关", 10));

    const hitButton = await screen.findByRole("button", { name: "sandbox-gateway-design.md" });
    expect(screen.getByText(/score|得分 0\.950/)).toBeTruthy();
    await user.click(hitButton);

    const split = await screen.findByRole("complementary", { name: "引用来源原文预览" });
    expect(await within(split).findByText("revision-1")).toBeTruthy();
    expect((await within(split).findByTestId("markdown-preview")).textContent).toContain("# Published Guide");
    expect(rpc.getKnowledgeDocumentRevision).toHaveBeenCalledWith(owned.id, "doc-1", "revision-1");
  });

  it("可见的团队知识库可直接打开并记录最近使用", async () => {
    vi.mocked(rpc.saveWorkspaceResourceState).mockResolvedValue({ userId: "admin", workspaceId: "workspace-a", kind: "knowledge", resourceId: shared.id, favorite: false, installed: false, lastOpenedAt: "2026-08-13T10:00:00Z", revision: 1, updatedAt: "2026-08-13T10:00:00Z" });
    renderKnowledge("/w/workspace-a/knowledge");

    fireEvent.click(await screen.findByRole("link", { name: "查看 Public Standards" }));
    await waitFor(() => expect(rpc.saveWorkspaceResourceState).toHaveBeenCalledWith({ workspaceId: "workspace-a", kind: "knowledge", resourceId: shared.id, favorite: false, installed: false, markOpened: true, expectedRevision: 0 }));
    expect(screen.queryByRole("button", { name: /订阅 Public Standards/ })).toBeNull();
  });

  it("按持久化打开时间展示最近使用并允许收藏", async () => {
    vi.mocked(rpc.listWorkspaceResourceStates).mockResolvedValue([{ userId: "admin", workspaceId: "workspace-a", kind: "knowledge", resourceId: owned.id, favorite: false, installed: false, lastOpenedAt: "2026-08-13T10:00:00Z", revision: 1, updatedAt: "2026-08-13T10:00:00Z" }]);
    vi.mocked(rpc.saveWorkspaceResourceState).mockResolvedValue({ userId: "admin", workspaceId: "workspace-a", kind: "knowledge", resourceId: owned.id, favorite: true, installed: false, lastOpenedAt: "2026-08-13T10:00:00Z", revision: 2, updatedAt: "2026-08-13T10:01:00Z" });
    renderKnowledge("/w/workspace-a/knowledge?view=recent");

    expect(await screen.findByRole("heading", { name: "Knowledge", level: 1 })).toBeTruthy();
    expect(await screen.findByRole("link", { name: "查看 Runbooks" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "收藏 Runbooks" }));
    await waitFor(() => expect(rpc.saveWorkspaceResourceState).toHaveBeenCalledWith({ workspaceId: "workspace-a", kind: "knowledge", resourceId: owned.id, favorite: true, installed: false, markOpened: false, expectedRevision: 1 }));
  });

  it("区分当前 Workspace 与授权 Release", async () => {
    renderKnowledge("/w/workspace-a/knowledge");
    expect((await screen.findAllByText("Runbooks")).length).toBeGreaterThan(0);
    expect(screen.getByText("Public Standards")).toBeTruthy();
    expect(screen.getAllByRole("row")).toHaveLength(3);
    expect(screen.queryByText("PostgreSQL authority")).toBeNull();
    expect(screen.getByRole("link", { name: "查看 Runbooks" }).getAttribute("href")).toBe("/w/workspace-a/knowledge/bases/base-a");
  });

  it("按真实 Owner 与授权拆分我的、Workspace、共享和 Public 视图", async () => {
    const otherWorkspace = { ...shared, id: "base-shared", ownerWorkspaceId: "workspace-b", scope: "workspace" as const, name: "Payments Handbook" };
    vi.mocked(rpc.listAccessibleKnowledgeBases).mockResolvedValue([owned, shared, otherWorkspace]);

    const mine = renderKnowledge("/w/workspace-a/knowledge?view=mine");
    expect(await screen.findByRole("heading", { name: "Knowledge", level: 1 })).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "知识类别" }).textContent).toContain("个人知识");
    expect(await screen.findByText("Runbooks")).toBeTruthy();
    expect(screen.queryByText("Public Standards")).toBeNull();
    mine.unmount();

    const sharedView = renderKnowledge("/w/workspace-a/knowledge?view=shared");
    expect(await screen.findByRole("heading", { name: "Knowledge", level: 1 })).toBeTruthy();
    expect(await screen.findByText("Payments Handbook")).toBeTruthy();
    expect(screen.queryByText("Public Standards")).toBeNull();
    sharedView.unmount();

    renderKnowledge("/w/workspace-a/knowledge?view=public");
    expect(await screen.findByRole("heading", { name: "Knowledge", level: 1 })).toBeTruthy();
    expect(await screen.findByText("Public Standards")).toBeTruthy();
    expect(screen.queryByText("Payments Handbook")).toBeNull();
  });

  it("所有新建入口默认 Workspace，且创建范围只提供 Workspace 和 Public", async () => {
    vi.mocked(rpc.listWorkspaceKnowledgeBases).mockResolvedValue([]);
    vi.mocked(rpc.listAccessibleKnowledgeBases).mockResolvedValue([]);
    renderKnowledge("/w/workspace-a/knowledge?category=personal");

    const openButtons = await screen.findAllByRole("button", { name: "新建知识库" });
    for (const button of openButtons) {
      fireEvent.click(button);
      const dialog = await screen.findByRole("dialog", { name: "新建知识库" });
      const scope = within(dialog).getByRole("combobox", { name: "可见范围" });
      expect(scope.textContent).toContain("Workspace · 当前空间");
      fireEvent.click(scope);
      expect(await screen.findByRole("option", { name: /Workspace/ })).toBeTruthy();
      expect(screen.getByRole("option", { name: /Public/ })).toBeTruthy();
      expect(screen.queryByRole("option", { name: /Self/ })).toBeNull();
      fireEvent.click(screen.getByRole("option", { name: /Public/ }));
      fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    }
  });

  it.each(["scope=self", "scope=", "scope=invalid", "scope=workspace&scope=public", "scope=public&scope=public"])(
    "新建链接的显式无效范围 %s 显示错误，不发起知识库请求",
    async (query) => {
      const search = `?view=mine&create=1&${query}`;
      renderKnowledge(`/w/workspace-a/knowledge${search}`);
      expect((await screen.findByRole("alert")).textContent).toContain("Knowledge 范围无效");
      expect(screen.getByTestId("knowledge-location-search").textContent).toBe(search);
      expect(screen.queryByRole("dialog")).toBeNull();
      expect(rpc.listWorkspaceKnowledgeBases).not.toHaveBeenCalled();
      expect(rpc.listAccessibleKnowledgeBases).not.toHaveBeenCalled();
      expect(rpc.listWorkspaceResourceStates).not.toHaveBeenCalled();
      expect(rpc.createManagedKnowledgeBase).not.toHaveBeenCalled();
    },
  );

  it.each([
    ["", "Workspace"],
    ["&scope=workspace", "Workspace"],
    ["&scope=public", "Public"],
  ])("新建链接 %s 打开对应范围的表单", async (query, label) => {
    renderKnowledge(`/w/workspace-a/knowledge?create=1${query}`);
    const dialog = await screen.findByRole("dialog", { name: "新建知识库" });
    expect(within(dialog).getByRole("combobox", { name: "可见范围" }).textContent).toContain(label);
  });

  it("默认提交 Workspace 并保留新建失败时的草稿", async () => {
    vi.mocked(rpc.createManagedKnowledgeBase).mockRejectedValue(new Error("create failed"));
    renderKnowledge("/w/workspace-a/knowledge");
    const buttons = await screen.findAllByRole("button", { name: "新建知识库" });
    fireEvent.click(buttons[0]);
    const dialog = await screen.findByRole("dialog", { name: "新建知识库" });
    const nameInput = within(dialog).getByRole("textbox", { name: "知识库名称" });
    fireEvent.change(nameInput, { target: { value: "保留草稿" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建知识库" }));
    await screen.findByRole("alert");
    expect(rpc.createManagedKnowledgeBase).toHaveBeenCalledWith(expect.objectContaining({ scope: "workspace", name: "保留草稿" }));
    expect(nameInput).toHaveProperty("value", "保留草稿");
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    fireEvent.click(buttons[0]);
    expect(within(await screen.findByRole("dialog", { name: "新建知识库" })).getByRole("textbox", { name: "知识库名称" })).toHaveProperty("value", "保留草稿");
  });

  it("选择 Public 后提交 public", async () => {
    vi.mocked(rpc.createManagedKnowledgeBase).mockRejectedValue(new Error("create failed"));
    renderKnowledge("/w/workspace-a/knowledge");
    fireEvent.click((await screen.findAllByRole("button", { name: "新建知识库" }))[0]);
    const dialog = await screen.findByRole("dialog", { name: "新建知识库" });
    fireEvent.change(within(dialog).getByRole("textbox", { name: "知识库名称" }), { target: { value: "公开规范" } });
    const scope = within(dialog).getByRole("combobox", { name: "可见范围" });
    fireEvent.click(scope);
    fireEvent.click(await screen.findByRole("option", { name: /Public/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "创建知识库" }));
    await screen.findByRole("alert");
    expect(rpc.createManagedKnowledgeBase).toHaveBeenCalledWith(expect.objectContaining({ scope: "public", name: "公开规范" }));
  });

  it("使用 Workspace public 元数据而不是固定 ID 限制 Public 写入", async () => {
    vi.mocked(rpc.getCurrentIdentity).mockResolvedValue({ userId: "workspace-admin", displayName: "Workspace Admin", isAdmin: false, isSystemAdmin: false, workspaceMemberships: [{ workspaceId: publicWorkspaceId, workspaceName: "Public", workspacePublic: true, role: "workspace_admin" }] });
    vi.mocked(rpc.listWorkspaceKnowledgeBases).mockResolvedValue([]);
    vi.mocked(rpc.listAccessibleKnowledgeBases).mockResolvedValue([]);
    const memberView = renderKnowledge(`/w/${publicWorkspaceId}/knowledge`);

    expect(await screen.findByRole("heading", { name: "Knowledge" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "新建知识库" })).toBeNull();
    memberView.unmount();

    vi.mocked(rpc.getCurrentIdentity).mockResolvedValue({ userId: "system-admin", displayName: "System Admin", isAdmin: true, isSystemAdmin: true, workspaceMemberships: [{ workspaceId: publicWorkspaceId, workspaceName: "Public", workspacePublic: true, role: "workspace_admin" }] });
    renderKnowledge(`/w/${publicWorkspaceId}/knowledge`);
    expect((await screen.findAllByRole("button", { name: "新建知识库" })).length).toBeGreaterThan(0);
  });

  it("不在用户知识库页暴露平台 Runtime 配置", async () => {
    vi.mocked(rpc.getCurrentIdentity).mockResolvedValue({ userId: "admin", displayName: "Admin", isAdmin: true, isSystemAdmin: true, workspaceMemberships: [{ workspaceId: "workspace-a", role: "workspace_admin" }] });
    vi.mocked(rpc.listWorkspaceKnowledgeBases).mockResolvedValue([]);
    vi.mocked(rpc.listAccessibleKnowledgeBases).mockResolvedValue([]);
    renderKnowledge("/w/workspace-a/knowledge?configure=backend");

    expect(await screen.findByRole("heading", { name: "Knowledge" })).toBeTruthy();
    expect(screen.queryByText("LightRAG Org Runtime")).toBeNull();
    expect(screen.queryByText("Base URL")).toBeNull();
    expect(screen.queryByText("Tenant ID")).toBeNull();
    expect(screen.queryByText("Embedding Model ID")).toBeNull();
    expect(screen.queryByText("Retrieve API Key")).toBeNull();
    expect(screen.queryByText("建立映射")).toBeNull();
  });

  it("从 Documents 根节点就地创建完整目录路径", async () => {
    const user = userEvent.setup();
    mockBaseDetail({ knowledgeBase: owned, grants: [], canManage: true });
    renderKnowledge("/w/workspace-a/knowledge/bases/base-a?tab=documents");

    await user.click(await screen.findByRole("button", { name: "在根目录中新建内容" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "新建目录" }));
    const path = screen.getByRole("textbox", { name: "目录路径" });
    fireEvent.change(path, { target: { value: "test/dir1/dir2" } });
    fireEvent.click(screen.getByRole("button", { name: "确认" }));

    await waitFor(() => expect(rpc.createKnowledgeFolder).toHaveBeenCalledWith({ knowledgeBaseId: "base-a", path: "test/dir1/dir2" }));
  });

  it("目录行上传继承目标目录", async () => {
    mockBaseDetail({ knowledgeBase: owned, grants: [], canManage: true });
    renderKnowledge("/w/workspace-a/knowledge/bases/base-a?tab=documents");
    const user = userEvent.setup();
    const tree = await screen.findByRole("navigation", { name: "知识库目录" });
    await user.click(within(tree).getByRole("button", { name: "在目录 architecture 中新建内容" }));
    await user.click(screen.getByRole("menuitem", { name: "上传文件" }));
    const file = new File(["# Uploaded"], "uploaded.md", { type: "text/markdown" });
    fireEvent.change(within(tree).getByLabelText("上传知识库文件至 architecture"), { target: { files: [file] } });
    await waitFor(() => expect(rpc.uploadKnowledgeDocument).toHaveBeenCalledWith({ knowledgeBaseId: "base-a", file, path: "architecture" }));
  });

  it("图谱 Tab 从真实 Graph 合同读取、恢复筛选参数并跳转来源版本", async () => {
    mockBaseDetail({ knowledgeBase: owned, grants: [], canManage: true });
    vi.mocked(rpc.listKnowledgeDocuments).mockResolvedValue([{ id: "doc-1", knowledgeBaseId: "base-a", path: "architecture/overview.md", title: "Guide", kind: "document", contentType: "text/markdown", revision: 2, draftRevision: 2, publishedRevisionId: "revision-1", draftDirty: true, indexStatus: "ready", updatedAt: "2026-08-13T09:00:00Z" }, { id: "doc-2", knowledgeBaseId: "base-a", path: "architecture/guide-2.md", title: "Guide 2", kind: "document", contentType: "text/markdown", revision: 1, draftRevision: 1, draftDirty: false, indexStatus: "ready", updatedAt: "2026-08-13T09:00:00Z" }]);
    vi.mocked(rpc.getKnowledgeGraph).mockResolvedValue({ nodes: [{ id: "entity-a", label: "Control Plane", entityType: "service", description: "协调知识索引。", sources: [{ documentId: "doc-1", versionId: "revision-1", documentRevisionId: "revision-1", chunkId: "chunk-1", title: "Guide", content: "Control Plane" }] }, { id: "entity-b", label: "Index Runtime", entityType: "service", description: "索引运行时。", sources: [] }], edges: [{ id: "edge-indexes", source: "entity-a", target: "entity-b", label: "indexes", description: "写入索引。", weight: 1, sources: [] }, { id: "edge-refreshes", source: "entity-a", target: "entity-a", label: "refreshes", description: "更新自己。", weight: 1, sources: [] }], isTruncated: true });
    const graph = renderKnowledge("/w/workspace-a/knowledge/bases/base-a?tab=graph&graph=control&depth=3&maxNodes=50");

    expect((await screen.findByRole("textbox", { name: "搜索图谱实体" }) as HTMLInputElement).value).toBe("control");
    expect(rpc.getKnowledgeGraph).toHaveBeenCalledWith({ knowledgeBaseId: "base-a", query: "control", maxDepth: 3, maxNodes: 50 });
    expect(await screen.findByText(/结果已截断/)).toBeTruthy();
    expect(await screen.findAllByRole("group", { name: /关系：/ })).toHaveLength(2);
    expect([...graph.container.querySelectorAll("svg path[marker-end]")].some((path) => path.getAttribute("d")?.includes("NaN"))).toBe(false);
    fireEvent.click(screen.getByRole("group", { name: "关系：indexes" }));
    expect(screen.getByRole("heading", { name: "Control Plane → Index Runtime" })).toBeTruthy();
    fireEvent.click(screen.getByRole("group", { name: "实体：Control Plane" }));
    fireEvent.click(screen.getByRole("button", { name: /Guide/ }));
    await waitFor(() => expect(rpc.getKnowledgeDocumentRevision).toHaveBeenCalledWith("base-a", "doc-1", "revision-1"));
    expect(screen.getByTestId("knowledge-location-search").textContent).toContain("revisionId=revision-1");
    expect(await screen.findByRole("heading", { name: "Guide" })).toBeTruthy();
  });

  it("图谱分别呈现未启用、后端不可用和无权限状态", async () => {
    mockBaseDetail({ knowledgeBase: owned, grants: [], canManage: true });
    const unavailable = Object.assign(new Error("backend down"), { status: 502, code: "knowledge.backend_unavailable" });
    vi.mocked(rpc.getKnowledgeGraph)
      .mockRejectedValueOnce(Object.assign(new Error("unsupported"), { status: 501, code: "knowledge.graph_unsupported" }))
      .mockRejectedValueOnce(unavailable)
      .mockResolvedValueOnce({ nodes: [{ id: "entity-recovered", label: "Recovered", entityType: "service", description: "", sources: [] }], edges: [], isTruncated: false })
      .mockRejectedValueOnce(Object.assign(new Error("forbidden"), { status: 403 }));
    const first = renderKnowledge("/w/workspace-a/knowledge/bases/base-a?tab=graph");
    expect(await screen.findByText("图谱服务尚未启用")).toBeTruthy();
    first.unmount();
    const second = renderKnowledge("/w/workspace-a/knowledge/bases/base-a?tab=graph");
    expect(await screen.findByText("图谱后端当前不可用")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByRole("group", { name: "实体：Recovered" })).toBeTruthy();
    second.unmount();
    renderKnowledge("/w/workspace-a/knowledge/bases/base-a?tab=graph");
    expect(await screen.findByText("你没有查看此知识图谱的权限")).toBeTruthy();
  });

  it("图谱重新查询失败时隐藏已选来源，并区分空图与无命中", async () => {
    mockBaseDetail({ knowledgeBase: owned, grants: [], canManage: true });
    vi.mocked(rpc.getKnowledgeGraph).mockResolvedValueOnce({ nodes: [{ id: "entity-a", label: "Control Plane", entityType: "service", description: "协调知识索引。", sources: [{ documentId: "doc-1", versionId: "revision-1", documentRevisionId: "revision-1", chunkId: "chunk-1", title: "Guide", content: "Control Plane" }] }], edges: [], isTruncated: false }).mockRejectedValueOnce(Object.assign(new Error("forbidden"), { status: 403 }));
    const graph = renderKnowledge("/w/workspace-a/knowledge/bases/base-a?tab=graph");
    fireEvent.click(await screen.findByRole("group", { name: "实体：Control Plane" }));
    expect(screen.getByRole("button", { name: /Guide/ })).toBeTruthy();
    fireEvent.change(screen.getByRole("textbox", { name: "搜索图谱实体" }), { target: { value: "other" } });
    fireEvent.click(screen.getByRole("button", { name: "搜索" }));
    expect(await screen.findByText("你没有查看此知识图谱的权限")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Guide/ })).toBeNull();
    graph.unmount();
    vi.mocked(rpc.getKnowledgeGraph).mockResolvedValue({ nodes: [], edges: [], isTruncated: false });
    const empty = renderKnowledge("/w/workspace-a/knowledge/bases/base-a?tab=graph");
    expect(await screen.findByText("还没有可展示的知识关系")).toBeTruthy();
    empty.unmount();
    renderKnowledge("/w/workspace-a/knowledge/bases/base-a?tab=graph&graph=missing");
    expect(await screen.findByText("未找到匹配的知识关系")).toBeTruthy();
  });

  it("同一拓扑刷新保留调整后的位置与所选实体来源", async () => {
    mockBaseDetail({ knowledgeBase: owned, grants: [], canManage: true });
    const initial = { nodes: [{ id: "entity-a", label: "Control Plane", entityType: "service", description: "协调知识索引。", sources: [{ documentId: "doc-1", versionId: "revision-1", documentRevisionId: "revision-1", chunkId: "chunk-1", title: "Guide", content: "Control Plane" }] }, { id: "entity-b", label: "Index Runtime", entityType: "service", description: "索引运行时。", sources: [] }, { id: "entity-c", label: "Policy Engine", entityType: "service", description: "策略运行时。", sources: [] }], edges: [{ id: "edge-indexes", source: "entity-a", target: "entity-b", label: "indexes", description: "写入索引。", weight: 1, sources: [] }, { id: "edge-governs", source: "entity-a", target: "entity-c", label: "governs", description: "施加策略。", weight: 1, sources: [] }], isTruncated: false };
    vi.mocked(rpc.getKnowledgeGraph).mockResolvedValueOnce(initial).mockResolvedValueOnce({ ...initial, nodes: initial.nodes.map((node) => node.id === "entity-a" ? { ...node, description: "刷新后的描述。" } : node) });
    const graph = renderKnowledge("/w/workspace-a/knowledge/bases/base-a?tab=graph");
    const node = await screen.findByRole("group", { name: "实体：Control Plane" });
    fireEvent.click(screen.getByRole("group", { name: "实体：Control Plane" }));
    expect(screen.getByRole("button", { name: /Guide/ })).toBeTruthy();
    expect(screen.getByText("聚焦 3 个实体")).toBeTruthy();
    const initialTransform = (screen.getByRole("group", { name: "实体：Control Plane" }) as HTMLElement).style.transform;
    fireEvent.keyDown(screen.getByRole("group", { name: "实体：Control Plane" }), { key: "ArrowRight" });
    await waitFor(() => expect((screen.getByRole("group", { name: "实体：Control Plane" }) as HTMLElement).style.transform).not.toBe(initialTransform));
    const movedTransform = (screen.getByRole("group", { name: "实体：Control Plane" }) as HTMLElement).style.transform;

    await graph.client.invalidateQueries({ queryKey: ["knowledge-graph", "base-a"] });
    await waitFor(() => expect(rpc.getKnowledgeGraph).toHaveBeenCalledTimes(2));

    expect((screen.getByRole("group", { name: "实体：Control Plane" }) as HTMLElement).style.transform).toBe(movedTransform);
    expect(screen.getByRole("button", { name: /Guide/ })).toBeTruthy();
    expect(screen.getByText("刷新后的描述。")).toBeTruthy();
    fireEvent.keyDown(screen.getByRole("group", { name: "实体：Control Plane" }), { key: "Escape" });
    expect(screen.queryByRole("complementary", { name: "图谱详情" })).toBeNull();
    fireEvent.keyDown(screen.getByRole("group", { name: "实体：Control Plane" }), { key: "Enter" });
    expect(screen.getByRole("button", { name: /Guide/ })).toBeTruthy();
  });

  it("旧 Project Knowledge 深链回到统一知识库", async () => {
    renderKnowledge("/w/workspace-a/knowledge/projects/project-old");
    expect((await screen.findAllByText("Runbooks")).length).toBeGreaterThan(0);
    expect(screen.queryByText("Project Knowledge")).toBeNull();
  });
});

it("刷新 LightRAG 失败时保留正文但移除先前成功结论", async () => {
  mockBaseDetail({ knowledgeBase: owned, grants: [], canManage: true });
  const current = await rpc.getKnowledgeDocument("base-a", "doc-1");
  vi.mocked(rpc.getKnowledgeDocument).mockResolvedValue({ ...current, draftDirty: false, indexing: { revisionId: "revision-1", status: "ready", checkedAt: "2026-09-10T00:00:00Z", currentRevision: true } });
  renderKnowledge("/w/workspace-a/knowledge/bases/base-a/documents/doc-1");
  await screen.findByText("同步完成");
  vi.mocked(rpc.getKnowledgeDocument).mockRejectedValueOnce(new Error("temporarily unavailable"));
  fireEvent.click(screen.getByRole("button", { name: "刷新同步状态" }));
  await screen.findByText("暂时无法核对知识索引状态，请稍后刷新。");
  expect(screen.queryByText("同步完成")).toBeNull();
  expect(screen.getByTestId("markdown-preview").textContent).toContain("# Old Guide");
});

it("文档刷新返回 403 时撤下已加载正文", async () => {
  mockBaseDetail({ knowledgeBase: owned, grants: [], canManage: true });
  renderKnowledge("/w/workspace-a/knowledge/bases/base-a/documents/doc-1");
  expect((await screen.findByTestId("markdown-preview")).textContent).toContain("# Old Guide");
  vi.mocked(rpc.getKnowledgeDocument).mockRejectedValueOnce(new rpc.HTTPClientError(403, "forbidden", "访问已撤销"));
  fireEvent.click(screen.getByRole("button", { name: "刷新同步状态" }));
  await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("无法读取文档当前账号没有执行此操作的权限。"));
  expect(screen.queryByTestId("markdown-preview")).toBeNull();
});

it("索引恢复使用数据面核对版本；共享读者没有恢复入口", async () => {
  mockBaseDetail({ knowledgeBase: owned, grants: [], canManage: true });
  const current = await rpc.getKnowledgeDocument("base-a", "doc-1");
  vi.mocked(rpc.getKnowledgeDocument).mockResolvedValue({ ...current, draftDirty: false, indexing: { revisionId: "failed-version", status: "failed", checkedAt: "2026-09-11T00:00:00Z", failureReason: "上游限流", currentRevision: true } });
  vi.mocked(rpc.retryKnowledgeDocumentIndex).mockResolvedValue({ id: "failed-version", documentId: "doc-1", revisionNumber: 2, title: "Guide", status: "queued", createdAt: "2026-09-11T00:01:00Z" });
  const first = renderKnowledge("/w/workspace-a/knowledge/bases/base-a/documents/doc-1");
  fireEvent.click(await screen.findByRole("button", { name: "重试索引" }));
  await waitFor(() => expect(rpc.retryKnowledgeDocumentIndex).toHaveBeenCalledWith({ knowledgeBaseId: "base-a", documentId: "doc-1", expectedRevisionId: "failed-version" }));
  first.unmount();
  mockBaseDetail({ knowledgeBase: owned, grants: [], canManage: false });
  vi.mocked(rpc.getKnowledgeDocument).mockResolvedValue({ ...current, canManage: false, indexing: { revisionId: "failed-version", status: "failed", currentRevision: true } });
  renderKnowledge("/w/workspace-b/knowledge/bases/base-a/documents/doc-1");
  expect(screen.queryByRole("button", { name: "重试索引" })).toBeNull();
});

describe("知识图谱探索工作台", () => {
  function loadGraph() {
    mockBaseDetail({ knowledgeBase: owned, grants: [], canManage: true });
    vi.mocked(rpc.getKnowledgeGraph).mockResolvedValue({
      nodes: ["Alpha", "Beta", "Gamma", "Isolated"].map((label, index) => ({ id: label, label, entityType: index === 1 ? "concept" : "service", description: `${label} description`, sources: [] })),
      edges: [["Alpha", "Beta"], ["Beta", "Gamma"]].map(([source, target], index) => ({ id: String(index), source, target, label: "related", description: "", weight: 1, sources: [] })),
      isTruncated: true,
    });
  }

  it("StrictMode 重跑 effect 后仍完成首次视口适配", async () => {
    loadGraph();
    renderKnowledge("/w/workspace-a/knowledge/bases/base-a?tab=graph", "zh-CN", true);
    await screen.findByRole("group", { name: "实体：Alpha" });
    await waitFor(() => {
      const viewport = document.querySelector<HTMLElement>(".react-flow__viewport");
      expect(viewport?.style.transform).toMatch(/translate/);
      expect(viewport?.style.transform).not.toBe("translate(0px,0px) scale(1)");
    });
  });

  it("文档入口不请求图谱，切换往返保留筛选、选择和手动位置", async () => {
    loadGraph();
    renderKnowledge("/w/workspace-a/knowledge/bases/base-a");
    await screen.findByRole("tab", { name: "知识图谱" });
    expect(rpc.getKnowledgeGraph).not.toHaveBeenCalled();
    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "知识图谱" }));
    const node = await screen.findByRole("group", { name: "实体：Alpha" });
    fireEvent.click(node);
    await user.click(screen.getByRole("button", { name: "图谱显示设置" }));
    fireEvent.change(screen.getByRole("textbox", { name: "筛选已加载节点" }), { target: { value: "Alpha" } });
    await user.click(screen.getByRole("button", { name: "关闭图谱显示设置" }));
    const initial = node.style.transform;
    fireEvent.keyDown(node, { key: "ArrowRight" });
    await waitFor(() => expect(node.style.transform).not.toBe(initial));
    const moved = node.style.transform;
    await user.click(screen.getByRole("tab", { name: /^文档/ }));
    expect(screen.queryByRole("group", { name: "实体：Alpha" })).toBeNull();
    await user.click(screen.getByRole("tab", { name: "知识图谱" }));
    expect(screen.getByRole("heading", { name: "Alpha" })).toBeTruthy();
    expect(screen.getByRole("group", { name: "实体：Alpha" }).style.transform).toBe(moved);
    await user.click(screen.getByRole("button", { name: "图谱显示设置" }));
    expect((screen.getByRole("textbox", { name: "筛选已加载节点" }) as HTMLInputElement).value).toBe("Alpha");
  });

  it("独立详情返回时恢复图谱探索状态，拓扑变化时舍弃旧选择和位置", async () => {
    loadGraph();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const controls = { query: "", maxDepth: 2, maxNodes: 50, onQuery: vi.fn(), onMaxDepth: vi.fn(), onMaxNodes: vi.fn() };
    const panel = (show: boolean) => <ConsolePreferencesProvider><QueryClientProvider client={client}>{show && <KnowledgeGraphPanel knowledgeBaseId="base-a" controls={controls} onOpenSource={vi.fn()} />}</QueryClientProvider></ConsolePreferencesProvider>;
    const view = render(panel(true));
    const user = userEvent.setup();
    const node = await screen.findByRole("group", { name: "实体：Alpha" });
    fireEvent.click(node);
    await user.click(screen.getByRole("button", { name: "图谱显示设置" }));
    fireEvent.change(screen.getByRole("textbox", { name: "筛选已加载节点" }), { target: { value: "Alpha" } });
    await user.click(screen.getByRole("button", { name: "关闭图谱显示设置" }));
    fireEvent.keyDown(node, { key: "ArrowRight" });
    await waitFor(() => expect(node.style.transform).toMatch(/translate\(.*px/));
    const position = node.style.transform;
    const viewport = document.querySelector<HTMLElement>(".react-flow__viewport");
    const beforeZoom = viewport?.style.transform;
    await user.click(screen.getByRole("button", { name: "放大图谱" }));
    await waitFor(() => expect(viewport?.style.transform).not.toBe(beforeZoom));
    const transform = viewport?.style.transform;

    view.rerender(panel(false));
    expect(screen.queryByRole("group", { name: "实体：Alpha" })).toBeNull();
    view.rerender(panel(true));
    expect(await screen.findByRole("heading", { name: "Alpha" })).toBeTruthy();
    expect(screen.getByRole("group", { name: "实体：Alpha" }).style.transform).toBe(position);
    await waitFor(() => expect(document.querySelector<HTMLElement>(".react-flow__viewport")?.style.transform).toBe(transform));
    await user.click(screen.getByRole("button", { name: "图谱显示设置" }));
    expect((screen.getByRole("textbox", { name: "筛选已加载节点" }) as HTMLInputElement).value).toBe("Alpha");
    await user.click(screen.getByRole("button", { name: "关闭图谱显示设置" }));

    client.setQueryData(["knowledge-graph", "base-a", "", 2, 50], {
      nodes: [{ id: "beta", label: "Beta", entityType: "concept", description: "", sources: [] }],
      edges: [], isTruncated: false,
    });
    expect(await screen.findByRole("group", { name: "实体：Beta" })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "Alpha" })).toBeNull();
  });

  it("局部探索逐层展示已加载邻居，不产生额外服务端搜索", async () => {
    loadGraph();
    renderKnowledge("/w/workspace-a/knowledge/bases/base-a?tab=graph");
    fireEvent.click(await screen.findByRole("group", { name: "实体：Alpha" }));
    fireEvent.click(screen.getByRole("button", { name: "以此节点探索" }));
    await waitFor(() => expect(screen.queryByRole("group", { name: "实体：Gamma" })).toBeNull());
    expect(screen.getByRole("group", { name: "实体：Beta" })).toBeTruthy();
    expect(screen.queryByRole("group", { name: "实体：Isolated" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "展开外围邻居" }));
    expect(await screen.findByRole("group", { name: "实体：Gamma" })).toBeTruthy();
    expect((screen.getByRole("button", { name: "已展示全部已加载邻居" }) as HTMLButtonElement).disabled).toBe(true);
    expect(rpc.getKnowledgeGraph).toHaveBeenCalledTimes(1);
    expect(screen.getByText("仅在已加载范围内探索")).toBeTruthy();
  });

  it("移动端可从内联证据详情进入局部探索", async () => {
    vi.mocked(window.matchMedia).mockImplementation(query => ({ matches: false, media: query, onchange: null, addListener: vi.fn(), removeListener: vi.fn(), addEventListener: vi.fn(), removeEventListener: vi.fn(), dispatchEvent: vi.fn() }));
    loadGraph();
    renderKnowledge("/w/workspace-a/knowledge/bases/base-a?tab=graph");
    await screen.findByRole("group", { name: "实体：Alpha" });
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Alpha" }));
    expect(screen.getByRole("complementary", { name: "图谱知识与证据" })).toBeTruthy();
    expect(screen.getByRole("heading", { name: "Alpha" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "以此节点探索" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByRole("tab", { name: "局部探索" }).getAttribute("aria-selected")).toBe("true");
  });
});

it("收藏逐项等待，失败后保留原值并可重试", async () => {
  let rejectSave!: (error: Error) => void;
  vi.mocked(rpc.saveWorkspaceResourceState).mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectSave = reject; }));
  renderKnowledge("/w/workspace-a/knowledge");
  const button = await screen.findByRole("button", { name: "收藏 Runbooks" });
  fireEvent.click(button);
  await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(true));
  fireEvent.click(button);
  expect(rpc.saveWorkspaceResourceState).toHaveBeenCalledTimes(1);
  expect((screen.getByRole("button", { name: "收藏 Public Standards" }) as HTMLButtonElement).disabled).toBe(false);
  rejectSave(new Error("offline"));
  await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
  expect(screen.getByRole("button", { name: "收藏 Runbooks" })).toBeTruthy();
  vi.mocked(rpc.saveWorkspaceResourceState).mockRejectedValue(new Error("offline"));
  fireEvent.click(button);
  await waitFor(() => expect(rpc.saveWorkspaceResourceState).toHaveBeenCalledTimes(2));
});

it("consumes the create intent without keeping a URL command that reopens a dismissed form", async () => {
  renderKnowledge("/w/workspace-a/knowledge?create=1&scope=workspace&view=mine");
  await screen.findByRole("dialog", { name: "新建知识库" });
  await waitFor(() => expect(screen.getByTestId("knowledge-location-search").textContent).toBe("?category=personal"));
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  expect(screen.queryByRole("dialog", { name: "新建知识库" })).toBeNull();
  expect(screen.getByTestId("knowledge-location-search").textContent).not.toContain("create");
});
