import type { AgentWorkMode } from "../../lib/types";
import type { ChatFeedback } from "../../lib/i18n/chat-feedback";

export type ColdConversationGateInput = {
  assistant: boolean;
  threadChat: boolean;
  requestedConversationType: string;
  executionEnvironmentKind: string;
  conversationId: string;
  hasEffectiveDetail: boolean;
  viewingPast: boolean;
  identityPending: boolean;
  localSyncHydrating: boolean;
  queryPending: boolean;
  queryError: boolean;
  coldRecoverableError: boolean;
  resourceAccessError: boolean;
  conversationNotFound: boolean;
  invalidThreadConversation: boolean;
};

export type ColdConversationGateState = {
  localSyncExpected: boolean;
  coldHydrationPending: boolean;
  isPending: boolean;
  isError: boolean;
};

/**
 * Pure state derivation gating whether a conversation is still hydrating
 * from local offline sync vs transitioning to a visible error/cold banner.
 */
export function deriveColdConversationGate(input: ColdConversationGateInput): ColdConversationGateState {
  const localSyncExpected = Boolean(
    !input.assistant &&
      input.requestedConversationType === "agent_session" &&
      input.executionEnvironmentKind === "cloud" &&
      input.conversationId,
  );
  const coldHydrationPending = Boolean(
    input.coldRecoverableError &&
      !input.hasEffectiveDetail &&
      !input.viewingPast &&
      localSyncExpected &&
      (input.identityPending || input.localSyncHydrating),
  );
  const isPending = input.queryPending || coldHydrationPending;
  const isError =
    input.conversationNotFound ||
    input.invalidThreadConversation ||
    (!coldHydrationPending &&
      input.queryError &&
      (!input.hasEffectiveDetail || Boolean(input.threadChat && !input.coldRecoverableError)));
  return { localSyncExpected, coldHydrationPending, isPending, isError };
}

export type PendingUploadTarget = {
  scope: string;
  fallbackScope?: string;
};

export type PendingUploadTransitionInput = {
  pendingUploadSend?: PendingUploadTarget;
  currentScope: string;
  pendingUploadCount: number;
  blockedUploadCount: number;
  cloudEnvironmentReady: boolean;
  conversationId: string;
  conversationConfirmed: boolean;
  preparationVerifiedReady: boolean;
};

export type PendingUploadTransitionDecision =
  | "noop"
  | "clear_scope_mismatch"
  | "clear_blocked_upload"
  | "wait_uploads"
  | "wait_environment"
  | "dispatch_send";

/**
 * Pure state machine transition for deferred file-upload sends (e.g., while cloud
 * sandbox is waking from stopped state).
 */
export function evaluatePendingUploadTransition(
  input: PendingUploadTransitionInput,
): PendingUploadTransitionDecision {
  const pending = input.pendingUploadSend;
  if (!pending) return "noop";
  if (pending.scope !== input.currentScope) {
    if (pending.fallbackScope === input.currentScope) return "noop";
    return "clear_scope_mismatch";
  }
  if (input.pendingUploadCount > 0) return "wait_uploads";
  if (input.blockedUploadCount > 0) return "clear_blocked_upload";
  if (!input.cloudEnvironmentReady || (input.conversationId && (!input.conversationConfirmed || !input.preparationVerifiedReady))) {
    return "wait_environment";
  }
  return "dispatch_send";
}

export type WorkModeMachineState = {
  scope: string;
  dirty: boolean;
  mode: AgentWorkMode;
};

export type WorkModeEvent =
  | { type: "sync_from_server"; scope: string; recoveredMode: AgentWorkMode }
  | { type: "user_select"; mode: AgentWorkMode }
  | { type: "capability_disabled" };

/**
 * Pure reducer governing conversation-scoped workMode recovery without clobbering
 * explicit user selections within the same conversation/runtime scope.
 */
export function reduceWorkModeState(
  state: WorkModeMachineState,
  event: WorkModeEvent,
): WorkModeMachineState {
  switch (event.type) {
    case "sync_from_server":
      if (state.scope !== event.scope) {
        return { scope: event.scope, dirty: false, mode: event.recoveredMode };
      }
      if (!state.dirty) {
        return state.mode === event.recoveredMode ? state : { ...state, mode: event.recoveredMode };
      }
      return state;
    case "user_select":
      return { ...state, dirty: true, mode: event.mode };
    case "capability_disabled":
      return state.mode === "default" ? state : { ...state, mode: "default" };
  }
}

export type QueueEditState = {
  scopeKey: string;
  editingTurnId: string;
  editingTurnText: string;
};

export type QueueEditEvent =
  | { type: "sync_server"; scopeKey: string; editingTurnId: string; text: string }
  | { type: "text_change"; text: string }
  | { type: "clear" };

export function reduceQueueEditState(
  state: QueueEditState,
  event: QueueEditEvent,
): QueueEditState {
  switch (event.type) {
    case "sync_server":
      if (state.scopeKey === event.scopeKey) return state;
      return {
        scopeKey: event.scopeKey,
        editingTurnId: event.editingTurnId,
        editingTurnText: event.text,
      };
    case "text_change":
      return { ...state, editingTurnText: event.text };
    case "clear":
      return { ...state, editingTurnId: "", editingTurnText: "" };
  }
}

export function classifyMainInputErrorCode(code: string | undefined, mainHistoryPaused: boolean): string | undefined {
  if (code === "chat.main_input.unsupported") return "chat.mainInput.unsupported";
  if (code === "chat.main_input.configuration_conflict") return "chat.mainInput.configurationConflict";
  if (mainHistoryPaused && code === "chat.conflict") return "chat.mainInput.historyPending";
  return undefined;
}

export type FailedSendSurfaceSummary = {
  feedback: ChatFeedback;
  canResend: boolean;
};
