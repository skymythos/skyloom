import type { ReactNode } from "react";
import {
  Bot,
  Check,
  Clock3,
  LogOut,
  ShieldCheck,
  X,
} from "lucide-react";
import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import {
  EnvironmentBindingSelect,
  type ArtifactConfigurationBinding,
} from "./environment-binding-select";
import { RoleAgentRuntimeSelect } from "./role-agent-runtime-select";
import type {
  RoleAgentRecommendation,
  RoleAgentSession,
  RoleAgentExecutionBinding,
} from "../lib/types";
import { RoleMemoryDialog } from "./role-memory-panel";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import type { RoleAgentConfirmation } from "./role-agent-panel";

export function PendingRoleAgentsSection({
  pending,
  confirmations,
  canConfirmAll,
  deciding,
  configurations,
  bindings,
  onConfigurationChange,
  onBindingChange,
  onLocalBindingChange,
  onDecide,
  onConfirmAll,
}: {
  pending: RoleAgentRecommendation[];
  confirmations: RoleAgentConfirmation[];
  canConfirmAll: boolean;
  deciding?: boolean;
  configurations: Record<string, ArtifactConfigurationBinding | undefined>;
  bindings: Record<string, RoleAgentExecutionBinding | undefined>;
  onConfigurationChange?: (
    recommendationId: string,
    value: ArtifactConfigurationBinding | undefined,
  ) => void;
  onBindingChange?: (
    id: string,
    value: RoleAgentExecutionBinding | undefined,
  ) => void;
  onLocalBindingChange: (
    id: string,
    value: RoleAgentExecutionBinding | undefined,
  ) => void;
  onDecide: (
    recommendation: RoleAgentRecommendation,
    decision: "confirmed" | "dismissed",
    artifactConfiguration?: ArtifactConfigurationBinding,
    executionBinding?: RoleAgentExecutionBinding,
  ) => void;
  onConfirmAll?: (items: RoleAgentConfirmation[]) => void;
}) {
  const { t } = useI18n();
  if (pending.length === 0) return null;
  return (
    <section className="mt-4" aria-labelledby="pending-role-agents">
      <SectionTitle
        id="pending-role-agents"
        icon={<Clock3 size={13} />}
        title={t("chat.roleAgentPanel.waitingForYourConfirmation")}
        count={pending.length}
      />
      {onConfirmAll && (
        <div className="mt-2 rounded-xl border border-warning bg-warning-soft p-3">
          <p className="text-xs font-semibold">{t("chat.roleAgentPanel.startCollaborationImmediatelyAfterConfirmation")}</p>
          <p className="mt-1 text-2xs leading-4 text-muted-foreground">
            {t("chat.roleAgentPanel.listedMembersJoinTheSessionUsingTheir")}</p>
          <Button
            className="mt-3 w-full"
            size="sm"
            type="button"
            disabled={deciding || !canConfirmAll}
            onClick={() => onConfirmAll(confirmations)}
          >
            <Check size={13} />
            {t("chat.roleAgentPanel.confirmMembersAndStartCollaborating", { value1: pending.length , count: pending.length })}</Button>
        </div>
      )}
      <div className="mt-2 grid gap-2">
        {pending.map((item) => (
          <article
            className="rounded-xl border border-warning bg-warning-soft p-3"
            key={item.id}
          >
            <div className="flex items-start gap-2.5">
              <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-surface-raised">
                <Bot size={15} />
              </span>
              <div className="min-w-0 flex-1">
                <strong className="block truncate text-sm">
                  {item.agent.displayName}
                </strong>
                <span className="mt-0.5 block font-mono text-3xs text-muted-foreground">
                  {item.agent.identitySource === "temporary"
                    ? t("chat.roleAgentPanel.temporaryMemberCurrentSession")
                    : item.agent.assetName}{" "}
                  · {executionLabel(item.agent.executionKind, t)}
                </span>
              </div>
            </div>
            <p className="mt-2.5 mb-0 text-2xs leading-4 text-console-secondary">
              {item.reason}
            </p>
            {item.agent.executionKind === "fusion_managed_role" && item.agent.identitySource === "temporary" && (
              <div className="mt-3">
                <RoleAgentRuntimeSelect
                  key={`${item.workspaceId}:${item.id}`}
                  workspaceId={item.workspaceId}
                  value={bindings[item.id]}
                  onChange={(value) =>
                    onBindingChange
                      ? onBindingChange(item.id, value)
                      : onLocalBindingChange(item.id, value)
                  }
                  disabled={deciding}
                />
              </div>
            )}
            {item.agent.executionKind === "external_a2a" && (
              <div className="mt-3">
                <EnvironmentBindingSelect
                  workspaceId={item.workspaceId}
                  candidates={[
                    {
                      kind: "agent",
                      id: item.agent.assetId,
                      version: item.agent.releaseVersion,
                      label: item.agent.displayName,
                    },
                  ]}
                  value={configurations[item.id]}
                  onChange={(value) =>
                    onConfigurationChange?.(item.id, value)
                  }
                  title={t("chat.roleAgentPanel.roleAgentRunConfiguration")}
                  description={
                    item.agent.interfaceUrl.includes("{{")
                      ? t("resourceReferences.agentRequiredParameters")
                      : t("resourceReferences.agentOptionalParameters")
                  }
                  requiredCandidates
                />
              </div>
            )}
            <div className="mt-3 flex justify-end gap-2">
              <Button
                variant="ghost"
                size="sm"
                type="button"
                disabled={deciding}
                onClick={() => onDecide(item, "dismissed")}
              >
                <X size={13} />
                {t("chat.roleAgentPanel.notJoiningYet")}</Button>
              <Button
                size="sm"
                type="button"
                disabled={
                  deciding ||
                  (item.agent.executionKind ===
                    "fusion_managed_role" &&
                    !bindings[item.id]) ||
                  (item.agent.executionKind === "external_a2a" &&
                    !configurationComplete(
                      configurations[item.id],
                      item.agent.interfaceUrl,
                    ))
                }
                onClick={() =>
                  onDecide(
                    item,
                    "confirmed",
                    configurations[item.id],
                    bindings[item.id],
                  )
                }
              >
                <Check size={13} />
                {t("chat.roleAgentPanel.confirmToJoin")}</Button>
            </div>
          </article>
        ))}
      </div>
    </section>
  );
}

