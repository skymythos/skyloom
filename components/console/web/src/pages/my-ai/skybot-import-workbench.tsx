import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { Check, X } from "lucide-react";
import { Alert, AlertAction, AlertDescription } from "../../components/ui/alert";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import { Drawer, DrawerClose, DrawerContent, DrawerDescription, DrawerTitle } from "../../components/ui/drawer";
import { SelectControl } from "../../components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { useI18n } from "../../components/use-i18n";
import type { MessageKey } from "../../lib/i18n";
import { importCategories, itemImportCategory, type ImportCategory, type ImportSyncStatus } from "../../lib/skybot-import-diff";
import type { LocalImportItem } from "../../lib/skybot-import-package";
import { cn } from "../../lib/utils";
import { importFailureKey, importItemSaved, isUnsupportedStdioMcp, mcpImportError, type ItemDiffInfo, type SkyBotImportController } from "./skybot-import-controller";
import { MCPCredentialStatus, MCPImportReview } from "./skybot-import-mcp";
import { ImportInstructionsPreview, ImportProjectInstructionsPreview, ImportSessionPreview, ImportSkillPreview } from "./skybot-import-preview";

export const importCategoryLabels = {
  instructions: "skybot.import.agentsFile",
  "project-instructions": "skybot.import.projectInstructions",
  skill: "skybot.import.skills",
  mcp: "skybot.import.mcp",
  session: "skybot.import.sessions",
} satisfies Record<ImportCategory, MessageKey>;

type Filter = "pending" | "imported" | "all";
const filterLabels = { pending: "skybot.import.pending", imported: "skybot.import.imported", all: "skybot.import.allItems" } satisfies Record<Filter, MessageKey>;

export const statusBadgeConfig: Record<Exclude<ImportSyncStatus, "error">, { label: MessageKey; tone: "info" | "warning" | "muted" | "destructive" }> = {
  loading: { label: "skybot.import.statusChecking", tone: "muted" },
  new: { label: "skybot.import.statusNew", tone: "info" },
  updatable: { label: "skybot.import.statusUpdatable", tone: "warning" },
  unchanged: { label: "skybot.import.statusUnchanged", tone: "muted" },
  conflict: { label: "skybot.import.statusConflict", tone: "destructive" },
};

function itemMatches(item: LocalImportItem, filter: Filter, controller: SkyBotImportController) {
  const saved = importItemSaved(controller.results[item.id]);
  return filter === "all" || (filter === "imported" ? saved : !saved);
}

function conflictAssetHref(workspaceId: string, item: LocalImportItem, diff?: ItemDiffInfo): string | undefined {
  if (item.kind === "skill" && diff?.existingSkillDraft?.capabilityId) {
    return `/w/${encodeURIComponent(workspaceId)}/marketplace/skills/${encodeURIComponent(diff.existingSkillDraft.capabilityId)}`;
  }
  if (item.kind === "mcp" && diff?.existingMCP?.id) {
    return `/w/${encodeURIComponent(workspaceId)}/marketplace/mcps/${encodeURIComponent(diff.existingMCP.id)}`;
  }
  return undefined;
}

function useWorkbenchLayout(ref: RefObject<HTMLDivElement | null>) {
  const [compact, setCompact] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);
  useEffect(() => {
    const element = ref.current;
    if (!element) return;
    const update = () => {
      const width = element.getBoundingClientRect().width;
      if (width <= 0) return;
      const next = width < 760;
      if (!next) setDrawerOpen(false);
      else if (element.querySelector('[data-slot="import-inspector"]')?.contains(document.activeElement)) setDrawerOpen(true);
      setCompact(next);
    };
    update();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(update);
    observer.observe(element);
    return () => observer.disconnect();
  }, [ref]);
  return { compact, drawerOpen, setDrawerOpen };
}

