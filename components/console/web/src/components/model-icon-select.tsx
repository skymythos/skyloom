import type { ModelIconBrand } from "../lib/types";
import { modelIconBrandOptions } from "../lib/model-brand";
import { ModelIcon } from "./model-icon";
import { SelectControl } from "./ui/select";
import { useI18n } from "./use-i18n";

// 空值恢复自动识别，选择只修改页面草稿，沿用最外层的保存动作。
export function ModelIconSelect({ modelId, value, disabled, onChange }: {
  modelId: string;
  value?: ModelIconBrand;
  disabled?: boolean;
  onChange: (value: ModelIconBrand | undefined) => void;
}) {
  const { t } = useI18n();
  return <SelectControl ariaLabel={t("settings.modelSettings.modelIconFor", { modelId })} value={value ?? "auto"}
    placeholder={t("settings.modelSettings.iconAutomatic")} disabled={disabled}
    options={[
      { value: "auto", label: t("settings.modelSettings.iconAutomatic"), icon: <ModelIcon modelId={modelId} /> },
      ...modelIconBrandOptions.map(option => ({ ...option, icon: <ModelIcon iconBrand={option.value} /> })),
      { value: "generic", label: t("settings.modelSettings.iconGeneric"), icon: <ModelIcon /> },
    ]}
    onChange={selected => onChange(selected === "generic" ? "generic" : modelIconBrandOptions.find(option => option.value === selected)?.value)} />;
}
