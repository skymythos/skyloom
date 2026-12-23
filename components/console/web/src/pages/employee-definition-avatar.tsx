import { memo } from "react";
import { EmployeeAvatar, employeeAvatarPreset, randomEmployeeAvatar, type EmployeeAvatarPreset } from "../components/employee/employee-avatar";
import { Button } from "../components/ui/button";
import { Shuffle } from "lucide-react";
import { useI18n } from "../components/use-i18n";
import type { Employee } from "../store/colleague-store";

/** 优先显示定义头像；旧定义缺失字段时沿用已关联员工的真实头像。 */
export const EmployeeDefinitionAvatar = memo(function EmployeeDefinitionAvatar({ assetId, preset, employee }: { assetId: string; preset?: string; employee?: Employee }) {
  const definition: Employee = { id: assetId, avatarPreset: preset ?? (employee ? employeeAvatarPreset(employee) : undefined), kind: "specialist", name: "", responsibility: "", revision: 0, lifecycle: "active", status: "ready", reasons: [] };
  return <EmployeeAvatar employee={definition} />;
});

export function EmployeeDefinitionAvatarField({ value, onChange }: { value?: EmployeeAvatarPreset; onChange: (preset: EmployeeAvatarPreset) => void }) {
  const { t } = useI18n();
  return <fieldset className="grid gap-2">
    <legend className="mb-2 text-xs font-medium">{t("employee.catalog.definitionAvatar")}</legend>
    <div className="flex items-center gap-3">
      <EmployeeDefinitionAvatar assetId="avatar-preview" preset={value} />
      <Button type="button" variant="outline" size="sm" onClick={() => onChange(randomEmployeeAvatar(value))}><Shuffle className="size-3.5" />{t("employee.platform.randomAvatar")}</Button>
    </div>
    <p className="text-xs text-muted-foreground">{t("employee.catalog.definitionAvatarHint")}</p>
  </fieldset>;
}
