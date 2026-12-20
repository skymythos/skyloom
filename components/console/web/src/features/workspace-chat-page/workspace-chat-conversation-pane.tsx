import type { ComponentProps, MutableRefObject, ReactNode } from "react";
import { InteractionBoundary } from "../../components/ui/interaction-boundary";
import { ChatInternalLinkNavigation } from "../../components/chat-file-navigation";
import { ChatPlanDock } from "../../components/chat-native-interactions";
import { WorkspaceChatConversationHeader } from "../../features/workspace-chat/workspace-chat-conversation-header";
import { WorkspaceChatViewport } from "../../features/workspace-chat/workspace-chat-viewport";
import { deriveSendErrorPresentation } from "../../features/workspace-chat/workspace-chat-recovery";
import { WorkspaceChatSendErrorBanner } from "./workspace-chat-live-setup";
import type { WorkspaceChatMentionRetry, WorkspaceChatRetryRequest } from "./use-workspace-chat-draft-bridge";

export function buildWorkspaceChatContextDivider(
  contextStartAt: string | undefined,
  t: (key: any) => string,
): ReactNode {
  if (!contextStartAt) return null;
  return (
    <div role="separator" aria-label={t("chat.workspaceChatPage.agentContextCleared")} className="my-6 flex min-w-0 items-center gap-3 text-xs text-muted-foreground">
      <span aria-hidden="true" className="h-px min-w-4 flex-1 bg-border" />
      <span className="text-center">{t("chat.workspaceChatPage.contextClearedStartANewContextHere")}</span>
      <span aria-hidden="true" className="h-px min-w-4 flex-1 bg-border" />
    </div>
  );
}

export function buildWorkspaceChatSendError({
  sendError,
  dispatchError,
  sendRetryTurnId,
  mainHistoryPaused,
  hasTeamSelection,
  disabled,
  sendPending,
  dispatchPending,
  mentionRetryRef,
  retryRequestRef,
  setInput,
  setPendingPrompt,
  onDispatchMention,
  onSendMessage,
  t,
}: {
  sendError: unknown;
  dispatchError: unknown;
  sendRetryTurnId?: string;
  mainHistoryPaused: boolean;
  hasTeamSelection: boolean;
  disabled: boolean;
  sendPending: boolean;
  dispatchPending: boolean;
  mentionRetryRef: MutableRefObject<WorkspaceChatMentionRetry | null>;
  retryRequestRef: MutableRefObject<WorkspaceChatRetryRequest | null>;
  setInput: (updater: (current: string) => string) => void;
  setPendingPrompt: (prompt: string) => void;
  onDispatchMention: (req: WorkspaceChatMentionRetry) => void;
  onSendMessage: (req: WorkspaceChatRetryRequest) => void;
  t: (key: any) => string;
}): ReactNode {
  const { canResendError, message: sendErrorMessage } = deriveSendErrorPresentation({
    sendError,
    dispatchError,
    sendRetryTurnId,
    mainHistoryPaused,
    hasTeamSelection,
    t,
  });
  return (
    <WorkspaceChatSendErrorBanner
      sendError={sendError}
      dispatchError={dispatchError}
      sendErrorMessage={sendErrorMessage}
      canResendError={canResendError}
      disabled={disabled}
      sendPending={sendPending}
      dispatchPending={dispatchPending}
      onResend={() => {
        const mention = mentionRetryRef.current;
        if (mention && !dispatchPending) {
          setInput((current) => (current.trim() === mention.instruction.trim() ? "" : current));
          setPendingPrompt(mention.instruction);
          onDispatchMention(mention);
          return;
        }
        const failed = retryRequestRef.current;
        if (failed && !sendPending) {
          setPendingPrompt(failed.retryTurnId ? "" : failed.rawText ?? failed.text);
          onSendMessage(failed);
        }
      }}
    />
  );
}

export function WorkspaceChatConversationPane({
  active,
  conversationPaneRef,
  onInternalLinkClick,
  conversationSetup,
  keepPreparationDraft,
  headerProps,
  viewportProps,
  planDockKey,
  showPlanDock,
  planEvents,
  planTurns,
  sessionInspector,
}: {
  active: boolean;
  conversationPaneRef: React.RefObject<HTMLDivElement | null>;
  onInternalLinkClick?: (href: string) => boolean;
  conversationSetup: ReactNode;
  keepPreparationDraft: boolean;
  headerProps: Omit<ComponentProps<typeof WorkspaceChatConversationHeader>, "sessionInspector">;
  viewportProps: Omit<ComponentProps<typeof WorkspaceChatViewport>, "planDock">;
  planDockKey: string;
  showPlanDock: boolean;
  planEvents: ComponentProps<typeof ChatPlanDock>["events"];
  planTurns: ComponentProps<typeof ChatPlanDock>["turns"];
  sessionInspector?: ReactNode;
}) {
  return (
    <ChatInternalLinkNavigation.Provider value={onInternalLinkClick}>
      <InteractionBoundary blocked={Boolean(conversationSetup)} draftOnly={keepPreparationDraft} fallback={conversationSetup}>
        {active && (
          <div ref={conversationPaneRef} className="@container/mainchat flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
            <WorkspaceChatConversationHeader {...headerProps} sessionInspector={sessionInspector} />
            <WorkspaceChatViewport
              {...viewportProps}
              planDock={showPlanDock ? <ChatPlanDock key={planDockKey} events={planEvents} turns={planTurns} /> : undefined}
            />
          </div>
        )}
      </InteractionBoundary>
    </ChatInternalLinkNavigation.Provider>
  );
}
