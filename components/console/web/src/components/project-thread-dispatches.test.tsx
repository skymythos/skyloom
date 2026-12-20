// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ProjectThreadDispatches, ProjectThreadDispatchScope } from "./project-thread-dispatches";
import * as api from "../api/chat-projects";
vi.mock("../api/chat-projects", () => ({ listChatProjectDispatches: vi.fn(), decideChatProjectDispatch: vi.fn(), cancelChatProjectDispatch: vi.fn() }));
const operation: api.ThreadDispatchOperation = { id: "dispatch", workspaceId: "ws", projectId: "project", parentConversationId: "main", workItemId: "work", operationRevision: 2, revision: 3, requestSha256: "a".repeat(64), phase: "awaiting_approval", title: "修复兼容", objective: "补流式测试", repositories: ["console"], runtimeId: "codex", modelRef: { gatewayId: "gateway", model: "model" }, acceptanceCriteria: ["测试通过"] };
const key = ["chat-project-dispatches", "ws", "cloud", "project", "main"];
function mount(props: Partial<Parameters<typeof ProjectThreadDispatches>[0]> = {}, shared = false) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const detail = <ProjectThreadDispatches workspaceId="ws" projectId="project" parentConversationId="main" environment={{ kind: "cloud" }} {...props} />;
  render(<QueryClientProvider client={client}>{shared ? <ProjectThreadDispatchScope workspaceId="ws" projectId="project" parentConversationId="main" environment={{ kind: "cloud" }}>{detail}</ProjectThreadDispatchScope> : detail}</QueryClientProvider>);
  return { client, user: userEvent.setup() };
}
beforeEach(() => { vi.resetAllMocks(); vi.mocked(api.listChatProjectDispatches).mockResolvedValue([operation]); vi.mocked(api.decideChatProjectDispatch).mockResolvedValue({ ...operation, phase: "accepted" }); vi.mocked(api.cancelChatProjectDispatch).mockResolvedValue({ ...operation, phase: "cancel_requested" }); });
afterEach(cleanup);
describe("项目派发人工决定", () => {
  it.each([
    ["awaiting_approval", "待批准"], ["pending_capacity", "等待容量"],
    ["preparing_thread", "准备工作空间"], ["submitting", "正在提交执行"],
    ["admission_unknown", "受理结果未确认"], ["accepted", "执行请求已受理"],
    ["cancel_requested", "正在停止"],
  ] as const)("派发状态 %s 只显示用户文案", async (phase, label) => {
    vi.mocked(api.listChatProjectDispatches).mockResolvedValue([{ ...operation, phase, threadId: "child" }]);
    mount({ threadId: "child" });
    expect(await screen.findByText(label, { exact: true })).toBeTruthy();
    expect(screen.queryByText(phase, { exact: true })).toBeNull();
  });
  it("展示冻结目标仓库模型，批准携带相同业务版本、CAS版本和摘要", async () => {
    const { user } = mount();
    await screen.findByRole("button", { name: "批准派发" });
    for (const text of ["补流式测试", "console", "codex model", operation.requestSha256]) expect(screen.getByText(text)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "批准派发" }));
    await waitFor(() => expect(api.decideChatProjectDispatch).toHaveBeenCalledWith(expect.objectContaining({ workItemId: "work", operationRevision: 2, expectedRevision: 3, requestSha256: operation.requestSha256, decision: "approve", idempotencyKey: expect.any(String) }), { kind: "cloud" }));
  });
  it("轮询不能静默替换用户审阅内容，核对最新提案后才可批准", async () => {
    const { client, user } = mount();
    await screen.findByRole("button", { name: "批准派发" });
    await act(async () => client.setQueryData(key, [{ ...operation, revision: 4, objective: "修改后的范围", requestSha256: "b".repeat(64) }]));
    expect(screen.getByText("补流式测试")).toBeTruthy();
    expect(screen.queryByText("修改后的范围")).toBeNull();
    await waitFor(() => expect(screen.queryByRole("button", { name: "批准派发" })).toBeNull());
    await user.click(screen.getByRole("button", { name: "核对最新提案" }));
    expect(screen.getByText("修改后的范围")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "批准派发" }));
    await waitFor(() => expect(api.decideChatProjectDispatch).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 4, requestSha256: "b".repeat(64) }), { kind: "cloud" }));
  });
  it("已有关联Thread的操作不重复显示，详情仍可取消已受理执行", async () => {
    vi.mocked(api.listChatProjectDispatches).mockResolvedValue([{ ...operation, phase: "accepted", threadId: "child" }]);
    const { user } = mount({ threadId: "child" });
    await user.click(await screen.findByRole("button", { name: "取消派发" }));
    await waitFor(() => expect(api.cancelChatProjectDispatch).toHaveBeenCalledWith(expect.objectContaining({ workItemId: "work", expectedRevision: 3 }), { kind: "cloud" }));
    expect(api.decideChatProjectDispatch).not.toHaveBeenCalled();
  });
  it.each([false, true])("详情读取失败显示错误并可重试，共享查询=%s", async shared => {
    vi.mocked(api.listChatProjectDispatches).mockRejectedValueOnce(new Error("temporary failure")).mockResolvedValue([{ ...operation, phase: "accepted", threadId: "child" }]);
    const { user } = mount({ threadId: "child" }, shared);
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("派发");
    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByRole("button", { name: "取消派发" })).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(api.listChatProjectDispatches).toHaveBeenCalledTimes(2);
  });
});
