import { useEffect, useRef, useState, type RefObject } from "react";
import {
  useConsoleStateMutation as useMutation,
  useConsoleStateQuery as useQuery,
  useConsoleStateQueryClient as useQueryClient,
} from "../../components/console-state-provider";
import type { ArtifactConfigurationBinding } from "../../components/environment-binding-select";
import type { RoleAgentConfirmation } from "../../components/role-agent-panel";
import { useI18n } from "../../components/use-i18n";
import { adaptivePollInterval } from "../../lib/query-feedback";
import { mergeChatSnapshot } from "../../lib/chat-event-projection";
import { chatQueryKey, type ExecutionEnvironment } from "../../lib/execution-environment";
import {
  decideRoleAgent,
  getRoleAgentState,
  leaveRoleAgent,
  recommendRoleAgent,
  type sendChatMessage as sendChatMessageRequest,
} from "../../lib/http-api";
import { createRequestId } from "../../lib/request-id";
import type {
  AgentActionMode,
  AgentWorkMode,
  ChatConversationDetail,
  ModelRef,
  RoleAgentExecutionBinding,
  RoleAgentRecommendation,
  RoleAgentSession,
} from "../../lib/types";
import { candidateKey, sameRoleAgentArtifactConfiguration } from "./workspace-chat-helpers";

export type CollaborationStartRequest = {
  workspaceId: string;
  conversationId: string;
  runtimeId?: string;
  text: string;
  idempotencyKey: string;
  actionMode: AgentActionMode;
  workMode: AgentWorkMode;
  modelRef?: ModelRef;
};

export type UseRoleAgentCollaborationOptions = {
  workspaceId: string;
  conversationId: string;
  conversationConfirmed: boolean;
  cloudEnvironmentReady: boolean;
  isAgentSession: boolean;
  hasRunningOrQueuedTurn: boolean;
  executionEnvironment: ExecutionEnvironment;
  executionEnvironmentScope: string;
  projectMainSelected: boolean;
  runtimeId?: string;
  actionMode: AgentActionMode;
  workMode: AgentWorkMode;
  requestedModel?: ModelRef;
  agentCandidateId: string;
  agentCandidateVersion: string;
  agentCandidateName: string;
  assertThreadWritable: () => void;
  conversationScopeRef: RefObject<string>;
  sendChatMessage: (...args: Parameters<typeof sendChatMessageRequest>) => Promise<ChatConversationDetail>;
  clearAgentCandidate: () => void;
  onOpenCollaborationInspector: () => void;
};