function useWorkbenchView(controller: SkyBotImportController) {
  const [params, setParams] = useSearchParams();
  const items = controller.source?.items ?? [];
  const kinds = importCategories.filter(cat => items.some(item => itemImportCategory(item) === cat));
  const kind = kinds.find(value => value === params.get("importKind")) ?? kinds[0];
  const status = params.get("importStatus");
  const filter: Filter = status === "all" || status === "imported" ? status : "pending";
  const category = items.filter(item => itemImportCategory(item) === kind);
  const visible = category.filter(item => itemMatches(item, filter, controller));
  const inspected = category.find(item => item.id === controller.inspectedId) ?? visible[0];
  function navigate(nextKind: ImportCategory, nextFilter: Filter = filter, inspectedId?: string) {
    const next = new URLSearchParams(params);
    next.set("importKind", nextKind); next.set("importStatus", nextFilter);
    setParams(next);
    controller.store.update({ inspectedId: inspectedId ?? items.find(item => itemImportCategory(item) === nextKind && itemMatches(item, nextFilter, controller))?.id });
  }
  return { kinds, kind, filter, category, visible, inspected, navigate };
}

export function SkyBotImportWorkbench({ controller, onConfirm }: { controller: SkyBotImportController; onConfirm: () => void }) {
  const { t } = useI18n();
  const view = useWorkbenchView(controller);
  const ref = useRef<HTMLDivElement>(null);
  const activeTab = useRef<HTMLButtonElement>(null);
  const { compact, drawerOpen, setDrawerOpen } = useWorkbenchLayout(ref);
  const inspectorRef = useRef<HTMLElement>(null);
  const [reviewAttempt, setReviewAttempt] = useState(0);
  useEffect(() => {
    if (!reviewAttempt || !inspectorRef.current) return;
    inspectorRef.current.scrollTop = 0;
    inspectorRef.current.querySelector<HTMLElement>('[aria-invalid="true"], input, [data-slot="select-trigger"]')?.focus();
  }, [reviewAttempt]);
  function inspect(item: LocalImportItem) {
    const cat = itemImportCategory(item);
    const status = importItemSaved(controller.results[item.id]) && view.filter === "pending" ? "imported" : view.filter;
    if (cat !== view.kind || status !== view.filter) view.navigate(cat, status, item.id);
    else controller.store.update({ inspectedId: item.id });
    if (compact) setDrawerOpen(true);
  }
  function confirm() {
    const invalid = controller.pending.find(item => mcpImportError(item, controller.options[item.id]) !== undefined);
    if (invalid) { inspect(invalid); setReviewAttempt(attempt => attempt + 1); return; }
    onConfirm();
  }
  const pendingInstructions = controller.pending.find(item => itemImportCategory(item) === "instructions");
  const reviewingInstructions = Boolean(
    pendingInstructions &&
    view.kind === "instructions" &&
    view.inspected?.id === pendingInstructions.id &&
    (controller.previewModes?.[`${pendingInstructions.id}:instructions`] ?? "incoming") === "merged" &&
    (!compact || drawerOpen),
  );
  const inspector = view.inspected && <ImportInspector key={view.inspected.id} item={view.inspected} controller={controller} />;
  return <div ref={ref} data-slot="import-workbench" className="flex min-h-0 min-w-0 flex-1 flex-col">
    <Tabs value={view.kind} onValueChange={value => { view.navigate(value as ImportCategory); setDrawerOpen(false); }} className="flex min-h-0 min-w-0 flex-1 flex-col">
      <TabsList variant="underline" aria-label={t("skybot.import.categories")} className="w-full shrink-0 justify-start">
        {view.kinds.map(kind => <TabsTrigger key={kind} value={kind} variant="underline" aria-label={t(importCategoryLabels[kind])} ref={kind === view.kind ? activeTab : undefined}>
          {t(importCategoryLabels[kind])}<span aria-hidden="true" className="font-normal text-muted-foreground">{controller.source?.items.filter(item => itemImportCategory(item) === kind).length}</span>
        </TabsTrigger>)}
      </TabsList>
      {view.kinds.map(kind => <ImportCategoryPanel key={kind} kind={kind} controller={controller} view={view} compact={compact} inspectorRef={inspectorRef} inspector={inspector} onInspect={inspect} />)}
    </Tabs>
    <ImportActionBar controller={controller} reviewingInstructions={reviewingInstructions} onConfirm={confirm} onInspect={inspect} />
    <Drawer open={compact && drawerOpen} onOpenChange={setDrawerOpen}><DrawerContent fallbackFocusRef={activeTab} className="flex flex-col">
      <header className="flex shrink-0 items-center justify-between gap-3 border-b border-border px-5 py-4"><div><DrawerTitle className="text-base font-semibold">{t("skybot.import.contentPreview")}</DrawerTitle><DrawerDescription className="text-xs text-muted-foreground">{t("skybot.import.previewDescription")}</DrawerDescription></div><DrawerClose asChild><Button variant="ghost" size="icon" aria-label={t("common.close")}><X className="size-4" /></Button></DrawerClose></header>
      <section ref={inspectorRef} aria-label={t("skybot.import.contentPreview")} data-slot="import-inspector" className="flex min-h-0 min-w-0 flex-1 flex-col overflow-auto p-5">{inspector}</section>
    </DrawerContent></Drawer>
  </div>;
}

