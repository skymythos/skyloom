import { lazy, Suspense, type ReactNode } from "react";
import { AgentACPTimeline, type ACPProjection, type ACPQuestionAnchor } from "../../components/agent-acp-timeline";
import type { ConnectorAuthorizationRequired } from "../../components/agent-acp-frames";
import { AgentAvatar, AssistantAvatar } from "../../components/agent-avatar";
import { AgentACPReply } from "../../components/agent-execution-detail";
import { AssistantCreationQuestions } from "../../components/assistant-creation-questions";
import { AssistantExecutionReply } from "../../components/assistant-execution-detail";
import { ChatMemberAvatar } from "../../components/chat-member-avatar";
import { ChatMemberExecution } from "../../components/chat-member-execution";
import { ChatReply } from "../../components/chat-message-presentation";
import { ChatReferencedMessageBody } from "../../components/chat-message-reference-actions";
import type { ChatQuestionResponse } from "../../components/chat-native-interactions";
import type { ChatAgentMention } from "../../components/chat-prompt-input";
import { ChatTurnFailure } from "../../components/chat-turn-failure";
import { WorkflowTaskCard } from "../../components/chat-workflow-panel";
import {
  SkybotScheduleProposalCard,
  type useSkybotScheduleProposalController,
} from "../../components/skybot-schedule-proposal-card";
import { SkybotScheduleTurnCards } from "../../components/skybot-schedule-inline-card";
import { Badge } from "../../components/ui/badge";
import { useI18n } from "../../components/use-i18n";
import type { MainChatItem } from "../../lib/assistant-chat-messages";
import { visibleAssistantMessage } from "../../lib/assistant-message-context";
import type { StoredOutboxMutation } from "../../lib/local-chat-store/protocol";
import type {
  ChatActionProposal,
  ChatConversationDetail,
  ChatConversationEvent,
  ChatConversationMessage,
  ChatConversationTurn,
  ChatMessageReference,
  ChatRoleAgentSender,
  RoleAgentSession,
  TaskSnapshot,
} from "../../lib/types";
import type { ChatUserQuestion } from "../../api/generated/models";
import type { TimelineTurnMember } from "./workspace-chat-timeline-projections";
import { WorkspaceChatMessageItem } from "./workspace-chat-message-item";
import type { EditingHistoryMessageState } from "../workspace-chat-page/use-workspace-chat-history-edit";

const ChatMarkdown = lazy(() =>
  import("../../components/chat-markdown").then((module) => ({
    default: module.ChatMarkdown,
  })),
);
const LazyTaskUserQuestions = lazy(() =>
  import("../../components/task-user-questions").then((module) => ({
    default: module.TaskUserQuestions,
  })),
);

export const renderLazyMarkdownText = (text: string) => (
  <Suspense fallback={<p className="whitespace-pre-wrap">{text}</p>}>
    <ChatMarkdown content={text} />
  </Suspense>
);

export type EditingHistoryMessage = EditingHistoryMessageState;

export type ScheduleProposalController = ReturnType<typeof useSkybotScheduleProposalController>;

export function renderScheduleProposalCards({
  proposals,
  workspaceId,
  rejecting,
  controller,
  onReject,
}: {
  proposals?: ChatActionProposal[];
  workspaceId: string;
  rejecting: boolean;
  controller: ScheduleProposalController;
  onReject: (proposal: ChatActionProposal) => void;
}) {
  return proposals?.map((proposal) => (
    <SkybotScheduleProposalCard
      key={proposal.id}
      proposal={proposal}
      workspaceId={workspaceId}
      rejecting={rejecting}
      savedPendingReceipt={controller.savedPendingReceiptById[proposal.id]}
      receiptError={controller.receiptFailedId === proposal.id}
      receiptPending={controller.busy}
      onReview={controller.openProposal}
      onReject={onReject}
      onRetryReceipt={controller.retryReceipt}
    />
  ));
}

