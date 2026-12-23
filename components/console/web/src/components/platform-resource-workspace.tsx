import { lazy, Suspense } from "react";
import { FilePenLine, LoaderCircle, X } from "lucide-react";
import { Link } from "react-router-dom";
import type { PlatformResourceDraft, PlatformResourceKind } from "../lib/platform-resource-draft";
import type { PlatformResourceController } from "./use-platform-resource-drafts";
import { Button } from "./ui/button";
import { Badge } from "./ui/badge";
import { Textarea } from "./ui/textarea";
import { useI18n } from "./use-i18n";

const ResourceForm = lazy(() => import("./platform-resource-form").then(module => ({ default: module.PlatformResourceForm })));
export const resourceKindNames: Record<PlatformResourceKind, string> = { employee: "Employee", managed_agent: "Managed Agent", skill: "Skill", flow: "Task Flow", worknode: "Task Node" };
const safeLink = (link: string | undefined, workspaceId: string) => link?.startsWith(`/w/${encodeURIComponent(workspaceId)}/`) && !/[\\\r\n]/.test(link) ? link : undefined;

type ResourceProps = { controller: PlatformResourceController; workspaceId: string; onDependency: (draft: PlatformResourceDraft, kind: PlatformResourceKind) => void };

export function PlatformResourceCards({ controller, workspaceId, onDependency }: ResourceProps) {
  const { t } = useI18n();
  if (!controller.drafts.length) return null;
  return <section aria-label={t("chat.resource.drafts")} className="mx-auto flex w-full max-w-192 flex-col gap-3 px-4 py-3">
    {controller.storageFailed && <p role="alert" className="text-xs text-destructive">{t("chat.resource.storageFailed")}</p>}
    {controller.drafts.map(draft => <article key={draft.draftId} className="rounded-xl border border-border bg-surface-raised p-4" data-resource-draft={draft.draftId}>
      <div className="flex flex-wrap items-center gap-2"><FilePenLine aria-hidden="true" className="size-4" /><strong className="min-w-0 break-words text-sm">{draft.summary || resourceKindNames[draft.resourceKind]}</strong>{draft.summary && <span className="text-xs text-muted-foreground">{resourceKindNames[draft.resourceKind]}</span>}<Badge tone="muted">{t(draft.status === "complete" ? "chat.resource.saved" : draft.status === "receipt_pending" ? "chat.resource.receiptPending" : "chat.resource.draft")}</Badge><span className="ml-auto text-xs text-muted-foreground">{t("chat.composer.releaseVersion", {version: draft.revision})}</span></div>
      <p className="mt-2 text-xs text-muted-foreground">{t(draft.status === "complete" ? "chat.resource.savedDescription" : draft.status === "receipt_pending" ? "chat.resource.receiptDescription" : draft.pending ? "chat.resource.reviewDescription" : "chat.resource.draftDescription")}</p>
      {draft.parentDraftId && <p className="mt-2 text-xs text-muted-foreground">{t("chat.resource.childDescription")}</p>}
      <div className="mt-3 flex flex-wrap gap-2">
        <Button type="button" size="sm" variant="outline" disabled={controller.busy.includes(controller.activeId ?? "")} onClick={() => controller.store.open(draft.draftId)}>{t(draft.pending ? "chat.resource.review" : draft.status === "editing" ? "chat.resource.open" : "chat.resource.details")}</Button>
        {draft.status === "receipt_pending" && controller.activeId !== draft.draftId && <Button type="button" size="sm" disabled={controller.busy.includes(draft.draftId)} onClick={() => controller.retryReceipt(draft)}>{t("chat.resource.retryReceipt")}</Button>}
        {draft.status === "complete" && controller.activeId !== draft.draftId && safeLink(draft.result?.link, workspaceId) && <Button type="button" size="sm" variant="ghost" asChild><Link to={safeLink(draft.result?.link, workspaceId)!}>{t("chat.resource.openResource")}</Link></Button>}
        {draft.parentDraftId && controller.drafts.some(item => item.draftId === draft.parentDraftId && item.status === "editing") && <Button type="button" size="sm" variant="ghost" disabled={controller.busy.includes(controller.activeId ?? "")} onClick={() => controller.store.open(draft.parentDraftId!)}>{t("chat.resource.returnParent")}</Button>}
        {draft.status === "editing" && <DependencyButtons draft={draft} disabled={controller.busy.includes(draft.draftId) || controller.busy.includes(controller.activeId ?? "")} onDependency={onDependency} />}
      </div>
      {controller.receiptErrorId === draft.draftId && draft.status !== "complete" && <p role="alert" className="mt-2 text-xs text-destructive">{t("chat.resource.receiptFailed")}</p>}
    </article>)}
  </section>;
}

function DependencyButtons({ draft, disabled, onDependency }: { draft: PlatformResourceDraft; disabled: boolean; onDependency: ResourceProps["onDependency"] }) {
  const { t } = useI18n();
  const kinds: PlatformResourceKind[] = draft.resourceKind === "employee" || draft.resourceKind === "managed_agent" ? ["skill"] : draft.resourceKind === "flow" ? ["worknode"] : [];
  return <>{kinds.map(kind => <Button key={kind} type="button" size="sm" variant="ghost" disabled={disabled} onClick={() => onDependency(draft, kind)}>{t("chat.resource.addDependency", { kind: resourceKindNames[kind] })}</Button>)}</>;
}

