import type { MutableRefObject } from "react";
import type { NavigateFunction } from "react-router-dom";
import { prepareChatConversation } from "../../lib/http-api";
import { getChatConversationPreparation } from "../../api/chat-conversation-preparation";
import { prepareProjectMainConversation } from "../../components/use-project-main-conversation";
import { quickChatRepositoryBindings } from "../../components/quick-chat-repositories";
import type { GitRepositoryDraft } from "../../lib/use-git-catalog";
import { taskRequestState } from "../../lib/task-request-navigation";
import { LocalizedError } from "../../lib/i18n-errors";
import { waitForPreparationPoll } from "../../features/workspace-chat/workspace-chat-helpers";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import type { SessionInspectorTab } from "../../features/workspace-chat/agent-session-inspector";
import type { ChatProject } from "../../api/chat-projects";
import type {
  AgentActionMode,
  ChatConversationMessage,
  ChatLocalDirectoryBinding,
  ChatRepositoryBinding,
} from "../../lib/types";

export function prepareProjectOrChatConversation({
  assertThreadWritable,
  cloudEnvironmentAvailableRef,
  projectId,
  quickRepositoriesValid,
  project,
  newDiscussion,
  workspaceId,
  executionEnvironment,
  runtimeId,
  key,
  repositories,
  localDirectories,
  requestedActionMode,
}: {
  assertThreadWritable: () => void;
  cloudEnvironmentAvailableRef: MutableRefObject<boolean>;
  projectId: string;
  quickRepositoriesValid: boolean;
  project?: ChatProject;
  newDiscussion: boolean;
  workspaceId: string;
  executionEnvironment: ExecutionEnvironment;
  runtimeId?: string;
  key: string;
  repositories: ChatRepositoryBinding[];
  localDirectories: ChatLocalDirectoryBinding[];
  requestedActionMode?: AgentActionMode;
}) {
  assertThreadWritable();
  if (!cloudEnvironmentAvailableRef.current) throw new LocalizedError("chat.preparation.waiting");
  if (!projectId && !quickRepositoriesValid) throw new LocalizedError("chat.quickRepositories.invalid");
  return project && !newDiscussion
    ? prepareProjectMainConversation(workspaceId, project.id, executionEnvironment, undefined, requestedActionMode)
    : !projectId && localDirectories.length
      ? prepareChatConversation(workspaceId, key, runtimeId, undefined, executionEnvironment, repositories.length ? repositories : undefined, undefined, localDirectories, requestedActionMode)
      : requestedActionMode
        ? prepareChatConversation(workspaceId, key, runtimeId, projectId || undefined, executionEnvironment, !projectId && repositories.length ? repositories : undefined, newDiscussion ? "discussion" : undefined, undefined, requestedActionMode)
        : prepareChatConversation(workspaceId, key, runtimeId, projectId || undefined, executionEnvironment, !projectId && repositories.length ? repositories : undefined, newDiscussion ? "discussion" : undefined);
}

export async function waitForPreparedConversationScope({
  targetConversationId,
  requestScope,
  kind,
  workspaceId,
  executionEnvironmentScope,
  mountedRef,
  conversationScopeRef,
  cloudEnvironmentAvailableRef,
  preparationAbortRef,
  firstResumeRef,
  justPreparedConversationRef,
  setPendingFirstPreparation,
}: {
  targetConversationId: string;
  requestScope: string;
  kind: "send" | "mention";
  workspaceId: string;
  executionEnvironmentScope: string;
  mountedRef: MutableRefObject<boolean>;
  conversationScopeRef: MutableRefObject<string>;
  cloudEnvironmentAvailableRef: MutableRefObject<boolean>;
  preparationAbortRef: MutableRefObject<AbortController | undefined>;
  firstResumeRef: MutableRefObject<boolean>;
  justPreparedConversationRef: MutableRefObject<string>;
  setPendingFirstPreparation: (value: { scope: string; conversationId: string; kind: "send" | "mention" } | undefined) => void;
}) {
  preparationAbortRef.current?.abort();
  const controller = new AbortController();
  preparationAbortRef.current = controller;
  firstResumeRef.current = false;
  setPendingFirstPreparation({ scope: requestScope, conversationId: targetConversationId, kind });
  try {
    for (;;) {
      if (!mountedRef.current || controller.signal.aborted || requestScope !== conversationScopeRef.current) {
        throw new LocalizedError("chat.workspaceChatPage.sessionSwitchedAndTeamLaunchStopped");
      }
      if (!cloudEnvironmentAvailableRef.current) throw new LocalizedError("chat.preparation.waiting");
      const status = await getChatConversationPreparation(workspaceId, targetConversationId, executionEnvironmentScope, controller.signal);
      if (!mountedRef.current || controller.signal.aborted || requestScope !== conversationScopeRef.current) {
        throw new LocalizedError("chat.workspaceChatPage.sessionSwitchedAndTeamLaunchStopped");
      }
      if (!cloudEnvironmentAvailableRef.current) throw new LocalizedError("chat.preparation.waiting");
      if (status.state === "ready" && status.resources.every((resource) => resource.state === "ready")) {
        justPreparedConversationRef.current = targetConversationId;
        break;
      }
      if (status.state === "failed") throw new LocalizedError("chat.preparation.failed");
      await waitForPreparationPoll(controller.signal);
    }
    if (!mountedRef.current || controller.signal.aborted || requestScope !== conversationScopeRef.current) {
      throw new LocalizedError("chat.workspaceChatPage.sessionSwitchedAndTeamLaunchStopped");
    }
    setPendingFirstPreparation(undefined);
  } finally {
    if (preparationAbortRef.current === controller) preparationAbortRef.current = undefined;
  }
}

