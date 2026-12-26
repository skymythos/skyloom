import { lazy, Suspense, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Eye, LayoutGrid, List, MoreHorizontal, Pencil, Plus, Trash2, Upload } from "lucide-react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { parseDocument, stringify } from "yaml";
import { CatalogPagination } from "../components/catalog-pagination";
import { useConsolePreferences } from "../components/console-preferences";
import { FlowDefinitionCanvas } from "../components/flow-definition-canvas";
import { CATALOG_CARD_GRID_CLASS } from "../components/flow-catalog-card";
import { useMarketplaceCreation } from "../components/marketplace-creation-context";
import { MarketplaceCreationEditor } from "../components/marketplace-creation-editor";
import { MarketplaceTemplateCard, readTemplateSpec, type TemplateAssetSpec } from "../components/marketplace-template-card";
import { MarketplacePageFrame as PageFrame, PageHeader, PageSearch, PageState, PageToolbar } from "../components/product/page";
import { ResourceAudit } from "../components/resource-audit";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableMoreButton, TableRow } from "../components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { ToggleGroup, ToggleGroupItem } from "../components/ui/toggle-group";
import { useI18n } from "../components/use-i18n";
import { canManageWorkspaceResource } from "../lib/access";
import {
  deleteMarketplaceAsset, getMarketplaceAsset,
  importFlowArtifact, importWorkNodeArtifact, listMarketplaceAssets, saveMarketplaceAssetDraft,
} from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { useWorkspaceActorResolver } from "../lib/workflow-resource-display";
import type { Translator } from "../lib/i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { scopeOptions } from "../lib/marketplace-catalog-helpers";
import { marketplacePublisher } from "../lib/marketplace-publisher";
import type { MarketplaceCatalogScope } from "../lib/resource-scope";
import { currentTemplateDefinition } from "../lib/template-definition";
import type { AuthIdentity, MarketplaceAsset, MarketplaceVisibility } from "../lib/types";
import { canDeleteMCPAsset, canMaintainMCPAsset } from "./mcp-asset-actions";
import { MarketplaceTemplateCreate } from "./marketplace-template-create";

const MonacoFileViewer = lazy(() => import("../components/monaco-file-viewer").then((module) => ({ default: module.MonacoFileViewer })));
type TemplateKind = "flow" | "worknode";

const title = (t: Translator, kind: TemplateKind) => t(kind === "flow" ? "shell.navigation.flowTemplates" : "shell.navigation.worknodes");
const templateScopes = (t: Translator) => ([
  { value: "workspace", label: t("catalog.marketplaceTemplateCatalog.workspace") },
  { value: "public", label: t("catalog.marketplaceTemplateCatalog.public") },
]);
const assetHref = (workspaceId: string, id: string, edit = false) => `/w/${workspaceId}/marketplace/templates/${id}${edit ? "?edit=1" : ""}`;

function useTemplateCatalogQueries(kind: TemplateKind, scope: MarketplaceCatalogScope, workspaceId: string) {
  const identity = useCurrentIdentity();
  const wsQuery = useQuery({
    queryKey: ["marketplace-assets", "workspace", workspaceId, kind],
    queryFn: () => listMarketplaceAssets({ scope: "workspace", kind, workspaceId }),
    enabled: scope !== "public",
    retry: false,
  });
  const pubQuery = useQuery({
    queryKey: ["marketplace-assets", "public", kind],
    queryFn: () => listMarketplaceAssets({ scope: "public", kind }),
    enabled: scope !== "workspace",
    retry: false,
  });
  const active = scope === "workspace" ? [wsQuery] : scope === "public" ? [pubQuery] : [wsQuery, pubQuery];
  const merged = [...new Map(active.flatMap((q) => q.data ?? []).map((item) => [item.id, item])).values()]
    .sort((left, right) => right.updatedAt.localeCompare(left.updatedAt));
  return {
    identity,
    entries: merged,
    isLoading: active.some((q) => q.isLoading),
    isError: active.some((q) => q.isError) && merged.length === 0,
    refetch: () => active.forEach((q) => void q.refetch()),
  };
}

