import { lazy, Suspense, type ReactNode, type RefObject } from "react";
import { FolderTree, Gauge, MessagesSquare, MoreHorizontal, Search, UsersRound, Workflow } from "lucide-react";
import { createPortal } from "react-dom";
import type { ChatProject, ChatProjectThread } from "../../api/chat-projects";
import { AgentAvatar, AssistantAvatar } from "../../components/agent-avatar";
import { ChatToolPopovers } from "../../components/chat-tool-popover";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../../components/ui/dropdown-menu";
import { PageHeaderGuideToggle, SectionQuestionGuideButton } from "../../components/user-guide/user-guide-provider";
import { useI18n } from "../../components/use-i18n";
import { visibleAssistantMessage } from "../../lib/assistant-message-context";
import type { RoleAgentRecommendation } from "../../lib/types";
import { cn } from "../../lib/utils";
import type { SessionInspectorTab } from "./agent-session-inspector";
import type { EmbeddedAssistant } from "./workspace-chat-helpers";
import type { ThreadChatContext } from "./workspace-chat-thread-shell";

const LazyChatThreadActions = lazy(() =>
  import("../../components/chat-thread-workspace").then((module) => ({ default: module.ChatThreadActions })),
);

export type WorkspaceChatConversationHeaderProps = {
  conversationId: string;
  projectId: string;
  project?: ChatProject;
  projectMainSelected: boolean;
  projectsIsError: boolean;
  assistant?: EmbeddedAssistant;
  isPageAssistant: boolean;
  isAgentSession: boolean;
  cloudEnvironmentReady: boolean;
  conversationSetupActive: boolean;
  threadChat?: ThreadChatContext;
  thread?: ChatProjectThread;
  threadWorkspaceOpen: boolean;
  inspectorOpen: boolean;
  inspectorTab: SessionInspectorTab;
  resourcePanelOpen: boolean;
  threadsPanelOpen: boolean;
  filesPanelOpen: boolean;
  workspacePanelId: string;
  roleAgentCount: number;
  pendingRoleAgents: RoleAgentRecommendation[];
  conversationTitle: string;
  sessionInspector?: ReactNode;
  chatHeaderToolsRef: RefObject<HTMLDivElement | null>;
  collaborationTriggerRef: RefObject<HTMLButtonElement | null>;
  sessionToolsTriggerRef: RefObject<HTMLButtonElement | null>;
  fileTriggerRef: RefObject<HTMLButtonElement | null>;
  onOpenMessageSearch: () => void;
  onOpenThreadMain: () => void;
  onOpenThreadWorkspace: () => void;
  onOpenInspector: (tab: SessionInspectorTab, trigger?: HTMLButtonElement | null) => void;
  onCloseInspectorTab: (tab: SessionInspectorTab) => void;
  onCloseWorkspace: () => void;
  onSetProjectSettingsAgents: () => void;
  onOpenProjectMemory: () => void;
  onReturnSessionToolFocus: () => void;
  onFinishSessionToolHandoff: (event: Event) => void;
  onPrepareSessionTool: (tab: SessionInspectorTab) => void;
  conversationLive: ReactNode;
};