function ImportCategoryPanel({ kind, controller, view, compact, inspectorRef, inspector, onInspect }: {
  kind: ImportCategory; controller: SkyBotImportController; view: ReturnType<typeof useWorkbenchView>; compact: boolean;
  inspectorRef: RefObject<HTMLElement | null>; inspector: ReactNode; onInspect: (item: LocalImportItem) => void;
}) {
  const { t } = useI18n();
  return <TabsContent value={kind} className="min-h-0 min-w-0 flex-1 data-[state=active]:flex data-[state=active]:flex-col">
    <div className="flex shrink-0 flex-wrap items-center justify-between gap-3 py-2"><CategorySelection controller={controller} items={view.visible} kind={kind} />
      <SelectControl width="auto" ariaLabel={t("skybot.import.showItems")} placeholder={t("skybot.import.showItems")} value={view.filter} options={(Object.keys(filterLabels) as Filter[]).map(value => ({ value, label: t(filterLabels[value]) }))} onChange={value => view.navigate(kind, value as Filter)} />
    </div>
    <div className={cn("grid min-h-0 min-w-0 flex-1 border-y border-border", compact ? "grid-cols-1" : "grid-cols-[minmax(0,0.9fr)_minmax(0,1.1fr)]")}>
      <ul aria-label={t(importCategoryLabels[kind])} data-slot="import-item-list" className="min-h-0 min-w-0 overflow-auto divide-y divide-border-soft">
        {view.visible.map(item => <ImportItemRow key={item.id} item={item} controller={controller} inspected={view.inspected?.id === item.id} onInspect={() => onInspect(item)} />)}
        {!view.visible.length && <li className="p-4 text-xs text-muted-foreground">{t(view.filter === "imported" ? "skybot.import.noImportedItems" : "skybot.import.noPendingItems")}</li>}
      </ul>
      {!compact && <section ref={inspectorRef} aria-label={t("skybot.import.contentPreview")} data-slot="import-inspector" className="flex min-h-0 min-w-0 flex-col overflow-auto border-l border-border p-5">{inspector ?? <p className="text-xs text-muted-foreground">{t("skybot.import.choosePreview")}</p>}</section>}
    </div>
  </TabsContent>;
}

function CategorySelection({ controller, items, kind }: { controller: SkyBotImportController; items: LocalImportItem[]; kind: ImportCategory }) {
  const { t } = useI18n();
  const eligible = items.filter(item => !importItemSaved(controller.results[item.id]) && controller.diffs.get(item.id)?.status !== "conflict" && !isUnsupportedStdioMcp(item));
  const count = eligible.filter(item => controller.selected.has(item.id)).length;
  const checked = count === 0 ? false : count === eligible.length ? true : "indeterminate";
  const name = t("skybot.import.selectGroup", { name: t(importCategoryLabels[kind]) });
  return <label className="flex items-center gap-2 text-xs"><Checkbox aria-label={name} checked={checked} disabled={controller.blocked || !eligible.length} onCheckedChange={value => controller.toggleItems(items, value === true)} />{t("skybot.import.selectCategory")}</label>;
}