export function MarketplaceTemplateCatalog({ kind, scope }: { kind: TemplateKind; scope: MarketplaceCatalogScope }) {
  const { t } = useI18n();
  const creation = useMarketplaceCreation();
  const { workspaceId = "" } = useParams();
  const [searchParams, setParams] = useSearchParams();
  const [query, setQuery] = useState("");
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(10);
  const [creating, setCreating] = useState(false);
  const navigate = useNavigate();
  const viewMode = searchParams.get("view") === "table" ? "table" : "cards";

  const { identity, entries: rawEntries, isLoading, isError, refetch } = useTemplateCatalogQueries(kind, scope, workspaceId);
  const canCreate = canManageWorkspaceResource(identity.data, workspaceId);
  const entries = rawEntries.filter((asset) =>
    `${asset.displayName} ${asset.name} ${readTemplateSpec(asset)?.spec?.description ?? ""}`.toLowerCase().includes(query.toLowerCase()),
  );
  const currentPage = Math.min(page, Math.max(1, Math.ceil(entries.length / pageSize)));
  const pageEntries = entries.slice((currentPage - 1) * pageSize, currentPage * pageSize);

  const changeScope = (nextScope: string) => {
    const next = new URLSearchParams(searchParams);
    next.set("type", kind);
    if (nextScope === "all") next.delete("scope");
    else next.set("scope", nextScope);
    setParams(next);
    setPage(1);
  };
  const changeView = (nextView: string) => {
    const next = new URLSearchParams(searchParams);
    if (nextView === "table") next.set("view", "table");
    else next.delete("view");
    setParams(next, { replace: true });
  };

  if (creation?.task?.kind === kind && creation.task.editing) return <MarketplaceCreationEditor />;
  return (
    <PageFrame>
      <PageHeader
        breadcrumb={<>{t("catalog.final.marketplace")} / {title(t, kind)}</>}
        title={title(t, kind)}
        description={t(kind === "flow" ? "marketplace.taskFlowDescription" : "marketplace.taskNodeDescription")}
        actions={canCreate && <>
          <Button variant="outline" onClick={() => setCreating(true)}><Upload size={14} />{t("catalog.marketplaceTemplateCreate.importExistingDefinition")}</Button>
          <Button onClick={() => creation?.start({ kind, scope: scope === "public" ? "public" : "workspace", workspaceId })}><Plus size={14} />{t("catalog.resource.new", { resource: title(t, kind) })}</Button>
        </>}
      />
      <PageToolbar>
        <PageSearch label={t("catalog.marketplaceTemplateCatalog.searchTemplates")} placeholder={t("catalog.marketplaceTemplateCatalog.searchByNameOrPurpose")} value={query} onChange={(event) => { setQuery(event.target.value); setPage(1); }} />
        <SelectControl width="auto" placeholder={t("marketplace.scope")} ariaLabel={t("marketplace.scope")} value={scope} options={scopeOptions(t)} onChange={changeScope} />
        <Button variant="outline" asChild><Link to={`/w/${workspaceId}/${kind === "flow" ? "flows" : "flows?tab=nodes"}`}>{t("catalog.marketplaceTemplateCatalog.workspaceExecutionLibrary")}</Link></Button>
        <div className="ml-auto"><ToggleGroup type="single" variant="segmented" aria-label={t("marketplace.viewMode")} value={viewMode} onValueChange={(next) => { if (next === "cards" || next === "table") changeView(next); }}><ToggleGroupItem value="cards"><LayoutGrid size={13} />{t("marketplace.viewCards")}</ToggleGroupItem><ToggleGroupItem value="table"><List size={13} />{t("marketplace.viewTable")}</ToggleGroupItem></ToggleGroup></div>
      </PageToolbar>
      <TemplateCatalogBody isLoading={isLoading} isError={isError} refetch={refetch} entries={pageEntries} allCount={entries.length} query={query} kind={kind} viewMode={viewMode} workspaceId={workspaceId} identity={identity.data} />
      {!isLoading && !isError && entries.length > 0 && <CatalogPagination total={entries.length} page={page} pageSize={pageSize} onPageChange={setPage} onPageSizeChange={(value) => { setPageSize(value); setPage(1); }} />}
      {creating && <MarketplaceTemplateCreate kind={kind} scope={scope === "public" ? "public" : "workspace"} onClose={() => setCreating(false)} onCreated={(asset) => navigate(assetHref(workspaceId, asset.id, true))} />}
    </PageFrame>
  );
}

