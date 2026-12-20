import { useRef, useState } from "react";
import { ApiClientError } from "../../api/errors";
import type { EmployeeCultivationState } from "../../lib/employee-cultivation";
import { colleagueFailure, type ColleagueApi, type ColleagueScope, type Employee } from "../../store/colleague-store";
import { useConsoleStateMutation } from "../console-state-provider";
import { useI18n } from "../use-i18n";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";

export type CultivationDraft = Pick<EmployeeCultivationState, "materials" | "guidance"> & { baseRevision: number };
type Conflict = { local: EmployeeCultivationState; preserveMaterials: boolean; latest?: EmployeeCultivationState; employeeRevision?: number };
type RecoveryInput = {
  scope: ColleagueScope;
  employee: Employee;
  api: ColleagueApi;
  assertActive: () => void;
  receive: (value: EmployeeCultivationState) => Promise<void>;
  setDraft: (value: CultivationDraft | undefined) => void;
  resetErrors: () => void;
};

/** 冲突后只经明确确认更换基础；重读本身不写缓存，也不重放业务动作。 */
export function useCultivationRecovery({ scope, employee, api, assertActive, receive, setDraft, resetErrors }: RecoveryInput) {
  const [conflict, setConflict] = useState<Conflict>();
  const [needsPrepare, setNeedsPrepare] = useState(false);
  const [discarded, setDiscarded] = useState(0);
  const employeeRevision = useRef(employee.revision);
  const read = useConsoleStateMutation({
    meta: { feedback: { error: "inline", success: false } },
    mutationFn: async () => {
      assertActive();
      const target = { ...scope, employeeId: employee.id };
      const [latest, current] = await Promise.all([api.cultivation!(target, new AbortController().signal), api.get(target, new AbortController().signal)]);
      assertActive();
      return { latest, employeeRevision: current.revision };
    },
    onSuccess: value => { assertActive(); setConflict(current => current && { ...current, ...value }); },
  });
  const accept = useConsoleStateMutation({
    meta: { feedback: { error: "inline", success: false } },
    mutationFn: async (keep: boolean) => {
      if (!conflict?.latest) return;
      await receive(conflict.latest);
      assertActive();
      employeeRevision.current = Math.max(employeeRevision.current, conflict.employeeRevision!);
      if (keep && conflict.preserveMaterials) setDraft({ baseRevision: conflict.latest.revision, materials: conflict.local.materials, guidance: conflict.local.guidance });
      if (!keep) setDiscarded(value => value + 1);
      setNeedsPrepare(true);
      resetErrors();
      setConflict(undefined);
    },
  });
  function capture(error: unknown, local: EmployeeCultivationState, preserveMaterials: boolean) {
    if (!(error instanceof ApiClientError) || error.status !== 409 || !["cultivation.employee_conflict", "employee.revision_conflict"].includes(error.code)) return;
    assertActive();
    read.reset(); accept.reset(); setConflict({ local, preserveMaterials });
  }
  return { conflict, capture, read, accept, needsPrepare, prepared: () => setNeedsPrepare(false), discarded, employeeRevision: Math.max(employee.revision, employeeRevision.current), close: () => setConflict(undefined) };
}

export function EmployeeCultivationRecovery({ recovery, onResolved }: { recovery: ReturnType<typeof useCultivationRecovery>; onResolved: (keep: boolean) => void }) {
  const { t } = useI18n();
  const { conflict, read, accept } = recovery;
  if (!conflict) return null;
  const busy = read.isPending || accept.isPending;
  const error = read.error ?? accept.error;
  const resolve = (keep: boolean) => { void accept.mutateAsync(keep).then(() => onResolved(keep)).catch(() => {}); };
  return <Dialog open title={t("employee.cultivation.conflictTitle")} busy={busy} closeDisabled={busy} onClose={recovery.close} footer={<>
    <Button variant="ghost" disabled={busy} onClick={recovery.close}>{t("employee.cultivation.cancel")}</Button>
    {!conflict.latest ? <Button disabled={busy} onClick={() => read.mutate()}>{t("employee.cultivation.refresh")}</Button> : <><Button variant="outline" disabled={busy} onClick={() => resolve(false)}>{t("employee.cultivation.discardInput")}</Button><Button disabled={busy} onClick={() => resolve(true)}>{t("employee.cultivation.keepInput")}</Button></>}
  </>}>
    <p className="text-sm text-muted-foreground">{t("employee.cultivation.conflictHint")}</p>
    {conflict.latest && <div className="mt-5 grid min-w-0 gap-5"><ConflictContent label={t("employee.cultivation.serverInput")} state={conflict.latest} /><ConflictContent label={t("employee.cultivation.localInput")} state={conflict.preserveMaterials ? conflict.local : { ...conflict.local, materials: [], guidance: "" }} /></div>}
    {error && <p role="alert" className="mt-3 text-sm text-destructive">{colleagueFailure(error, t)}</p>}
  </Dialog>;
}

function ConflictContent({ label, state }: { label: string; state: EmployeeCultivationState }) {
  return <section className="grid min-w-0 gap-2"><h3 className="text-sm font-semibold">{label}</h3><div className="max-h-56 overflow-auto whitespace-pre-wrap break-words text-sm"><p>{state.guidance}</p><ul>{state.materials.map(item => <li key={item.id}>{item.name}</li>)}</ul>{state.changes.map(change => <div key={change.id}><h4 className="font-medium">{change.title}</h4><p>{change.after}</p></div>)}</div></section>;
}
