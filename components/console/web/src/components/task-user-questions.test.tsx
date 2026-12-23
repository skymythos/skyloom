// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, it, expect, vi } from "vitest";
import { TaskUserQuestions, taskQuestionsKey } from "./task-user-questions";
import { WorkflowTaskCard } from "./chat-workflow-panel";
import { HTTPClientError, listTaskQuestions, respondTaskQuestion } from "../lib/http-api";
import type { TaskSnapshot, TaskUserQuestion } from "../lib/types";

vi.mock("../lib/http-api", async (importOriginal) => ({ ...await importOriginal<typeof import("../lib/http-api")>(), listTaskQuestions: vi.fn(), respondTaskQuestion: vi.fn() }));
afterEach(() => { cleanup(); vi.resetAllMocks(); });

const pending: TaskUserQuestion = {
  id: "q-1", workspaceId: "ws", revision: 1, message: "结果如何排序？", schema: { type: "object", required: ["choice"], properties: { choice: { type: "string", enum: ["相关性", "更新时间"] } } },
  state: "pending", waitState: "waiting", deliveryState: "pending", createdAt: "2026-09-26T00:00:00Z",
  taskScope: { taskId: "task-a", workNodeId: "search", attempt: 2, executionGeneration: 4 },
};

it("Chat 与 Tasks 使用同一 questionId；回答提交携带 WorkNode attempt 与 generation，两个入口同步收起", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  let server = pending;
  vi.mocked(listTaskQuestions).mockImplementation(async () => [server]);
  vi.mocked(respondTaskQuestion).mockImplementation(async () => { server = { ...pending, state: "answered", revision: 2, answers: { choice: "相关性" }, waitState: "returned", deliveryState: "accepted" }; return server; });
  const open = vi.fn();
  const user = userEvent.setup();
  render(<QueryClientProvider client={client}><div aria-label="Chat"><TaskUserQuestions workspaceId="ws" taskId="task-a" onOpenWorkNode={open} /></div><div aria-label="Tasks"><TaskUserQuestions workspaceId="ws" taskId="task-a" onOpenWorkNode={open} /></div></QueryClientProvider>);
  const chat = within(screen.getByLabelText("Chat"));
  await user.click(await chat.findByRole("radio", { name: "相关性" }));
  await user.click(chat.getByRole("button", { name: "WorkNode" }));
  expect(open).toHaveBeenCalledWith("search");
  await user.click(chat.getByRole("button", { name: "提交回答" }));
  await waitFor(() => expect(respondTaskQuestion).toHaveBeenCalledWith(expect.objectContaining({ workspaceId: "ws", taskId: "task-a", questionId: "q-1", action: "accept", answers: { choice: "相关性" }, expectedRevision: 1, workNodeId: "search", attempt: 2, expectedExecutionGeneration: 4, idempotencyKey: expect.any(String) })));
  await waitFor(() => expect(screen.getAllByRole("button", { name: /已回答/ })).toHaveLength(2));
});

it("读取失败与缺失 taskScope 均不允许提交，也不把另一个 Task 的问题复用过来", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  vi.mocked(listTaskQuestions).mockImplementation(async (_workspaceId, taskId) => taskId === "task-a" ? [{ ...pending, taskScope: { ...pending.taskScope, taskId: "task-other" } }] : []);
  const user = userEvent.setup();
  render(<QueryClientProvider client={client}><TaskUserQuestions workspaceId="ws" taskId="task-a" onOpenWorkNode={vi.fn()} /><TaskUserQuestions workspaceId="ws" taskId="task-b" onOpenWorkNode={vi.fn()} /></QueryClientProvider>);
  expect(await screen.findByText("问题缺少当前 Task 的 WorkNode 归属，暂不能提交。")).toBeTruthy();
  await user.click(screen.getByRole("radio", { name: "相关性" }));
  expect(screen.getByRole("button", { name: "提交回答" }).hasAttribute("disabled")).toBe(true);
  expect(respondTaskQuestion).not.toHaveBeenCalled();
  expect(vi.mocked(listTaskQuestions).mock.calls.map((call) => call[1])).toContain("task-b");
});