function TemplateCatalogBody({ isLoading, isError, refetch, entries, allCount, query, kind, viewMode, workspaceId, identity }: {
  isLoading: boolean; isError: boolean; refetch: () => void; entries: MarketplaceAsset[]; allCount: number; query: string; kind: TemplateKind; viewMode: "cards" | "table"; workspaceId: string; identity?: AuthIdentity;
}) {
  const { t } = useI18n();
  if (isLoading) return <PageState kind="loading" title={t("catalog.marketplaceTemplateCatalog.loadingTemplates")} />;
  if (isError) return <PageState kind="error" title={t("catalog.marketplaceTemplateCatalog.unableToLoadTemplates")} action={<Button variant="outline" onClick={refetch}>{t("catalog.marketplaceTemplateCatalog.retry")}</Button>} />;
  if (!allCount) return <PageState kind="empty" title={query ? t("catalog.marketplaceTemplateCatalog.noMatchingTemplates") : t("catalog.marketplaceTemplateCatalog.noMarketplaceTemplatesYetCreateOneOrImportYaml")} />;
  if (viewMode === "cards") {
    return (
      <div data-slot="marketplace-template-grid" className={CATALOG_CARD_GRID_CLASS}>
        {entries.map((asset) => (
          <MarketplaceTemplateCard key={asset.id} asset={asset} workspaceId={workspaceId} identity={identity} href={assetHref(workspaceId, asset.id)} actions={<TemplateActions asset={asset} compact />} />
        ))}
      </div>
    );
  }
  return (
    <Table aria-label={t("catalog.marketplaceTemplateCatalog.catalog", { value0: title(t, kind) })} className="w-full min-w-200 table-fixed text-xs">
      <TableHeader><TableRow><TableHead>{t("catalog.marketplaceTemplateCatalog.resourceName")}</TableHead><TableHead className="table-cell">{t("catalog.marketplaceTemplateCatalog.purpose")}</TableHead><TableHead className="w-24">{t("marketplace.scope")}</TableHead><TableHead className="table-cell">{t("template.lifecycle.creator")}</TableHead><TableHead className="w-44 text-right">{t("catalog.marketplaceTemplateCatalog.actions")}</TableHead></TableRow></TableHeader>
      <TableBody>{entries.map((asset) => (
        <TableRow key={asset.id}>
          <TableCell className="whitespace-normal"><Link className="font-medium" to={assetHref(workspaceId, asset.id)}>{asset.displayName}</Link><p className="mt-1 truncate text-xs text-muted-foreground">{asset.name}</p></TableCell>
          <TableCell className="whitespace-normal text-xs text-muted-foreground table-cell">{readTemplateSpec(asset)?.spec?.description || "—"}</TableCell>
          <TableCell><Badge>{t(asset.scope === "public" ? "catalog.marketplaceTemplateCatalog.public" : "catalog.marketplaceTemplateCatalog.workspace")}</Badge></TableCell>
          <TableCell className="text-xs table-cell">{marketplacePublisher(t, asset, identity).label}</TableCell>
          <TableCell className="text-right"><TemplateActions asset={asset} compact inTable /></TableCell>
        </TableRow>
      ))}</TableBody>
    </Table>
  );
}

