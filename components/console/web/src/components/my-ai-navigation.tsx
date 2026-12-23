import { BookOpen, MoreHorizontal, Plus, Store, Tags } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link, useLocation, useNavigate } from "react-router-dom";
import { DeleteAgentRoleTagDialog, ManageAgentRoleTagsDialog } from "./employee/agent-role-tags-dialog";
import { EmployeeRetireAction } from "./employee/employee-lifecycle-actions";
import { canManageAgentRoleTags } from "../lib/access";
import { localizeAgentRoleTag, useAgentRoleTags, type AgentRoleTag } from "../lib/agent-role-tags-api";
import { localizeColleague } from "../lib/i18n/chat-colleague-projection";
import { colleagueApi } from "../lib/colleague-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { colleagueQueryKey, type ColleagueApi } from "../store/colleague-store";
import { employeeMarketPath, employeeMarketSearch } from "../lib/employee-market-location";
import { employeeListKeys, listReturnSearch } from "../lib/list-navigation";
import { useEmployeeWorkspaceLocation } from "../lib/employee-workspace-location";
import { AgentAvatar } from "./agent-avatar";
import { EmployeeAvatar } from "./employee/employee-presentation";
import { Button } from "./ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { toast } from "./ui/sonner";
import { sidebarItemVariants } from "./ui/sidebar-item";
import { useI18n } from "./use-i18n";

type StaffNavigationProps = { workspaceId: string; search: string; ownerId?: string; api?: ColleagueApi };

/** 导航记忆和授权目录都随用户及工作区重建，避免切换身份后恢复旧员工。 */
export function StaffNavigation(props: StaffNavigationProps) {
  return <ScopedStaffNavigation key={`${props.ownerId ?? ""}:${props.workspaceId}`} {...props} />;
}

function ScopedStaffNavigation(props: StaffNavigationProps) {
  const { t } = useI18n();
  const location = useEmployeeWorkspaceLocation(props.workspaceId, props.search);
  return <nav aria-label={t("shell.navigation.staffContext")} data-slot="staff-navigation" className="flex min-h-0 flex-1 flex-col px-2 py-3">
    <Tabs value={location.area} onValueChange={location.select} activationMode="manual" className="flex min-h-0 flex-1 flex-col gap-4">
      <TabsList aria-label={t("employee.catalog.workspace")} className="grid w-full grid-cols-2"><TabsTrigger value="hired">{t("employee.catalog.hired")}</TabsTrigger><TabsTrigger value="market">{t("employee.catalog.marketTab")}</TabsTrigger></TabsList>
      <TabsContent value="hired" className="min-h-0 flex-1 overflow-y-auto"><HiredEmployees {...props} skybot={location.skybot} onRetired={location.retired} /></TabsContent>
      <TabsContent value="market" className="min-h-0 flex-1 overflow-y-auto"><EmployeeMarketCategories workspaceId={props.workspaceId} search={props.search} /></TabsContent>
    </Tabs>
  </nav>;
}

