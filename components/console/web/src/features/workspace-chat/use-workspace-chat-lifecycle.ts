import { useEffect, useRef, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import { useConsoleStateQueryClient as useQueryClient } from "../../components/console-state-provider";
import { skybotScheduleConversationMarkRead } from "../../api/generated/skybot-schedules/skybot-schedules";
import { chatQueryKey } from "../../lib/execution-environment";
import { isPlatformAssistantMention } from "../../lib/platform-assistant-employee";
import type { ChatFeedback } from "../../lib/i18n/chat-feedback";
import type { RoleWorkIntent } from "../../components/role-work-intent";
import type { AgentWorkMode, ChatConversationMessage, ChatConversationTurn, ChatRoleAgentSender, RoleAgentSession } from "../../lib/types";
import type { FileReference } from "../../components/session-editor-state";
import type { SidecarChatSource } from "../../components/sidecar-chat";
import type { ChatTeamSelection } from "../../components/chat-team-picker";
import type { ChatAgentMention, ChatPromptInputHandle } from "../../components/chat-prompt-input";
import { evaluatePendingUploadTransition, reduceWorkModeState, type PendingUploadTarget } from "./workspace-chat-state-machine";
import type { EmbeddedAssistant } from "./workspace-chat-helpers";

export type UseWorkspaceChatLifecycleOptions = {
  userId?: string;
  workspaceId: string;
  executionEnvironmentScope: string;
  projectId: string;
  conversationId: string;
  newDraftScope: string | null;
  assistant?: EmbeddedAssistant;
  hasThreadChat: boolean;
  isAgentSession: boolean;
  cloudEnvironmentKind: string;
  cloudEnvironmentReady: boolean;
  cloudChatAccessible: boolean;
  environmentBlocked: boolean;
  environmentRechecking: boolean;
  conversationConfirmed: boolean;
  conversationQueryError: boolean;
  conversationNotFound: boolean;
  refetchConversation: () => Promise<unknown>;
  hasRunningOrQueuedTurn: boolean;
  hasActiveCollaboration: boolean;
  hasScheduledUserMessage: boolean;
  messagesLength: number;
  workflowTaskKey: string;
  selectedMention?: ChatAgentMention;
  setSelectedMention?: (mention?: ChatAgentMention) => void;
  roleAgentSessions?: RoleAgentSession[];
  messages?: ChatConversationMessage[];
  stickyRecipient?: ChatRoleAgentSender;
  setMentionWorkIntent: Dispatch<SetStateAction<RoleWorkIntent>>;
  mountedRef: MutableRefObject<boolean>;
  preparationAbortRef: MutableRefObject<AbortController | undefined>;
  justPreparedConversationRef: MutableRefObject<string>;
  preparationVerifiedReady: boolean;
  sidecarScopeRef: MutableRefObject<string>;
  setSidecarSource: Dispatch<SetStateAction<SidecarChatSource | undefined>>;
  attachmentScopeRef: MutableRefObject<string>;
  preparedContextTransitionRef: MutableRefObject<string>;
  conversationScopeRef: MutableRefObject<string>;
  setFileReferences: Dispatch<SetStateAction<FileReference[]>>;
  setTeamSelection: Dispatch<SetStateAction<ChatTeamSelection | undefined>>;
  preparedTeamRef: MutableRefObject<unknown>;
  setLocalPreview: Dispatch<SetStateAction<FileReference | undefined>>;
  setRevealReference: (reference?: FileReference & { nonce: number }) => void;
  workMode: AgentWorkMode;
  recoveredWorkMode: AgentWorkMode;
  workModeScope: string;
  planningModeSupported: boolean;
  workModeScopeRef: MutableRefObject<string>;
  workModeDirtyRef: MutableRefObject<boolean>;
  workModeValueRef: MutableRefObject<AgentWorkMode>;
  setWorkMode: Dispatch<SetStateAction<AgentWorkMode>>;
  promptSetupPending: boolean;
  isPromptEntry: boolean;
  inputRef: MutableRefObject<ChatPromptInputHandle | null>;
  pendingEntryFocusRef: MutableRefObject<boolean>;
  pendingRepositoryReturnFocusRef: MutableRefObject<boolean>;
  projectSettingsTab: unknown;
  conversationSetupActive: boolean;
  repositoryFocusRef: MutableRefObject<HTMLElement | null>;
  setLiveScheduleProposalIds: Dispatch<SetStateAction<ReadonlySet<string>>>;
  questionResponseRetryRef: MutableRefObject<unknown>;
  structuredQuestionRetryRef: MutableRefObject<Map<string, string>>;
  retryRequestRef: MutableRefObject<unknown>;
  resetSendMessage: () => void;
  setExecutionBlocked?: (blocked: boolean) => void;
  setInput: Dispatch<SetStateAction<string>>;
  composerActionRefs: MutableRefObject<{ send: (text: string) => boolean | undefined; getInput: () => string }>;
  pendingUploadSend?: PendingUploadTarget;
  setPendingUploadSend: Dispatch<SetStateAction<PendingUploadTarget | undefined>>;
  pendingUploadCount: number;
  blockedUploadCount: number;
  setReferenceError: Dispatch<SetStateAction<ChatFeedback>>;
};

/**
 * Consolidates workspace-chat lifecycle effects: mount/abort guards, polling timers,
 * scope resets, workMode reconciliation, deferred upload dispatch, and initial assistant seeds.
 */
export function useWorkspaceChatLifecycle(opts: UseWorkspaceChatLifecycleOptions) {
  const queryClient = useQueryClient();
  const previousCloudReadyRef = useRef(opts.cloudEnvironmentReady);
  const markedScheduleConvRef = useRef("");
  const previousCloudSetupRef = useRef(opts.promptSetupPending);
  const launchedRequestRef = useRef("");
  const appliedDraftRequestRef = useRef("");

  useEffect(() => {
    opts.mountedRef.current = true;
    return () => {
      opts.mountedRef.current = false;
      opts.preparationAbortRef.current?.abort();
    };
  }, []);

  useEffect(() => {
    opts.questionResponseRetryRef.current = null;
    opts.structuredQuestionRetryRef.current.clear();
    opts.retryRequestRef.current = null;
    opts.resetSendMessage();
    return () => opts.preparationAbortRef.current?.abort();
  }, [opts.workspaceId, opts.executionEnvironmentScope, opts.projectId, opts.conversationId, opts.newDraftScope]);

  useEffect(() => {
    if (!opts.cloudEnvironmentReady) opts.preparationAbortRef.current?.abort();
  }, [opts.cloudEnvironmentReady]);

  useEffect(() => {
    const key = JSON.stringify([opts.workspaceId, opts.conversationId]);
    if (opts.sidecarScopeRef.current !== key) {
      opts.sidecarScopeRef.current = key;
      opts.setSidecarSource(undefined);
    }
    if (opts.attachmentScopeRef.current !== key) {
      opts.attachmentScopeRef.current = key;
      if (opts.preparedContextTransitionRef.current === opts.conversationScopeRef.current) {
        opts.preparedContextTransitionRef.current = "";
        opts.setFileReferences((items) => items.map((item) => ({ ...item, conversationId: opts.conversationId })));
      } else {
        opts.setFileReferences([]);
        opts.setTeamSelection(undefined);
        opts.preparedTeamRef.current = undefined;
        opts.setLocalPreview(undefined);
        opts.setRevealReference(undefined);
        opts.setReferenceError("");
      }
    }
  }, [opts.workspaceId, opts.conversationId]);

  useEffect(() => {
    const wasReady = previousCloudReadyRef.current;
    previousCloudReadyRef.current = opts.cloudEnvironmentReady;
    if (!wasReady && opts.cloudEnvironmentReady && opts.conversationId && opts.conversationQueryError && !opts.conversationNotFound) {
      void opts.refetchConversation();
    }
  }, [opts.cloudEnvironmentReady, opts.conversationId, opts.conversationNotFound, opts.conversationQueryError, opts.refetchConversation]);

  useEffect(() => {
    if (opts.preparationVerifiedReady && opts.justPreparedConversationRef.current === opts.conversationId) {
      opts.justPreparedConversationRef.current = "";
    }
  }, [opts.preparationVerifiedReady, opts.conversationId]);

  useEffect(() => {
    if (opts.assistant || !opts.isAgentSession || opts.cloudEnvironmentKind !== "cloud" || !opts.workspaceId || !opts.conversationId || !opts.hasScheduledUserMessage) return;
    const key = `${opts.workspaceId}:${opts.conversationId}:${opts.messagesLength}`;
    if (markedScheduleConvRef.current === key) return;
    markedScheduleConvRef.current = key;
    void skybotScheduleConversationMarkRead(encodeURIComponent(opts.workspaceId), encodeURIComponent(opts.conversationId))
      .then((res) => {
        if ((res.data?.updated ?? 0) > 0) {
          void queryClient.invalidateQueries({ queryKey: ["skybot-schedules", opts.workspaceId] });
          void queryClient.invalidateQueries({ queryKey: ["skybot-schedule-triage", opts.workspaceId] });
        }
      })
      .catch(() => {});
  }, [opts.assistant, opts.isAgentSession, opts.cloudEnvironmentKind, opts.workspaceId, opts.conversationId, opts.hasScheduledUserMessage, opts.messagesLength, queryClient]);

  useEffect(() => {
    if (!opts.hasActiveCollaboration || opts.hasRunningOrQueuedTurn || !opts.conversationId || !opts.cloudChatAccessible) return;
    const timer = window.setInterval(() => {
      void queryClient.invalidateQueries({ queryKey: chatQueryKey(opts.workspaceId, opts.conversationId, opts.executionEnvironmentScope) });
    }, 3_000);
    return () => window.clearInterval(timer);
  }, [opts.hasActiveCollaboration, opts.hasRunningOrQueuedTurn, opts.conversationId, opts.cloudChatAccessible, queryClient, opts.workspaceId, opts.executionEnvironmentScope]);

  useEffect(() => {
    opts.setMentionWorkIntent("discussion");
  }, [opts.workspaceId, opts.conversationId, opts.selectedMention?.agentAssetId, opts.selectedMention?.sessionId]);

  useEffect(() => {
    opts.setLiveScheduleProposalIds(new Set());
  }, [opts.conversationId]);

  useEffect(() => {
    const next = reduceWorkModeState(
      { scope: opts.workModeScopeRef.current, dirty: opts.workModeDirtyRef.current, mode: opts.workModeValueRef.current },
      { type: "sync_from_server", scope: opts.workModeScope, recoveredMode: opts.recoveredWorkMode },
    );
    opts.workModeScopeRef.current = next.scope;
    opts.workModeDirtyRef.current = next.dirty;
    if (next.mode !== opts.workModeValueRef.current) {
      opts.setWorkMode(next.mode);
    } else if (opts.workModeScopeRef.current === opts.workModeScope && !opts.workModeDirtyRef.current) {
      opts.setWorkMode(next.mode);
    }
  }, [opts.recoveredWorkMode, opts.workModeScope]);

  useEffect(() => {
    opts.workModeValueRef.current = opts.workMode;
  }, [opts.workMode]);

  useEffect(() => {
    if (!opts.planningModeSupported) opts.setWorkMode("default");
  }, [opts.planningModeSupported]);

  useEffect(() => {
    if (previousCloudSetupRef.current && !opts.promptSetupPending && opts.isPromptEntry) {
      requestAnimationFrame(() => {
        if (document.activeElement === document.body) opts.inputRef.current?.focus();
      });
    }
    previousCloudSetupRef.current = opts.promptSetupPending;
  }, [opts.promptSetupPending, opts.isPromptEntry]);

  useEffect(() => {
    if (!opts.workflowTaskKey) return;
    void queryClient.invalidateQueries({ queryKey: ["tasks", opts.workspaceId] });
  }, [queryClient, opts.workflowTaskKey, opts.workspaceId]);

  useEffect(() => {
    if (!opts.pendingEntryFocusRef.current || !opts.inputRef.current) return;
    opts.pendingEntryFocusRef.current = false;
    opts.inputRef.current.focus();
  });

  useEffect(() => {
    const request = opts.assistant?.initialRequest;
    if (!request || launchedRequestRef.current === request.id) return;
    opts.setInput(request.text);
    const result = opts.composerActionRefs.current.send(request.text);
    if (result === undefined) return;
    launchedRequestRef.current = request.id;
    if (result) opts.assistant?.onInitialRequestConsumed?.(request.id);
  }, [opts.assistant?.initialRequest, opts.setInput]);

  useEffect(() => {
    const request = opts.assistant?.draftRequest;
    if (!request || appliedDraftRequestRef.current === request.id) return;
    appliedDraftRequestRef.current = request.id;
    opts.setInput((current) => (current.trim() ? current : request.text));
    opts.assistant?.onDraftRequestConsumed?.(request.id);
  }, [opts.assistant?.draftRequest, opts.assistant?.onDraftRequestConsumed, opts.setInput]);

  useEffect(() => {
    const decision = evaluatePendingUploadTransition({
      pendingUploadSend: opts.pendingUploadSend,
      currentScope: opts.conversationScopeRef.current,
      pendingUploadCount: opts.pendingUploadCount,
      blockedUploadCount: opts.blockedUploadCount,
      cloudEnvironmentReady: opts.cloudEnvironmentReady,
      conversationId: opts.conversationId,
      conversationConfirmed: opts.conversationConfirmed,
      preparationVerifiedReady: opts.preparationVerifiedReady,
    });
    if (decision === "clear_scope_mismatch") {
      opts.setPendingUploadSend(undefined);
    } else if (decision === "clear_blocked_upload") {
      opts.setPendingUploadSend(undefined);
      opts.setReferenceError({ render: (currentT) => currentT("chat.composerFiles.resolveUploadIssuesBeforeSend") });
    } else if (decision === "dispatch_send") {
      opts.setPendingUploadSend(undefined);
      opts.composerActionRefs.current.send(opts.composerActionRefs.current.getInput());
    }
  }, [
    opts.pendingUploadSend,
    opts.pendingUploadCount,
    opts.blockedUploadCount,
    opts.cloudEnvironmentReady,
    opts.conversationId,
    opts.conversationConfirmed,
    opts.preparationVerifiedReady,
    opts.setReferenceError,
  ]);

  useEffect(() => {
    if (!opts.pendingRepositoryReturnFocusRef.current || opts.projectSettingsTab || opts.conversationSetupActive) return;
    const target = opts.repositoryFocusRef.current;
    if (!target?.isConnected) return;
    opts.pendingRepositoryReturnFocusRef.current = false;
    if (document.activeElement === document.body || document.activeElement === document.documentElement) target.focus();
  }, [opts.projectSettingsTab, opts.conversationSetupActive, opts.repositoryFocusRef.current]);

  useEffect(() => {
    if (!opts.hasThreadChat) opts.setExecutionBlocked?.(Boolean(opts.environmentBlocked || opts.environmentRechecking));
  }, [opts.hasThreadChat, opts.setExecutionBlocked, opts.environmentBlocked, opts.environmentRechecking]);

  useStickyMentionPersistence({
    enabled: !opts.assistant && opts.isAgentSession,
    userId: opts.userId,
    workspaceId: opts.workspaceId,
    conversationId: opts.conversationId,
    selectedMention: opts.selectedMention,
    setSelectedMention: opts.setSelectedMention,
    roleAgentSessions: opts.roleAgentSessions,
    messages: opts.messages,
    stickyRecipient: opts.stickyRecipient,
  });
}

const STICKY_MENTION_CLEARED_SENTINEL = "__cleared__";

function readStickyMentionState(key: string): { mention?: ChatAgentMention; cleared?: boolean } {
  try {
    const raw = window.sessionStorage.getItem(key);
    if (!raw) return {};
    if (raw === STICKY_MENTION_CLEARED_SENTINEL) return { cleared: true };
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== "object") return {};
    const candidate = parsed as ChatAgentMention;
    if (typeof candidate.displayName !== "string" || !candidate.displayName.trim()) return {};
    if (isPlatformAssistantMention(candidate)) return {};
    return { mention: candidate };
  } catch {
    return {};
  }
}

