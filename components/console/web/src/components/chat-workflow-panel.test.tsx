import { ConsolePreferencesProvider, useConsolePreferences } from "./console-preferences";
import userEvent from "@testing-library/user-event";
// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { TaskSnapshot } from "../lib/types";
import { ChatWorkflowPanel, WorkflowTaskCard } from "./chat-workflow-panel";
import { WorkNodeProgressDAG } from "./worknode-progress-dag";
import { StageInspector } from "./worknode-inspector";
import { MemoryRouter } from "react-router-dom";

vi.mock("../lib/http-api", async (importOriginal) => ({
  ...await importOriginal<typeof import("../lib/http-api")>(),
  getTaskObservabilityTrace: vi.fn(async () => ({ spans: [] })),
}));

afterEach(cleanup);

it("Chat 与 Workflow 对累积依赖只绘制相同的直接执行连线", () => {
  const worknodes = [
    { id: "end", title: "验证", status: "pending" as const, dependsOn: ["start", "middle"] },
    { id: "middle", title: "实现", status: "pending" as const, dependsOn: ["start"] },
    { id: "start", title: "分析", status: "failed" as const },
  ];
  render(<QueryClientProvider client={new QueryClient()}><MemoryRouter>
    <WorkNodeProgressDAG worknodes={worknodes} waiting={new Set()} awaiting={new Map()} />
    <StageInspector workspaceId="ws" taskId="task" worknodes={worknodes} selectedWorkNodeId={null}
      taskStatus="failed" taskContext={task.context} connected={false} executionGeneration={1} runtimeGeneration={1}
      onSelectStage={vi.fn()} onOpenTaskContext={vi.fn()} />
  </MemoryRouter></QueryClientProvider>);
  const chat = screen.getByRole("region", { name: "WorkNode 依赖图" });
  const workflow = screen.getByRole("region", { name: "Flow DAG 进度" });
  // 1 → 2 → 3 已表达 1 对 3 的约束，不应再画跨节点的 1 → 3。
  expect(chat.querySelectorAll("svg > g > path")).toHaveLength(2);
  expect(workflow.querySelectorAll("path[data-source]")).toHaveLength(2);
  const edges = (graph: HTMLElement) => [...graph.querySelectorAll("[data-source]")]
    .map((edge) => `${edge.getAttribute("data-source")}->${edge.getAttribute("data-target")}`);
  expect(edges(chat)).toEqual(["start->middle", "middle->end"]);
  expect(edges(workflow)).toEqual(edges(chat));
});

const task: TaskSnapshot = {
  taskId: "task", workspaceId: "ws", title: "配置中心", status: "failed",
  flowId: "flow", flowVersion: "1", repository: "repo", baseBranch: "main",
  context: { objective: "", flowInputs: {}, revision: 1, frozenAt: "", documents: [], workItems: [] },
  model: { gatewayId: "g", gatewayRevision: 1, profile: "coding", providerId: "p", modelId: "m" },
  worknodes: [
    { id: "a-deliver", title: "全量验证与收尾", status: "pending", dependsOn: ["b-cache", "c-protocol"] },
    { id: "b-cache", title: "缓存", status: "pending", dependsOn: ["z-resolve"] },
    { id: "c-protocol", title: "协议对齐", status: "pending", dependsOn: ["z-resolve"] },
    { id: "z-resolve", title: "统一灰度选择", status: "failed" },
  ],
};

function renderPanel(snapshot = task) {
  return render(<QueryClientProvider client={new QueryClient()}><ChatWorkflowPanel
    workspaceId="ws" tasks={[snapshot]} selectedTaskId="task"
    proposals={[{ id: "proposal", conversationId: "chat", turnId: "turn", workspaceId: "ws", userId: "user", kind: "task.create", summary: task.title, payload: {}, status: "applied", revision: 1, createdAt: "", updatedAt: "", result: { resourceKind: "task", resourceId: "task" } }]}
    conversationLoading={false} conversationFailed={false} loading={false} failed={false} deciding={false}
    onApprove={vi.fn()} onReject={vi.fn()} onRetryConversation={vi.fn()} onRetryTasks={vi.fn()}
    onOpenTask={vi.fn()} onSelectTask={vi.fn()} onFocusQuestion={vi.fn()}
  /></QueryClientProvider>);
}

