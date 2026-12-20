import { describe, expect, it } from "vitest";
import type { TaskSnapshot } from "./types";
import { hasActiveTask, hasActiveTasks } from "./task-polling";

function task(taskId: string, status: TaskSnapshot["status"]): TaskSnapshot {
  return { taskId, status } as TaskSnapshot;
}

describe("task polling", () => {
  it("stops polling when every task is terminal", () => {
    const tasks = [task("done", "completed"), task("failed", "failed"), task("canceled", "canceled")];
    expect(hasActiveTasks(tasks)).toBe(false);
    expect(hasActiveTask(tasks, "done")).toBe(false);
  });

  it("polls only while an applicable task is active", () => {
    const tasks = [task("running", "running"), task("done", "completed")];
    expect(hasActiveTasks(tasks)).toBe(true);
    expect(hasActiveTask(tasks, "running")).toBe(true);
    expect(hasActiveTask(tasks, "done")).toBe(false);
  });
});
