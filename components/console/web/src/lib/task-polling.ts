import type { TaskSnapshot, TaskStatus } from "./types";

const ACTIVE_TASK_STATUSES = new Set<TaskStatus>(["creating", "running", "paused"]);

export function hasActiveTasks(tasks: TaskSnapshot[] | undefined): boolean {
  return tasks?.some((task) => ACTIVE_TASK_STATUSES.has(task.status)) ?? false;
}

export function isTaskStatusActive(status?: TaskStatus): boolean {
  return Boolean(status && ACTIVE_TASK_STATUSES.has(status));
}

export function hasActiveTask(tasks: TaskSnapshot[] | undefined, taskId: string): boolean {
  return tasks?.some((task) => task.taskId === taskId && ACTIVE_TASK_STATUSES.has(task.status)) ?? false;
}
