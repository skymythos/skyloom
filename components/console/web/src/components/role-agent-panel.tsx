import { useI18n } from "./use-i18n";
import { UsersRound } from "lucide-react";
import type { ArtifactConfigurationBinding } from "./environment-binding-select";
import { useState } from "react";
import type {
  AgentRuntimeDescriptor,
  RoleAgentConversationState,
  RoleAgentRecommendation,
  RoleAgentSession,
  RoleAgentExecutionBinding,
} from "../lib/types";
import { AgentAvatar } from "./agent-avatar";
import { RoleRunsDialog } from "./role-runs-panel";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { RoleAgentNativeInfo } from "./role-agent-native-info";
import {
  ActiveRoleAgentsSection,
  configurationComplete,
  PanelState,
  PendingRoleAgentsSection,
} from "./role-agent-panel-sections";

interface RoleAgentPanelProps {
  workspaceId?: string;
  conversationId?: string;
  runtimeId?: string;
  runtimes?: AgentRuntimeDescriptor[];
  showNativeAgentInfo?: boolean;
  onAssign?: (session: RoleAgentSession) => void;
  executionBindings?: Record<string, RoleAgentExecutionBinding | undefined>;
  onBindingChange?: (
    id: string,
    value: RoleAgentExecutionBinding | undefined,
  ) => void;
  actionError?: string;
  state?: RoleAgentConversationState;
  loading?: boolean;
  failed?: boolean;
  deciding?: boolean;
  leaving?: boolean;
  onRetry?: () => void;
  onDecide: (
    recommendation: RoleAgentRecommendation,
    decision: "confirmed" | "dismissed",
    artifactConfiguration?: ArtifactConfigurationBinding,
    executionBinding?: RoleAgentExecutionBinding,
  ) => void;
  onConfirmAll?: (items: RoleAgentConfirmation[]) => void;
  collaborationStartFailed?: boolean;
  onRetryCollaborationStart?: () => void;
  configurations?: Record<string, ArtifactConfigurationBinding | undefined>;
  onConfigurationChange?: (
    recommendationId: string,
    value: ArtifactConfigurationBinding | undefined,
  ) => void;
  onLeave: (session: RoleAgentSession) => void;
}