function ImportItemRow({ item, controller, inspected, onInspect }: { item: LocalImportItem; controller: SkyBotImportController; inspected: boolean; onInspect: () => void }) {
  const { t } = useI18n();
  const result = controller.results[item.id];
  const saved = importItemSaved(result);
  const diff = controller.diffs.get(item.id);
  const isConflict = diff?.status === "conflict";
  const unsupported = isUnsupportedStdioMcp(item);
  const conflictHref = isConflict ? conflictAssetHref(controller.workspaceId, item, diff) : undefined;
  const sourceId = `import-source-${item.id}`;
  const needsReview = !unsupported && mcpImportError(item, controller.options[item.id]) !== undefined;
  const status = saved ? "skybot.import.imported" : result?.error !== undefined ? "skybot.import.failedShort" : needsReview && !isConflict ? "skybot.import.needsReview" : undefined;
  const badge = !saved && unsupported && !isConflict
    ? { label: "skybot.import.manualConfigRequired" as const, tone: "muted" as const }
    : !saved && diff && diff.status !== "error"
      ? statusBadgeConfig[diff.status]
      : undefined;
  const sourceLabels = (item.sources ?? [item.source]).map(source => t(source === "codex" ? "skybot.import.codex" : "skybot.import.claude")).join(" · ");
  const subtitle = item.scope === "project" && item.projectName ? `${item.projectName} · ${sourceLabels}` : sourceLabels;

  return <li data-slot="import-row" className={cn("flex min-h-12 min-w-0 items-center gap-3 px-3 py-2 hover:bg-muted/20", inspected && "bg-surface-selected")}>
    {saved ? <Check className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" /> : <Checkbox aria-label={item.name} aria-describedby={sourceId} checked={isConflict || unsupported ? false : controller.selected.has(item.id)} disabled={controller.blocked || isConflict || unsupported} onCheckedChange={value => controller.toggleItems([item], value === true)} />}
    <Button variant="ghost" aria-label={t("skybot.import.previewItem", { name: item.name })} aria-describedby={sourceId} aria-current={inspected ? "true" : undefined} className="h-auto min-h-8 min-w-0 flex-1 flex-col items-start justify-center gap-1 px-0 py-0 text-left whitespace-normal hover:bg-transparent" onClick={onInspect}>
      <span className="min-w-0 break-all text-sm font-medium">{item.name}</span>
      <span id={sourceId} className="break-words text-xs font-normal text-muted-foreground">{subtitle}</span>
    </Button>
    <div className="flex shrink-0 items-center gap-2">
      {badge && <Badge tone={badge.tone}>{t(badge.label)}</Badge>}
      {conflictHref && <Button asChild variant="link" size="inline"><Link to={conflictHref}>{t("skybot.import.marketplace")}</Link></Button>}
      {status && <span className={cn("shrink-0 text-xs", result?.error !== undefined ? "text-destructive" : "text-muted-foreground")}>{t(status)}</span>}
    </div>
  </li>;
}

function ImportInspector({ item, controller }: { item: LocalImportItem; controller: SkyBotImportController }) {
  const { t, formatError } = useI18n();
  const result = controller.results[item.id];
  const saved = importItemSaved(result);
  const diff = controller.diffs.get(item.id);
  const category = itemImportCategory(item);
  const conflict = diff?.status === "conflict";
  const unsupported = isUnsupportedStdioMcp(item);
  const badge = !saved && unsupported && !conflict
    ? { label: "skybot.import.manualConfigRequired" as const, tone: "muted" as const }
    : !saved && diff && diff.status !== "error"
      ? statusBadgeConfig[diff.status]
      : undefined;
  const conflictHref = conflict ? conflictAssetHref(controller.workspaceId, item, diff) : undefined;
  const detail = item.kind === "instructions" || item.kind === "session" || !result?.assetId ? undefined : `/w/${encodeURIComponent(controller.workspaceId)}/marketplace/${item.kind === "skill" ? "skills" : "mcps"}/${encodeURIComponent(result.assetId)}`;
  const sessionHref = item.kind === "session" && result?.conversationId ? `/w/${encodeURIComponent(controller.workspaceId)}/chat?conversation=${encodeURIComponent(result.conversationId)}` : undefined;
  const sourceLabels = (item.sources ?? [item.source]).map(source => t(source === "codex" ? "skybot.import.codex" : "skybot.import.claude")).join(" · ");
  const subtitle = item.scope === "project" && item.projectName ? `${item.projectName} · ${sourceLabels}` : sourceLabels;

  return <div className="flex min-w-0 flex-1 flex-col gap-4">
    <div className="min-w-0 shrink-0 space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="break-all text-sm font-semibold">{item.name}</h2>
        {badge && <Badge tone={badge.tone}>{t(badge.label)}</Badge>}
      </div>
      <p className="break-words text-xs text-muted-foreground">{subtitle}</p>
    </div>
    {conflict && (
      <Alert variant="warning">
        <AlertDescription className="text-xs">{t("skybot.import.conflictDescription")}</AlertDescription>
        {conflictHref && (
          <AlertAction>
            <Button asChild variant="link" size="inline"><Link to={conflictHref}>{t("skybot.import.marketplace")}</Link></Button>
          </AlertAction>
        )}
      </Alert>
    )}
    {result && <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-2 text-xs">
      {saved && <span>{t("skybot.import.imported")}</span>}
      {detail && <Button asChild variant="link" size="inline"><Link to={detail}>{t("skybot.import.marketplace")}</Link></Button>}
      {sessionHref && <Button asChild variant="link" size="inline"><Link to={sessionHref}>{t("skybot.import.sessionOpen")}</Link></Button>}
      {item.kind === "mcp" && result.assetId && <MCPCredentialStatus assetId={result.assetId} workspaceId={controller.workspaceId} ownerId={controller.ownerId} />}
      {result.error !== undefined && <p role="alert" className="text-destructive">{formatError(result.error, importFailureKey(result.error))}</p>}
    </div>}
    {category === "instructions" && item.kind === "instructions" && <ImportInstructionsPreview item={item} controller={controller} />}
    {category === "project-instructions" && item.kind === "instructions" && <ImportProjectInstructionsPreview item={item} controller={controller} />}
    {item.kind === "skill" && <ImportSkillPreview item={item} controller={controller} />}
    {item.kind === "session" && <ImportSessionPreview item={item} controller={controller} saved={saved} />}
    {item.kind === "mcp" && <><MCPImportReview item={item} options={controller.options[item.id]} existingMCP={diff?.existingMCP} conflict={conflict} busy={controller.blocked || saved || conflict || Boolean(controller.store.progress.get(item.id)?.createKey)} onOptions={options => controller.changeOptions(item, options)} />
      {!saved && !conflict && controller.store.progress.get(item.id)?.createKey && <p className="text-xs text-muted-foreground">{t("skybot.import.retryLocked")}</p>}</>}
  </div>;
}

export function ImportActionBar({ controller, reviewingInstructions = false, onConfirm, onInspect }: { controller: SkyBotImportController; reviewingInstructions?: boolean; onConfirm: () => void; onInspect?: (item: LocalImportItem) => void }) {
  const { t } = useI18n();
  const saved = Object.values(controller.results).filter(importItemSaved).length;
  const failed = controller.source?.items.filter(item => controller.results[item.id]?.error !== undefined) ?? [];
  const checked = controller.pending.length === 0 ? false : controller.pending.length === controller.selectable.length ? true : "indeterminate";
  const instructions = controller.pending.find(item => itemImportCategory(item) === "instructions");
  const activeCategories = importCategories.filter(cat => controller.source?.items.some(item => itemImportCategory(item) === cat));

  return <footer data-slot="import-actions" className="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-2 border-t border-border bg-background py-3 pr-14 text-xs">
    <label className="flex items-center gap-2"><Checkbox aria-label={t("skybot.import.selectAll")} aria-description={t("skybot.import.selectAllScope")} checked={checked} disabled={controller.blocked || !controller.selectable.length} onCheckedChange={value => controller.toggleItems(controller.selectable, value === true)} />{t("skybot.import.selectAll")}</label>
    <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1"><p role="status">{t("skybot.import.chosen", { count: controller.pending.length })}</p>
      {controller.pending.length > 0 && <p className="break-words text-muted-foreground">{activeCategories.map(cat => `${t(importCategoryLabels[cat])} ${controller.pending.filter(item => itemImportCategory(item) === cat).length}`).join(" · ")}</p>}
      {(saved > 0 || failed.length > 0) && <p role="status" className="text-muted-foreground">{t("skybot.import.importedCount", { count: saved })}{failed.length > 0 && <> · <Button variant="link" size="inline" onClick={() => onInspect?.(failed[0])}>{t("skybot.import.failedCount", { count: failed.length })}</Button></>}</p>}
      {controller.assetImportIssue && <p role="status">{t(controller.assetImportIssue)}</p>}
    </div>
    {instructions && !reviewingInstructions && <Button variant="link" size="inline" onClick={() => { controller.store.update({ previewModes: { ...controller.store.state.previewModes, [`${instructions.id}:instructions`]: "merged", "merged-instructions-edit": "edit" } }); onInspect?.(instructions); }}>{t("skybot.import.reviewInstructions")}</Button>}
    <Button disabled={!controller.canSubmit} aria-busy={controller.busy} onClick={onConfirm}>{t(controller.busy ? "skybot.import.importing" : "skybot.import.importSelected")}</Button>
  </footer>;
}