export function MarketplaceTemplateDetail() {
  const { t } = useI18n();
  const { assetId = "" } = useParams();
  const [params, setParams] = useSearchParams();
  const assetQuery = useQuery({ queryKey: ["marketplace-asset", assetId], queryFn: () => getMarketplaceAsset(assetId), retry: false });
  if (assetQuery.isLoading) return <PageFrame><PageState kind="loading" title={t("catalog.marketplaceTemplateCatalog.loadingTemplates")} /></PageFrame>;
  if (!assetQuery.data || !["flow", "worknode"].includes(assetQuery.data.kind)) return <PageFrame><PageState kind="error" title={t("catalog.marketplaceTemplateCatalog.unableToLoadTheTemplateCheckAccessPermissionsAnd")} /></PageFrame>;
  return <TemplateDetailBody key={`${assetId}:${params.get("edit")}`} asset={assetQuery.data} editing={params.get("edit") === "1"} onSaved={() => { setParams({}); void assetQuery.refetch(); }} />;
}

function TemplateDetailBody({ asset, editing, onSaved }: { asset: MarketplaceAsset; editing: boolean; onSaved: () => void }) {
  const { t, formatError } = useI18n();
  const { workspaceId = "" } = useParams();
  const identity = useCurrentIdentity();
  const resolveActor = useWorkspaceActorResolver(workspaceId, identity.data);
  const canEdit = canMaintainMCPAsset(asset, identity.data);
  const kind = asset.kind as TemplateKind;
  const { resolvedTheme } = useConsolePreferences();
  const publishedContent = asset.releases.find((r) => r.version === asset.latestVersion)?.content ?? asset.releases[0]?.content;
  const copySnapshot = asset.latestVersion && !asset.hasDraftChanges ? asset.releases.find((r) => r.version === asset.latestVersion)?.content : undefined;
  const content = currentTemplateDefinition(asset.draft?.content ?? publishedContent);
  const [scope, setScope] = useState<MarketplaceVisibility>(asset.scope === "public" ? "public" : "workspace");
  const data = content as TemplateAssetSpec | undefined;
  const [yaml, setYAML] = useState(() => stringify(content));
  const [error, setError] = useState<unknown>("");
  const [selectedNode, setSelectedNode] = useState("");
  const [copying, setCopying] = useState(false);
  const [copyName, setCopyName] = useState(asset.name);
  const navigate = useNavigate();

  const save = useMutation({
    mutationFn: () => {
      const doc = parseDocument(yaml);
      if (doc.errors.length) throw new LocalizedError("catalog.marketplaceTemplateCatalog.yamlSyntaxError");
      const value = doc.toJS();
      if (value?.metadata?.name !== asset.name || value?.kind !== (kind === "flow" ? "Flow" : "WorkNode")) {
        throw new LocalizedError("catalog.marketplaceTemplateCatalog.resourceIdAndTypeCannotBeChanged");
      }
      return saveMarketplaceAssetDraft({ assetId: asset.id, scope: asset.scope, targetScope: scope === "public" ? "public" : "workspace", workspaceId: asset.maintenanceWorkspaceId || workspaceId, expectedRevision: asset.revision, content: currentTemplateDefinition(value) });
    },
    onSuccess: onSaved,
    onError: (reason) => setError(reason),
  });

  const copy = useMutation({
    mutationFn: async () => {
      if (!copySnapshot) throw new LocalizedError("marketCreate.copyUnavailable");
      const value = structuredClone(copySnapshot) as { metadata: { name: string } };
      value.metadata.name = copyName;
      return kind === "flow" ? importFlowArtifact(workspaceId, stringify(value)) : importWorkNodeArtifact(workspaceId, stringify(value));
    },
    onSuccess: (result) => navigate(`/w/${workspaceId}/${kind === "flow" ? "flows" : "worknodes"}/${encodeURIComponent(result.definition.name)}?mode=edit`),
    onError: () => setError(new LocalizedError("catalog.marketplaceTemplateCatalog.importFailedTheNameMayAlreadyExistUseAnother")),
  });

  const backLabel = t("catalog.sentences.marketplace_template_catalog.back59", { value0: title(t, kind) }).replace(/^←\s*/, "");
  return (
    <PageFrame variant="workbench">
      <PageHeader
        back={{ label: backLabel, to: `/w/${workspaceId}/marketplace?type=${kind}&scope=${asset.scope}` }}
        title={asset.displayName}
        meta={<><span>{templateScopes(t).find((s) => s.value === asset.scope)?.label} / {title(t, kind)}</span><span>{asset.name}</span></>}
        actions={editing && canEdit ? (
          <><Button variant="ghost" disabled={save.isPending} onClick={onSaved}>{t("catalog.marketplaceTemplateCatalog.cancel")}</Button><Button disabled={save.isPending} onClick={() => save.mutate()}>{t("template.lifecycle.save")}</Button></>
        ) : (
          <><TemplateActions asset={asset} />{canManageWorkspaceResource(identity.data, workspaceId) && <Button disabled={!copySnapshot} onClick={() => { setError(""); setCopying(true); }}>{t("catalog.marketplaceTemplateCatalog.addToExecutionLibrary")}</Button>}</>
        )}
      />
      {Boolean(error) && !copying && <p role="alert" className="mb-3 text-xs text-destructive">{formatError(error)}</p>}
      {!editing && !copySnapshot && canManageWorkspaceResource(identity.data, workspaceId) && <p role="status" className="mb-3 text-xs leading-5 text-muted-foreground">{t("marketCreate.copyUnavailable")}</p>}
      <ResourceAudit createdBy={asset.authorDisplayName || resolveActor(asset.authorUserId)} createdAt={asset.createdAt} updatedBy={asset.updatedByDisplayName || resolveActor(asset.updatedBy)} updatedAt={asset.updatedAt} />
      <TemplateDetailBodyContent editing={editing && canEdit} kind={kind} scope={scope} onScopeChange={setScope} yaml={yaml} onYamlChange={setYAML} content={content} data={data} assetName={asset.name} resolvedTheme={resolvedTheme} selectedNode={selectedNode} onSelectNode={setSelectedNode} />
      {copying && (
        <Dialog open title={t("catalog.marketplaceTemplateCatalog.addToWorkspaceExecutionLibrary")} onClose={() => setCopying(false)} closeDisabled={copy.isPending} footer={<><Button variant="outline" onClick={() => setCopying(false)}>{t("catalog.marketplaceTemplateCatalog.cancel")}</Button><Button disabled={copy.isPending || !copySnapshot || !/^[a-z][a-z0-9-]{0,62}$/.test(copyName)} onClick={() => copy.mutate()}>{t("template.lifecycle.create")}</Button></>}>
          <div className="grid gap-4"><label className="grid gap-2 text-xs font-medium text-foreground">{t("catalog.marketplaceTemplateCatalog.executionLibraryId")}<Input value={copyName} onChange={(e) => setCopyName(e.target.value)} /></label><p className="text-xs leading-6 text-muted-foreground">{t("template.lifecycle.copyBody")}</p>{Boolean(error) && <p role="alert" className="text-xs text-destructive">{formatError(error)}</p>}</div>
        </Dialog>
      )}
    </PageFrame>
  );
}