export function RoleAgentPanel({
  workspaceId,
  conversationId,
  runtimeId,
  runtimes,
  showNativeAgentInfo = true,
  onAssign,
  executionBindings,
  onBindingChange,
  actionError,
  state,
  loading,
  failed,
  deciding,
  leaving,
  onRetry,
  onDecide,
  onConfirmAll,
  collaborationStartFailed,
  onRetryCollaborationStart,
  onLeave,
  configurations = {},
  onConfigurationChange,
}: RoleAgentPanelProps) {
  const { t } = useI18n();
  const [localBindings, setBindings] = useState<
    Record<string, RoleAgentExecutionBinding | undefined>
  >({});
  const bindings = executionBindings ?? localBindings;
  const recommendations = state?.recommendations ?? [];
  const sessions = state?.sessions ?? [];
  const pending = recommendations.filter((item) => item.status === "pending");
  const active = sessions.filter((item) => item.status !== "left");
  const runtimeName = (id: string) => runtimes?.find((runtime) => runtime.runtimeId === id)?.displayName ?? id;
  const confirmations = roleAgentConfirmations(
    pending,
    configurations,
    bindings,
  );
  const canConfirmAll = confirmations.length > 0 && confirmations.every(isRoleAgentConfirmationReady);

  return (
    <section
      className="flex h-full min-h-0 flex-col bg-surface-raised"
      aria-label={t("chat.roleAgentPanel.agentCollaboration")}
    >
      <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border px-4 py-3">
        <div className="flex min-w-0 items-center gap-2.5">
          <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-surface-subtle text-console-secondary">
            <UsersRound size={16} />
          </span>
          <div className="min-w-0">
            <h2 className="text-sm font-semibold">{t("chat.roleAgentPanel.conversationalCollaboration")}</h2>
            <p className="truncate text-3xs text-muted-foreground">
              {t("chat.roleAgentPanel.1CoordinatorCollaborators", { value1: active.length , count: active.length })}</p>
          </div>
        </div>
        <Badge className="border-0 bg-success-soft text-success">
          {t("chat.roleAgentPanel.withinWorkspace")}</Badge>
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto p-3">
        {workspaceId && conversationId && sessions[0]?.userId && <div className="mb-3"><RoleRunsDialog key={`${sessions[0].userId}:${conversationId}`} viewerId={sessions[0].userId} workspaceId={workspaceId} conversationId={conversationId} /></div>}
        <section
          className="rounded-xl border border-border bg-surface-subtle p-3"
          aria-label={t("chat.roleAgentPanel.mainAgent")}
        >
          <div className="flex items-center gap-3">
            <AgentAvatar
              state="success"
              size={30}
              label={t("chat.roleAgentPanel.assistantMainAgent")}
            />
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-1.5">
                <strong className="text-sm">
                  {t("chat.roleAgentPanel.assistant", { value1: runtimeId
                    ? ` · ${runtimeName(runtimeId)}`
                    : "" })}</strong>
                <Badge className="border-0 bg-foreground text-background">
                  {t("chat.roleAgentPanel.coordinatingMember")}</Badge>
              </div>
              <p className="mt-1 text-2xs leading-4 text-muted-foreground">
                {t("chat.roleAgentPanel.iWillInheritYourWorkHabitsAnd")}</p>
            </div>
          </div>
        </section>

        {actionError && (
          <p role="alert" className="mt-3 text-xs text-destructive">
            {actionError}
          </p>
        )}
        {collaborationStartFailed && onRetryCollaborationStart && (
          <section className="mt-3 rounded-xl border border-destructive bg-destructive-soft p-3" aria-label={t("chat.roleAgentPanel.continueCollaborationFailed")}>
            <p className="text-xs font-semibold text-destructive">{t("chat.roleAgentPanel.membersHaveJoinedButFailedToStart")}</p>
            <p className="mt-1 text-2xs leading-4 text-muted-foreground">
              {t("chat.roleAgentPanel.youCanDirectlyRetryToNotifyThe")}</p>
            <Button className="mt-3" size="sm" type="button" variant="outline" disabled={deciding} onClick={onRetryCollaborationStart}>
              {t("chat.roleAgentPanel.tryAgainToStartCollaboration")}</Button>
          </section>
        )}
        {loading && (
          <PanelState
            title={t("chat.roleAgentPanel.synchronizingCollaborationStatus")}
            description={t("chat.roleAgentPanel.readTheRoleAgentAndAuditEvents")}
          />
        )}
        {failed && (
          <PanelState
            title={t("chat.roleAgentPanel.failedToReadCollaborationStatus")}
            description={t("chat.roleAgentPanel.noRoleAgentsWillBeCreatedOr")}
            action={t("chat.roleAgentPanel.retry")}
            onAction={onRetry}
          />
        )}

        {!loading && !failed && (
          <>
            <PendingRoleAgentsSection
              pending={pending}
              confirmations={confirmations}
              canConfirmAll={canConfirmAll}
              deciding={deciding}
              configurations={configurations}
              bindings={bindings}
              onConfigurationChange={onConfigurationChange}
              onBindingChange={onBindingChange}
              onLocalBindingChange={(id, value) =>
                setBindings((current) => ({ ...current, [id]: value }))
              }
              onDecide={onDecide}
              onConfirmAll={onConfirmAll}
            />

            <ActiveRoleAgentsSection
              active={active}
              workspaceId={workspaceId}
              conversationId={conversationId}
              runtimeName={runtimeName}
              leaving={leaving}
              onLeave={onLeave}
              onAssign={onAssign}
            />
            {showNativeAgentInfo && <RoleAgentNativeInfo />}
          </>
        )}
      </div>
    </section>
  );
}

export interface RoleAgentConfirmation {
  recommendation: RoleAgentRecommendation;
  artifactConfiguration?: ArtifactConfigurationBinding;
  executionBinding?: RoleAgentExecutionBinding;
}

function roleAgentConfirmations(
  recommendations: RoleAgentRecommendation[],
  configurations: Record<string, ArtifactConfigurationBinding | undefined>,
  bindings: Record<string, RoleAgentExecutionBinding | undefined>,
): RoleAgentConfirmation[] {
  return recommendations.map((recommendation) => ({
    recommendation,
    artifactConfiguration: configurations[recommendation.id],
    executionBinding: bindings[recommendation.id],
  }));
}

function isRoleAgentConfirmationReady({
  recommendation,
  artifactConfiguration,
  executionBinding,
}: RoleAgentConfirmation): boolean {
  if (
    recommendation.agent.executionKind === "fusion_managed_role" &&
    !executionBinding && !recommendation.agent.managedRole?.defaultModel
  ) {
    return false;
  }
  return (
    recommendation.agent.executionKind !== "external_a2a" ||
    configurationComplete(artifactConfiguration, recommendation.agent.interfaceUrl)
  );
}
