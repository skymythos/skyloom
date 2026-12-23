import type { WorkflowFeedback } from "../lib/i18n/workflow-feedback";
import { create } from "zustand";
import type { TaskEvent, TaskSnapshot } from "../lib/types";

interface TaskStore {
  snapshot: TaskSnapshot | null;
  events: TaskEvent[];
  lastSeq: number;
  connected: boolean;
  selectedWorkNodeId: string | null;
  followsActiveStage: boolean;
  error: WorkflowFeedback | null;
  reset: () => void;
  setSnapshot: (snapshot: TaskSnapshot) => void;
  applyEvent: (event: TaskEvent) => void;
  setConnected: (connected: boolean) => void;
  selectStage: (workNodeId: string) => void;
  followActiveStage: () => void;
  setError: (error: WorkflowFeedback | null) => void;
}

export const MAX_TASK_EVENTS = 2_000;

const CRITICAL_TASK_EVENT_TYPES = new Set([
  "session.started",
  "session.completed",
  "session.failed",
  "session.user_message",
  "session.assistant_message",
  "session.plan.updated",
  "session.plan.removed",
]);

function isCriticalTaskEvent(event: TaskEvent): boolean {
  return CRITICAL_TASK_EVENT_TYPES.has(event.type)
    || event.type.startsWith("task.")
    || event.type.startsWith("worknode.");
}

function appendBoundedTaskEvents(events: TaskEvent[], event: TaskEvent, maxEvents = MAX_TASK_EVENTS): TaskEvent[] {
  if (events.length < maxEvents) return [...events, event];
  const next = [...events, event];
  while (next.length > maxEvents) {
    const evictIndex = next.findIndex((item) => !isCriticalTaskEvent(item));
    next.splice(evictIndex >= 0 ? evictIndex : 0, 1);
  }
  return next;
}

const initialState = {
  snapshot: null,
  events: [] as TaskEvent[],
  lastSeq: 0,
  connected: false,
  selectedWorkNodeId: null as string | null,
  followsActiveStage: true,
  error: null as WorkflowFeedback | null,
};

export const useTaskStore = create<TaskStore>((set) => ({
  ...initialState,
  reset: () => set(initialState),
  setSnapshot: (snapshot) =>
    set((state) => {
      const converged = preferAdvancedSnapshot(state.snapshot, snapshot);
      return {
        snapshot: converged,
        selectedWorkNodeId: state.followsActiveStage
          ? activeWorkNodeID(converged) ?? state.selectedWorkNodeId ?? converged.worknodes[0]?.id ?? null
          : state.selectedWorkNodeId ?? converged.worknodes[0]?.id ?? null,
      };
    }),
  applyEvent: (event) =>
    set((state) => {
      if (event.seq <= state.lastSeq) return state;
      const snapshot = event.snapshot ? preferAdvancedSnapshot(state.snapshot, event.snapshot) : state.snapshot;
      const automaticallySelected =
        (snapshot ? activeWorkNodeID(snapshot) : null) ??
        state.selectedWorkNodeId ??
        snapshot?.worknodes[0]?.id ??
        null;
      return {
        ...state,
        snapshot,
        events: appendBoundedTaskEvents(state.events, event),
        lastSeq: event.seq,
        selectedWorkNodeId: state.followsActiveStage ? automaticallySelected : state.selectedWorkNodeId ?? automaticallySelected,
      };
    }),
  setConnected: (connected) => set({ connected }),
  selectStage: (selectedWorkNodeId) => set({ selectedWorkNodeId, followsActiveStage: false }),
  followActiveStage: () =>
    set((state) => ({
      followsActiveStage: true,
      selectedWorkNodeId: state.snapshot ? activeWorkNodeID(state.snapshot) ?? state.selectedWorkNodeId : state.selectedWorkNodeId,
    })),
  setError: (error) => set({ error }),
}));

function activeWorkNodeID(snapshot: TaskSnapshot): string | null {
  return snapshot.worknodes.find((stage) => stage.status === "running")?.id ??
    snapshot.worknodes.find((stage) => stage.status === "failed")?.id ??
    [...snapshot.worknodes].reverse().find((stage) => stage.status === "completed")?.id ??
    snapshot.worknodes[0]?.id ??
    null;
}

const stageProgress = { pending: 0, running: 1, completed: 2, failed: 2, superseded: 2 } as const;

