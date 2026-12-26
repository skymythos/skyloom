import { useRef, useState } from "react";
import { copyTextOrThrow } from "../lib/clipboard";
import { useSettingsMutation } from "../lib/settings-mutation";
import { Ban, Check, CheckCircle2, Copy, Eye, Pencil, Plus, Trash2 } from "lucide-react";
import { PageCount, PageSearch, PageState, PageToolbar } from "../components/product/page";
import { useSettingsDraftNavigation } from "../components/settings-draft-navigation";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { SelectControl } from "../components/ui/select";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableMoreButton, TableRow } from "../components/ui/table";
import { useI18n } from "../components/use-i18n";
import { formatTranslatedError } from "../lib/i18n-errors";
import type { SandboxRuntimeCatalog } from "../lib/types";
import { RuntimeImageDialog, type ImageModal } from "./runtime-image-dialogs";
import { runtimeImages, type RuntimeImage } from "./runtime-settings-model";
import { useRuntimeImageFilters } from "./use-runtime-image-filters";

export type RuntimeImageCatalogProps = { value: SandboxRuntimeCatalog; onSave: (images: RuntimeImage[], expectedRevision: number) => Promise<void> };

export function RuntimeImageCatalog({ value, onSave }: RuntimeImageCatalogProps) {
  const { t } = useI18n();
  const [modal, setModal] = useState<ImageModal | null>(null);
  const { search, appliedSearch, filter, apply, setSearch, setFilter, clear } = useRuntimeImageFilters();
  const [error, setError] = useState("");
  const [feedback, setFeedback] = useState("");
  const addButton = useRef<HTMLButtonElement>(null);
  const fallback = useRef<HTMLElement | null>(null);
  const baseRevision = useRef(value.revision);
  const images = runtimeImages(value);
  const open = (kind: ImageModal["kind"], image?: RuntimeImage) => {
    fallback.current = (image && document.getElementById(`image-actions-${image.id}`)) || addButton.current;
    baseRevision.current = value.revision;
    setError(""); setFeedback(""); setModal({ kind, image });
  };
  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: (next: RuntimeImage[]) => onSave(next, baseRevision.current),
    onMutate: () => { setError(""); },
    onSuccess: (_data, next) => {
      if (!next.some(item => item.id === modal?.image?.id)) fallback.current = addButton.current;
      setModal(null);
    },
    onError: cause => setError(`${formatTranslatedError(t, cause, "runtime.runtimeProviderCatalog.tryAgain")} ${t("runtime.runtimeSettingsPage.yourCurrentDraftIsPreserved")}`),
  });
  const pending = save.isPending;
  useSettingsDraftNavigation(false, pending);
  const copy = async (reference: string) => {
    try { await copyTextOrThrow(reference); setFeedback(t("settings.runtime.imageCopied")); return true; }
    catch { setFeedback(t("settings.runtime.imageCopyFailed")); return false; }
  };
  const needle = appliedSearch.trim().toLowerCase();
  const visible = images.filter(item => (filter === "all" || item.enabled === (filter === "enabled")) && [item.name, item.image, ...item.uses.map(kind => consumerLabel(kind))].some(text => text.toLowerCase().includes(needle)));
  return <div className="grid min-w-0" data-slot="runtime-image-catalog">
    <p className="text-xs text-muted-foreground">{t("environment.environmentBindingSelect.configurationVValue", { value1: String(value.revision) })}</p>
    <PageToolbar><PageSearch label={t("settings.runtime.searchImages")} placeholder={t("settings.runtime.searchImagesPlaceholder")} value={search} onChange={event => setSearch(event.target.value)} onBlur={() => apply()} onKeyDown={event => { if (event.key === "Enter" && !event.nativeEvent.isComposing) { event.preventDefault(); apply(); } }} /><SelectControl width="auto" ariaLabel={t("settings.runtime.imageStatus")} value={filter} placeholder={t("settings.runtime.allStatuses")} options={[{ value: "all", label: t("settings.runtime.allStatuses") }, { value: "enabled", label: t("settings.runtime.enabled") }, { value: "disabled", label: t("settings.runtime.disabled") }]} onChange={setFilter} /></PageToolbar>
    <PageCount>{t("settings.runtime.imageCount", { total: images.length, visible: visible.length })}</PageCount>
    {visible.length ? <ImageTable images={visible} onOpen={open} onCopy={copy} /> : <PageState kind="empty" title={t(images.length ? "settings.runtime.noMatchingImages" : "settings.runtime.noImages")} action={images.length ? <Button variant="outline" onClick={clear}>{t("settings.runtime.clearFilters")}</Button> : undefined} />}
    <Button ref={addButton} variant="outline" size="sm" className="mt-3 justify-self-start" disabled={pending} onClick={() => open("add")}><Plus size={13} />{t("settings.runtime.addImage")}</Button>
    <p className="mt-4 text-xs leading-5 text-muted-foreground">{t("settings.runtime.imageCatalogHint")}</p>
    {feedback && <p role="status" className="mt-3 text-xs">{feedback}</p>}
    {modal && <RuntimeImageDialog key={`${modal.kind}-${modal.image?.id || "new"}`} modal={modal} images={images} pending={pending} error={error} fallback={fallback} onClose={() => { if (!pending) { setModal(null); setError(""); } }} onSave={next => { if (!pending) save.mutate(next); }} onCopy={copy} />}
  </div>;
}

