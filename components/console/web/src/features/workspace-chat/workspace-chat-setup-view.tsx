import { lazy, Suspense, type ReactNode, type RefObject } from "react";
import type { ChatProject, ChatProjectThread } from "../../api/chat-projects";
import { ChatConversationState } from "../../components/chat-conversation-state";
import { ChatFileNavigation, ChatImagePreview } from "../../components/chat-file-navigation";
import { ChatLivePanel as LivePanel } from "../../components/chat-live-panel";
import { ChatWorkspaceLayout } from "../../components/chat-workspace-layout";
import { PlatformResourcePanel } from "../../components/platform-resource-workspace";
import { PageState } from "../../components/product/page";
import type { FileReference } from "../../components/session-editor-state";
import { SessionPreparation } from "../../components/session-preparation";
import { ThreadRuntimeSummary } from "../../components/thread-runtime-summary";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import type { usePlatformResourceDrafts } from "../../components/use-platform-resource-drafts";
import { agentConversationAvailability } from "../../lib/agent-conversation-availability";
import type { ChatConversationDetail, DevelopmentEnvironment, RoleAgentSession, TaskSnapshot } from "../../lib/types";
import { cn } from "../../lib/utils";
import type { SessionInspectorTab } from "./agent-session-inspector";
import type { EmbeddedAssistant } from "./workspace-chat-helpers";
import type { ThreadChatContext } from "./workspace-chat-thread-shell";

const LazyChatThreadWorkspace = lazy(() =>
  import("../../components/chat-thread-workspace").then((module) => ({ default: module.ChatThreadWorkspace })),
);
const LazyCompanionLocalWorkspace = lazy(() =>
  import("../../components/companion-local-workspace").then((module) => ({
    default: module.CompanionLocalWorkspace,
  })),
);
const LazyAgentEnvironmentOnboarding = lazy(() =>
  import("../../components/agent-environment-onboarding").then((module) => ({
    default: module.AgentEnvironmentOnboarding,
  })),
);

export function WorkspaceChatEnvironmentOnboarding({
  userId,
  workspaceId,
  environment,
  cloudState,
  runtimeId,
  runtimes,
  onRuntimeChange,
  onRetryModels,
}: {
  userId: string;
  workspaceId: string;
  environment?: DevelopmentEnvironment;
  cloudState: Parameters<typeof LazyAgentEnvironmentOnboarding>[0]["state"];
  runtimeId: string;
  runtimes: Parameters<typeof LazyAgentEnvironmentOnboarding>[0]["runtimes"];
  onRuntimeChange?: (id: string) => void;
  onRetryModels: () => Promise<unknown>;
}) {
  return (
    <Suspense fallback={null}>
      <LazyAgentEnvironmentOnboarding
        key={userId || "pending-identity"}
        userId={userId}
        workspaceId={workspaceId}
        environment={environment}
        state={cloudState}
        runtimeId={runtimeId}
        runtimes={runtimes}
        onRuntimeChange={onRuntimeChange}
        onRetryModels={onRetryModels}
      />
    </Suspense>
  );
}

export function WorkspaceChatConversationLoadError({
  conversationWaking,
  conversationColdStopped,
  isAgentSession,
  conversationError,
  onWakeMachine,
  onRefetchConversation,
}: {
  conversationWaking: boolean;
  conversationColdStopped: boolean;
  isAgentSession: boolean;
  conversationError: unknown;
  onWakeMachine?: () => void;
  onRefetchConversation: () => void;
}) {
  const { t } = useI18n();
  if (conversationWaking) {
    return (
      <ChatConversationState
        avatarIdentity="agent"
        title={t("chat.sandboxWaking.title")}
        description={t("chat.sandboxWaking.description")}
      />
    );
  }
  if (conversationColdStopped) {
    return (
      <ChatConversationState
        avatarIdentity="agent"
        title={t("chat.sandboxWaking.stoppedTitle")}
        description={t("chat.sandboxWaking.stoppedDescription")}
        actionLabel={t("chat.sandboxWaking.wakeAndLoad")}
        onAction={onWakeMachine}
      />
    );
  }
  return (
    <ChatConversationState
      avatarIdentity={isAgentSession ? "agent" : "assistant"}
      title={agentConversationAvailability(conversationError, undefined, t)?.title ?? t("chat.workspaceChatPage.unableToLoadSession")}
      description={agentConversationAvailability(conversationError, undefined, t)?.description ?? t("chat.workspaceChatPage.connectionOrPermissionVerificationFailedPleaseTry")}
      actionLabel={t("chat.workspaceChatPage.reload")}
      onAction={onRefetchConversation}
    />
  );
}