function preferAdvancedSnapshot(current: TaskSnapshot | null, incoming: TaskSnapshot): TaskSnapshot {
  if (!current || current.taskId !== incoming.taskId) return incoming;
  const questions = mergeQuestions(current.questions, incoming.questions);
  const currentGeneration = current.executionGeneration ?? 0;
  const incomingGeneration = incoming.executionGeneration ?? 0;
  if (incomingGeneration > currentGeneration) return { ...incoming, questions };
  if (incomingGeneration < currentGeneration) return { ...current, questions };
  // 创建重试沿用 executionGeneration；先按创建进度排序，才能从旧失败进入重新排队。
  // 例如 attempt 20 failed → 20 queued → 21 running；迟到的旧失败不能覆盖新进度。
  const creationOrder = compareCreationProgress(current.creation, incoming.creation);
  if (creationOrder > 0) return { ...incoming, questions };
  if (creationOrder < 0) return { ...current, questions };
  const currentTerminal = current.status === "completed" || current.status === "failed" || current.status === "canceled";
  const incomingTerminal = incoming.status === "completed" || incoming.status === "failed" || incoming.status === "canceled";
  if (currentTerminal) return mergeTerminalMetadata(current, incoming, questions);
  if (incomingTerminal) return { ...incoming, questions };

  const incomingStages = new Map(incoming.worknodes.map((stage) => [stage.id, stage]));
  const regresses = current.worknodes.some((stage) => {
    const candidate = incomingStages.get(stage.id);
    return candidate !== undefined && stageProgress[candidate.status] < stageProgress[stage.status];
  });
  return regresses ? { ...current, questions } : { ...incoming, questions };
}

// 执行终态保持单调，但运行时恢复、学习回执和合并请求拥有独立生命周期。
// 同代次归档不能被迟到的 available=true 复活；新 runtimeGeneration 可以恢复可用性。
function mergeTerminalMetadata(current: TaskSnapshot, incoming: TaskSnapshot, questions: TaskSnapshot["questions"]): TaskSnapshot {
  const currentRuntime = current.runtimeGeneration ?? 0;
  const incomingRuntime = incoming.runtimeGeneration ?? 0;
  const newerRuntime = incomingRuntime >= currentRuntime;
  const runtimeAvailable = !newerRuntime || incoming.runtimeAvailable === undefined
    ? current.runtimeAvailable
    : incomingRuntime === currentRuntime && current.runtimeAvailable === false
      ? false
      : incoming.runtimeAvailable;
  const receipt = incoming.memoryContribution;
  const memoryContribution = receipt && (!current.memoryContribution || Date.parse(receipt.updatedAt) >= Date.parse(current.memoryContribution.updatedAt))
    ? receipt : current.memoryContribution;
  return {
    ...current,
    runtimeGeneration: newerRuntime ? incoming.runtimeGeneration ?? current.runtimeGeneration : current.runtimeGeneration,
    runtimeAvailable,
    memoryContribution,
    mergeRequest: incoming.mergeRequest ?? current.mergeRequest,
    questions,
  };
}

function compareCreationProgress(current: TaskSnapshot["creation"], incoming: TaskSnapshot["creation"]): number {
  if (!current || !incoming || current.runId !== incoming.runId) return 0;
  if (incoming.attempt !== current.attempt) return incoming.attempt - current.attempt;
  // 创建已完成后的执行终态仍由 executionGeneration 保护，不因元数据时间变化而重开。
  if (current.phase === "done" && incoming.phase === "done") return 0;
  const currentTime = Date.parse(current.updatedAt);
  const incomingTime = Date.parse(incoming.updatedAt);
  if (!Number.isFinite(currentTime) || !Number.isFinite(incomingTime)) return 0;
  return incomingTime - currentTime;
}

// Task 执行状态可能单调不变，但问题回答与交付会独立递增 revision。
function mergeQuestions(current: TaskSnapshot["questions"], incoming: TaskSnapshot["questions"]): TaskSnapshot["questions"] {
  if (!current?.length) return incoming;
  if (!incoming?.length) return current;
  const byId = new Map(current.map((question) => [question.id, question]));
  for (const question of incoming) {
    const old = byId.get(question.id);
    if (!old || question.revision >= old.revision) byId.set(question.id, question);
  }
  return [...byId.values()];
}
