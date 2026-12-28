import { memo } from "react";
import { Shuffle } from "lucide-react";
import {
  EmployeeAvatar,
  employeeAvatarPreset,
  randomEmployeeAvatar,
  type EmployeeAvatarPreset,
} from "../components/employee/employee-avatar";
import { EmployeeAvatarStudio } from "../components/employee/avatar/studio";
import { Button } from "../components/ui/button";
import { Disclosure } from "../components/ui/disclosure";
import { useI18n } from "../components/use-i18n";
import type { Employee } from "../store/colleague-store";

/** 优先显示定义头像；旧定义缺失字段时沿用已关联员工的真实头像。 */
export const EmployeeDefinitionAvatar = memo(function EmployeeDefinitionAvatar({
  assetId,
  preset,
  employee,
}: {
  assetId: string;
  preset?: string;
  employee?: Employee;
}) {
  const definition: Employee = {
    id: assetId,
    avatarPreset: preset ?? (employee ? employeeAvatarPreset(employee) : undefined),
    kind: "specialist",
    name: "",
    responsibility: "",
    revision: 0,
    lifecycle: "active",
    status: "ready",
    reasons: [],
  };
  return <EmployeeAvatar employee={definition} />;
});

export function EmployeeDefinitionAvatarField({
  value,
  onChange,
}: {
  value?: EmployeeAvatarPreset;
  onChange: (preset: EmployeeAvatarPreset) => void;
}) {
  const { t } = useI18n();
  const effective = employeeAvatarPreset({ id: "avatar-preview", avatarPreset: value });
  return (
    <fieldset className="grid gap-2.5 min-w-0">
      <legend className="mb-1 text-xs font-medium">{t("employee.catalog.definitionAvatar")}</legend>
      <div className="flex flex-wrap items-center gap-2.5">
        <EmployeeDefinitionAvatar assetId="avatar-preview" preset={effective} />
        <Button type="button" variant="outline" size="sm" onClick={() => onChange(randomEmployeeAvatar(effective))}>
          <Shuffle className="size-3.5" aria-hidden="true" />
          {t("employee.platform.randomAvatar")}
        </Button>
      </div>
      <Disclosure title={t("employee.platform.customizeAvatar")}>
        <EmployeeAvatarStudio value={effective} onChange={onChange} showRandomButton={false} />
      </Disclosure>
      <p className="text-xs text-muted-foreground">{t("employee.catalog.definitionAvatarHint")}</p>
    </fieldset>
  );
}
