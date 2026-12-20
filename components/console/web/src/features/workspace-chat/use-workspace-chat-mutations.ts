import type { MutableRefObject, RefObject } from "react";
import {
  useConsoleStateMutation as useMutation,
  useConsoleStateQueryClient as useQueryClient,
} from "../../components/console-state-provider";
import type { ChatProject, ChatProjectThread } from "../../api/chat-projects";
import { ApiClientError } from "../../api/errors";
import { conversationPreparationKey } from "../../components/session-preparation";
import { acpWorkModeConfiguration } from "../../components/agent-acp-timeline";
import { isSandboxSubscriptionGateway } from "../../components/chat-model-picker";
import type { ChatAgentMention, ChatPromptInputHandle } from "../../components/chat-prompt-input";
import type { ChatTeamSelection } from "../../components/chat-team-picker";
import type { useComposerFiles } from "../../components/composer-files";
import type { RoleWorkIntent } from "../../components/role-work-intent";
import type { FileReference } from "../../components/session-editor-state";
import { canAutoRevealLivePanel } from "../../components/chat-live-panel";
import type { ComposerSelection, ThinkingSelection } from "../../lib/composer-types";
import { mergeChatSnapshot } from "../../lib/chat-event-projection";
import { createChatTeamStart, createChatTeamStartState, type ChatTeamStartState } from "../../lib/chat-team-templates";
import { chatQueryKey, type ExecutionEnvironment } from "../../lib/execution-environment";
import { decideChatProposal, decideRoleAgent, dispatchRoleAgent, getRoleAgentState, recommendRoleAgent, type sendChatMessage as sendChatMessageRequest } from "../../lib/http-api";
import { HTTPClientError } from "../../lib/http-error";
import { LocalizedError } from "../../lib/i18n-errors";
import { isPlatformAssistantMention } from "../../lib/platform-assistant-employee";
import { ensureCloudSandboxReadyForPreparation } from "../../lib/seamless-sandbox-send";
import type {
  AgentActionMode,
  AgentWorkMode,
  ChatConversationDetail,
  ChatConversationType,
  ChatLocalDirectoryBinding,
  ChatMessageReference,
  ChatRepositoryBinding,
  DevelopmentEnvironment,
  ModelRef,
  RoleAgentConversationState,
} from "../../lib/types";
import type { ChatActionProposal } from "../../lib/types";
import { newChatIdempotencyKey, resumePausedQueueWithRetry, type EmbeddedAssistant } from "./workspace-chat-helpers";
import type { ThreadChatContext } from "./workspace-chat-thread-shell";

export type SendMessageVariables = {
  text: string;
  messageReference?: ChatMessageReference;
  messageReferenceScope?: string;
  draftKey?: string;
  retryTurnId?: string;
  idempotencyKey: string;
  actionMode: AgentActionMode;
  workMode?: AgentWorkMode;
  modelRef?: ModelRef;
  thinking?: ThinkingSelection;
  mcpSelection?: ComposerSelection["mcpSelection"];
  rawText?: string;
  fileReferences?: FileReference[];
  uploadedPaths?: string[];
  skills?: Array<{ capabilityId: string; releaseVersion: string }>;
  team?: ChatTeamSelection;
  scope?: string;
  repositories?: ChatRepositoryBinding[];
  localDirectories?: ChatLocalDirectoryBinding[];
  assistantContext?: EmbeddedAssistant["context"];
  mention?: ChatAgentMention;
};

export type DispatchMentionVariables = {
  instruction: string;
  rawText?: string;
  uploadedPaths?: string[];
  mention: ChatAgentMention;
  idempotencyKey: string;
  scope: string;
  actionMode?: AgentActionMode;
  workIntent?: RoleWorkIntent;
  expectedRequirementRevision?: number;
  repositories?: ChatRepositoryBinding[];
  localDirectories?: ChatLocalDirectoryBinding[];
};