export function ActiveRoleAgentsSection({
  active,
  workspaceId,
  conversationId,
  runtimeName,
  leaving,
  onLeave,
  onAssign,
}: {
  active: RoleAgentSession[];
  workspaceId?: string;
  conversationId?: string;
  runtimeName: (id: string) => string;
  leaving?: boolean;
  onLeave: (session: RoleAgentSession) => void;
  onAssign?: (session: RoleAgentSession) => void;
}) {
  const { t } = useI18n();
  return (
    <section className="mt-4" aria-labelledby="active-role-agents">
      <SectionTitle
        id="active-role-agents"
        icon={<ShieldCheck size={13} />}
        title={t("chat.roleAgentPanel.collaborationMembers")}
        count={active.length}
      />
      {active.length > 0 ? (
        <div className="mt-2 grid gap-2">
          {active.map((item) => (
            <article
              className="rounded-xl border border-border p-3"
              key={item.id}
            >
              <div className="flex items-start gap-2.5">
                <span className="relative grid size-8 shrink-0 place-items-center rounded-lg bg-surface-subtle">
                  <Bot size={15} />
                  <i
                    className={`absolute -right-0.5 -bottom-0.5 size-2.5 rounded-full border-2 border-surface-raised ${sessionDot(item.status)}`}
                  />
                </span>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <strong className="truncate text-sm">
                      {item.agent.displayName}
                    </strong>
                    <Badge>{sessionStatus(item.status, t)}</Badge>
                  </div>
                  <span className="mt-0.5 block truncate font-mono text-3xs text-muted-foreground">
                    {item.agent.identitySource === "temporary"
                      ? <>{t("chat.roleAgentPanel.temporaryIdentity")} · </>
                      : item.agent.assetName ? <>{item.agent.assetName} · </> : null}
                    {item.executionBinding
                      ? `${runtimeName(item.executionBinding.runtimeId)} · ${item.executionBinding.model}`
                      : executionLabel(item.agent.executionKind, t)}
                  </span>
                </div>
                <Button
                  variant="ghost"
                  size="icon"
                  className="size-8 min-h-8 shrink-0"
                  type="button"
                  aria-label={t("chat.roleAgentPanel.letLeaveTheSession", { value1: item.agent.displayName })}
                  disabled={leaving || item.status === "working"}
                  onClick={() => onLeave(item)}
                >
                  <LogOut size={14} />
                </Button>
              </div>
              {item.agent.executionKind === "fusion_managed_role" && item.agent.identitySource !== "temporary" && item.userId && item.agent.assetId && workspaceId && conversationId && <RoleMemoryDialog key={`${item.userId}:${item.id}`} viewerId={item.userId} agentId={item.agent.assetId} roleName={item.agent.displayName} conversation={{workspaceId, conversationId, sessionId:item.id, invocationId: item.agent.identitySource === "employee" ? undefined : item.lastInvocationId}} />}
              {onAssign && (
                <Button
                  className="mt-2"
                  variant="outline"
                  size="sm"
                  disabled={item.status === "working"}
                  onClick={() => onAssign(item)}
                >
                  {t("chat.roleAgentPanel.letTheCoordinatorArrangeTasks")}</Button>
              )}
            </article>
          ))}
        </div>
      ) : (
        <div className="mt-2 rounded-xl border border-dashed border-border px-4 py-6 text-center">
          <Bot className="mx-auto text-muted-foreground" size={20} />
          <p className="mt-2 mb-0 text-xs font-semibold">
            {t("chat.roleAgentPanel.thereAreNoCollaboratorsYet")}</p>
          <p className="mt-1 mb-0 text-2xs leading-4 text-muted-foreground">
            {t("chat.roleAgentPanel.addStandaloneCLIMembersOrSelectIdentities")}</p>
        </div>
      )}
    </section>
  );
}

