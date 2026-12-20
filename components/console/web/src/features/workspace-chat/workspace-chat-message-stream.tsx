import { lazy, memo, Suspense, type ReactNode } from "react";
import type { ChatProject } from "../../api/chat-projects";
import { AgentAvatar, AssistantAvatar, type AgentAvatarState } from "../../components/agent-avatar";
import { AgentThinkingStatus } from "../../components/agent-thinking-status";
import { AssistantExecutionReply } from "../../components/assistant-execution-detail";
import { AssistantMessages, AssistantThread } from "../../components/assistant-ui/assistant-thread";
import { ChatMemberAvatar } from "../../components/chat-member-avatar";
import { ChatReasoning, ChatReply } from "../../components/chat-message-presentation";
import { ChatMessageStream } from "../../components/chat-message-stream";
import { ChatNativeInteractions } from "../../components/chat-native-interactions";
import { ChatTurnFailure } from "../../components/chat-turn-failure";
import { PlatformResourceCards } from "../../components/platform-resource-workspace";
import type { ThreadDetailView } from "../../components/project-thread-detail";
import { useI18n } from "../../components/use-i18n";
import type { usePlatformResourceDrafts } from "../../components/use-platform-resource-drafts";
import { mainChatMessage, mainChatMessageId, type MainChatItem } from "../../lib/assistant-chat-messages";
import { visibleAssistantMessage } from "../../lib/assistant-message-context";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import type { PlatformResourceDraft, PlatformResourceKind } from "../../lib/platform-resource-draft";
import type { ChatActionProposal, ChatConversationMessage, ChatConversationTurn } from "../../lib/types";
import type { useChatHistory } from "../../lib/use-chat-history";
import type { useProjectWorkbench } from "../../lib/use-project-workbench";
import type { TimelineTurnMember } from "./workspace-chat-timeline-projections";
import {
  renderScheduleProposalCards,
  WorkspaceChatStreamItem,
  type WorkspaceChatStreamItemSharedProps,
} from "./workspace-chat-stream-item";

const ProjectMainA2uiCard = lazy(() =>
  import("../../components/project-main-a2ui-card").then((m) => ({
    default: m.ProjectMainA2uiCard,
  })),
);

const MemoChatStreamPanel = memo(function MemoChatStreamPanel({
  children,
}: {
  children: ReactNode;
}) {
  return <>{children}</>;
});

export const mainChatAnchorId = (item: MainChatItem) => item.kind === "message" ? item.message.id : item.id;

export type WorkspaceChatMessageStreamProps = Omit<
  WorkspaceChatStreamItemSharedProps,
  "historyViewingPast" | "historyEventsIncomplete" | "onHistoryReturnLatest"
> & {
  hasThreadChat: boolean;
  hasCreationStageOne: boolean;
  sourceRequested: boolean;
  conversationIsSuccess: boolean;
  history: ReturnType<typeof useChatHistory>;
  cloudEnvironmentReady: boolean;
  cloudChatAccessible: boolean;
  conversationSetup: boolean;
  messageSearchRequest: number;
  streamNavigationMessages: Array<Pick<ChatConversationMessage, "id" | "role" | "text">>;
  streamItems: MainChatItem[];
  historyContextLabel: (item: MainChatItem) => string | undefined;
  assistantToolTurnIds: ReadonlySet<string>;
  displayMessages: ChatConversationMessage[];
  platformResources: ReturnType<typeof usePlatformResourceDrafts>;
  onPrepareResourceDependency: (draft: PlatformResourceDraft, kind: PlatformResourceKind) => void;
  scheduleProposals: ChatActionProposal[];
  project?: ChatProject;
  executionEnvironment: ExecutionEnvironment;
  mainWorkbench: ReturnType<typeof useProjectWorkbench>;
  attentionMessages: ChatConversationMessage[];
  onOpenA2uiThread: (id: string) => void;
  onOpenOverviewFromA2ui: (targetThreadId?: string, view?: ThreadDetailView) => void;
  onPlanA2uiFollowUp: (prompt: string) => void;
  typing: boolean;
  activeACPMessage: boolean;
  activeMember?: TimelineTurnMember;
  activeSpeakerName: string;
  typingState: AgentAvatarState;
  typingLabel: string;
  failedTurn?: ChatConversationTurn;
  failedMember?: TimelineTurnMember;
  sendError?: ReactNode;
};

