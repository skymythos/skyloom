// @vitest-environment jsdom
import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { listAccessibleKnowledgeBases, listKnowledgeDocuments } from "../../lib/http-api";
import { createQueryClient } from "../../lib/query-feedback";
import type { EmployeeMaterial } from "../../lib/employee-materials";
import type { KnowledgeDocumentSummary, ManagedKnowledgeBase } from "../../lib/types";
import { EmployeeMaterialDialog } from "./employee-material-dialog";

vi.mock("../../lib/http-api", () => ({ listAccessibleKnowledgeBases: vi.fn(), listKnowledgeDocuments: vi.fn() }));
const scope = { ownerId: "alice", workspaceId: "ws" };
const base = (id: string, name: string, status: ManagedKnowledgeBase["status"] = "active"): ManagedKnowledgeBase => ({ id, name, status, organizationId: "org", ownerWorkspaceId: "ws", scope: "workspace", revision: 1, createdBy: "alice", createdAt: "2026-11-01", updatedAt: "2026-11-01" });
const document = (knowledgeBaseId: string, kind: KnowledgeDocumentSummary["kind"] = "document"): KnowledgeDocumentSummary => ({ id: `${knowledgeBaseId}-${kind}`, title: kind === "document" ? `规范 ${knowledgeBaseId}` : "附件原始文件", knowledgeBaseId, kind, revision: 1, draftRevision: 1, draftDirty: false, indexStatus: "ready", updatedAt: "2026-11-01" });

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(listAccessibleKnowledgeBases).mockResolvedValue([base("one", "业务知识库"), base("two", "核查知识库"), base("archived", "已归档知识库", "archived")]);
  vi.mocked(listKnowledgeDocuments).mockImplementation(async id => [document(id), document(id, "attachment")]);
});
afterEach(cleanup);

function setup(existing: EmployeeMaterial[] = []) {
  const client = createQueryClient({ notify: { success: vi.fn(), error: vi.fn(), warning: vi.fn() } });
  const onAdd = vi.fn<(materials: EmployeeMaterial[]) => Promise<void>>().mockResolvedValue(undefined);
  const onClose = vi.fn();
  render(<QueryClientProvider client={client}><EmployeeMaterialDialog scope={scope} existing={existing} onAdd={onAdd} onClose={onClose} /></QueryClientProvider>);
  return { onAdd, onClose };
}

async function chooseBase(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(screen.getByRole("combobox", { name: "选择知识库" }));
  await user.click(await screen.findByRole("option", { name }));
}

it("知识目录按工作区读取，跨库选择保留，只整批提交引用", async () => {
  const { onAdd, onClose } = setup();
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "知识库" }));
  await screen.findByRole("combobox", { name: "选择知识库" });
  expect(listAccessibleKnowledgeBases).toHaveBeenCalledWith("ws");
  expect(listKnowledgeDocuments).not.toHaveBeenCalled();
  await user.click(screen.getByRole("combobox", { name: "选择知识库" }));
  expect(screen.queryByRole("option", { name: "已归档知识库" })).toBeNull();
  await user.click(screen.getByRole("option", { name: "业务知识库" }));
  await user.click(await screen.findByRole("checkbox", { name: "规范 one" }));
  expect(screen.queryByRole("checkbox", { name: "附件原始文件" })).toBeNull();
  await chooseBase(user, "核查知识库");
  await user.click(await screen.findByRole("checkbox", { name: "规范 two" }));
  await user.type(screen.getByLabelText("搜索文档", { exact: true }), "不存在");
  expect(screen.getByText("没有匹配的文档")).toBeTruthy();
  await chooseBase(user, "业务知识库");
  const first = await screen.findByRole("checkbox", { name: "规范 one" });
  expect(first.getAttribute("aria-checked")).toBe("true");
  await user.click(first);
  expect(screen.getByRole("button", { name: "确认添加 1 份资料" })).toBeTruthy();
  await user.click(first);
  await user.type(screen.getByLabelText("搜索知识库", { exact: true }), "不存在");
  expect(screen.getByRole("combobox", { name: "选择知识库" }).textContent).toContain("业务知识库");
  expect(onAdd).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "确认添加 2 份资料" }));
  await waitFor(() => expect(onClose).toHaveBeenCalledOnce());
  const materials = onAdd.mock.calls[0][0];
  expect(materials).toEqual(expect.arrayContaining([
    expect.objectContaining({ kind: "knowledge", knowledgeBaseId: "one", documentId: "one-document" }),
    expect.objectContaining({ kind: "knowledge", knowledgeBaseId: "two", documentId: "two-document" }),
  ]));
  expect(materials.every(item => !Object.hasOwn(item, "content"))).toBe(true);
});

