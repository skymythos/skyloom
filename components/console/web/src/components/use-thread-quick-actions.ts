import { useState } from "react";
import {
  cancelChatProjectDispatch,
  decideChatProjectDispatch,
  type ChatProjectThread,
  type ThreadDispatchOperation,
} from "../api/chat-projects";
import { archiveChatProjectThread } from "../api/chat-thread-lifecycle";
import { executionEnvironmentKey, type ExecutionEnvironment } from "../lib/execution-environment";
import { cancelChatTurn, getChatConversation, sendChatMessage } from "../lib/http-api";
import { formatTranslatedError } from "../lib/i18n-errors";
import { useConsoleStateQueryClient as useQueryClient } from "./console-state-provider";
import { toast } from "./ui/sonner";
import { useI18n } from "./use-i18n";
import { useProjectCommandIdentity } from "./use-project-command-identity";

const NON_CANCELLABLE_DISPATCH_PHASES = new Set(["settled", "cancelled", "rejected", "cancel_requested", "planned"]);

export function useThreadQuickActions({
  workspaceId,
  projectId,
  parentConversationId,
  environment,
  onActionSettled,
  onFallbackOpen,
}: {
  workspaceId: string;
  projectId: string;
  parentConversationId: string;
  environment: ExecutionEnvironment;
  onActionSettled: () => void;
  onFallbackOpen?: (thread: ChatProjectThread) => void;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const command = useProjectCommandIdentity();
  const [busyId, setBusyId] = useState<string>();
  const envKey = executionEnvironmentKey(environment);

  const invalidateScope = () => {
    void client.invalidateQueries({ queryKey: ["chat-project-dispatches", workspaceId, envKey, projectId, parentConversationId] });
    void client.invalidateQueries({ queryKey: ["chat-project-threads", workspaceId] });
    void client.invalidateQueries({ queryKey: ["chat-project-workbench", workspaceId] });
  };

  const runAction = async (threadId: string, fn: () => Promise<void>) => {
    if (busyId) return;
    setBusyId(threadId);
    try {
      await fn();
      invalidateScope();
      onActionSettled();
    } catch (error) {
      toast.error(formatTranslatedError(t, error));
    } finally {
      setBusyId(undefined);
    }
  };

  const decideDispatch = (threadId: string, operation: ThreadDispatchOperation, decision: "approve" | "reject") =>
    runAction(threadId, async () => {
      const payload = {
        workspaceId: operation.workspaceId,
        projectId: operation.projectId,
        parentConversationId: operation.parentConversationId,
        workItemId: operation.workItemId,
        operationRevision: operation.operationRevision,
        expectedRevision: operation.revision,
        requestSha256: operation.requestSha256,
      };
      await decideChatProjectDispatch(
        { ...payload, decision, idempotencyKey: command.key(`triage-dispatch-${decision}`, payload) },
        environment,
      );
    });

  const stopThread = (thread: ChatProjectThread, activeDispatch?: ThreadDispatchOperation) =>
    runAction(thread.id, async () => {
      if (activeDispatch && !NON_CANCELLABLE_DISPATCH_PHASES.has(activeDispatch.phase)) {
        const payload = {
          workspaceId: activeDispatch.workspaceId,
          projectId: activeDispatch.projectId,
          parentConversationId: activeDispatch.parentConversationId,
          workItemId: activeDispatch.workItemId,
          operationRevision: activeDispatch.operationRevision,
          expectedRevision: activeDispatch.revision,
          requestSha256: activeDispatch.requestSha256,
        };
        await cancelChatProjectDispatch(
          { ...payload, idempotencyKey: command.key(`triage-dispatch-cancel-${thread.id}`, payload) },
          environment,
        );
        return;
      }
      const detail = await getChatConversation(thread.workspaceId, thread.id, environment);
      const runningTurn = [...(detail.turns ?? [])]
        .reverse()
        .find((turn) => turn.status === "running" || turn.status === "queued");
      if (runningTurn) {
        await cancelChatTurn(thread.workspaceId, thread.id, runningTurn.id, runningTurn.revision, environment);
      } else {
        onFallbackOpen?.(thread);
      }
    });

  const retryThread = (thread: ChatProjectThread) =>
    runAction(thread.id, async () => {
      const detail = await getChatConversation(thread.workspaceId, thread.id, environment);
      const failedTurn = [...(detail.turns ?? [])].reverse().find((turn) => turn.status === "failed");
      if (!failedTurn) {
        onFallbackOpen?.(thread);
        return;
      }
      const sourceText =
        detail.messages.find((msg) => msg.id === failedTurn.messageId)?.text ||
        failedTurn.text ||
        thread.objective;
      const retryModel = failedTurn.model
        ? { gatewayId: failedTurn.model.gatewayId, model: failedTurn.model.logicalModel }
        : thread.modelRef;
      const key = command.key(`triage-retry-${thread.id}`, { turnId: failedTurn.id, rev: failedTurn.revision });
      await sendChatMessage(
        thread.workspaceId,
        sourceText,
        thread.id,
        key,
        undefined,
        undefined,
        "agent_session",
        undefined,
        undefined,
        retryModel,
        failedTurn.id,
        thread.runtimeId,
        failedTurn.workMode,
        undefined,
        thread.projectId,
        environment,
      );
    });

  const toggleArchive = (thread: ChatProjectThread) =>
    runAction(thread.id, async () => {
      const payload = {
        workspaceId: thread.workspaceId,
        projectId: thread.projectId,
        conversationId: thread.id,
        archived: !thread.archived,
        expectedRevision: thread.revision,
      };
      const updated = await archiveChatProjectThread(
        { ...payload, idempotencyKey: command.key(`triage-archive-${thread.id}`, payload) },
        environment,
      );
      client.setQueryData(["chat-project-thread", thread.workspaceId, envKey, thread.projectId, thread.id], updated);
    });

  return {
    busyId,
    decideDispatch,
    stopThread,
    retryThread,
    toggleArchive,
  };
}
