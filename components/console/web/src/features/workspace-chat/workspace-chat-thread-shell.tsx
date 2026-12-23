import { lazy, Suspense, useCallback, useRef, useState, type MutableRefObject, type ReactNode } from "react";
import type { NavigateFunction } from "react-router-dom";
import { useConsoleStateQueryClient as useQueryClient } from "../../components/console-state-provider";
import type { ChatProject, ChatProjectThread } from "../../api/chat-projects";
import type { ThreadChatHeader, ThreadChatInfo, ThreadDetailView } from "../../components/project-thread-detail";
import type { SkybotScheduleProposalController } from "../../components/skybot-schedule-proposal-card";
import type { ConversationFileScope, DevelopmentEnvironment } from "../../lib/types";
import type { ChatSourceAnchor } from "./use-workspace-chat-timeline";

const LazySkybotScheduleProposalDialogHost = lazy(() =>
  import("../../components/skybot-schedule-proposal-card").then((module) => ({
    default: module.SkybotScheduleProposalDialogHost,
  })),
);
const ProjectSettingsDialog = lazy(() =>
  import("../../components/chat-project-dialogs").then((module) => ({
    default: module.ProjectSettingsDialog,
  })),
);
const LazyNativeTerminalDrawer = lazy(() =>
  import("../../components/native-terminal-drawer").then((module) => ({
    default: module.NativeTerminalDrawer,
  })),
);

export type ChatFileEntry = { targetId: string; scope: ConversationFileScope; version: number };

export type ThreadChatContext = {
  fileEntry?: ChatFileEntry;
  sourceAnchor?: ChatSourceAnchor;
  thread: ChatProjectThread;
  header: () => ReactNode;
  toolsHost: HTMLDivElement;
  info: ThreadChatInfo;
  onOpenWorkspace: () => void;
  workspaceView?: boolean;
  onWorkspaceViewChange?: (open: boolean) => void;
};

const THREAD_DETAIL_VIEWS: Exclude<ThreadDetailView, "chat">[] = ["overview", "delivery", "workspace", "files", "diff"];

/** Parses thread detail tab query string values safely with fallback to "chat". */
export function parseThreadDetailView(value: string | null): ThreadDetailView {
  return value === "chat" || THREAD_DETAIL_VIEWS.includes(value as Exclude<ThreadDetailView, "chat">)
    ? (value as ThreadDetailView)
    : "chat";
}

/**
 * Parks the header tools DOM portal when a thread tab unmounts so file drafts
 * and embedded iframe views survive thread/workspace switches.
 */
export function ThreadChatPaneShell({
  thread,
  header,
  info,
  onOpenWorkspace,
  workspaceView,
  onWorkspaceViewChange,
  sourceAnchor,
  fileEntry,
  renderContent,
}: {
  thread: ChatProjectThread;
  header: ThreadChatHeader;
  info: ThreadChatInfo;
  onOpenWorkspace: () => void;
  workspaceView?: boolean;
  onWorkspaceViewChange?: (open: boolean) => void;
  sourceAnchor?: ChatSourceAnchor;
  fileEntry?: ChatFileEntry;
  renderContent: (threadChat: ThreadChatContext) => ReactNode;
}) {
  const [toolsHost] = useState(() => document.createElement("div"));
  const parking = useRef<HTMLDivElement>(null);
  const placeTools = useCallback(
    (slot: HTMLDivElement | null) => {
      const target = slot ?? parking.current;
      if (!target) return;
      if (toolsHost.isConnected && target.isConnected && typeof target.moveBefore === "function") target.moveBefore(toolsHost, null);
      else target.appendChild(toolsHost);
    },
    [toolsHost],
  );
  const parkTools = useCallback(
    (slot: HTMLDivElement | null) => {
      parking.current = slot;
      if (slot && !toolsHost.isConnected) placeTools(null);
    },
    [toolsHost, placeTools],
  );
  return (
    <>
      <div hidden ref={parkTools} data-slot="thread-tools-parking" />
      {renderContent({
        thread,
        header: () => header(<div className="min-w-0 max-w-full" ref={placeTools} />),
        toolsHost,
        info,
        onOpenWorkspace,
        workspaceView,
        onWorkspaceViewChange,
        sourceAnchor,
        fileEntry,
      })}
    </>
  );
}