function writeStoredStickyMention(key: string, mention: ChatAgentMention | undefined, markCleared = false) {
  try {
    if (mention && !isPlatformAssistantMention(mention)) {
      window.sessionStorage.setItem(key, JSON.stringify(mention));
    } else if (markCleared && !key.endsWith(":__draft__")) {
      window.sessionStorage.setItem(key, STICKY_MENTION_CLEARED_SENTINEL);
    } else {
      window.sessionStorage.removeItem(key);
    }
  } catch {
    // 隐私模式或无可用存储时保留内存状态，不阻塞对话操作。
  }
}

function removeStoredStickyMention(key: string) {
  try {
    window.sessionStorage.removeItem(key);
  } catch {
    // ignore storage failures
  }
}

export function deriveDirectRoleMention(
  messages?: ChatConversationMessage[],
  sessions?: RoleAgentSession[],
  stickyRecipient?: ChatRoleAgentSender,
): ChatAgentMention | undefined {
  const userMessages = (messages ?? []).filter((message) => message.role === "user");
  const lastUserMessage = userMessages.length > 0 ? userMessages[userMessages.length - 1] : undefined;
  const targetSessionId = lastUserMessage
    ? lastUserMessage.recipient?.sessionId
    : stickyRecipient?.sessionId;
  if (!targetSessionId) {
    return undefined;
  }
  const target = (sessions ?? []).find(
    (session) => session.id === targetSessionId && !session.leftAt && session.status !== "left" && Boolean(session.agent?.releaseVersion),
  );
  if (!target?.agent?.displayName) return undefined;
  const candidate: ChatAgentMention = {
    agentAssetId: target.agent.assetId,
    releaseVersion: target.agent.releaseVersion,
    displayName: target.agent.displayName,
    description: "",
    scope: "",
    sessionId: target.id,
  };
  return isPlatformAssistantMention(candidate) ? undefined : candidate;
}

