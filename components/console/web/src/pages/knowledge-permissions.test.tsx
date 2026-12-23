// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import type { KnowledgeDocumentDetail, ManagedKnowledgeBaseDetail } from "../lib/types";
import { KnowledgeDocumentPage } from "./knowledge-document-page";

vi.mock("../lib/http-api", async original => ({
  ...await original<typeof import("../lib/http-api")>(),
  getKnowledgeDocument: vi.fn(), getManagedKnowledgeBase: vi.fn(),
  getKnowledgeDocumentRevision: vi.fn(), listKnowledgeDocumentHistory: vi.fn(),
  listKnowledgeFolders: vi.fn(), archiveKnowledgeDocument: vi.fn(),
}));

const base: ManagedKnowledgeBaseDetail = {
  knowledgeBase: { id: "base", organizationId: "org", ownerWorkspaceId: "ws", scope: "workspace", name: "团队资料", status: "active", revision: 1, createdBy: "base-creator", createdAt: "2026-11-01T10:00:00Z", updatedAt: "2026-11-02T10:00:00Z" },
  grants: [], canManage: true, canDelete: false,
};
const document: KnowledgeDocumentDetail = {
  id: "doc", knowledgeBaseId: "base", folderPath: "", title: "资料", kind: "document", sourceKind: "manual", contentType: "text/markdown", content: "正文", revision: 1, draftRevision: 1, draftDirty: true, indexStatus: "unknown", canManage: true, canDelete: false, createdBy: "document-creator", createdAt: "2026-11-01T10:00:00Z", updatedBy: "last-editor", updatedAt: "2026-11-02T10:00:00Z",
};

beforeEach(() => {
  vi.mocked(api.getManagedKnowledgeBase).mockResolvedValue(base);
  vi.mocked(api.getKnowledgeDocument).mockResolvedValue(document);
  vi.mocked(api.listKnowledgeDocumentHistory).mockResolvedValue([]);
  vi.mocked(api.listKnowledgeFolders).mockResolvedValue([]);
});
afterEach(() => { cleanup(); vi.clearAllMocks(); });

it.each([
  [false, false], [true, false], [false, true], [true, true],
])("document editing does not imply archive: base.canDelete=%s document.canDelete=%s", async (baseDelete, documentDelete) => {
  vi.mocked(api.getManagedKnowledgeBase).mockResolvedValue({ ...base, canDelete: baseDelete });
  vi.mocked(api.getKnowledgeDocument).mockResolvedValue({ ...document, canDelete: documentDelete });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/ws/knowledge/bases/base/documents/doc"]}><Routes><Route path="/w/:workspaceId/knowledge/bases/:knowledgeBaseId/documents/:documentId" element={<KnowledgeDocumentPage />} /></Routes></MemoryRouter></QueryClientProvider>);
  expect(await screen.findByRole("button", { name: "编辑文档" })).toBeTruthy();
  await userEvent.setup().click(screen.getByRole("tab", { name: "来源与属性" }));
  expect(screen.getByRole("button", { name: "移动文档" })).toBeTruthy();
  expect(Boolean(screen.queryByRole("button", { name: "归档文档" }))).toBe(baseDelete && documentDelete);
  const audit = screen.getByLabelText("创建与编辑记录");
  await waitFor(() => expect(within(audit).getByText("最近编辑者").nextElementSibling?.textContent).toBe("last-editor"));
  expect(within(audit).getByText("创建者").nextElementSibling?.textContent).toBe("document-creator");
  expect(api.archiveKnowledgeDocument).not.toHaveBeenCalled();
});
