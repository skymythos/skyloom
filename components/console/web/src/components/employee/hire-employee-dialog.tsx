import { useI18n } from "../use-i18n";
import { createRequestId } from "../../lib/request-id";
import { useState, type RefObject } from "react";
import { useMutation } from "@tanstack/react-query";
import type { MutationFeedback } from "../../lib/query-feedback";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import {
  colleagueFailure,
  type ColleagueApi,
  type ColleagueScope,
  type Employee,
  type LearningOperation,
} from "../../store/colleague-store";

export interface HireEmployeeDialogProps {
  scope: ColleagueScope;
  api: ColleagueApi;
  role: { assetId: string; displayName: string };
  fallbackFocusRef?: RefObject<HTMLElement | null>;
  feedback?: MutationFeedback;
  onClose: () => void;
  onHired: (result: {
    employee: Employee;
    operation?: LearningOperation;
  }) => void;
}
/** 固定 Release 与作用域快照，雇用结果仅由服务器 employee/operation 回执确认。 */
export function HireEmployeeDialog(props: HireEmployeeDialogProps) {
  return (
    <ScopedHireEmployeeDialog
      key={`${props.scope.ownerId}:${props.scope.workspaceId}`}
      {...props}
    />
  );
}
function ScopedHireEmployeeDialog(props: HireEmployeeDialogProps) {
  const { t } = useI18n();
  // 即使调用方在浮层开启期间刷新角色列表，本次确认仍针对开启时的固定版本。
  const [snapshot] = useState(() => ({ scope: props.scope, role: props.role }));
  const [key] = useState(() => createRequestId());
  const hire = useMutation({
    meta: { feedback: props.feedback },
    mutationFn: () =>
      props.api.hire({
        ...snapshot.scope,
        templateId: snapshot.role.assetId,
        idempotencyKey: key,
      }),
    onSuccess: (result) => props.onHired(result),
  });
  return (
    <Dialog
      open
      title={t("employee.hireEmployeeDialog.hireEmployee")}
      onClose={props.onClose}
      fallbackFocusRef={props.fallbackFocusRef}
      closeDisabled={hire.isPending}
      footer={
        <>
          <Button
            variant="ghost"
            disabled={hire.isPending}
            onClick={props.onClose}
          >
            {t("employee.hireEmployeeDialog.cancel")}</Button>
          <Button disabled={hire.isPending} onClick={() => hire.mutate()}>
            {hire.isPending ? t("employee.hireEmployeeDialog.preparingCapabilities") : t("employee.hireEmployeeDialog.confirmHire")}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <p className="break-words text-sm">
          {snapshot.role.displayName}
        </p>
        <p className="text-xs text-muted-foreground">{t("employee.catalog.hireIdentity")}</p>
        <p className="text-xs text-muted-foreground">
          {t("employee.hireEmployeeDialog.thisEmployeeBelongsToYouRoleAnd")}</p>
        {hire.isError && (
          <p role="alert" className="text-sm text-destructive">
            {colleagueFailure(hire.error, t)}
          </p>
        )}
      </div>
    </Dialog>
  );
}