export type WorkspaceChatSetupFallbackInput = {
  cloudChatAccessible: boolean;
  conversationId: string;
  conversationPending: boolean;
  conversationHasData: boolean;
  conversationIsError: boolean;
  conversationNotFound: boolean;
  threadChat?: ThreadChatContext;
  conversationColdEmptyFallback: boolean;
  conversationLoadError: ReactNode;
  resolvingProjectMain: boolean;
  mainConversationFetching: boolean;
  mainConversationHasData: boolean;
  mainConversationError: boolean;
  onRetryMainConversation: () => void;
  isAgentSession: boolean;
  identityIsError: boolean;
  onRetryIdentity: () => void;
  cloudEnvironmentReady: boolean;
  pendingFirstPreparation?: { kind: "send" | "mention"; scope: string; conversationId: string };
  currentScope: string;
  sendMessageIsError: boolean;
  dispatchMentionIsError: boolean;
  onRetryFirstPreparation?: () => void;
  conversationConfirmed: boolean;
  preparationReadyForDisplay: boolean;
  suppressInitialPreparationOverlay: boolean;
  preparationRechecking: boolean;
  userId: string;
  workspaceId: string;
  executionEnvironmentScope: string;
  projectId: string;
};

export function resolveWorkspaceChatSetupView(
  input: WorkspaceChatSetupFallbackInput,
  t: ReturnType<typeof useI18n>["t"],
): ReactNode {
  const {
    cloudChatAccessible,
    conversationId,
    conversationPending,
    conversationHasData,
    conversationIsError,
    conversationNotFound,
    threadChat,
    conversationColdEmptyFallback,
    conversationLoadError,
    resolvingProjectMain,
    mainConversationFetching,
    mainConversationHasData,
    mainConversationError,
    onRetryMainConversation,
    isAgentSession,
    identityIsError,
    onRetryIdentity,
    cloudEnvironmentReady,
    pendingFirstPreparation,
    currentScope,
    preparationReadyForDisplay,
    suppressInitialPreparationOverlay,
    preparationRechecking,
    userId,
    workspaceId,
    executionEnvironmentScope,
    projectId,
    conversationConfirmed,
  } = input;

  if (cloudChatAccessible && conversationId && ((conversationPending && !conversationHasData) || (conversationNotFound && !threadChat))) {
    return (
      <ChatConversationState
        avatarIdentity={isAgentSession ? "agent" : "assistant"}
        title={t("chat.workspaceChatPage.loadingSession")}
        description={t("chat.workspaceChatPage.synchronizingMessagesAndAgentRunningStatus")}
      />
    );
  }
  if (conversationId && conversationIsError && !conversationColdEmptyFallback) return conversationLoadError;
  if (resolvingProjectMain && (mainConversationFetching || mainConversationHasData)) {
    return <PageState kind="loading" title={t("chat.threadWorkspace.loadingMain")} />;
  }
  if (resolvingProjectMain && mainConversationError) {
    return (
      <PageState
        kind="error"
        title={t("chat.threadWorkspace.mainFailed")}
        action={<Button variant="outline" onClick={onRetryMainConversation}>{t("chat.threadWorkspace.retry")}</Button>}
      />
    );
  }
  if (cloudChatAccessible && isAgentSession && identityIsError && (conversationId || pendingFirstPreparation)) {
    return (
      <PageState
        kind="error"
        title={t("chat.preparation.readFailed")}
        action={<Button variant="outline" onClick={onRetryIdentity}>{t("chat.preparation.retryStatus")}</Button>}
      />
    );
  }
  if (cloudEnvironmentReady && isAgentSession && pendingFirstPreparation?.scope === currentScope) {
    const failed = pendingFirstPreparation.kind === "send" ? input.sendMessageIsError : input.dispatchMentionIsError;
    return (
      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-y-auto">
        <SessionPreparation
          userId={userId}
          workspaceId={workspaceId}
          conversationId={pendingFirstPreparation.conversationId}
          environmentKey={executionEnvironmentScope}
          projectId={projectId || undefined}
          onReady={failed && input.onRetryFirstPreparation ? input.onRetryFirstPreparation : undefined}
        />
      </div>
    );
  }
  if (cloudEnvironmentReady && isAgentSession && conversationConfirmed && conversationId && !preparationReadyForDisplay && !suppressInitialPreparationOverlay) {
    return (
      <div className={cn("flex min-h-0 min-w-0 flex-1 flex-col overflow-y-auto", preparationRechecking && "max-h-80 flex-none")}>
        <SessionPreparation
          userId={userId}
          workspaceId={workspaceId}
          conversationId={conversationId}
          environmentKey={executionEnvironmentScope}
          projectId={projectId || undefined}
        />
      </div>
    );
  }
  return null;
}

