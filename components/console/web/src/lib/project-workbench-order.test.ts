import { expect, it } from "vitest";
import type { ChatProjectThread } from "../api/chat-projects";
import type { ProjectWorkItem } from "../api/project-workbench";
import { compareThreadAttention } from "./project-workbench-order";

function thread(id: string, executionState: NonNullable<ChatProjectThread["overview"]>["executionState"], priority: number, lastProgressAt?: string) {
  return { id, workItemId: id, state: "active", overview: { executionState, boardColumn: executionState === "succeeded" ? "review" : executionState === "failed" ? "blocked" : "progress", lastProgressAt }, updatedAt: "2026-10-20T00:00:00Z", priority } as unknown as ChatProjectThread & { priority: number };
}
it("问题、异常、待验收、运行按注意力排，优先级与可信进展优先于心跳", () => {
  const threads = [thread("done", "succeeded", 0), thread("running", "running", 0), thread("failed", "failed", 0), thread("question", "waiting_input", 0), thread("review", "succeeded", 0), thread("high", "failed", 2, "2026-10-19T01:00:00Z"), thread("recent", "failed", 2, "2026-10-20T01:00:00Z")];
  const workItems = threads.map(value => ({ id: value.id, priority: value.priority }) as ProjectWorkItem);
  expect(threads.sort((a, b) => compareThreadAttention(a, b, workItems)).map(value => value.id)).toEqual(["question", "recent", "high", "failed", "done", "review", "running"]);
  const first = thread("a", "running", 0, "2026-10-20T00:00:00Z");
  const second = thread("b", "running", 0, "2026-10-20T00:00:00Z");
  first.updatedAt = "2026-10-22T00:00:00Z";
  expect(compareThreadAttention(first, second, [])).toBeLessThan(0);
});
