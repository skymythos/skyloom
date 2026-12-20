import { ManagedAgentDraftSummary } from "../editor/managed-agent-draft-summary";
import type { AutopilotManagedAgent, AutopilotPublishPreview } from "../../../api/generated/models";
import type { MessageKey } from "../../../lib/i18n";
import { describeError } from "../../../lib/query-feedback";
import { Button } from "../../ui/button";
import { Dialog } from "../../ui/dialog";
import { useI18n } from "../../use-i18n";

const PUBLISH_BLOCKER_KEYS: Readonly<Record<string, MessageKey>> = {
  legacy_responsibility_requires_instruction_decision: "autopilot.publish.legacyResponsibilities",
  employee_source_import_required: "autopilot.publish.blocker.employeeSourceImportRequired",
  knowledge_execution_unavailable: "autopilot.publish.blocker.knowledgeExecutionUnavailable",
  workspace_skill_unavailable: "autopilot.publish.blocker.workspaceSkillUnavailable",
  skill_downloads_unavailable: "autopilot.publish.blocker.skillDownloadsUnavailable",
  mcp_automation_unavailable: "autopilot.publish.blocker.mcpAutomationUnavailable",
  workspace_mcp_configuration_unavailable: "autopilot.publish.blocker.workspaceMcpConfigurationUnavailable",
  mcp_requires_workspace_environment: "autopilot.publish.blocker.mcpRequiresWorkspaceEnvironment",
  mcp_duplicate_binding: "autopilot.publish.blocker.mcpDuplicateBinding",
  mcp_asset_disabled: "autopilot.publish.blocker.mcpAssetDisabled",
  mcp_asset_deprecated: "autopilot.publish.blocker.mcpAssetDeprecated",
  mcp_asset_unavailable: "autopilot.publish.blocker.mcpAssetUnavailable",
  exact_workspace_model_required: "autopilot.publish.blocker.exactWorkspaceModelRequired",
  workspace_model_unavailable: "autopilot.publish.blocker.workspaceModelUnavailable",
  workspace_environment_unavailable: "autopilot.publish.blocker.workspaceEnvironmentUnavailable",
};

export function ManagedAgentPublishDialog({
  preview,
  agent,
  environmentName,
  automationFlow,
  pending,
  publishError,
  onClose,
  onConfirm,
}: {
  preview: AutopilotPublishPreview;
  agent: AutopilotManagedAgent;
  environmentName?: string;
  automationFlow: boolean;
  pending: boolean;
  publishError: unknown;
  onClose: () => void;
  onConfirm: () => void;
}) {
  const { t } = useI18n();
  const blockers = preview.blockers ?? [];
  const blocking = blockers.filter((b) => b !== "mcp_automation_unavailable");
  const advisory = blockers.filter((b) => b === "mcp_automation_unavailable");
  const statusKey = preview.automationAvailable
    ? "autopilot.publish.eligible"
    : !automationFlow && preview.interactionAvailable
      ? "autopilot.publish.interactionOnly"
      : automationFlow && blocking.length === 0
        ? "autopilot.publish.ineligible"
        : "autopilot.publish.blocked";

  return (
    <Dialog
      open
      title={t("autopilot.publish.preview")}
      description={t("autopilot.publish.previewDescription")}
      busy={pending}
      closeDisabled={pending}
      onClose={onClose}
      footer={
        <>
          <Button type="button" variant="outline" disabled={pending} onClick={onClose}>
            {t("agents.action.cancel")}
          </Button>
          <Button
            type="button"
            disabled={pending || !(automationFlow ? preview.automationAvailable : preview.interactionAvailable)}
            onClick={onConfirm}
          >
            {t(pending ? "autopilot.editor.publishing" : "autopilot.publish.confirm")}
          </Button>
        </>
      }
    >
      <div className="grid gap-3 text-sm">
        <strong className="break-all">{agent.name}</strong>
        <ManagedAgentDraftSummary draft={agent} />
        <span>{t("autopilot.publish.draftRevision", { revision: preview.draftRevision })}</span>
        {preview.model && <span>{t("autopilot.import.model")} · {preview.model}</span>}
        {preview.runtime && <span>{t("autopilot.publish.runtime")} · {preview.runtime}</span>}
        {preview.environmentId && <span>{t("agents.term.environment")} · {environmentName ?? preview.environmentId}</span>}
        <p role="status">{t(statusKey)}</p>
        {blocking.map((blocker) => (
          <p key={blocker} className="text-xs text-destructive">
            {PUBLISH_BLOCKER_KEYS[blocker] ? t(PUBLISH_BLOCKER_KEYS[blocker]) : blocker}
          </p>
        ))}
        {advisory.map((blocker) => (
          <p key={blocker} className="text-xs text-warning">
            {PUBLISH_BLOCKER_KEYS[blocker] ? t(PUBLISH_BLOCKER_KEYS[blocker]) : blocker}
          </p>
        ))}
        {publishError ? <p role="alert" className="text-xs text-destructive">{describeError(publishError, { t }).message}</p> : null}
      </div>
    </Dialog>
  );
}
