import { useState, type RefObject } from "react";
import { PageFormField } from "../components/product/page";
import { useSettingsDraftGuard } from "../components/settings-draft-guard";
import { AlertDialog } from "../components/ui/alert-dialog";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { Checkbox } from "../components/ui/checkbox";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { useI18n } from "../components/use-i18n";
import { createRequestId } from "../lib/request-id";
import { runtimeKinds } from "./runtime-environment-model";
import { consumerLabel } from "./runtime-image-catalog";
import { validImageEntry, type RuntimeImage } from "./runtime-settings-model";

export type ImageModal = { kind: "add" | "edit" | "detail" | "disable" | "enable" | "delete"; image?: RuntimeImage };
type Props = { modal: ImageModal; images: RuntimeImage[]; pending: boolean; error: string; fallback: RefObject<HTMLElement | null>; onClose: () => void; onSave: (images: RuntimeImage[]) => void; onCopy: (reference: string) => Promise<boolean> };

export function RuntimeImageDialog(props: Props) {
  if (props.modal.kind === "add" || props.modal.kind === "edit") return <ImageEditor {...props} />;
  if (props.modal.kind === "detail") return <ImageDetail {...props} />;
  return <ImageLifecycle {...props} />;
}

function ImageEditor({ modal, images, pending, error, fallback, onClose, onSave }: Props) {
  const { t } = useI18n();
  const editing = modal.kind === "edit";
  const [initial] = useState<RuntimeImage>(() => modal.image ? structuredClone(modal.image) : { id: `image-${createRequestId()}`, name: "", image: "", uses: [], enabled: true });
  const [draft, setDraft] = useState(initial);
  const [validation, setValidation] = useState(false);
  const guard = useSettingsDraftGuard(JSON.stringify(draft) !== JSON.stringify(initial), pending, onClose);
  const save = () => {
    if (!validImageEntry(draft, images, modal.image)) { setValidation(true); return; }
    const image = { ...draft, name: draft.name.trim(), image: draft.image.trim() };
    onSave(editing ? images.map(item => item.id === image.id ? image : item) : [...images, image]);
  };
  return <><Dialog open title={t(editing ? "settings.runtime.editImage" : "settings.runtime.addImage")} onClose={guard.requestClose} busy={pending} closeDisabled={pending} fallbackFocusRef={fallback} footer={<><Button variant="outline" disabled={pending} onClick={guard.requestClose}>{t("environment.environmentDetail.cancel")}</Button><SaveButton pending={pending} form="runtime-image-form">{t(editing ? "common.save" : "settings.runtime.addImage")}</SaveButton></>}>
    <form id="runtime-image-form" noValidate onSubmit={event => { event.preventDefault(); save(); }} className="grid gap-4">
      <p className="text-xs leading-5 text-muted-foreground">{t("settings.runtime.imageEditorHint")}</p>
      <fieldset disabled={pending} className="grid gap-4">
        <PageFormField label={t("runtime.images.name")} htmlFor="runtime-image-name"><Input id="runtime-image-name" maxLength={80} value={draft.name} onChange={event => { setDraft({ ...draft, name: event.target.value }); setValidation(false); }} /></PageFormField>
        <PageFormField label={t("runtime.images.reference")} htmlFor="runtime-image-reference" hint={t("runtime.images.digestHint")}><Input id="runtime-image-reference" className="font-mono text-xs" readOnly={editing} aria-readonly={editing} value={draft.image} placeholder="registry.example.com/runtime/image@sha256:…" onChange={event => { setDraft({ ...draft, image: event.target.value }); setValidation(false); }} /></PageFormField>
        <fieldset className="grid gap-2"><legend className="mb-2 text-xs font-medium">{t("settings.runtime.allowedUses")}</legend><div className="flex flex-wrap gap-5">{runtimeKinds.map(kind => <label key={kind} className="flex items-center gap-2 text-sm"><Checkbox aria-label={t("settings.runtime.allowedUseFor", { name: consumerLabel(kind) })} checked={draft.uses.includes(kind)} onCheckedChange={checked => { setDraft({ ...draft, uses: checked ? [...draft.uses, kind] : draft.uses.filter(item => item !== kind) }); setValidation(false); }} />{consumerLabel(kind)}</label>)}</div><p className="text-xs leading-5 text-muted-foreground">{t("settings.runtime.imageUseHint")}</p></fieldset>
        {!draft.enabled && <p className="text-xs leading-5 text-muted-foreground">{t("settings.runtime.imageDisabledHint")}</p>}
      </fieldset>
      {(validation || error) && <p role="alert" className="text-xs leading-5 text-destructive">{validation ? t("settings.runtime.imageValidation") : error}</p>}
    </form>
  </Dialog>{guard.confirmation}</>;
}

function ImageDetail({ modal, fallback, onClose, onCopy }: Props) {
  const { t } = useI18n();
  const image = modal.image!;
  const [copied, setCopied] = useState("");
  return <Dialog open title={t("settings.runtime.imageDetails")} onClose={onClose} fallbackFocusRef={fallback} initialFocusSelector="[data-copy]" footer={<Button variant="outline" onClick={onClose}>{t("common.close")}</Button>}>
    <div className="grid gap-5 text-sm"><div><p className="font-medium">{image.name}</p><p className="mt-1 text-xs text-muted-foreground">{t(image.enabled ? "settings.runtime.enabled" : "settings.runtime.disabled")}</p></div>
      <dl className="grid gap-4"><div><dt className="mb-1 text-xs text-muted-foreground">{t("runtime.images.reference")}</dt><dd className="break-all font-mono text-xs leading-5">{image.image}</dd></div><div><dt className="mb-1 text-xs text-muted-foreground">{t("settings.runtime.allowedUses")}</dt><dd>{image.uses.map(consumerLabel).join(" / ")}</dd></div></dl>
      <Button data-copy variant="outline" className="justify-self-start" onClick={async () => setCopied(t(await onCopy(image.image) ? "settings.runtime.imageCopied" : "settings.runtime.imageCopyFailed"))}>{t("settings.runtime.copyImage")}</Button><p role="status" className="text-xs">{copied}</p>
    </div>
  </Dialog>;
}

function ImageLifecycle({ modal, images, pending, error, fallback, onClose, onSave }: Props) {
  const { t } = useI18n();
  const image = modal.image!;
  const action = t(modal.kind === "delete" ? "settings.runtime.deleteImage" : modal.kind === "disable" ? "settings.runtime.disableImage" : "settings.runtime.enableImage");
  const save = () => onSave(modal.kind === "delete" ? images.filter(item => item.id !== image.id) : images.map(item => item.id === image.id ? { ...item, enabled: modal.kind === "enable" } : item));
  return <AlertDialog open title={t("settings.runtime.imageLifecycleTitle", { action, name: image.name })} description={t("settings.runtime.imageLifecycleHint")} cancelLabel={t("environment.environmentDetail.cancel")} actionLabel={pending ? t("workflow.flowsPage.saving") : action} busy={pending} actionVariant={modal.kind === "enable" ? "default" : "destructive"} fallbackFocusRef={fallback} onCancel={onClose} onAction={save}>
    {error && <p role="alert" className="text-xs leading-5 text-destructive">{error}</p>}
  </AlertDialog>;
}