export function PlatformResourceContextChip({ controller }: { controller: PlatformResourceController }) {
  const { t } = useI18n();
  const draft = controller.contextDraft;
  if (!draft) return null;
  return <div className="mb-2 flex min-w-0 items-center gap-2 text-xs text-muted-foreground" data-slot="resource-context">
    <Button type="button" size="xs" variant="ghost" className="min-w-0 truncate" onClick={() => controller.store.open(draft.draftId)}>{t("chat.resource.context", { kind: resourceKindNames[draft.resourceKind], revision: draft.revision })}</Button>
    <Button type="button" size="xs" variant="ghost" aria-label={t("chat.resource.detach")} onClick={() => controller.store.detach()}><X aria-hidden="true" className="size-3" /></Button>
  </div>;
}

function CandidateReview({ controller, draft, onRegenerate }: { controller: PlatformResourceController; draft: PlatformResourceDraft; onRegenerate: () => void }) {
  const { t } = useI18n();
  if (!draft.pending) return null;
  const stale = draft.pending.reviewRevision !== draft.revision;
  const disabled = controller.busy.includes(draft.draftId);
  return <section aria-label={t("chat.resource.review")} className="grid gap-3 rounded-lg border border-border bg-muted/30 p-3">
    <p className="text-xs">{t(stale ? "chat.resource.staleReview" : "chat.resource.reviewDescription")}</p>
    <details><summary className="cursor-pointer text-xs">{t("chat.resource.compare")}</summary><div className="mt-3 grid gap-3">
      <label className="grid gap-1 text-xs">{t("chat.resource.currentSource")}<Textarea readOnly value={draft.source} className="max-h-64 min-h-32 font-mono text-xs" /></label>
      <label className="grid gap-1 text-xs">{t("chat.resource.suggestedSource")}<Textarea readOnly value={draft.pending.candidate.source} className="max-h-64 min-h-32 font-mono text-xs" /></label>
      <p className="text-xs">{t("chat.resource.scopeChange", { current: draft.scope, suggested: draft.pending.candidate.scope })}</p>
    </div></details>
    <div className="flex flex-wrap gap-2"><Button type="button" size="sm" disabled={disabled || stale} onClick={() => controller.store.review(draft.draftId, true)}>{t("chat.resource.accept")}</Button><Button type="button" size="sm" variant="outline" disabled={disabled} onClick={() => controller.store.review(draft.draftId, false)}>{t("chat.resource.keep")}</Button>{stale && <Button type="button" size="sm" variant="ghost" disabled={disabled} onClick={onRegenerate}>{t("chat.resource.regenerate")}</Button>}</div>
  </section>;
}

export function PlatformResourcePanel({ controller, workspaceId, onRegenerate }: { controller: PlatformResourceController; workspaceId: string; onRegenerate: () => void }) {
  const { t } = useI18n();
  const draft = controller.active;
  if (!draft) return null;
  const busy = controller.busy.includes(draft.draftId);
  return <aside className="flex h-full w-full min-h-0 min-w-0 flex-1 flex-col border-l border-border bg-surface-raised" aria-label={t("chat.resource.panel")}>
    <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border px-4 py-3"><div className="min-w-0"><h2 className="text-sm font-semibold">{resourceKindNames[draft.resourceKind]}</h2><p className="mt-1 text-xs text-muted-foreground">{t("chat.resource.panelDescription", { revision: draft.revision })}</p></div><Button type="button" variant="ghost" size="icon" disabled={busy} aria-label={t("chat.resource.close")} onClick={() => controller.store.close()}><X aria-hidden="true" className="size-4" /></Button></header>
    <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-4 overflow-y-auto p-4" key={draft.draftId}>
      <CandidateReview controller={controller} draft={draft} onRegenerate={onRegenerate} />
      {draft.status === "editing" ? <Suspense fallback={<p role="status" className="flex items-center gap-2 text-xs"><LoaderCircle aria-hidden="true" className="size-4 animate-spin" />{t("common.loading")}</p>}><ResourceForm workspaceId={workspaceId} draftId={draft.draftId} kind={draft.resourceKind} source={draft.source} scope={draft.scope} revision={draft.revision} disabled={busy} onChange={(source, scope) => controller.store.edit(draft.draftId, source, scope)} onCreated={result => controller.created(draft.draftId, result)} onBusyChange={value => controller.store.busy(draft.draftId, value)} onCancel={() => controller.store.close()} /></Suspense> : <div className="grid gap-3 text-sm"><p>{t(draft.status === "complete" ? "chat.resource.savedDescription" : "chat.resource.receiptDescription")}</p><code className="break-all text-xs">{draft.result?.resourceId}</code>{draft.status === "receipt_pending" && <Button type="button" disabled={busy} onClick={() => controller.retryReceipt(draft)}>{t("chat.resource.retryReceipt")}</Button>}{draft.status === "complete" && safeLink(draft.result?.link, workspaceId) && <Button type="button" variant="outline" asChild><Link to={safeLink(draft.result?.link, workspaceId)!}>{t("chat.resource.openResource")}</Link></Button>}
      {draft.result?.receipt?.authorizationRequired === true && <p className="text-xs text-muted-foreground">{t("chat.resource.authorizationRequired")}</p>}
      </div>}
    </div>
  </aside>;
}
