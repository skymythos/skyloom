import type { Employee } from "../../store/colleague-store";
import { EmployeeAvatar } from "./employee-avatar";
import { Button } from "../ui/button";
import { X } from "lucide-react";
import { useI18n } from "../use-i18n";

export function EmployeeChatContext({ employee, disabled, onRemove }: {
  employee: Employee; disabled: boolean; onRemove: () => void;
}) {
  const { t } = useI18n();
  return <div className="mb-3 flex flex-wrap items-center gap-2 text-sm" aria-label={t("employee.chat.employee")}>
    <span className="text-xs text-muted-foreground">{t("employee.chat.employee")}</span>
    <EmployeeAvatar employee={employee} />
    <span className="min-w-0 break-words">{employee.name}</span>
    <Button type="button" variant="ghost" size="icon" aria-label={t("employee.chat.remove")} disabled={disabled} onClick={onRemove}><X /></Button>
  </div>;
}
