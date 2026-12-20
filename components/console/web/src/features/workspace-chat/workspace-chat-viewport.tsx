import { memo, type ReactNode, type RefObject } from "react";
import type { ChatProject } from "../../api/chat-projects";
import type { AgentAvatarState } from "../../components/agent-avatar";
import type { ChatAgentMention, ChatPromptInputHandle } from "../../components/chat-prompt-input";
import type { ChatQuestionResponse } from "../../components/chat-native-interactions";
import type { SkybotScheduleProposalController } from "../../components/skybot-schedule-proposal-card";
import { useChatModelChoice } from "../../components/chat-model-picker";
import { usePlatformResourceDrafts } from "../../components/use-platform-resource-drafts";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import type { useLocalChatSync } from "../../lib/local-chat-store/use-local-chat-sync";
import type { StoredOutboxMutation } from "../../lib/local-chat-store/protocol";
import type {
  ChatActionProposal,
  ChatConversationDetail,
  ChatConversationMessage,
  ChatConversationTurn,
  ChatMessageReference,
  RoleAgentSession,
  TaskSnapshot,
} from "../../lib/types";
import type { useChatHistory } from "../../lib/use-chat-history";
import type { useProjectWorkbench } from "../../lib/use-project-workbench";
import { cn } from "../../lib/utils";
import type { useWorkspaceChatTimeline } from "./use-workspace-chat-timeline";
import type { AssistantCreationStageOneConfig, EmbeddedAssistant } from "./workspace-chat-helpers";
import { WorkspaceChatEmptyState } from "./workspace-chat-empty-state";
import { WorkspaceChatMessageStream } from "./workspace-chat-message-stream";
import { WorkspaceChatProposalBanner } from "./workspace-chat-proposal-banner";
import type { ThreadChatContext } from "./workspace-chat-thread-shell";

const MemoChatComposerViewport = memo(function MemoChatComposerViewport({
  className,
  planDock,
  composer,
}: {
  className: string;
  planDock?: ReactNode;
  composer: ReactNode;
}) {
  return (
    <div className={className} data-slot="chat-composer-viewport">
      <div className="mx-auto min-w-0 max-w-192" data-slot="chat-composer-dock">
        {planDock}
        {composer}
      </div>
    </div>
  );
});