export function WorkspaceChatLiveTools({
  workspaceId,
  assistantRuntimeScope,
  assistant,
  isPageAssistant,
  isAgentSession,
  projectMainSelected,
  project,
  threadChat,
  conversationTasks,
  conversationData,
  sessions,
  messages,
  companionRepositoryAccess,
  isCompanionEnvironment,
  liveOpen,
  setLiveOpen,
  liveTriggerRef,
  chatHeaderToolsRef,
  conversationPaneRef,
  runningCount,
  liveCount,
  liveRunning,
  activeTasks,
  liveMembers,
  runtimeUsage,
  tasksOpen,
  setTasksOpen,
  onFinishSessionToolHandoff,
  onOpenToolFromLive,
  onOpenChanges,
  onAddSource,
  onOpenSource,
  onOpenInspector,
  onNavigate,
}: {
  workspaceId: string;
  assistantRuntimeScope: string;
  assistant?: EmbeddedAssistant;
  isPageAssistant: boolean;
  isAgentSession: boolean;
  projectMainSelected: boolean;
  project?: ChatProject;
  threadChat?: ThreadChatContext;
  conversationTasks: TaskSnapshot[];
  conversationData?: ChatConversationDetail;
  sessions: RoleAgentSession[];
  messages: ChatConversationDetail["messages"];
  companionRepositoryAccess: Parameters<typeof ThreadRuntimeSummary>[0]["repositoryAccess"];
  isCompanionEnvironment: boolean;
  liveOpen: boolean;
  setLiveOpen: (open: boolean) => void;
  liveTriggerRef: RefObject<HTMLButtonElement | null>;
  chatHeaderToolsRef: RefObject<HTMLDivElement | null>;
  conversationPaneRef: RefObject<HTMLDivElement | null>;
  runningCount: number;
  liveCount: number;
  liveRunning: boolean;
  activeTasks: TaskSnapshot[];
  liveMembers: Parameters<typeof LivePanel>[0]["members"];
  runtimeUsage: Parameters<typeof LivePanel>[0]["usage"];
  tasksOpen: boolean;
  setTasksOpen: (open: boolean) => void;
  onFinishSessionToolHandoff: (event: Event) => void;
  onOpenToolFromLive: (openTool: () => void) => void;
  onOpenChanges: () => void;
  onAddSource: () => void;
  onOpenSource: NonNullable<Parameters<typeof ThreadRuntimeSummary>[0]["onOpenSource"]>;
  onOpenInspector: (tab: Exclude<SessionInspectorTab, "files">) => void;
  onNavigate: (path: string) => void;
}) {
  const { t } = useI18n();
  if (!isAgentSession || projectMainSelected) return null;

  return (
    <LivePanel
      key={`live:${assistantRuntimeScope}`}
      open={liveOpen}
      autoReveal={!threadChat}
      onOpenChange={setLiveOpen}
      onCloseAutoFocus={onFinishSessionToolHandoff}
      triggerRef={liveTriggerRef}
      anchorRef={!threadChat && !(assistant && !isPageAssistant) ? chatHeaderToolsRef : undefined}
      hostContainerRef={!threadChat ? conversationPaneRef : undefined}
      count={threadChat ? runningCount : liveCount}
      triggerAriaLabel={threadChat ? t("chat.workspaceChatPage.runLive") : undefined}
      title={threadChat ? project?.name ?? threadChat.thread.title : undefined}
      running={threadChat ? (conversationData?.turns ?? []).some((turn) => turn.status === "running" || turn.status === "queued") : liveRunning}
      overviewBody={
        threadChat ? (
          <ThreadRuntimeSummary
            thread={threadChat.thread}
            tasks={conversationTasks}
            sessions={sessions}
            messages={messages}
            repositoryAccess={companionRepositoryAccess}
            changesPollInterval={isCompanionEnvironment ? false : undefined}
            onOpenChanges={() => onOpenToolFromLive(onOpenChanges)}
            onAddSource={onAddSource}
            onOpenSource={(source) => onOpenToolFromLive(() => onOpenSource(source))}
            onInspector={(tab) => onOpenToolFromLive(() => onOpenInspector(tab))}
            onNavigate={(path) => {
              setLiveOpen(false);
              onNavigate(path);
            }}
          />
        ) : undefined
      }
      tasks={activeTasks}
      turns={conversationData?.turns ?? []}
      members={liveMembers}
      usage={runtimeUsage}
      tasksOpen={tasksOpen}
      onTasksToggle={setTasksOpen}
      onNavigate={(path) => {
        setLiveOpen(false);
        onNavigate(path);
      }}
    />
  );
}