export function WorkspaceChatConversationHeader({
  conversationId,
  projectId,
  project,
  projectMainSelected,
  projectsIsError,
  assistant,
  isPageAssistant,
  isAgentSession,
  cloudEnvironmentReady,
  conversationSetupActive,
  threadChat,
  thread,
  threadWorkspaceOpen,
  inspectorOpen,
  inspectorTab,
  resourcePanelOpen,
  threadsPanelOpen,
  filesPanelOpen,
  workspacePanelId,
  roleAgentCount,
  pendingRoleAgents,
  conversationTitle,
  sessionInspector,
  chatHeaderToolsRef,
  collaborationTriggerRef,
  sessionToolsTriggerRef,
  fileTriggerRef,
  onOpenMessageSearch,
  onOpenThreadMain,
  onOpenThreadWorkspace,
  onOpenInspector,
  onCloseInspectorTab,
  onCloseWorkspace,
  onSetProjectSettingsAgents,
  onOpenProjectMemory,
  onReturnSessionToolFocus,
  onFinishSessionToolHandoff,
  onPrepareSessionTool,
  conversationLive,
}: WorkspaceChatConversationHeaderProps) {
  const { t } = useI18n();
  const ConversationAvatar = isAgentSession ? AgentAvatar : AssistantAvatar;

  const tools = (
    <div
      hidden={conversationSetupActive}
      inert={conversationSetupActive}
      aria-hidden={conversationSetupActive || undefined}
      className={cn(
        "flex min-w-0 max-w-full shrink-0 flex-nowrap items-center gap-2",
        threadChat && "gap-1",
        !threadChat && "ml-auto justify-end",
        conversationSetupActive && "hidden",
      )}
    >
      {conversationId && (
        <Button type="button" variant="ghost" size="icon" className={threadChat || assistant ? "size-7 min-h-7" : undefined} aria-label={t("chat.history.search")} onClick={onOpenMessageSearch}>
          <Search size={14} />
        </Button>
      )}
      {thread && !threadWorkspaceOpen && !threadChat && (
        <Suspense fallback={null}>
          <LazyChatThreadActions thread={thread} onMain={onOpenThreadMain} onWorkspace={onOpenThreadWorkspace} />
        </Suspense>
      )}
      {isAgentSession && conversationId && (
        <ChatToolPopovers
          open={inspectorOpen && !resourcePanelOpen && !threadWorkspaceOpen && !threadsPanelOpen}
          value={inspectorTab}
          anchorRef={inspectorTab === "collaboration" ? collaborationTriggerRef : sessionToolsTriggerRef}
          onReturnFocus={onReturnSessionToolFocus}
          onOpenChange={(open, tab) => {
            if (open) onOpenInspector(tab, tab === "collaboration" ? collaborationTriggerRef.current ?? fileTriggerRef.current : sessionToolsTriggerRef.current);
            else onCloseInspectorTab(tab);
          }}
          tools={([
            { tab: "collaboration", icon: UsersRound, label: t("chat.workspaceChatPage.collaboration"), ariaLabel: t("chat.workspaceChatPage.openAgentCollaboration") },
            { tab: "workflow", icon: Workflow, label: t("chat.workspaceChatPage.tasks"), ariaLabel: t("chat.workspaceChatPage.openSessionTasks") },
            { tab: "context", icon: Gauge, label: t("contextObservation.contextTab"), ariaLabel: t("contextObservation.openContextTab") },
          ] as const).map(({ tab, icon: Icon, label, ariaLabel }) => ({
            value: tab,
            label,
            trigger: (
              <Button
                key={tab}
                ref={tab === "collaboration" ? collaborationTriggerRef : undefined}
                className={tab === "collaboration" ? undefined : "sr-only"}
                tabIndex={tab === "collaboration" ? undefined : -1}
                aria-hidden={tab === "collaboration" ? undefined : true}
                variant={inspectorOpen && inspectorTab === tab ? "secondary" : "ghost"}
                size="sm"
                type="button"
                aria-label={ariaLabel}
              >
                <Icon size={14} />
                {label}
                {tab === "collaboration" && roleAgentCount > 0 && <span className="tabular-nums text-3xs text-muted-foreground">{roleAgentCount}</span>}
              </Button>
            ),
          }))}
        >
          {sessionInspector}
        </ChatToolPopovers>
      )}
      {isAgentSession && conversationId && (
        <Button
          ref={fileTriggerRef}
          type="button"
          variant={filesPanelOpen ? "secondary" : "ghost"}
          size="sm"
          aria-expanded={filesPanelOpen}
          aria-controls={workspacePanelId}
          onClick={() => (filesPanelOpen ? onCloseWorkspace() : onOpenInspector("files"))}
        >
          <FolderTree size={14} />
          {t("chat.interface.workspace")}
        </Button>
      )}
      {isAgentSession && !assistant && project && !project.archived && !threadChat && cloudEnvironmentReady && (
        <>
          <Button type="button" variant="ghost" size="sm" onClick={onSetProjectSettingsAgents}>
            {t("chat.projectAgents.headerButton")}
          </Button>
          <Button type="button" variant="ghost" size="sm" onClick={onOpenProjectMemory}>
            {t("chat.projectAgents.headerMemoryButton")}
          </Button>
        </>
      )}
      {conversationLive}
      {isAgentSession && conversationId && !projectMainSelected && !threadChat && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button type="button" variant="ghost" size="icon" ref={sessionToolsTriggerRef} aria-label={t("chat.history.options")}>
              <MoreHorizontal size={14} />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" onCloseAutoFocus={onFinishSessionToolHandoff}>
            {([
              ["workflow", "chat.workspaceChatPage.tasks"],
              ["context", "contextObservation.contextTab"],
            ] as const).map(([tab, label]) => (
              <DropdownMenuItem key={tab} onSelect={() => onPrepareSessionTool(tab)}>
                {t(label)}
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </div>
  );

  return (
    <>
      {threadChat && !threadWorkspaceOpen ? (
        createPortal(tools, threadChat.toolsHost)
      ) : assistant && !isPageAssistant ? (
        conversationId ? (
          <div className="flex h-9 w-full min-w-0 shrink-0 items-center justify-between gap-2 border-b border-border px-4" data-slot="chat-header">
            <span className="min-w-0 flex-1 truncate text-xs font-medium text-muted-foreground" aria-label={t("chat.workspaceChatPage.currentSessionLocation")}>
              {visibleAssistantMessage(conversationTitle) || t("chat.workspaceChatPage.newSession")}
            </span>
            {tools}
          </div>
        ) : null
      ) : (
        <div
          className={cn(
            "flex w-full min-w-0 shrink-0 flex-wrap items-center justify-between gap-3 px-4 pb-2",
            threadWorkspaceOpen || threadChat ? "pt-2" : "@min-[640px]/mainchat:px-8 pt-5",
          )}
          data-slot="chat-header"
        >
          {!threadWorkspaceOpen && !threadChat && (
            <span className="flex min-w-0 max-w-full items-center gap-1.5 text-xs text-muted-foreground" aria-label={t("chat.workspaceChatPage.currentSessionLocation")}>
              {projectMainSelected ? <MessagesSquare className="size-4 shrink-0" /> : <ConversationAvatar className="shrink-0" size={13} />}
              {projectMainSelected ? (
                <>
                  <span className="truncate font-medium text-foreground">{project?.name}</span>
                  <Badge tone="muted">{t("chat.sidebar.mainConversation")}</Badge>
                </>
              ) : (
                <span className="truncate">
                  {isAgentSession ? t("chat.workspaceChatPage.agentSession") : t("chat.workspaceChatPage.assistant")} ·{" "}
                  {isAgentSession && (
                    <>
                      <span className="font-medium text-foreground">
                        {projectId ? project?.name ?? (projectsIsError ? t("chat.workspaceChatPage.projectReadFailed") : t("chat.workspaceChatPage.loadingProjects")) : t("chat.workspaceChatPage.otherConversations")}
                      </span>
                      <span aria-hidden="true"> / </span>
                    </>
                  )}
                  {visibleAssistantMessage(conversationTitle) || t("chat.workspaceChatPage.newSession")}
                </span>
              )}
            </span>
          )}
          <div ref={chatHeaderToolsRef} data-slot="chat-header-tools" className="flex flex-wrap items-center gap-2">
            {tools}
            <SectionQuestionGuideButton sectionId="chat-modes" />
            <PageHeaderGuideToggle />
          </div>
        </div>
      )}
      {pendingRoleAgents.length > 0 && (
        <section
          className="mx-auto mb-2 flex w-[calc(100%_-_32px)] max-w-192 flex-col gap-2 rounded-xl border border-warning bg-warning-soft px-3.5 py-3 @min-[640px]/mainchat:w-[calc(100%_-_64px)]"
          aria-label={t("chat.workspaceChatPage.collaborationMembersToBeConfirmed")}
        >
          <div>
            <p className="text-xs font-semibold">
              {t("chat.workspaceChatPage.collaboratorsHaveBeenRecommended", { value1: pendingRoleAgents.length, count: pendingRoleAgents.length })}
            </p>
            <p className="mt-1 text-2xs leading-4 text-muted-foreground">
              {pendingRoleAgents.map((item) => `${item.agent.displayName}：${item.reason}`).join("；")}
            </p>
          </div>
          <Button className="self-start" size="sm" type="button" onClick={() => onOpenInspector("collaboration")}>
            {t("chat.workspaceChatPage.viewMembersAndStartCollaborating")}
          </Button>
        </section>
      )}
    </>
  );
}
