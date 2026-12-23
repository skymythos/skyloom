import { useI18n } from "../use-i18n";
import { useRef, useState, type ReactNode, type RefObject } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { MoreHorizontal, UserRoundMinus } from "lucide-react";
import { createRequestId } from "../../lib/request-id";
import { colleagueFailure, colleagueQueryKey, type ColleagueApi, type ColleagueScope, type Employee } from "../../store/colleague-store";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuTrigger } from "../ui/dropdown-menu";

type Action = "retire" | "restore";

/** 低频员工生命周期动作只在详情按需读取，提交后从权威员工投影刷新列表与详情。 */
export function EmployeeLifecycleActions({ employee, scope, api, children, triggerRef }: { employee: Employee; scope: ColleagueScope; api: ColleagueApi; children?: ReactNode; triggerRef?: RefObject<HTMLButtonElement | null> }) {
  const { t } = useI18n();
  const [action, setAction] = useState<Action | null>(null);
  const queryClient = useQueryClient();
  const refresh = () => void queryClient.invalidateQueries({ queryKey: colleagueQueryKey(scope) });
  const close = () => setAction(null);
  if (employee.kind === "root") return null;
  return <>
    <DropdownMenu>
      <DropdownMenuTrigger asChild><Button ref={triggerRef} type="button" variant="outline" size="sm"><MoreHorizontal size={16} />{t("employee.overview.more")}</Button></DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {children}
        <DropdownMenuLabel>{t("employee.overview.usageManagement")}</DropdownMenuLabel>
        {employee.lifecycle === "active"
          ? <DropdownMenuItem variant="destructive" onSelect={() => setAction("retire")}>{t("employee.employeeLifecycleActions.deactivateEmployee")}</DropdownMenuItem>
          : <DropdownMenuItem onSelect={() => setAction("restore")}>{t("employee.employeeLifecycleActions.restoreEmployee")}</DropdownMenuItem>}
      </DropdownMenuContent>
    </DropdownMenu>
    {(action === "retire" || action === "restore") && <LifecycleDialog fallbackFocusRef={triggerRef} key={`${employee.id}:${employee.revision}:${action}`} employee={employee} api={api} action={action} onClose={close} onChanged={() => { refresh(); close(); }} onRefresh={refresh} />}
  </>;
}

export function EmployeeRetireAction({ employee, scope, api, fallbackFocusRef, onRetired, selected = false }: { employee: Employee; scope: ColleagueScope; api: ColleagueApi; fallbackFocusRef: RefObject<HTMLElement | null>; onRetired: () => void; selected?: boolean }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const triggerRef = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const refresh = () => client.invalidateQueries({ queryKey: colleagueQueryKey(scope) });
  if (employee.kind === "root" || employee.lifecycle !== "active") return null;
  return <>
    <Button ref={triggerRef} variant="outline" size="sm" className={`shrink-0 text-muted-foreground group-hover:pointer-events-auto group-hover:opacity-100 group-focus-within:pointer-events-auto group-focus-within:opacity-100 focus-visible:pointer-events-auto focus-visible:opacity-100 hover:bg-destructive-soft hover:text-destructive ${selected ? "opacity-100" : "pointer-events-none opacity-0"}`} aria-label={t("employee.catalog.fireNamed", { name: employee.name })} title={t("employee.catalog.fire")} onClick={() => setOpen(true)}><UserRoundMinus className="size-3.5" aria-hidden="true" />{t("employee.catalog.fire")}</Button>
    {open && <LifecycleDialog key={`${employee.id}:${employee.revision}`} employee={employee} api={api} action="retire" retireLabel={t("employee.catalog.fire")} currentEmployee={selected} fallbackFocusRef={fallbackFocusRef} onClose={() => setOpen(false)} onRefresh={refresh} onChanged={async () => { await refresh(); setOpen(false); onRetired(); }} />}
  </>;
}

function LifecycleDialog({ employee, api, action, onClose, onChanged, onRefresh, fallbackFocusRef, retireLabel, currentEmployee }: { retireLabel?: string; currentEmployee?: boolean; fallbackFocusRef?: RefObject<HTMLElement | null>; employee: Employee; api: ColleagueApi; action: "retire" | "restore"; onClose: () => void; onChanged: () => void; onRefresh: () => void }) {
  const { t } = useI18n();
  const [key] = useState(createRequestId);
  const verb = action === "retire" ? retireLabel ?? t("employee.employeeLifecycleActions.deactivate") : t("employee.employeeLifecycleActions.restore");
  const mutation = useMutation({ mutationFn: () => api[action]({ employeeId: employee.id, expectedRevision: employee.revision, idempotencyKey: key }), onSuccess: onChanged });
  return <Dialog fallbackFocusRef={fallbackFocusRef} initialFocusSelector="[data-lifecycle-cancel]" open title={`${verb} ${employee.name}`} onClose={onClose} closeDisabled={mutation.isPending} footer={<><Button data-lifecycle-cancel variant="ghost" disabled={mutation.isPending} onClick={onClose}>{t("employee.employeeLifecycleActions.cancel")}</Button><Button variant={action === "retire" ? "destructive" : "default"} disabled={mutation.isPending} onClick={() => mutation.mutate()}>{mutation.isPending ? t("employee.employeeLifecycleActions.currently", { value1: verb }) : t("employee.employeeLifecycleActions.confirm", { value1: verb })}</Button></>}>
    <p className="text-sm">{action === "retire" ? t(retireLabel ? "employee.catalog.fireHint" : "employee.employeeLifecycleActions.afterDeactivationTheEmployeeCannotTakeOn") : t("employee.employeeLifecycleActions.rolesAndExecutionDependenciesAreRecheckedAfter")}</p>
    {currentEmployee && <p className="mt-2 text-xs text-muted-foreground">{t("employee.catalog.fireCurrentHint")}</p>}
    {mutation.isError && <div role="alert" className="mt-3 grid gap-2 text-sm text-destructive"><p>{colleagueFailure(mutation.error, t)}</p><Button variant="outline" size="sm" className="justify-self-start" onClick={onRefresh}>{t("employee.employeeLifecycleActions.reloadCurrentEmployees")}</Button></div>}
  </Dialog>;
}