it("并发中的旧问题列表晚于回答返回时，不得把已回答覆盖回待回答", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(taskQuestionsKey("ws", "task-a"), [pending], { updatedAt: 0 });
  let releaseList!: (questions: TaskUserQuestion[]) => void;
  vi.mocked(listTaskQuestions).mockImplementation(() => new Promise((resolve) => { releaseList = resolve; }));
  vi.mocked(respondTaskQuestion).mockResolvedValue({ ...pending, state: "answered", revision: 2, answers: { choice: "相关性" }, waitState: "returned", deliveryState: "pending" });
  const user = userEvent.setup();
  render(<QueryClientProvider client={client}><TaskUserQuestions workspaceId="ws" taskId="task-a" onOpenWorkNode={vi.fn()} /></QueryClientProvider>);
  await waitFor(() => expect(listTaskQuestions).toHaveBeenCalled());
  await user.click(screen.getByRole("radio", { name: "相关性" }));
  await user.click(screen.getByRole("button", { name: "提交回答" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "问题 · 已回答" })).toBeTruthy());
  await act(async () => { releaseList([pending]); });
  expect(screen.getByRole("button", { name: "问题 · 已回答" })).toBeTruthy();
  expect(screen.getByText("已保存，待接收")).toBeTruthy();
});

it("409 冲突后重新读取 revision，保留已选草稿供再次提交", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  let server = pending;
  vi.mocked(listTaskQuestions).mockImplementation(async () => [server]);
  vi.mocked(respondTaskQuestion).mockImplementation(async () => {
    server = { ...pending, revision: 2 };
    throw new HTTPClientError(409, "question.conflict", "question revision changed");
  });
  const user = userEvent.setup();
  render(<QueryClientProvider client={client}><TaskUserQuestions workspaceId="ws" taskId="task-a" onOpenWorkNode={vi.fn()} /></QueryClientProvider>);
  await user.click(await screen.findByRole("radio", { name: "相关性" }));
  await user.click(screen.getByRole("button", { name: "提交回答" }));
  expect(await screen.findByText("问题状态已变化，请核对最新状态；草稿已保留。")).toBeTruthy();
  await waitFor(() => expect(client.getQueryData<TaskUserQuestion[]>(taskQuestionsKey("ws", "task-a"))?.[0]?.revision).toBe(2));
  expect(screen.getByRole("radio", { name: "相关性" }).getAttribute("aria-checked")).toBe("true");
  await user.click(screen.getByRole("button", { name: "提交回答" }));
  await waitFor(() => expect(respondTaskQuestion).toHaveBeenLastCalledWith(expect.objectContaining({ expectedRevision: 2, answers: { choice: "相关性" } })));
});

it("卡片与问题入口共用 Query 时仍调用真实列表，旧 revision 不能覆盖已回答状态", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const task: TaskSnapshot = { taskId: "task-a", workspaceId: "ws", title: "搜索任务", flowId: "flow", flowVersion: "1", repository: "repo", baseBranch: "main", status: "running", executionGeneration: 4, context: { objective: "", revision: 1, frozenAt: "", flowInputs: {}, documents: [], workItems: [] }, model: { gatewayId: "gateway", gatewayRevision: 1, profile: "coding", providerId: "provider", modelId: "model" }, worknodes: [{ id: "search", title: "检索逻辑", status: "running", attempt: 2 }], questions: [pending] };
  const answered = { ...pending, revision: 2, state: "answered" as const, answers: { choice: "相关性" }, waitState: "returned" as const, deliveryState: "accepted" as const };
  vi.mocked(listTaskQuestions).mockResolvedValueOnce([answered]).mockResolvedValueOnce([pending]);
  render(<QueryClientProvider client={client}><TaskUserQuestions workspaceId="ws" taskId="task-a" snapshotQuestions={[pending]} onOpenWorkNode={vi.fn()} /><WorkflowTaskCard task={task} onSelect={vi.fn()} onOpenTask={vi.fn()} /><WorkflowTaskCard task={{ ...task, taskId: "task-b", title: "旧协议任务", questions: [{ ...pending, taskScope: undefined as unknown as TaskUserQuestion["taskScope"] }] }} onSelect={vi.fn()} onOpenTask={vi.fn()} /></QueryClientProvider>);
  const card = within(screen.getByRole("article", { name: "任务：搜索任务" }));
  expect(card.getByText("待回答")).toBeTruthy();
  expect(within(screen.getByRole("article", { name: "任务：旧协议任务" })).getByText("运行中")).toBeTruthy();
  await act(async () => { await client.invalidateQueries({ queryKey: taskQuestionsKey("ws", "task-a"), exact: true }); });
  expect(listTaskQuestions).toHaveBeenCalledWith("ws", "task-a");
  await waitFor(() => expect(card.getByText("运行中")).toBeTruthy());
  await act(async () => { await client.invalidateQueries({ queryKey: taskQuestionsKey("ws", "task-a"), exact: true }); });
  expect(client.getQueryData<TaskUserQuestion[]>(taskQuestionsKey("ws", "task-a"))?.[0]?.revision).toBe(2);
  expect(card.getByText("运行中")).toBeTruthy();
});