function HiredEmployees({ workspaceId, search, ownerId = "", api = colleagueApi, skybot, onRetired }: StaffNavigationProps & { skybot: string; onRetired: (id: string) => void }) {
  const { t } = useI18n();
  const skybotRef = useRef<HTMLAnchorElement>(null);
  const current = useRef(true);
  useEffect(() => { current.current = true; return () => { current.current = false; }; }, []);
  const scope = { ownerId, workspaceId };
  const enabled = Boolean(ownerId && workspaceId);
  const employees = useInfiniteQuery({
    queryKey: colleagueQueryKey(scope, "staff-navigation"),
    queryFn: ({ pageParam, signal }) => api.list({ ...scope, kind: "professional", page: pageParam, size: 50 }, signal),
    initialPageParam: 1,
    getNextPageParam: page => page.page * page.size < page.total ? page.page + 1 : undefined,
    enabled, retry: false, gcTime: 0,
  });
  const selectedEmployee = new URLSearchParams(search).get("employee");
  const items = employees.data?.pages.flatMap(page => page.items).filter(employee => employee.kind === "specialist" && employee.lifecycle === "active").map(employee => localizeColleague(employee, t)) ?? [];
  const href = (id: string) => `/w/${encodeURIComponent(workspaceId)}/my-ai?${new URLSearchParams({ section: "employees", employee: id, tab: "overview" })}`;
  return <div className="grid gap-1">
    <Link ref={skybotRef} className={sidebarItemVariants({ layout: "multiline" })} to={skybot} aria-current={!selectedEmployee ? "page" : undefined}><AgentAvatar size={28} /><span className="flex min-w-0 flex-1 flex-col"><span className="truncate">{t("employee.platform.skybot")}</span><span className="truncate text-2xs text-muted-foreground">{t("employee.platform.masterAgent")}</span></span></Link>
    <Link className={sidebarItemVariants({ layout: "multiline" })} to={`/w/${encodeURIComponent(workspaceId)}/my-ai/agents/new`}><Plus aria-hidden="true" /><span>{t("employee.catalog.create")}</span></Link>
    <p className="mt-3 border-t border-border px-3 pt-4 pb-2 text-2xs text-muted-foreground">{t("employee.catalog.collaborators")}</p>
    {items.map(employee => <div key={employee.id} data-slot="staff-employee" className="group flex min-w-0 items-center gap-1 rounded-lg pr-1 hover:bg-surface-hover has-[[aria-current=page]]:bg-surface-selected">
      <Link title={employee.name} className={`${sidebarItemVariants({ layout: "multiline" })} min-w-0 flex-1`} to={href(employee.id)} aria-current={selectedEmployee === employee.id ? "page" : undefined}><EmployeeAvatar employee={employee} /><span className="flex min-w-0 flex-1 flex-col"><span className="truncate">{employee.name}</span><span className="truncate text-2xs text-muted-foreground">{employee.responsibility || t("employee.platform.collaborator")}</span></span></Link>
      <EmployeeRetireAction employee={employee} scope={scope} api={api} selected={selectedEmployee === employee.id} fallbackFocusRef={skybotRef} onRetired={() => { if (!current.current) return; onRetired(employee.id); toast.success(t("employee.catalog.fired", { name: employee.name })); }} />
    </div>)}
    {enabled && employees.isPending && <p role="status" className="px-2 py-2 text-xs text-muted-foreground">{t("employee.platform.loading")}</p>}
    {enabled && employees.isError && <div role="alert" className="px-2 py-2 text-xs text-destructive"><p>{t("employee.platform.loadFailed")}</p><Button variant="link" size="inline" onClick={() => void (employees.isFetchNextPageError ? employees.fetchNextPage() : employees.refetch())}>{t("employee.platform.retry")}</Button></div>}
    {enabled && employees.isSuccess && !items.length && !employees.hasNextPage && <div className="grid gap-2 px-3 py-2 text-xs text-muted-foreground"><p>{t("employee.platform.empty")}</p><Button variant="link" size="inline" className="justify-self-start" asChild><Link to={`/w/${encodeURIComponent(workspaceId)}/my-ai?section=market`}>{t("employee.catalog.browse")}</Link></Button></div>}
    {employees.hasNextPage && !employees.isFetchNextPageError && <Button variant="ghost" size="sm" disabled={employees.isFetchingNextPage} onClick={() => void employees.fetchNextPage()}>{t(employees.isFetchingNextPage ? "employee.platform.loading" : "employee.platform.loadMore")}</Button>}
  </div>;
}