/** Renders workspace-chat overlay dialogs and deferred native terminal drawer. */
export function WorkspaceChatModals({
  workspaceId,
  executionEnvironmentScope,
  project,
  projectSettingsTab,
  setProjectSettingsTab,
  assistant,
  cloudEnvironmentReady,
  repositoryFocusRef,
  pendingRepositoryReturnFocusRef,
  navigate,
  onReloadProjects,
  scheduleProposalController,
  nativeProvider,
  ownerId,
  environment,
  cloudState,
  onCloseNativeTerminal,
}: {
  workspaceId: string;
  executionEnvironmentScope: string;
  project?: ChatProject;
  projectSettingsTab?: "general" | "agents" | "repositories";
  setProjectSettingsTab: (tab?: "general" | "agents" | "repositories") => void;
  assistant: boolean;
  cloudEnvironmentReady: boolean;
  repositoryFocusRef: MutableRefObject<HTMLElement | null>;
  pendingRepositoryReturnFocusRef: MutableRefObject<boolean>;
  navigate: NavigateFunction;
  onReloadProjects: () => Promise<{ items?: ChatProject[] } | undefined>;
  scheduleProposalController: SkybotScheduleProposalController;
  nativeProvider?: "claude" | "codex" | "qwen" | "agy";
  ownerId: string;
  environment?: DevelopmentEnvironment;
  cloudState?: string;
  onCloseNativeTerminal: () => void;
}) {
  const queryClient = useQueryClient();
  return (
    <>
      {scheduleProposalController.activeProposal && (
        <Suspense fallback={null}>
          <LazySkybotScheduleProposalDialogHost controller={scheduleProposalController} />
        </Suspense>
      )}
      {projectSettingsTab && !assistant && project && !project.archived && cloudEnvironmentReady && (
        <Suspense fallback={null}>
          <ProjectSettingsDialog
            key={`${project.id}:${projectSettingsTab}`}
            workspaceId={workspaceId}
            environmentKey={executionEnvironmentScope}
            project={project}
            initialTab={projectSettingsTab}
            fallbackFocusRef={projectSettingsTab === "repositories" ? repositoryFocusRef : undefined}
            onClose={() => {
              if (projectSettingsTab === "repositories") pendingRepositoryReturnFocusRef.current = true;
              setProjectSettingsTab(undefined);
            }}
            onOpenProjectMemory={() => {
              setProjectSettingsTab(undefined);
              navigate(`/w/${encodeURIComponent(workspaceId)}/my-ai?section=skybot&tab=memory&memorySource=project&project=${encodeURIComponent(project.id)}&fromChat=1`);
            }}
            onReloadProject={async () => {
              const res = await onReloadProjects();
              return Array.isArray(res?.items) ? res.items.find((item) => item.id === project.id) : undefined;
            }}
            onUpdated={(updated) => {
              queryClient.setQueriesData<{ items: ChatProject[]; total: number }>(
                { queryKey: ["chat-projects", workspaceId] },
                (current) => {
                  if (!current || !Array.isArray(current.items)) return current;
                  const exists = current.items.some((item) => item.id === updated.id);
                  return exists
                    ? { ...current, items: current.items.map((item) => (item.id === updated.id ? updated : item)) }
                    : current;
                },
              );
              void queryClient.invalidateQueries({ queryKey: ["chat-projects", workspaceId] });
            }}
          />
        </Suspense>
      )}
      {nativeProvider && (
        <Suspense fallback={null}>
          <LazyNativeTerminalDrawer
            provider={nativeProvider}
            key={`${nativeProvider}/${workspaceId}/${ownerId}`}
            workspaceId={workspaceId}
            ownerId={ownerId}
            environment={environment}
            ready={cloudState === "ready"}
            onClose={onCloseNativeTerminal}
          />
        </Suspense>
      )}
    </>
  );
}
