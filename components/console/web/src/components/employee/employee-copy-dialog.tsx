import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { useI18n } from "../use-i18n";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { Input } from "../ui/input";
import { PageFormField } from "../product/page";
import { SaveButton } from "../ui/save-button";
import { createRequestId } from "../../lib/request-id";
import type { ColleagueApi, ColleagueScope, Employee } from "../../store/colleague-store";

/** 复制必须重新命名；工作和经验由服务端冻结保留，来源引用不随副本改写。 */
export function EmployeeCopyDialog({ employee, scope, api, onClose, onCopied }: {
  employee: Employee;
  scope: ColleagueScope;
  api: ColleagueApi;
  onClose: () => void;
  onCopied: (employee: Employee) => void;
}) {
  const { t, formatError } = useI18n();
  const [name, setName] = useState(t("employee.platform.copy.defaultName", { name: employee.name }));
  const [key] = useState(createRequestId);
  const trimmed = name.trim();
  const invalid = !trimmed || trimmed === employee.name;
  const mutation = useMutation({
    mutationFn: () => api.copy!({ ...scope, sourceEmployeeId: employee.id, displayName: trimmed, idempotencyKey: key }),
    onSuccess: onCopied,
  });
  return <Dialog open title={t("employee.platform.copy.title")} className="w-[min(36rem,calc(100vw-2rem))]" onClose={onClose} busy={mutation.isPending} closeDisabled={mutation.isPending} footer={<><Button type="button" variant="ghost" disabled={mutation.isPending} onClick={onClose}>{t("employee.platform.copy.cancel")}</Button><SaveButton type="button" pending={mutation.isPending} disabled={invalid || mutation.isPending} onClick={() => mutation.mutate()}>{t("employee.platform.copy.submit")}</SaveButton></>}>
    <div className="grid gap-4">
      <p className="text-sm leading-6 text-muted-foreground">{t("employee.platform.copy.hint")}</p>
      <PageFormField label={t("employee.platform.copy.name")} htmlFor="employee-copy-name">
        <Input id="employee-copy-name" value={name} maxLength={120} disabled={mutation.isPending} onChange={event => setName(event.target.value)} />
      </PageFormField>
      {trimmed === employee.name && <p role="alert" className="text-sm text-destructive">{t("employee.platform.copy.sameName")}</p>}
      {mutation.isError && <p role="alert" className="text-sm text-destructive">{formatError(mutation.error, "employee.platform.copy.failed")}</p>}
    </div>
  </Dialog>;
}
