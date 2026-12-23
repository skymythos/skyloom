import { PageFormField, PageFormGrid, PageSection } from "../components/product/page";
import { Button } from "../components/ui/button";
import { SelectControl } from "../components/ui/select";
import { useI18n } from "../components/use-i18n";
import type { SandboxRuntimeCatalog } from "../lib/types";
import { runtimeKindLabel, type RuntimeKind } from "./runtime-environment-model";
import { availableRuntimeImage, runtimeImages, selectedRuntimeImage } from "./runtime-settings-model";

/** 各场景独立引用；失效选项保留原值，管理员明确选择后才更换。 */
export function RuntimeImageDefaults({ kind, value, editing, pending, onChange, onImages }: {
  kind: RuntimeKind; value: SandboxRuntimeCatalog; editing: boolean; pending: boolean;
  onChange: (catalog: SandboxRuntimeCatalog) => void; onImages?: () => void;
}) {
  const { t } = useI18n();
  const selected = selectedRuntimeImage(value, kind);
  const available = availableRuntimeImage(value, kind);
  const reference = kind === "development" ? selected?.image ?? value.development.images.find(item => item.id === value.development.defaultImageId)?.image : value[kind]?.image;
  const current = kind === "development" ? value.development.defaultImageId : value[kind]?.imageId || selected?.id || value[kind]?.image || "";
  const options: { value: string; label: string; disabled?: boolean }[] = runtimeImages(value).filter(item => item.enabled && item.uses.includes(kind)).map(item => ({ value: item.id, label: item.name }));
  if (!available) options.unshift({ value: current || "unavailable", label: t("settings.runtime.imageUnavailableOption", { name: selected?.name || reference || t("settings.runtime.imageOriginal") }), disabled: true });
  const update = (next: string) => {
    if (kind === "development") onChange({ ...value, development: { ...value.development, defaultImageId: next } });
    else if (value[kind]) {
      const image = runtimeImages(value).find(item => item.id === next);
      if (image) onChange({ ...value, [kind]: { ...value[kind], imageId: image.id, image: image.image } });
    }
  };
  return <PageSection variant="plain">
    <PageFormGrid columns={2} className="max-w-3xl">
      <PageFormField label={t("runtime.images.defaultImage")} hint={t("settings.runtime.imageOptionsHint", { name: runtimeKindLabel(kind, t) })}>
        {editing ? <SelectControl ariaLabel={t("runtime.images.defaultFor", { name: runtimeKindLabel(kind, t) })} value={current || "unavailable"} options={options} disabled={pending} placeholder={t("runtime.runtimeConfiguration.selectImage")} onChange={update} />
          : <div className="grid min-w-0 gap-1"><span className="text-sm font-medium">{selected?.name || t("settings.runtime.imageOriginal")}</span><code className="break-all text-xs leading-5 text-muted-foreground">{reference || current}</code></div>}
      </PageFormField>
      {onImages && <div className="flex items-center"><Button variant="link" disabled={pending} onClick={onImages}>{t("settings.runtime.manageImages")}</Button></div>}
    </PageFormGrid>
    {!available && <p role="alert" className="mt-3 text-xs leading-5 text-destructive">{t("settings.runtime.imageUnavailable")}</p>}
  </PageSection>;
}
