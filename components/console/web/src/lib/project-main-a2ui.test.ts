import { describe, expect, it } from "vitest";
import type { ChatProjectThread, ThreadDispatchOperation } from "../api/chat-projects";
import type { ProjectWorkItem } from "../api/project-workbench";
import { buildProjectA2uiItems, collectProjectA2uiThreadIds, findUnlockedDownstream, reconcileA2uiRound } from "./project-main-a2ui";

function thread(id: string, extra: Partial<ChatProjectThread> = {}): ChatProjectThread {
  return {
    id,
    workspaceId: "ws-1",
    projectId: "proj-1",
    parentConversationId: "main-1",
    name: id,
    title: id,
    objective: `${id} obj`,
    kind: "execution",
    state: "active",
    context: { project: { id: "proj-1", userId: "u-1", workspaceId: "ws-1", name: "proj", rootPath: "/p", revision: 1, archived: false, createdAt: "", updatedAt: "" }, memories: [] },
    repositories: [],
    revision: 1,
    activeTurnCount: 0,
    createdAt: "",
    updatedAt: "",
    ...extra,
  };
}

function dispatch(id: string, threadId: string, phase: ThreadDispatchOperation["phase"] = "awaiting_approval"): ThreadDispatchOperation {
  return {
    id,
    workspaceId: "ws-1",
    projectId: "proj-1",
    parentConversationId: "main-1",
    workItemId: `wi-${id}`,
    operationRevision: 1,
    revision: 1,
    requestSha256: "sha",
    phase,
    threadId,
    title: `Dispatch ${threadId}`,
  };
}

describe("project-main-a2ui", () => {
  it("按 failed -> approval -> question -> review 顺序构建待办并过滤归档/普通讨论/只读无变更交付", () => {
    const items = buildProjectA2uiItems(
      [
        thread("th-rev", { overview: { boardColumn: "review", reviewState: "pending" } }),
        thread("th-rev-readonly", {
          overview: {
            boardColumn: "review",
            reviewState: "pending",
            latestDelivery: {
              id: "del-ro",
              digest: "sha-ro",
              threadId: "th-rev-readonly",
              turnId: "turn-ro",
              executionStatus: "succeeded",
              hasRepositoryChanges: false,
              verification: [],
              createdAt: "",
            },
          },
        }),
        thread("th-q", { overview: { executionState: "waiting_input" } }),
        thread("th-fail", { overview: { executionState: "failed" } }),
        thread("th-ap"),
        thread("th-disc", { kind: "discussion", overview: { executionState: "failed" } }),
        thread("th-arch", { archived: true, overview: { executionState: "failed" } }),
      ],
      [dispatch("op-1", "th-ap")],
    );
    expect(items.map((item) => [item.kind, item.threadId])).toEqual([
      ["failed", "th-fail"],
      ["approval", "th-ap"],
      ["question", "th-q"],
      ["review", "th-rev"],
    ]);

    const collected = collectProjectA2uiThreadIds(
      [
        thread("th-rev", { overview: { boardColumn: "review", reviewState: "pending" } }),
        thread("th-q", { overview: { executionState: "waiting_input" } }),
        thread("th-fail", { overview: { executionState: "failed" } }),
        thread("th-ap"),
        thread("th-run", { overview: { executionState: "running" } }),
        thread("th-done", { overview: { boardColumn: "done", reviewState: "accepted" } }),
      ],
      [
        dispatch("op-1", "th-ap"),
        { ...dispatch("op-new", "op-new"), threadId: undefined },
      ],
    );
    expect([...collected].sort()).toEqual(["th-ap", "th-fail", "th-q", "th-rev"]);
  });

  it("处理当前项后自动推进到下一待办，同锚点新事件原地合并，新对话后全清轮次开启新卡", () => {
    const workItems: ProjectWorkItem[] = [
      { id: "wi-1", operationId: "op-r", operationRevision: 1, requirementsRevision: 1, threadId: "th-rev", title: "upstream", phase: "settled", priority: 10, dependencies: [], createdAt: "", updatedAt: "" },
      { id: "wi-2", operationId: "op-d", operationRevision: 1, requirementsRevision: 1, threadId: "th-down", title: "downstream", phase: "planned", priority: 5, dependencies: [{ workItemId: "wi-1", operationRevision: 1, requirementsRevision: 1, condition: "accepted", downstreamWorkItemId: "wi-2", state: "waiting", threadId: "th-rev" }], createdAt: "", updatedAt: "" },
    ];
    const threads = [
      thread("th-q", { title: "限流确认", overview: { executionState: "waiting_input" } }),
      thread("th-rev", { title: "转换单测", workItemId: "wi-1", overview: { boardColumn: "review", reviewState: "pending" } }),
      thread("th-down", { title: "同步客户端类型", workItemId: "wi-2", overview: { executionState: "queued" } }),
    ];
    expect(findUnlockedDownstream("th-rev", workItems, threads)).toEqual([{ id: "th-down", title: "同步客户端类型" }]);

    const round1 = reconcileA2uiRound(undefined, buildProjectA2uiItems(threads, []), "msg-1", threads, [], workItems)!;
    expect(round1.activeKey).toBe("question:th-q");
    // 输入无实质变化时必须保持原对象引用，避免 React effect 循环更新
    expect(reconcileA2uiRound(round1, buildProjectA2uiItems(threads, []), "msg-1", threads, [], workItems)).toBe(round1);

    // 同一锚点下先回答 th-q：保留已处理记录并自动推进到 th-rev
    const afterQThreads = [
      thread("th-q", { title: "限流确认", overview: { executionState: "running" } }),
      threads[1],
      threads[2],
    ];
    const round1Step2 = reconcileA2uiRound(round1, buildProjectA2uiItems(afterQThreads, []), "msg-1", afterQThreads, [], workItems)!;
    expect(round1Step2.activeKey).toBe("review:th-rev");
    expect(round1Step2.items.find((i) => i.key === "question:th-q")?.pending).toBe(false);

    // 同一锚点下又冒出 th-ap：原地并入并聚焦新项
    const withNewThreads = [...afterQThreads, thread("th-ap", { title: "新监控埋点" })];
    const ops = [dispatch("op-new", "th-ap")];
    const merged = reconcileA2uiRound(round1Step2, buildProjectA2uiItems(withNewThreads, ops), "msg-1", withNewThreads, ops, workItems)!;
    expect(merged.items).toHaveLength(3);
    expect(merged.activeKey).toBe("approval:th-ap");

    // 全部处理完毕 -> activeKey 清空，保留结算态与下游解锁
    const settledThreads = [
      afterQThreads[0],
      thread("th-rev", { title: "转换单测", workItemId: "wi-1", reviewNote: "单测通过", overview: { boardColumn: "done", reviewState: "accepted" } }),
      threads[2],
      withNewThreads[3],
    ];
    const settledOps = [dispatch("op-new", "th-ap", "accepted")];
    const allDone = reconcileA2uiRound(merged, [], "msg-1", settledThreads, settledOps, workItems)!;
    expect(allDone.activeKey).toBeUndefined();
    expect(allDone.items.every((item) => !item.pending)).toBe(true);
    expect(allDone.items.find((i) => i.key === "review:th-rev")?.unlocked).toEqual([{ id: "th-down", title: "同步客户端类型" }]);

    // 用户发出新消息且无新待办 -> 旧已清轮次退出当前底部卡
    expect(reconcileA2uiRound(allDone, [], "msg-2", settledThreads, settledOps, workItems)).toBeUndefined();
  });
});
