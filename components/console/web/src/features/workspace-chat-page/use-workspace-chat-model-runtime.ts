import { useMemo, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import { useConsoleStateQuery as useQuery } from "../../components/console-state-provider";
import { acpWorkModeConfiguration } from "../../components/agent-acp-timeline";
import { AgentAvatar, AssistantAvatar } from "../../components/agent-avatar";
import { chatModelKey, useChatModelChoice } from "../../components/chat-model-picker";
import { useNativeThinking } from "../../components/native-model-picker";
import { useChatConfiguration } from "../../components/use-chat-configuration";
import { PROJECT_MAIN_PREFERENCE_KEY, useChatExecutionPreferences } from "../../components/use-chat-execution-preferences";
import { useI18n } from "../../components/use-i18n";
import type { ChatAgentMention } from "../../components/chat-prompt-input";
import type { ChatProject, ChatProjectThread } from "../../api/chat-projects";
import type { ExecutionEnvironment } from "../../lib/execution-environment";
import { listServerlessFunctions, listTasks } from "../../lib/http-api";
import { adaptivePollInterval } from "../../lib/query-feedback";
import { hasActiveTasks } from "../../lib/task-polling";
import type { AgentWorkMode, ChatConversationDetail, ChatConversationType } from "../../lib/types";
import type { EmbeddedAssistant } from "../workspace-chat/workspace-chat-helpers";
import type { ThreadChatContext } from "../workspace-chat/workspace-chat-thread-shell";

interface WorkspaceChatModelRuntimeInput {
  assistant?: EmbeddedAssistant;
  threadChat?: ThreadChatContext;
  workspaceId: string;
  userId?: string;
  identityPending: boolean;
  conversationId: string;
  projectId: string;
  project?: ChatProject;
  projectMainSelected: boolean;
  projectsPending: boolean;
  newDiscussion: boolean;
  isAgentSession: boolean;
  conversationType: ChatConversationType;
  conversationData?: ChatConversationDetail;
  conversationQueryPending: boolean;
  thread?: ChatProjectThread;
  executionEnvironment: ExecutionEnvironment;
  executionEnvironmentScope: string;
  cloudChatAccessible: boolean;
  environmentRechecking: boolean;
  selectedEmployeeId?: string;
  selectedMention?: ChatAgentMention;
  employeeBlocked: boolean;
  searchParams: URLSearchParams;
  setSearchParams: (next: URLSearchParams | ((current: URLSearchParams) => URLSearchParams), options?: { replace?: boolean }) => void;
  newDraftScope?: string;
  newRuntimeScope: string;
  runtimeChoices: Record<string, string>;
  setRuntimeChoices: Dispatch<SetStateAction<Record<string, string>>>;
  moveModelSelectionRef: MutableRefObject<((id: string) => void) | undefined>;
  workModeDirtyRef: MutableRefObject<boolean>;
  workModeValueRef: MutableRefObject<AgentWorkMode>;
  setWorkMode: Dispatch<SetStateAction<AgentWorkMode>>;
  workflowPanelOpen: boolean;
  workflowTaskIds: string[];
}

/**
 * Resolves runtime locking, model selection, native thinking modes, and workspace task/serverless polling.
 */
export function useWorkspaceChatModelRuntime(input: WorkspaceChatModelRuntimeInput) {
  const {
    assistant,
    threadChat,
    workspaceId,
    userId,
    identityPending,
    conversationId,
    projectId,
    project,
    projectMainSelected,
    projectsPending,
    newDiscussion,
    isAgentSession,
    conversationType,
    conversationData,
    conversationQueryPending,
    thread,
    executionEnvironment,
    executionEnvironmentScope,
    cloudChatAccessible,
    environmentRechecking,
    selectedEmployeeId,
    selectedMention,
    employeeBlocked,
    searchParams,
    setSearchParams,
    newDraftScope,
    newRuntimeScope,
    runtimeChoices,
    setRuntimeChoices,
    moveModelSelectionRef,
    workModeDirtyRef,
    workModeValueRef,
    setWorkMode,
    workflowPanelOpen,
    workflowTaskIds,
  } = input;

  const { t } = useI18n();
  const creationStageOne = assistant?.creationStageOne;
  const isPageAssistant = assistant?.surface === "page";
  const ConversationAvatar = isAgentSession ? AgentAvatar : AssistantAvatar;
  const isPromptEntry = isAgentSession && !conversationId;
  const isCenteredAgentEmpty = isAgentSession && !assistant && !threadChat;
  const isCenteredCreationEmpty = Boolean(creationStageOne);
  const isCenteredEmpty = isCenteredAgentEmpty || isCenteredCreationEmpty || isPageAssistant;
  const latestConversationTurn = conversationData?.turns?.at(-1);
  const legacyProtocol = latestConversationTurn?.model?.protocol;
  const legacyRuntimeId =
    latestConversationTurn?.model?.source === "subscription"
      ? "pi"
      : legacyProtocol === "anthropic-messages"
        ? "claude"
        : legacyProtocol === "openai-responses"
          ? "codex"
          : undefined;
  const retiredTargetReason = executionEnvironment.kind === "machine" ? t("chat.workspaceChatPage.localConnectorRetired") : undefined;

  const projectMainPending = Boolean(!assistant && !threadChat && !newDiscussion && projectId && !conversationId && projectsPending);
  const isProjectMainComposer = projectMainSelected || projectMainPending;
  const hasConversationActivity = Boolean(conversationData?.turns?.length || conversationData?.messages?.length);
  const conversationBinding = conversationData?.conversation;
  const isNewDiscussionScope = Boolean(
    isAgentSession &&
      !assistant &&
      !selectedEmployeeId &&
      !searchParams.get("groupChat") &&
      executionEnvironment.kind !== "machine" &&
      (newDiscussion ||
        (!hasConversationActivity &&
          ((conversationBinding?.projectRole === "discussion" && !conversationBinding.runtimeId) ||
            (threadChat?.thread.kind === "discussion" && !thread?.modelRef && !conversationBinding?.runtimeId)))),
  );
  const runtimeFrozen = Boolean(
    conversationId && (hasConversationActivity || isProjectMainComposer || (Boolean(threadChat) && !isNewDiscussionScope)),
  );
  const personalProviderCandidate =
    isAgentSession &&
    !assistant &&
    !threadChat &&
    !newDiscussion &&
    (!projectId || projectMainSelected) &&
    !selectedEmployeeId &&
    !selectedMention &&
    !searchParams.get("groupChat") &&
    !employeeBlocked &&
    executionEnvironment.kind !== "machine";
  const personalProviderScope =
    personalProviderCandidate &&
    (!conversationId ||
      Boolean(
        conversationBinding &&
          conversationBinding.userId === userId &&
          !conversationBinding.threadId &&
          !conversationBinding.parentConversationId &&
          !conversationBinding.machineId &&
          !conversationBinding.originChannel &&
          conversationBinding.projectRole !== "discussion" &&
          !conversationData?.turns?.some((turn) => turn.instructions?.sources.some((source) => source.kind === "employee_assignment")),
      ))
      ? "personal_skybot"
      : undefined;
  const waitingForModelScope = personalProviderCandidate && Boolean(conversationId) && (conversationQueryPending || identityPending);

  const runtimePreferenceConfig = useChatConfiguration({
    workspaceId,
    environment: executionEnvironment,
    purpose: personalProviderScope,
    enabled: isAgentSession && !employeeBlocked && !waitingForModelScope,
  });
  const runtimePreferences = useChatExecutionPreferences(workspaceId, runtimePreferenceConfig.data?.executionPreferences);
  const availableRuntimes = runtimePreferenceConfig.data?.runtimes;
  const quickChatPreferenceScope = Boolean(
    isAgentSession &&
      !assistant &&
      !projectId &&
      !threadChat &&
      !selectedEmployeeId &&
      !searchParams.get("groupChat") &&
      executionEnvironment.kind !== "machine" &&
      (!conversationBinding ||
        (!conversationBinding.projectId && !conversationBinding.threadId && !conversationBinding.parentConversationId && !conversationBinding.originChannel)),
  );
  const projectMainPreferenceScope = Boolean(isAgentSession && !assistant && isProjectMainComposer && executionEnvironment.kind !== "machine");
  const inheritPersonalPreference = quickChatPreferenceScope || isNewDiscussionScope;
  const preferredDefaultRuntimeId = runtimePreferences.preferences?.defaultRuntimeId;
  const validPreferredRuntimeId =
    preferredDefaultRuntimeId && (!availableRuntimes || availableRuntimes.some((item) => item.runtimeId === preferredDefaultRuntimeId))
      ? preferredDefaultRuntimeId
      : undefined;
  const runtimeChoiceScope = conversationId ? `conversation:${workspaceId}/${conversationId}` : newRuntimeScope;
  const explicitRuntimeChoice = runtimeChoices[runtimeChoiceScope] ?? runtimeChoices[newRuntimeScope];
  const newRuntimeId = employeeBlocked
    ? undefined
    : isProjectMainComposer
      ? "pi"
      : explicitRuntimeChoice ??
        (inheritPersonalPreference ? validPreferredRuntimeId : undefined) ??
        (availableRuntimes?.length && !availableRuntimes.some((item) => item.runtimeId === "pi") ? availableRuntimes[0]?.runtimeId : "pi");

  const runtimeId = isAgentSession
    ? runtimeFrozen
      ? conversationData?.conversation.runtimeId || legacyRuntimeId || newRuntimeId
      : explicitRuntimeChoice || conversationData?.conversation.runtimeId || legacyRuntimeId || newRuntimeId
    : undefined;

  const modelChoice = useChatModelChoice(
    workspaceId,
    conversationId,
    conversationType,
    runtimeId,
    conversationData?.turns,
    !employeeBlocked && !waitingForModelScope,
    thread?.modelRef,
    `${executionEnvironmentScope}/${projectId}/${newDraftScope ?? ""}`,
    executionEnvironment,
    personalProviderScope,
    Boolean(personalProviderScope && !projectId),
    {
      applyUserPreference: quickChatPreferenceScope || projectMainPreferenceScope || isNewDiscussionScope,
      preferenceKey: projectMainPreferenceScope ? PROJECT_MAIN_PREFERENCE_KEY : runtimeId,
      controller: runtimePreferences,
    },
  );
  moveModelSelectionRef.current = modelChoice.moveSelectionToConversation;

  const setNewRuntimeId = (nextId: string) => {
    if (runtimeFrozen) return;
    setRuntimeChoices((current) => ({ ...current, [runtimeChoiceScope]: nextId, ...(!conversationId ? { [newRuntimeScope]: nextId } : {}) }));
    if (!hasConversationActivity && modelChoice.hasExplicitSelection && modelChoice.model) {
      const targetModels =
        runtimePreferenceConfig.data?.runtimeConfigurations?.find((item) => item.runtimeId === nextId)?.availableModels?.models ??
        runtimePreferenceConfig.data?.availableModels?.models;
      if (targetModels?.some((item) => chatModelKey(item.modelRef) === chatModelKey(modelChoice.model))) {
        modelChoice.copySelectionToRuntime(nextId);
      }
    }
  };

  const nativeTerminalEligible =
    isPromptEntry && !assistant && !projectId && !threadChat && !newDiscussion && !selectedEmployeeId && !selectedMention && !searchParams.get("groupChat") && executionEnvironment.kind === "cloud";
  const nativeProvider: "codex" | "claude" | "qwen" | "agy" | undefined = nativeTerminalEligible
    ? searchParams.get("codex") === "1"
      ? "codex"
      : searchParams.get("claudeCode") === "1"
        ? "claude"
        : searchParams.get("qwenCode") === "1"
          ? "qwen"
          : searchParams.get("agy") === "1"
            ? "agy"
            : undefined
    : undefined;
  const closeNativeTerminal = () =>
    setSearchParams(
      (current) => {
        const next = new URLSearchParams(current);
        next.delete("claudeCode");
        next.delete("codex");
        next.delete("qwenCode");
        next.delete("agy");
        return next;
      },
      { replace: true },
    );

  const runtimeUnavailable = !modelChoice.runtimeCatalog.isPending && !modelChoice.runtimeCatalog.isError && !modelChoice.runtimeCatalog.data?.some((item) => item.runtimeId === runtimeId);
  const requestedModel = isAgentSession && executionEnvironment.kind !== "machine" ? modelChoice.model : undefined;
  const nativeThinking = useNativeThinking({
    workspaceId,
    conversationId,
    runtimeId,
    model: requestedModel,
    environment: executionEnvironment,
    purpose: personalProviderScope,
    extraScope: conversationId ? undefined : `${projectId}/${newDraftScope ?? ""}`,
    enabled: isAgentSession && !retiredTargetReason && !employeeBlocked,
    previous:
      chatModelKey(requestedModel) ===
      chatModelKey(latestConversationTurn?.model ? { gatewayId: latestConversationTurn.model.gatewayId, model: latestConversationTurn.model.logicalModel } : undefined)
        ? latestConversationTurn?.thinking
        : undefined,
  });

  const latestWorkModeConfiguration = useMemo(() => acpWorkModeConfiguration(conversationData?.events, latestConversationTurn?.id), [conversationData?.events, latestConversationTurn?.id]);
  const recoveredWorkMode = latestWorkModeConfiguration?.currentWorkMode ?? latestConversationTurn?.workMode ?? "default";
  const workModeScope = `${workspaceId}\u0000${conversationId || "new"}\u0000${runtimeId || ""}`;
  const planningModeSupported = Boolean(
    isAgentSession &&
      (latestWorkModeConfiguration
        ? latestWorkModeConfiguration.workModes.some((mode) => mode.id === "plan")
        : nativeThinking.query.data?.workModes
          ? nativeThinking.query.data.workModes.some((mode) => mode.id === "plan")
          : modelChoice.runtimeCatalog.data?.some((runtime) => runtime.runtimeId === runtimeId && runtime.workModes?.some((mode) => mode.id === "plan"))),
  );
  const chooseWorkMode = (mode: AgentWorkMode) => {
    workModeDirtyRef.current = true;
    workModeValueRef.current = mode;
    setWorkMode(mode);
  };

  const promptSetupPending = isPromptEntry && (!cloudChatAccessible || environmentRechecking);
  const tasks = useQuery({
    queryKey: ["tasks", workspaceId],
    queryFn: () => listTasks(workspaceId),
    enabled: Boolean(workspaceId) && isAgentSession,
    refetchInterval: adaptivePollInterval({
      baseMs: 2_000,
      maxMs: 20_000,
      when: (query) => hasActiveTasks(query.state.data) || (workflowPanelOpen && workflowTaskIds.some((taskId) => !query.state.data?.some((task: { taskId: string }) => task.taskId === taskId))),
    }),
  });
  const serverless = useQuery({
    queryKey: ["serverless", workspaceId, "functions"],
    queryFn: () => listServerlessFunctions(workspaceId),
    enabled: Boolean(workspaceId) && isAgentSession,
    staleTime: 60_000,
    refetchInterval: false,
  });

  return {
    creationStageOne,
    isPageAssistant,
    ConversationAvatar,
    isPromptEntry,
    isCenteredAgentEmpty,
    isCenteredCreationEmpty,
    isCenteredEmpty,
    latestConversationTurn,
    retiredTargetReason,
    isProjectMainComposer,
    runtimeFrozen,
    newRuntimeId,
    setNewRuntimeId,
    runtimeId,
    modelChoice,
    nativeProvider,
    closeNativeTerminal,
    runtimeUnavailable,
    requestedModel,
    nativeThinking,
    recoveredWorkMode,
    workModeScope,
    planningModeSupported,
    chooseWorkMode,
    promptSetupPending,
    tasks,
    serverless,
  };
}
