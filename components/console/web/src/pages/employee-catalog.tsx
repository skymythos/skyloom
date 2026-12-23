import { EmployeeCatalogCard } from "./employee-catalog-card";
import { useQueries } from "@tanstack/react-query";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { Plus } from "lucide-react";
import { MyAiPageFrame as PageFrame, PageHeader, PageSearch, PageState, PageToolbar } from "../components/product/page";
import { useCallback, useEffect, useMemo, useRef } from "react";
import { builtinAgentRoleLabel } from "../lib/agent-roles";
import { localizeAgentRoleTag, useAgentRoleTags } from "../lib/agent-role-tags-api";
import { useEmployeeMarketHires } from "../lib/employee-market-hires";
import { SelectControl } from "../components/ui/select";
import { employeeMarketSearch } from "../lib/employee-market-location";
import { employeeListKeys, listNavigationState } from "../lib/list-navigation";
import { useSearchDraft } from "../lib/use-search-draft";
import { Button } from "../components/ui/button";
import { CatalogPagination } from "../components/catalog-pagination";
import { useI18n } from "../components/use-i18n";
import { listMarketplaceAssets } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { managedAgentAssetContent } from "./fusion-managed-role";

export type EmployeeCatalogView = "market" | "creations";

/** 市场与创建管理共用资产详情；入口视图不授予资产维护权限。 */
export function EmployeeCatalog({ view, embedded = false }: { view: EmployeeCatalogView; embedded?: boolean }) {
  const { t } = useI18n();
  const createRef = useRef<HTMLAnchorElement>(null);
  const { workspaceId = "" } = useParams();
  const [params, setParams] = useSearchParams();
  const effective = new URLSearchParams(params);
  if (view === "creations" && !effective.has("filter") && effective.get("section") !== "market") effective.set("filter", "mine");
  const context = employeeMarketSearch(effective);
  const scope = context.get("scope") || "all";
  const filter = context.get("filter") || "all";
  const role = context.get("role") || "all";
  const search = context.get("q") || "";
  const page = Number(context.get("page") || 1);
  const pageSize = Number(context.get("pageSize") || 10);
  const update = useCallback((values: Record<string, string | undefined>, replace = false) => {
    const next = new URLSearchParams(params);
    if (view === "creations" && !next.has("filter") && next.get("section") !== "market") next.set("filter", "mine");
    next.set("section", "market");
    Object.entries(values).forEach(([key, value]) => value ? next.set(key, value) : next.delete(key));
    setParams(next, { replace });
  }, [params, setParams, view]);
  const [searchDraft, setSearchDraft] = useSearchDraft(search, value => update({ q: value, page: undefined }, true), `${workspaceId}:${view}:${scope}:${filter}:${role}`);
  const query = context.toString();
  const returnState = listNavigationState(`/w/${encodeURIComponent(workspaceId)}/my-ai`, `section=market&${query}`, ["section", ...employeeListKeys]);
  const identity = useCurrentIdentity();
  const roleTags = useAgentRoleTags();
  const activeRoleMap = useMemo(
    () => new Map((roleTags.data ?? []).map((tag) => [tag.id, localizeAgentRoleTag(tag, t)])),
    [roleTags.data, t],
  );
  useEffect(() => {
    if (roleTags.isSuccess && role !== "all" && role !== "uncategorized" && !activeRoleMap.has(role)) {
      update({ role: undefined, page: undefined }, true);
    }
  }, [roleTags.isSuccess, role, activeRoleMap, update]);

  const hires = useEmployeeMarketHires({ ownerId: identity.isError ? "" : identity.data?.userId ?? "", workspaceId });
  const catalogs = useQueries({ queries: (["workspace", "public"] as const).map(scope => ({
    queryKey: ["marketplace-assets", scope, ...(scope === "workspace" ? [workspaceId] : []), "agent"],
    queryFn: () => listMarketplaceAssets({ scope, kind: "agent", ...(scope === "workspace" ? { workspaceId } : {}) }),
    retry: false,
  })) });
  const assets = [...new Map(catalogs.flatMap(result => result.data ?? []).map(asset => [asset.id, asset])).values()]
    .filter(asset => asset.status === "active" && managedAgentAssetContent(asset))
    .filter(asset => scope === "all" || asset.scope === scope)
    .filter(asset => filter !== "mine" || (identity.data?.userId && identity.data.userId === asset.authorUserId))
    .filter(asset => {
      const roles = managedAgentAssetContent(asset)?.roles ?? [];
      if (role === "all") return true;
      if (role === "uncategorized") {
        return roleTags.isSuccess ? !roles.some(id => activeRoleMap.has(id)) : roles.length === 0;
      }
      return roles.some(id => id === role);
    })
    .filter(asset => `${asset.displayName} ${asset.name} ${managedAgentAssetContent(asset)?.description ?? ""}`.toLowerCase().includes(search.trim().toLowerCase()))
    .sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt));
  const loading = identity.isLoading || catalogs.some(result => result.isLoading);
  const failed = (filter === "mine" && identity.isError) || (!assets.length && catalogs.some(result => result.isError));
  const partial = !failed && (identity.isError || catalogs.some(result => result.isError));
  const retry = () => { catalogs.filter(result => result.isError).forEach(result => void result.refetch()); if (identity.isError) void identity.refetch(); };
  const currentPage = Math.min(page, Math.max(1, Math.ceil(assets.length / pageSize)));
  const title = filter === "mine"
    ? t("employee.catalog.creations")
    : role === "uncategorized"
      ? t("employee.catalog.uncategorized")
      : activeRoleMap.get(role) ?? builtinAgentRoleLabel(t, role) ?? t("employee.catalog.market");
  const content = <>
    <PageHeader title={title} description={t(filter === "mine" ? "employee.catalog.creationsDescription" : "employee.catalog.marketDescription")} actions={<Button asChild><Link ref={createRef} to={`/w/${encodeURIComponent(workspaceId)}/my-ai/agents/new${query ? `?${query}` : ""}`}><Plus size={14} />{t("employee.catalog.create")}</Link></Button>} />
    <PageToolbar><PageSearch label={t("employee.catalog.search")} placeholder={t("employee.catalog.search")} value={searchDraft} onChange={event => setSearchDraft(event.target.value)} />
      <SelectControl width="auto" ariaLabel={t("employee.catalog.scope")} placeholder={t("employee.catalog.scope")} value={scope} options={(["all", "workspace", "public"] as const).map(value => ({ value, label: t(`employee.catalog.scope.${value}`) }))} onChange={value => update({ scope: value === "all" ? undefined : value, page: undefined })} />
    </PageToolbar>
    {roleTags.isError && <div role="alert" className="flex items-center gap-2 text-xs text-destructive"><span>{t("employee.roleTags.loadFailed")}</span><Button variant="outline" size="sm" onClick={() => void roleTags.refetch()}>{t("employee.roleTags.retry")}</Button></div>}
    {hires.isError && <div role="alert" className="flex items-center gap-2 text-xs text-muted-foreground">{t("employee.catalog.hiresUnavailable")}<Button variant="outline" size="sm" onClick={() => void hires.refetch()}>{t("employee.catalog.retry")}</Button></div>}
    {partial && <div role="alert" className="flex items-center gap-2 text-xs text-muted-foreground">{t("employee.catalog.partial")}<Button variant="outline" onClick={retry}>{t("employee.catalog.retry")}</Button></div>}
    {loading ? <PageState kind="loading" title={t("employee.catalog.loading")} /> : failed ? <PageState kind="error" title={t("employee.catalog.error")} action={<Button onClick={retry}>{t("employee.catalog.retry")}</Button>} /> : !assets.length ? <PageState kind="empty" title={t("employee.catalog.empty")} /> : <>
      <div className="@container"><div data-slot="employee-catalog-grid" className="grid gap-4 @2xl:grid-cols-2 @4xl:grid-cols-3 @6xl:grid-cols-4">{assets.slice((currentPage - 1) * pageSize, currentPage * pageSize).map(asset => <EmployeeCatalogCard key={`${workspaceId}:${identity.data?.userId ?? ""}:${asset.id}`} asset={asset} workspaceId={workspaceId} identity={identity.isError ? undefined : identity.data} fallbackFocusRef={createRef} returnState={returnState} roleLabels={roleTags.isSuccess ? activeRoleMap : undefined} employee={hires.data?.find(employee => employee.templateId === asset.id || employee.shareAssetId === asset.id)} checkingHires={hires.isPending || hires.isError} />)}</div></div>
      <div className="mt-auto pt-2"><CatalogPagination total={assets.length} page={currentPage} pageSize={pageSize} onPageChange={value => update({ page: String(value) })} onPageSizeChange={size => update({ pageSize: String(size), page: undefined })} /></div>
    </>}
  </>;
  return embedded ? <section className="flex min-h-full min-w-0 flex-col">{content}</section> : <PageFrame width="catalog" className="flex min-h-full flex-col">{content}</PageFrame>;
}
