import type { ComponentProps, ReactNode } from "react";
import type { NavigateFunction } from "react-router-dom";
import type { ChatProject, ChatProjectThread } from "../../api/chat-projects";
import type { ChatConversationDetail, ChatConversationTurn, TaskSnapshot } from "../../lib/types";
import type { Translator } from "../../lib/i18n";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import type { FileReference } from "../../components/session-editor-state";
import type { TriageFocusTarget } from "../../components/project-threads-board";
import type { ChatFileEntry, ThreadChatContext } from "../../features/workspace-chat/workspace-chat-thread-shell";
import { ChatConversationState } from "../../components/chat-conversation-state";
import { ChatFileNavigation, ChatImagePreview } from "../../components/chat-file-navigation";
import { PageState } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { InteractionBoundary } from "../../components/ui/interaction-boundary";
import { WorkspaceChatCompanionWorkbenchView, WorkspaceChatThreadWorkspaceView } from "../../features/workspace-chat/workspace-chat-setup-view";
import { WorkspaceChatWorkspaceShell } from "../../features/workspace-chat/workspace-chat-workspace-shell";
import type { EmbeddedAssistant } from "../../features/workspace-chat/workspace-chat-helpers";

type WebSearchParamsUpdater = (next: URLSearchParams | ((current: URLSearchParams) => URLSearchParams), options?: { replace?: boolean }) => void;

