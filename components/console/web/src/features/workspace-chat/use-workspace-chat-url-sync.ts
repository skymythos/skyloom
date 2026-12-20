import { useEffect, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import type { ChatProject } from "../../api/chat-projects";
import type { ChatDraftMetadata } from "../../components/workspace-chat-draft-provider";
import type { ThreadDetailView } from "../../components/project-thread-detail";
import { conversationFileScope, type EmbeddedAssistant } from "./workspace-chat-helpers";
import type { ConversationFileScope } from "../../lib/types";

export type ChatFileEntry = { targetId: string; scope: ConversationFileScope; version: number };

export type UseWorkspaceChatUrlSyncOptions = {
  assistant?: EmbeddedAssistant;
  hasThreadChat: boolean;
  requestedThreadWorkspace?: boolean;
  setThreadParams: Dispatch<SetStateAction<URLSearchParams>>;
  threadInfoView?: ThreadDetailView;
  onThreadInfoHandled?: () => void;
  threadFileEntry?: ChatFileEntry;
  handledFileEntryRef: MutableRefObject<number | undefined>;
  identitySuccess: boolean;
  workspaceId: string;
  projectId: string;
  conversationId: string;
  metadataKey: string;
  workspaceScope: string;
  executionEnvironmentScope: string;
  newDiscussion: boolean;
  requestedConversationType: string;
  cloudEnvironmentReady: boolean;
  project?: ChatProject;
  projectLoaded: boolean;
  boundProjectId?: string;
  machineId?: string;
  conversationLoaded: boolean;
  conversationNotFound: boolean;
  threadReadOnly: boolean;
  requestedProjectSettings: string | null;
  normalizeThreadRoute: boolean;
  threadId?: string;
  threadMainConversationId?: string;
  searchParams: URLSearchParams;
  setSearchParams: (next: URLSearchParams | ((current: URLSearchParams) => URLSearchParams), options?: { replace?: boolean }) => void;
  pendingEntryFocusRef: MutableRefObject<boolean>;
  pendingRepositoryReturnFocusRef: MutableRefObject<boolean>;
  fileEntry?: ChatFileEntry;
  setFileEntry: Dispatch<SetStateAction<ChatFileEntry | undefined>>;
  setFileScopeChoice: Dispatch<SetStateAction<{ key: string; value?: ConversationFileScope }>>;
  setWorkspacePanel: Dispatch<SetStateAction<{ scope: string; open: boolean; mounted: boolean; expandedFor?: string }>>;
  setLiveOpen: Dispatch<SetStateAction<boolean>>;
  setRevealChanges: (update: number | undefined | ((current: number | undefined) => number)) => void;
  setProjectSettingsTab: Dispatch<SetStateAction<"general" | "agents" | "repositories" | undefined>>;
  setPendingPrompt: Dispatch<SetStateAction<string>>;
  setInput: Dispatch<SetStateAction<string>>;
  updateDraftMetadata: (updater: (current: ChatDraftMetadata) => ChatDraftMetadata) => void;
  moveDraft: (id: string, targetProjectId?: string) => void;
  openWorkspace: () => void;
  mainConversationId?: string;
  targetMainProjectId?: string;
  resolvedProjectMainRef: MutableRefObject<{ projectId: string; conversationId: string } | undefined>;
  preparedContextTransitionRef: MutableRefObject<string>;
  moveComposerFilesContextRef: MutableRefObject<((id: string) => void) | undefined>;
};

/**
 * Consolidates workspace-chat route query parsing, legacy thread canonicalization,
 * deep-link parameter consumption, and workspace panel query synchronization.
 */
export function useWorkspaceChatUrlSync(opts: UseWorkspaceChatUrlSyncOptions) {
  const {
    assistant,
    hasThreadChat,
    requestedThreadWorkspace,
    setThreadParams,
    threadInfoView,
    onThreadInfoHandled,
    threadFileEntry,
    handledFileEntryRef,
    identitySuccess,
    workspaceId,
    projectId,
    conversationId,
    metadataKey,
    workspaceScope,
    executionEnvironmentScope,
    newDiscussion,
    requestedConversationType,
    cloudEnvironmentReady,
    project,
    projectLoaded,
    boundProjectId,
    machineId,
    conversationLoaded,
    conversationNotFound,
    threadReadOnly,
    requestedProjectSettings,
    normalizeThreadRoute,
    threadId,
    threadMainConversationId,
    searchParams,
    setSearchParams,
    pendingEntryFocusRef,
    pendingRepositoryReturnFocusRef,
    fileEntry,
    setFileEntry,
    setFileScopeChoice,
    setWorkspacePanel,
    setLiveOpen,
    setRevealChanges,
    setProjectSettingsTab,
    setPendingPrompt,
    setInput,
    updateDraftMetadata,
    moveDraft,
    openWorkspace,
    mainConversationId,
    targetMainProjectId,
    resolvedProjectMainRef,
    preparedContextTransitionRef,
    moveComposerFilesContextRef,
  } = opts;

  useEffect(() => {
    if (requestedThreadWorkspace === undefined) return;
    setThreadParams((current) => {
      if (current.has("workspace") === requestedThreadWorkspace) return current;
      const next = new URLSearchParams(current);
      if (requestedThreadWorkspace) next.set("workspace", "1");
      else next.delete("workspace");
      return next;
    });
  }, [requestedThreadWorkspace, setThreadParams]);

  useEffect(() => {
    if (!identitySuccess) return;
    if (threadInfoView === "delivery") setLiveOpen(true);
    else if (threadInfoView === "files" || threadInfoView === "diff") {
      openWorkspace();
      if (threadInfoView === "diff") setRevealChanges((current) => (current ?? 0) + 1);
    } else return;
    onThreadInfoHandled?.();
  }, [threadInfoView, identitySuccess]);

  useEffect(() => {
    if (!identitySuccess || !threadFileEntry || threadFileEntry.targetId !== conversationId || handledFileEntryRef.current === threadFileEntry.version) {
      return;
    }
    handledFileEntryRef.current = threadFileEntry.version;
    setFileScopeChoice({ key: workspaceScope, value: threadFileEntry.scope });
    openWorkspace();
  }, [threadFileEntry?.version, conversationId, metadataKey, identitySuccess]);

  useEffect(() => {
    if (!hasThreadChat && fileEntry && fileEntry.targetId !== conversationId) {
      setWorkspacePanel((current) =>
        current.scope === workspaceScope ? { ...current, open: false, expandedFor: undefined } : { scope: workspaceScope, open: false, mounted: false },
      );
    }
  }, [conversationId, fileEntry, hasThreadChat]);

  useEffect(() => {
    const keys = ["seed", "focus", "files", "employeeId", "directEmployeeId", "directEmployeeName", "agentCandidate", "agentVersion", "agentName"];
    if (!keys.some((key) => searchParams.has(key)) || (searchParams.has("files") && !identitySuccess)) return;
    if (searchParams.get("focus") === "1") pendingEntryFocusRef.current = true;
    const seed = searchParams.get("seed");
    if (seed) setInput((current) => current || seed);
    if (searchParams.has("files")) {
      const targetId = searchParams.get("thread") || conversationId;
      const scope = conversationFileScope(searchParams.get("files"), hasThreadChat ? "" : projectId);
      setFileEntry((previous) => ({ targetId, scope, version: (previous?.version ?? 0) + 1 }));
      if (targetId === conversationId) {
        setFileScopeChoice({ key: workspaceScope, value: scope });
        openWorkspace();
      }
    }
    const employeeId = searchParams.get("employeeId");
    const directEmployeeId = searchParams.get("directEmployeeId");
    const directEmployeeName = searchParams.get("directEmployeeName");
    const assetId = searchParams.get("agentCandidate");
    if (!assistant && (employeeId || directEmployeeId || assetId)) {
      updateDraftMetadata((current) => ({
        ...current,
        ...(directEmployeeId
          ? {
              employeeId: undefined,
              mention: {
                employeeId: directEmployeeId,
                agentAssetId: "",
                releaseVersion: "",
                displayName: directEmployeeName || directEmployeeId,
                description: "",
                scope: "",
              },
            }
          : employeeId
            ? { employeeId }
            : {}),
        ...(assetId
          ? {
              agentCandidate: {
                assetId,
                releaseVersion: searchParams.get("agentVersion") || undefined,
                displayName: searchParams.get("agentName") || undefined,
              },
            }
          : {}),
      }));
    }
    setSearchParams((current) => {
      const next = new URLSearchParams(current);
      for (const key of keys) next.delete(key);
      return next;
    }, { replace: true });
  }, [searchParams, metadataKey, setInput, updateDraftMetadata, identitySuccess]);

  useEffect(() => {
    if (cloudEnvironmentReady || assistant || hasThreadChat || newDiscussion || !project?.mainConversationId || conversationId) return;
    setSearchParams((current) => {
      if (current.get("conversation")) return current;
      const next = new URLSearchParams(current);
      next.set("conversation", project.mainConversationId!);
      return next;
    }, { replace: true });
  }, [cloudEnvironmentReady, assistant, hasThreadChat, newDiscussion, project?.mainConversationId, conversationId]);

  useEffect(() => {
    if (!conversationId || !conversationNotFound || hasThreadChat) return;
    setSearchParams(new URLSearchParams({ mode: requestedConversationType === "agent_session" ? "agent" : "assistant" }), { replace: true });
  }, [conversationId, conversationNotFound, hasThreadChat, requestedConversationType, setSearchParams]);

  useEffect(() => {
    if (!cloudEnvironmentReady || !projectLoaded || project?.archived || threadReadOnly) {
      pendingRepositoryReturnFocusRef.current = false;
      setProjectSettingsTab(undefined);
      return;
    }
    pendingRepositoryReturnFocusRef.current = false;
    setProjectSettingsTab(undefined);
  }, [workspaceId, executionEnvironmentScope, projectId, cloudEnvironmentReady, projectLoaded, project?.archived, threadReadOnly]);

  useEffect(() => {
    if (requestedProjectSettings !== "agents" || assistant || !project || project.archived || !cloudEnvironmentReady || threadReadOnly) return;
    setProjectSettingsTab("agents");
    setSearchParams((current) => {
      if (current.get("projectSettings") !== "agents") return current;
      const next = new URLSearchParams(current);
      next.delete("projectSettings");
      return next;
    }, { replace: true });
  }, [requestedProjectSettings, assistant, project, cloudEnvironmentReady, threadReadOnly, setSearchParams]);

  useEffect(() => {
    if (!normalizeThreadRoute || !project || !threadId) return;
    setSearchParams((current) => {
      if (current.get("conversation") !== conversationId || current.get("project") !== project.id) return current;
      const next = new URLSearchParams(current);
      if (threadMainConversationId) next.set("conversation", threadMainConversationId);
      else next.delete("conversation");
      next.set("thread", threadId);
      for (const key of ["panel", "manage", "new", "projectRole"]) next.delete(key);
      return next;
    }, { replace: true });
  }, [normalizeThreadRoute, project, conversationId, threadId, threadMainConversationId, setSearchParams]);

  useEffect(() => {
    if (!conversationId || !conversationLoaded || (boundProjectId ?? "") === projectId) return;
    moveDraft(conversationId, boundProjectId ?? "");
    setSearchParams((current) => {
      const next = new URLSearchParams(current);
      if (boundProjectId) next.set("project", boundProjectId);
      else next.delete("project");
      return next;
    }, { replace: true });
  }, [boundProjectId, conversationLoaded, conversationId, projectId, setSearchParams]);

  useEffect(() => {
    if (!assistant && machineId && executionEnvironmentScope !== `machine:${machineId}`) {
      const next = new URL(window.location.href);
      next.searchParams.set("environment", `machine:${machineId}`);
      window.location.replace(next.toString());
    }
  }, [Boolean(assistant), machineId, executionEnvironmentScope]);

  const requestedPrompt = !assistant && !conversationId ? searchParams.get("prompt") : null;
  useEffect(() => {
    if (!requestedPrompt) return;
    setInput(requestedPrompt);
    setSearchParams((current) => {
      current.delete("prompt");
      return current;
    }, { replace: true });
  }, [requestedPrompt, setInput, setSearchParams]);

  useEffect(() => {
    if (searchParams.get("new") === "1") setPendingPrompt("");
  }, [searchParams, setPendingPrompt]);

  useEffect(() => {
    if (!mainConversationId || conversationId || newDiscussion) return;
    if (targetMainProjectId) resolvedProjectMainRef.current = { projectId: targetMainProjectId, conversationId: mainConversationId };
    preparedContextTransitionRef.current = `${workspaceId}\u0000${mainConversationId}`;
    moveDraft(mainConversationId);
    moveComposerFilesContextRef.current?.(mainConversationId);
    setSearchParams(
      (current) => {
        const next = new URLSearchParams(current);
        next.set("conversation", mainConversationId);
        next.delete("new");
        return next;
      },
      { replace: true },
    );
  }, [mainConversationId, conversationId, newDiscussion]);
}