export function useRoleAgentCollaboration({
  workspaceId,
  conversationId,
  conversationConfirmed,
  cloudEnvironmentReady,
  isAgentSession,
  hasRunningOrQueuedTurn,
  executionEnvironment,
  executionEnvironmentScope,
  projectMainSelected,
  runtimeId,
  actionMode,
  workMode,
  requestedModel,
  agentCandidateId,
  agentCandidateVersion,
  agentCandidateName,
  assertThreadWritable,
  conversationScopeRef,
  sendChatMessage,
  clearAgentCandidate,
  onOpenCollaborationInspector,
}: UseRoleAgentCollaborationOptions) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const recommendedCandidatesRef = useRef(new Set<string>());
  const [roleBindings, setRoleBindings] = useState<Record<string, RoleAgentExecutionBinding | undefined>>({});
  const [roleConfigurations, setRoleConfigurations] = useState<
    Record<string, ArtifactConfigurationBinding | undefined>
  >({});
  const [collaborationStart, setCollaborationStart] = useState<CollaborationStartRequest>();

  const roleAgents = useQuery({
    queryKey: ["chat-role-agents", workspaceId, conversationId],
    queryFn: () => getRoleAgentState(workspaceId, conversationId),
    enabled: conversationConfirmed && cloudEnvironmentReady && Boolean(workspaceId && conversationId && isAgentSession),
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 2_000, maxMs: 20_000, when: (query) => {
      if (!cloudEnvironmentReady || !isAgentSession || !conversationId) return false;
      const activeRecommendations = query.state.data?.recommendations?.some((item: { status: string }) => item.status === "pending");
      const activeRoleSessions = query.state.data?.sessions?.some((item: { status: string }) => item.status === "working");
      return Boolean(hasRunningOrQueuedTurn || activeRecommendations || activeRoleSessions);
    } }),
  });

  const recommendAgent = useMutation({
    mutationFn: ({
      assetId,
      releaseVersion,
      reason,
      idempotencyKey,
    }: {
      assetId: string;
      releaseVersion?: string;
      reason: string;
      idempotencyKey: string;
    }) =>
      recommendRoleAgent(
        workspaceId,
        conversationId,
        assetId,
        releaseVersion,
        reason,
        idempotencyKey,
      ),
    onSuccess: () => {
      clearAgentCandidate();
      void queryClient.invalidateQueries({
        queryKey: ["chat-role-agents", workspaceId, conversationId],
      });
      onOpenCollaborationInspector();
    },
    onError: () => {
      recommendedCandidatesRef.current.delete(
        candidateKey(conversationId, agentCandidateId, agentCandidateVersion),
      );
    },
  });

  const decideAgent = useMutation({
    mutationFn: ({ recommendation, decision, artifactConfiguration, executionBinding }: {
      recommendation: RoleAgentRecommendation;
      decision: "confirmed" | "dismissed";
      artifactConfiguration?: ArtifactConfigurationBinding;
      executionBinding?: RoleAgentExecutionBinding;
    }) => {
      if (decision === "confirmed") assertThreadWritable();
      if (executionBinding) return decideRoleAgent(workspaceId, conversationId, recommendation.id, decision, recommendation.revision, artifactConfiguration, executionBinding);
      if (artifactConfiguration) return decideRoleAgent(workspaceId, conversationId, recommendation.id, decision, recommendation.revision, artifactConfiguration);
      return decideRoleAgent(workspaceId, conversationId, recommendation.id, decision, recommendation.revision);
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["chat-role-agents", workspaceId, conversationId] });
    },
  });

  const continueCollaboration = useMutation({
    mutationFn: async (start: CollaborationStartRequest) => {
      const detail = await sendChatMessage(
        start.workspaceId,
        start.text,
        start.conversationId,
        start.idempotencyKey,
        undefined,
        start.actionMode,
        "agent_session",
        undefined,
        undefined,
        start.modelRef,
        undefined,
        start.runtimeId,
        start.workMode,
        undefined,
        undefined,
        executionEnvironment,
        undefined,
        undefined,
        undefined,
        projectMainSelected ? "main" : undefined,
      );
      if (conversationScopeRef.current === `${start.workspaceId}\u0000${executionEnvironmentScope}\u0000${start.conversationId}`) {
        queryClient.setQueryData<ChatConversationDetail>(
          chatQueryKey(start.workspaceId, start.conversationId, executionEnvironmentScope),
          (current) => mergeChatSnapshot(current, detail),
        );
        void queryClient.invalidateQueries({ queryKey: ["chat-conversations", start.workspaceId] });
      }
      return detail;
    },
  });

  const confirmRoleAgents = useMutation({
    mutationFn: async (confirmations: RoleAgentConfirmation[]) => {
      assertThreadWritable();
      const scope = `${workspaceId}\u0000${executionEnvironmentScope}\u0000${conversationId}`;
      const failures: unknown[] = [];
      for (const { recommendation, artifactConfiguration, executionBinding } of confirmations) {
        assertThreadWritable();
        try {
          if (executionBinding) await decideRoleAgent(workspaceId, conversationId, recommendation.id, "confirmed", recommendation.revision, artifactConfiguration, executionBinding);
          else if (artifactConfiguration) await decideRoleAgent(workspaceId, conversationId, recommendation.id, "confirmed", recommendation.revision, artifactConfiguration);
          else await decideRoleAgent(workspaceId, conversationId, recommendation.id, "confirmed", recommendation.revision);
        } catch (error) {
          failures.push(error);
        }
      }
      await queryClient.invalidateQueries({ queryKey: ["chat-role-agents", workspaceId, conversationId] });
      if (failures.length) {
        const latest = await getRoleAgentState(workspaceId, conversationId);
        const unresolved = confirmations.filter(({ recommendation, artifactConfiguration, executionBinding }) => {
          const confirmed = latest.recommendations.find((item) => item.id === recommendation.id);
          const session = latest.sessions.find((item) => item.recommendationId === recommendation.id);
          if (confirmed?.status !== "confirmed" || !session || session.status === "left") return true;
          if (executionBinding && (
            session.executionBinding?.runtimeId !== executionBinding.runtimeId ||
            session.executionBinding?.gatewayId !== executionBinding.gatewayId ||
            session.executionBinding?.model !== executionBinding.model
          )) return true;
          return Boolean(
            artifactConfiguration &&
              !sameRoleAgentArtifactConfiguration(session.agent.artifactConfiguration, artifactConfiguration),
          );
        });
        if (unresolved.length) throw failures[0];
      }

      if (conversationScopeRef.current !== scope) return;

      const names = confirmations.map(({ recommendation }) => `「${recommendation.agent.displayName}」`).join("、");
      const continuation: CollaborationStartRequest = {
        workspaceId,
        conversationId,
        runtimeId,
        text: t("chat.workspaceChatPage.youHaveConfirmedJoiningTheCollaborationMember", { value1: names }),
        idempotencyKey: createRequestId(),
        actionMode,
        workMode,
        modelRef: requestedModel,
      };
      setCollaborationStart(continuation);
      await continueCollaboration.mutateAsync(continuation);
    },
    onSuccess: () => {
      if (conversationScopeRef.current === `${workspaceId}\u0000${executionEnvironmentScope}\u0000${conversationId}`) {
        setCollaborationStart(undefined);
      }
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["chat-role-agents", workspaceId, conversationId] });
    },
  });

  const leaveAgent = useMutation({
    mutationFn: (session: RoleAgentSession) =>
      leaveRoleAgent(workspaceId, conversationId, session.id, session.revision),
    onSettled: () => {
      void queryClient.invalidateQueries({
        queryKey: ["chat-role-agents", workspaceId, conversationId],
      });
    },
  });

  useEffect(() => {
    if (
      !isAgentSession ||
      !conversationId ||
      !agentCandidateId ||
      !roleAgents.isSuccess ||
      recommendAgent.isPending
    )
      return;
    const key = candidateKey(
      conversationId,
      agentCandidateId,
      agentCandidateVersion,
    );
    const exists = roleAgents.data.recommendations.some(
      (item) =>
        item.agent.assetId === agentCandidateId &&
        (!agentCandidateVersion ||
          item.agent.releaseVersion === agentCandidateVersion),
    );
    if (exists) {
      clearAgentCandidate();
      return;
    }
    if (recommendedCandidatesRef.current.has(key)) return;
    recommendedCandidatesRef.current.add(key);
    recommendAgent.mutate({
      assetId: agentCandidateId,
      releaseVersion: agentCandidateVersion || undefined,
      reason: t("chat.workspaceChatPage.youSelectedFromAgentHubAssistantRecommends", { value1: agentCandidateName }),
      idempotencyKey: `agent-hub:${key}`,
    });
  }, [
    agentCandidateId,
    agentCandidateName,
    agentCandidateVersion,
    conversationId,
    isAgentSession,
    recommendAgent.isPending,
    roleAgents.data,
    roleAgents.isSuccess,
    t,
  ]);

  const pendingRoleAgents = (roleAgents.data?.recommendations ?? []).filter(
    (item) => item.status === "pending",
  );
  const currentCollaborationStart = collaborationStart?.workspaceId === workspaceId &&
    collaborationStart.conversationId === conversationId
    ? collaborationStart
    : undefined;
  const activeRoleAgents = (roleAgents.data?.sessions ?? []).filter(
    (item) => item.status !== "left",
  );
  const roleAgentCount = pendingRoleAgents.length + activeRoleAgents.length;

  return {
    roleBindings,
    setRoleBindings,
    roleConfigurations,
    setRoleConfigurations,
    collaborationStart,
    setCollaborationStart,
    roleAgents,
    recommendAgent,
    decideAgent,
    continueCollaboration,
    confirmRoleAgents,
    leaveAgent,
    pendingRoleAgents,
    currentCollaborationStart,
    activeRoleAgents,
    roleAgentCount,
  };
}
