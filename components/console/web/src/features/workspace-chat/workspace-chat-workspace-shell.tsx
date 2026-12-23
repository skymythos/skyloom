import { lazy, Suspense, type MutableRefObject, type ReactNode, type RefObject } from "react";
import { Columns2, Maximize2 } from "lucide-react";
import type { NavigateFunction } from "react-router-dom";
import type { ChatProject, ChatProjectThread } from "../../api/chat-projects";
import { ChatFileNavigation, ChatImagePreview } from "../../components/chat-file-navigation";
import { ChatWorkspaceLayout, WorkspaceDockHandle } from "../../components/chat-workspace-layout";
import { ChatWorkflowPanel } from "../../components/chat-workflow-panel";
import { PlatformResourcePanel } from "../../components/platform-resource-workspace";
import type { ThreadDetailView } from "../../components/project-thread-detail";
import type { SidecarChatSource } from "../../components/sidecar-chat";
import type { SkybotScheduleProposalController } from "../../components/skybot-schedule-proposal-card";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import type { usePlatformResourceDrafts } from "../../components/use-platform-resource-drafts";
import type { useChatModelChoice } from "../../components/chat-model-picker";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import type {
  ChatActionProposal,
  ChatConversationDetail,
  ChatRepositoryBinding,
  DevelopmentEnvironment,
  RoleAgentExecutionBinding,
  RoleAgentRecommendation,
  RoleAgentSession,
  TaskSnapshot,
} from "../../lib/types";
import { AgentSessionInspector, type SessionInspectorTab } from "./agent-session-inspector";
import type { CollaborationStartRequest } from "./use-role-agent-collaboration";
import { latestTurn } from "./workspace-chat-helpers";
import {
  parseThreadDetailView,
  WorkspaceChatModals,
  type ThreadChatContext,
} from "./workspace-chat-thread-shell";

const ChatContextInspector = lazy(() =>
  import("../../components/chat-context-inspector").then((module) => ({
    default: module.ChatContextInspector,
  })),
);
const ProjectIDEWorkspace = lazy(() =>
  import("../../components/project-ide-workspace").then((module) => ({
    default: module.ProjectIDEWorkspace,
  })),
);
const LazyCompanionLocalWorkspace = lazy(() =>
  import("../../components/companion-local-workspace").then((module) => ({
    default: module.CompanionLocalWorkspace,
  })),
);
const SidecarChat = lazy(() =>
  import("../../components/sidecar-chat").then((module) => ({
    default: module.SidecarChat,
  })),
);
const LazyGitRepositoriesSummary = lazy(() =>
  import("../../components/git-repositories-editor").then((module) => ({
    default: module.GitRepositoriesSummary,
  })),
);
const ProjectConversationWorkspace = lazy(() =>
  import("../../components/project-conversation-workspace").then((module) => ({
    default: module.ProjectConversationWorkspace,
  })),
);

