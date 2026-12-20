import { ManagedAgentDraftSummary } from "../editor/managed-agent-draft-summary";
import type { AutopilotManagedAgent, AutopilotPublishPreview } from "../../../api/generated/models";
import { describeError } from "../../../lib/query-feedback";
import { Button } from "../../ui/button";
import { Dialog } from "../../ui/dialog";
import { useI18n } from "../../use-i18n";
import { formatPublishBlocker } from "./publish-blockers";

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
            {formatPublishBlocker(t, blocker)}
          </p>
        ))}
        {advisory.map((blocker) => (
          <p key={blocker} className="text-xs text-warning">
            {formatPublishBlocker(t, blocker)}
          </p>
        ))}
        {publishError ? <p role="alert" className="text-xs text-destructive">{describeError(publishError, { t }).message}</p> : null}
      </div>
    </Dialog>
  );
}
