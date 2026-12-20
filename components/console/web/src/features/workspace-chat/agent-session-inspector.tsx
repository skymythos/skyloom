import { lazy, Suspense, useEffect, useState, type ReactNode } from "react";
import { X } from "lucide-react";
import type { ArtifactConfigurationBinding } from "../../components/environment-binding-select";
import type { RoleAgentConfirmation } from "../../components/role-agent-panel";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import type {
  AgentRuntimeDescriptor,
  RoleAgentConversationState,
  RoleAgentExecutionBinding,
  RoleAgentRecommendation,
  RoleAgentSession,
} from "../../lib/types";

export type SessionInspectorTab = "collaboration" | "files" | "workflow" | "context";

const RoleAgentPanel = lazy(() =>
  import("../../components/role-agent-panel").then((module) => ({
    default: module.RoleAgentPanel,
  })),
);

export type AgentSessionInspectorProps = {
  open: boolean;
  tab: Exclude<SessionInspectorTab, "files">;
  workflow: ReactNode;
  context?: ReactNode;
  onClose: () => void;
  workspaceId: string;
  conversationId: string;
  runtimeId?: string;
  runtimes?: AgentRuntimeDescriptor[];
  onAssign?: (session: RoleAgentSession) => void;
  executionBindings?: Record<string, RoleAgentExecutionBinding | undefined>;
  onBindingChange?: (id: string, value: RoleAgentExecutionBinding | undefined) => void;
  actionError?: string;
  roleState?: RoleAgentConversationState;
  roleLoading: boolean;
  roleFailed: boolean;
  deciding: boolean;
  leaving: boolean;
  onRetryRoles: () => void;
  configurations: Record<string, ArtifactConfigurationBinding | undefined>;
  onConfigurationChange: (
    recommendationId: string,
    value: ArtifactConfigurationBinding | undefined,
  ) => void;
  onDecide: (
    recommendation: RoleAgentRecommendation,
    decision: "confirmed" | "dismissed",
    artifactConfiguration?: ArtifactConfigurationBinding,
    executionBinding?: RoleAgentExecutionBinding,
  ) => void;
  onConfirmAll?: (confirmations: RoleAgentConfirmation[]) => void;
  collaborationStartFailed?: boolean;
  onRetryCollaborationStart?: () => void;
  onLeave: (session: RoleAgentSession) => void;
};

export function AgentSessionInspector({
  open,
  tab,
  workflow,
  context,
  onClose,
  workspaceId,
  conversationId,
  runtimeId,
  onAssign,
  runtimes,
  executionBindings,
  onBindingChange,
  actionError,
  roleState,
  roleLoading,
  roleFailed,
  deciding,
  leaving,
  onRetryRoles,
  configurations,
  onConfigurationChange,
  onDecide,
  onConfirmAll,
  collaborationStartFailed,
  onRetryCollaborationStart,
  onLeave,
}: AgentSessionInspectorProps) {
  const { t } = useI18n();
  const [mountedTabs, setMountedTabs] = useState<Partial<Record<SessionInspectorTab, true>>>(() => (open ? { [tab]: true } : {}));
  useEffect(() => {
    if (open) setMountedTabs((current) => (current[tab] ? current : { ...current, [tab]: true }));
  }, [open, tab]);
  const showCollaboration = (open && tab === "collaboration") || Boolean(mountedTabs.collaboration);
  const showWorkflow = (open && tab === "workflow") || Boolean(mountedTabs.workflow);
  const showContext = (open && tab === "context") || Boolean(mountedTabs.context);
  return (
    <section className="flex h-full min-h-0 w-full min-w-0 flex-col" aria-label={t("chat.workspaceChatPage.sessionDetails")}>
      <header className="flex h-12 shrink-0 items-center justify-between gap-3 border-b border-border px-3">
        <span className="text-xs font-semibold">
          {t(tab === "collaboration" ? "chat.workspaceChatPage.collaboration_de1af8" : tab === "context" ? "contextObservation.contextTab" : "chat.workspaceChatPage.tasks")}
        </span>
        <Button
          variant="ghost"
          size="icon"
          className="size-8 min-h-8"
          type="button"
          aria-label={t("chat.workspaceChatPage.closeSessionDetails")}
          onClick={onClose}
        >
          <X size={16} />
        </Button>
      </header>
      <div hidden={tab !== "collaboration"} className="min-h-0 flex-1 [&[hidden]]:hidden">
        {showCollaboration && (
          <Suspense fallback={null}>
            <RoleAgentPanel
              key={conversationId}
              workspaceId={workspaceId}
              conversationId={conversationId}
              runtimeId={runtimeId}
              onAssign={onAssign}
              runtimes={runtimes}
              executionBindings={executionBindings}
              onBindingChange={onBindingChange}
              actionError={actionError}
              state={roleState}
              loading={roleLoading}
              failed={roleFailed}
              deciding={deciding}
              leaving={leaving}
              onRetry={onRetryRoles}
              configurations={configurations}
              onConfigurationChange={onConfigurationChange}
              onDecide={onDecide}
              onConfirmAll={onConfirmAll}
              collaborationStartFailed={collaborationStartFailed}
              onRetryCollaborationStart={onRetryCollaborationStart}
              onLeave={onLeave}
            />
          </Suspense>
        )}
      </div>
      <div hidden={tab !== "workflow"} className="min-h-0 flex-1 [&[hidden]]:hidden">
        {showWorkflow ? workflow : null}
      </div>
      <div hidden={tab !== "context"} className="min-h-0 flex-1 [&[hidden]]:hidden">
        {showContext ? context : null}
      </div>
    </section>
  );
}
