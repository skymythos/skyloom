import { useCallback, useMemo, useRef, useState, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import { useConsoleStateQuery as useQuery, useConsoleStateQueryClient as useQueryClient } from "../../components/console-state-provider";
import { listProjectRepositories, listProjectRepositoryClones } from "../../api/chat-project-repositories";
import { listChatProjects } from "../../api/chat-projects";
import type { TriageFocusTarget } from "../../components/project-threads-board";
import type { ThreadDetailView } from "../../components/project-thread-detail";
import { useI18n } from "../../components/use-i18n";
import { hasConfiguredProjectRepositories, useProjectMainConversation } from "../../components/use-project-main-conversation";
import { useEnvironmentRechecking } from "../../components/use-environment-rechecking";
import { agentEnvironmentState, isSeamlessChatEnvironmentState } from "../../lib/agent-environment-readiness";
import { createCompanionFilesAccess } from "../../lib/companion-files-access";
import { type ExecutionEnvironment } from "../../lib/execution-environment";
import { useLocalDirectorySync } from "../../lib/local-chat-store/directory-sync";
import { getLocalConnectorStatus, localConnectorQueryKey } from "../../lib/local-connector-api";
import type { AgentActionMode, ChatConversationType, DevelopmentEnvironment } from "../../lib/types";
import { useProjectWorkbench } from "../../lib/use-project-workbench";
import type { EmbeddedAssistant } from "../workspace-chat/workspace-chat-helpers";
import type { ThreadChatContext } from "../workspace-chat/workspace-chat-thread-shell";
import {
  prepareProjectOrChatConversation,
  resolveQuickRepositoriesForPrepare,
  waitForPreparedConversationScope,
} from "./workspace-chat-preparation";

interface WorkspaceChatProjectsInput {
  assistant?: EmbeddedAssistant;
  threadChat?: ThreadChatContext;
  workspaceId: string;
  userId?: string;
  identitySuccess: boolean;
  conversationId: string;
  projectId: string;
  newDiscussion: boolean;
  environmentConversationType: ChatConversationType;
  executionEnvironment: ExecutionEnvironment;
  executionEnvironmentScope: string;
  machinesData?: DevelopmentEnvironment[];
  machinesPending: boolean;
  machinesError: boolean;
  searchParams: URLSearchParams;
  setSearchParams: (next: URLSearchParams | ((current: URLSearchParams) => URLSearchParams), options?: { replace?: boolean }) => void;
  quickChatDraft: { draftId?: string; repositories: Parameters<typeof resolveQuickRepositoriesForPrepare>[1]; localDirectories: Parameters<typeof prepareProjectOrChatConversation>[0]["localDirectories"] };
  employeeBlocked: boolean;
  runtimeIdRef: MutableRefObject<string | undefined>;
  mountedRef: MutableRefObject<boolean>;
  conversationScopeRef: MutableRefObject<string>;
  preparationAbortRef: MutableRefObject<AbortController | undefined>;
  firstResumeRef: MutableRefObject<boolean>;
  justPreparedConversationRef: MutableRefObject<string>;
  setPendingFirstPreparation: Dispatch<SetStateAction<{ scope: string; conversationId: string; kind: "send" | "mention" } | undefined>>;
  setInspectorOpen: (open: boolean) => void;
  cloudEnvironmentAvailableRef: MutableRefObject<boolean>;
  cloudChatAccessibleRef: MutableRefObject<boolean>;
  assertThreadWritable: () => void;
  newDraftScope?: string;
}

/**
 * Manages environment readiness, companion file access, workspace projects, main workbench, and conversation preparation.
 */
export function useWorkspaceChatProjects(input: WorkspaceChatProjectsInput) {
  const {
    assistant,
    threadChat,
    workspaceId,
    userId,
    identitySuccess,
    conversationId,
    projectId,
    newDiscussion,
    environmentConversationType,
    executionEnvironment,
    executionEnvironmentScope,
    machinesData,
    machinesPending,
    machinesError,
    searchParams,
    setSearchParams,
    quickChatDraft,
    employeeBlocked,
    runtimeIdRef,
    mountedRef,
    conversationScopeRef,
    preparationAbortRef,
    firstResumeRef,
    justPreparedConversationRef,
    setPendingFirstPreparation,
    setInspectorOpen,
    cloudEnvironmentAvailableRef,
    cloudChatAccessibleRef,
    assertThreadWritable,
    newDraftScope,
  } = input;

  const { t } = useI18n();
  const queryClient = useQueryClient();

  const cloudState = agentEnvironmentState(machinesData?.[0], machinesPending, machinesError);
  const activeMachine = machinesData?.[0];
  const isCompanionEnvironment = Boolean(!assistant && environmentConversationType === "agent_session" && executionEnvironment.kind === "cloud" && activeMachine?.tier === "companion");
  const companionStatusQuery = useQuery({
    queryKey: localConnectorQueryKey,
    queryFn: getLocalConnectorStatus,
    enabled: Boolean(isCompanionEnvironment && conversationId),
    retry: false,
    staleTime: 15_000,
  });
  const companionPrimaryDir = companionStatusQuery.data?.dispatchedDirectories?.[0];
  const companionFilesAccess = useMemo(
    () =>
      isCompanionEnvironment && conversationId
        ? createCompanionFilesAccess({
            workspaceId,
            conversationId,
            directoryId: companionPrimaryDir?.id ?? "",
            directoryLabel: companionPrimaryDir?.label || t("skybot.localConnector.defaultFallbackWorkspaceLabel"),
          })
        : undefined,
    [isCompanionEnvironment, workspaceId, conversationId, companionPrimaryDir?.id, companionPrimaryDir?.label, t],
  );
  const companionRepositoryAccess = companionFilesAccess?.repository;
  const cloudEnvironmentReady = Boolean(assistant) || environmentConversationType !== "agent_session" || executionEnvironment.kind !== "cloud" || cloudState === "ready";
  const cloudChatAccessible = Boolean(assistant) || environmentConversationType !== "agent_session" || executionEnvironment.kind !== "cloud" || isSeamlessChatEnvironmentState(cloudState, machinesData?.[0]);
  cloudEnvironmentAvailableRef.current = cloudEnvironmentReady;
  const environmentRechecking = useEnvironmentRechecking(identitySuccess ? userId ?? "" : "", workspaceId, executionEnvironmentScope, cloudState, machinesData?.[0]);
  cloudChatAccessibleRef.current = cloudChatAccessible && !environmentRechecking;

  const quickRepositoryScope = JSON.stringify([userId, workspaceId, executionEnvironmentScope, quickChatDraft.draftId, quickChatDraft.repositories]);
  const [repositoryValidity, setRepositoryValidity] = useState<{ scope: string; valid: boolean }>();
  const onRepositoryValidityChange = useCallback(
    (valid: boolean) => setRepositoryValidity((current) => (current?.scope === quickRepositoryScope && current.valid === valid ? current : { scope: quickRepositoryScope, valid })),
    [quickRepositoryScope],
  );
  const quickRepositoriesValid = isCompanionEnvironment || !quickChatDraft.repositories.length || (repositoryValidity?.scope === quickRepositoryScope && repositoryValidity.valid);

  const resolvedProjectMainRef = useRef<{ projectId: string; conversationId: string } | undefined>(undefined);
  const projectsQueryKey = ["chat-projects", workspaceId, executionEnvironmentScope] as const;
  const projects = useQuery({
    queryKey: projectsQueryKey,
    queryFn: () => listChatProjects(workspaceId, executionEnvironment),
    enabled: Boolean(workspaceId && !assistant && (projectId || (!threadChat && environmentConversationType === "agent_session")) && cloudChatAccessible),
    retry: false,
    staleTime: 0,
  });
  useLocalDirectorySync({
    enabled: Boolean(workspaceId && !assistant && userId && cloudChatAccessible),
    userId,
    workspaceId,
    environmentKey: executionEnvironmentScope,
    kind: "projects",
    queryKey: projectsQueryKey,
    queryClient,
    data: projects.data,
  });

  const project = Array.isArray(projects.data?.items) ? projects.data.items.find((item) => item.id === projectId) : undefined;
  const projectMainSelected = Boolean(
    !assistant &&
      !threadChat &&
      !newDiscussion &&
      project &&
      (!conversationId ||
        project.mainConversationId === conversationId ||
        (!project.mainConversationId && resolvedProjectMainRef.current?.projectId === project.id && resolvedProjectMainRef.current.conversationId === conversationId)),
  );
  const mainWorkbench = useProjectWorkbench({
    workspaceId,
    projectId: project?.id ?? "",
    parentConversationId: conversationId,
    environment: executionEnvironment,
    enabled: Boolean(projectMainSelected && project && conversationId),
  });
  const threadsPanelOpen = projectMainSelected && (searchParams.get("manage") === "threads" || (searchParams.get("panel") === "threads" && !searchParams.get("thread")));
  const updateThreadPanel = (updates: Record<string, string | undefined>, replace = false) =>
    setSearchParams(
      (current) => {
        const next = new URLSearchParams(current);
        for (const [key, value] of Object.entries(updates)) {
          if (value) next.set(key, value);
          else next.delete(key);
        }
        return next;
      },
      { replace },
    );
  const [overviewFocus, setOverviewFocus] = useState<TriageFocusTarget>();
  const closeThreadPanel = () => updateThreadPanel({ panel: undefined, manage: undefined });
  const openThreadsPanel = () => {
    setInspectorOpen(false);
    updateThreadPanel({ manage: "threads", panel: undefined, thread: undefined, threadView: undefined, workspace: undefined });
  };
  const openOverviewFromA2ui = (targetThreadId?: string, view?: ThreadDetailView) => {
    if (targetThreadId) setOverviewFocus((prev) => ({ threadId: targetThreadId, view, nonce: (prev?.nonce ?? 0) + 1 }));
    openThreadsPanel();
  };

  const targetMainProject = !cloudEnvironmentReady || assistant || threadChat || employeeBlocked || newDiscussion ? undefined : project;
  const projectRepositoriesForMain = useQuery({
    queryKey: ["project-repositories", workspaceId, executionEnvironmentScope, targetMainProject?.id],
    queryFn: () => listProjectRepositories(workspaceId, targetMainProject!.id, executionEnvironmentScope),
    enabled: Boolean(workspaceId && targetMainProject && !targetMainProject.archived && !conversationId && !targetMainProject.mainConversationId && !hasConfiguredProjectRepositories(targetMainProject)),
    retry: false,
  });
  const projectCloneJobsForMain = useQuery({
    queryKey: ["project-repository-clones", workspaceId, executionEnvironmentScope, targetMainProject?.id],
    queryFn: () => listProjectRepositoryClones(workspaceId, targetMainProject!.id, executionEnvironmentScope),
    enabled: false,
  });
  const detachedProjectRepos = new Set([
    ...(targetMainProject?.detachedRepositories ?? []),
    ...(projectRepositoriesForMain.data?.detachedRepositories ?? []),
  ]);
  const hasDynamicProjectRepositories = Boolean(
    projectRepositoriesForMain.data?.repositories.some((repo) => !detachedProjectRepos.has(repo.path)) ||
      projectRepositoriesForMain.data?.cloneProgress?.some((item) => !detachedProjectRepos.has(item.path.replace(/^repositories\//, ""))) ||
      projectCloneJobsForMain.data?.jobs.some(
        (job) => (job.state === "queued" || job.state === "running" || job.state === "succeeded") && !detachedProjectRepos.has(job.path.replace(/^repositories\//, "")),
      ),
  );
  const mainConversation = useProjectMainConversation(workspaceId, targetMainProject, conversationId, executionEnvironment, hasDynamicProjectRepositories);
  if (mainConversation.data && targetMainProject) {
    resolvedProjectMainRef.current = { projectId: targetMainProject.id, conversationId: mainConversation.data };
  }
  const moveComposerFilesContextRef = useRef<((id: string) => void) | undefined>(undefined);
  const preparedContextTransition = useRef("");

  const prepareConversation = (
    key: string,
    repositories = resolveQuickRepositoriesForPrepare(projectId, quickChatDraft.repositories),
    localDirectories = projectId ? [] : quickChatDraft.localDirectories,
    requestedActionMode?: AgentActionMode,
  ) =>
    prepareProjectOrChatConversation({
      assertThreadWritable,
      cloudEnvironmentAvailableRef,
      projectId,
      quickRepositoriesValid,
      project,
      newDiscussion,
      workspaceId,
      executionEnvironment,
      runtimeId: runtimeIdRef.current,
      key,
      repositories,
      localDirectories,
      requestedActionMode,
    });

  conversationScopeRef.current = `${workspaceId}\u0000${executionEnvironmentScope}\u0000${conversationId || JSON.stringify([projectId, newDraftScope ?? "main"])}`;
  const waitForPreparedConversation = (targetConversationId: string, requestScope: string, kind: "send" | "mention") =>
    waitForPreparedConversationScope({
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
    });

  return {
    cloudState,
    activeMachine,
    isCompanionEnvironment,
    companionFilesAccess,
    companionRepositoryAccess,
    cloudEnvironmentReady,
    cloudChatAccessible,
    environmentRechecking,
    onRepositoryValidityChange,
    quickRepositoriesValid,
    resolvedProjectMainRef,
    projects,
    project,
    projectMainSelected,
    mainWorkbench,
    threadsPanelOpen,
    updateThreadPanel,
    overviewFocus,
    closeThreadPanel,
    openThreadsPanel,
    openOverviewFromA2ui,
    targetMainProject,
    mainConversation,
    moveComposerFilesContextRef,
    preparedContextTransition,
    prepareConversation,
    waitForPreparedConversation,
  };
}