export function consumerLabel(kind: RuntimeImage["uses"][number]) {
  return kind === "development" ? "SkyBot" : kind === "workflow" ? "Task Flow" : "Automations";
}

type TableProps = { images: RuntimeImage[]; onOpen: (kind: ImageModal["kind"], image: RuntimeImage) => void; onCopy: (reference: string) => Promise<boolean> };
function ImageTable({ images, onOpen, onCopy }: TableProps) {
  const { t } = useI18n();
  return <Table aria-label={t("runtime.images.list")} className="table-fixed text-xs"><TableHeader><TableRow>
    <TableHead className="w-44">{t("runtime.images.name")}</TableHead><TableHead>{t("runtime.images.reference")}</TableHead><TableHead className="w-24">{t("workflow.worknodeInspector.status")}</TableHead><TableHead className="w-36">{t("settings.runtime.allowedUses")}</TableHead><TableHead className="w-32 text-right">{t("runtime.images.actions")}</TableHead>
  </TableRow></TableHeader><TableBody>{images.map(image => {
    const [repository, digest] = image.image.split("@");
    return <TableRow key={image.id}>
      <TableCell className="whitespace-normal"><Button variant="link" className="h-auto max-w-full justify-start whitespace-normal p-0 text-left" aria-label={t("settings.runtime.viewImageFor", { name: image.name })} onClick={() => onOpen("detail", image)}>{image.name}</Button></TableCell>
      <TableCell className="whitespace-normal"><code className="block break-all leading-5">{repository}</code><div className="mt-1 flex items-center gap-2"><code className="min-w-0 truncate text-muted-foreground" title={digest}>{digest ? `${digest.slice(0, 19)}…${digest.slice(-6)}` : t("runtime.images.unpinned")}</code><Button variant="ghost" size="icon" aria-label={t("settings.runtime.copyImageFor", { name: image.name })} onClick={() => void onCopy(image.image)}><Copy size={13} /></Button></div></TableCell>
      <TableCell><Badge tone={image.enabled ? "default" : "muted"}>{image.enabled && <Check size={12} />}{t(image.enabled ? "settings.runtime.enabled" : "settings.runtime.disabled")}</Badge></TableCell>
      <TableCell className="whitespace-normal"><div className="flex flex-wrap gap-1">{image.uses.map(kind => <Badge key={kind} tone="muted">{consumerLabel(kind)}</Badge>)}</div></TableCell>
      <TableCell className="text-right"><TableActions><TableActionButton aria-label={t("settings.runtime.editImageFor", { name: image.name })} onClick={() => onOpen("edit", image)}><Pencil aria-hidden="true" />{t("catalog.marketplaceTemplateCatalog.edit")}</TableActionButton><ImageActions image={image} onOpen={onOpen} /></TableActions></TableCell>
    </TableRow>;
  })}</TableBody></Table>;
}

function ImageActions({ image, onOpen }: { image: RuntimeImage; onOpen: TableProps["onOpen"] }) {
  const { t } = useI18n();
  const selected = useRef(false);
  const action = (kind: ImageModal["kind"]) => { selected.current = true; onOpen(kind, image); };
  return <DropdownMenu><DropdownMenuTrigger asChild><TableMoreButton id={`image-actions-${image.id}`} aria-label={t("settings.runtime.moreImageActions", { name: image.name })} /></DropdownMenuTrigger>
    <DropdownMenuContent align="end" onCloseAutoFocus={event => { if (selected.current) { event.preventDefault(); selected.current = false; } }}>
      <DropdownMenuItem onSelect={() => action("detail")}><Eye className="size-4" aria-hidden="true" />{t("settings.runtime.imageDetails")}</DropdownMenuItem><DropdownMenuSeparator />
      <DropdownMenuItem onSelect={() => action(image.enabled ? "disable" : "enable")}>{image.enabled ? <Ban className="size-4" aria-hidden="true" /> : <CheckCircle2 className="size-4" aria-hidden="true" />}{t(image.enabled ? "settings.runtime.disableImage" : "settings.runtime.enableImage")}</DropdownMenuItem>
      <DropdownMenuItem variant="destructive" onSelect={() => action("delete")}><Trash2 className="size-4" aria-hidden="true" />{t("settings.runtime.deleteImage")}</DropdownMenuItem>
    </DropdownMenuContent>
  </DropdownMenu>;
}
