// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { KnowledgeDocumentDetail, KnowledgeDocumentIndexing } from "../lib/types";
import { KnowledgeDocumentSyncStatus, knowledgeIndexFailureMessage, knowledgeSyncState } from "./knowledge-document-status";
const doc: KnowledgeDocumentDetail = { id: "doc", knowledgeBaseId: "base", title: "Guide", kind: "document", revision: 1, draftRevision: 1, publishedRevisionId: "rev", draftDirty: false, indexStatus: "ready", updatedAt: "2026-09-10T00:00:00Z", content: "# Guide", canManage: true };
const ready: KnowledgeDocumentIndexing = { revisionId: "rev", status: "ready", checkedAt: "2026-09-10T00:00:00Z", currentRevision: true };
afterEach(cleanup);
it("旧 ready、错误版本、缺少时间与失败刷新都不能证明同步完成", () => {
  expect(knowledgeSyncState(doc)).toBe("unknown");
  for (const indexing of [{ ...ready, revisionId: "other" }, { ...ready, currentRevision: false }, { ...ready, checkedAt: undefined }]) expect(knowledgeSyncState({ ...doc, indexing })).toBe("unknown");
  expect(knowledgeSyncState({ ...doc, indexing: ready }, true)).toBe("unknown");
  expect(knowledgeSyncState({ ...doc, indexing: ready })).toBe("ready");
});
it("明确区分当前草稿与已发布版本，刷新只执行读取", () => {
  const refresh = vi.fn();
  render(<KnowledgeDocumentSyncStatus document={{ ...doc, draftDirty: true, indexing: ready }} refreshing={false} unavailable={false} onRefresh={refresh} />);
  expect(screen.getByRole("status").textContent).toBe("同步完成");
  expect(screen.getByText(/最近核对/).textContent).not.toContain("{time}");
  fireEvent.click(screen.getByRole("button", { name: "刷新同步状态" }));
  expect(refresh).toHaveBeenCalledOnce();
});

it("管理者可对失败或待确认版本重试索引，对完成版本重新同步，且请求期间禁用动作", () => {
  const retry = vi.fn();
  const { rerender } = render(<KnowledgeDocumentSyncStatus document={{ ...doc, indexing: { ...ready, status: "failed", failureReason: "上游限流" } }} refreshing={false} unavailable={false} retrying={false} onRefresh={() => {}} onRetryIndex={retry} />);
  expect((screen.getByRole("button", { name: "重试索引" }) as HTMLButtonElement).disabled).toBe(false);
  expect(screen.getByText("上游限流")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "重试索引" }));
  expect(retry).toHaveBeenCalledOnce();
  rerender(<KnowledgeDocumentSyncStatus document={{ ...doc, indexing: ready }} refreshing={false} unavailable={false} retrying onRefresh={() => {}} onRetryIndex={retry} />);
  expect((screen.getByRole("button", { name: "重新同步" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByText("正在重新同步…")).toBeTruthy();
});

it("共享读者和未发布文档不显示恢复动作", () => {
  const retry = vi.fn();
  const { rerender } = render(<KnowledgeDocumentSyncStatus document={{ ...doc, canManage: false, indexing: { ...ready, status: "failed" } }} refreshing={false} unavailable={false} retrying={false} onRefresh={() => {}} onRetryIndex={retry} />);
  expect(screen.queryByRole("button", { name: "重试索引" })).toBeNull();
  rerender(<KnowledgeDocumentSyncStatus document={{ ...doc, publishedRevisionId: undefined, indexing: undefined }} refreshing={false} unavailable={false} retrying={false} onRefresh={() => {}} onRetryIndex={retry} />);
  expect(screen.queryByRole("button", { name: "重新同步" })).toBeNull();
});
it("历史无版本文档显示未索引且不能重试不存在的版本", () => {
  render(<KnowledgeDocumentSyncStatus document={{ ...doc, currentRevisionId: undefined, publishedRevisionId: undefined, indexing: undefined }} refreshing={false} unavailable={false} onRefresh={() => {}} />);
  expect(screen.getByRole("status").textContent).toBe("未索引");
  expect(screen.queryByRole("button", { name: "重试索引" })).toBeNull();
});
it("刷新失败时隐藏先前成功结论并显示待确认", () => {
  render(<KnowledgeDocumentSyncStatus document={{ ...doc, indexing: ready }} refreshing={false} unavailable onRefresh={() => {}} />);
  expect(screen.getByRole("status").textContent).toBe("同步状态待确认");
  expect(screen.queryByText("同步完成")).toBeNull();
});

it("共享读者不展示管理者草稿提示", () => {
  render(<KnowledgeDocumentSyncStatus document={{ ...doc, canManage: false, draftDirty: true, indexing: ready }} refreshing={false} unavailable={false} onRefresh={() => {}} />);
  expect(screen.getByRole("status").textContent).toBe("同步完成");
  expect(screen.queryByText("以上为发布版本的同步结果，当前草稿修改尚未同步。")).toBeNull();
});

it("把数据面安全错误码转换成可操作原因，未知错误仍保持原始摘要", () => {
  expect(knowledgeIndexFailureMessage("model_rate_limited")).toContain("知识索引服务繁忙");
  expect(knowledgeIndexFailureMessage("embedding_dimension_mismatch")).toContain("联系平台管理员");
  expect(knowledgeIndexFailureMessage("model_authentication_failed")).toContain("联系平台管理员");
  expect(knowledgeIndexFailureMessage("embedding_dimension_mismatch")).not.toMatch(/Embedding|向量|Key/);
  expect(knowledgeIndexFailureMessage("other_failure")).toBe("other_failure");
});