function TemplateDetailBodyContent({ editing, kind, scope, onScopeChange, yaml, onYamlChange, content, data, assetName, resolvedTheme, selectedNode, onSelectNode }: {
  editing: boolean; kind: TemplateKind; scope: MarketplaceVisibility; onScopeChange: (v: MarketplaceVisibility) => void; yaml: string; onYamlChange: (v: string) => void;
  content: unknown; data?: TemplateAssetSpec; assetName: string; resolvedTheme: "light" | "dark"; selectedNode: string; onSelectNode: (id: string) => void;
}) {
  const { t } = useI18n();
  if (editing) {
    return (
      <div className="flex h-128 min-h-96 min-w-0 flex-1 flex-col border-t border-border">
        <label className="my-4 grid max-w-sm gap-2 text-xs">{t("template.lifecycle.scope")}<SelectControl placeholder={t("template.lifecycle.scope")} ariaLabel={t("template.lifecycle.scope")} value={scope} options={templateScopes(t)} onChange={(value) => onScopeChange(value as MarketplaceVisibility)} /></label>
        <Suspense fallback={<p>{t("catalog.marketplaceTemplateCatalog.loadingEditor")}</p>}><MonacoFileViewer path={`${assetName}.yaml`} language="yaml" value={yaml} theme={resolvedTheme} onChange={onYamlChange} /></Suspense>
      </div>
    );
  }
  return (
    <Tabs defaultValue="definition" className="flex min-h-0 flex-1 flex-col">
      <TabsList variant="underline" className="w-full justify-start">
        <TabsTrigger variant="underline" value="definition">{kind === "flow" ? t("catalog.marketplaceTemplateCatalog.flowAndDependencies") : t("catalog.marketplaceTemplateCatalog.executionDefinition")}</TabsTrigger>
        <TabsTrigger variant="underline" value="source">{t("catalog.marketplaceTemplateCatalog.definitionSource")}</TabsTrigger>
      </TabsList>
      <TabsContent value="definition" className="min-h-0 flex-1 overflow-auto py-4">
        {kind === "flow" ? (
          <div className="grid h-full min-h-96 grid-cols-[minmax(0,1fr)_280px] gap-4">
            <div className="min-h-96 min-w-0"><FlowDefinitionCanvas worknodes={data?.spec?.worknodes ?? []} selectedId={selectedNode} onSelect={onSelectNode} /></div>
            <div className="min-w-0"><h2 className="mb-3 text-sm font-semibold">{selectedNode ? t("catalog.marketplaceTemplateCatalog.nodeDefinition") : t("catalog.marketplaceTemplateCatalog.inputParameters")}</h2><pre className="max-h-96 overflow-auto whitespace-pre-wrap break-words text-xs leading-6">{JSON.stringify(selectedNode ? data?.spec?.worknodes?.find((n) => n.id === selectedNode) : data?.spec?.inputs ?? {}, null, 2)}</pre></div>
          </div>
        ) : (
          <div className="grid grid-cols-[minmax(0,1fr)_320px] gap-6">
            <section><h2 className="mb-3 text-sm font-semibold">{t("catalog.marketplaceTemplateCatalog.executionInstructions")}</h2><p className="whitespace-pre-wrap text-sm leading-7">{data?.spec?.prompt || t("catalog.marketplaceTemplateCatalog.notSpecified")}</p></section>
            <dl className="divide-y divide-border text-xs">{[[t("catalog.marketplaceTemplateCatalog.model"), data?.spec?.model], [t("catalog.marketplaceTemplateCatalog.executionCli"), data?.spec?.agentRuntime], [t("catalog.marketplaceTemplateCatalog.timeout"), data?.spec?.timeout], ["Skill", data?.spec?.skills?.join("、")], ["MCP", data?.spec?.mcp?.join("、")]].map(([label, value]) => <div className="grid grid-cols-[80px_minmax(0,1fr)] gap-3 py-3" key={label}><dt className="text-muted-foreground">{label}</dt><dd className="break-words">{value || "—"}</dd></div>)}</dl>
          </div>
        )}
      </TabsContent>
      <TabsContent value="source" className="flex h-128 min-h-128 flex-1 flex-col overflow-hidden rounded-xl border border-border data-[state=inactive]:hidden"><Suspense fallback={<p>{t("catalog.marketplaceTemplateCatalog.loadingSource")}</p>}><MonacoFileViewer path={`${assetName}.yaml`} language="yaml" value={stringify(content)} theme={resolvedTheme} /></Suspense></TabsContent>
    </Tabs>
  );
}

