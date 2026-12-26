import { useState } from "react";
import { Link } from "react-router-dom";
import { useAutopilotAgents } from "../../../lib/autopilot/queries";
import { describeError } from "../../../lib/query-feedback";
import { managedEmployeeCreateHref } from "../../../lib/autopilot/managed-agent-links";
import { ResourceActions, ResourceActionButton, ResourceActionLink } from "../../resource-actions";
import { Button } from "../../ui/button";
import { Dialog } from "../../ui/dialog";
import { useI18n } from "../../use-i18n";

export function EmployeeManagedAgents({ workspaceId, employeeId, active }: { workspaceId: string; employeeId: string; active: boolean }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const agents = useAutopilotAgents(workspaceId, open);
  const items = (agents.data ?? []).filter((agent) => (agent.employeeSource?.employeeId || (agent.sourceMode === "employee" ? agent.employeeRefId : "")) === employeeId);

  return <>
    <ResourceActions>
      {active && <ResourceActionLink to={managedEmployeeCreateHref(workspaceId, employeeId)}>{t("autopilot.import.createFromEmployee")}</ResourceActionLink>}
      <ResourceActionButton onClick={() => setOpen(true)}>{t("autopilot.import.related")}</ResourceActionButton>
    </ResourceActions>
    <Dialog open={open} title={t("autopilot.import.related")} onClose={() => setOpen(false)}>
      {agents.isPending && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
      {agents.isError && <div role="alert" className="flex flex-wrap items-center gap-2 text-xs text-destructive">
        {describeError(agents.error, { t }).message}
        <Button type="button" size="sm" variant="outline" onClick={() => void agents.refetch()}>{t("common.retry")}</Button>
      </div>}
      {agents.isSuccess && !items.length && <p className="text-xs text-muted-foreground">{t("autopilot.import.noRelated")}</p>}
      <ul className="grid gap-2">
        {items.map((agent) => (
          <li key={agent.id} className="flex flex-wrap items-center gap-2 text-sm">
            <Link className="underline" to={`/w/${encodeURIComponent(workspaceId)}/agents/managed/${encodeURIComponent(agent.id)}`}>{agent.name}</Link>
            {agent.employeeSource && <span className="text-xs text-muted-foreground">{t("autopilot.import.sourceRevision", { revision: agent.employeeSource.revision })}</span>}
          </li>
        ))}
      </ul>
    </Dialog>
  </>;
}
