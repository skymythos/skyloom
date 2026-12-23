// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { getChatConversationPreparation } from "../api/chat-conversation-preparation";
import { startProjectRepositoryClone } from "../api/chat-project-repositories";
import { chatSessionRepositoryCloneStart } from "../api/generated/chat/chat";
import { conversationPreparationKey, SessionPreparation } from "./session-preparation";

vi.mock("../api/chat-conversation-preparation", () => ({ getChatConversationPreparation: vi.fn() }));
vi.mock("../api/chat-project-repositories", () => ({ startProjectRepositoryClone: vi.fn() }));
vi.mock("../api/generated/chat/chat", () => ({ chatSessionRepositoryCloneStart: vi.fn() }));
const base = [{ id: "environment", kind: "environment" as const, name: "environment", state: "ready" as const }, { id: "workspace", kind: "workspace" as const, name: "workspace", state: "ready" as const }];
const failed = { id: "repository:app", kind: "repository" as const, name: "https://github.com/team/app.git", state: "failed" as const, errorCode: "chat.repository_clone_network", job: { id: "clone-1", path: "repositories/app", state: "failed" as const, retryInput: { url: "https://github.com/team/app.git", directory: "app" }, createdAt: "2026-10-21T00:00:00Z", updatedAt: "2026-10-21T00:00:00Z" } };
const scope = { userId: "user", workspaceId: "workspace", conversationId: "conversation", environmentKey: "machine:machine-1" };
function mount(projectId?: string, onReady?: () => void) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><SessionPreparation {...scope} projectId={projectId} onReady={onReady} /></QueryClientProvider>);
  return client;
}
beforeEach(() => vi.resetAllMocks());
afterEach(cleanup);

it("等待与执行分开表达，只播报摘要，执行阶段保留真实进度", async () => {
  vi.mocked(getChatConversationPreparation).mockResolvedValue({ state: "preparing", resources: [...base,
    { ...failed, id: "pending-repository", state: "pending", job: undefined, errorCode: undefined },
    { ...failed, id: "running-repository", state: "running", job: undefined, errorCode: undefined, progress: { id: "clone-running", path: "repositories/app", stage: "receiving", percent: 42 } },
  ] });
  mount();
  await screen.findByText("已就绪 2 / 4 项");
  expect(screen.getByRole("status").textContent).toBe("已就绪 2 / 4 项");
  const list = screen.getByRole("list");
  const rows = within(list).getAllByRole("listitem");
  expect(list.tagName).toBe("OL");
  expect(list.hasAttribute("aria-live")).toBe(false);
  expect(rows[2].querySelector(".animate-spin")).toBeNull();
  expect(within(rows[2]).getByText("等待中")).toBeTruthy();
  expect(rows[3].getAttribute("aria-current")).toBe("step");
  expect(rows[3].querySelector(".animate-spin")).toBeTruthy();
  expect(within(rows[3]).getByText("接收 42%")).toBeTruthy();
  expect(screen.getByRole("progressbar", { name: "准备会话资源" }).getAttribute("value")).toBe("2");
  expect(screen.getByRole("progressbar", { name: "准备会话资源" }).getAttribute("max")).toBe("4");
  expect(within(rows[3]).getByRole("progressbar").getAttribute("value")).toBe("42");
});

it.each(["verify_remote", "constructor", "__proto__"])("新阶段 %s 在摘要和详情中使用准备中，不开放会话", async stage => {
  vi.mocked(getChatConversationPreparation).mockResolvedValue({ state: "preparing", resources: [...base,
    { ...failed, state: "running", errorCode: undefined, job: undefined, progress: { id: "clone", path: "repositories/app", stage, percent: 30 } },
  ] } as never);
  const onReady = vi.fn(); const user = userEvent.setup(); mount(undefined, onReady);
  expect(await screen.findByText("准备中 30%")).toBeTruthy();
  expect(screen.getByRole("progressbar", { name: failed.name }).getAttribute("value")).toBe("30");
  await user.click(screen.getByRole("button", { name: "查看 team/app 的执行详情" }));
  expect(within(screen.getByRole("list", { name: "进度记录" })).getByText("准备中 30%")).toBeTruthy();
  expect(onReady).not.toHaveBeenCalled();
});