export type WorkspaceChatStreamItemSharedProps = {
  workspaceId: string;
  conversationId: string;
  conversationData?: ChatConversationDetail;
  conversationQueryIsError: boolean;
  isAgentSession: boolean;
  hasAssistant: boolean;
  isPageAssistant: boolean;
  projectMainSelected: boolean;
  defaultAgentSpeakerName: string;
  assistantRuntimeScope: string;
  executionDetailSource: string;
  executionSelectionSourceKey?: string;
  executionSelectionTurnId?: string;
  historyViewingPast: boolean;
  historyEventsIncomplete: boolean;
  onHistoryReturnLatest: () => void;
  tasks?: TaskSnapshot[];
  roleAgentSessions?: RoleAgentSession[];
  messages: ChatConversationMessage[];
  turnForMessage: ReadonlyMap<string, string>;
  questionTurnIds: ReadonlySet<string>;
  memberByTurn: ReadonlyMap<string, TimelineTurnMember>;
  memberResultTurnIds: ReadonlySet<string>;
  avatarPresetFor: (member?: Pick<ChatRoleAgentSender, "sessionId" | "agentAssetId">) => string | undefined;
  assistantToolBlockTurnIds: ReadonlySet<string>;
  questionByID: ReadonlyMap<string, ChatUserQuestion>;
  supersededTurnIds: ReadonlySet<string>;
  questionAnchors: ACPQuestionAnchor[];
  acpInternalTurns: ChatConversationTurn[];
  formalReplyTurnIds: ReadonlySet<string>;
  latestAssistantReplyByTurn: ReadonlyMap<string, ChatConversationMessage>;
  acpReplyTurns: ChatConversationTurn[];
  attentionEvents: ChatConversationEvent[];
  attentionTurns: ChatConversationTurn[];
  internalTurns: ReadonlySet<string>;
  publicRawEvents: ChatConversationEvent[];
  rawExecutionDetailTurnIds: ReadonlySet<string>;
  acpProjectionByTurn: ReadonlyMap<string, ACPProjection>;
  fullACPProjectionByTurn: ReadonlyMap<string, ACPProjection>;
  summaryACPProjectionByTurn: ReadonlyMap<string, ACPProjection>;
  acpTurnByID: ReadonlyMap<string, ChatConversationTurn>;
  renderedACPTurnIds: ReadonlySet<string>;
  turnReplyOwner: ReadonlyMap<string, string>;
  continuedMessageIds: ReadonlySet<string>;
  sourceFocusId?: string;
  contextBoundaryMessageId?: string;
  contextDivider: ReactNode;
  activeTurn?: ChatConversationTurn;
  pendingPermissionId?: string;
  resolvedPermissionIds: ReadonlySet<string>;
  scopedPermissionError?: { requestId: string; message: string };
  onPermission: (permission: { turnId: string; requestId: string; optionId: string }) => void;
  continueAuthorization?: (item: ConnectorAuthorizationRequired) => void;
  renderStructuredQuestion: (id: string, readOnly?: boolean) => ReactNode;
  locateConversationMessage: (id: string) => void;
  messageTimeLabel: (at?: string) => string | undefined;
  referenceActions: (message: ChatConversationMessage) => ReactNode;
  renderMessageReference: (reference?: ChatMessageReference) => ReactNode;
  renderUserMessageText: (text: string) => ReactNode;
  renderMessageThreads: (messageId?: string, turnId?: string) => ReactNode;
  scheduleProposalsByTurn: ReadonlyMap<string, ChatActionProposal[]>;
  scheduleProposalController: ScheduleProposalController;
  decideProposalPending: boolean;
  onRejectScheduleProposal: (proposal: ChatActionProposal) => void;
  respondToQuestionPending: boolean;
  respondToQuestionIsError: boolean;
  assistantQuestionDrafts: Record<string, Record<string, unknown>>;
  onAssistantQuestionDraftChange: (scopedKey: string, next: Record<string, unknown>) => void;
  onQuestionResponse: (response: ChatQuestionResponse) => void;
  editingHistoryMessage: EditingHistoryMessage | null;
  currentConversationScope: string;
  submitEditedHistoryPending: boolean;
  onChangeEditingHistoryText: (nextText: string) => void;
  onUpdateEditingHistory?: (updater: (current: EditingHistoryMessage) => EditingHistoryMessage) => void;
  onCancelEditingHistory: () => void;
  onSubmitEditedHistory: (message: ChatConversationMessage, editedText: string) => void;
  renderKeyByMessageId: ReadonlyMap<string, string>;
  outboxByMessageId: ReadonlyMap<string, StoredOutboxMutation>;
  recoveryPending: boolean;
  hasDraft: boolean;
  recoverableMessageId?: string;
  onRetryOutbox: (item: StoredOutboxMutation) => void;
  onCancelOutbox: (item: StoredOutboxMutation) => void;
  onRestoreFailedMessage: (message: ChatConversationMessage) => void;
  onRetryFailedMessage: (message: ChatConversationMessage) => void;
  dispatchMentionPending: boolean;
  submittingMessage: boolean;
  onSelectRoleAgentFollowUp: (mention: ChatAgentMention) => void;
  onSelectPlatformAssistantFollowUp: (mention: ChatAgentMention) => void;
  onOpenAction: (action: NonNullable<ChatConversationMessage["action"]>, previousText: string) => void;
  onSelectWorkflowTask: (taskId: string) => void;
  onOpenTask: (taskId: string) => void;
  onOpenTaskWorkNode: (taskId: string, workNodeId: string) => void;
};