it("目录失败可原位重读，保存失败保留已选引用及重试身份", async () => {
  vi.mocked(listAccessibleKnowledgeBases).mockRejectedValueOnce(new Error("knowledge_forbidden"));
  vi.mocked(listKnowledgeDocuments).mockRejectedValueOnce(new Error("knowledge_forbidden"));
  const { onAdd, onClose } = setup();
  onAdd.mockRejectedValueOnce(new Error("revision_conflict"));
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "知识库" }));
  await user.click(within(await screen.findByRole("alert")).getByRole("button", { name: "重新读取" }));
  await screen.findByRole("combobox", { name: "选择知识库" });
  await chooseBase(user, "业务知识库");
  await user.click(within(await screen.findByRole("alert")).getByRole("button", { name: "重新读取" }));
  await user.click(await screen.findByRole("checkbox", { name: "规范 one" }));
  const save = screen.getByRole("button", { name: "确认添加 1 份资料" });
  await user.click(save);
  await screen.findByRole("alert");
  expect(onClose).not.toHaveBeenCalled();
  const original = onAdd.mock.calls[0][0];
  expect(screen.getByRole("checkbox", { name: "规范 one" }).getAttribute("aria-checked")).toBe("true");
  await user.click(save);
  await waitFor(() => expect(onClose).toHaveBeenCalledOnce());
  expect(onAdd.mock.calls[1][0]).toEqual(original);
});

it("已添加知识文档勾选且禁用，取消不重新提交", async () => {
  const { onAdd, onClose } = setup([{ id: "existing", kind: "knowledge", name: "原知识引用", knowledgeBaseId: "one", documentId: "one-document" }]);
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "知识库" }));
  await screen.findByRole("combobox", { name: "选择知识库" });
  await chooseBase(user, "业务知识库");
  const selected = await screen.findByRole("checkbox", { name: "规范 one" });
  expect(selected.getAttribute("aria-checked")).toBe("true");
  expect(selected.hasAttribute("disabled")).toBe(true);
  await user.click(screen.getByRole("button", { name: "取消" }));
  expect(onClose).toHaveBeenCalledOnce();
  expect(onAdd).not.toHaveBeenCalled();
});

it("混合文件有一份读取失败时不暂存部分资料，重选后整批可保存", async () => {
  const { onAdd } = setup();
  const user = userEvent.setup();
  const good = new File(["核对出处"], "source.md", { type: "text/markdown" });
  const bad = new File(["未读取"], "unreadable.md", { type: "text/markdown" });
  Object.defineProperty(good, "text", { value: async () => "核对出处" });
  Object.defineProperty(bad, "text", { value: async () => { throw new Error("read failed"); } });
  const input = screen.getByLabelText("选择多个 Markdown 文件");
  await user.upload(input, [good, bad]);
  expect((await screen.findByRole("alert")).textContent).toContain("unreadable.md：文件读取失败");
  expect(screen.queryByRole("heading", { name: /待添加资料/ })).toBeNull();
  expect(onAdd).not.toHaveBeenCalled();
  await user.upload(input, [good]);
  await screen.findByRole("heading", { name: "待添加资料 · 1" });
  await user.click(screen.getByRole("button", { name: "确认添加 1 份资料" }));
  await waitFor(() => expect(onAdd).toHaveBeenCalledOnce());
  expect(onAdd.mock.calls[0][0]).toEqual([expect.objectContaining({ kind: "markdown", content: "核对出处" })]);
});
