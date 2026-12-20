import { describe, expect, it } from "vitest";
import {
  countSidebarStatuses,
  selectSidebarThreads,
  sidebarConversationStatus,
  sidebarOverviewURL,
  sidebarThreadStatus,
  sidebarThreadURL,
  sortSidebarConversations,
  type SidebarThread,
} from "./sidebar-thread-status";
import type { ChatConversation } from "./types";
const thread = { id: "t-1", source: "user", activeTurnCount: 0, state: "ready" } as unknown as SidebarThread;
describe("sidebarThreadStatus", () => {
  it("真实工作状态优先于来源与遗留状态", () => {
    expect(sidebarThreadStatus({ ...thread, activeTurnCount: 1 })).toBe("running");
    expect(sidebarThreadStatus({ ...thread, overview: { executionState: "queued" } })).toBe("queued");
    expect(sidebarThreadStatus({ ...thread, lastTurnStatus: "failed" })).toBe("failed");
    expect(sidebarThreadStatus({ ...thread, state: "preparing" })).toBe("preparing");
  });
  it("等待本人输入优先活跃计数，待审批独立识别，其他阻塞单独显示", () => {
    expect(sidebarThreadStatus({ ...thread, activeTurnCount: 1, overview: { executionState: "waiting_input" } })).toBe("waiting_input");
    expect(sidebarThreadStatus({ ...thread, id: "ap-1" }, new Set(["ap-1"]))).toBe("awaiting_approval");
    expect(sidebarThreadStatus({ ...thread, id: "ap-1", overview: { executionState: "waiting_input" } }, new Set(["ap-1"]))).toBe("waiting_input");
    expect(sidebarThreadStatus({ ...thread, overview: { blocker: { reason: "等待远端服务" } } })).toBe("blocked");
  });
  it("验收、停止、未知和失败各保留真实状态", () => {
    expect(sidebarThreadStatus({ ...thread, overview: { reviewState: "pending" } })).toBe("review");
    expect(sidebarThreadStatus({ ...thread, overview: { boardColumn: "review" } })).toBe("review");
    expect(sidebarThreadStatus({ ...thread, overview: { executionState: "cancelled" } })).toBe("stopped");
    expect(sidebarThreadStatus({ ...thread, overview: { executionState: "unknown" } })).toBe("unknown");
    expect(sidebarThreadStatus({ ...thread, overview: { executionState: "failed" } })).toBe("failed");
  });
  it("空闲显示来源，旧执行默认Agent", () => {
    expect(sidebarThreadStatus(thread)).toBe("user");
    expect(sidebarThreadStatus({ ...thread, source: undefined })).toBe("agent");
  });
  it("子讨论地址保留主会话并选择右面板，总览地址保留 manage=threads", () => {
    expect(sidebarThreadURL("w", "p", "main", "child")).toBe("/w/w/chat?mode=agent&project=p&conversation=main&panel=threads&thread=child");
    expect(sidebarOverviewURL("w", "p", "main")).toBe("/w/w/chat?mode=agent&project=p&conversation=main&manage=threads");
    expect(sidebarOverviewURL("w", "p")).toBe("/w/w/chat?mode=agent&project=p&manage=threads");
  });
  it("侧栏配额优先保留需要关注的 5 条并排重归档项", () => {
    const items = [
      { ...thread, id: "arch", archived: true, overview: { executionState: "waiting_input" } },
      { ...thread, id: "done-1" },
      { ...thread, id: "run-1", activeTurnCount: 1 },
      { ...thread, id: "rev-1", overview: { reviewState: "pending" } },
      { ...thread, id: "fail-1", lastTurnStatus: "failed" },
      { ...thread, id: "wait-1", overview: { executionState: "waiting_input" } },
      { ...thread, id: "ap-1" },
      { ...thread, id: "run-2", activeTurnCount: 1 },
    ] as SidebarThread[];
    const selected = selectSidebarThreads(items, new Set(["ap-1"]), 5);
    expect(selected.total).toBe(7);
    expect(selected.overflow).toBe(2);
    expect(selected.visible.map((item) => item.id)).toEqual(["wait-1", "ap-1", "fail-1", "rev-1", "run-1"]);
  });

  it("Quick Chat 状态映射与 Thread 对齐并自动按优先级上提排序", () => {
    const base: ChatConversation = {
      id: "qc",
      userId: "u-1",
      workspaceId: "w-1",
      type: "agent_session",
      title: "Quick",
      createdAt: "2026-12-07T00:00:00Z",
      updatedAt: "2026-12-07T01:00:00Z",
    };
    expect(sidebarConversationStatus({ ...base, executionState: "waiting_input" })).toBe("waiting_input");
    expect(sidebarConversationStatus({ ...base, executionState: "awaiting_approval" })).toBe("awaiting_approval");
    expect(sidebarConversationStatus({ ...base, lastTurnStatus: "failed" })).toBe("failed");
    expect(sidebarConversationStatus({ ...base, executionState: "running", runningTurnCount: 1 })).toBe("running");
    expect(sidebarConversationStatus({ ...base, executionState: "queued", runningTurnCount: 1 })).toBe("queued");
    expect(sidebarConversationStatus({ ...base, lastTurnStatus: "canceled" })).toBe("stopped");
    expect(sidebarConversationStatus(base)).toBe("user");

    const items: ChatConversation[] = [
      { ...base, id: "idle-new", updatedAt: "2026-12-07T10:00:00Z" },
      { ...base, id: "stopped", lastTurnStatus: "canceled", updatedAt: "2026-12-07T09:00:00Z" },
      { ...base, id: "queued", executionState: "queued", runningTurnCount: 1, updatedAt: "2026-12-07T02:00:00Z" },
      { ...base, id: "run-old", executionState: "running", runningTurnCount: 1, updatedAt: "2026-12-07T03:00:00Z" },
      { ...base, id: "run-new", executionState: "running", runningTurnCount: 1, updatedAt: "2026-12-07T08:00:00Z" },
      { ...base, id: "failed", lastTurnStatus: "failed", updatedAt: "2026-12-07T01:00:00Z" },
      { ...base, id: "approval", executionState: "awaiting_approval", updatedAt: "2026-12-07T01:30:00Z" },
      { ...base, id: "wait", executionState: "waiting_input", updatedAt: "2026-12-07T01:00:00Z" },
    ];
    const sorted = sortSidebarConversations(items);
    expect(sorted.map((item) => item.id)).toEqual([
      "wait",
      "approval",
      "failed",
      "run-new",
      "run-old",
      "queued",
      "stopped",
      "idle-new",
    ]);
    expect(countSidebarStatuses(sorted.map((item) => sidebarConversationStatus(item)))).toEqual({
      failedCount: 1,
      approvalCount: 1,
      waitingCount: 1,
      reviewCount: 0,
      runningCount: 3,
    });
  });
});