export function WorkspaceChatStreamItem({ item, ...props }: { item: MainChatItem } & WorkspaceChatStreamItemSharedProps) {
  const { t } = useI18n();
  const ConversationAvatar = props.isAgentSession ? AgentAvatar : AssistantAvatar;

  if (item.kind === "task") {
    const taskId = item.taskId;
    const task = props.tasks?.find((candidate) => candidate.taskId === taskId && candidate.workspaceId === props.workspaceId);
    return task ? (
      <section key={item.id} className="mb-6 grid min-w-0 gap-3" aria-label={t("chat.workspaceChatPage.tasksAssociatedWithTheCurrentSession")}>
        <WorkflowTaskCard task={task} onSelect={() => props.onSelectWorkflowTask(taskId)} onOpenTask={() => props.onOpenTask(taskId)} />
        <div data-task-question-for={taskId} tabIndex={-1} className="max-w-144 min-w-0 outline-none focus-visible:ring-2 focus-visible:ring-ring">
          <Suspense fallback={null}>
            <LazyTaskUserQuestions
              workspaceId={props.workspaceId}
              taskId={taskId}
              snapshotQuestions={task.questions}
              worknodes={task.worknodes}
              onOpenWorkNode={(workNodeId) => props.onOpenTaskWorkNode(taskId, workNodeId)}
            />
          </Suspense>
        </div>
      </section>
    ) : null;
  }

  if (item.kind === "acp") {
    const hasFormalReply = props.formalReplyTurnIds.has(item.turnId);
    const turnSuperseded = props.supersededTurnIds.has(item.turnId);
    const locateHistoryInteraction = props.historyViewingPast || props.historyEventsIncomplete ? props.onHistoryReturnLatest : undefined;
    if (props.internalTurns.has(item.turnId)) {
      return (
        <ChatReply layout="slack" key={item.id} data-chat-message-id={item.id} heading={props.defaultAgentSpeakerName} avatar={<AgentAvatar size={20} label={props.defaultAgentSpeakerName} />}>
          <AgentACPTimeline
            superseded={turnSuperseded}
            readOnlyInteractions={props.historyViewingPast || props.historyEventsIncomplete || turnSuperseded}
            onLocateInteraction={locateHistoryInteraction}
            projectionByTurn={props.acpProjectionByTurn}
            events={props.attentionEvents}
            turns={props.acpInternalTurns}
            turnId={item.turnId}
            presentation={hasFormalReply ? "process" : "all"}
            questions={props.questionAnchors}
            renderQuestion={props.renderStructuredQuestion}
            pendingPermissionId={props.pendingPermissionId}
            resolvedPermissionIds={props.resolvedPermissionIds}
            permissionError={props.scopedPermissionError}
            onPermission={props.onPermission}
            onContinueAuthorization={props.continueAuthorization}
          />
        </ChatReply>
      );
    }
    const member = props.memberByTurn.get(item.turnId);
    const memberName = member?.displayName;
    const turn = props.acpTurnByID.get(item.turnId);
    const projection = props.acpProjectionByTurn.get(item.turnId);
    const unresolvedPermissionsCount = (projection?.permissions ?? []).filter((permission) => !props.resolvedPermissionIds.has(permission.id)).length;
    const needsAttention = Boolean(
      !turnSuperseded && (
        ((turn?.status === "running" || turn?.status === "queued") && (
          unresolvedPermissionsCount || props.questionAnchors.some((anchor) => anchor.turnId === item.turnId && props.questionByID.get(anchor.id)?.state === "pending")
        ))
        || (turn?.status === "failed" && turn?.failureCode === "permission_interrupted" && unresolvedPermissionsCount)
      ),
    );
    const memberResult = Boolean(member && props.memberResultTurnIds.has(item.turnId));
    const processDetails = Boolean(projection?.thoughts || projection?.tools.length || unresolvedPermissionsCount || needsAttention);
    // 成员结果已经单独成消息且过程没有可展开的工具/提问时，不再保留空的过程外壳。
    if ((memberResult || hasFormalReply) && !processDetails) return null;
    const latestReplyText = props.latestAssistantReplyByTurn.get(item.turnId)?.text;
    const timeline = (
      <AgentACPReply
        superseded={turnSuperseded}
        readOnlyInteractions={props.historyViewingPast || props.historyEventsIncomplete || turnSuperseded}
        onLocateInteraction={locateHistoryInteraction}
        projectionByTurn={props.acpProjectionByTurn}
        detailProjectionByTurn={props.fullACPProjectionByTurn}
        detailEvents={props.publicRawEvents}
        fallbackMessage={latestReplyText ? visibleAssistantMessage(latestReplyText) : undefined}
        sourceKey={props.executionDetailSource}
        title={memberName ?? props.conversationData?.conversation.title ?? t("chat.execution.title")}
        presentation={memberResult || hasFormalReply ? "process" : "reply"}
        onLocate={() => props.locateConversationMessage(item.id)}
        artifactScope={{ workspaceId: props.workspaceId, conversationId: props.conversationId || undefined, scopeKey: props.assistantRuntimeScope }}
        questions={props.questionAnchors}
        renderQuestion={props.renderStructuredQuestion}
        renderReadOnlyQuestion={(id) => props.renderStructuredQuestion(id, true)}
        events={props.attentionEvents}
        turns={props.acpReplyTurns}
        turnId={item.turnId}
        pendingPermissionId={props.pendingPermissionId}
        resolvedPermissionIds={props.resolvedPermissionIds}
        permissionError={props.scopedPermissionError}
        onPermission={props.onPermission}
        onContinueAuthorization={props.continueAuthorization}
      />
    );
    const referenceMessage = !memberName && turn && !["running", "queued"].includes(turn.status) ? props.latestAssistantReplyByTurn.get(item.turnId) : undefined;
    return (
      <ChatReply
        layout="slack"
        time={!memberName ? props.messageTimeLabel(turn?.createdAt) : undefined}
        className="group/message mb-7 min-w-0 rounded-lg outline-none focus-visible:ring-2 focus-visible:ring-ring"
        key={item.id}
        data-chat-message-id={item.id}
        aria-current={props.sourceFocusId === item.id ? "location" : undefined}
        tabIndex={referenceMessage ? 0 : props.sourceFocusId === item.id ? -1 : undefined}
        aria-label={memberName ? t("chat.workspaceChatPage.realTimeExecution", { value1: memberName }) : t("chat.workspaceChatPage.agentRealTimeExecution")}
        avatar={!memberName && <AgentAvatar state={turn?.status === "running" ? "working" : turn?.status === "failed" && turn.failureCode !== "permission_denied" ? "error" : "idle"} size={20} label={t("chat.workspaceChatPage.agentExecutionRecord")} />}
        heading={!memberName && <> <span>{props.defaultAgentSpeakerName}</span>{props.projectMainSelected && <Badge>{t("chat.workspaceChatPage.mainSession")}</Badge>} </>}
      >
        <ChatReferencedMessageBody role="assistant" actions={referenceMessage ? props.referenceActions(referenceMessage) : undefined}>
          {member ? (
            <ChatMemberExecution name={member.displayName} turn={turn} toolCount={projection?.tools.length ?? 0} needsAttention={needsAttention} avatar={<ChatMemberAvatar name={member.displayName} identity={member.kind === "builtin_employee" ? "assistant" : undefined} preset={props.avatarPresetFor(member)} size={20} state={turn?.status === "running" ? "working" : "idle"} />}>
              {timeline}
            </ChatMemberExecution>
          ) : timeline}
          {props.turnReplyOwner.get(item.turnId) === item.id && <ChatTurnFailure turn={turn} events={props.attentionEvents} showToolArguments={props.isAgentSession} />}
          {!memberName && !hasFormalReply && (
            <>
              {renderScheduleProposalCards({ proposals: props.scheduleProposalsByTurn.get(item.turnId), workspaceId: props.workspaceId, rejecting: props.decideProposalPending, controller: props.scheduleProposalController, onReject: props.onRejectScheduleProposal })}
              <SkybotScheduleTurnCards events={props.publicRawEvents} turnId={item.turnId} workspaceId={props.workspaceId} />
            </>
          )}
          {!memberName && props.renderMessageThreads(undefined, item.turnId)}
        </ChatReferencedMessageBody>
      </ChatReply>
    );
  }

  if (item.kind === "assistant-tool") {
    if (!props.assistantToolBlockTurnIds.has(item.turnId)) return null;
    const toolTurn = props.acpTurnByID.get(item.turnId);
    return (
      <ChatReply layout="slack" time={props.messageTimeLabel(toolTurn?.createdAt)} className="mb-3" key={item.id} data-chat-message-id={item.id} tabIndex={-1} avatar={<ConversationAvatar size={28} state={toolTurn?.status === "running" ? "working" : toolTurn?.status === "failed" && toolTurn.failureCode !== "permission_denied" ? "error" : "idle"} />} heading={t("chat.workspaceChatPage.assistant")}>
        <AssistantExecutionReply presentation="reply" sourceKey={props.executionDetailSource} title={props.conversationData?.conversation.title ?? t("chat.execution.title")} events={props.conversationData?.events ?? []} turns={props.conversationData?.turns ?? []} turnId={item.turnId} onContinueAuthorization={props.continueAuthorization}>
          {props.questionTurnIds.has(item.turnId) ? (
            <AssistantCreationQuestions
              events={props.conversationData?.events ?? []}
              turns={props.conversationData?.turns ?? []}
              turnId={item.turnId}
              running={Boolean(props.activeTurn)}
              pending={props.respondToQuestionPending}
              readOnly={props.historyViewingPast || props.historyEventsIncomplete}
              draftScope={props.executionDetailSource}
              drafts={props.assistantQuestionDrafts}
              onDraftChange={props.onAssistantQuestionDraftChange}
              error={props.respondToQuestionIsError ? t("chat.workspaceChatPage.submissionFailedTheDraftHasBeenReserved") : undefined}
              onRespond={props.onQuestionResponse}
            />
          ) : null}
        </AssistantExecutionReply>
        <ChatTurnFailure turn={toolTurn} events={props.attentionEvents} />
      </ChatReply>
    );
  }

  return <WorkspaceChatMessageItem message={item.message} {...props} />;
}