it("摘要进度遵循依赖拓扑，而不是服务端按 ID 返回的数组顺序", () => {
  render(<QueryClientProvider client={new QueryClient()}><WorkflowTaskCard task={task} onSelect={vi.fn()} onOpenTask={vi.fn()} /></QueryClientProvider>);
  const segments = screen.getByRole("img").children;
  expect(segments[0].className).toContain("bg-destructive");
  expect([...segments].map((segment) => segment.getAttribute("title"))).toEqual(["统一灰度选择", "缓存", "协议对齐", "全量验证与收尾"]);
});

it("整体进度绘制真实分支和汇合，节点仅展示名称和状态", () => {
  renderPanel();
  const progress = screen.getByRole("region", { name: "整体进度" });
  expect(within(progress).queryAllByRole("button")).toHaveLength(0);
  expect(within(progress).queryAllByRole("link")).toHaveLength(0);
  const nodes = [...progress.querySelectorAll("[data-worknode-id]")];
  expect(nodes.map((node) => node.getAttribute("data-worknode-id"))).toEqual(["z-resolve", "b-cache", "c-protocol", "a-deliver"]);
  expect(nodes[0].textContent).toContain("失败");
  expect(nodes[0].getAttribute("width")).toBe("126");
  expect(nodes[0].getAttribute("height")).toBe("48");
  expect(nodes[0].querySelector("small")?.textContent).toBe("01");
  expect(nodes[0].querySelector(".lucide-triangle-alert")).toBeTruthy();
  expect([...progress.querySelectorAll("[data-source]")].every((edge) => edge.getAttribute("d")?.includes(" C "))).toBe(true);
  const y = (id: string) => Number(progress.querySelector(`[data-worknode-id="${id}"]`)?.getAttribute("y"));
  expect(y("z-resolve")).toBeLessThan(y("b-cache"));
  expect(y("b-cache")).toBe(y("c-protocol"));
  expect(y("a-deliver")).toBeGreaterThan(y("b-cache"));
  expect([...progress.querySelectorAll("[data-source]")].map((edge) => `${edge.getAttribute("data-source")}->${edge.getAttribute("data-target")}`).sort()).toEqual([
    "b-cache->a-deliver", "c-protocol->a-deliver", "z-resolve->b-cache", "z-resolve->c-protocol",
  ]);
});

it("无节点时表达尚未生成，不绘制虚构节点或依赖", () => {
  renderPanel({ ...task, worknodes: [] });
  expect(screen.getByText("尚未生成 WorkNode")).toBeTruthy();
});

it("复用 Workflow 状态图标和 LIVE 标识，问答等待不会误标执行中", () => {
  const worknodes = [{ id: "running", title: "执行节点", status: "running" as const }];
  const { rerender } = render(<WorkNodeProgressDAG worknodes={worknodes} waiting={new Set()} awaiting={new Map()} />);
  expect(screen.getByText("01 · 实时")).toBeTruthy();
  rerender(<WorkNodeProgressDAG worknodes={worknodes} waiting={new Set(["running"])} awaiting={new Map()} />);
  expect(screen.queryByText("01 · 实时")).toBeNull();
  expect(screen.getByText("01 · 待回答")).toBeTruthy();
  rerender(<WorkNodeProgressDAG worknodes={worknodes} waiting={new Set()} awaiting={new Map([["running", "待接收"]])} />);
  expect(screen.getByText("01 · 待接收")).toBeTruthy();
  expect(screen.queryAllByRole("button")).toHaveLength(0);
});

it("任务准备失败按当前语言解释，用户标题保留且供应商原文不作为状态显示", async () => {
  window.localStorage.clear();
  const user = userEvent.setup();
  const snapshot: TaskSnapshot = { ...task, worknodes: [], creation: { phase: "provisioning", status: "failed", attempt: 1000, updatedAt: "2026-10-08T00:00:00Z", failure: { code: "vendor.future_error", message: "supplier internal diagnostic", retryable: false } } };
  render(<ConsolePreferencesProvider><LanguageToggle /><QueryClientProvider client={new QueryClient()}><WorkflowTaskCard task={snapshot} onSelect={vi.fn()} onOpenTask={vi.fn()} /></QueryClientProvider></ConsolePreferencesProvider>);
  expect(screen.getByText("任务准备失败，请查看任务详情。")).toBeTruthy();
  expect(screen.queryByText("supplier internal diagnostic")).toBeNull();
  await user.click(screen.getByRole("button", { name: "Switch language" }));
  expect(screen.getByText("Task preparation failed. Open the task details.")).toBeTruthy();
  expect(screen.getByRole("article", { name: "Task: 配置中心" })).toBeTruthy();
  window.localStorage.clear();
});

function LanguageToggle() {
  const { toggleLanguage } = useConsolePreferences();
  return <button onClick={toggleLanguage}>Switch language</button>;
}
