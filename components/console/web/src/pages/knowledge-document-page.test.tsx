// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Link, MemoryRouter, Route, Routes } from "react-router-dom";
import type { KnowledgeDocumentDetail, KnowledgeDocumentRevision, ManagedKnowledgeBaseDetail } from "../lib/types";
import { KnowledgeDocumentPage } from "./knowledge-document-page";

const rpc = vi.hoisted(() => ({
  getKnowledgeDocument: vi.fn(), getManagedKnowledgeBase: vi.fn(), getKnowledgeDocumentRevision: vi.fn(),
  listKnowledgeDocumentHistory: vi.fn(), listKnowledgeFolders: vi.fn(), saveKnowledgeDocument: vi.fn(),
  publishKnowledgeDocument: vi.fn(), retryKnowledgeDocumentIndex: vi.fn(), restoreKnowledgeDocumentRevision: vi.fn(),
  archiveKnowledgeDocument: vi.fn(), moveKnowledgeDocument: vi.fn(),
}));
vi.mock("../lib/http-api", () => ({ ...rpc, HTTPClientError: class extends Error { constructor(public status = 403) { super("HTTP failure"); } } }));
vi.mock("./knowledge-page", () => ({ KnowledgeLoading: ({ label }: { label: string }) => <p role="status">{label}</p>, KnowledgeError: ({ title, detail }: { title: string; detail: string }) => <p role="alert">{title} {detail}</p> }));
vi.mock("./knowledge-base-page", () => ({ knowledgeSourceLabel: (doc: KnowledgeDocumentDetail) => doc.sourceKind ?? "未知来源" }));
vi.mock("../components/knowledge-document-status", () => ({ KnowledgeDocumentSyncStatus: () => <div data-testid="sync-status"/>, knowledgePublicationState: () => ({ disabled: false }) }));
vi.mock("../components/knowledge-rich-markdown", () => ({ KnowledgeRichMarkdown: ({ content }: { content: string }) => <div data-testid="rendered-markdown">{content}</div> }));
vi.mock("../components/knowledge-monaco-preview", () => ({ KnowledgeMonacoPreview: ({ value }: { value: string }) => <div>{value}</div> }));
// 模拟 Monaco 的受控值和变更合同；测试只通过页面按钮与 API 断言业务行为。
vi.mock("../components/knowledge-markdown-editor", () => ({ KnowledgeMarkdownEditor: ({ value, onChange, onSave, disabled }: { value: string; onChange: (value: string) => void; onSave: () => void; disabled: boolean }) => <div><textarea aria-label="Markdown 正文" value={value} disabled={disabled} onChange={event => onChange(event.target.value)}/><button type="button" onClick={onSave} disabled={disabled}>编辑器保存快捷键</button></div> }));

const base: ManagedKnowledgeBaseDetail = { knowledgeBase: { id: "base-a", organizationId: "org", ownerWorkspaceId: "ws", scope: "workspace", name: "产品知识", status: "active", revision: 1, createdBy: "admin", createdAt: "2026-09-01T00:00:00Z", updatedAt: "2026-09-01T00:00:00Z" }, grants: [], canManage: true };
const document: KnowledgeDocumentDetail = { id: "doc-1", knowledgeBaseId: "base-a", folderPath: "architecture", title: "文档标题", kind: "document", sourceKind: "manual", contentType: "text/markdown", revision: 2, draftRevision: 2, publishedRevisionId: "rev-2", draftDirty: true, indexStatus: "ready", updatedAt: "2026-09-24T00:00:00Z", content: "公开已发布正文", canManage: true };
const published: KnowledgeDocumentRevision = { id: "rev-2", documentId: "doc-1", revisionNumber: 2, title: "文档标题", path: "architecture/overview.md", content: "公开已发布正文", contentType: "text/markdown", status: "ready", createdAt: "2026-09-23T00:00:00Z" };
const historical: KnowledgeDocumentRevision = { ...published, id: "rev-1", revisionNumber: 1, content: "旧版引用正文" };

beforeEach(() => {
  rpc.getKnowledgeDocument.mockImplementation(async (_base: string, id: string) => ({ ...document, id, content: id === "doc-2" ? "第二篇草稿" : document.content }));
  rpc.getManagedKnowledgeBase.mockResolvedValue(base);
  rpc.getKnowledgeDocumentRevision.mockImplementation(async (_base: string, _id: string, revisionId: string) => revisionId === "rev-1" ? historical : published);
  rpc.listKnowledgeDocumentHistory.mockResolvedValue([published, historical]);
  rpc.listKnowledgeFolders.mockResolvedValue([]);
  rpc.saveKnowledgeDocument.mockResolvedValue({ ...document, revision: 3, draftRevision: 3 });
  rpc.publishKnowledgeDocument.mockResolvedValue({ ...published, id: "rev-3" });
});
afterEach(() => { cleanup(); Object.values(rpc).forEach(mock => mock.mockReset()); });

