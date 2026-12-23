import { useI18n } from "../../../components/use-i18n";
import { Button } from "../../../components/ui/button";
import { Dialog } from "../../../components/ui/dialog";
import { triggerLabel } from "../../../lib/fusion-agents/flow-rules";
import type { FlowDefinition } from "../../../lib/fusion-agents/contract";

export function ConfirmDialogs({
  flow,
  isNew,
  busy,
  open,
  onClose,
  onSingle,
  onConfirmPublish,
  onSaveDraftOnly,
  onDiscardAndLeave,
  onSaveDraftAndLeave,
  onConfirmRevert,
}: {
  flow: FlowDefinition;
  isNew: boolean;
  busy: boolean;
  open: "single" | "publish" | "leave" | "revert" | null;
  onClose: () => void;
  onSingle: () => void;
  onConfirmPublish: () => void;
  onSaveDraftOnly: () => void;
  onDiscardAndLeave: () => void;
  onSaveDraftAndLeave: () => Promise<void>;
  onConfirmRevert: () => void;
}) {
  const { t } = useI18n();
  const published = flow.publishedRevision !== null;
  const displayName = flow.name.trim() || t("agents.flows.untitled");
  return (
    <>
      <Dialog open={open === "single"} title={t("agents.flows.switchSingleTitle")} onClose={onClose}
        footer={<div className="flex justify-end gap-2"><Button variant="ghost" onClick={onClose}>{t("agents.action.cancel")}</Button><Button onClick={onSingle}>{t("agents.flows.switch")}</Button></div>}>
        <p className="text-sm">{t("agents.flows.switchSingleBody", { name: flow.steps[0]?.name ?? "", count: flow.steps.length - 1 })}</p>
      </Dialog>

      <Dialog
        open={open === "publish"}
        title={t(published ? "agents.flows.confirmApplyTitle" : "agents.flows.confirmEnableTitle")}
        busy={busy}
        closeDisabled={busy}
        onClose={onClose}
        footer={
          <div className="flex justify-end gap-2">
            <Button variant="ghost" disabled={busy} onClick={onClose}>{t("agents.action.cancel")}</Button>
            <Button variant="outline" disabled={busy} onClick={onSaveDraftOnly}>{t("agents.flows.saveDraftOnlyAction")}</Button>
            <Button disabled={busy} onClick={onConfirmPublish}>{t(published ? "agents.flows.confirmApplyAction" : "agents.flows.confirmEnableAction")}</Button>
          </div>
        }
      >
        <p className="text-sm leading-6 text-muted-foreground">
          {t(published ? "agents.flows.confirmApplyBody" : "agents.flows.confirmEnableBody", {
            name: displayName,
            trigger: triggerLabel(flow.trigger, t),
            revision: flow.publishedRevision ?? 0,
          })}
        </p>
      </Dialog>

      <Dialog
        open={open === "leave"}
        title={t("agents.flows.unsavedLeaveTitle")}
        busy={busy}
        closeDisabled={busy}
        onClose={onClose}
        footer={
          <div className="flex justify-end gap-2">
            <Button variant="outline" disabled={busy} onClick={onDiscardAndLeave}>{t("agents.flows.discardChangesAction")}</Button>
            <Button variant="outline" disabled={busy} onClick={() => void onSaveDraftAndLeave()}>{t("agents.flows.saveAsDraftAndLeave")}</Button>
            <Button disabled={busy} onClick={onClose}>{t("agents.flows.continueEditingAction")}</Button>
          </div>
        }
      >
        <p className="text-sm leading-6 text-muted-foreground">
          {t(isNew ? "agents.flows.unsavedLeaveBodyNew" : "agents.flows.unsavedLeaveBodyExisting")}
        </p>
      </Dialog>

      <Dialog
        open={open === "revert"}
        title={t("agents.flows.revertToLiveTitle")}
        busy={busy}
        closeDisabled={busy}
        onClose={onClose}
        footer={
          <div className="flex justify-end gap-2">
            <Button variant="ghost" disabled={busy} onClick={onClose}>{t("agents.action.cancel")}</Button>
            <Button disabled={busy} onClick={onConfirmRevert}>{t("agents.flows.revertToLiveConfirm")}</Button>
          </div>
        }
      >
        <p className="text-sm leading-6 text-muted-foreground">
          {t("agents.flows.revertToLiveBody", { revision: flow.publishedRevision ?? 0 })}
        </p>
      </Dialog>
    </>
  );
}
