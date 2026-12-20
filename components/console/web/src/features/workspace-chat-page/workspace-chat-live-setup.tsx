import { lazy, Suspense, useRef, type ComponentProps, type Dispatch, type MutableRefObject, type RefObject, type SetStateAction } from "react";
import { AgentUserQuestionCard, type AgentUserQuestion } from "../../components/agent-user-question-card";
import { TraceIdButton } from "../../components/trace-id-button";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import { isChatAgentServerUnavailable, isChatSandboxWaking } from "../../lib/agent-conversation-availability";
import { resolveCompactMessageThreadIds } from "../../lib/project-thread-attention";
import { createRequestId } from "../../lib/request-id";
import type { ChatUserQuestion } from "../../api/generated/models";
import type { ProjectMessageThreads } from "../../components/project-message-threads";
import type { ChatProject, ChatProjectThread } from "../../api/chat-projects";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import type {
  ChatConversationDetail,
  ChatConversationMessage,
  ChatConversationTurn,
  DevelopmentEnvironment,
  RoleAgentSession,
  TaskSnapshot,
} from "../../lib/types";
import type { FileReference } from "../../components/session-editor-state";
import type { ChatRuntimeUsage } from "../../lib/chat-runtime-usage";
import {
  resolveWorkspaceChatSetupView,
  WorkspaceChatConversationLoadError,
  WorkspaceChatEnvironmentOnboarding,
  WorkspaceChatLiveTools,
} from "../../features/workspace-chat/workspace-chat-setup-view";
import type { EmbeddedAssistant } from "../../features/workspace-chat/workspace-chat-helpers";
import type { ThreadChatContext } from "../../features/workspace-chat/workspace-chat-thread-shell";
import { useWorkspaceChatNonTextDraftStore } from "../../components/workspace-chat-draft-provider";

const LazyProjectMessageThreads = lazy(() =>
  import("../../components/project-message-threads").then((module) => ({ default: module.ProjectMessageThreads })),
);

type LiveToolsProps = ComponentProps<typeof WorkspaceChatLiveTools>;
type OnboardingProps = ComponentProps<typeof WorkspaceChatEnvironmentOnboarding>;

export function WorkspaceChatSendErrorBanner({
  sendError,
  dispatchError,
  sendErrorMessage,
  canResendError,
  disabled,
  sendPending,
  dispatchPending,
  onResend,
}: {
  sendError: unknown;
  dispatchError: unknown;
  sendErrorMessage: string;
  canResendError: boolean;
  disabled: boolean;
  sendPending: boolean;
  dispatchPending: boolean;
  onResend: () => void;
}) {
  const { t } = useI18n();
  if (!sendError && !dispatchError) return null;
  return (
    <div className="flex items-center justify-between gap-3 rounded-lg bg-destructive-soft px-3 py-2.5 text-xs text-destructive" role="alert">
      <span>
        {sendErrorMessage}
        <TraceIdButton error={sendError ?? dispatchError} inline />
      </span>
      {canResendError && (
        <Button variant="outline" size="sm" disabled={disabled || sendPending || dispatchPending} type="button" onClick={onResend}>
          {t("chat.workspaceChatPage.resend")}
        </Button>
      )}
    </div>
  );
}

