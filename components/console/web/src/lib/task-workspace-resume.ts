import { createRequestId } from "./request-id";
import { requestHTTP, type ResumeWorkNodeInput } from "./http-api";
import { resolveTaskWorkspace } from "./task-workspace-api";
import type { TaskRecoveryOperationEnvelopeData } from "../api/generated/models";
import { LocalizedError } from "./i18n-errors";

type Pending = { commandId: string; signature: string; input: ResumeWorkNodeInput };
const memory = new Map<string, Pending>();
function read(key: string) { try { return memory.get(key) ?? JSON.parse(sessionStorage.getItem(key) ?? "null") as Pending | null; } catch { return memory.get(key); } }
function save(key: string, value?: Pending) {
  if (value) memory.set(key, value); else memory.delete(key);
  try { if (value) sessionStorage.setItem(key, JSON.stringify(value)); else sessionStorage.removeItem(key); } catch { /* 同页仍保留原命令，禁止因存储失败创建第二个 ID。 */ }
}
export class ResumePendingError extends LocalizedError {
  readonly code = "task.resume_pending";
  constructor(readonly commandId: string, cause?: unknown) { super("taskWorkspace.resumePending", {}, { cause }); }
}

function signature(value: ResumeWorkNodeInput) {
  return JSON.stringify([value.workspaceId, value.taskId, value.workNodeId, value.text ?? "", value.markdown ?? "", value.filename ?? "", value.confirmSideEffects ?? false]);
}
async function status(pending: Pending) {
  const { workspaceId, taskId } = pending.input;
  return requestHTTP<TaskRecoveryOperationEnvelopeData>("task.recovery.get", { workspaceId, taskId, commandId: pending.commandId });
}
function confirm(key: string, pending: Pending, value: TaskRecoveryOperationEnvelopeData) {
  if (value.commandId !== pending.commandId || value.taskId !== pending.input.taskId) throw new ResumePendingError(pending.commandId, value);
  if (value.status === "rejected") {
    save(key);
    throw value.failure
      ? new LocalizedError("taskWorkspace.resumeRejected", { reason: value.failure }, { cause: value })
      : new LocalizedError("taskWorkspace.resumeRejectedFallback", {}, { cause: value });
  }
  const receipt = value.receipt;
  if (value.status !== "applied" || receipt?.generation !== pending.input.expectedExecutionGeneration! + 1 || !receipt.checkpoint?.id || !/^[a-f0-9]{64}$/.test(receipt.checkpoint.sha256)) throw new ResumePendingError(pending.commandId, value);
  save(key);
}

export async function resumeTaskWorkspace(input: ResumeWorkNodeInput): Promise<void> {
  const key = `fusion.task-resume:${input.workspaceId}/${input.taskId}/${input.workNodeId}`;
  let pending = read(key);
  if (pending) {
    const same = pending.signature === signature(input);
    let observed: TaskRecoveryOperationEnvelopeData | undefined;
    try { observed = await status(pending); }
    catch (error) { if (!(typeof error === "object" && error && "status" in error && error.status === 404)) throw new ResumePendingError(pending.commandId, error); }
    if (observed && observed.status !== "pending") {
      confirm(key, pending, observed);
      if (!same) throw new LocalizedError("taskWorkspace.previousResumeCompleted");
      return;
    }
    if (pending.signature !== signature(input)) throw new ResumePendingError(pending.commandId);
  } else {
    const target = await resolveTaskWorkspace(input.workspaceId, input.taskId, input.workNodeId);
    if ((input.expectedAttempt !== undefined && input.expectedAttempt !== target.attempt) || (input.expectedExecutionGeneration !== undefined && input.expectedExecutionGeneration !== target.executionGeneration) || (input.expectedRuntimeGeneration !== undefined && input.expectedRuntimeGeneration !== target.runtimeGeneration) || (input.expectedSessionId !== undefined && input.expectedSessionId !== target.sessionId)) throw new LocalizedError("taskWorkspace.stageChanged", {}, { cause: target });
    pending = { commandId: createRequestId(), signature: signature(input), input: { ...input, expectedAttempt: target.attempt, expectedExecutionGeneration: target.executionGeneration, expectedRuntimeGeneration: target.runtimeGeneration, expectedSessionId: target.sessionId } };
    save(key, pending);
  }
  try {
    await requestHTTP<{ accepted: boolean; commandId: string }>("worknode.resume", { ...pending.input, idempotencyKey: pending.commandId });
  } catch (postError) {
    let observed: TaskRecoveryOperationEnvelopeData;
    try { observed = await status(pending); } catch (cause) { throw new ResumePendingError(pending.commandId, { postError, cause }); }
    confirm(key, pending, observed);
    return;
  }
  try { confirm(key, pending, await status(pending)); }
  catch (error) { if (error instanceof Error && !(error instanceof ResumePendingError) && !read(key)) throw error; throw new ResumePendingError(pending.commandId, error); }
}