export function WorkspaceChatShellView({
  assistant,
  thread,
  searchParams,
  setSearchParams,
  isAgentSession,
  conversationId,
  activeMachineTier,
  workspaceId,
  activeTurn,
  threadReadOnly,
  revealReference,
  revealChanges,
  attachReference,
  openReplyFile,
  chatImagePreviewValue,
  renderWorkspace,
  resourcePanelOpen,
  workspaceLayout,
  setWorkspaceLayout,
  overlayTools,
  platformResources,
  prepareResourceFollowup,
  renderConversationPane,
  setThreadWorkspace,
  paneRef,
  threadChat,
  executionEnvironmentScope,
  executionEnvironment,
  userId,
  identitySuccess,
  projectId,
  project,
  projectMainSelected,
  threadsPanelOpen,
  overviewFocus,
  updateThreadPanel,
  openThreadsPanel,
  closeThreadPanel,
  navigate,
  renderThreadChat,
  filesPanelOpen,
  workspacePanelId,
  isCompanionEnvironment,
  repositoryBindings,
  workspaceMounted,
  closeWorkspace,
  filesExpanded,
  metadataKey,
  setWorkspacePanel,
  activeMachine,
  fileScope,
  cloudEnvironmentReady,
  preparationVerifiedReady,
  inspectorOpen,
  setInspectorOpen,
  threadWorkspaceOpen,
  inspectorTab,
  conversationData,
  conversationPending,
  conversationIsError,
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
  projectSettingsTab,
  setProjectSettingsTab,
  repositoryFocusRef,
  pendingRepositoryReturnFocusRef,
  onReloadProjects,
  scheduleProposalController,
  nativeProvider,
  cloudState,
  onCloseNativeTerminal,
}: {
  assistant?: EmbeddedAssistant;
  thread?: ChatProjectThread;
  searchParams: URLSearchParams;
  setSearchParams: WebSearchParamsUpdater;
  isAgentSession: boolean;
  conversationId: string;
  activeMachineTier?: string;
  workspaceId: string;
  activeTurn?: ChatConversationTurn;
  threadReadOnly: boolean;
  revealReference?: FileReference & { nonce: number };
  revealChanges?: number;
  attachReference: (reference: FileReference) => void;
  openReplyFile: ComponentProps<typeof WorkspaceChatThreadWorkspaceView>["openReplyFile"];
  chatImagePreviewValue: ComponentProps<typeof WorkspaceChatThreadWorkspaceView>["chatImagePreviewValue"];
  renderWorkspace: (content: ReactNode) => ReactNode;
  resourcePanelOpen: boolean;
  workspaceLayout: ComponentProps<typeof WorkspaceChatWorkspaceShell>["workspaceLayout"];
  setWorkspaceLayout: ComponentProps<typeof WorkspaceChatWorkspaceShell>["setWorkspaceLayout"];
  overlayTools: boolean;
  platformResources: ComponentProps<typeof WorkspaceChatWorkspaceShell>["platformResources"];
  prepareResourceFollowup: ComponentProps<typeof WorkspaceChatWorkspaceShell>["prepareResourceFollowup"];
  renderConversationPane: (sessionInspector?: ReactNode) => ReactNode;
  setThreadWorkspace: (open: boolean) => void;
  paneRef: ComponentProps<typeof WorkspaceChatWorkspaceShell>["paneRef"];
  threadChat?: ThreadChatContext;
  executionEnvironmentScope: string;
  executionEnvironment: ExecutionEnvironment;
  userId?: string;
  identitySuccess: boolean;
  projectId: string;
  project?: ChatProject;
  projectMainSelected: boolean;
  threadsPanelOpen: boolean;
  overviewFocus?: TriageFocusTarget;
  updateThreadPanel: ComponentProps<typeof WorkspaceChatWorkspaceShell>["updateThreadPanel"];
  openThreadsPanel: ComponentProps<typeof WorkspaceChatWorkspaceShell>["openThreadsPanel"];
  closeThreadPanel: ComponentProps<typeof WorkspaceChatWorkspaceShell>["closeThreadPanel"];
  navigate: NavigateFunction;
  renderThreadChat: (target: ChatProjectThread, header: ComponentProps<typeof WorkspaceChatWorkspaceShell>["renderThreadChat"] extends (t: any, h: infer H, ...rest: any[]) => any ? H : never, info: ComponentProps<typeof WorkspaceChatWorkspaceShell>["renderThreadChat"] extends (t: any, h: any, i: infer I, ...rest: any[]) => any ? I : never, workspace: boolean, onWorkspaceChange: (open: boolean) => void, fileEntry?: ChatFileEntry) => ReactNode;
  filesPanelOpen: boolean;
  workspacePanelId: string;
  isCompanionEnvironment: boolean;
  repositoryBindings: ComponentProps<typeof WorkspaceChatWorkspaceShell>["repositoryBindings"];
  workspaceMounted: boolean;
  closeWorkspace: () => void;
  filesExpanded: boolean;
  metadataKey: string;
  setWorkspacePanel: ComponentProps<typeof WorkspaceChatWorkspaceShell>["setWorkspacePanel"];
  activeMachine: ComponentProps<typeof WorkspaceChatWorkspaceShell>["activeMachine"];
  fileScope: ComponentProps<typeof WorkspaceChatWorkspaceShell>["fileScope"];
  cloudEnvironmentReady: boolean;
  preparationVerifiedReady: boolean;
  inspectorOpen: boolean;
  setInspectorOpen: (open: boolean) => void;
  threadWorkspaceOpen: boolean;
  inspectorTab: ComponentProps<typeof WorkspaceChatWorkspaceShell>["inspectorTab"];
  conversationData?: ChatConversationDetail;
  conversationPending: boolean;
  conversationIsError: boolean;
  proposals: ComponentProps<typeof WorkspaceChatWorkspaceShell>["proposals"];
  tasksData?: TaskSnapshot[];
  tasksLoading: boolean;
  tasksFailed: boolean;
  decideProposalPending: boolean;
  proposalDecisionErrorId?: string;
  onDecideProposal: ComponentProps<typeof WorkspaceChatWorkspaceShell>["onDecideProposal"];
  onRetryConversation: () => void;
  onRetryTasks: () => void;
  selectedWorkflowTaskId?: string;
  onSelectWorkflowTaskId: (id?: string) => void;
  runtimeId: string;
  onSetInput: (value: string) => void;
  modelChoice: ComponentProps<typeof WorkspaceChatWorkspaceShell>["modelChoice"];
  roleBindings: ComponentProps<typeof WorkspaceChatWorkspaceShell>["roleBindings"];
  onChangeRoleBindings: ComponentProps<typeof WorkspaceChatWorkspaceShell>["onChangeRoleBindings"];
  roleActionError?: string;
  roleAgentsData: ComponentProps<typeof WorkspaceChatWorkspaceShell>["roleAgentsData"];
  roleAgentsPending: boolean;
  roleAgentsError: boolean;
  roleDeciding: boolean;
  roleLeaving: boolean;
  onRetryRoles: () => void;
  roleConfigurations: ComponentProps<typeof WorkspaceChatWorkspaceShell>["roleConfigurations"];
  onChangeRoleConfiguration: ComponentProps<typeof WorkspaceChatWorkspaceShell>["onChangeRoleConfiguration"];
  onDecideAgent: ComponentProps<typeof WorkspaceChatWorkspaceShell>["onDecideAgent"];
  onConfirmAllAgents: ComponentProps<typeof WorkspaceChatWorkspaceShell>["onConfirmAllAgents"];
  currentCollaborationStart: ComponentProps<typeof WorkspaceChatWorkspaceShell>["currentCollaborationStart"];
  continueCollaborationError: boolean;
  onRetryCollaborationStart: () => void;
  onLeaveAgent: ComponentProps<typeof WorkspaceChatWorkspaceShell>["onLeaveAgent"];
  activeSidecar: ComponentProps<typeof WorkspaceChatWorkspaceShell>["activeSidecar"];
  cloudChatAccessible: boolean;
  closeSidecar: () => void;
  projectSettingsTab?: "general" | "agents" | "repositories";
  setProjectSettingsTab: (tab?: "general" | "agents" | "repositories") => void;
  repositoryFocusRef: ComponentProps<typeof WorkspaceChatWorkspaceShell>["repositoryFocusRef"];
  pendingRepositoryReturnFocusRef: ComponentProps<typeof WorkspaceChatWorkspaceShell>["pendingRepositoryReturnFocusRef"];
  onReloadProjects: () => Promise<{ items?: ChatProject[] } | undefined>;
  scheduleProposalController: ComponentProps<typeof WorkspaceChatWorkspaceShell>["scheduleProposalController"];
  nativeProvider: ComponentProps<typeof WorkspaceChatWorkspaceShell>["nativeProvider"];
  cloudState: ComponentProps<typeof WorkspaceChatWorkspaceShell>["cloudState"];
  onCloseNativeTerminal: () => void;
}) {
  if (!assistant && thread && searchParams.get("workspace") === "1") {
    return (
      <WorkspaceChatThreadWorkspaceView
        openReplyFile={openReplyFile}
        chatImagePreviewValue={chatImagePreviewValue}
        renderWorkspace={renderWorkspace}
        resourcePanelOpen={resourcePanelOpen}
        workspaceLayout={workspaceLayout}
        setWorkspaceLayout={setWorkspaceLayout}
        platformResources={platformResources}
        workspaceId={workspaceId}
        prepareResourceFollowup={prepareResourceFollowup}
        thread={thread}
        chat={renderConversationPane()}
        onBack={() => setThreadWorkspace(false)}
        onReference={attachReference}
        revealReference={revealReference}
      />
    );
  }
  if (!assistant && isAgentSession && Boolean(conversationId) && searchParams.get("localWorkbench") === "1" && activeMachineTier !== "workstation") {
    return (
      <WorkspaceChatCompanionWorkbenchView
        workspaceId={workspaceId}
        conversationId={conversationId}
        turnRunning={Boolean(activeTurn)}
        readOnly={threadReadOnly}
        revealReference={revealReference}
        revealChanges={revealChanges}
        onReference={threadReadOnly ? undefined : attachReference}
        onClose={() => {
          const next = new URLSearchParams(searchParams);
          next.delete("localWorkbench");
          setSearchParams(next, { replace: true });
        }}
      />
    );
  }
  return (
    <WorkspaceChatWorkspaceShell
      openReplyFile={openReplyFile}
      chatImagePreviewValue={chatImagePreviewValue}
      renderWorkspace={renderWorkspace}
      paneRef={paneRef}
      threadChat={threadChat}
      workspaceId={workspaceId}
      executionEnvironmentScope={executionEnvironmentScope}
      executionEnvironment={executionEnvironment}
      userId={userId}
      identitySuccess={identitySuccess}
      conversationId={conversationId}
      projectId={projectId}
      project={project}
      projectMainSelected={projectMainSelected}
      searchParams={searchParams}
      threadsPanelOpen={threadsPanelOpen}
      overviewFocus={overviewFocus}
      updateThreadPanel={updateThreadPanel}
      openThreadsPanel={openThreadsPanel}
      closeThreadPanel={closeThreadPanel}
      navigate={navigate}
      renderThreadChat={renderThreadChat}
      workspaceLayout={workspaceLayout}
      setWorkspaceLayout={setWorkspaceLayout}
      overlayTools={overlayTools}
      filesPanelOpen={filesPanelOpen}
      resourcePanelOpen={resourcePanelOpen}
      workspacePanelId={workspacePanelId}
      isCompanionEnvironment={isCompanionEnvironment}
      repositoryBindings={repositoryBindings}
      isAgentSession={isAgentSession}
      workspaceMounted={workspaceMounted}
      activeTurn={activeTurn}
      threadReadOnly={threadReadOnly}
      revealReference={revealReference}
      revealChanges={revealChanges}
      attachReference={attachReference}
      closeWorkspace={closeWorkspace}
      filesExpanded={filesExpanded}
      metadataKey={metadataKey}
      setWorkspacePanel={setWorkspacePanel}
      activeMachine={activeMachine}
      fileScope={fileScope}
      cloudEnvironmentReady={cloudEnvironmentReady}
      preparationVerifiedReady={preparationVerifiedReady}
      platformResources={platformResources}
      prepareResourceFollowup={prepareResourceFollowup}
      renderConversationPane={renderConversationPane}
      inspectorOpen={inspectorOpen}
      setInspectorOpen={setInspectorOpen}
      threadWorkspaceOpen={threadWorkspaceOpen}
      inspectorTab={inspectorTab}
      conversationData={conversationData}
      conversationLoading={conversationPending}
      conversationFailed={conversationIsError}
      proposals={proposals}
      tasksData={tasksData}
      tasksLoading={tasksLoading}
      tasksFailed={tasksFailed}
      decideProposalPending={decideProposalPending}
      proposalDecisionErrorId={proposalDecisionErrorId}
      onDecideProposal={onDecideProposal}
      onRetryConversation={onRetryConversation}
      onRetryTasks={onRetryTasks}
      selectedWorkflowTaskId={selectedWorkflowTaskId}
      onSelectWorkflowTaskId={onSelectWorkflowTaskId}
      runtimeId={runtimeId}
      onSetInput={onSetInput}
      modelChoice={modelChoice}
      roleBindings={roleBindings}
      onChangeRoleBindings={onChangeRoleBindings}
      roleActionError={roleActionError}
      roleAgentsData={roleAgentsData}
      roleAgentsPending={roleAgentsPending}
      roleAgentsError={roleAgentsError}
      roleDeciding={roleDeciding}
      roleLeaving={roleLeaving}
      onRetryRoles={onRetryRoles}
      roleConfigurations={roleConfigurations}
      onChangeRoleConfiguration={onChangeRoleConfiguration}
      onDecideAgent={onDecideAgent}
      onConfirmAllAgents={onConfirmAllAgents}
      currentCollaborationStart={currentCollaborationStart}
      continueCollaborationError={continueCollaborationError}
      onRetryCollaborationStart={onRetryCollaborationStart}
      onLeaveAgent={onLeaveAgent}
      activeSidecar={activeSidecar}
      cloudChatAccessible={cloudChatAccessible}
      closeSidecar={closeSidecar}
      projectSettingsTab={projectSettingsTab}
      setProjectSettingsTab={setProjectSettingsTab}
      assistant={Boolean(assistant)}
      repositoryFocusRef={repositoryFocusRef}
      pendingRepositoryReturnFocusRef={pendingRepositoryReturnFocusRef}
      onReloadProjects={onReloadProjects}
      scheduleProposalController={scheduleProposalController}
      nativeProvider={nativeProvider}
      cloudState={cloudState}
      onCloseNativeTerminal={onCloseNativeTerminal}
    />
  );
}