export function WorkspaceChatMessageStream({
  hasThreadChat,
  hasCreationStageOne,
  sourceRequested,
  conversationIsSuccess,
  history,
  cloudEnvironmentReady,
  cloudChatAccessible,
  conversationSetup,
  messageSearchRequest,
  streamNavigationMessages,
  streamItems,
  historyContextLabel,
  assistantToolTurnIds,
  displayMessages,
  platformResources,
  onPrepareResourceDependency,
  scheduleProposals,
  project,
  executionEnvironment,
  mainWorkbench,
  attentionMessages,
  onOpenA2uiThread,
  onOpenOverviewFromA2ui,
  onPlanA2uiFollowUp,
  typing,
  activeACPMessage,
  activeMember,
  activeSpeakerName,
  typingState,
  typingLabel,
  failedTurn,
  failedMember,
  sendError,
  ...itemProps
}: WorkspaceChatMessageStreamProps) {
  const { t } = useI18n();
  const ConversationAvatar = itemProps.isAgentSession ? AgentAvatar : AssistantAvatar;
  const sharedItemProps: WorkspaceChatStreamItemSharedProps = {
    ...itemProps,
    historyViewingPast: history.viewingPast,
    historyEventsIncomplete: history.eventsIncomplete,
    onHistoryReturnLatest: history.returnLatest,
  };

  return (
    <>
      {!hasThreadChat && !hasCreationStageOne && (
        <h1 className="sr-only">
          {visibleAssistantMessage(itemProps.conversationData?.conversation.title ?? "") || t("product.skybotChat")}
        </h1>
      )}
      {sourceRequested && conversationIsSuccess && !history.loading && !history.error && !history.eventsIncomplete && !history.dismissedSource && (
        <p role="status" className="mx-8 mb-2 text-xs text-muted-foreground">
          {t(itemProps.sourceFocusId ? "employee.chat.sourceLocated" : "employee.chat.sourceMissing")}
        </p>
      )}
      <MemoChatStreamPanel>
        <ChatMessageStream
          compact={Boolean(itemProps.hasAssistant && !itemProps.isPageAssistant)}
          assistantLabel={itemProps.defaultAgentSpeakerName}
          historyState={cloudEnvironmentReady || history.viewingPast ? history : undefined}
          searchInHeader
          searchRequest={messageSearchRequest}
          focusMessageId={cloudChatAccessible && !conversationSetup ? itemProps.sourceFocusId : undefined}
          key={`${itemProps.assistantRuntimeScope}/${history.windowKey ?? "latest"}`}
          scrollKey={`chat:${itemProps.assistantRuntimeScope}${history.windowKey ? `:history:${history.windowKey}` : ""}`}
          messages={streamNavigationMessages}
        >
          <AssistantThread scope={itemProps.assistantRuntimeScope} items={streamItems} getMessage={mainChatMessage} getMessageId={mainChatMessageId}>
            <AssistantMessages<MainChatItem> windowed getAnchorId={mainChatAnchorId} getContextLabel={historyContextLabel}>
              {(item) => (
                <WorkspaceChatStreamItem
                  key={item.kind === "message" ? (itemProps.renderKeyByMessageId.get(item.message.id) ?? item.message.id) : item.id}
                  item={item}
                  {...sharedItemProps}
                />
              )}
            </AssistantMessages>
          </AssistantThread>
          {!itemProps.isAgentSession && [...assistantToolTurnIds].map((turnId) => {
            const replies = displayMessages.filter((message) => message.role === "assistant" && (message.turnId ?? itemProps.turnForMessage.get(message.id)) === turnId);
            return (
              <AssistantExecutionReply
                key={turnId}
                presentation="detail"
                sourceKey={itemProps.executionDetailSource}
                title={itemProps.conversationData?.conversation.title ?? t("chat.execution.title")}
                events={itemProps.conversationData?.events ?? []}
                turns={itemProps.conversationData?.turns ?? []}
                turnId={turnId}
                content={replies.map((message) => visibleAssistantMessage(message.text)).join("\n\n")}
                onLocate={() => itemProps.locateConversationMessage(replies.at(-1)?.id ?? `assistant-tool:${turnId}`)}
              />
            );
          })}
          {!itemProps.hasAssistant && !history.viewingPast && (
            <PlatformResourceCards controller={platformResources} workspaceId={itemProps.workspaceId} onDependency={onPrepareResourceDependency} />
          )}
          {renderScheduleProposalCards({
            proposals: scheduleProposals.filter((proposal) => !itemProps.turnReplyOwner.has(proposal.turnId)),
            workspaceId: itemProps.workspaceId,
            rejecting: itemProps.decideProposalPending,
            controller: itemProps.scheduleProposalController,
            onReject: itemProps.onRejectScheduleProposal,
          })}
          {!itemProps.contextBoundaryMessageId && itemProps.contextDivider}
          {itemProps.isAgentSession && (
            <ChatNativeInteractions
              events={itemProps.conversationData?.events ?? []}
              turns={itemProps.conversationData?.turns ?? []}
              running={Boolean(itemProps.activeTurn)}
              pending={itemProps.respondToQuestionPending}
              error={itemProps.respondToQuestionIsError ? t("chat.workspaceChatPage.submissionFailedTheDraftHasBeenReserved") : undefined}
              onRespond={itemProps.onQuestionResponse}
            />
          )}
          {itemProps.projectMainSelected && project && itemProps.conversationId && !history.viewingPast && (
            <Suspense fallback={null}>
              <ProjectMainA2uiCard
                workspaceId={itemProps.workspaceId}
                projectId={project.id}
                mainConversationId={itemProps.conversationId}
                environment={executionEnvironment}
                workbench={mainWorkbench}
                lastUserMessageId={[...attentionMessages].reverse().find((item) => item.role === "user")?.id}
                onOpenThread={onOpenA2uiThread}
                onOpenOverview={onOpenOverviewFromA2ui}
                onPlanFollowUp={(target) => onPlanA2uiFollowUp(t("chat.projectA2ui.followUpPrompt", { title: target.title }))}
              />
            </Suspense>
          )}
          {typing && !activeACPMessage && !(itemProps.activeTurn && itemProps.assistantToolBlockTurnIds.has(itemProps.activeTurn.id)) && (
            <ChatReply
              layout="slack"
              className="mb-7"
              aria-live="polite"
              avatar={activeMember ? (
                <ChatMemberAvatar
                  name={activeMember.displayName}
                  identity={activeMember.kind === "builtin_employee" ? "assistant" : undefined}
                  preset={itemProps.avatarPresetFor(activeMember)}
                  size={28}
                  state={typingState}
                />
              ) : (
                <ConversationAvatar state={typingState} size={28} label={typingLabel} />
              )}
              heading={<> <span>{activeSpeakerName}</span> </>}
            >
              <div className="flex h-7 items-center" aria-label={typingLabel}>
                <AgentThinkingStatus phase={itemProps.activeTurn?.status === "queued" ? "queued" : "thinking"} />
              </div>
            </ChatReply>
          )}
          {failedTurn && !itemProps.turnReplyOwner.has(failedTurn.id) && (
            <ChatReply
              layout="slack"
              time={itemProps.messageTimeLabel(failedTurn.updatedAt || failedTurn.createdAt)}
              className="mb-7 min-w-0"
              key={failedTurn.id}
              avatar={failedMember ? (
                <ChatMemberAvatar
                  name={failedMember.displayName}
                  identity={failedMember.kind === "builtin_employee" ? "assistant" : undefined}
                  preset={itemProps.avatarPresetFor(failedMember)}
                  size={28}
                  state={failedTurn.failureCode === "permission_denied" ? "idle" : "error"}
                />
              ) : (
                <ConversationAvatar
                  state={failedTurn.failureCode === "permission_denied" ? "idle" : "error"}
                  size={28}
                  label={itemProps.isAgentSession ? t("chat.workspaceChatPage.agentExecutionFailed") : t("chat.workspaceChatPage.intelligentAssistantExecutionFailed")}
                />
              )}
              heading={<> <span>{failedMember?.displayName ?? itemProps.defaultAgentSpeakerName}</span> </>}
            >
              <ChatReasoning events={itemProps.attentionEvents} turnId={failedTurn.id} />
              <ChatTurnFailure turn={failedTurn} events={itemProps.attentionEvents} showToolArguments={itemProps.isAgentSession} />
            </ChatReply>
          )}
          {sendError}
        </ChatMessageStream>
      </MemoChatStreamPanel>
    </>
  );
}
