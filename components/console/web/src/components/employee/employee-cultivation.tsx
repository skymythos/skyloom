import { useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { colleagueFailure, type ColleagueApi, type ColleagueScope, type Employee } from "../../store/colleague-store";
import { cultivationReason } from "../../lib/employee-cultivation";
import { mergeEmployeeMaterials, type EmployeeMaterial } from "../../lib/employee-materials";
import { useI18n } from "../use-i18n";
import { PageFormField, PageSection, PageState } from "../product/page";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { SaveButton } from "../ui/save-button";
import { Textarea } from "../ui/textarea";
import { EmployeeCapabilityChanges } from "./employee-capability-changes";
import { EmployeeMaterialDialog } from "./employee-material-dialog";
import { EmployeeTrainingSources } from "./employee-training-sources";
import { useEmployeeCultivation } from "./use-employee-cultivation";
import { EmployeeCultivationRecovery } from "./employee-cultivation-recovery";

type Props = {
  scope: ColleagueScope;
  employee: Employee;
  api: ColleagueApi;
  onApplied?: () => void;
};

export function EmployeeCultivation(props: Props) {
  const { t } = useI18n();
  if (!props.employee.canTrain) return <PageState kind="empty" title={t("employee.cultivation.denied")} />;
  if (!props.api.cultivation || !props.api.saveCultivation || !props.api.prepareCultivation || !props.api.editCultivation || !props.api.verifyCultivation || !props.api.applyCultivation) return <PageState kind="error" title={t("employee.cultivation.unavailable")} />;
  return <CultivationWorkspace key={JSON.stringify([props.scope.ownerId, props.scope.workspaceId, props.employee.id])} {...props} />;
}

function CultivationWorkspace({ scope, employee, api, onApplied }: Props) {
  const { t } = useI18n();
  const cultivation = useEmployeeCultivation(scope, employee, api, onApplied);
  const [adding, setAdding] = useState(false);
  const [sourcesOpen, setSourcesOpen] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const { state, busy, materials, guidance } = cultivation;
  if (cultivation.query.isPending) return <PageState kind="loading" title={t("employee.cultivation.loading")} />;
  if (cultivation.query.isError || !state) return <PageState kind="error" title={t("employee.cultivation.failed")} description={colleagueFailure(cultivation.query.error, t)} action={<Button variant="outline" onClick={() => void cultivation.query.refetch()}>{t("employee.cultivation.refresh")}</Button>} />;
  const selected = state.changes.filter(change => change.selected);
  const canApply = selected.length > 0 && selected.every(change => change.verified && !change.validationErrors?.length) && !cultivation.dirty && !cultivation.recovery.needsPrepare;
  const run = (kind: "prepare" | "verify") => { void cultivation.run({ kind }).catch(() => {}); };
  async function addMaterials(additions: EmployeeMaterial[]) {
    await cultivation.saveDraft({ materials: mergeEmployeeMaterials(materials, additions) });
  }
  async function apply() {
    try { await cultivation.run({ kind: "apply" }); setConfirming(false); } catch { /* 原位保留错误与确认框，允许重试。 */ }
  }
  return <div className="grid min-w-0 gap-8" data-slot="employee-cultivation">
    <PageSection variant="plain" title={t("employee.cultivation.materials")} actions={<><Button variant="outline" disabled={busy} onClick={() => setSourcesOpen(true)}>{t("employee.cultivation.chooseSources")}</Button><Button variant="outline" disabled={busy} onClick={() => setAdding(true)}><Plus />{t("employee.cultivation.addMaterials")}</Button></>}>
      <MaterialList materials={materials} busy={busy} onRemove={id => cultivation.update({ materials: materials.filter(item => item.id !== id) })} />
      <PageFormField label={t("employee.cultivation.guidance")} htmlFor="employee-cultivation-guidance"><Textarea id="employee-cultivation-guidance" rows={5} maxLength={16384} value={guidance} disabled={busy} onChange={event => cultivation.update({ guidance: event.target.value })} /></PageFormField>
      <div className="mt-4 flex flex-wrap gap-2"><SaveButton variant="outline" pending={cultivation.saving} disabled={busy || !cultivation.dirty} onClick={() => void cultivation.saveDraft().catch(() => {})}>{t("employee.cultivation.saveMaterials")}</SaveButton><Button disabled={busy || (!materials.length && !guidance.trim())} onClick={() => run("prepare")}>{t(cultivation.pendingAction === "prepare" ? "employee.cultivation.preparing" : "employee.cultivation.prepare")}</Button></div>
    </PageSection>
    <PageSection variant="plain" title={t("employee.cultivation.changes")}>
      <p className="mb-4 text-xs text-muted-foreground">{t("employee.cultivation.checkHint")}</p>
      <EmployeeCapabilityChanges key={cultivation.recovery.discarded} changes={state.changes} busy={busy} sourceNames={Object.fromEntries(materials.map(item => [item.id, item.name]))} onChange={async changes => { await cultivation.run({ kind: "edit", changes }); }} />
      {!state.changes.length && <p className="text-sm text-muted-foreground">{t("employee.cultivation.emptyChanges")}</p>}
      <div className="mt-4 flex flex-wrap gap-2"><Button variant="outline" disabled={busy || !selected.length} onClick={() => run("verify")}>{t(cultivation.pendingAction === "verify" ? "employee.cultivation.checking" : "employee.cultivation.checkSelected")}</Button><Button disabled={busy || !canApply} onClick={() => setConfirming(true)}>{t("employee.cultivation.apply")}</Button></div>
    </PageSection>
    {cultivation.error && !confirming && <p role="alert" className="text-sm text-destructive">{colleagueFailure(cultivation.error, t)}</p>}
    {cultivation.applied && <p role="status" className="text-sm">{t("employee.cultivation.applied")}</p>}
    {sourcesOpen && <EmployeeTrainingSources scope={scope} employeeId={employee.id} api={api} onAdd={addMaterials} onClose={() => setSourcesOpen(false)} />}
    {adding && <EmployeeMaterialDialog scope={scope} existing={materials} onAdd={addMaterials} onClose={() => setAdding(false)} />}
    {confirming && <Dialog open title={t("employee.cultivation.applyTitle")} busy={busy} closeDisabled={busy} onClose={() => setConfirming(false)} footer={<><Button variant="ghost" disabled={busy} onClick={() => setConfirming(false)}>{t("employee.cultivation.cancel")}</Button><SaveButton pending={busy} disabled={!canApply} onClick={() => void apply()}>{t("employee.cultivation.confirmApply")}</SaveButton></>}><p className="text-sm">{t("employee.cultivation.applyHint")}</p>{cultivation.error && <p role="alert" className="mt-3 text-sm text-destructive">{colleagueFailure(cultivation.error, t)}</p>}</Dialog>}
    {cultivation.recovery.needsPrepare && <p role="status" className="text-sm">{t("employee.cultivation.prepareAgain")}</p>}
    <EmployeeCultivationRecovery recovery={cultivation.recovery} onResolved={keep => { setConfirming(false); if (!keep) { setAdding(false); setSourcesOpen(false); } }} />
  </div>;
}

function MaterialList({ materials, busy, onRemove }: { materials: EmployeeMaterial[]; busy: boolean; onRemove: (id: string) => void }) {
  const { t } = useI18n();
  return <ul className="mb-5 grid gap-2">{materials.map(item => <li key={item.id} className="flex min-w-0 items-center gap-3 rounded-lg bg-surface-subtle p-3"><div className="min-w-0 flex-1"><p className="break-words text-sm">{item.name}</p>{item.available === false && item.unavailableReason && <p role="status" className="text-xs text-destructive">{cultivationReason(item.unavailableReason, t, "employee.cultivation.materialUnavailable")}</p>}</div><Button variant="ghost" size="icon" disabled={busy} aria-label={t("employee.cultivation.removeMaterial", { name: item.name })} onClick={() => onRemove(item.id)}><Trash2 /></Button></li>)}</ul>;
}