export function renderWorkspaceChatMessageThreads({
  projectMainSelected,
  project,
  messageId,
  turnId,
  acpTurnByID,
  allMessages,
  displayMessages,
  turnForMessage,
  pendingA2uiThreadIds,
  threads,
  setInspectorOpen,
  updateThreadPanel,
}: {
  projectMainSelected: boolean;
  project?: ChatProject;
  messageId?: string;
  turnId?: string;
  acpTurnByID: Map<string, ChatConversationTurn>;
  allMessages: ChatConversationMessage[];
  displayMessages: ChatConversationMessage[];
  turnForMessage: Map<string, string>;
  pendingA2uiThreadIds: ReadonlySet<string>;
  threads?: ComponentProps<typeof ProjectMessageThreads>["threads"];
  setInspectorOpen: (open: boolean) => void;
  updateThreadPanel: (updates: Record<string, string | undefined>) => void;
}) {
  if (!projectMainSelected || !project) return null;
  const retrySourceMessageId = !messageId && turnId ? acpTurnByID.get(turnId)?.messageId : undefined;
  const matched = allMessages.filter((message) =>
    messageId
      ? message.id === messageId
      : Boolean(turnId) && (
        message.turnId === turnId
        || (message.role === "user" && Boolean(retrySourceMessageId) && message.id === retrySourceMessageId && turnForMessage.get(message.id) === turnId)
      ),
  );
  const references = matched.flatMap((message) => message.threadReferences ?? []);
  const compactThreadIds = resolveCompactMessageThreadIds(matched, allMessages, displayMessages, project.id, pendingA2uiThreadIds);
  return (
    <Suspense fallback={null}>
      <LazyProjectMessageThreads
        projectId={project.id}
        references={references}
        threads={threads}
        compactThreadIds={compactThreadIds}
        onOpen={(id) => {
          setInspectorOpen(false);
          updateThreadPanel({ panel: undefined, manage: undefined, thread: id, threadView: "chat" });
        }}
      />
    </Suspense>
  );
}

export function renderWorkspaceChatStructuredQuestion({
  id,
  readOnly,
  questionByID,
  historyViewingPast,
  historyEventsIncomplete,
  supersededTurnIds,
  executionDetailSource,
  isAgentSession,
  workspaceDraftStore,
  respondPending,
  deliverPending,
  respondError,
  deliverError,
  structuredQuestionRetryRef,
  onRespond,
  onDeliver,
  t,
}: {
  id: string;
  readOnly: boolean;
  questionByID: Map<string, ChatUserQuestion>;
  historyViewingPast: boolean;
  historyEventsIncomplete: boolean;
  supersededTurnIds: Set<string>;
  executionDetailSource: string;
  isAgentSession: boolean;
  workspaceDraftStore?: ReturnType<typeof useWorkspaceChatNonTextDraftStore>;
  respondPending: boolean;
  deliverPending: boolean;
  respondError: boolean;
  deliverError: boolean;
  structuredQuestionRetryRef: MutableRefObject<Map<string, string>>;
  onRespond: (input: { value: { questionId: string; expectedRevision: number; action: "accept" | "decline" | "cancel"; answers?: Record<string, unknown> }; idempotencyKey: string }) => void;
  onDeliver: (input: { value: { questionId: string; expectedRevision: number }; idempotencyKey: string }) => void;
  t: ReturnType<typeof useI18n>["t"];
}) {
  const value = questionByID.get(id);
  if (!value) return null;
  const locked = readOnly || historyViewingPast || historyEventsIncomplete || Boolean(value.turnId && supersededTurnIds.has(value.turnId));
  const draftKey = JSON.stringify([executionDetailSource, value.id]);
  return (
    <AgentUserQuestionCard
      key={draftKey}
      a2uiScopeKey={isAgentSession ? executionDetailSource : undefined}
      draft={isAgentSession ? workspaceDraftStore?.questionDrafts[draftKey] : undefined}
      onDraftChange={isAgentSession && workspaceDraftStore ? (answers: Record<string, unknown>) => workspaceDraftStore.setQuestionDrafts((current: Record<string, Record<string, unknown>>) => ({ ...current, [draftKey]: answers })) : undefined}
      question={{ id: value.id, revision: value.revision, message: value.message, schema: value.schema, status: value.state, answers: value.answers, source: { turnId: value.turnId, memberId: value.memberId }, wait: { status: value.waitState, reason: value.waitReason }, delivery: { status: value.deliveryState } } as AgentUserQuestion}
      pending={locked || respondPending || deliverPending}
      error={respondError || deliverError ? t("chat.workspaceChatPage.submissionFailedTheDraftHasBeenReserved") : undefined}
      onRespond={(input) => {
        if (locked) return;
        const signature = JSON.stringify({ operation: "respond", input });
        const idempotencyKey = structuredQuestionRetryRef.current.get(signature) ?? createRequestId();
        structuredQuestionRetryRef.current.set(signature, idempotencyKey);
        onRespond({ value: input, idempotencyKey });
      }}
      onDeliver={locked ? undefined : (input) => {
        const signature = JSON.stringify({ operation: "deliver", input });
        const idempotencyKey = structuredQuestionRetryRef.current.get(signature) ?? createRequestId();
        structuredQuestionRetryRef.current.set(signature, idempotencyKey);
        onDeliver({ value: input, idempotencyKey });
      }}
    />
  );
}

