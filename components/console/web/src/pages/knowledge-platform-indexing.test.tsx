// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import * as api from "../lib/http-api";
import type { KnowledgeDocumentDetail, ManagedKnowledgeBase } from "../lib/types";
import { KnowledgeHomePage } from "./knowledge-page";
import { KnowledgeDocumentPage } from "./knowledge-document-page";

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn());
vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", async importOriginal => ({
  ...await importOriginal<typeof import("../lib/http-api")>(),
  getCurrentIdentity: mockGetCurrentIdentity, listWorkspaceKnowledgeBases: vi.fn(),
  listAccessibleKnowledgeBases: vi.fn(), listWorkspaceResourceStates: vi.fn(),
  createManagedKnowledgeBase: vi.fn(), getManagedKnowledgeBase: vi.fn(),
  getKnowledgeDocument: vi.fn(), listKnowledgeFolders: vi.fn(),
  listKnowledgeDocumentHistory: vi.fn(), retryKnowledgeDocumentIndex: vi.fn(),
}));

const base: ManagedKnowledgeBase = {
  id: "base", organizationId: "org", ownerWorkspaceId: "workspace", scope: "workspace",
  name: "团队知识", status: "active", revision: 1, createdBy: "admin",
  createdAt: "2026-11-15T00:00:00Z", updatedAt: "2026-11-15T00:00:00Z",
};
const document: KnowledgeDocumentDetail = {
  id: "document", knowledgeBaseId: "base", title: "操作指引", kind: "document", contentType: "text/markdown",
  content: "团队操作指引", revision: 1, draftRevision: 1, currentRevisionId: "saved-version",
  publishedRevisionId: "saved-version", draftDirty: false, canManage: true, indexStatus: "failed",
  updatedAt: "2026-11-15T00:00:00Z",
  indexing: { revisionId: "saved-version", status: "failed", checkedAt: "2026-11-15T00:00:00Z", currentRevision: true },
};

beforeAll(async () => { await import("../components/knowledge-rich-markdown"); });

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.setItem("fusion-language", "zh-CN");
  vi.mocked(api.getCurrentIdentity).mockResolvedValue({ userId: "admin", displayName: "Workspace Admin", isAdmin: false, workspaceMemberships: [{ workspaceId: "workspace", role: "workspace_admin" }] });
  vi.mocked(api.listWorkspaceKnowledgeBases).mockResolvedValue([base]);
  vi.mocked(api.listAccessibleKnowledgeBases).mockResolvedValue([base]);
  vi.mocked(api.listWorkspaceResourceStates).mockResolvedValue([]);
  vi.mocked(api.getManagedKnowledgeBase).mockResolvedValue({ knowledgeBase: base, grants: [], canManage: true });
  vi.mocked(api.listKnowledgeFolders).mockResolvedValue([]);
  vi.mocked(api.listKnowledgeDocumentHistory).mockResolvedValue([]);
  vi.mocked(api.getKnowledgeDocument).mockResolvedValue(document);
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

function renderPage(path: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><Routes>
    <Route path="/w/:workspaceId/knowledge" element={<KnowledgeHomePage />} />
    <Route path="/w/:workspaceId/knowledge/bases/:knowledgeBaseId/documents/:documentId" element={<KnowledgeDocumentPage />} />
  </Routes></MemoryRouter></QueryClientProvider></ConsolePreferencesProvider>);
}

describe("工作区知识仅呈现内容与索引结果", () => {
  it.each(["workspace", "public"] as const)("创建 %s 知识库不读取模型凭据或发送模型配置", async scope => {
    const fetch = vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("unexpected network request"));
    vi.mocked(api.createManagedKnowledgeBase).mockRejectedValue(new Error("create failed"));
    renderPage("/w/workspace/knowledge?create=1");
    const dialog = await screen.findByRole("dialog", { name: "新建知识库" });
    expect(within(dialog).getAllByRole("combobox")).toHaveLength(1);
    expect(within(dialog).queryByText(/Embedding|索引模型|API Key/)).toBeNull();
    if (scope === "public") {
      fireEvent.click(within(dialog).getByRole("combobox", { name: "可见范围" }));
      fireEvent.click(await screen.findByRole("option", { name: /Public/ }));
    }
    fireEvent.change(within(dialog).getByRole("textbox", { name: "知识库名称" }), { target: { value: "新知识库" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建知识库" }));
    await screen.findByRole("alert");
    expect(api.createManagedKnowledgeBase).toHaveBeenCalledExactlyOnceWith({ ownerWorkspaceId: "workspace", scope, name: "新知识库", description: "" });
    expect(within(dialog).getByRole("textbox", { name: "知识库名称" })).toHaveProperty("value", "新知识库");
    expect(fetch).not.toHaveBeenCalled();
  });

  it.each(["model_authentication_failed", "embedding_dimension_mismatch"])("%s 保留内容与重试入口，由平台管理员处理配置", async failureReason => {
    vi.mocked(api.getKnowledgeDocument).mockResolvedValue({ ...document, indexing: { ...document.indexing!, failureReason } });
    vi.mocked(api.retryKnowledgeDocumentIndex).mockResolvedValue({ id: "saved-version", documentId: "document", revisionNumber: 1, title: document.title, status: "queued", createdAt: "2026-11-15T00:00:00Z" });
    const user = userEvent.setup();
    renderPage("/w/workspace/knowledge/bases/base/documents/document");
    expect(await screen.findByText(/联系平台管理员处理后重试/)).toBeTruthy();
    expect(await screen.findByText(document.content)).toBeTruthy();
    expect(screen.queryByText(/Embedding|向量维度|检查.*Key|配置.*密钥/)).toBeNull();
    const retry = screen.getByRole("button", { name: "重试索引" });
    expect(retry).toHaveProperty("disabled", false);
    await user.click(retry);
    await waitFor(() => expect(api.retryKnowledgeDocumentIndex).toHaveBeenCalledExactlyOnceWith({ knowledgeBaseId: "base", documentId: "document", expectedRevisionId: "saved-version" }));
    expect(screen.getByRole("heading", { name: document.title, level: 1 })).toBeTruthy();
  });
});
