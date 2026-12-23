import { useId, useState } from "react";
import { useI18n } from "../components/use-i18n";
import { PageFormField } from "../components/product/page";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";

export function validGatewayModelID(value: string) {
  return /^[A-Za-z0-9][A-Za-z0-9._:/-]{0,255}$/.test(value);
}

// 手动输入只加入本页草稿，模型能力继续由已选模型编辑区配置。
export function ManualGatewayModelInput({ selectedIDs, disabled, autoFocus, onAdd }: {
  selectedIDs: string[];
  disabled: boolean;
  autoFocus: boolean;
  onAdd: (modelId: string) => void;
}) {
  const { t } = useI18n();
  const id = useId();
  const [value, setValue] = useState("");
  const modelId = value.trim();
  const duplicate = selectedIDs.includes(modelId);
  const invalid = modelId !== "" && !validGatewayModelID(modelId);
  const error = duplicate ? t("settings.modelSettings.modelAlreadySelected") : invalid ? t("settings.modelSettings.invalidModelId") : null;
  const canAdd = modelId !== "" && error === null && !disabled;
  return <form className="mt-3 max-w-5xl border-t border-border pt-4" data-slot="manual-model-input" onSubmit={(event) => {
    event.preventDefault();
    if (canAdd) onAdd(modelId);
  }}>
    <PageFormField label={t("settings.modelSettings.manualModelId")} htmlFor={id} hint={<span id={`${id}-help`}>{t("settings.modelSettings.manualModelHelp")}</span>}>
      <div className="flex items-center gap-3">
        <Input className="min-w-0 flex-1" id={id} value={value} disabled={disabled} autoFocus={autoFocus} aria-invalid={error !== null} aria-describedby={`${id}-help${error ? ` ${id}-error` : ""}`} placeholder="provider/model-name" onChange={(event) => setValue(event.target.value)} />
        <Button type="submit" variant="outline" disabled={!canAdd}>{t("settings.modelSettings.addManualModel")}</Button>
      </div>
      {error && <p id={`${id}-error`} role="alert" className="text-xs text-destructive">{error}</p>}
    </PageFormField>
  </form>;
}
