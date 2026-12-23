import { Button } from "../../components/ui/button";
import { Dialog } from "../../components/ui/dialog";
import { useI18n } from "../../components/use-i18n";
import { useDeleteFlows, type FlowDeleteTarget } from "../../lib/fusion-agents/mutations";
import { formatTranslatedError } from "../../lib/i18n-errors";

export function FlowBulkDeleteDialog({ flows, onDeleted, onClose }: { flows: FlowDeleteTarget[]; onDeleted: (ids: string[]) => void; onClose: () => void }) {
  const { t } = useI18n();
  const remove = useDeleteFlows();
  const failures = remove.data?.failed;
  const targets = failures?.map(({ flow }) => flow) ?? flows;
  const confirm = () => {
    if (remove.isPending) return;
    remove.mutate(targets, {
      onSuccess: ({ deleted, failed }) => {
        onDeleted(deleted);
        if (!failed.length) onClose();
      },
    });
  };
  return (
    <Dialog open title={t("automation.flows.bulkDeleteTitle", { count: targets.length })} busy={remove.isPending} closeDisabled={remove.isPending} onClose={onClose}
      footer={<><Button variant="ghost" disabled={remove.isPending} onClick={onClose}>{t("agents.action.cancel")}</Button><Button variant="destructive" disabled={remove.isPending} onClick={confirm}>{t(failures?.length ? "automation.flows.retryDelete" : "agents.action.delete")}</Button></>}>
      <p className="text-sm">{t("template.lifecycle.deleteBody")}</p>
      {failures?.length ? <div role="alert" className="mt-3 text-xs text-destructive">
        <p>{t("automation.flows.bulkDeleteFailed", { count: failures.length })}</p>
        <ul className="mt-2 grid max-h-64 gap-2 overflow-y-auto">
          {failures.map(({ flow, error }) => <li key={flow.id}>{flow.name || t("agents.flows.untitled")}: {formatTranslatedError(t, error, "agents.feedback.deleteFailed")}</li>)}
        </ul>
      </div> : <ul className="mt-3 grid max-h-64 gap-2 overflow-y-auto text-xs text-muted-foreground">
        {targets.map(flow => <li key={flow.id}>{flow.name || t("agents.flows.untitled")}</li>)}
      </ul>}
    </Dialog>
  );
}
