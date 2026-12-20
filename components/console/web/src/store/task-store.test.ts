import { beforeEach, describe, expect, it } from "vitest";
import type { StageSnapshot, TaskEvent, TaskSnapshot } from "../lib/types";
import { MAX_TASK_EVENTS, useTaskStore } from "./task-store";

const worknodes = (status: StageSnapshot["status"]): StageSnapshot[] => ["understand", "code", "review", "deliver"].map((id) => ({ id, title: id, status }));

function snapshot(status: TaskSnapshot["status"], stageStatus: StageSnapshot["status"]): TaskSnapshot {
  return {
    taskId: "task-completed",
    workspaceId: "platform-engineering",
    title: "A deliberately long completed task title",
    flowId: "feature-delivery",
    flowVersion: "1.4.2",
    repository: "skymythos/codex-insights",
    baseBranch: "main",
    context: { objective: "", revision: 1, frozenAt: "2026-08-10T00:00:00Z", flowInputs: {}, documents: [], workItems: [] },
    model: { gatewayId: "gateway", gatewayRevision: 1, profile: "coding", providerId: "openai", modelId: "gpt" },
    status,
    worknodes: worknodes(stageStatus),
  };
}

beforeEach(() => useTaskStore.getState().reset());

describe("task store snapshot convergence", () => {
  it("终态仍接收归档与新运行时代次，迟到快照不能复活或覆盖恢复", () => {
    const completed = { ...snapshot("completed", "completed"), executionGeneration: 1, runtimeGeneration: 1, runtimeAvailable: true };
    useTaskStore.getState().setSnapshot(completed);
    useTaskStore.getState().setSnapshot({ ...completed, runtimeAvailable: false });
    expect(useTaskStore.getState().snapshot?.runtimeAvailable).toBe(false);
    useTaskStore.getState().setSnapshot(completed);
    expect(useTaskStore.getState().snapshot?.runtimeAvailable).toBe(false);
    useTaskStore.getState().setSnapshot({ ...completed, runtimeGeneration: 2 });
    expect(useTaskStore.getState().snapshot).toMatchObject({ status: "completed", runtimeGeneration: 2, runtimeAvailable: true });
    useTaskStore.getState().setSnapshot({ ...completed, runtimeAvailable: false });
    expect(useTaskStore.getState().snapshot).toMatchObject({ runtimeGeneration: 2, runtimeAvailable: true });
  });

  it("终态允许合并请求更新并保持已完成节点", () => {
    useTaskStore.getState().setSnapshot(snapshot("completed", "completed"));
    const mergeRequest = { provider: "github", branch: "fusion/task-completed", url: "https://github.com/example/repo/pull/1", number: 1 } as const;
    useTaskStore.getState().setSnapshot({ ...snapshot("running", "pending"), mergeRequest });
    expect(useTaskStore.getState().snapshot).toMatchObject({ status: "completed", mergeRequest });
    expect(useTaskStore.getState().snapshot?.worknodes.every(node => node.status === "completed")).toBe(true);
  });

  it("终态接收新的学习回执，拒绝迟到的旧回执", () => {
    const pending = { status: "pending", attempts: 1, updatedAt: "2026-10-11T00:00:00Z" } as const;
    const captured = { status: "captured", attempts: 2, updatedAt: "2026-10-11T00:01:00Z" } as const;
    useTaskStore.getState().setSnapshot({ ...snapshot("completed", "completed"), memoryContribution: pending });
    useTaskStore.getState().setSnapshot({ ...snapshot("completed", "completed"), memoryContribution: captured });
    expect(useTaskStore.getState().snapshot?.memoryContribution).toEqual(captured);
    useTaskStore.getState().setSnapshot({ ...snapshot("completed", "completed"), memoryContribution: pending });
    expect(useTaskStore.getState().snapshot?.memoryContribution).toEqual(captured);
  });

  it("任务失败时优先查看失败节点，而不是按字母排在前面的 pending 或已完成节点", () => {
    const value: TaskSnapshot = { ...snapshot("failed", "pending"), worknodes: [
      { id: "a-pending", title: "未执行", status: "pending" },
      { id: "b-completed", title: "已完成", status: "completed" },
      { id: "c-failed", title: "启动失败", status: "failed", failure: "Runtime lock is not installed" },
    ] };
    useTaskStore.getState().setSnapshot(value);
    expect(useTaskStore.getState().selectedWorkNodeId).toBe("c-failed");
    useTaskStore.getState().selectStage("a-pending");
    useTaskStore.getState().applyEvent({ seq: 1, taskId: value.taskId, type: "task.failed", snapshot: value, at: "2026-09-30T05:13:40Z" });
    expect(useTaskStore.getState().selectedWorkNodeId).toBe("a-pending");
    useTaskStore.getState().followActiveStage();
    expect(useTaskStore.getState().selectedWorkNodeId).toBe("c-failed");
  });

  it("lets the current HTTP snapshot advance state after an old backlog event arrives first", () => {
    useTaskStore.getState().applyEvent({ seq: 1, taskId: "task-completed", type: "task.snapshot", snapshot: snapshot("running", "pending"), at: "2026-08-10T00:00:00Z" });
    useTaskStore.getState().setSnapshot(snapshot("completed", "completed"));

    expect(useTaskStore.getState().snapshot?.status).toBe("completed");
    expect(useTaskStore.getState().snapshot?.worknodes.every((stage) => stage.status === "completed")).toBe(true);
  });

  it("does not let replayed running snapshots regress a terminal HTTP snapshot", () => {
    useTaskStore.getState().setSnapshot(snapshot("completed", "completed"));
    const staleEvent: TaskEvent = { seq: 2, taskId: "task-completed", type: "task.snapshot", snapshot: snapshot("running", "pending"), at: "2026-08-10T00:00:01Z" };
    useTaskStore.getState().applyEvent(staleEvent);

    expect(useTaskStore.getState().snapshot?.status).toBe("completed");
    expect(useTaskStore.getState().snapshot?.worknodes.filter((stage) => stage.status === "completed")).toHaveLength(4);
    expect(useTaskStore.getState().events).toContainEqual(staleEvent);
    useTaskStore.getState().setSnapshot({ ...snapshot("canceled", "completed"), taskId: "task-canceled", executionGeneration: 1 });
    useTaskStore.getState().setSnapshot({ ...snapshot("running", "pending"), taskId: "task-canceled", executionGeneration: 1 });
    expect(useTaskStore.getState().snapshot?.status).toBe("canceled");
  });

  it("终态和旧执行快照不回退节点，同时接收较新 revision 的问题交付状态", () => {
    const pending = { id: "q-1", workspaceId: "platform-engineering", message: "排序方式？", schema: {}, state: "pending", waitState: "waiting", deliveryState: "pending", revision: 1, createdAt: "2026-08-10T00:00:00Z", taskScope: { taskId: "task-completed", workNodeId: "code", attempt: 1, executionGeneration: 1 } } as const;
    useTaskStore.getState().setSnapshot({ ...snapshot("completed", "completed"), questions: [pending] });
    useTaskStore.getState().applyEvent({ seq: 2, taskId: "task-completed", type: "task.snapshot", snapshot: { ...snapshot("running", "pending"), questions: [{ ...pending, state: "answered", waitState: "interrupted", deliveryState: "uncertain", revision: 2 }] }, at: "2026-08-10T00:00:01Z" });
    expect(useTaskStore.getState().snapshot?.status).toBe("completed");
    expect(useTaskStore.getState().snapshot?.worknodes.every((node) => node.status === "completed")).toBe(true);
    expect(useTaskStore.getState().snapshot?.questions?.[0]).toMatchObject({ id: "q-1", revision: 2, deliveryState: "uncertain" });
    useTaskStore.getState().setSnapshot({ ...snapshot("completed", "completed"), questions: [pending] });
    expect(useTaskStore.getState().snapshot?.questions?.[0]?.revision).toBe(2);
  });

  it("新 execution generation 可从终态重新运行；显式 WorkNode 选择保持锁定，恢复跟随后切换到活跃节点", () => {
    useTaskStore.getState().setSnapshot({ ...snapshot("completed", "completed"), executionGeneration: 3 });
    useTaskStore.getState().selectStage("review");
    const next = { ...snapshot("running", "pending"), executionGeneration: 4, worknodes: worknodes("pending").map((node) => node.id === "code" ? { ...node, status: "running" as const } : node) };
    useTaskStore.getState().setSnapshot(next);
    expect(useTaskStore.getState()).toMatchObject({ selectedWorkNodeId: "review", followsActiveStage: false, snapshot: { status: "running", executionGeneration: 4 } });
    useTaskStore.getState().followActiveStage();
    expect(useTaskStore.getState().selectedWorkNodeId).toBe("code");
    useTaskStore.getState().setSnapshot({ ...snapshot("completed", "completed"), executionGeneration: 3 });
    expect(useTaskStore.getState().snapshot?.executionGeneration).toBe(4);
    useTaskStore.getState().reset();
    expect(useTaskStore.getState()).toMatchObject({ selectedWorkNodeId: null, followsActiveStage: true });
  });

  it("接受同一 execution generation 的创建重试，并拒绝旧失败快照回放", () => {
    const failed: TaskSnapshot = { ...snapshot("failed", "pending"), executionGeneration: 1, worknodes: [], creation: { runId: "creation-1", status: "failed", phase: "freezing", attempt: 20, updatedAt: "2026-09-27T04:00:00Z", failure: { code: "toolchain_incompatible", message: "旧失败", retryable: false } } };
    const queued: TaskSnapshot = { ...failed, status: "creating", creation: { ...failed.creation!, status: "queued", updatedAt: "2026-09-27T04:01:00Z", failure: undefined } };
    const running: TaskSnapshot = { ...snapshot("running", "running"), executionGeneration: 1, creation: { runId: "creation-1", status: "succeeded", phase: "done", attempt: 21, updatedAt: "2026-09-27T04:02:00Z" } };
    useTaskStore.getState().setSnapshot(failed);
    useTaskStore.getState().setSnapshot(queued);
    expect(useTaskStore.getState().snapshot).toMatchObject({ status: "creating", creation: { status: "queued", attempt: 20 } });
    useTaskStore.getState().setSnapshot(failed);
    expect(useTaskStore.getState().snapshot?.status).toBe("creating");
    useTaskStore.getState().setSnapshot(running);
    useTaskStore.getState().applyEvent({ seq: 1, taskId: failed.taskId, type: "task.snapshot", snapshot: failed, at: "2026-09-27T04:03:00Z" });
    expect(useTaskStore.getState().snapshot).toMatchObject({ status: "running", creation: { status: "succeeded", attempt: 21 } });
    expect(useTaskStore.getState().snapshot?.creation?.failure).toBeUndefined();
  });

  it("创建重试可以跳过排队快照直接进入运行，但不能越过更新的 execution generation", () => {
    const failed: TaskSnapshot = { ...snapshot("failed", "pending"), executionGeneration: 2, creation: { runId: "creation-1", status: "failed", phase: "freezing", attempt: 20, updatedAt: "2026-09-27T04:00:00Z" } };
    const running: TaskSnapshot = { ...snapshot("running", "running"), executionGeneration: 2, creation: { runId: "creation-1", status: "succeeded", phase: "done", attempt: 21, updatedAt: "2026-09-27T04:01:00Z" } };
    useTaskStore.getState().setSnapshot(failed);
    useTaskStore.getState().setSnapshot(running);
    expect(useTaskStore.getState().snapshot?.status).toBe("running");
    useTaskStore.getState().setSnapshot({ ...failed, executionGeneration: 1, creation: { ...failed.creation!, attempt: 22 } });
    expect(useTaskStore.getState().snapshot?.status).toBe("running");
  });

  it("创建已完成后仍拒绝同代次的旧运行状态", () => {
    const creation: TaskSnapshot["creation"] = { runId: "creation-1", status: "succeeded", phase: "done", attempt: 21, updatedAt: "2026-09-27T04:00:00Z" };
    useTaskStore.getState().setSnapshot({ ...snapshot("completed", "completed"), creation });
    useTaskStore.getState().setSnapshot({ ...snapshot("running", "pending"), creation: { ...creation, updatedAt: "2026-09-27T04:01:00Z" } });
    expect(useTaskStore.getState().snapshot?.status).toBe("completed");
  });

  it("retains the complete replay and ignores duplicate sequence numbers", () => {
    for (let seq = 1; seq <= 750; seq += 1) {
      useTaskStore.getState().applyEvent({ seq, taskId: "task-completed", workNodeId: "code", type: "session.assistant_message", message: `event-${seq}`, at: "2026-08-10T00:00:01Z" });
    }
    useTaskStore.getState().applyEvent({ seq: 750, taskId: "task-completed", workNodeId: "code", type: "session.assistant_message", message: "duplicate", at: "2026-08-10T00:00:02Z" });

    expect(useTaskStore.getState().events).toHaveLength(750);
    expect(useTaskStore.getState().events[0]?.workNodeId).toBe("code");
    expect(useTaskStore.getState().events[0]?.message).toBe("event-1");
    expect(useTaskStore.getState().events.at(-1)?.message).toBe("event-750");
  });

  it("caps events at MAX_TASK_EVENTS (2000) and evicts oldest non-critical events first", () => {
    useTaskStore.getState().applyEvent({ seq: 1, taskId: "task-cap", workNodeId: "code", type: "session.started", sessionId: "sess-keep", at: "2026-08-10T00:00:00Z" });
    for (let seq = 2; seq <= MAX_TASK_EVENTS + 50; seq += 1) {
      useTaskStore.getState().applyEvent({ seq, taskId: "task-cap", workNodeId: "code", type: "session.usage", at: "2026-08-10T00:00:01Z" });
    }

    const events = useTaskStore.getState().events;
    expect(events).toHaveLength(MAX_TASK_EVENTS);
    expect(events[0]).toMatchObject({ seq: 1, type: "session.started", sessionId: "sess-keep" });
    expect(events[1]?.seq).toBe(52);
    expect(events.at(-1)?.seq).toBe(MAX_TASK_EVENTS + 50);
  });
});