export type WorkspaceChatViewportProps = {
  workspaceId: string;
  conversationId: string;
  conversationData?: ChatConversationDetail;
  conversationPending: boolean;
  conversationIsError: boolean;
  conversationQueryIsError: boolean;
  conversationIsSuccess: boolean;
  conversationColdEmptyFallback: boolean;
  conversationLoadError: ReactNode;
  conversationSetupActive: boolean;
  assistant?: EmbeddedAssistant;
  creationStageOne?: AssistantCreationStageOneConfig;
  isAgentSession: boolean;
  isPageAssistant: boolean;
  isCenteredEmpty: boolean;
  isCenteredAgentEmpty: boolean;
  isCenteredCreationEmpty: boolean;
  isPromptEntry: boolean;
  agentCandidateId: string;
  agentCandidateName: string;
  displayName?: string;
  submittingMessage: boolean;
  threadReadOnly: boolean;
  cloudState: Parameters<typeof WorkspaceChatEmptyState>[0]["showCustomSpecOption"] extends boolean
    ? ReturnType<typeof import("../../lib/agent-environment-readiness").agentEnvironmentState>
    : string;
  composer: ReactNode;
  planDock?: ReactNode;
  sendError: ReactNode;
  environmentOnboarding: ReactNode;
  machinesUnavailable: boolean;
  runningMachineCount: number;
  tasksUnavailable: boolean;
  activeTaskCount: number;
  serverlessUnavailable: boolean;
  enabledServerlessCount: number;
  onOpenResource: (path: string) => void;
  selectMention: (mention: ChatAgentMention) => void;
  setSelectedMention: (mention?: ChatAgentMention) => void;
  inputRef: RefObject<ChatPromptInputHandle | null>;
  send: (value?: string) => void;
  setInput: (value: string) => void;
  proposals: ChatActionProposal[];
  mutationEnvironment: Parameters<typeof WorkspaceChatProposalBanner>[0]["mutationEnvironment"];
  runtimeData: Parameters<typeof WorkspaceChatProposalBanner>[0]["runtime"];
  decideProposalPending: boolean;
  proposalDecisionErrorId?: string;
  onDecideProposal: (proposal: ChatActionProposal, decision: "approve" | "reject") => void;
  onRefreshConversation: () => void;
  onDevelopmentEnvironmentCompleted: () => void;
  threadChat?: ThreadChatContext;
  projectMainSelected: boolean;
  defaultAgentSpeakerName: string;
  assistantRuntimeScope: string;
  executionDetailSource: string;
  executionSelectionSourceKey?: string;
  executionSelectionTurnId?: string;
  history: ReturnType<typeof useChatHistory>;
  cloudEnvironmentReady: boolean;
  cloudChatAccessible: boolean;
  messageSearchRequest: number;
  tasksData?: TaskSnapshot[];
  roleAgentSessions?: RoleAgentSession[];
  timeline: ReturnType<typeof useWorkspaceChatTimeline>;
  contextBoundaryMessageId?: string;
  contextDivider: ReactNode;
  activeTurn?: ChatConversationTurn;
  pendingPermissionId?: string;
  resolvedPermissionIds: Parameters<typeof WorkspaceChatMessageStream>[0]["resolvedPermissionIds"];
  scopedPermissionError: Parameters<typeof WorkspaceChatMessageStream>[0]["scopedPermissionError"];
  onPermission: Parameters<typeof WorkspaceChatMessageStream>[0]["onPermission"];
  continueAuthorization?: () => void;
  renderStructuredQuestion: (id: string, readOnly?: boolean) => ReactNode;
  locateConversationMessage: (id: string) => void;
  messageTimeLabel: (at?: string) => string | undefined;
  referenceActions: Parameters<typeof WorkspaceChatMessageStream>[0]["referenceActions"];
  renderMessageReference: (reference?: ChatMessageReference) => ReactNode;
  renderUserMessageText: (text: string) => ReactNode;
  renderMessageThreads: (messageId?: string, turnId?: string) => ReactNode;
  scheduleProposals: ChatActionProposal[];
  scheduleProposalsByTurn: Map<string, ChatActionProposal[]>;
  scheduleProposalController: SkybotScheduleProposalController;
  onRejectScheduleProposal: (target: ChatActionProposal) => void;
  respondToQuestionPending: boolean;
  respondToQuestionIsError: boolean;
  assistantQuestionDrafts: Record<string, Record<string, unknown>>;
  onAssistantQuestionDraftChange: (scopedKey: string, next: Record<string, unknown>) => void;
  onQuestionResponse: Parameters<typeof WorkspaceChatMessageStream>[0]["onQuestionResponse"];
  editingHistoryMessage: Parameters<typeof WorkspaceChatMessageStream>[0]["editingHistoryMessage"];
  currentConversationScope: string;
  submitEditedHistoryPending: boolean;
  onChangeEditingHistoryText: (text: string) => void;
  onUpdateEditingHistory?: Parameters<typeof WorkspaceChatMessageStream>[0]["onUpdateEditingHistory"];
  onCancelEditingHistory: () => void;
  onSubmitEditedHistory: (message: ChatConversationMessage, editedText: string) => void;
  localSync: ReturnType<typeof useLocalChatSync>;
  recoveryPending: boolean;
  hasDraft: boolean;
  recoverableMessageId?: string;
  onCancelOutbox: (item: StoredOutboxMutation) => void;
  onRestoreFailedMessage: (message: ChatConversationMessage) => void;
  onRetryFailedMessage: (message: ChatConversationMessage) => void;
  dispatchMentionPending: boolean;
  onOpenAction: (action: NonNullable<ChatConversationMessage["action"]>, prompt: string) => void;
  onSelectWorkflowTask: (taskId: string) => void;
  onOpenTask: (taskId: string) => void;
  onOpenTaskWorkNode: (taskId: string, workNodeId: string) => void;
  platformResources: ReturnType<typeof usePlatformResourceDrafts>;
  onPrepareResourceDependency: Parameters<typeof WorkspaceChatMessageStream>[0]["onPrepareResourceDependency"];
  project?: ChatProject;
  executionEnvironment: ExecutionEnvironment;
  mainWorkbench: ReturnType<typeof useProjectWorkbench>;
  onOpenA2uiThread: (id: string) => void;
  onOpenOverviewFromA2ui: Parameters<typeof WorkspaceChatMessageStream>[0]["onOpenOverviewFromA2ui"];
  activeACPMessage: boolean;
  activeMember?: Parameters<typeof WorkspaceChatMessageStream>[0]["activeMember"];
  activeSpeakerName: string;
  typing: boolean;
  typingState: AgentAvatarState;
  typingLabel: string;
  failedTurn?: ChatConversationTurn;
  failedMember?: Parameters<typeof WorkspaceChatMessageStream>[0]["failedMember"];
  pendingPrompt: string;
};