it("未报告百分比时保留不确定进度，不制造零或估算百分比", async () => {
  vi.mocked(getChatConversationPreparation).mockResolvedValue({ state: "preparing", resources: [...base,
    { ...failed, state: "running", job: undefined, errorCode: undefined },
  ] });
  mount();
  const progress = await screen.findByRole("progressbar", { name: failed.name });
  expect(progress.hasAttribute("value")).toBe(false);
  expect(screen.queryByText(/\d+%/)).toBeNull();
});

it("失败时说明阻塞，不继续声称资源正在准备", async () => {
  vi.mocked(getChatConversationPreparation).mockResolvedValue({ state: "failed", resources: [...base, failed] });
  mount();
  await screen.findByText("部分资源准备失败。请处理下方问题后继续。");
  expect(screen.queryByText("正在准备环境、Workspace 和代码仓库。全部就绪后即可开始对话。")).toBeNull();
  expect(screen.getByRole("status").textContent).toContain("部分资源准备失败");
  expect(screen.getByRole("button", { name: "重试此仓库" })).toBeTruthy();
});

it("读取故障仅显示错误与重新检查入口，不能呈现准备中的承诺", async () => {
  vi.mocked(getChatConversationPreparation).mockRejectedValue(new Error("unavailable"));
  mount();
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toContain("无法读取资源准备状态");
  expect(screen.queryByText("正在准备环境、Workspace 和代码仓库。全部就绪后即可开始对话。")).toBeNull();
  expect(screen.getByRole("button", { name: "重新检查" })).toBeTruthy();
});

it("仓库以克隆步骤展示，详情只记录观测到的变化，重试后隔离旧任务记录", async () => {
  const pending = { ...failed, state: "pending" as const, errorCode: undefined, job: { ...failed.job, state: "queued" as const, retryInput: { ...failed.job.retryInput, branch: "main" } } };
  vi.mocked(getChatConversationPreparation).mockResolvedValue({ state: "preparing", resources: [...base, pending] });
  const client = mount();
  const key = conversationPreparationKey(scope.userId, scope.workspaceId, scope.environmentKey, scope.conversationId);
  const user = userEvent.setup();
  await screen.findByText("克隆代码");
  expect(screen.getByText("team/app")).toBeTruthy();
  expect(screen.getByText("等待克隆")).toBeTruthy();
  const trigger = screen.getByRole("button", { name: "查看 team/app 的执行详情" });
  expect(trigger.getAttribute("aria-expanded")).toBe("false");
  await user.click(trigger);
  expect(trigger.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText(failed.name)).toBeTruthy();
  expect(screen.getByText("repositories/app")).toBeTruthy();
  expect(screen.getByText("main")).toBeTruthy();
  expect(screen.queryByText(/记录从本次打开页面开始/)).toBeNull();
  const log = screen.getByRole("list", { name: "进度记录" });
  expect(within(log).getAllByRole("listitem")).toHaveLength(1);
  const running = { ...pending, state: "running" as const, job: { ...pending.job, state: "running" as const }, progress: { id: pending.job.id, path: pending.job.path, stage: "receiving" as const, percent: 42 } };
  await act(async () => { client.setQueryData(key, { state: "preparing", resources: [...base, running] }); });
  await within(log).findByText((_content, node) => node?.tagName === "SPAN" && node.textContent === "Receiving objects:  42%");
  expect(within(log).getAllByRole("listitem")).toHaveLength(1);
  await act(async () => { client.setQueryData(key, { state: "preparing", resources: [...base, { ...running, progress: { ...running.progress } }] }); });
  expect(within(log).getAllByRole("listitem")).toHaveLength(1);
  await act(async () => { client.setQueryData(key, { state: "preparing", resources: [...base, { ...running, progress: { ...running.progress, percent: 73 } }] }); });
  await within(log).findByText((_content, node) => node?.tagName === "SPAN" && node.textContent === "Receiving objects:  73%");
  expect(within(log).getAllByRole("listitem")).toHaveLength(1);
  expect(within(log).queryByText(/Compressing/)).toBeNull();
  await user.click(trigger);
  await user.keyboard("{Enter}");
  expect(screen.getByRole("list", { name: "进度记录" })).toBeTruthy();
  await act(async () => { client.setQueryData(key, { state: "preparing", resources: [...base, { ...pending, job: { ...pending.job, id: "clone-new" } }] }); });
  await waitFor(() => expect(screen.getByRole("button", { name: "查看 team/app 的执行详情" }).getAttribute("aria-expanded")).toBe("false"));
  expect(screen.queryByRole("list", { name: "进度记录" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "查看 team/app 的执行详情" }));
  const newLog = screen.getByRole("list", { name: "进度记录" });
  expect(within(newLog).getAllByRole("listitem")).toHaveLength(1);
  expect(within(newLog).queryByText("接收 42%")).toBeNull();
});

