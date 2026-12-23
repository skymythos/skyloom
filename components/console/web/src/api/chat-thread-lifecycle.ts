import { chatProjectThreadArchive } from "./generated/chat/chat";
import type { ThreadArchiveRequest } from "./generated/models";
import { ApiClientError } from "./errors";
import { createRequestId } from "../lib/request-id";
import { currentExecutionEnvironment, type ExecutionEnvironment } from "../lib/execution-environment";
import { runWithCloudSandboxWake } from "../lib/seamless-sandbox-send";

export async function archiveChatProjectThread(input: ThreadArchiveRequest & { idempotencyKey?: string }, environment?: ExecutionEnvironment) {
  const { idempotencyKey, ...body } = input;
  const key = idempotencyKey ?? createRequestId();
  const target = environment ?? currentExecutionEnvironment();
  const result = await runWithCloudSandboxWake(
    () => chatProjectThreadArchive(body, { headers: { "Idempotency-Key": key, "X-Fusion-Machine-ID": target.kind === "machine" ? target.machineId : "" } }),
    { environment: target, workspaceId: input.workspaceId },
  );
  const thread = result.data;
  if (!thread || thread.workspaceId !== input.workspaceId || thread.projectId !== input.projectId || thread.id !== input.conversationId) {
    throw new ApiClientError(502, "chat.thread_scope_mismatch", "Thread response does not match the requested scope.", null);
  }
  return thread;
}
