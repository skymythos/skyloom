import { describe, expect, it } from "vitest";
import type { ChatProjectThread } from "../api/chat-projects";
import { threadBoardColumn } from "./project-thread-overview";
const base = { id: "thread", state: "active", reviewStatus: "accepted", activeTurnCount: 0 } as ChatProjectThread;
describe("Thread 看板状态投影", () => {
  it.each(["todo", "progress", "blocked", "review", "done", "cancelled"] as const)("使用服务端当前代次列 %s，不依赖最后一次执行", column => {
    expect(threadBoardColumn({ ...base, lastTurnStatus: "failed", overview: { boardColumn: column } })).toBe(column);
  });
  it("缺失/未知服务端投影进入受阻，旧验收不会被升级为完成", () => {
    expect(threadBoardColumn({ ...base, overview: {} })).toBe("blocked");
    expect(threadBoardColumn({ ...base, lastTurnStatus: "succeeded" })).toBe("review");
    expect(threadBoardColumn({ ...base, lastTurnStatus: "failed" })).toBe("blocked");
    expect(threadBoardColumn({ ...base, lastTurnStatus: "queued" })).toBe("todo");
    expect(threadBoardColumn({ ...base, lastTurnStatus: "canceled" })).toBe("blocked");
    expect(threadBoardColumn({ ...base, activeTurnCount: 2 })).toBe("blocked");
  });
});
