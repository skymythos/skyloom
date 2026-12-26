import { Pencil } from "lucide-react";
import { useState, type ComponentProps } from "react";
import { useQuery } from "@tanstack/react-query";
import { useParams, useSearchParams } from "react-router-dom";
import type { NotificationConnection } from "../api/generated/models";
import { PageBackLink, PageFrame, PageHeader, PageState } from "../components/product/page";
import { QueryState } from "../components/query-state";
import { ResourceTable, usePagination } from "../components/fusion-agents/resource-table";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { Button } from "../components/ui/button";
import { Badge } from "../components/ui/badge";
import { SelectControl } from "../components/ui/select";
import { useI18n } from "../components/use-i18n";
import { listManagedWorkspaces } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { hasPlatformPermission } from "../lib/permissions";
import { canManageWorkspaceResource } from "../lib/access";
import { connectionKeys, emptyConnection, listNotificationConnections, type ConnectionScope } from "../lib/notification-connections";
import { NotificationConnectionForm } from "./notification-connection-form";

export function NotificationConnectionsPage() {
  const { workspaceId = "" } = useParams();
  const { t } = useI18n();
  const [params, setParams] = useSearchParams();
  const scope = params.get("scope") === "platform" ? "platform" : "workspace";
  const flowId = params.get("flowId");
  const changeScope = (value: string) => setParams(current => { const next = new URLSearchParams(current); next.set("scope", value); return next; });
  return <PageFrame className="grid grid-cols-1 content-start"><NotificationConnections key={`${workspaceId}:${scope}`} scope={scope} workspaceId={workspaceId} onScopeChange={changeScope} header={{
    title: t("automation.notify.connections"), description: t("automation.notify.description"),
    breadcrumb: flowId ? <PageBackLink to={`/w/${encodeURIComponent(workspaceId)}/agents/flows/${encodeURIComponent(flowId)}`}>{t("automation.run.edit")}</PageBackLink> : undefined,
  }} /></PageFrame>;
}

/** 平台与 Workspace 共用的管理列表和表单，权限判定先于管理数据读取。 */
function NotificationConnections({ scope, workspaceId, header, onScopeChange }: { scope: ConnectionScope; workspaceId: string; header: Pick<ComponentProps<typeof PageHeader>, "title" | "description" | "breadcrumb">; onScopeChange: (scope: string) => void }) {
  const { t, formatDateTime } = useI18n();
  const identity = useCurrentIdentity();
  const platformAdmin = hasPlatformPermission(identity.data, "platform.im_connectors:manage");
  const allowed = scope === "platform" ? platformAdmin : canManageWorkspaceResource(identity.data, workspaceId);
  const query = useQuery({ queryKey: [...connectionKeys.root, "admin", identity.data?.userId, scope, workspaceId], queryFn: () => listNotificationConnections(scope, workspaceId), enabled: allowed, retry: false });
  const workspaces = useQuery({ queryKey: ["admin", "workspaces"], queryFn: listManagedWorkspaces, enabled: allowed && scope === "platform", retry: false });
  const [search, setSearch] = useState("");
  const [editing, setEditing] = useState<NotificationConnection | null>(null);
  const shown = (query.data ?? []).filter(connection => connection.name.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase()));
  const pager = usePagination(shown, search);
  const create = <Button onClick={() => setEditing(emptyConnection(scope, workspaceId))}>{t("automation.notify.create")}</Button>;
  const heading = <PageHeader {...header} actions={<>
    {platformAdmin && !identity.isError && <SelectControl triggerClassName="w-40" ariaLabel={t("automation.notify.scope")} value={scope} placeholder={t("automation.notify.scope")} options={(["workspace", "platform"] as const).map(value => ({ value, label: t(`automation.notify.${value}`) }))} onChange={onScopeChange} />}
    {allowed && !identity.isError && create}
  </>} />;
  if (identity.isPending) return <>{heading}<PageState kind="loading" title={t("common.loading")} /></>;
  if (identity.isError) return <>{heading}<PageState kind="error" title={t("feedback.loadFailed.title")} action={<Button variant="outline" onClick={() => void identity.refetch()}>{t("common.retry")}</Button>} /></>;
  if (!allowed) return <>{heading}<PageState kind="error" title={t("automation.notify.permission")} /></>;
  const content = <QueryState query={query} isEmpty={shown.length === 0}
    empty={{ title: t("automation.notify.managementEmpty"), description: t("automation.notify.managementEmptyHint") }}
    filteredEmpty={search.trim() ? { title: t("automation.notify.noMatches"), onClear: () => setSearch("") } : undefined}>
    <Table className="text-xs"><TableHeader><TableRow><TableHead>{t("automation.notify.name")}</TableHead><TableHead>{t("automation.notify.status")}</TableHead><TableHead>{t("automation.notify.allowedFields")}</TableHead><TableHead>{t("automation.notify.updated")}</TableHead><TableHead className="w-24 text-right">{t("automation.notify.actions")}</TableHead></TableRow></TableHeader><TableBody>
      {pager.rows.map(connection => <TableRow key={connection.id}>
        <TableCell className="whitespace-normal break-words"><span className="font-medium">{connection.name}</span><p className="mt-1 text-muted-foreground">{t(`automation.notify.format.${connection.messageFormat}`)}</p></TableCell>
        <TableCell><Badge tone={connection.enabled ? "default" : "muted"}>{t(connection.enabled ? "automation.notify.enabledLabel" : "automation.notify.disabled")}</Badge></TableCell>
        <TableCell className="max-w-64 whitespace-normal break-words">{connection.allowedFields.join(", ") || t("automation.notify.noFields")}</TableCell>
        <TableCell className="whitespace-nowrap tabular-nums">{connection.updatedAt ? <time dateTime={connection.updatedAt}>{formatDateTime(connection.updatedAt, { year: "numeric", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" })}</time> : "—"}</TableCell>
        <TableCell className="text-right"><TableActions><TableActionButton onClick={() => setEditing(connection)}><Pencil aria-hidden="true" />{t("automation.notify.edit")}</TableActionButton></TableActions></TableCell>
      </TableRow>)}
    </TableBody></Table>
  </QueryState>;
  return <div data-slot="notification-connections" className="grid min-w-0 gap-4">
    {heading}
    {(query.data?.length ?? 0) > 0 ? <ResourceTable label={t("automation.notify.connections")} searchLabel={t("automation.notify.search")} search={search} onSearch={setSearch} searchPlaceholder={t("automation.notify.search")} pager={pager}>{content}</ResourceTable> : content}
    {workspaces.isError && scope === "platform" && <p role="alert" className="text-xs text-destructive">{t("workspaceSettings.saveFailed")} <Button size="inline" variant="link" onClick={() => void workspaces.refetch()}>{t("common.retry")}</Button></p>}
    {editing && <NotificationConnectionForm key={editing.id} initial={editing} workspaces={workspaces.data ?? []} onClose={() => { setEditing(null); void query.refetch(); }} />}
  </div>;
}