export function WorkspaceChatViewport(props: WorkspaceChatViewportProps) {
  const { timeline } = props;
  const isEmpty =
    timeline.messages.length === 0 &&
    !timeline.streamItems.length &&
    !timeline.structuredQuestions.length &&
    !props.pendingPrompt &&
    !timeline.contextStartAt &&
    !props.activeTurn;

  return (
    <>
      <WorkspaceChatProposalBanner
        proposals={props.proposals}
        conversationData={props.conversationData}
        workspaceId={props.workspaceId}
        mutationEnvironment={props.mutationEnvironment}
        runtime={props.runtimeData}
        deciding={props.decideProposalPending}
        decisionErrorId={props.proposalDecisionErrorId}
        onDecide={props.onDecideProposal}
        onRefreshConversation={props.onRefreshConversation}
        onDevelopmentEnvironmentCompleted={props.onDevelopmentEnvironmentCompleted}
      />
      {props.conversationId && ((props.conversationPending && !props.conversationData) || props.conversationIsError) ? (
        props.conversationColdEmptyFallback ? (
          <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
            <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">{props.conversationLoadError}</div>
            <div className={cn("min-h-0 shrink overflow-y-auto bg-surface-raised px-4 @min-[640px]/mainchat:px-8", props.assistant && !props.isPageAssistant ? "pt-2 pb-3" : "pt-5 pb-5")} data-slot="chat-composer-viewport">
              <div className="mx-auto min-w-0 max-w-192" data-slot="chat-composer-dock">
                {props.composer}
              </div>
            </div>
          </div>
        ) : null
      ) : isEmpty ? (
        <WorkspaceChatEmptyState
          assistant={props.assistant}
          creationStageOne={props.creationStageOne}
          isAgentSession={props.isAgentSession}
          isPageAssistant={props.isPageAssistant}
          isCenteredEmpty={props.isCenteredEmpty}
          isCenteredAgentEmpty={props.isCenteredAgentEmpty}
          isCenteredCreationEmpty={props.isCenteredCreationEmpty}
          isPromptEntry={props.isPromptEntry}
          agentCandidateId={props.agentCandidateId}
          agentCandidateName={props.agentCandidateName}
          displayName={props.displayName}
          submittingMessage={props.submittingMessage}
          threadReadOnly={props.threadReadOnly}
          showCustomSpecOption={props.isAgentSession && !props.assistant && props.executionEnvironment.kind === "cloud" && props.cloudState === "missing" && !props.conversationId}
          composer={props.composer}
          sendError={props.sendError}
          environmentOnboarding={props.environmentOnboarding}
          resourceSummary={{
            isAgentSession: props.isAgentSession,
            machinesUnavailable: props.machinesUnavailable,
            runningMachineCount: props.runningMachineCount,
            tasksUnavailable: props.tasksUnavailable,
            activeTaskCount: props.activeTaskCount,
            serverlessUnavailable: props.serverlessUnavailable,
            enabledServerlessCount: props.enabledServerlessCount,
            onOpenResource: props.onOpenResource,
          }}
          onSelectMention={props.selectMention}
          onFocusInput={() => props.inputRef.current?.focus()}
          onSendSuggestion={props.send}
          onSetInputSuggestion={props.setInput}
        />
      ) : (
        <>
          <WorkspaceChatMessageStream
            workspaceId={props.workspaceId}
            conversationId={props.conversationId}
            conversationData={props.conversationData}
            conversationQueryIsError={props.conversationQueryIsError}
            conversationIsSuccess={props.conversationIsSuccess}
            isAgentSession={props.isAgentSession}
            hasAssistant={Boolean(props.assistant)}
            isPageAssistant={props.isPageAssistant}
            hasThreadChat={Boolean(props.threadChat)}
            hasCreationStageOne={Boolean(props.creationStageOne)}
            projectMainSelected={props.projectMainSelected}
            defaultAgentSpeakerName={props.defaultAgentSpeakerName}
            assistantRuntimeScope={props.assistantRuntimeScope}
            executionDetailSource={props.executionDetailSource}
            executionSelectionSourceKey={props.executionSelectionSourceKey}
            executionSelectionTurnId={props.executionSelectionTurnId}
            sourceRequested={timeline.sourceRequested}
            history={props.history}
            cloudEnvironmentReady={props.cloudEnvironmentReady}
            cloudChatAccessible={props.cloudChatAccessible}
            conversationSetup={props.conversationSetupActive}
            messageSearchRequest={props.messageSearchRequest}
            streamNavigationMessages={timeline.streamNavigationMessages}
            streamItems={timeline.streamItems}
            historyContextLabel={timeline.historyContextLabel}
            tasks={props.tasksData}
            roleAgentSessions={props.roleAgentSessions}
            messages={timeline.messages}
            displayMessages={timeline.displayMessages}
            turnForMessage={timeline.turnForMessage}
            questionTurnIds={timeline.questionTurnIds}
            memberByTurn={timeline.memberByTurn}
            memberResultTurnIds={timeline.memberResultTurnIds}
            avatarPresetFor={timeline.avatarPresetFor}
            assistantToolTurnIds={timeline.assistantToolTurnIds}
            assistantToolBlockTurnIds={timeline.assistantToolBlockTurnIds}
            questionByID={timeline.questionByID}
            supersededTurnIds={timeline.supersededTurnIds}
            questionAnchors={timeline.questionAnchors}
            acpInternalTurns={timeline.acpInternalTurns}
            formalReplyTurnIds={timeline.formalReplyTurnIds}
            latestAssistantReplyByTurn={timeline.latestAssistantReplyByTurn}
            acpReplyTurns={timeline.acpReplyTurns}
            attentionMessages={timeline.attention.messages}
            attentionEvents={timeline.attention.events}
            attentionTurns={timeline.attention.turns}
            internalTurns={timeline.attention.internalTurns}
            publicRawEvents={timeline.publicRawEvents}
            rawExecutionDetailTurnIds={timeline.rawExecutionDetailTurnIds}
            acpProjectionByTurn={timeline.acpProjectionByTurn}
            fullACPProjectionByTurn={timeline.fullACPProjectionByTurn}
            summaryACPProjectionByTurn={timeline.summaryACPProjectionByTurn}
            acpTurnByID={timeline.acpTurnByID}
            renderedACPTurnIds={timeline.renderedACPTurnIds}
            turnReplyOwner={timeline.turnReplyOwner}
            continuedMessageIds={timeline.continuedMessageIds}
            sourceFocusId={timeline.sourceFocusId}
            contextBoundaryMessageId={props.contextBoundaryMessageId}
            contextDivider={props.contextDivider}
            activeTurn={props.activeTurn}
            pendingPermissionId={props.pendingPermissionId}
            resolvedPermissionIds={props.resolvedPermissionIds}
            scopedPermissionError={props.scopedPermissionError}
            onPermission={props.onPermission}
            continueAuthorization={props.continueAuthorization}
            renderStructuredQuestion={props.renderStructuredQuestion}
            locateConversationMessage={props.locateConversationMessage}
            messageTimeLabel={props.messageTimeLabel}
            referenceActions={props.referenceActions}
            renderMessageReference={props.renderMessageReference}
            renderUserMessageText={props.renderUserMessageText}
            renderMessageThreads={props.renderMessageThreads}
            scheduleProposals={props.scheduleProposals}
            scheduleProposalsByTurn={props.scheduleProposalsByTurn}
            scheduleProposalController={props.scheduleProposalController}
            decideProposalPending={props.decideProposalPending}
            onRejectScheduleProposal={props.onRejectScheduleProposal}
            respondToQuestionPending={props.respondToQuestionPending}
            respondToQuestionIsError={props.respondToQuestionIsError}
            assistantQuestionDrafts={props.assistantQuestionDrafts}
            onAssistantQuestionDraftChange={props.onAssistantQuestionDraftChange}
            onQuestionResponse={props.onQuestionResponse}
            editingHistoryMessage={props.editingHistoryMessage}
            currentConversationScope={props.currentConversationScope}
            submitEditedHistoryPending={props.submitEditedHistoryPending}
            onChangeEditingHistoryText={props.onChangeEditingHistoryText}
            onUpdateEditingHistory={props.onUpdateEditingHistory}
            onCancelEditingHistory={props.onCancelEditingHistory}
            onSubmitEditedHistory={props.onSubmitEditedHistory}
            renderKeyByMessageId={props.localSync.renderKeyByMessageId}
            outboxByMessageId={props.localSync.outboxByMessageId}
            recoveryPending={props.recoveryPending}
            hasDraft={props.hasDraft}
            recoverableMessageId={props.recoverableMessageId}
            onRetryOutbox={(outboxItem) => void props.localSync.retryOutbox(outboxItem)}
            onCancelOutbox={props.onCancelOutbox}
            onRestoreFailedMessage={props.onRestoreFailedMessage}
            onRetryFailedMessage={props.onRetryFailedMessage}
            dispatchMentionPending={props.dispatchMentionPending}
            submittingMessage={props.submittingMessage}
            onSelectRoleAgentFollowUp={(mention) => {
              props.setSelectedMention(mention);
              window.requestAnimationFrame(() => props.inputRef.current?.focus());
            }}
            onSelectPlatformAssistantFollowUp={(mention) => {
              props.selectMention(mention);
              requestAnimationFrame(() => props.inputRef.current?.focus());
            }}
            onOpenAction={props.onOpenAction}
            onSelectWorkflowTask={props.onSelectWorkflowTask}
            onOpenTask={props.onOpenTask}
            onOpenTaskWorkNode={props.onOpenTaskWorkNode}
            platformResources={props.platformResources}
            onPrepareResourceDependency={props.onPrepareResourceDependency}
            project={props.project}
            executionEnvironment={props.executionEnvironment}
            mainWorkbench={props.mainWorkbench}
            onOpenA2uiThread={props.onOpenA2uiThread}
            onOpenOverviewFromA2ui={props.onOpenOverviewFromA2ui}
            onPlanA2uiFollowUp={(prompt) => {
              props.setInput(prompt);
              requestAnimationFrame(() => props.inputRef.current?.focus());
            }}
            typing={props.typing}
            activeACPMessage={props.activeACPMessage}
            activeMember={props.activeMember}
            activeSpeakerName={props.activeSpeakerName}
            typingState={props.typingState}
            typingLabel={props.typingLabel}
            failedTurn={props.failedTurn}
            failedMember={props.failedMember}
            sendError={props.sendError}
          />
          <MemoChatComposerViewport
            className={cn("min-h-0 shrink overflow-y-auto bg-surface-raised px-4 @min-[640px]/mainchat:px-8", props.assistant && !props.isPageAssistant ? "pt-2 pb-3" : "pt-5 pb-5")}
            planDock={props.planDock}
            composer={props.composer}
          />
        </>
      )}
    </>
  );
}