export function resolveWorkspaceChatEarlyReturn({
  normalizeThreadRoute,
  loadingProjectMain,
  projectMainFailed,
  assistantSessionMismatch,
  assistant,
  openReplyFile,
  chatImagePreviewValue,
  renderConversationPane,
  onRetryProjects,
  t,
}: {
  normalizeThreadRoute: boolean;
  loadingProjectMain: boolean;
  projectMainFailed: boolean;
  assistantSessionMismatch: boolean;
  assistant?: EmbeddedAssistant;
  openReplyFile: ComponentProps<typeof WorkspaceChatThreadWorkspaceView>["openReplyFile"];
  chatImagePreviewValue: ComponentProps<typeof WorkspaceChatThreadWorkspaceView>["chatImagePreviewValue"];
  renderConversationPane: (sessionInspector?: ReactNode) => ReactNode;
  onRetryProjects: () => void;
  t: Translator;
}) {
  if (normalizeThreadRoute || loadingProjectMain) return <PageState kind="loading" title={t("chat.threadWorkspace.loadingMain")} />;
  if (projectMainFailed) {
    return (
      <PageState
        kind="error"
        title={t("chat.threadWorkspace.mainFailed")}
        action={<Button variant="outline" onClick={onRetryProjects}>{t("chat.threadWorkspace.retry")}</Button>}
      />
    );
  }
  if (assistantSessionMismatch) {
    return (
      <ChatConversationState
        avatarIdentity="assistant"
        title={t("chat.workspaceChatPage.thisSessionDoesNotBelongToPlatform")}
        description={t("chat.workspaceChatPage.pleaseSelectTheConversationFromTheAssistant")}
      />
    );
  }
  if (assistant) {
    return (
      <ChatFileNavigation.Provider value={openReplyFile}>
        <ChatImagePreview.Provider value={chatImagePreviewValue}>{renderConversationPane()}</ChatImagePreview.Provider>
      </ChatFileNavigation.Provider>
    );
  }
  return null;
}

export function buildWorkspaceInteractionBoundary({
  threadChat,
  environmentBlocked,
  environmentRechecking,
  waitingLabel,
  environmentOnboarding,
  content,
}: {
  threadChat?: ThreadChatContext;
  environmentBlocked: boolean;
  environmentRechecking: boolean;
  waitingLabel: string;
  environmentOnboarding: ReactNode;
  content: ReactNode;
}) {
  if (threadChat) return content;
  return (
    <InteractionBoundary
      blocked={environmentBlocked}
      draftOnly={environmentRechecking}
      fallback={environmentRechecking ? <p role="status" className="shrink-0 px-4 py-2 text-xs text-muted-foreground">{waitingLabel}</p> : environmentOnboarding}
    >
      {content}
    </InteractionBoundary>
  );
}