function renderDocument(path = "/w/ws/knowledge/bases/base-a/documents/doc-1") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><nav><Link to="/w/ws/knowledge/bases/base-a/documents/doc-1">第一篇</Link><Link to="/w/ws/knowledge/bases/base-a/documents/doc-2">第二篇</Link></nav><Routes><Route path="/w/:workspaceId/knowledge/bases/:knowledgeBaseId/documents/:documentId" element={<KnowledgeDocumentPage/>}/></Routes></MemoryRouter></QueryClientProvider>);
}

describe("KnowledgeDocumentPage", () => {
  it("reads the latest saved content even before indexing completes", async () => {
    rpc.getKnowledgeDocument.mockResolvedValueOnce({ ...document, indexStatus: "pending" });
    renderDocument();
    expect(await screen.findByText("公开已发布正文")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "发布新版本" })).toBeNull();
  });

  it("allows a legacy document without a version to be saved for indexing", async () => {
    rpc.getKnowledgeDocument.mockResolvedValueOnce({ ...document, currentRevisionId: undefined, publishedRevisionId: undefined });
    const user = userEvent.setup(); renderDocument();
    await user.click(await screen.findByRole("button", { name: "编辑文档" }));
    await user.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(rpc.saveKnowledgeDocument).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 2, content: document.content })));
  });

  it("saves an existing document draft with its stable id and revision, without publishing", async () => {
    const user = userEvent.setup(); renderDocument();
    await user.click(await screen.findByRole("button", { name: "编辑文档" }));
    await user.clear(await screen.findByRole("textbox", { name: "Markdown 正文" }));
    await user.type(screen.getByRole("textbox", { name: "Markdown 正文" }), "更新正文");
    await user.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(rpc.saveKnowledgeDocument).toHaveBeenCalledWith({ knowledgeBaseId: "base-a", documentId: "doc-1", title: "文档标题", content: "更新正文", contentType: "text/markdown", expectedRevision: 2 }));
    expect(screen.queryByRole("button", { name: "发布新版本" })).toBeNull();
  });

  it.each(["保存失败", "版本冲突"]) ("keeps edited content after %s", async (message) => {
    rpc.saveKnowledgeDocument.mockRejectedValueOnce(new Error(message));
    const user = userEvent.setup(); renderDocument();
    await user.click(await screen.findByRole("button", { name: "编辑文档" }));
    await user.clear(await screen.findByRole("textbox", { name: "Markdown 正文" }));
    await user.type(screen.getByRole("textbox", { name: "Markdown 正文" }), "未保存的重要内容");
    await user.click(screen.getByRole("button", { name: "保存" }));
    expect((await screen.findByRole("alert")).textContent).toContain("修改保留");
    expect((screen.getByRole("textbox", { name: "Markdown 正文" }) as HTMLTextAreaElement).value).toBe("未保存的重要内容");
  });

  it("reloads after a conflict without replacing the user's edits", async () => {
    const { HTTPClientError } = await import("../lib/http-api");
    rpc.saveKnowledgeDocument.mockRejectedValueOnce(new HTTPClientError(409, "conflict", "conflict"));
    const user = userEvent.setup(); renderDocument();
    await user.click(await screen.findByRole("button", { name: "编辑文档" }));
    await user.clear(await screen.findByRole("textbox", { name: "Markdown 正文" }));
    await user.type(screen.getByRole("textbox", { name: "Markdown 正文" }), "保留的内容");
    await user.click(screen.getByRole("button", { name: "保存" }));
    expect((await screen.findByRole("alert")).textContent).toContain("保存冲突或索引尚未完成");
    await waitFor(() => expect(rpc.getKnowledgeDocument).toHaveBeenCalledTimes(2));
    expect((screen.getByRole("textbox", { name: "Markdown 正文" }) as HTMLTextAreaElement).value).toBe("保留的内容");
  });

  it("keeps an explicit historical revision even when the latest is available", async () => {
    renderDocument("/w/ws/knowledge/bases/base-a/documents/doc-1?revisionId=rev-1");
    expect(await screen.findByText("旧版引用正文")).toBeTruthy();
    expect(screen.queryByText("公开已发布正文")).toBeNull();
    expect(rpc.getKnowledgeDocumentRevision).toHaveBeenCalledWith("base-a", "doc-1", "rev-1");
  });

  it("shows a historical revision read failure without falling back to the latest content", async () => {
    rpc.getKnowledgeDocumentRevision.mockRejectedValueOnce(new Error("旧版不可读取"));
    rpc.getKnowledgeDocument.mockResolvedValueOnce({ ...document, title: "未发布草稿标题" });
    renderDocument("/w/ws/knowledge/bases/base-a/documents/doc-1?revisionId=rev-1");
    expect((await screen.findByRole("alert")).textContent).toContain("无法读取引用版本请求失败，请重试。");
    expect(screen.getByRole("heading", { name: "发布版本不可读取" })).toBeTruthy();
    expect(screen.queryByText("未发布草稿标题")).toBeNull();
    expect(screen.queryByText("公开已发布正文")).toBeNull();
    expect(screen.queryByText("私有未发布草稿")).toBeNull();
  });

  it("restores history as a new saved version", async () => {
    const saved = { ...document, content: "旧版引用正文", revision: 3, currentRevisionId: "rev-3" };
    rpc.restoreKnowledgeDocumentRevision.mockResolvedValueOnce(saved);
    const user = userEvent.setup(); renderDocument();
    await user.click(await screen.findByRole("tab", { name: "版本记录" }));
    await user.click((await screen.findAllByRole("button", { name: "恢复此版本" }))[1]);
    rpc.getKnowledgeDocument.mockResolvedValue(saved);
    await user.click(screen.getByRole("button", { name: "确认" }));
    await waitFor(() => expect(rpc.restoreKnowledgeDocumentRevision).toHaveBeenCalledWith({ knowledgeBaseId: "base-a", documentId: "doc-1", revisionId: "rev-1", expectedRevision: 2 }));
    expect(await screen.findByText("旧版引用正文")).toBeTruthy();
  });

  it("does not render raw-file download or preview without the explicit grant", async () => {
    rpc.getKnowledgeDocument.mockResolvedValueOnce({ ...document, contentType: "application/pdf", canDownloadRawFile: false });
    rpc.getKnowledgeDocumentRevision.mockResolvedValueOnce({ ...published, contentType: "application/pdf" });
    renderDocument();
    expect(await screen.findByText(/当前权限仅允许阅读已发布正文/)).toBeTruthy();
    expect(screen.queryByRole("link", { name: "下载原始文件" })).toBeNull();
    expect(globalThis.document.querySelector("iframe")).toBeNull();
  });

  it.each(["feishu", "lark", "slack", "github_wiki", "api"] as const)("keeps %s source read-only even if canManage is true", async (sourceKind) => {
    rpc.getKnowledgeDocument.mockResolvedValueOnce({ ...document, sourceKind });
    renderDocument();
    expect(await screen.findByText("公开已发布正文")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "编辑文档" })).toBeNull();
    expect(screen.queryByRole("button", { name: "发布新版本" })).toBeNull();
  });

  it("keeps a shared reader from editing or publishing", async () => {
    rpc.getKnowledgeDocument.mockResolvedValueOnce({ ...document, canManage: false });
    renderDocument();
    expect(await screen.findByText("公开已发布正文")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "编辑文档" })).toBeNull();
    expect(screen.queryByRole("button", { name: "发布新版本" })).toBeNull();
    expect(screen.queryByRole("tab", { name: "草稿" })).toBeNull();
  });

  it("uses base-level management permission even when the document says canManage", async () => {
    rpc.getManagedKnowledgeBase.mockResolvedValueOnce({ ...base, canManage: false });
    renderDocument();
    expect(await screen.findByText("公开已发布正文")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "编辑文档" })).toBeNull();
    expect(screen.queryByRole("button", { name: "发布新版本" })).toBeNull();
  });

  it("restores unsaved editing content after navigating away and back", async () => {
    const user = userEvent.setup(); renderDocument();
    await user.click(await screen.findByRole("button", { name: "编辑文档" }));
    await user.clear(await screen.findByRole("textbox", { name: "Markdown 正文" }));
    await user.type(screen.getByRole("textbox", { name: "Markdown 正文" }), "继续编辑的内容");
    await user.click(screen.getByRole("link", { name: "第二篇" }));
    await waitFor(() => expect(rpc.getKnowledgeDocument).toHaveBeenCalledWith("base-a", "doc-2"));
    await user.click(screen.getByRole("link", { name: "第一篇" }));
    await user.click(await screen.findByRole("button", { name: "继续未保存的编辑" }));
    expect((await screen.findByRole("textbox", { name: "Markdown 正文" }) as HTMLTextAreaElement).value).toBe("继续编辑的内容");
    expect(rpc.saveKnowledgeDocument).not.toHaveBeenCalled();
  });
});
