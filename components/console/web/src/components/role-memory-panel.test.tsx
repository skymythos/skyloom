// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import { createQueryClient } from "../lib/query-feedback";
import { translate } from "../lib/i18n";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiClientError } from "../api/errors";
import {
  deleteRoleMemory,
  getRoleContribution,
  getRoleMemories,
  getRoleMemorySettings,
  putRoleMemory,
  saveRoleMemorySettings,
  type RoleMemoryEntry,
} from "../api/role-memory";
import { RoleMemoryDialog, RoleMemoryPanel } from "./role-memory-panel";
vi.mock("../api/role-memory", () => ({
  getRoleMemories: vi.fn(),
  getRoleMemorySettings: vi.fn(),
  getRoleContribution: vi.fn(),
  putRoleMemory: vi.fn(),
  deleteRoleMemory: vi.fn(),
  saveRoleMemorySettings: vi.fn(),
}));
const entry: RoleMemoryEntry = { id: "entry", title: "验证约定", content: "先运行项目测试。", revision: 3, disabled: false, deleted: false, scope: { agentId: "agent", kind: "business", audience: { kind: "user", id: "alice" }, workspaceId: "workspace", projectId: "project" }, createdAt: "2026-09-30T00:00:00Z", updatedAt: "2026-09-30T00:00:00Z" };
const conversation = { workspaceId: "workspace", conversationId: "conversation", sessionId: "session", invocationId: "invocation" };
const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
let client: QueryClient;
beforeEach(() => {
  vi.resetAllMocks();
  client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  vi.mocked(getRoleMemories).mockResolvedValue({items:[entry],nextCursor:""});
  vi.mocked(getRoleMemorySettings).mockResolvedValue({ autoLearningPaused: false, revision: 4 });
  vi.mocked(getRoleContribution).mockRejectedValue(new ApiClientError(404, "role_memory.not_found", "", {}));
  vi.mocked(putRoleMemory).mockResolvedValue({ ...entry, revision: 4 });
  vi.mocked(deleteRoleMemory).mockResolvedValue({ ...entry, deleted: true, revision: 4 });
});
afterEach(() => { cleanup(); client.clear(); });
it("已确认的员工入口不提供积累总开关，也不读取旧暂停配置", async () => {
 render(<QueryClientProvider client={client}><RoleMemoryPanel continuousLearning viewerId="alice" agentId="agent" /></QueryClientProvider>);
 await screen.findByText(entry.content);
 expect(screen.queryByRole("switch", { name: "自动沉淀业务经验" })).toBeNull();
 expect(getRoleMemorySettings).not.toHaveBeenCalled();
 expect(saveRoleMemorySettings).not.toHaveBeenCalled();
 expect(screen.getByRole("button", { name: "修改 验证约定" })).toBeTruthy();
});
function setup(inConversation = true) {
 const view = render(<QueryClientProvider client={client}><RoleMemoryPanel key="alice" viewerId="alice" agentId="agent" conversation={inConversation ? conversation : undefined} /></QueryClientProvider>);
 return { ...view, user: userEvent.setup() };
}
it("以会话标识查询业务范围，编辑携带原 revision，未知结果重试复用幂等键", async () => {
 const { user } = setup();
 await screen.findByText(entry.content);
 expect(getRoleMemories).toHaveBeenCalledWith({ agentId: "agent", kind: "business", workspaceId: "workspace", conversationId: "conversation", query:"", cursor:"", size:20 }, expect.any(AbortSignal));
 vi.mocked(putRoleMemory).mockRejectedValueOnce(new ApiClientError(503, "role_memory.unavailable", "不应显示的错误原文", {}));
 await user.click(screen.getByRole("button", { name: "修改 验证约定" }));
 const dialog = screen.getByRole("dialog", { name: "修改记忆" });
 await user.clear(within(dialog).getByLabelText("内容"));
 await user.type(within(dialog).getByLabelText("内容"), "本项目先运行验证。");
 await user.click(within(dialog).getByRole("button", { name: "保存记忆" }));
 await within(dialog).findByRole("alert");
 expect(document.body.textContent).not.toContain("不应显示的错误原文");
 await user.click(within(dialog).getByRole("button", { name: "保存记忆" }));
 await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
 const [first, second] = vi.mocked(putRoleMemory).mock.calls;
 expect(first[0]).toMatchObject({ expectedRevision: 3, content: "本项目先运行验证。", entryId: "entry", workspaceId: "workspace", conversationId: "conversation" });
 expect(first[0]).not.toHaveProperty("projectId");
 expect(first[0]).not.toHaveProperty("audience");
 expect(first[0].idempotencyKey).toBe(second[0].idempotencyKey);
 expect(client.getMutationCache().getAll()).toHaveLength(0);
});
it("Radix 开关保持已保存状态，失败不展示已关闭；个人偏好不携带会话或项目", async () => {
 const { user } = setup(false);
 const learning = await screen.findByRole("switch", { name: "自动沉淀业务经验" });
 expect(learning.getAttribute("aria-checked")).toBe("true");
 vi.mocked(saveRoleMemorySettings).mockRejectedValueOnce(new ApiClientError(409, "role_memory.conflict", "", {}));
 learning.focus(); await user.keyboard(" ");
 await screen.findByRole("alert");
 expect(learning.getAttribute("aria-checked")).toBe("true");
 expect(saveRoleMemorySettings).toHaveBeenCalledWith(expect.objectContaining({ agentId: "agent", autoLearningPaused: true, expectedRevision: 4 }), expect.any(AbortSignal));
 expect(getRoleMemories).toHaveBeenCalledWith({ agentId: "agent", kind: "preference", query:"", cursor:"", size:20 }, expect.any(AbortSignal));
 expect(screen.queryByRole("tab", { name: "当前会话业务经验" })).toBeNull();
 expect(notify.success).not.toHaveBeenCalled();
 expect(notify.error).not.toHaveBeenCalled();
 vi.mocked(saveRoleMemorySettings).mockResolvedValueOnce({ autoLearningPaused: true, revision: 5 });
 vi.mocked(getRoleMemorySettings).mockResolvedValue({ autoLearningPaused: true, revision: 5 });
 await user.click(learning);
 await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
 await waitFor(() => expect(learning.getAttribute("aria-checked")).toBe("false"));
 const [first, second] = vi.mocked(saveRoleMemorySettings).mock.calls;
 expect(first[0].idempotencyKey).toBe(second[0].idempotencyKey);
});
it("自动学习保存中的身份切换取消旧请求，迟到结果不通知成功", async () => {
 let finish!: (value: Awaited<ReturnType<typeof saveRoleMemorySettings>>) => void;
 vi.mocked(saveRoleMemorySettings).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
 const { user, rerender } = setup(false);
 const learning = await screen.findByRole("switch", { name: "自动沉淀业务经验" });
 await user.click(learning);
 await waitFor(() => expect(learning.getAttribute("aria-busy")).toBe("true"));
 expect(learning).toHaveProperty("disabled", true);
 expect(notify.success).not.toHaveBeenCalled();
 const signal = vi.mocked(saveRoleMemorySettings).mock.calls[0][1]!;
 rerender(<QueryClientProvider client={client}><RoleMemoryPanel viewerId="bob" agentId="agent" /></QueryClientProvider>);
 expect(signal.aborted).toBe(true);
 await act(async () => { finish({ autoLearningPaused: true, revision: 5 }); });
 expect(notify.success).not.toHaveBeenCalled();
 expect(notify.error).not.toHaveBeenCalled();
});
it("删除必须确认，删除完成恢复焦点；退出或更换用户清空私有草稿与查询", async () => {
 const { user, rerender } = setup();
 await user.click(await screen.findByRole("button", { name: "忘记 验证约定" }));
 const dialog = screen.getByRole("dialog", { name: "忘记这条记忆？" });
 expect(deleteRoleMemory).not.toHaveBeenCalled();
 vi.mocked(getRoleMemories).mockResolvedValue({items:[],nextCursor:""});
 await user.click(within(dialog).getByRole("button", { name: "确认忘记" }));
 await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
 expect(deleteRoleMemory).toHaveBeenCalledWith(expect.objectContaining({ entryId: "entry", expectedRevision: 3 }), expect.any(AbortSignal));
 await user.click(screen.getByRole("button", { name: "添加" }));
 await user.type(screen.getByLabelText("内容"), "不能被另一个用户看到的草稿");
 rerender(<QueryClientProvider client={client}><RoleMemoryPanel key="bob" viewerId="bob" agentId="agent" /></QueryClientProvider>);
 await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
 expect(document.body.textContent).not.toContain("不能被另一个用户看到的草稿");
 expect(client.getQueryCache().getAll().some((query) => query.queryKey[1] === "alice")).toBe(false);
});
it("嵌套编辑提交期间禁用关闭，Escape 在提交结束后只关闭编辑层", async () => {
 let resolve!: (value: RoleMemoryEntry) => void;
 vi.mocked(putRoleMemory).mockImplementation(() => new Promise((done) => { resolve = done; }));
 render(<QueryClientProvider client={client}><RoleMemoryDialog viewerId="alice" agentId="agent" roleName="工程师" conversation={conversation} /></QueryClientProvider>);
 const user = userEvent.setup();
 await user.click(screen.getByRole("button", { name: "角色记忆" }));
 await user.click(await screen.findByRole("button", { name: "修改 验证约定" }));
 let edit = screen.getByRole("dialog", { name: "修改记忆" });
 await user.click(within(edit).getByRole("button", { name: "保存记忆" }));
 await user.keyboard("{Escape}");
 expect(screen.getByRole("dialog", { name: "修改记忆" })).toBeTruthy();
 resolve({ ...entry, revision: 4 });
 await waitFor(() => expect(screen.queryByRole("dialog", { name: "修改记忆" })).toBeNull());
 expect(screen.getByRole("dialog", { name: "工程师 · 我的记忆" })).toBeTruthy();
 await user.click(screen.getByRole("button", { name: "修改 验证约定" }));
 edit = screen.getByRole("dialog", { name: "修改记忆" });
 within(edit).getByLabelText("标题").focus();
 await user.keyboard("{Escape}");
 await waitFor(() => expect(screen.queryByRole("dialog", { name: "修改记忆" })).toBeNull());
 expect(screen.getByRole("dialog", { name: "工程师 · 我的记忆" })).toBeTruthy();
});
it("RoleMemoryDialog 使用 nested 图层，高于协作浮卡的 z-[120]", async () => {
 render(<QueryClientProvider client={client}><RoleMemoryDialog viewerId="alice" agentId="emp-copy-1" roleName="可培养副本" conversation={{ workspaceId: "workspace", conversationId: "conversation", sessionId: "session" }} /></QueryClientProvider>);
 const user = userEvent.setup();
 await user.click(screen.getByRole("button", { name: "角色记忆" }));
 const dialog = await screen.findByRole("dialog", { name: "可培养副本 · 我的记忆" });
 expect(dialog.closest('[data-slot="dialog-positioner"]')?.className).toContain("z-[130]");
 expect(document.querySelector('[data-slot="dialog-overlay"]')?.className).toContain("z-[129]");
 expect(getRoleContribution).not.toHaveBeenCalled();
});
