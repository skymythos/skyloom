import { type ReactNode, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronDown, Eye, LayoutGrid, List, Pencil, Plug, Plus, Search, ShieldAlert, Sparkles, Trash2, Upload } from "lucide-react";
import { Navigate, Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { CatalogPagination } from "../components/catalog-pagination";
import { CATALOG_CARD_GRID_CLASS } from "../components/flow-catalog-card";
import { MarketplaceAssetCard, RegistryCapabilityCard } from "../components/marketplace-capability-card";
import { useMarketplaceCreation } from "../components/marketplace-creation-context";
import { MarketplaceCreationEditor } from "../components/marketplace-creation-editor";
import { MarketplacePageFrame as PageFrame, PageHeader, PageState } from "../components/product/page";
import { ResourceActionLink } from "../components/resource-actions";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableMoreButton, TableRow } from "../components/ui/table";
import { ToggleGroup, ToggleGroupItem } from "../components/ui/toggle-group";
import { useI18n } from "../components/use-i18n";
import { canDeleteCapability, canMaintainCapability, canManageWorkspaceResource } from "../lib/access";
import { useCapabilityAgentReferences } from "../lib/capability-agent-references";
import { employeeMarketPath } from "../lib/employee-market-location";
import {
  deleteCapability, deleteSkillDraft, getSkillDraft,
  listCapabilities, listMarketplaceAssets, listSkillDrafts, restoreSkillDraft,
} from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { LocalizedError } from "../lib/i18n-errors";
import {
  MARKETPLACE_VIEW_DESCRIPTION_KEYS, MARKETPLACE_VIEW_LABEL_KEYS,
  assetMatchesFilter, capabilityCardDescription, capabilityCardTags, capabilityInScope,
  capabilityMatchesFilter, capabilityOwnerLabel, capabilityUpdatedAt, createScopeForMarket, dedupeCapabilities,
  entryPublisherInfo, entryTagsList, filterOptions, isEmployeeInternalSkill, isEmployeeInternalSkillName, marketplaceAssetCardContent,
  mergeSkillCatalog, resolveMarketplaceFilter, resolveMarketplaceView, safeWorkspaceReturnTo, scopeOptions,
  type MarketplaceEntry, type MarketplaceFilter, type MarketplaceItem, type MarketplaceSort, type MarketplaceView,
} from "../lib/marketplace-catalog-helpers";
import { marketplacePublisher } from "../lib/marketplace-publisher";
import { useWorkspaceActorResolver } from "../lib/workflow-resource-display";
import { readMarketplaceCatalogScope, readResourceScope, type MarketplaceCatalogScope } from "../lib/resource-scope";
import type { AuthIdentity, CapabilityKind, MarketplaceAsset } from "../lib/types";
import { useSearchDraft } from "../lib/use-search-draft";
import { BuiltinMCPPolicyManager } from "./builtin-mcp-policy-manager";
import { capabilityDeletePayload } from "./capability-delete-actions";
import { MarketplaceAssetActions } from "./mcp-asset-actions";
import { MarketplaceTemplateCatalog } from "./marketplace-template-catalog";
import { InvalidResourceScope } from "./resource-scope-boundary";
import { SkillCreateDialog } from "./skill-create-dialog";

export type { MarketplaceView };

