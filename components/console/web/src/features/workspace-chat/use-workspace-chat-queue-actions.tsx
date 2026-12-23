import { useEffect, useRef, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import {
  useConsoleStateMutation as useMutation,
  useConsoleStateQueryClient as useQueryClient,
} from "../../components/console-state-provider";
import { activeCollaborationRun, listCollaborationRuns } from "../../api/collaboration-runs";
import { visibleAssistantMessage, replaceAssistantMessageBody } from "../../lib/assistant-message-context";
import type { ChatFeedback } from "../../lib/i18n/chat-feedback";
import type { ChatPromptInputHandle } from "../../components/chat-prompt-input";
import { HTTPClientError } from "../../lib/http-error";
import { chatQueryKey, type ExecutionEnvironment } from "../../lib/execution-environment";
import { cancelChatTurn, controlChatQueue, getChatConversation, stopProjectMainInput, updateQueuedChatMessage } from "../../lib/http-api";
import type { QueueControl } from "../../lib/composer-types";
import type { ChatConversationDetail, ChatConversationMessage, ChatConversationTurn, ChatConversationType } from "../../lib/types";
import type { SidecarChatSource } from "../../components/sidecar-chat";
import { QueuedTurnControls, queuedTurnText } from "./queued-turn-controls";
import { newChatIdempotencyKey, resumePausedQueueWithRetry } from "./workspace-chat-helpers";

export type UseWorkspaceChatQueueActionsOptions = {
  workspaceId: string;
  conversationId: string;
  executionEnvironmentScope: string;
  mutationEnvironment?: ExecutionEnvironment;
  projectMainSelected: boolean;
  cloudEnvironmentReady: boolean;
  isAgentSession: boolean;
  threadReadOnly: boolean;
  conversationType: ChatConversationType;
  runtimeId?: string;
  queueState: { revision: number; paused?: boolean; editingTurnId?: string };
  turns?: ChatConversationTurn[];
  attentionTurns: ChatConversationTurn[];
  attentionMessages: ChatConversationMessage[];
  allMessages: ChatConversationMessage[];
  editingTurnId: string;
  setEditingTurnId: Dispatch<SetStateAction<string>>;
  editingTurnText: string;
  setEditingTurnText: Dispatch<SetStateAction<string>>;
  pendingQueued: boolean;
  pendingPrompt: string;
  activeSidecar?: SidecarChatSource;
  sidecarTransferPending: boolean;
  setSidecarTransferPending: Dispatch<SetStateAction<boolean>>;
  setSidecarSource: Dispatch<SetStateAction<SidecarChatSource | undefined>>;
  sidecarTransferRef: MutableRefObject<boolean>;
  forkTriggerRef: MutableRefObject<HTMLButtonElement | null>;
  activeCancelPromiseRef: MutableRefObject<Promise<unknown> | null>;
  conversationScopeRef: MutableRefObject<string>;
  mountedRef: MutableRefObject<boolean>;
  inputRef: MutableRefObject<ChatPromptInputHandle | null>;
  assertThreadWritable: () => void;
  verifyThreadConversation: (detail: ChatConversationDetail) => ChatConversationDetail;
  setReferenceError: Dispatch<SetStateAction<ChatFeedback>>;
};

/**
 * Encapsulates queued turn editing, main history pause/recovery, turn cancellation,
 * turn insertion, and sidecar transfer mutations for WorkspaceChatPage.
 */
export function useWorkspaceChatQueueActions(opts: UseWorkspaceChatQueueActionsOptions) {
  const {
    workspaceId,
    conversationId,
    executionEnvironmentScope,
    mutationEnvironment,
    projectMainSelected,
    cloudEnvironmentReady,
    isAgentSession,
    threadReadOnly,
    conversationType,
    runtimeId,
    queueState,
    turns,
    attentionTurns,
    attentionMessages,
    allMessages,
    editingTurnId,
    setEditingTurnId,
    editingTurnText,
    setEditingTurnText,
    pendingQueued,
    pendingPrompt,
    activeSidecar,
    sidecarTransferPending,
    setSidecarTransferPending,
    setSidecarSource,
    sidecarTransferRef,
    forkTriggerRef,
    activeCancelPromiseRef,
    conversationScopeRef,
    mountedRef,
    inputRef,
    assertThreadWritable,
    verifyThreadConversation,
    setReferenceError,
  } = opts;

  const queryClient = useQueryClient();
  const queueEditSource = useRef("");

  useEffect(() => {
    const source = `${conversationScopeRef.current}/${queueState.editingTurnId ?? ""}`;
    if (queueEditSource.current === source) return;
    queueEditSource.current = source;
    const turn = turns?.find((item) => item.id === queueState.editingTurnId);
    setEditingTurnId(turn?.id ?? "");
    setEditingTurnText(turn ? visibleAssistantMessage(queuedTurnText(turn, allMessages)) : "");
  }, [workspaceId, conversationId, executionEnvironmentScope, queueState.editingTurnId, turns, allMessages, isAgentSession]);

  const queueCommand = useMutation({
    mutationFn: ({
      command,
      targetWorkspaceId,
      targetConversationId,
      environment,
    }: {
      command: QueueControl;
      targetWorkspaceId: string;
      targetConversationId: string;
      environment?: ExecutionEnvironment;
      scope: string;
      requestScope: string;
    }) => {
      if (command.action !== "pause" && command.action !== "end_edit") assertThreadWritable();
      return controlChatQueue({ workspaceId: targetWorkspaceId, conversationId: targetConversationId, ...command }, environment);
    },
    onSuccess: (detail, variables) => {
      verifyThreadConversation(detail);
      queryClient.setQueryData(chatQueryKey(variables.targetWorkspaceId, variables.targetConversationId, variables.scope), detail);
      if (variables.requestScope !== conversationScopeRef.current) return;
      if (variables.command.action === "end_edit") {
        setEditingTurnId("");
        setEditingTurnText("");
        inputRef.current?.focus();
      }
    },
    onError: (_error, variables) => {
      if (variables.requestScope === conversationScopeRef.current) {
        setReferenceError({ render: (currentT) => currentT("chat.composer.queueControlFailed") });
      }
    },
    onSettled: (_data, _error, variables) =>
      void queryClient.invalidateQueries({ queryKey: chatQueryKey(variables.targetWorkspaceId, variables.targetConversationId, variables.scope) }),
  });

  const changeQueue = (command: QueueControl, requestScope = conversationScopeRef.current) =>
    queueCommand.mutateAsync({
      command,
      targetWorkspaceId: workspaceId,
      targetConversationId: conversationId,
      environment: mutationEnvironment,
      scope: executionEnvironmentScope,
      requestScope,
    });

  const mainHistoryPaused = projectMainSelected && (queueState.paused || Boolean(queueState.editingTurnId));

  const recoverMainHistory = useMutation({
    mutationFn: async (requestScope: string) => {
      let detail = queryClient.getQueryData<ChatConversationDetail>(chatQueryKey(workspaceId, conversationId, executionEnvironmentScope));
      if (!mountedRef.current || !detail?.queue || requestScope !== conversationScopeRef.current) return;
      if (detail.queue.editingTurnId) {
        detail = await changeQueue({ action: "end_edit", turnId: detail.queue.editingTurnId, expectedQueueRevision: detail.queue.revision }, requestScope);
      }
      if (!mountedRef.current || requestScope !== conversationScopeRef.current) return;
      return changeQueue({ action: "resume", expectedQueueRevision: detail.queue!.revision }, requestScope);
    },
    onMutate: (requestScope) => {
      if (requestScope === conversationScopeRef.current) setReferenceError("");
    },
    onError: (_error, requestScope) => {
      if (requestScope === conversationScopeRef.current) {
        setReferenceError({ render: (currentT) => currentT("chat.mainInput.historyRecoveryFailed") });
      }
    },
  });

  const beginQueueEdit = async (turn: ChatConversationTurn) => {
    const scope = conversationScopeRef.current;
    await changeQueue({ action: "begin_edit", turnId: turn.id, expectedRevision: turn.revision, expectedQueueRevision: queueState.revision });
    if (scope !== conversationScopeRef.current) {
      await changeQueue({ action: "end_edit", turnId: turn.id, expectedQueueRevision: queueState.revision + 1 }, scope);
      return;
    }
    setEditingTurnId(turn.id);
    setEditingTurnText(visibleAssistantMessage(queuedTurnText(turn, allMessages)));
  };

  const cancelTurn = useMutation({
    mutationFn: (request: {
      turn: ChatConversationTurn;
      workspaceId: string;
      conversationId: string;
      queueRevision: number;
      wasQueuePaused?: boolean;
      environment?: ExecutionEnvironment;
      scope: string;
      requestScope: string;
    }) => {
      const pending = (async () => {
        if (projectMainSelected) {
          return stopProjectMainInput(request.workspaceId, request.conversationId, request.turn.id, request.turn.revision, request.environment);
        }
        if (!cloudEnvironmentReady && request.turn.status === "queued") {
          return cancelChatTurn(request.workspaceId, request.conversationId, request.turn.id, request.turn.revision, request.environment);
        }
        let detail = verifyThreadConversation(
          await controlChatQueue(
            { workspaceId: request.workspaceId, conversationId: request.conversationId, action: "pause", expectedQueueRevision: request.queueRevision },
            request.environment,
          ),
        );
        queryClient.setQueryData(chatQueryKey(request.workspaceId, request.conversationId, request.scope), detail);
        try {
          let canceled: unknown;
          for (let attempt = 0; attempt < 3; attempt++) {
            const current = detail.turns?.find((turn) => turn.id === request.turn.id);
            if (!current || !["running", "queued"].includes(current.status)) break;
            const collaboration = activeCollaborationRun(await listCollaborationRuns(request.workspaceId, request.conversationId));
            try {
              canceled = await cancelChatTurn(
                request.workspaceId,
                request.conversationId,
                current.id,
                current.revision,
                request.environment,
                collaboration ? { rootId: collaboration.id, revision: collaboration.revision } : undefined,
              );
              const canceledTurn = (canceled as { turn?: ChatConversationTurn } | undefined)?.turn;
              if (canceledTurn) {
                queryClient.setQueryData<ChatConversationDetail>(
                  chatQueryKey(request.workspaceId, request.conversationId, request.scope),
                  (currentDetail) =>
                    currentDetail
                      ? { ...currentDetail, turns: currentDetail.turns?.map((item) => (item.id === canceledTurn.id ? canceledTurn : item)) }
                      : currentDetail,
                );
                detail = { ...detail, turns: detail.turns?.map((item) => (item.id === canceledTurn.id ? canceledTurn : item)) };
              }
              break;
            } catch (error) {
              if (!(error instanceof HTTPClientError) || error.status !== 409 || attempt === 2) throw error;
              detail = verifyThreadConversation(await getChatConversation(request.workspaceId, request.conversationId, request.environment));
            }
          }
          const hasOtherQueuedTurns = (detail.turns ?? []).some((turn) => turn.id !== request.turn.id && turn.status === "queued");
          if (!request.wasQueuePaused && detail.queue?.paused && !hasOtherQueuedTurns) {
            const resumed = await resumePausedQueueWithRetry(request.workspaceId, request.conversationId, detail.queue.revision, request.environment, request.turn.id);
            if (resumed) queryClient.setQueryData(chatQueryKey(request.workspaceId, request.conversationId, request.scope), verifyThreadConversation(resumed));
          }
          return canceled;
        } catch (error) {
          if (!request.wasQueuePaused && detail.queue?.paused) {
            const resumed = await resumePausedQueueWithRetry(request.workspaceId, request.conversationId, detail.queue.revision, request.environment, request.turn.id);
            if (resumed) queryClient.setQueryData(chatQueryKey(request.workspaceId, request.conversationId, request.scope), verifyThreadConversation(resumed));
          }
          throw error;
        }
      })();
      activeCancelPromiseRef.current = pending;
      return pending.finally(() => {
        if (activeCancelPromiseRef.current === pending) activeCancelPromiseRef.current = null;
      });
    },
    onMutate: (request) => {
      if (request.requestScope === conversationScopeRef.current) setReferenceError("");
    },
    onError: (_error, request) => {
      if (request.requestScope === conversationScopeRef.current) {
        setReferenceError({ render: (currentT) => currentT("chat.workspaceChatPage.stopRequestFailedPleaseTryAgain") });
      }
    },
    onSettled: (_data, _error, request) =>
      queryClient.invalidateQueries({ queryKey: chatQueryKey(request.workspaceId, request.conversationId, request.scope) }),
  });

  const updateQueuedTurn = useMutation({
    mutationFn: async (request: {
      turn: ChatConversationTurn;
      text: string;
      workspaceId: string;
      conversationId: string;
      queueRevision: number;
      environment?: ExecutionEnvironment;
      scope: string;
      requestScope: string;
    }) => {
      assertThreadWritable();
      const edited = await updateQueuedChatMessage(request.workspaceId, request.conversationId, request.turn.id, request.text, request.turn.revision, request.environment);
      await queueCommand.mutateAsync({
        command: { action: "end_edit", turnId: edited.id, expectedQueueRevision: request.queueRevision },
        targetWorkspaceId: request.workspaceId,
        targetConversationId: request.conversationId,
        environment: request.environment,
        scope: request.scope,
        requestScope: request.requestScope,
      });
    },
    onError: (_error, request) => {
      if (request.requestScope === conversationScopeRef.current) {
        setReferenceError({ render: (currentT) => currentT("chat.workspaceChatPage.theQueuedMessageModificationFailedExecutionMay") });
      }
    },
    onSettled: (_data, _error, request) =>
      void queryClient.invalidateQueries({ queryKey: chatQueryKey(request.workspaceId, request.conversationId, request.scope) }),
  });

  const insertQueuedTurn = async (turn: ChatConversationTurn) => {
    let current = await changeQueue({ action: "pause", expectedQueueRevision: queueState.revision });
    const running = current.turns?.find((item) => item.status === "running");
    if (running) {
      const runs = await listCollaborationRuns(workspaceId, turn.conversationId);
      const collaboration = activeCollaborationRun(runs);
      await cancelChatTurn(
        workspaceId,
        turn.conversationId,
        running.id,
        running.revision,
        mutationEnvironment,
        collaboration ? { rootId: collaboration.id, revision: collaboration.revision } : undefined,
      );
    }
    current = await changeQueue({ action: "insert", turnId: turn.id, expectedRevision: turn.revision, expectedQueueRevision: current.queue!.revision });
    await changeQueue({ action: "resume", expectedQueueRevision: current.queue!.revision });
  };

  const transferQueuedToSidecar = async (turn: ChatConversationTurn, trigger: HTMLButtonElement) => {
    if (sidecarTransferRef.current || activeSidecar?.messageId === turn.messageId) return;
    sidecarTransferRef.current = true;
    setSidecarTransferPending(true);
    const scope = conversationScopeRef.current;
    const key = chatQueryKey(workspaceId, conversationId, executionEnvironmentScope);
    const text = visibleAssistantMessage(queuedTurnText(turn, allMessages));
    const source = { workspaceId, conversationId, messageId: turn.messageId, text, initialText: text, autoSend: true, conversationType, runtimeId, nonce: newChatIdempotencyKey() };
    try {
      const result = await cancelChatTurn(workspaceId, conversationId, turn.id, turn.revision, ...(mutationEnvironment ? [mutationEnvironment] : []));
      queryClient.setQueryData<ChatConversationDetail>(key, (current) =>
        current ? { ...current, turns: current.turns?.map((item) => (item.id === turn.id ? result.turn : item)) } : current,
      );
      void queryClient.invalidateQueries({ queryKey: key });
      if (scope !== conversationScopeRef.current) return;
      assertThreadWritable();
      forkTriggerRef.current = trigger;
      setReferenceError("");
      setSidecarSource(source);
    } catch {
      if (scope === conversationScopeRef.current) {
        setReferenceError({ render: (currentT) => currentT("chat.composer.queueControlFailed") });
        requestAnimationFrame(() => (trigger.isConnected ? trigger : inputRef.current)?.focus());
      }
    } finally {
      sidecarTransferRef.current = false;
      setSidecarTransferPending(false);
    }
  };

  const queueControls = (
    <QueuedTurnControls
      turns={attentionTurns}
      messages={attentionMessages}
      visibleText={visibleAssistantMessage}
      pendingText={pendingQueued ? pendingPrompt : ""}
      editingId={editingTurnId}
      text={editingTurnText}
      onEdit={(turn) => void beginQueueEdit(turn).catch(() => {})}
      onInsert={(turn) => {
        const scope = conversationScopeRef.current;
        void insertQueuedTurn(turn).catch(() => {
          if (scope === conversationScopeRef.current) {
            setReferenceError({ render: (currentT) => currentT("chat.composer.queueControlFailed") });
          }
        });
      }}
      disabled={threadReadOnly || queueCommand.isPending || cancelTurn.isPending || sidecarTransferPending}
      onTextChange={setEditingTurnText}
      onCancelEdit={() => void changeQueue({ action: "end_edit", turnId: editingTurnId, expectedQueueRevision: queueState.revision }).catch(() => {})}
      saving={updateQueuedTurn.isPending || queueCommand.isPending}
      onSave={(turn) =>
        updateQueuedTurn.mutate({
          turn,
          text: replaceAssistantMessageBody(queuedTurnText(turn, allMessages), editingTurnText.trim()),
          workspaceId,
          conversationId,
          queueRevision: queueState.revision,
          environment: mutationEnvironment,
          scope: executionEnvironmentScope,
          requestScope: conversationScopeRef.current,
        })
      }
      onSidecar={(turn, trigger) => void transferQueuedToSidecar(turn, trigger)}
      onCancel={(turn) => {
        const scope = conversationScopeRef.current;
        void cancelChatTurn(workspaceId, conversationId, turn.id, turn.revision, ...(mutationEnvironment ? [mutationEnvironment] : []))
          .then(() => queryClient.invalidateQueries({ queryKey: chatQueryKey(workspaceId, conversationId, executionEnvironmentScope) }))
          .catch(() => {
            if (scope === conversationScopeRef.current) {
              setReferenceError({ render: (currentT) => currentT("chat.workspaceChatPage.failedToCancelQueuedMessagesPleaseRefresh") });
            }
          });
      }}
    />
  );

  return {
    queueCommand,
    changeQueue,
    mainHistoryPaused,
    recoverMainHistory,
    activeCancelPromiseRef,
    cancelTurn,
    queueControls,
  };
}
