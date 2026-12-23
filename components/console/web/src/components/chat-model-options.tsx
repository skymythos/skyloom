import { useState } from "react";
import type { ChatAvailableModels, ModelRef } from "../lib/types";
import { modelIconBrandOptions, resolveModelIconBrand } from "../lib/model-brand";
import { useI18n } from "./use-i18n";
import { ModelIcon } from "./model-icon";
import { Input } from "./ui/input";
import { RadioGroup, RadioGroupChoice } from "./ui/radio-group";

const key = (model?: ModelRef) => model ? JSON.stringify([model.gatewayId, model.model]) : "";

export function ChatModelOptions({ models, model, defaultModelRef, disabled, onChange }: { models: ChatAvailableModels["models"]; model?: ModelRef; defaultModelRef?: ModelRef; disabled?: boolean; onChange: (model: ModelRef) => void }) {
  const { t } = useI18n();
  const [search, setSearch] = useState("");
  const nameCounts = new Map<string, number>();
  for (const item of models) nameCounts.set(item.displayName, (nameCounts.get(item.displayName) ?? 0) + 1);
  const query = search.trim().toLocaleLowerCase();
  const filtered = models.filter(item => {
    const brand = resolveModelIconBrand(item.modelId, item.iconBrand);
    const brandLabel = modelIconBrandOptions.find(option => option.value === brand)?.label;
    return [item.displayName, item.modelId, item.modelRef.gatewayId, item.modelRef.model, brand, brandLabel].some(value => value?.toLocaleLowerCase().includes(query));
  });
  const defaultKey = key(defaultModelRef);
  return <div className="flex min-h-0 flex-1 flex-col gap-1" data-slot="chat-model-options">
    <div className="shrink-0 p-1">
      <Input disabled={disabled} aria-label={t("chat.chatModelPicker.searchModel")} placeholder={t("chat.chatModelPicker.searchModel")} value={search} onChange={event => setSearch(event.target.value)} />
    </div>
    {filtered.length === 0 ? <p role="status" className="px-3 py-4 text-center text-xs text-muted-foreground">{t("chat.chatModelPicker.noMatchingModelAvailable")}</p> : <RadioGroup disabled={disabled} aria-label={t("chat.chatModelPicker.selectSessionModel")} value={key(model)} className="shell-slim-scroll min-h-0 max-h-56 shrink gap-0.5 overflow-y-auto overscroll-contain" onValueChange={value => { const match = filtered.find(item => key(item.modelRef) === value); if (match) onChange(match.modelRef); }}>
      {filtered.map(item => {
        const itemKey = key(item.modelRef);
        const isDefault = Boolean(defaultKey && itemKey === defaultKey);
        return <RadioGroupChoice key={itemKey} value={itemKey} aria-label={(nameCounts.get(item.displayName) ?? 0) > 1 ? `${item.displayName} · ${item.modelRef.gatewayId} · ${item.modelRef.model}` : item.displayName} title={`${item.displayName} · ${item.modelRef.gatewayId} · ${item.modelRef.model}`}>
          <span className="flex min-w-0 items-center gap-2"><ModelIcon modelId={item.modelId} iconBrand={item.iconBrand} /><span className="min-w-0 flex-1"><span className="flex min-w-0 items-center gap-1.5"><span className="truncate">{item.displayName}</span>{isDefault && <span aria-hidden="true" className="shrink-0 rounded-sm bg-muted px-1 py-0.5 text-3xs font-normal text-muted-foreground">{t("chat.composer.defaultTag")}</span>}</span>{(nameCounts.get(item.displayName) ?? 0) > 1 && <span className="block truncate text-2xs text-muted-foreground">{item.modelRef.gatewayId} · {item.modelRef.model}</span>}</span></span>
        </RadioGroupChoice>;
      })}
    </RadioGroup>}
  </div>;
}