export function useWorkspaceChatMutations(params: {
  workspaceId: string;
  conversationId: string;
  userId: string;
  projectId: string;
  project?: ChatProject;
  thread?: ChatProjectThread;
  threadChat?: ThreadChatContext;
  newDiscussion: boolean;
  conversationData?: ChatConversationDetail;
  isAgentSession: boolean;
  executionEnvironment: ExecutionEnvironment;
  executionEnvironmentScope: string;
  mutationEnvironment?: ExecutionEnvironment;
  conversationType: ChatConversationType;
  runtimeId: string;
  cloudEnvironmentReady: boolean;
  preparationVerifiedReady: boolean;
  projectMainSelected: boolean;
  activeMachine?: DevelopmentEnvironment;
  rawAssistantRuntimeScope: string;
  searchParams: URLSearchParams;
  setSearchParams: (next: URLSearchParams, opts?: { replace?: boolean }) => void;
  conversationScopeRef: MutableRefObject<string>;
  mountedRef: MutableRefObject<boolean>;
  cloudEnvironmentAvailableRef: MutableRefObject<boolean>;
  preparedTeamRef: MutableRefObject<{ conversationId: string; state: ChatTeamStartState } | undefined>;
  preparedMentionRef: MutableRefObject<{ idempotencyKey: string; conversationId: string } | undefined>;
  activeCancelPromiseRef: RefObject<Promise<unknown> | null>;
  retryRequestRef: MutableRefObject<SendMessageVariables | null>;
  mentionRetryRef: MutableRefObject<DispatchMentionVariables | null>;
  workModeValueRef: MutableRefObject<AgentWorkMode>;
  workModeDirtyRef: MutableRefObject<boolean>;
  promotedConversationRef: MutableRefObject<{ sourceId: string; targetId: string; runtimeScope: string } | undefined>;
  conversationPaneRef: RefObject<HTMLDivElement | null>;
  inputRef: RefObject<ChatPromptInputHandle | null>;
  messageDraft: {
    scope: string;
    current: MutableRefObject<ChatMessageReference | undefined>;
    clearSubmitted: (scope: string, ref?: ChatMessageReference) => void;
  };
  inputDraft: { restoreDraft: (key: string, text: string) => void };
  fileReferences: FileReference[];
  skillReferences: Array<{ capabilityId: string; releaseVersion: string }>;
  composerFilesRef: () => ReturnType<typeof useComposerFiles>;
  assertThreadWritable: () => void;
  verifyThreadConversation: (detail: ChatConversationDetail) => ChatConversationDetail;
  prepareConversation: (
    key: string,
    repositories?: ChatRepositoryBinding[],
    localDirectories?: ChatLocalDirectoryBinding[],
    actionMode?: AgentActionMode,
  ) => Promise<ChatConversationDetail>;
  waitForPreparedConversation: (targetId: string, scope: string, kind: "send" | "mention") => Promise<void>;
  sendChatMessage: typeof sendChatMessageRequest;
  moveDraft: (targetConversationId: string) => void;
  setPendingFirstPreparation: (val: { kind: "send" | "mention"; scope: string; conversationId: string } | undefined) => void;
  setTeamSelection: (val: ChatTeamSelection | undefined) => void;
  setWorkMode: (mode: AgentWorkMode) => void;
  setPendingPrompt: (text: string) => void;
  setInput: (text: string) => void;
  setFileReferences: (refs: FileReference[]) => void;
  setSkillReferences: (refs: Array<{ capabilityId: string; releaseVersion: string }>) => void;
  setMCPSelection: (sel: ComposerSelection["mcpSelection"] | undefined) => void;
  setSelectedMention: (mention?: ChatAgentMention) => void;
  setLiveOpen: (open: boolean) => void;
  proposalDecisionErrorId?: string;
  setProposalDecisionErrorId: (id: string | undefined) => void;
}) {
  const queryClient = useQueryClient();

  const sendMessage = useMutation({
    mutationFn: async (vars: SendMessageVariables) => {
      const {
        text,
        idempotencyKey,
        actionMode: requestedMode,
        workMode: requestedWorkMode,
        retryTurnId,
        skills: requestedSkills,
        team: requestedTeam,
        scope,
        modelRef: requestedModelRef,
        thinking: requestedThinking,
        mcpSelection: requestedMCP,
        assistantContext,
        messageReference,
        repositories,
        localDirectories,
        mention,
      } = vars;
      params.assertThreadWritable();
      const skills = params.isAgentSession && requestedSkills?.length ? requestedSkills : undefined;
      const team = params.isAgentSession ? requestedTeam : undefined;
      const modelRef = params.isAgentSession ? requestedModelRef : undefined;
      if (params.executionEnvironment.kind === "machine") throw new LocalizedError("chat.workspaceChatPage.localConnectorRetired");
      if (params.isAgentSession && params.conversationId && params.cloudEnvironmentReady && !params.preparationVerifiedReady) {
        throw new LocalizedError("chat.preparation.waiting");
      }
      const requiresLivePreparation = Boolean(
        params.isAgentSession &&
          ((!params.conversationId && (Boolean(params.project && !params.newDiscussion) || Boolean(repositories?.length) || Boolean(localDirectories?.length))) ||
            Boolean(team?.members.length) ||
            isSandboxSubscriptionGateway(modelRef?.gatewayId)),
      );
      if (params.isAgentSession && !params.cloudEnvironmentReady && requiresLivePreparation) {
        const readyEnv = await ensureCloudSandboxReadyForPreparation(
          params.activeMachine,
          () => queryClient.invalidateQueries({ queryKey: ["personal-development-environment"] }),
        );
        params.cloudEnvironmentAvailableRef.current = true;
        if (readyEnv) {
          queryClient.setQueryData(["personal-development-environment"], [readyEnv]);
        }
      }
      let targetConversationId = params.conversationId;
      if (!targetConversationId && params.project && !params.newDiscussion && (params.cloudEnvironmentReady || requiresLivePreparation)) {
        const prepared = await params.prepareConversation(`main:${idempotencyKey}`);
        if (scope && scope !== params.conversationScopeRef.current) throw new LocalizedError("chat.workspaceChatPage.sessionSwitchedAndTeamLaunchStopped");
        targetConversationId = prepared.conversation.id;
      }
      if (!targetConversationId && params.isAgentSession && (params.cloudEnvironmentReady || requiresLivePreparation)) {
        const prepared = await params.prepareConversation(`first:${idempotencyKey}`, repositories, localDirectories);
        if (!params.mountedRef.current || (scope && scope !== params.conversationScopeRef.current)) {
          throw new LocalizedError("chat.workspaceChatPage.sessionSwitchedAndTeamLaunchStopped");
        }
        targetConversationId = prepared.conversation.id;
      }
      if (params.isAgentSession && !params.conversationId && (params.cloudEnvironmentReady || requiresLivePreparation)) {
        await params.waitForPreparedConversation(targetConversationId, scope ?? params.conversationScopeRef.current, "send");
      }
      if (team?.members.length) {
        if (!params.preparedTeamRef.current) {
          const prepared = targetConversationId ? undefined : await params.prepareConversation(`team:${idempotencyKey}`);
          if (scope && scope !== params.conversationScopeRef.current) throw new LocalizedError("chat.workspaceChatPage.sessionSwitchedAndTeamLaunchStopped");
          params.preparedTeamRef.current = { conversationId: targetConversationId || prepared!.conversation.id, state: createChatTeamStartState() };
        }
        targetConversationId = params.preparedTeamRef.current.conversationId;
        const result = await createChatTeamStart(team.members, params.preparedTeamRef.current.state, {
          recommend: (assetId, releaseVersion, reason, key) => recommendRoleAgent(params.workspaceId, targetConversationId, assetId, releaseVersion, reason, key),
          decide: (recommendation) => decideRoleAgent(params.workspaceId, targetConversationId, recommendation.id, "confirmed", recommendation.revision),
          getState: () => getRoleAgentState(params.workspaceId, targetConversationId),
          newIdempotencyKey: newChatIdempotencyKey,
        });
        void queryClient.invalidateQueries({ queryKey: ["chat-role-agents", params.workspaceId, targetConversationId] });
        if (scope && scope !== params.conversationScopeRef.current) throw new LocalizedError("chat.workspaceChatPage.theSessionWasSwitchedAndTheTask");
        if (!result.canSend) throw new LocalizedError("chat.workspaceChatPage.theTeamHasNotAllJoinedYet");
      }
      if (targetConversationId && params.activeCancelPromiseRef.current) {
        await params.activeCancelPromiseRef.current.catch(() => undefined);
        if (scope && scope !== params.conversationScopeRef.current) throw new LocalizedError("chat.workspaceChatPage.theSessionWasSwitchedAndTheTask");
      }
      if (targetConversationId && !params.projectMainSelected) {
        const currentDetail = queryClient.getQueryData<ChatConversationDetail>(chatQueryKey(params.workspaceId, targetConversationId, params.executionEnvironmentScope));
        const hasPendingOrRunningTurns = (currentDetail?.turns ?? []).some((turn) => turn.status === "running" || turn.status === "queued");
        if (!hasPendingOrRunningTurns && currentDetail?.queue?.paused && !currentDetail.queue.editingTurnId) {
          const resumed = await resumePausedQueueWithRetry(params.workspaceId, targetConversationId, currentDetail.queue.revision, params.executionEnvironment);
          if (resumed) queryClient.setQueryData(chatQueryKey(params.workspaceId, targetConversationId, params.executionEnvironmentScope), params.verifyThreadConversation(resumed));
        }
      }
      return params.sendChatMessage(
        params.workspaceId,
        text,
        targetConversationId || undefined,
        idempotencyKey,
        !params.isAgentSession ? assistantContext?.designSession : undefined,
        requestedMode,
        params.conversationType,
        skills,
        undefined,
        modelRef,
        retryTurnId,
        params.isAgentSession ? params.runtimeId : undefined,
        params.isAgentSession ? requestedWorkMode : undefined,
        !params.isAgentSession ? assistantContext?.feature : undefined,
        params.isAgentSession ? params.projectId || undefined : undefined,
        params.executionEnvironment,
        mention?.employeeId,
        params.isAgentSession ? requestedThinking : undefined,
        params.isAgentSession ? requestedMCP : undefined,
        params.projectMainSelected ? "main" : params.newDiscussion || params.conversationData?.conversation.projectRole === "discussion" ? "discussion" : undefined,
        messageReference?.messageId,
      );
    },
    onSuccess: (detail, variables) => {
      params.verifyThreadConversation(detail);
      void queryClient.invalidateQueries({ queryKey: ["chat-action-mode", params.workspaceId, detail.conversation.id], refetchType: "all" });
      if (!variables.retryTurnId) params.messageDraft.clearSubmitted(variables.messageReferenceScope ?? params.messageDraft.scope, variables.messageReference);
      if (variables.scope && variables.scope !== params.conversationScopeRef.current) return;
      params.retryRequestRef.current = null;
      params.setPendingFirstPreparation(undefined);
      params.composerFilesRef().moveContext(detail.conversation.id);
      if (variables.team) {
        params.setTeamSelection(undefined);
        params.preparedTeamRef.current = undefined;
      }
      const submittedWorkMode = variables.workMode ?? "default";
      if (params.isAgentSession && params.workModeValueRef.current === submittedWorkMode) {
        params.workModeDirtyRef.current = false;
        const acceptedTurn = detail.turns?.at(-1);
        const accepted = acpWorkModeConfiguration(detail.events, acceptedTurn?.id)?.currentWorkMode ?? acceptedTurn?.workMode ?? submittedWorkMode;
        params.workModeValueRef.current = accepted;
        params.setWorkMode(accepted);
      }
      queryClient.setQueryData<ChatConversationDetail>(
        chatQueryKey(params.workspaceId, detail.conversation.id, params.executionEnvironmentScope),
        (current) => mergeChatSnapshot(current, detail),
      );
      void queryClient.invalidateQueries({ queryKey: ["chat-projects", params.workspaceId] });
      void queryClient.invalidateQueries({ queryKey: ["chat-conversations", params.workspaceId] });
      void queryClient.invalidateQueries({ queryKey: ["chat-action-mode", params.workspaceId] });
      if (!params.cloudEnvironmentReady) {
        void queryClient.invalidateQueries({ queryKey: ["personal-development-environment"] });
      }
      params.setPendingPrompt("");
      const promotingToDiscussionThread = !params.threadChat && (params.newDiscussion || detail.conversation.projectRole === "discussion" || params.thread?.kind === "discussion");
      if (!params.conversationId && !promotingToDiscussionThread) {
        params.promotedConversationRef.current = { sourceId: params.conversationId, targetId: detail.conversation.id, runtimeScope: params.rawAssistantRuntimeScope };
      }
      if (!params.conversationId) params.moveDraft(detail.conversation.id);
      const next = new URLSearchParams(params.searchParams);
      next.set("mode", detail.conversation.type === "assistant_chat" ? "assistant" : "agent");
      next.set("conversation", detail.conversation.id);
      next.delete("new");
      next.delete("projectRole");
      if (!params.threadChat && (params.newDiscussion || detail.conversation.projectRole === "discussion" || params.thread?.kind === "discussion")) {
        const mainId = params.project?.mainConversationId || params.thread?.parentConversationId;
        if (mainId) next.set("conversation", mainId);
        else next.delete("conversation");
        next.set("panel", "threads");
        next.set("thread", detail.conversation.id);
        next.set("threadView", "chat");
        void queryClient.invalidateQueries({ queryKey: ["chat-project-threads", params.workspaceId] });
        void queryClient.invalidateQueries({ queryKey: ["chat-project-workbench", params.workspaceId] });
      }
      next.delete("focus");
      next.delete("seed");
      params.setSearchParams(next, { replace: true });
    },
    onError: (_error, variables) => {
      if (variables.scope && variables.scope !== params.conversationScopeRef.current) {
        if (!variables.retryTurnId && variables.draftKey) params.inputDraft.restoreDraft(variables.draftKey, variables.rawText ?? variables.text);
        return;
      }
      const isConflict = _error instanceof HTTPClientError && (_error.code === "chat.conflict" || _error.code === "chat.idempotency_conflict");
      params.retryRequestRef.current = isConflict && variables.retryTurnId ? null : variables;
      if (isConflict && params.conversationId) {
        const cachedQueue = queryClient.getQueryData<ChatConversationDetail>(chatQueryKey(params.workspaceId, params.conversationId, params.executionEnvironmentScope))?.queue ?? params.conversationData?.queue;
        if (!(params.projectMainSelected && (cachedQueue?.paused || Boolean(cachedQueue?.editingTurnId)))) {
          void queryClient.invalidateQueries({ queryKey: chatQueryKey(params.workspaceId, params.conversationId, params.executionEnvironmentScope) });
        }
      }
      if (_error && typeof _error === "object" && "code" in _error && _error.code === "chat.preparation_not_ready") {
        void queryClient.invalidateQueries({ queryKey: conversationPreparationKey(params.userId, params.workspaceId, params.executionEnvironmentScope, params.conversationId) });
      }
      if (!variables.retryTurnId && !params.inputRef.current?.value.trim() && (!params.messageDraft.current.current || params.messageDraft.current.current === variables.messageReference) && !params.fileReferences.length && !params.skillReferences.length && !params.composerFilesRef().uploadedPaths.length) {
        params.setInput(variables.rawText ?? variables.text);
        params.setFileReferences(variables.fileReferences ?? []);
        if (variables.uploadedPaths?.length) params.composerFilesRef().restorePaths(variables.uploadedPaths);
        params.setSkillReferences(params.isAgentSession ? variables.skills ?? [] : []);
        params.setMCPSelection(params.isAgentSession ? variables.mcpSelection : undefined);
        if (variables.mention) params.setSelectedMention(variables.mention);
      }
      params.setPendingPrompt("");
    },
  });

  const dispatchMention = useMutation({
    mutationFn: async (request: DispatchMentionVariables) => {
      params.assertThreadWritable();
      if (params.conversationId && params.cloudEnvironmentReady && !params.preparationVerifiedReady) throw new LocalizedError("chat.preparation.waiting");
      if (params.isAgentSession && !params.cloudEnvironmentReady) {
        const readyEnv = await ensureCloudSandboxReadyForPreparation(
          params.activeMachine,
          () => queryClient.invalidateQueries({ queryKey: ["personal-development-environment"] }),
        );
        params.cloudEnvironmentAvailableRef.current = true;
        if (readyEnv) {
          queryClient.setQueryData(["personal-development-environment"], [readyEnv]);
        }
      }
      if (!params.conversationId && params.preparedMentionRef.current?.idempotencyKey !== request.idempotencyKey) {
        const prepared = await params.prepareConversation(`mention:${request.idempotencyKey}`, request.repositories, request.localDirectories, params.isAgentSession ? request.actionMode : undefined);
        if (!params.mountedRef.current || request.scope !== params.conversationScopeRef.current) throw new LocalizedError("chat.workspaceChatPage.theSessionHasBeenSwitchedAndThe");
        params.preparedMentionRef.current = { idempotencyKey: request.idempotencyKey, conversationId: prepared.conversation.id };
      }
      const targetConversationId = params.conversationId || params.preparedMentionRef.current!.conversationId;
      if (request.scope !== params.conversationScopeRef.current) {
        throw new LocalizedError("chat.workspaceChatPage.theSessionHasBeenSwitchedAndThe");
      }
      if (!params.conversationId) await params.waitForPreparedConversation(targetConversationId, request.scope, "mention");
      params.assertThreadWritable();
      return dispatchRoleAgent({
        workspaceId: params.workspaceId,
        conversationId: targetConversationId,
        ...(request.mention.employeeId ? { employeeId: request.mention.employeeId } : { agentAssetId: request.mention.agentAssetId, releaseVersion: request.mention.releaseVersion }),
        instruction: request.instruction,
        ...(params.isAgentSession ? { actionMode: request.actionMode } : {}),
        sessionId: request.mention.sessionId,
        idempotencyKey: request.idempotencyKey,
        ...(request.workIntent ? { workIntent: request.workIntent } : {}),
        ...(request.expectedRequirementRevision ? { expectedRequirementRevision: request.expectedRequirementRevision } : {}),
      });
    },
    onSuccess: (result, request) => {
      if (request.scope !== params.conversationScopeRef.current) return;
      if (params.threadChat && result.acceptance.message.conversationId !== params.threadChat.thread.id) throw new ApiClientError(403, "chat.thread_scope_mismatch", "Conversation scope mismatch", null);
      params.setPendingFirstPreparation(undefined);
      params.mentionRetryRef.current = null;
      params.preparedMentionRef.current = undefined;
      if (isPlatformAssistantMention(request.mention)) {
        params.setSelectedMention(undefined);
      } else {
        params.setSelectedMention({
          ...request.mention,
          sessionId: result.session?.id || request.mention.sessionId,
        });
      }
      if (canAutoRevealLivePanel(params.conversationPaneRef.current)) params.setLiveOpen(true);
      params.setPendingPrompt("");
      void queryClient.invalidateQueries({ queryKey: chatQueryKey(params.workspaceId, result.acceptance.message.conversationId, params.executionEnvironmentScope) });
      void queryClient.invalidateQueries({ queryKey: ["chat-conversations", params.workspaceId] });
      void queryClient.invalidateQueries({ queryKey: ["chat-action-mode", params.workspaceId] });
      if (params.projectId || params.threadChat || params.newDiscussion || params.conversationData?.conversation.projectId) {
        void queryClient.invalidateQueries({ queryKey: ["chat-project-threads", params.workspaceId] });
        void queryClient.invalidateQueries({ queryKey: ["chat-project-workbench", params.workspaceId] });
      }
      const memberKey = ["chat-role-agents", params.workspaceId, result.acceptance.message.conversationId];
      queryClient.setQueryData<RoleAgentConversationState>(memberKey, (previous) => ({
        recommendations: previous?.recommendations ?? [],
        events: previous?.events ?? [],
        sessions: [...(previous?.sessions ?? []).filter((session) => session.id !== result.session.id), result.session],
      }));
      void queryClient.invalidateQueries({ queryKey: memberKey });
      const next = new URLSearchParams(params.searchParams);
      next.set("mode", "agent");
      next.set("conversation", result.acceptance.message.conversationId);
      if (!params.conversationId) params.moveDraft(result.acceptance.message.conversationId);
      next.delete("new");
      next.delete("projectRole");
      if (!params.threadChat && (params.newDiscussion || params.conversationData?.conversation.projectRole === "discussion" || params.thread?.kind === "discussion")) {
        const mainId = params.project?.mainConversationId || params.thread?.parentConversationId;
        if (mainId) next.set("conversation", mainId);
        else next.delete("conversation");
        next.set("panel", "threads");
        next.set("thread", result.acceptance.message.conversationId);
        next.set("threadView", "chat");
        void queryClient.invalidateQueries({ queryKey: ["chat-project-threads", params.workspaceId] });
        void queryClient.invalidateQueries({ queryKey: ["chat-project-workbench", params.workspaceId] });
      }
      next.delete("focus");
      next.delete("seed");
      params.setSearchParams(next, { replace: true });
    },
    onError: (_error, request) => {
      if (request.scope !== params.conversationScopeRef.current) return;
      if (_error && typeof _error === "object" && "code" in _error && _error.code === "chat.preparation_not_ready") {
        void queryClient.invalidateQueries({ queryKey: conversationPreparationKey(params.userId, params.workspaceId, params.executionEnvironmentScope, params.conversationId) });
      }
      params.mentionRetryRef.current = request;
      if (!params.inputRef.current?.value.trim()) {
        params.setInput(request.rawText ?? request.instruction);
        if (request.uploadedPaths?.length && !params.composerFilesRef().uploadedPaths.length) {
          params.composerFilesRef().restorePaths(request.uploadedPaths);
        }
      }
      params.setSelectedMention(request.mention);
      params.setPendingPrompt("");
    },
  });

  const decideProposal = useMutation({
    mutationFn: ({ proposal, decision }: { proposal: ChatActionProposal; decision: "approve" | "reject" }) => {
      if (decision === "approve") params.assertThreadWritable();
      return decideChatProposal(
        params.workspaceId,
        proposal.id,
        decision,
        proposal.revision,
        `workflow-${decision}:${proposal.id}`,
        ...(params.mutationEnvironment ? [params.mutationEnvironment] : []),
      );
    },
    onSuccess: (_result, variables) => {
      if (params.proposalDecisionErrorId === variables.proposal.id) params.setProposalDecisionErrorId(undefined);
      void queryClient.invalidateQueries({ queryKey: chatQueryKey(params.workspaceId, params.conversationId, params.executionEnvironmentScope) });
      void queryClient.invalidateQueries({ queryKey: ["tasks", params.workspaceId] });
    },
    onError: (_error, variables) => {
      params.setProposalDecisionErrorId(variables.proposal.id);
      void queryClient.invalidateQueries({ queryKey: chatQueryKey(params.workspaceId, params.conversationId, params.executionEnvironmentScope) });
    },
  });

  return { sendMessage, dispatchMention, decideProposal };
}
