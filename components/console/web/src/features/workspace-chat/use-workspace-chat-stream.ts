import { useEffect, type Dispatch, type SetStateAction } from "react";
import { useConsoleStateQueryClient as useQueryClient } from "../../components/console-state-provider";
import { createChatEventBatcher } from "../../lib/chat-event-batcher";
import {
  appendChatEvents,
  chatEventCursor,
  chatEventNeedsSnapshot,
} from "../../lib/chat-event-projection";
import { chatQueryKey } from "../../lib/execution-environment";
import { subscribeToChat } from "../../lib/http-api";
import type { ChatConversationDetail, ChatConversationEvent } from "../../lib/types";

export type ChatStreamConnectionState = {
  scope: string;
  connected: boolean;
};

export type UseWorkspaceChatStreamOptions = {
  workspaceId: string;
  conversationId: string;
  executionEnvironmentScope: string;
  chatStreamScope: string;
  cloudEnvironmentReady: boolean;
  cloudState: string;
  cloudChatAccessible: boolean;
  hasRunningOrQueuedTurn: boolean;
  hasDormantRunningTurn: boolean;
  conversationLoadedId?: string;
  setChatStream: Dispatch<SetStateAction<ChatStreamConnectionState | undefined>>;
  setLiveScheduleProposalIds: Dispatch<SetStateAction<ReadonlySet<string>>>;
};

export function useWorkspaceChatStream({
  workspaceId,
  conversationId,
  executionEnvironmentScope,
  chatStreamScope,
  cloudEnvironmentReady,
  cloudState,
  cloudChatAccessible,
  hasRunningOrQueuedTurn,
  hasDormantRunningTurn,
  conversationLoadedId,
  setChatStream,
  setLiveScheduleProposalIds,
}: UseWorkspaceChatStreamOptions) {
  const queryClient = useQueryClient();
  const coldIdleStreamPaused =
    !cloudEnvironmentReady &&
    cloudState === "stopped" &&
    (!hasRunningOrQueuedTurn || hasDormantRunningTurn);
  const chatStreamEligible = Boolean(
    cloudChatAccessible &&
    !coldIdleStreamPaused &&
    conversationId &&
    conversationLoadedId,
  );

  useEffect(() => {
    if (!chatStreamEligible) return undefined;
    const queryKey = chatQueryKey(workspaceId, conversationId, executionEnvironmentScope);
    let disposed = false;
    let snapshotTimer: ReturnType<typeof setTimeout> | undefined;
    const refreshSnapshot = (delay = 100) => {
      if (snapshotTimer !== undefined) return;
      snapshotTimer = setTimeout(() => {
        snapshotTimer = undefined;
        if (disposed) return;
        if (queryClient.isFetching({ queryKey, exact: true })) {
          refreshSnapshot();
          return;
        }
        void queryClient.invalidateQueries({ queryKey, exact: true });
      }, delay);
    };
    const batcher = createChatEventBatcher<ChatConversationEvent>({
      isImmediate: (event) => {
        const current = queryClient.getQueryData<ChatConversationDetail>(queryKey);
        if (!current || chatEventNeedsSnapshot(current, event)) return true;
        return event.type !== "agent.acp" && event.type !== "message.updated" && event.type !== "tool.activity";
      },
      onFlush: (events) => {
        if (disposed) return;
        const current = queryClient.getQueryData<ChatConversationDetail>(queryKey);
        if (!current) return;
        let cursor = chatEventCursor(current);
        const fresh: ChatConversationEvent[] = [];
        for (const event of events) {
          if (event.cursor <= cursor) continue;
          cursor = event.cursor;
          fresh.push(event);
        }
        if (!fresh.length) return;
        queryClient.setQueryData(queryKey, appendChatEvents(current, fresh));
        if (fresh.some((event) => event.type === "question.requested" || event.type === "question.updated")) {
          void queryClient.invalidateQueries({ queryKey: ["chat-questions", workspaceId, conversationId], exact: true });
        }
        const liveProposalIds = fresh
          .filter((event) => event.type === "proposal.created")
          .map((event) => (event.data as { proposalId?: string } | null)?.proposalId)
          .filter((id): id is string => typeof id === "string" && id.length > 0);
        if (liveProposalIds.length > 0) {
          setLiveScheduleProposalIds((prev) => {
            const next = new Set(prev);
            for (const id of liveProposalIds) next.add(id);
            return next;
          });
        }
        if (fresh.some((event) => event.type === "skybot.schedule.updated")) {
          void queryClient.invalidateQueries({ queryKey: ["skybot-schedules", workspaceId] });
          void queryClient.invalidateQueries({ queryKey: ["skybot-schedule-triage", workspaceId] });
        }
        if (fresh.some((event) => (
          event.type === "message.updated"
            && (event.data as { message?: { action?: string } } | null)?.message?.action === "project_thread_summary"
          || event.type.startsWith("project.thread.")
        ))) {
          void queryClient.invalidateQueries({ queryKey: ["chat-project-workbench", workspaceId] });
          void queryClient.invalidateQueries({ queryKey: ["chat-project-threads", workspaceId] });
        }
        if (fresh.some((event) => chatEventNeedsSnapshot(current, event))) refreshSnapshot();
      },
    });
    const unsubscribe = subscribeToChat(
      workspaceId,
      conversationId,
      chatEventCursor(queryClient.getQueryData<ChatConversationDetail>(queryKey)),
      (event) => {
        if (disposed) return;
        batcher.push(event);
      },
      () => { if (!disposed) refreshSnapshot(5_000); },
      (connected) => {
        if (!disposed) setChatStream({ scope: chatStreamScope, connected });
      },
    );
    return () => {
      disposed = true;
      batcher.dispose();
      unsubscribe();
      setChatStream((current) =>
        current?.scope === chatStreamScope && current.connected
          ? { scope: chatStreamScope, connected: false }
          : current,
      );
      if (snapshotTimer !== undefined) clearTimeout(snapshotTimer);
    };
  }, [
    chatStreamEligible,
    chatStreamScope,
    conversationId,
    executionEnvironmentScope,
    queryClient,
    setChatStream,
    setLiveScheduleProposalIds,
    workspaceId,
  ]);
}