function SectionTitle({
  id,
  icon,
  title,
  count,
}: {
  id: string;
  icon: ReactNode;
  title: string;
  count: number;
}) {
  return (
    <div
      className="flex items-center gap-1.5 text-2xs font-semibold text-console-secondary"
      id={id}
    >
      {icon}
      <span>{title}</span>
      <span className="ml-auto tabular-nums text-3xs font-normal text-muted-foreground">
        {count}
      </span>
    </div>
  );
}

export function PanelState({
  title,
  description,
  action,
  onAction,
}: {
  title: string;
  description: string;
  action?: string;
  onAction?: () => void;
}) {
  return (
    <div className="mt-4 rounded-xl border border-dashed border-border px-4 py-6 text-center">
      <strong className="text-xs">{title}</strong>
      <p className="mt-1 mb-0 text-2xs leading-4 text-muted-foreground">
        {description}
      </p>
      {action && onAction && (
        <Button
          className="mt-3"
          variant="outline"
          size="sm"
          type="button"
          onClick={onAction}
        >
          {action}
        </Button>
      )}
    </div>
  );
}

function sessionStatus(status: RoleAgentSession["status"], t: Translator = fallbackTranslator) {
  if (status === "working") return t("chat.roleAgentPanel.executing");
  if (status === "input_required") return t("chat.roleAgentPanel.waitingForInput");
  if (status === "failed") return t("chat.roleAgentPanel.failed");
  return t("chat.roleAgentPanel.ready");
}

function sessionDot(status: RoleAgentSession["status"]) {
  if (status === "failed") return "bg-destructive";
  if (status === "input_required") return "bg-warning";
  return "bg-success";
}

function executionLabel(kind?: "external_a2a" | "fusion_managed_role", t: Translator = fallbackTranslator) {
  return kind === "fusion_managed_role" ? t("chat.roleAgentPanel.fusionManaged") : t("chat.roleAgentPanel.externalA2A");
}

export function configurationComplete(
  value: ArtifactConfigurationBinding | undefined,
  interfaceUrl: string,
) {
  return (
    (!value && !interfaceUrl.includes("{{")) ||
    Boolean(
      value?.environmentId &&
        value.artifacts.length &&
        value.artifacts.every((item) => item.templateVersion),
    )
  );
}