function TemplateActions({ asset, compact = false, inTable = false }: { asset: MarketplaceAsset; compact?: boolean; inTable?: boolean }) {
  const { t, formatError } = useI18n();
  const { workspaceId = "" } = useParams();
  const identity = useCurrentIdentity();
  const client = useQueryClient();
  const navigate = useNavigate();
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<unknown>("");
  const mutate = useMutation({
    mutationFn: () => deleteMarketplaceAsset({ assetId: asset.id, scope: asset.scope, expectedRevision: asset.revision }),
    onSuccess: () => {
      setConfirming(false);
      void client.invalidateQueries({ queryKey: ["marketplace-assets"] });
      void client.invalidateQueries({ queryKey: ["marketplace-asset", asset.id] });
      if (!compact) navigate(`/w/${workspaceId}/marketplace?type=${asset.kind}&scope=${asset.scope}`);
    },
    onError: () => setError(new LocalizedError("catalog.marketplaceTemplateCatalog.operationFailedCheckDefinitionsVersionsAndDependencyFormatOr")),
  });
  const moreRef = useRef<HTMLButtonElement>(null);
  const allowed = canMaintainMCPAsset(asset, identity.data);
  const canDelete = canDeleteMCPAsset(asset, identity.data);
  const dialog = (
    <Dialog fallbackFocusRef={moreRef} open={confirming} tone="danger" title={t("catalog.marketplacePage.deleteResource", { value0: asset.displayName })} onClose={() => setConfirming(false)} closeDisabled={mutate.isPending} footer={<><Button variant="outline" data-dialog-cancel="" onClick={() => setConfirming(false)}>{t("catalog.marketplaceTemplateCatalog.cancel")}</Button><Button variant="destructive" disabled={mutate.isPending} onClick={() => mutate.mutate()}>{t("catalog.marketplacePage.confirmDelete")}</Button></>}><p className="text-xs leading-6 text-muted-foreground">{t("catalog.marketplacePage.deleteResourceBody")}</p>{Boolean(error) && <p role="alert" className="mt-3 text-xs text-destructive">{formatError(error)}</p>}</Dialog>
  );
  if (inTable) {
    return (
      <TableActions>
        {compact && <TableActionButton asChild><Link to={assetHref(workspaceId, asset.id)}><Eye aria-hidden="true" />{t("catalog.marketplaceTemplateCatalog.details")}</Link></TableActionButton>}
        {allowed && <TableActionButton asChild><Link to={assetHref(workspaceId, asset.id, true)}><Pencil aria-hidden="true" />{t("catalog.marketplaceTemplateCatalog.edit")}</Link></TableActionButton>}
        {canDelete && (
          <DropdownMenu>
            <DropdownMenuTrigger asChild><TableMoreButton ref={moreRef} aria-label={t("catalog.marketplaceTemplateCatalog.moreActionsFor", { value0: asset.displayName })} /></DropdownMenuTrigger>
            <DropdownMenuContent align="end"><DropdownMenuItem variant="destructive" onSelect={() => { setError(""); setConfirming(true); }}><Trash2 size={14} aria-hidden="true" />{t("catalog.marketplacePage.delete")}</DropdownMenuItem></DropdownMenuContent>
          </DropdownMenu>
        )}
        {dialog}
      </TableActions>
    );
  }
  return (
    <div className="flex shrink-0 items-center gap-1">
      {compact && <Button variant="ghost" size="xs" asChild><Link to={assetHref(workspaceId, asset.id)}>{t("catalog.marketplaceTemplateCatalog.details")}</Link></Button>}
      {allowed && <Button variant="ghost" size="xs" asChild><Link to={assetHref(workspaceId, asset.id, true)}>{t("catalog.marketplaceTemplateCatalog.edit")}</Link></Button>}
      {canDelete && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild><Button ref={moreRef} variant="ghost" size="icon" className={compact ? "size-7" : undefined} aria-label={t("catalog.marketplaceTemplateCatalog.moreActionsFor", { value0: asset.displayName })}><MoreHorizontal size={15} aria-hidden="true" /></Button></DropdownMenuTrigger>
          <DropdownMenuContent align="end"><DropdownMenuItem variant="destructive" onSelect={() => { setError(""); setConfirming(true); }}><Trash2 size={14} aria-hidden="true" />{t("catalog.marketplacePage.delete")}</DropdownMenuItem></DropdownMenuContent>
        </DropdownMenu>
      )}
      {dialog}
    </div>
  );
}