export function resolveQuickRepositoriesForPrepare(
  projectId: string,
  repositories: GitRepositoryDraft[],
): ChatRepositoryBinding[] {
  return projectId ? [] : quickChatRepositoryBindings(repositories);
}

export function navigateForChatAction(
  navigate: NavigateFunction,
  workspaceId: string,
  action: NonNullable<ChatConversationMessage["action"]>,
  prompt: string,
) {
  if (action === "machine") navigate(`/w/${workspaceId}/development-environments`);
  else if (action === "knowledge") navigate(`/w/${workspaceId}/knowledge`);
  else if (action === "serverless") navigate(`/w/${workspaceId}/agent-runs`);
  else navigate(`/w/${workspaceId}/tasks/new`, { state: taskRequestState(workspaceId, prompt) });
}

export function openWorkspaceSessionInspector({
  tab,
  platformResourcesBusy,
  platformResourcesActiveId,
  closePlatformStore,
  threadWorkspaceOpen,
  setThreadWorkspace,
  threadsPanelOpen,
  closeThreadPanel,
  workspaceReturnRef,
  sessionToolReturnRef,
  fileTriggerRef,
  openWorkspace,
  setInspectorTab,
  setInspectorOpen,
}: {
  tab: SessionInspectorTab;
  platformResourcesBusy: string[];
  platformResourcesActiveId?: string;
  closePlatformStore: () => void;
  threadWorkspaceOpen: boolean;
  setThreadWorkspace: (open: boolean) => void;
  threadsPanelOpen: boolean;
  closeThreadPanel: () => void;
  workspaceReturnRef: MutableRefObject<HTMLElement | null>;
  sessionToolReturnRef: MutableRefObject<HTMLElement | null>;
  fileTriggerRef: MutableRefObject<HTMLButtonElement | null>;
  openWorkspace: () => void;
  setInspectorTab: (tab: Exclude<SessionInspectorTab, "files">) => void;
  setInspectorOpen: (open: boolean) => void;
}) {
  if (platformResourcesBusy.includes(platformResourcesActiveId ?? "")) return;
  closePlatformStore();
  if (threadWorkspaceOpen) setThreadWorkspace(false);
  if (threadsPanelOpen) closeThreadPanel();
  if (tab === "files") {
    workspaceReturnRef.current = sessionToolReturnRef.current ?? fileTriggerRef.current;
    sessionToolReturnRef.current = null;
    openWorkspace();
  } else {
    setInspectorTab(tab);
    setInspectorOpen(true);
  }
}

export function createWorkspaceInspectorControls(input: {
  inspectorTab: Exclude<SessionInspectorTab, "files">;
  sessionToolReturnRef: MutableRefObject<HTMLElement | null>;
  collaborationTriggerRef: MutableRefObject<HTMLButtonElement | null>;
  sessionToolsTriggerRef: MutableRefObject<HTMLButtonElement | null>;
  fileTriggerRef: MutableRefObject<HTMLButtonElement | null>;
  liveTriggerRef: MutableRefObject<HTMLButtonElement | null>;
  pendingSessionToolRef: MutableRefObject<(() => void) | undefined>;
  setLiveOpen: (open: boolean) => void;
}) {
  const returnSessionToolFocus = () => {
    (input.sessionToolReturnRef.current ??
      (input.inspectorTab === "collaboration"
        ? input.collaborationTriggerRef.current ?? input.fileTriggerRef.current
        : input.sessionToolsTriggerRef.current ?? input.fileTriggerRef.current))?.focus();
    input.sessionToolReturnRef.current = null;
  };
  const finishSessionToolHandoff = (event: Event) => {
    const openTool = input.pendingSessionToolRef.current;
    if (!openTool) return;
    event.preventDefault();
    input.pendingSessionToolRef.current = undefined;
    // 等菜单卸载后再挂载工具，避免菜单恢复焦点把新浮卡当成外部点击关闭。
    window.requestAnimationFrame(openTool);
  };
  const openToolFromLive = (openTool: () => void) => {
    input.pendingSessionToolRef.current = openTool;
    input.sessionToolReturnRef.current = input.liveTriggerRef.current;
    input.setLiveOpen(false);
  };
  return { returnSessionToolFocus, finishSessionToolHandoff, openToolFromLive };
}