export type WorkspaceChatWorkspaceShellProps = {
  openReplyFile: Parameters<typeof ChatFileNavigation.Provider>[0]["value"];
  chatImagePreviewValue: Parameters<typeof ChatImagePreview.Provider>[0]["value"];
  renderWorkspace: (content: ReactNode) => ReactNode;
  paneRef: RefObject<HTMLDivElement | null>;
  threadChat?: ThreadChatContext;
  workspaceId: string;
  executionEnvironmentScope: string;
  executionEnvironment: ExecutionEnvironment;
  userId?: string;
  identitySuccess: boolean;
  conversationId: string;
  projectId: string;
  project?: ChatProject;
  projectMainSelected: boolean;
  searchParams: URLSearchParams;
  threadsPanelOpen: boolean;
  overviewFocus?: Parameters<typeof ProjectConversationWorkspace>[0]["overviewFocus"];
  updateThreadPanel: (patch: Record<string, string | undefined>, replace?: boolean) => void;
  openThreadsPanel: () => void;
  closeThreadPanel: () => void;
  navigate: NavigateFunction;
  renderThreadChat: (
    target: ChatProjectThread,
    header: Parameters<Parameters<typeof ProjectConversationWorkspace>[0]["renderChat"]>[1],
    info: Parameters<Parameters<typeof ProjectConversationWorkspace>[0]["renderChat"]>[2],
    workspace: boolean,
    onWorkspaceChange: (open: boolean) => void,
  ) => ReactNode;
  workspaceLayout: Parameters<typeof ChatWorkspaceLayout>[0]["layout"];
  setWorkspaceLayout: Parameters<typeof ChatWorkspaceLayout>[0]["onLayoutChange"];
  overlayTools: boolean;
  filesPanelOpen: boolean;
  resourcePanelOpen: boolean;
  workspacePanelId: string;
  isCompanionEnvironment: boolean;
  repositoryBindings: ChatRepositoryBinding[];
  isAgentSession: boolean;
  workspaceMounted: boolean;
  activeTurn?: { id: string; status: string };
  threadReadOnly: boolean;
  revealReference?: Parameters<typeof ProjectIDEWorkspace>[0]["revealReference"];
  revealChanges?: number;
  attachReference: Parameters<typeof ProjectIDEWorkspace>[0]["onReference"];
  closeWorkspace: () => void;
  filesExpanded: boolean;
  metadataKey: string;
  setWorkspacePanel: React.Dispatch<React.SetStateAction<{ scope: string; open: boolean; mounted: boolean; expandedFor?: string }>>;
  activeMachine?: DevelopmentEnvironment;
  fileScope: Parameters<typeof ProjectIDEWorkspace>[0]["initialScope"];
  cloudEnvironmentReady: boolean;
  preparationVerifiedReady: boolean;
  platformResources: ReturnType<typeof usePlatformResourceDrafts>;
  prepareResourceFollowup: Parameters<typeof PlatformResourcePanel>[0]["onRegenerate"];
  renderConversationPane: (sessionInspector?: ReactNode) => ReactNode;
  inspectorOpen: boolean;
  setInspectorOpen: (open: boolean) => void;
  threadWorkspaceOpen: boolean;
  inspectorTab: Exclude<SessionInspectorTab, "files">;
  conversationData?: ChatConversationDetail;
  conversationLoading: boolean;
  conversationFailed: boolean;
  proposals: ChatActionProposal[];
  tasksData?: TaskSnapshot[];
  tasksLoading: boolean;
  tasksFailed: boolean;
  decideProposalPending: boolean;
  proposalDecisionErrorId?: string;
  onDecideProposal: (proposal: ChatActionProposal, decision: "approve" | "reject") => void;
  onRetryConversation: () => void;
  onRetryTasks: () => void;
  selectedWorkflowTaskId?: string;
  onSelectWorkflowTaskId: (id: string) => void;
  runtimeId: string;
  onSetInput: (text: string) => void;
  modelChoice: ReturnType<typeof useChatModelChoice>;
  roleBindings: Record<string, RoleAgentExecutionBinding | undefined>;
  onChangeRoleBindings: (id: string, value: RoleAgentExecutionBinding | undefined) => void;
  roleActionError?: string;
  roleAgentsData?: Parameters<typeof AgentSessionInspector>[0]["roleState"];
  roleAgentsPending: boolean;
  roleAgentsError: boolean;
  roleDeciding: boolean;
  roleLeaving: boolean;
  onRetryRoles: () => void;
  roleConfigurations: Parameters<typeof AgentSessionInspector>[0]["configurations"];
  onChangeRoleConfiguration: (id: string, value: Parameters<typeof AgentSessionInspector>[0]["configurations"][string]) => void;
  onDecideAgent: (
    recommendation: RoleAgentRecommendation,
    decision: "confirmed" | "dismissed",
    artifactConfiguration?: Parameters<typeof AgentSessionInspector>[0]["configurations"][string],
    executionBinding?: RoleAgentExecutionBinding | undefined,
  ) => void;
  onConfirmAllAgents: Parameters<typeof AgentSessionInspector>[0]["onConfirmAll"];
  currentCollaborationStart?: CollaborationStartRequest;
  continueCollaborationError: boolean;
  onRetryCollaborationStart: () => void;
  onLeaveAgent: (session: RoleAgentSession) => void;
  activeSidecar?: SidecarChatSource;
  cloudChatAccessible: boolean;
  closeSidecar: () => void;
  projectSettingsTab: Parameters<typeof WorkspaceChatModals>[0]["projectSettingsTab"];
  setProjectSettingsTab: Parameters<typeof WorkspaceChatModals>[0]["setProjectSettingsTab"];
  assistant?: boolean;
  repositoryFocusRef: MutableRefObject<HTMLElement | null>;
  pendingRepositoryReturnFocusRef: MutableRefObject<boolean>;
  onReloadProjects: Parameters<typeof WorkspaceChatModals>[0]["onReloadProjects"];
  scheduleProposalController: SkybotScheduleProposalController;
  nativeProvider: Parameters<typeof WorkspaceChatModals>[0]["nativeProvider"];
  cloudState: Parameters<typeof WorkspaceChatModals>[0]["cloudState"];
  onCloseNativeTerminal: () => void;
};