it("失败详情使用实际原因；Thread 仓库不被标成克隆任务", async () => {
  vi.mocked(getChatConversationPreparation).mockResolvedValue({ state: "failed", resources: [...base, { ...failed, errorCode: "thread_worktree_missing", job: undefined }] });
  const user = userEvent.setup(); mount("project-1");
  await screen.findByText("代码仓库");
  expect(screen.queryByText("克隆代码")).toBeNull();
  await user.click(screen.getByRole("button", { name: "查看 team/app 的执行详情" }));
  const log = screen.getByRole("list", { name: "进度记录" });
  expect(within(log).getByText("会话工作区不可用，请恢复工作区后重新检查。")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "重试此仓库" })).toBeNull();
});

it("仓库失败保留原目标；项目重试结果未知时沿用 requestId，确认后只通知 ready 一次", async () => {
  vi.mocked(getChatConversationPreparation).mockResolvedValue({ state: "failed", resources: [...base, failed] });
  vi.mocked(startProjectRepositoryClone).mockRejectedValueOnce(new Error("response lost")).mockResolvedValueOnce(failed.job);
  const onReady = vi.fn(); const user = userEvent.setup(); mount("project-1", onReady);
  const retry = await screen.findByRole("button", { name: "重试此仓库" });
  expect(screen.getByText("Git 连接或数据传输失败，请检查云电脑网络后重试。")).toBeTruthy();
  await user.click(retry);
  await screen.findByText("重试请求未确认，请再次重试。");
  vi.mocked(getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: [...base, { ...failed, state: "ready" }] });
  await user.click(retry);
  await waitFor(() => expect(onReady).toHaveBeenCalledOnce());
  expect(startProjectRepositoryClone).toHaveBeenCalledTimes(2);
  const first = vi.mocked(startProjectRepositoryClone).mock.calls[0][0];
  const second = vi.mocked(startProjectRepositoryClone).mock.calls[1][0];
  expect(second.requestId).toBe(first.requestId);
  expect(second).toMatchObject({ workspaceId: "workspace", projectId: "project-1", url: failed.job.retryInput.url, directory: "app" });
  expect(vi.mocked(startProjectRepositoryClone).mock.calls[1][1]).toBe("machine:machine-1");
});

it("快速会话重试使用会话 clone API 并固定执行环境", async () => {
  vi.mocked(getChatConversationPreparation).mockResolvedValue({ state: "failed", resources: [...base, failed] });
  vi.mocked(chatSessionRepositoryCloneStart).mockResolvedValue({ data: failed.job } as never);
  const user = userEvent.setup(); mount();
  await user.click(await screen.findByRole("button", { name: "重试此仓库" }));
  await waitFor(() => expect(chatSessionRepositoryCloneStart).toHaveBeenCalledOnce());
  expect(chatSessionRepositoryCloneStart).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "workspace", conversationId: "conversation", url: failed.job.retryInput.url, requestId: expect.any(String) }), { headers: { "X-Fusion-Machine-ID": "machine-1" } });
});

it.each(["thread_worktree_missing", "thread_head_unavailable"])("Thread %s 只允许恢复后重新检查，不重启 Project clone", async errorCode => {
  const threadRepository = { ...failed, errorCode, job: undefined };
  vi.mocked(getChatConversationPreparation).mockResolvedValue({ state: "failed", resources: [...base, threadRepository] });
  const onReady = vi.fn(); const user = userEvent.setup(); mount("project-1", onReady);
  await screen.findByText("会话工作区不可用，请恢复工作区后重新检查。");
  expect(screen.queryByRole("button", { name: "重试此仓库" })).toBeNull();
  expect(onReady).not.toHaveBeenCalled();
  vi.mocked(getChatConversationPreparation).mockResolvedValue({ state: "ready", resources: [...base, { ...threadRepository, state: "ready" }] });
  await user.click(screen.getByRole("button", { name: "重新检查" }));
  await waitFor(() => expect(onReady).toHaveBeenCalledOnce());
  expect(startProjectRepositoryClone).not.toHaveBeenCalled();
  expect(chatSessionRepositoryCloneStart).not.toHaveBeenCalled();
});