export function WorkspaceChatThreadWorkspaceView({
  openReplyFile,
  chatImagePreviewValue,
  renderWorkspace,
  resourcePanelOpen,
  workspaceLayout,
  setWorkspaceLayout,
  platformResources,
  workspaceId,
  prepareResourceFollowup,
  thread,
  chat,
  onBack,
  onReference,
  revealReference,
}: {
  openReplyFile: Parameters<typeof ChatFileNavigation.Provider>[0]["value"];
  chatImagePreviewValue: Parameters<typeof ChatImagePreview.Provider>[0]["value"];
  renderWorkspace: (content: ReactNode) => ReactNode;
  resourcePanelOpen: boolean;
  workspaceLayout: Parameters<typeof ChatWorkspaceLayout>[0]["layout"];
  setWorkspaceLayout: Parameters<typeof ChatWorkspaceLayout>[0]["onLayoutChange"];
  platformResources: ReturnType<typeof usePlatformResourceDrafts>;
  workspaceId: string;
  prepareResourceFollowup: Parameters<typeof PlatformResourcePanel>[0]["onRegenerate"];
  thread: ChatProjectThread;
  chat: ReactNode;
  onBack: () => void;
  onReference: (ref: FileReference) => void;
  revealReference?: FileReference & { nonce: number };
}) {
  const { t } = useI18n();
  const workspace = (
    <Suspense fallback={<PageState kind="loading" title={t("chat.threadWorkspace.loadingMain")} />}>
      <LazyChatThreadWorkspace thread={thread} chat={chat} onBack={onBack} onReference={onReference} revealReference={revealReference} />
    </Suspense>
  );
  return (
    <ChatFileNavigation.Provider value={openReplyFile}>
      <ChatImagePreview.Provider value={chatImagePreviewValue}>
        {renderWorkspace(
          resourcePanelOpen ? (
            <ChatWorkspaceLayout
              layout={workspaceLayout}
              onLayoutChange={setWorkspaceLayout}
              defaultMainPercent={70}
              minMainPixels={360}
              minInspectorPixels={360}
              inspectorOpen
              inspector={<PlatformResourcePanel controller={platformResources} workspaceId={workspaceId} onRegenerate={prepareResourceFollowup} />}
              main={workspace}
            />
          ) : (
            workspace
          ),
        )}
      </ChatImagePreview.Provider>
    </ChatFileNavigation.Provider>
  );
}

export function WorkspaceChatCompanionWorkbenchView({
  workspaceId,
  conversationId,
  turnRunning,
  readOnly,
  revealReference,
  revealChanges,
  onReference,
  onClose,
}: {
  workspaceId: string;
  conversationId: string;
  turnRunning: boolean;
  readOnly: boolean;
  revealReference?: FileReference & { nonce: number };
  revealChanges?: number;
  onReference?: (ref: FileReference) => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  return (
    <Suspense fallback={<PageState kind="loading" title={t("skybot.localConnector.loadingStatus")} />}>
      <LazyCompanionLocalWorkspace
        fullscreen
        workspaceId={workspaceId}
        conversationId={conversationId}
        active
        turnRunning={turnRunning}
        readOnly={readOnly}
        revealReference={revealReference}
        revealChanges={revealChanges}
        onReference={onReference}
        onClose={onClose}
      />
    </Suspense>
  );
}