function EmployeeMarketCategories({ workspaceId, search }: { workspaceId: string; search: string }) {
  const { t } = useI18n();
  const location = useLocation();
  const navigate = useNavigate();
  const allLinkRef = useRef<HTMLAnchorElement>(null);
  const manageButtonRef = useRef<HTMLButtonElement>(null);
  const [manageOpen, setManageOpen] = useState(false);
  const [renameTargetId, setRenameTargetId] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<AgentRoleTag | null>(null);

  const identity = useCurrentIdentity();
  const roleTags = useAgentRoleTags();
  const canManage = canManageAgentRoleTags(identity.isError ? undefined : identity.data, workspaceId);

  const base = `/w/${encodeURIComponent(workspaceId)}/my-ai`;
  const context = employeeMarketSearch(new URLSearchParams(listReturnSearch(location.state, base, ["section", ...employeeListKeys], search)));
  const mine = context.get("filter") === "mine";
  const selected = mine ? "mine" : context.get("role") ?? "all";

  function href(id: string) {
    const next = new URLSearchParams(context);
    next.delete("page"); next.delete("role"); next.delete("filter");
    if (id === "mine") next.set("filter", "mine");
    else if (id !== "all") next.set("role", id);
    return employeeMarketPath(workspaceId, next);
  }

  function handleRoleDeleted(deletedId: string) {
    if (selected === deletedId) {
      navigate(href("all"), { replace: true });
      allLinkRef.current?.focus();
    }
  }

  return <div className="grid gap-1">
    <div className="flex items-center justify-between gap-2 px-3 pb-2">
      <p className="text-2xs text-muted-foreground">{t("employee.catalog.categories")}</p>
      {canManage && (
        <Button ref={manageButtonRef} type="button" variant="ghost" size="sm" onClick={() => { setRenameTargetId(null); setManageOpen(true); }}>
          {t("employee.roleTags.manage")}
        </Button>
      )}
    </div>
    <Link ref={allLinkRef} to={href("all")} className={sidebarItemVariants()} aria-current={selected === "all" ? "page" : undefined}>
      <Store aria-hidden="true" />
      <span className="truncate">{t("employee.catalog.all")}</span>
    </Link>
    {(roleTags.data ?? []).map((tag) => {
      const label = localizeAgentRoleTag(tag, t);
      return (
        <div key={tag.id} className="group flex min-w-0 items-center gap-1 rounded-lg pr-1 hover:bg-surface-hover has-[[aria-current=page]]:bg-surface-selected">
          <Link to={href(tag.id)} className={`${sidebarItemVariants()} min-w-0 flex-1`} aria-current={selected === tag.id ? "page" : undefined}>
            <Tags aria-hidden="true" />
            <span className="truncate">{label}</span>
          </Link>
          {canManage && (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button type="button" variant="ghost" size="sm" className="shrink-0 opacity-0 group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100" aria-label={t("employee.roleTags.actionsNamed", { name: label })}>
                  <MoreHorizontal className="size-3.5" aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuItem onSelect={() => { setRenameTargetId(tag.id); setManageOpen(true); }}>
                  {t("employee.roleTags.rename")}
                </DropdownMenuItem>
                <DropdownMenuItem variant="destructive" onSelect={() => setDeleteTarget(tag)}>
                  {t("employee.roleTags.delete")}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>
      );
    })}
    {roleTags.isLoading && <p role="status" className="px-3 py-1.5 text-xs text-muted-foreground">{t("employee.roleTags.loading")}</p>}
    {roleTags.isError && (
      <div role="alert" className="px-3 py-1.5 text-xs text-destructive">
        <p>{t("employee.roleTags.loadFailed")}</p>
        <Button type="button" variant="link" size="inline" onClick={() => void roleTags.refetch()}>{t("employee.roleTags.retry")}</Button>
      </div>
    )}
    <Link to={href("uncategorized")} className={sidebarItemVariants()} aria-current={selected === "uncategorized" ? "page" : undefined}>
      <Tags aria-hidden="true" />
      <span className="truncate">{t("employee.catalog.uncategorized")}</span>
    </Link>
    <div className="mx-3 my-3 border-t border-border" />
    <Link to={href("mine")} className={sidebarItemVariants()} aria-current={mine ? "page" : undefined}><BookOpen aria-hidden="true" />{t("employee.catalog.creations")}</Link>

    {canManage && (
      <>
        <ManageAgentRoleTagsDialog
          open={manageOpen}
          workspaceId={workspaceId}
          initialRenameId={renameTargetId}
          fallbackFocusRef={manageButtonRef}
          onClose={() => { setManageOpen(false); setRenameTargetId(null); }}
          onDeleted={handleRoleDeleted}
        />
        <DeleteAgentRoleTagDialog
          open={Boolean(deleteTarget)}
          tag={deleteTarget}
          workspaceId={workspaceId}
          fallbackFocusRef={allLinkRef}
          onClose={() => setDeleteTarget(null)}
          onDeleted={handleRoleDeleted}
        />
      </>
    )}
  </div>;
}