export function WorkspaceChatWorkspaceShell(props: WorkspaceChatWorkspaceShellProps) {
  const { t } = useI18n();
  const {
    openReplyFile,
    chatImagePreviewValue,
    renderWorkspace,
    paneRef,
    threadChat,
    workspaceId,
    executionEnvironmentScope,
    executionEnvironment,
    userId,
    identitySuccess,
    conversationId,
    projectId,
    project,
    projectMainSelected,
    searchParams,
    threadsPanelOpen,
    overviewFocus,
    updateThreadPanel,
    openThreadsPanel,
    closeThreadPanel,
    navigate,
    renderThreadChat,
    workspaceLayout,
    setWorkspaceLayout,
    overlayTools,
    filesPanelOpen,
    resourcePanelOpen,
    workspacePanelId,
    isCompanionEnvironment,
    repositoryBindings,
    isAgentSession,
    workspaceMounted,
    activeTurn,
    threadReadOnly,
    revealReference,
    revealChanges,
    attachReference,
    closeWorkspace,
    filesExpanded,
    metadataKey,
    setWorkspacePanel,
    activeMachine,
    fileScope,
    cloudEnvironmentReady,
    preparationVerifiedReady,
    platformResources,
    prepareResourceFollowup,
    renderConversationPane,
    inspectorOpen,
    setInspectorOpen,
    threadWorkspaceOpen,
    inspectorTab,
    conversationData,
    conversationLoading,
    conversationFailed,
    proposals,
    tasksData,
    tasksLoading,
    tasksFailed,
    decideProposalPending,
    proposalDecisionErrorId,
    onDecideProposal,
    onRetryConversation,
    onRetryTasks,
    selectedWorkflowTaskId,
    onSelectWorkflowTaskId,
    runtimeId,
    onSetInput,
    modelChoice,
    roleBindings,
    onChangeRoleBindings,
    roleActionError,
    roleAgentsData,
    roleAgentsPending,
    roleAgentsError,
    roleDeciding,
    roleLeaving,
    onRetryRoles,
    roleConfigurations,
    onChangeRoleConfiguration,
    onDecideAgent,
    onConfirmAllAgents,
    currentCollaborationStart,
    continueCollaborationError,
    onRetryCollaborationStart,
    onLeaveAgent,
    activeSidecar,
    cloudChatAccessible,
    closeSidecar,
  } = props;

  const layoutActions = (
    <Button
      type="button"
      size="xs"
      variant="ghost"
      aria-pressed={filesExpanded}
      aria-label={t(filesExpanded ? "chat.chatWorkspaceLayout.restoreSplit" : "chat.chatWorkspaceLayout.expandFiles")}
      title={t(filesExpanded ? "chat.chatWorkspaceLayout.restoreSplit" : "chat.chatWorkspaceLayout.expandFiles")}
      onClick={() => setWorkspacePanel((current) => ({ ...current, expandedFor: filesExpanded ? undefined : metadataKey }))}
    >
      {filesExpanded ? <Columns2 aria-hidden="true" className="size-4" /> : <Maximize2 aria-hidden="true" className="size-4" />}
    </Button>
  );

  const conversationWorkspace = (
    <ChatWorkspaceLayout
      defaultMainPercent={50}
      storageKey={threadChat ? `fusion-thread-chat-tools:${workspaceId}:${threadChat.thread.id}` : "fusion-chat-workspace-sizes"}
      secondaryPresentation={overlayTools ? "overlay" : "split"}
      layout={workspaceLayout}
      onLayoutChange={setWorkspaceLayout}
      minMainPixels={360}
      minInspectorPixels={360}
      inspectorOpen={filesPanelOpen || resourcePanelOpen}
      inspector={
        <>
          <div id={workspacePanelId} hidden={resourcePanelOpen} inert={resourcePanelOpen || !filesPanelOpen} className="flex h-full min-h-0 w-full min-w-0 flex-col [&[hidden]]:hidden">
            {!isCompanionEnvironment && userId && repositoryBindings.length > 0 && (
              <div className="max-h-40 shrink-0 overflow-y-auto border-b border-border p-3">
                <Suspense fallback={null}>
                  <LazyGitRepositoriesSummary workspaceId={workspaceId} userId={userId} bindings={repositoryBindings} />
                </Suspense>
              </div>
            )}
            {isAgentSession && conversationId && identitySuccess && workspaceMounted && (
              isCompanionEnvironment ? (
                <Suspense fallback={<div role="status" className="flex flex-1 items-center justify-center p-6 text-xs text-muted-foreground">{t("skybot.localConnector.loadingStatus")}</div>}>
                  <LazyCompanionLocalWorkspace
                    key={`companion:${userId}/${workspaceId}/${conversationId}`}
                    workspaceId={workspaceId}
                    conversationId={conversationId}
                    active={filesPanelOpen && !resourcePanelOpen && !threadsPanelOpen}
                    turnRunning={Boolean(activeTurn)}
                    readOnly={threadReadOnly}
                    revealReference={revealReference}
                    revealChanges={revealChanges}
                    onReference={threadReadOnly ? undefined : attachReference}
                    onClose={closeWorkspace}
                    layoutActions={layoutActions}
                  />
                </Suspense>
              ) : (
                <Suspense fallback={null}>
                  <ProjectIDEWorkspace
                    key={`${userId}/${workspaceId}/${conversationId}`}
                    browserEnvironment={activeMachine}
                    embedded
                    onClose={closeWorkspace}
                    layoutActions={layoutActions}
                    initialScope={revealChanges !== undefined ? "repositories" : fileScope}
                    revealChanges={revealChanges}
                    onReference={threadReadOnly ? undefined : attachReference}
                    revealReference={revealReference}
                    workspaceId={workspaceId}
                    conversationId={conversationId}
                    projectId={threadChat ? undefined : projectId || undefined}
                    active={cloudEnvironmentReady && preparationVerifiedReady && filesPanelOpen && !resourcePanelOpen && !threadsPanelOpen}
                    readOnly={threadReadOnly}
                    editorUnavailableReason={threadReadOnly ? t("chat.threadWorkspace.unavailable") : undefined}
                    onOpenEnvironment={() => navigate(`/w/${workspaceId}/development-environments`)}
                  />
                </Suspense>
              )
            )}
          </div>
          {resourcePanelOpen && <PlatformResourcePanel controller={platformResources} workspaceId={workspaceId} onRegenerate={prepareResourceFollowup} />}
        </>
      }
      main={renderConversationPane(
        isAgentSession && conversationId ? (
          <AgentSessionInspector
            open={inspectorOpen && !resourcePanelOpen && !threadWorkspaceOpen && !threadsPanelOpen}
            key={`${workspaceId}/${conversationId}`}
            tab={inspectorTab}
            context={
              <Suspense fallback={null}>
                <ChatContextInspector workspaceId={workspaceId} taskId={latestTurn(conversationData?.turns)?.id} />
              </Suspense>
            }
            workflow={
              <ChatWorkflowPanel
                workspaceId={workspaceId}
                proposals={proposals}
                tasks={tasksData}
                conversationLoading={conversationLoading}
                conversationFailed={conversationFailed}
                loading={tasksLoading}
                failed={tasksFailed}
                deciding={decideProposalPending}
                decisionErrorProposalId={proposalDecisionErrorId}
                onApprove={(proposal) => onDecideProposal(proposal, "approve")}
                onReject={(proposal) => onDecideProposal(proposal, "reject")}
                onRetryConversation={onRetryConversation}
                onRetryTasks={onRetryTasks}
                onOpenTask={(taskId) => navigate(`/w/${workspaceId}/tasks/${taskId}`)}
                selectedTaskId={selectedWorkflowTaskId}
                onSelectTask={onSelectWorkflowTaskId}
                onFocusQuestion={(taskId) => {
                  const target = [...paneRef.current?.querySelectorAll<HTMLElement>("[data-task-question-for]") ?? []].find((element) => element.dataset.taskQuestionFor === taskId);
                  target?.scrollIntoView({ block: "center" });
                  target?.focus({ preventScroll: true });
                }}
              />
            }
            onClose={() => setInspectorOpen(false)}
            workspaceId={workspaceId}
            conversationId={conversationId}
            runtimeId={projectMainSelected ? undefined : runtimeId}
            onAssign={(session) => {
              onSetInput(t("chat.workspaceChatPage.pleaseDelegateTheFollowingTaskToCollaboration", { value1: session.agent.displayName, value2: session.id }));
            }}
            runtimes={modelChoice.runtimeCatalog.data}
            executionBindings={roleBindings}
            onBindingChange={onChangeRoleBindings}
            actionError={roleActionError}
            roleState={roleAgentsData}
            roleLoading={roleAgentsPending}
            roleFailed={roleAgentsError}
            deciding={roleDeciding}
            leaving={roleLeaving}
            onRetryRoles={onRetryRoles}
            configurations={roleConfigurations}
            onConfigurationChange={onChangeRoleConfiguration}
            onDecide={onDecideAgent}
            onConfirmAll={onConfirmAllAgents}
            collaborationStartFailed={Boolean(currentCollaborationStart && continueCollaborationError)}
            onRetryCollaborationStart={onRetryCollaborationStart}
            onLeave={onLeaveAgent}
          />
        ) : undefined,
      )}
      sidecar={
        activeSidecar ? (
          <Suspense fallback={null}>
            <SidecarChat key={activeSidecar.nonce} disabled={!cloudChatAccessible} source={activeSidecar} onClose={closeSidecar} controls={<WorkspaceDockHandle />} />
          </Suspense>
        ) : undefined
      }
    />
  );

  return (
    <ChatFileNavigation.Provider value={openReplyFile}>
      <ChatImagePreview.Provider value={chatImagePreviewValue}>
        {renderWorkspace(
          <div ref={paneRef} data-slot={threadChat ? "thread-chat-pane" : "workspace-chat-pane"} className="flex h-full min-h-0 w-full min-w-0 flex-col overflow-hidden bg-surface-raised font-ui text-foreground">
            {threadChat?.header()}
            {projectMainSelected && project && userId ? (
              <Suspense fallback={conversationWorkspace}>
                <ProjectConversationWorkspace
                  scopeKey={JSON.stringify([userId, workspaceId, executionEnvironmentScope, project.id])}
                  workspaceId={workspaceId}
                  project={project}
                  mainId={conversationId}
                  environment={executionEnvironment}
                  requestedThreadId={searchParams.get("thread") && searchParams.get("thread") !== conversationId ? searchParams.get("thread")! : undefined}
                  requestedWorkspace={searchParams.get("workspace") === "1"}
                  threadView={parseThreadDetailView(searchParams.get("threadView"))}
                  managerOpen={threadsPanelOpen}
                  listView={searchParams.get("threadsView") === "kanban" ? "kanban" : "list"}
                  overviewFocus={overviewFocus}
                  onActiveChange={(id, workspace) =>
                    updateThreadPanel({
                      thread: id && id !== conversationId ? id : undefined,
                      message: undefined,
                      turn: undefined,
                      threadView: undefined,
                      panel: undefined,
                      manage: undefined,
                      workspace: workspace ? "1" : undefined,
                    })
                  }
                  onManagerChange={(open) => (open ? openThreadsPanel() : closeThreadPanel())}
                  onThreadViewChange={(view, replace) => updateThreadPanel({ threadView: view as ThreadDetailView }, replace)}
                  onListViewChange={(view) => updateThreadPanel({ threadsView: view })}
                  onNewDiscussion={() => navigate(`/w/${encodeURIComponent(workspaceId)}/chat?${new URLSearchParams({ mode: "agent", project: project.id, new: "1", projectRole: "discussion" })}`)}
                  main={conversationWorkspace}
                  renderChat={renderThreadChat}
                />
              </Suspense>
            ) : (
              conversationWorkspace
            )}
            <WorkspaceChatModals
              workspaceId={workspaceId}
              executionEnvironmentScope={executionEnvironmentScope}
              project={project}
              projectSettingsTab={props.projectSettingsTab}
              setProjectSettingsTab={props.setProjectSettingsTab}
              assistant={Boolean(props.assistant)}
              cloudEnvironmentReady={cloudEnvironmentReady}
              repositoryFocusRef={props.repositoryFocusRef}
              pendingRepositoryReturnFocusRef={props.pendingRepositoryReturnFocusRef}
              navigate={navigate}
              onReloadProjects={props.onReloadProjects}
              scheduleProposalController={props.scheduleProposalController}
              nativeProvider={props.nativeProvider}
              ownerId={userId ?? ""}
              environment={activeMachine}
              cloudState={props.cloudState}
              onCloseNativeTerminal={props.onCloseNativeTerminal}
            />
          </div>,
        )}
      </ChatImagePreview.Provider>
    </ChatFileNavigation.Provider>
  );
}