function tryRestoreDerivedMention(
  storageKey: string,
  messages?: ChatConversationMessage[],
  sessions?: RoleAgentSession[],
  setSelectedMention?: (mention?: ChatAgentMention) => void,
  stickyRecipient?: ChatRoleAgentSender,
): boolean {
  if (storageKey.endsWith(":__draft__")) return false;
  const state = readStickyMentionState(storageKey);
  if (state.mention || state.cleared) return false;
  const derived = deriveDirectRoleMention(messages, sessions, stickyRecipient);
  if (!derived) return false;
  setSelectedMention?.(derived);
  return true;
}

export function useStickyMentionPersistence(input: {
  enabled: boolean;
  userId?: string;
  workspaceId: string;
  conversationId: string;
  selectedMention?: ChatAgentMention;
  setSelectedMention?: (mention?: ChatAgentMention) => void;
  roleAgentSessions?: RoleAgentSession[];
  messages?: ChatConversationMessage[];
  stickyRecipient?: ChatRoleAgentSender;
}) {
  const syncedKeyRef = useRef("");
  const hadMentionRef = useRef(false);
  const scopeId = input.conversationId || "__draft__";
  const storageKey =
    input.enabled && input.userId && input.workspaceId
      ? `skymythos:sticky-mention:${input.userId}:${input.workspaceId}:${scopeId}`
      : "";

  useEffect(() => {
    if (!storageKey) {
      syncedKeyRef.current = "";
      hadMentionRef.current = false;
      return;
    }
    const isDraftKey = storageKey.endsWith(":__draft__");
    if (syncedKeyRef.current !== storageKey) {
      const previousKey = syncedKeyRef.current;
      syncedKeyRef.current = storageKey;
      const promotedFromDraft = previousKey.endsWith(":__draft__") && !isDraftKey;
      const returnedToDraft = previousKey !== "" && !previousKey.endsWith(":__draft__") && isDraftKey;
      if (promotedFromDraft) removeStoredStickyMention(previousKey);
      if (returnedToDraft) removeStoredStickyMention(storageKey);
      if (input.selectedMention && !isPlatformAssistantMention(input.selectedMention)) {
        hadMentionRef.current = true;
        writeStoredStickyMention(storageKey, input.selectedMention);
        return;
      }
      hadMentionRef.current = false;
      if (input.selectedMention || isDraftKey) return;
      const state = readStickyMentionState(storageKey);
      if (state.mention) {
        hadMentionRef.current = true;
        input.setSelectedMention?.(state.mention);
      } else {
        hadMentionRef.current = tryRestoreDerivedMention(storageKey, input.messages, input.roleAgentSessions, input.setSelectedMention, input.stickyRecipient);
      }
      return;
    }
    if (input.selectedMention && !isPlatformAssistantMention(input.selectedMention)) {
      hadMentionRef.current = true;
      writeStoredStickyMention(storageKey, input.selectedMention);
      return;
    }
    if (hadMentionRef.current) {
      hadMentionRef.current = false;
      writeStoredStickyMention(storageKey, undefined, true);
      return;
    }
    hadMentionRef.current = tryRestoreDerivedMention(storageKey, input.messages, input.roleAgentSessions, input.setSelectedMention, input.stickyRecipient);
  }, [storageKey, input.selectedMention, input.setSelectedMention, input.roleAgentSessions, input.messages, input.stickyRecipient]);
}

export function findTurnEditingTarget(
  turns: ChatConversationTurn[] | undefined,
  editingTurnId: string | undefined,
): ChatConversationTurn | undefined {
  return turns?.find((item) => item.id === editingTurnId);
}