export function MarketplacePage() {
  const [searchParams] = useSearchParams();
  const { workspaceId = "" } = useParams();
  const rawType = searchParams.get("type");

  if (rawType === "environment" || rawType === "agent") {
    const scope = readResourceScope(searchParams);
    if (scope === null) return <InvalidResourceScope />;
    if (rawType === "environment") return <Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/agents/environments`} />;
    const params = new URLSearchParams(searchParams);
    params.set("scope", scope);
    return <Navigate replace to={employeeMarketPath(workspaceId, params)} />;
  }

  const scope = readMarketplaceCatalogScope(searchParams);
  if (scope === null) return <InvalidResourceScope />;
  const view = resolveMarketplaceView(searchParams);
  if (view === "flow" || view === "worknode") return <MarketplaceTemplateCatalog kind={view} scope={scope} />;
  return <MarketplaceCapabilityCatalog view={view} scope={scope} />;
}

function useCatalogQueries(workspaceId: string, view: MarketplaceView, marketScope: MarketplaceCatalogScope, showManagement: boolean, embedded: boolean) {
  const identity = useCurrentIdentity();
  const agentRefs = useCapabilityAgentReferences(workspaceId);
  const skillCatalog = useQuery({ queryKey: ["capabilities", workspaceId, "skill"], queryFn: () => listCapabilities({ workspaceId, kind: "skill" }), enabled: view === "skill", retry: false });
  const mcpCatalog = useQuery({ queryKey: ["capabilities", workspaceId, "mcp"], queryFn: () => listCapabilities({ workspaceId, kind: "mcp" }), enabled: view === "mcp", retry: false });
  const skillDrafts = useQuery({ queryKey: ["skill-drafts", workspaceId], queryFn: () => listSkillDrafts({ workspaceId }), enabled: view === "skill", retry: false });
  const filterAsset = (asset: MarketplaceAsset) => !(asset.kind === "skill" && (asset.registryCapabilityId || isEmployeeInternalSkillName(asset.name)));
  const workspaceAssets = useQuery({ queryKey: ["marketplace-assets", "workspace", workspaceId, view], queryFn: async () => (await listMarketplaceAssets({ scope: "workspace", workspaceId, kind: view })).filter(filterAsset), enabled: !embedded || showManagement || marketScope !== "public", retry: false });
  const publicAssets = useQuery({ queryKey: ["marketplace-assets", "public", view], queryFn: async () => (await listMarketplaceAssets({ scope: "public", kind: view })).filter(filterAsset), enabled: !embedded || showManagement || marketScope !== "workspace", retry: false });
  const activeAssets = marketScope === "workspace" ? (showManagement ? [workspaceAssets, publicAssets] : [workspaceAssets]) : marketScope === "public" ? [publicAssets] : [workspaceAssets, publicAssets];
  const loading = activeAssets.some((q) => q.isLoading) || (view === "skill" && (skillCatalog.isLoading || skillDrafts.isLoading)) || (view === "mcp" && mcpCatalog.isLoading);
  const failedSources = [...(view === "skill" ? [skillCatalog, skillDrafts] : view === "mcp" ? [mcpCatalog] : []), ...activeAssets].filter((source) => source.isError);
  return { identity, agentRefs, skillCatalog, mcpCatalog, skillDrafts, workspaceAssets, publicAssets, loading, failedSources };
}

function buildSkillEditPath(workspaceId: string, capabilityId: string, returnTo: string | null): string {
  const params = new URLSearchParams({ edit: "1" });
  if (returnTo) params.set("returnTo", returnTo);
  return `/w/${workspaceId}/marketplace/skills/${encodeURIComponent(capabilityId)}?${params}`;
}

function useFilteredCatalogEntries({ workspaceId, view, marketScope, showManagement, embedded, query, category, publisher, filter, sort }: {
  workspaceId: string; view: MarketplaceView; marketScope: MarketplaceCatalogScope; showManagement: boolean; embedded: boolean;
  query: string; category: string; publisher: string; filter: MarketplaceFilter; sort: MarketplaceSort;
}) {
  const { t } = useI18n();
  const { identity, agentRefs, skillCatalog, mcpCatalog, skillDrafts, workspaceAssets, publicAssets, loading, failedSources } = useCatalogQueries(workspaceId, view, marketScope, showManagement, embedded);
  const resolveActor = useWorkspaceActorResolver(workspaceId, identity.data);
  const items = useMemo(() => dedupeCapabilities(view === "mcp" ? mcpCatalog.data ?? [] : mergeSkillCatalog(skillCatalog.data ?? [], skillDrafts.data ?? [])), [mcpCatalog.data, skillCatalog.data, skillDrafts.data, view]);
  const capabilityKind: CapabilityKind = view === "mcp" ? "mcp" : "skill";
  const visibleCapabilities = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return items.filter((item) => !isEmployeeInternalSkill(item) && capabilityInScope(item, marketScope, workspaceId) && capabilityMatchesFilter(item, filter, identity.data?.displayName) && (!needle || `${item.displayName} ${item.name} ${item.tags.description ?? item.tags.summary ?? ""} ${capabilityOwnerLabel(item, resolveActor, t)}`.toLowerCase().includes(needle)));
  }, [filter, identity.data?.displayName, items, marketScope, query, resolveActor, t, workspaceId]);
  const visibleAssets = useMemo(() => {
    const needle = query.trim().toLowerCase();
    const raw = marketScope === "workspace" ? (showManagement ? [...(workspaceAssets.data ?? []), ...(publicAssets.data ?? []).filter((a) => a.maintenanceWorkspaceId === workspaceId)] : workspaceAssets.data ?? []) : marketScope === "public" ? publicAssets.data ?? [] : [...(workspaceAssets.data ?? []), ...(publicAssets.data ?? [])];
    return [...new Map(raw.map((asset) => [asset.id, asset])).values()].filter((asset) => asset.kind === view && (showManagement || assetMatchesFilter(asset, filter, identity.data?.userId, workspaceId)) && (!needle || `${asset.displayName} ${asset.name} ${marketplaceAssetCardContent(t, asset).description} ${marketplacePublisher(t, asset, identity.data).label}`.toLowerCase().includes(needle)));
  }, [filter, identity.data, marketScope, publicAssets.data, query, showManagement, t, view, workspaceAssets.data, workspaceId]);
  const catalogEntries = useMemo<MarketplaceEntry[]>(() => [
    ...visibleAssets.map((asset) => ({ source: "asset" as const, asset, name: asset.displayName, updatedAt: Date.parse(asset.updatedAt) || 0 })),
    ...visibleCapabilities.map((item) => ({ source: "capability" as const, item, name: item.displayName || item.name, updatedAt: capabilityUpdatedAt(item) })),
  ].sort((left, right) => sort === "name" ? left.name.localeCompare(right.name) : right.updatedAt - left.updatedAt), [sort, visibleAssets, visibleCapabilities]);
  const categories = [...new Set(catalogEntries.flatMap((entry) => entryTagsList(entry, t)))];
  const publishers = [...new Map(catalogEntries.map((entry) => { const owner = entryPublisherInfo(entry, t, identity.data, resolveActor); return [owner.key, owner]; })).values()];
  const filteredEntries = catalogEntries.filter((entry) => (category === "all" || entryTagsList(entry, t).includes(category)) && (publisher === "all" || entryPublisherInfo(entry, t, identity.data, resolveActor).key === publisher));
  const refCountFor = (entry: MarketplaceEntry) => entry.source === "asset" ? agentRefs.forCapability({ kind: capabilityKind, ids: [entry.asset.id], names: [entry.asset.name, entry.asset.displayName] }).length : agentRefs.forCapability({ kind: capabilityKind, ids: [entry.item.id], names: [entry.item.name, entry.item.displayName] }).length;
  return { identity, resolveActor, loading, failedSources, catalogEntries, categories, publishers, filteredEntries, refCountFor };
}

function MarketplaceCapabilityCatalog({ view, scope: marketScope, embedded = false }: { view: MarketplaceView; scope: MarketplaceCatalogScope; embedded?: boolean }) {
  const creation = useMarketplaceCreation();
  const navigate = useNavigate();
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const [searchParams, setSearchParams] = useSearchParams();
  const queryClient = useQueryClient();
  const filter = resolveMarketplaceFilter(t, searchParams, marketScope);
  const showManagement = filter === "mine" && marketScope === "workspace";
  const viewLabel = t(MARKETPLACE_VIEW_LABEL_KEYS[view]);
  const query = searchParams.get("q") ?? "";
  const category = searchParams.get("category") ?? "all";
  const publisher = searchParams.get("publisher") ?? "all";
  const viewMode = searchParams.get("view") === "table" ? "table" : "cards";
  const page = Math.max(1, Number(searchParams.get("page")) || 1);
  const pageSize = [5, 10, 20, 50].includes(Number(searchParams.get("pageSize"))) ? Number(searchParams.get("pageSize")) : 10;
  const sort: MarketplaceSort = searchParams.get("sort") === "name" ? "name" : "updated";
  const returnTo = safeWorkspaceReturnTo(workspaceId, searchParams.get("returnTo"));
  const [skillImportMode, setSkillImportMode] = useState<"git" | "zip" | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<MarketplaceItem | null>(null);
  const [deleteError, setDeleteError] = useState<unknown>("");
  const { identity, resolveActor, loading, failedSources, catalogEntries, categories, publishers, filteredEntries, refCountFor } = useFilteredCatalogEntries({ workspaceId, view, marketScope, showManagement, embedded, query, category, publisher, filter, sort });
  const edit = useMutation({
    mutationFn: (item: MarketplaceItem) => item.skillDraft ? getSkillDraft({ workspaceId: item.workspaceId || workspaceId, capabilityId: item.skillDraft.capabilityId }) : restoreSkillDraft({ workspaceId: item.workspaceId || workspaceId, scope: item.scope, name: item.name }),
    onSuccess: (draft) => { navigate(buildSkillEditPath(workspaceId, draft.capabilityId, returnTo)); void queryClient.invalidateQueries({ queryKey: ["skill-drafts", workspaceId] }); },
  });
  const resultCount = filteredEntries.length;
  const currentPage = Math.min(page, Math.max(1, Math.ceil(resultCount / pageSize)));
  const pageEntries = filteredEntries.slice((currentPage - 1) * pageSize, currentPage * pageSize);
  const updateList = (key: string, value: string) => { const next = new URLSearchParams(searchParams); next.delete("page"); if (value && (key === "q" || value !== "all") && !(key === "sort" && value === "updated") && !(key === "view" && value === "cards")) next.set(key, value); else next.delete(key); setSearchParams(next, { replace: true }); };
  const updateScope = (nextScope: MarketplaceCatalogScope) => { const next = new URLSearchParams(searchParams); next.delete("page"); next.delete("filter"); for (const key of ["q", "category", "publisher"]) next.delete(key); if (!embedded) next.set("type", view); if (nextScope === "all") next.delete("scope"); else next.set("scope", nextScope); setSearchParams(next); };
  const [searchDraft, setSearchDraft] = useSearchDraft(query, (value) => updateList("q", value), `${workspaceId}:${view}:${marketScope}`);
  const changePage = (next: number, size = pageSize) => { const params = new URLSearchParams(searchParams); params.set("page", String(next)); params.set("pageSize", String(size)); setSearchParams(params); };
  const canCreate = Boolean(identity.data) && canManageWorkspaceResource(identity.data, workspaceId);
  const createScope = createScopeForMarket(marketScope, canCreate);
  const unavailable = failedSources.length > 0 && catalogEntries.length === 0;
  const contextDescription = marketScope === "all" ? t(MARKETPLACE_VIEW_DESCRIPTION_KEYS[view]) : t(marketScope === "workspace" ? "catalogLifecycle.workspaceDescription" : "catalogLifecycle.publicDescription");
  if (!embedded && view === "skill" && creation?.task?.kind === "skill" && creation.task.editing) return <MarketplaceCreationEditor />;
  return (
    <CatalogRoot embedded={embedded}>
      {failedSources.length > 0 && <div className="mb-4 flex items-center gap-2 rounded-lg border border-border bg-muted/50 px-3 py-2.5 text-xs text-muted-foreground"><ShieldAlert className="shrink-0" size={16} /><span>{t("marketplace.unavailable")}</span><Button variant="outline" onClick={() => failedSources.forEach((s) => void s.refetch())}>{t("knowledge.knowledgePage.retry")}</Button></div>}
      {!embedded && <PageHeader back={returnTo ? { label: t("marketplace.backToPrevious"), to: returnTo } : undefined} breadcrumb={viewLabel} title={t("product.marketplace")} description={contextDescription || t(MARKETPLACE_VIEW_DESCRIPTION_KEYS[view])} actions={<>{view === "mcp" && <BuiltinMCPPolicyManager identity={identity.data} />}{canCreate && view === "skill" && <DropdownMenu><DropdownMenuTrigger asChild><Button variant="outline"><Upload size={14} />{t("resourceCreation.importSkillMenu")}<ChevronDown size={14} /></Button></DropdownMenuTrigger><DropdownMenuContent align="end"><DropdownMenuItem onSelect={() => setSkillImportMode("git")}>{t("skill.skillCreateDialog.gitSynchronization")}</DropdownMenuItem><DropdownMenuItem onSelect={() => setSkillImportMode("zip")}>{t("skill.skillCreateDialog.zipImport")}</DropdownMenuItem></DropdownMenuContent></DropdownMenu>}{canCreate && <Button onClick={() => view === "mcp" ? navigate(`/w/${encodeURIComponent(workspaceId)}/marketplace/mcps/new`) : creation?.start({ kind: "skill", scope: (createScope ?? "workspace_private") === "public" ? "public" : "workspace", workspaceId })}><Plus size={14} />{t("catalog.resource.new", { resource: view === "mcp" ? "MCP" : "Skill" })}</Button>}</>} />}
      <section className="min-w-0" aria-label={t("marketplace.directory")}>
        <CapabilityToolbar embedded={embedded} viewLabel={viewLabel} searchDraft={searchDraft} onSearchChange={setSearchDraft} marketScope={marketScope} onScopeChange={updateScope} category={category} categories={categories} publisher={publisher} publishers={publishers} filter={filter} sort={sort} viewMode={viewMode} onUpdate={updateList} />
        {!unavailable && <p className="pb-3 text-xs text-muted-foreground">{t("catalog.sentences.marketplace_page.value54", { value0: resultCount })}</p>}
        <CapabilityCatalogBody loading={loading} unavailable={unavailable} resultCount={resultCount} viewLabel={viewLabel} viewMode={viewMode} pageEntries={pageEntries} workspaceId={workspaceId} identity={identity.data} resolveActor={resolveActor} refCountFor={refCountFor} onEdit={(item) => edit.mutate(item)} onDelete={(item) => { setDeleteError(""); setDeleteTarget(item); }} />
        {!unavailable && resultCount > 0 && <CatalogPagination total={resultCount} page={currentPage} pageSize={pageSize} onPageChange={changePage} onPageSizeChange={(size) => changePage(1, size)} />}
        {edit.isError && <p role="alert" className="text-xs text-destructive">{t("catalog.marketplacePage.unableToOpenTheDraftCheckPermissionsAndTry")}</p>}
      </section>
      <SkillImportAndDeleteDialogs workspaceId={workspaceId} identity={identity.data} canCreate={canCreate} createScope={createScope} skillImportMode={skillImportMode} onCloseImport={() => setSkillImportMode(null)} onDraft={(next) => { setSkillImportMode(null); navigate(buildSkillEditPath(workspaceId, next.capabilityId, returnTo)); void queryClient.invalidateQueries({ queryKey: ["skill-drafts", workspaceId] }); }} deleteTarget={deleteTarget} deleteError={deleteError} setDeleteTarget={setDeleteTarget} setDeleteError={setDeleteError} />
    </CatalogRoot>
  );
}

function SkillImportAndDeleteDialogs({ workspaceId, identity, canCreate, createScope, skillImportMode, onCloseImport, onDraft, deleteTarget, deleteError, setDeleteTarget, setDeleteError }: {
  workspaceId: string; identity?: AuthIdentity; canCreate: boolean; createScope: ReturnType<typeof createScopeForMarket>;
  skillImportMode: "git" | "zip" | null; onCloseImport: () => void; onDraft: (next: { capabilityId: string }) => void;
  deleteTarget: MarketplaceItem | null; deleteError: unknown; setDeleteTarget: (item: MarketplaceItem | null) => void; setDeleteError: (err: unknown) => void;
}) {
  const { t, formatError } = useI18n();
  const queryClient = useQueryClient();
  const remove = useMutation({
    mutationFn: (item: MarketplaceItem) => item.skillDraft
      ? deleteSkillDraft({ workspaceId: item.workspaceId || workspaceId, capabilityId: item.skillDraft.capabilityId, expectedRevision: item.skillDraft.revision })
      : deleteCapability(capabilityDeletePayload(item)),
    onSuccess: (_, item) => { setDeleteTarget(null); setDeleteError(""); void queryClient.invalidateQueries({ queryKey: ["capabilities", workspaceId, item.kind] }); void queryClient.invalidateQueries({ queryKey: ["skill-drafts", workspaceId] }); void queryClient.invalidateQueries({ queryKey: ["skybot-marketplace-skills"] }); },
    onError: () => setDeleteError(new LocalizedError("catalog.marketplacePage.operationFailedTheResourceMayHaveChangedOrYou")),
  });
  return (
    <>
      {skillImportMode && <SkillCreateDialog initialMode={skillImportMode} workspaceId={workspaceId} owner={identity?.displayName || identity?.email || ""} initialScope={createScope ?? "workspace_private"} canPublishPrivate={canCreate} canPublishPublic={canCreate} onClose={onCloseImport} onDraft={onDraft} onCatalogChanged={() => { void queryClient.invalidateQueries({ queryKey: ["capabilities", workspaceId, "skill"] }); void queryClient.invalidateQueries({ queryKey: ["skill-drafts", workspaceId] }); void queryClient.invalidateQueries({ queryKey: ["skybot-marketplace-skills"] }); }} onSynced={() => { onCloseImport(); void queryClient.invalidateQueries({ queryKey: ["capabilities", workspaceId, "skill"] }); void queryClient.invalidateQueries({ queryKey: ["skybot-marketplace-skills"] }); }} />}
      {deleteTarget && <Dialog open tone="danger" busy={remove.isPending} closeDisabled={remove.isPending} title={t("catalog.marketplacePage.deleteResource", { value0: deleteTarget.displayName || deleteTarget.name })} onClose={() => !remove.isPending && setDeleteTarget(null)} footer={<><Button type="button" variant="outline" data-dialog-cancel="" disabled={remove.isPending} onClick={() => setDeleteTarget(null)}>{t("catalog.marketplacePage.cancel")}</Button><Button type="button" variant="destructive" disabled={remove.isPending} onClick={() => remove.mutate(deleteTarget)}><Trash2 size={14} />{remove.isPending ? t("catalog.marketplacePage.processing") : t("catalog.marketplacePage.confirmDelete")}</Button></>}><p className="m-0 text-xs leading-6 text-muted-foreground">{t("catalog.marketplacePage.deleteResourceBody")}</p><p className="mt-2.5 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground"><span>{t("catalog.marketplacePage.resourceId")}</span><code className="rounded-sm bg-surface-subtle px-1.5 py-0.5 font-mono text-xs text-foreground">{deleteTarget.skillDraft?.capabilityId ?? deleteTarget.id}</code></p>{Boolean(deleteError) && <div role="alert" className="mt-3 border-l-2 border-destructive pl-2.5 text-xs text-destructive">{formatError(deleteError)}</div>}</Dialog>}
    </>
  );
}

function CapabilityToolbar({ embedded, viewLabel, searchDraft, onSearchChange, marketScope, onScopeChange, category, categories, publisher, publishers, filter, sort, viewMode, onUpdate }: {
  embedded: boolean; viewLabel: string; searchDraft: string; onSearchChange: (value: string) => void;
  marketScope: MarketplaceCatalogScope; onScopeChange: (scope: MarketplaceCatalogScope) => void;
  category: string; categories: string[]; publisher: string; publishers: Array<{ key: string; label: string }>;
  filter: MarketplaceFilter; sort: MarketplaceSort; viewMode: "cards" | "table"; onUpdate: (key: string, value: string) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="flex flex-wrap items-center gap-2 py-3">
      <label className="relative w-60"><Search className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted-foreground" size={14} /><Input className="pl-9 text-xs" aria-label={t("marketplace.search", { resource: viewLabel })} value={searchDraft} onChange={(event) => onSearchChange(event.target.value)} placeholder={t("catalog.marketplacePage.searchByNameOrPurpose", { value0: viewLabel })} /></label>
      {!embedded && <SelectControl width="auto" placeholder={t("marketplace.scope")} ariaLabel={t("marketplace.scope")} value={marketScope} options={scopeOptions(t)} onChange={(value) => onScopeChange(value as MarketplaceCatalogScope)} />}
      <SelectControl width="auto" allowTruncate triggerClassName="min-w-32 max-w-56" placeholder={t("catalog.marketplacePage.select")} ariaLabel={t("catalog.marketplacePage.resourceCategory")} value={category} options={[{ value: "all", label: t("catalog.marketplacePage.allCategories") }, ...categories.map((value) => ({ value, label: value }))]} onChange={(value) => onUpdate("category", value)} />
      <SelectControl width="auto" allowTruncate triggerClassName="min-w-32 max-w-56" placeholder={t("catalog.marketplacePage.select")} ariaLabel={t("catalog.marketplacePage.publisher")} value={publisher} options={[{ value: "all", label: t("catalog.marketplacePage.allPublishers") }, ...publishers.map((owner) => ({ value: owner.key, label: owner.label }))]} onChange={(value) => onUpdate("publisher", value)} />
      <SelectControl width="auto" placeholder={t("catalog.marketplacePage.select")} ariaLabel={t("catalog.marketplacePage.publicationStatusFilter")} value={filter} options={filterOptions(t, marketScope).map((item) => ({ value: item.value, label: item.label }))} onChange={(value) => onUpdate("filter", value)} />
      <SelectControl width="auto" placeholder={t("catalog.marketplacePage.select")} ariaLabel={t("catalog.marketplacePage.sort")} value={sort} options={[{ value: "updated", label: t("catalog.marketplacePage.recentlyUpdated") }, { value: "name", label: t("catalog.marketplacePage.name") }]} onChange={(value) => onUpdate("sort", value)} />
      <div className="ml-auto"><ToggleGroup type="single" variant="segmented" aria-label={t("marketplace.viewMode")} value={viewMode} onValueChange={(next) => { if (next === "cards" || next === "table") onUpdate("view", next); }}><ToggleGroupItem value="cards"><LayoutGrid size={13} />{t("marketplace.viewCards")}</ToggleGroupItem><ToggleGroupItem value="table"><List size={13} />{t("marketplace.viewTable")}</ToggleGroupItem></ToggleGroup></div>
    </div>
  );
}

function CapabilityCatalogBody({ loading, unavailable, resultCount, viewLabel, viewMode, pageEntries, workspaceId, identity, resolveActor, refCountFor, onEdit, onDelete }: {
  loading: boolean; unavailable: boolean; resultCount: number; viewLabel: string; viewMode: "cards" | "table"; pageEntries: MarketplaceEntry[]; workspaceId: string; identity?: AuthIdentity; resolveActor: (actor?: string) => string | undefined; refCountFor: (entry: MarketplaceEntry) => number; onEdit: (item: MarketplaceItem) => void; onDelete: (item: MarketplaceItem) => void;
}) {
  const { t } = useI18n();
  if (loading) return <p role="status" className="py-16 text-center text-sm text-muted-foreground">{t("catalog.marketplacePage.loadingCatalog")}</p>;
  if (unavailable) return <p role="alert" className="py-16 text-center text-sm text-muted-foreground">{t("marketplace.unavailable")}</p>;
  if (!resultCount) return <PageState kind="empty" title={t("catalog.sentences.marketplace_page.no55", { value0: viewLabel })} description={t("catalog.marketplacePage.adjustFiltersOrCreateAResource")} />;
  if (viewMode === "cards") {
    return (
      <div data-slot="marketplace-catalog-grid" className={CATALOG_CARD_GRID_CLASS}>
        {pageEntries.map((entry) => entry.source === "asset" ? (
          <MarketplaceAssetCard key={`asset:${entry.asset.id}`} asset={entry.asset} workspaceId={workspaceId} identity={identity} description={marketplaceAssetCardContent(t, entry.asset).description} tags={marketplaceAssetCardContent(t, entry.asset).tags} referencingAgentCount={refCountFor(entry)} />
        ) : (
          <RegistryCapabilityCard key={entry.item.id} item={entry.item} workspaceId={workspaceId} ownerLabel={capabilityOwnerLabel(entry.item, resolveActor, t)} description={capabilityCardDescription(t, entry.item)} tags={capabilityCardTags(entry.item.tags)} canManage={canMaintainCapability(identity, entry.item)} canDelete={canDeleteCapability(identity, entry.item)} onEdit={() => onEdit(entry.item)} onDelete={() => onDelete(entry.item)} referencingAgentCount={refCountFor(entry)} />
        ))}
      </div>
    );
  }
  return (
    <Table aria-label={t("marketplace.directory")} className="w-full min-w-264 table-fixed text-xs">
      <TableHeader><TableRow><TableHead className="w-48">{t("catalog.marketplacePage.resourceName")}</TableHead><TableHead className="w-auto">{t("catalog.marketplacePage.purpose")}</TableHead><TableHead className="w-24">{t("marketplace.scope")}</TableHead><TableHead className="w-28">{t("marketplace.referencingAgents")}</TableHead><TableHead className="w-24">{t("catalog.marketplacePage.publisher")}</TableHead><TableHead className="w-24">{t("catalog.marketplacePage.updatedAt")}</TableHead><TableHead className="w-44 text-right">{t("catalog.marketplacePage.actions")}</TableHead></TableRow></TableHeader>
      <TableBody>{pageEntries.map((entry) => entry.source === "asset" ? <MarketplaceAssetRow key={`asset:${entry.asset.id}`} identity={identity} asset={entry.asset} workspaceId={workspaceId} agentCount={refCountFor(entry)} /> : <CapabilityRow key={entry.item.id} item={entry.item} workspaceId={workspaceId} ownerLabel={capabilityOwnerLabel(entry.item, resolveActor, t)} agentCount={refCountFor(entry)} canManage={canMaintainCapability(identity, entry.item)} canDelete={canDeleteCapability(identity, entry.item)} onEdit={() => onEdit(entry.item)} onDelete={() => onDelete(entry.item)} />)}</TableBody>
    </Table>
  );
}

function CatalogRoot({ embedded, children }: { embedded: boolean; children: ReactNode }) {
  return embedded ? <div className="min-w-0">{children}</div> : <PageFrame className="overflow-auto">{children}</PageFrame>;
}

function CapabilityRow({ item, workspaceId, ownerLabel, agentCount, canManage, canDelete, onEdit, onDelete }: { item: MarketplaceItem; workspaceId: string; ownerLabel: string; agentCount: number; canManage: boolean; canDelete: boolean; onEdit: () => void; onDelete: () => void }) {
  const { locale, t } = useI18n();
  const href = `/w/${workspaceId}/marketplace/${item.kind === "skill" ? "skills" : "mcps"}/${encodeURIComponent(item.id)}`;
  const name = item.displayName || item.name;
  const description = capabilityCardDescription(t, item);
  return (
    <TableRow>
      <TableCell className="whitespace-normal py-4"><div className="flex min-w-0 items-start gap-2"><span className="mt-0.5 text-muted-foreground">{item.kind === "skill" ? <Sparkles size={15} /> : <Plug size={15} />}</span><ResourceActionLink to={href} aria-label={t("catalog.marketplacePage.view", { value0: name })} className="h-auto min-h-8 max-w-full justify-start break-words [overflow-wrap:anywhere] text-left">{name}</ResourceActionLink></div></TableCell>
      <TableCell className="whitespace-normal break-words [overflow-wrap:anywhere] leading-5 text-muted-foreground">{description}</TableCell>
      <TableCell><Badge>{t(item.scope === "public" ? "catalog.marketplacePage.public" : "catalog.marketplacePage.workspace")}</Badge></TableCell>
      <TableCell className="text-muted-foreground">{agentCount > 0 ? t("marketplace.referencingAgentsCount", { count: agentCount }) : "—"}</TableCell>
      <TableCell className="break-all whitespace-normal">{ownerLabel}</TableCell>
      <TableCell className="text-muted-foreground">{formatDate(locale, item.skillDraft?.updatedAt ?? item.releases[0]?.publishedAt)}</TableCell>
      <TableCell className="text-right"><TableActions><TableActionButton asChild><Link to={href}><Eye aria-hidden="true" />{t("catalog.marketplacePage.details")}</Link></TableActionButton>{canManage && item.kind === "skill" && <TableActionButton onClick={onEdit} aria-label={t("catalog.marketplacePage.edit", { value0: name })}><Pencil aria-hidden="true" />{t("catalog.marketplacePage.editText")}</TableActionButton>}{canDelete && <DropdownMenu><DropdownMenuTrigger asChild><TableMoreButton aria-label={t("catalog.marketplacePage.moreActionsFor", { value0: name })} /></DropdownMenuTrigger><DropdownMenuContent align="end"><DropdownMenuItem variant="destructive" onSelect={onDelete}><Trash2 className="size-4" aria-hidden="true" />{t("catalog.marketplacePage.delete")}</DropdownMenuItem></DropdownMenuContent></DropdownMenu>}</TableActions></TableCell>
    </TableRow>
  );
}

function MarketplaceAssetRow({ asset, workspaceId, identity, agentCount }: { identity?: AuthIdentity; asset: MarketplaceAsset; workspaceId: string; agentCount: number }) {
  const { locale, t } = useI18n();
  const content = marketplaceAssetCardContent(t, asset);
  const href = `/w/${encodeURIComponent(workspaceId)}/marketplace/${asset.kind === "skill" ? "skills" : "mcps"}/${encodeURIComponent(asset.id)}`;
  return (
    <TableRow>
      <TableCell className="whitespace-normal py-4"><div className="flex min-w-0 items-start gap-2"><span className="mt-0.5 text-muted-foreground">{asset.kind === "skill" ? <Sparkles size={15} /> : <Plug size={15} />}</span><ResourceActionLink to={href} className="h-auto min-h-8 max-w-full justify-start break-words [overflow-wrap:anywhere] text-left">{asset.displayName}</ResourceActionLink></div></TableCell>
      <TableCell className="whitespace-normal break-words [overflow-wrap:anywhere] leading-5 text-muted-foreground">{content.description}</TableCell>
      <TableCell><Badge>{t(asset.scope === "public" ? "catalog.marketplacePage.public" : "catalog.marketplacePage.workspace")}</Badge></TableCell>
      <TableCell className="text-muted-foreground">{agentCount > 0 ? t("marketplace.referencingAgentsCount", { count: agentCount }) : "—"}</TableCell>
      <TableCell className="break-all whitespace-normal"><span>{marketplacePublisher(t, asset, identity).label}</span></TableCell>
      <TableCell className="text-muted-foreground">{formatDate(locale, asset.updatedAt)}</TableCell>
      <TableCell className="text-right"><MarketplaceAssetActions compact inTable asset={asset} identity={identity} workspaceId={workspaceId} /></TableCell>
    </TableRow>
  );
}

function formatDate(locale: string, value?: string) {
  return value ? new Date(value).toLocaleDateString(locale) : "—";
}