export function useWorkspaceChatLiveSetup(props: {
  userId: string;
  identityIsError: boolean;
  onRetryIdentity: () => void;
  workspaceId: string;
  assistantRuntimeScope: string;
  assistant?: EmbeddedAssistant;
  isPageAssistant: boolean;
  isAgentSession: boolean;
  projectMainSelected: boolean;
  projectId: string;
  project?: ChatProject;
  threadChat?: ThreadChatContext;
  conversationId: string;
  conversationData?: ChatConversationDetail;
  conversationPending: boolean;
  conversationIsError: boolean;
  conversationError: unknown;
  conversationNotFound: boolean;
  conversationConfirmed: boolean;
  newDiscussion: boolean;
  onRefetchConversation: () => void;
  mainConversationFetching: boolean;
  mainConversationHasData: boolean;
  mainConversationError: boolean;
  onRetryMainConversation: () => void;
  executionEnvironment: ExecutionEnvironment;
  executionEnvironmentScope: string;
  cloudChatAccessible: boolean;
  cloudEnvironmentReady: boolean;
  cloudState: OnboardingProps["cloudState"];
  activeMachine?: DevelopmentEnvironment;
  runtimeId: string;
  runtimes?: OnboardingProps["runtimes"];
  onRuntimeChange?: (runtimeId: string) => void;
  onRetryModels: () => Promise<unknown>;
  wakeHistoryPending: boolean;
  onWakeMachine: (machineId: string) => void;
  preparationData?: { state: string; resources: Array<{ kind: string; state: string }> };
  preparationReadyForDisplay: boolean;
  preparationIsError: boolean;
  preparationIsFetchedAfterMount: boolean;
  preparationIsPending: boolean;
  preparationIsFetching: boolean;
  preparationRechecking: boolean;
  pendingFirstPreparation?: { scope: string; conversationId: string; kind: "send" | "mention" };
  setPendingFirstPreparation: Dispatch<SetStateAction<{ scope: string; conversationId: string; kind: "send" | "mention" } | undefined>>;
  justPreparedConversationRef: MutableRefObject<string>;
  conversationScopeRef: MutableRefObject<string>;
  sendMessageIsError: boolean;
  dispatchMentionIsError: boolean;
  retryRequestRef: RefObject<{ scope?: string } | null>;
  mentionRetryRef: RefObject<{ scope?: string } | null>;
  firstResumeRef: MutableRefObject<boolean>;
  onRetrySend: (req: never) => void;
  onRetryMention: (req: never) => void;
  conversationTasks: TaskSnapshot[];
  sessions: RoleAgentSession[];
  messages: ChatConversationMessage[];
  companionRepositoryAccess: LiveToolsProps["companionRepositoryAccess"];
  isCompanionEnvironment: boolean;
  liveOpen: boolean;
  setLiveOpen: (open: boolean) => void;
  liveTriggerRef: RefObject<HTMLButtonElement | null>;
  chatHeaderToolsRef: RefObject<HTMLDivElement | null>;
  conversationPaneRef: RefObject<HTMLDivElement | null>;
  attachmentInputRef: RefObject<HTMLInputElement | null>;
  sessionToolReturnRef: MutableRefObject<HTMLElement | null>;
  workspaceReturnRef: MutableRefObject<HTMLElement | null>;
  runningCount: number;
  liveCount: number;
  liveRunning: boolean;
  activeTasks: TaskSnapshot[];
  liveMembers: LiveToolsProps["liveMembers"];
  runtimeUsage?: ChatRuntimeUsage;
  tasksOpen: boolean;
  setTasksOpen: (open: boolean) => void;
  onFinishSessionToolHandoff: (event: Event) => void;
  onOpenToolFromLive: (openTool: () => void) => void;
  onOpenChanges: () => void;
  onRevealFileReference: (source: FileReference) => void;
  onOpenInspector: LiveToolsProps["onOpenInspector"];
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  const {
    userId, identityIsError, onRetryIdentity, workspaceId, assistantRuntimeScope, assistant, isPageAssistant,
    isAgentSession, projectMainSelected, projectId, project, threadChat, conversationId, conversationData,
    conversationPending, conversationIsError, conversationError, conversationNotFound, conversationConfirmed,
    newDiscussion, onRefetchConversation, mainConversationFetching, mainConversationHasData, mainConversationError,
    onRetryMainConversation, executionEnvironment, executionEnvironmentScope, cloudChatAccessible, cloudEnvironmentReady,
    cloudState, activeMachine, runtimeId, runtimes, onRuntimeChange, onRetryModels, wakeHistoryPending, onWakeMachine,
    preparationData, preparationReadyForDisplay, preparationIsError, preparationIsFetchedAfterMount, preparationIsPending,
    preparationIsFetching, preparationRechecking, pendingFirstPreparation, setPendingFirstPreparation,
    justPreparedConversationRef, conversationScopeRef, sendMessageIsError, dispatchMentionIsError, retryRequestRef,
    mentionRetryRef, firstResumeRef, onRetrySend, onRetryMention, conversationTasks, sessions, messages,
    companionRepositoryAccess, isCompanionEnvironment, liveOpen, setLiveOpen, liveTriggerRef, chatHeaderToolsRef,
    conversationPaneRef, attachmentInputRef, sessionToolReturnRef, workspaceReturnRef, runningCount, liveCount,
    liveRunning, activeTasks, liveMembers, runtimeUsage, tasksOpen, setTasksOpen, onFinishSessionToolHandoff,
    onOpenToolFromLive, onOpenChanges, onRevealFileReference, onOpenInspector, onNavigate,
  } = props;

  const environmentOnboarding = (
    <WorkspaceChatEnvironmentOnboarding
      userId={userId}
      workspaceId={workspaceId}
      environment={activeMachine}
      cloudState={cloudState}
      runtimeId={runtimeId}
      runtimes={runtimes}
      onRuntimeChange={onRuntimeChange}
      onRetryModels={onRetryModels}
    />
  );
  const conversationLive = (
    <WorkspaceChatLiveTools
      workspaceId={workspaceId}
      assistantRuntimeScope={assistantRuntimeScope}
      assistant={assistant}
      isPageAssistant={isPageAssistant}
      isAgentSession={isAgentSession}
      projectMainSelected={projectMainSelected}
      project={project}
      threadChat={threadChat as ThreadChatContext & { thread: ChatProjectThread }}
      conversationTasks={conversationTasks}
      conversationData={conversationData}
      sessions={sessions}
      messages={messages}
      companionRepositoryAccess={companionRepositoryAccess}
      isCompanionEnvironment={isCompanionEnvironment}
      liveOpen={liveOpen}
      setLiveOpen={setLiveOpen}
      liveTriggerRef={liveTriggerRef}
      chatHeaderToolsRef={chatHeaderToolsRef}
      conversationPaneRef={conversationPaneRef}
      runningCount={runningCount}
      liveCount={liveCount}
      liveRunning={liveRunning}
      activeTasks={activeTasks}
      liveMembers={liveMembers}
      runtimeUsage={runtimeUsage}
      tasksOpen={tasksOpen}
      setTasksOpen={setTasksOpen}
      onFinishSessionToolHandoff={onFinishSessionToolHandoff}
      onOpenToolFromLive={onOpenToolFromLive}
      onOpenChanges={onOpenChanges}
      onAddSource={() => { setLiveOpen(false); attachmentInputRef.current?.click(); }}
      onOpenSource={(source) => { workspaceReturnRef.current = sessionToolReturnRef.current; sessionToolReturnRef.current = null; onRevealFileReference(source); }}
      onOpenInspector={onOpenInspector}
      onNavigate={onNavigate}
    />
  );
  const resolvingProjectMain = Boolean(!assistant && !threadChat && project && !conversationId && !newDiscussion);
  const conversationWaking = Boolean(
    conversationId && conversationIsError && (
      isChatSandboxWaking(conversationError)
      || (!assistant && isAgentSession && executionEnvironment.kind === "cloud" && (cloudState === "starting" || wakeHistoryPending))
    ),
  );
  const conversationColdStopped = Boolean(
    !conversationWaking && !assistant && isAgentSession && executionEnvironment.kind === "cloud"
    && cloudState === "stopped" && activeMachine?.id && isChatAgentServerUnavailable(conversationError),
  );
  const conversationLoadError = (
    <WorkspaceChatConversationLoadError
      conversationWaking={conversationWaking}
      conversationColdStopped={conversationColdStopped}
      isAgentSession={isAgentSession}
      conversationError={conversationError}
      onWakeMachine={() => { if (activeMachine?.id) onWakeMachine(activeMachine.id); }}
      onRefetchConversation={onRefetchConversation}
    />
  );
  const conversationColdEmptyFallback = Boolean(conversationId && conversationIsError && (conversationColdStopped || conversationWaking));
  const coldDisplayedScopeRef = useRef("");
  if (!assistant && isAgentSession && executionEnvironment.kind === "cloud" && (cloudState === "stopped" || cloudState === "starting") && conversationId && (conversationData?.messages.length ?? 0) > 0) {
    coldDisplayedScopeRef.current = conversationScopeRef.current;
  } else if (coldDisplayedScopeRef.current && coldDisplayedScopeRef.current !== conversationScopeRef.current) {
    coldDisplayedScopeRef.current = "";
  }
  const coldHandoffPreparing = Boolean(
    preparationData?.state === "preparing"
    && preparationData.resources.length > 0
    && preparationData.resources.every((resource) => resource.kind !== "repository" && resource.state !== "failed"),
  );
  const suppressInitialPreparationOverlay = Boolean(
    (conversationId && justPreparedConversationRef.current === conversationId && !preparationIsError && (!preparationIsFetchedAfterMount || (preparationIsFetching && preparationData?.state === "ready")))
    || (coldDisplayedScopeRef.current === conversationScopeRef.current && (conversationData?.messages.length ?? 0) > 0 && !preparationIsError && ((!preparationIsFetchedAfterMount && preparationIsPending) || coldHandoffPreparing)),
  );
  const conversationSetup = resolveWorkspaceChatSetupView({
    cloudChatAccessible,
    conversationId,
    conversationPending,
    conversationHasData: Boolean(conversationData),
    conversationIsError,
    conversationNotFound,
    threadChat,
    conversationColdEmptyFallback,
    conversationLoadError,
    resolvingProjectMain,
    mainConversationFetching,
    mainConversationHasData: Boolean(mainConversationHasData),
    mainConversationError,
    onRetryMainConversation,
    isAgentSession,
    identityIsError,
    onRetryIdentity,
    cloudEnvironmentReady,
    pendingFirstPreparation,
    currentScope: conversationScopeRef.current,
    sendMessageIsError,
    dispatchMentionIsError,
    onRetryFirstPreparation: () => {
      if (!pendingFirstPreparation) return;
      const kind = pendingFirstPreparation.kind;
      const sendRetry = retryRequestRef.current;
      const mentionRetry = mentionRetryRef.current;
      if (!firstResumeRef.current && ((kind === "send" && sendMessageIsError && sendRetry?.scope === conversationScopeRef.current) || (kind === "mention" && dispatchMentionIsError && mentionRetry?.scope === conversationScopeRef.current))) {
        firstResumeRef.current = true;
        setPendingFirstPreparation(undefined);
        if (kind === "send") onRetrySend(sendRetry as never);
        else onRetryMention(mentionRetry as never);
      }
    },
    conversationConfirmed,
    preparationReadyForDisplay,
    suppressInitialPreparationOverlay,
    preparationRechecking,
    userId,
    workspaceId,
    executionEnvironmentScope,
    projectId,
  }, t);
  const displayedConversationScope = useRef("");
  if (cloudChatAccessible && !conversationSetup) displayedConversationScope.current = assistantRuntimeScope;
  const keepPreparationDraft = preparationRechecking && !identityIsError && pendingFirstPreparation?.scope !== conversationScopeRef.current;
  return {
    environmentOnboarding,
    conversationLive,
    conversationSetup,
    conversationLoadError,
    conversationColdEmptyFallback,
    displayedConversationScope,
    keepPreparationDraft,
  };
}
