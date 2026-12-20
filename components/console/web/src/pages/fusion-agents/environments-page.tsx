import { useState } from "react";
import { useParams } from "react-router-dom";
import { canManageAutomationEnvironment } from "../../lib/access";
import { useCurrentIdentity } from "../../lib/auth-api";
import { MoreHorizontal, Plus, SlidersHorizontal } from "lucide-react";
import { SampleDataNotice } from "../../components/fusion-agents/primitives";
import { PageColumn, PageFrame, PageHeader } from "../../components/product/page";
import { IdCell, ResourceTable, RowActions, usePagination } from "../../components/fusion-agents/resource-table";
import { QueryState } from "../../components/query-state";
import { TraceIdButton } from "../../components/trace-id-button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Dialog } from "../../components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../../components/ui/dropdown-menu";
import { useI18n } from "../../components/use-i18n";
import { useEnvironments,useFusionAgentsApi } from "../../lib/fusion-agents/api-context";
import type { RunEnvironment } from "../../lib/fusion-agents/contract";
import { EnvironmentInUseError } from "../../lib/fusion-agents/http-environments";
import type { MessageKey } from "../../lib/i18n";
import { formatTranslatedError } from "../../lib/i18n-errors";
import { useDeleteEnvironment } from "../../lib/fusion-agents/mutations";
import { EnvironmentDialog } from "./environment-sheet";

export function EnvironmentsPage() {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const identity = useCurrentIdentity();
  const canManage = (environment?: RunEnvironment) => canManageAutomationEnvironment(identity.data, workspaceId, environment);
  const envs = useEnvironments();
  const api=useFusionAgentsApi();
  const [query, setQuery] = useState("");
  /** id 为 null 表示新建；reload 递增会让弹窗用最新的环境重开。 */
  const [editing, setEditing] = useState<{ id: string | null; reload: number; notice?: MessageKey } | null>(null);
  const [removing, setRemoving] = useState<RunEnvironment | null>(null);
  const q = query.trim().toLowerCase();
  const shown = (envs.data ?? []).filter(e=>e.scope === "workspace" && (api.sample || e.workspaceId === workspaceId)).filter((e) => !q || e.name.toLowerCase().includes(q) || e.id === q);
  const pager = usePagination(shown, q);
  const createButton = canManage() ? <Button onClick={() => setEditing({ id: null, reload: 0 })}><Plus className="size-4" aria-hidden="true" />{t("agents.environments.create")}</Button> : undefined;
  return (
    <PageFrame>
      <PageColumn variant="settings" className="@container">
        <PageHeader title={t("agents.term.environments")} description={t("agents.environments.description")} meta={<SampleDataNotice />}
          actions={createButton} />
        <ResourceTable label={t("agents.term.environments")} searchLabel={t("agents.environments.search")} search={query} onSearch={setQuery} searchPlaceholder={t("agents.environments.searchPlaceholder")} pager={pager}>
          <QueryState query={envs} isEmpty={shown.length === 0} empty={{ title: t("agents.environments.empty"), action: createButton }} filteredEmpty={q && envs.data?.length ? { title: t("agents.environments.noMatch"), onClear: () => setQuery("") } : undefined}>
          <Table stickyActions className="text-xs">
            <TableHeader><TableRow><TableHead>ID</TableHead><TableHead>{t("agents.environments.column.name")}</TableHead><TableHead>{t("agents.environments.column.runtimeImage")}</TableHead><TableHead>{t("agents.term.variables")}</TableHead><TableHead>{t("agents.environments.column.inUse")}</TableHead><TableHead className="hidden @3xl:table-cell">{t("agents.environments.column.version")}</TableHead><TableHead className="w-36"><span className="sr-only">{t("agents.environments.column.actions")}</span></TableHead></TableRow></TableHeader>
            <TableBody>
              {pager.rows.map((e) => <EnvironmentRow key={e.id} env={e} canEdit={canManage(e)} onEdit={() => setEditing({ id: e.id, reload: 0 })} onDelete={() => setRemoving(e)} />)}
            </TableBody>
          </Table>
          </QueryState>
        </ResourceTable>
      </PageColumn>
      {editing && (editing.id === null ? canManage() : (envs.data ?? []).some((e) => e.id === editing.id && canManage(e))) && <EnvironmentDialog key={`${editing.id ?? "new"}-${editing.reload}`} env={(envs.data ?? []).find((e) => e.id === editing.id) ?? null} notice={editing.notice} onClose={() => setEditing(null)}
        onConflict={() => void envs.refetch().then(() => setEditing((cur) => cur && { ...cur, reload: cur.reload + 1, notice: "agents.environments.changedElsewhere" }))} />}
      {removing && canManage(removing) && <DeleteEnvironmentDialog env={removing} onClose={() => setRemoving(null)} />}
    </PageFrame>
  );
}

function EnvironmentRow({ env, canEdit, onEdit, onDelete }: { env: RunEnvironment; canEdit: boolean; onEdit: () => void; onDelete: () => void }) {
  const { t } = useI18n();
  const separator = t("agents.ui.listSeparator");
  return (
    <TableRow className={canEdit ? "cursor-pointer" : undefined} onClick={canEdit ? onEdit : undefined}>
      <TableCell className="max-w-36 overflow-hidden"><IdCell id={env.id} /></TableCell>
      <TableCell className="min-w-0 whitespace-normal"><span className="grid gap-0.5"><span className="font-semibold">{env.name}</span>{env.description && <span className="text-xs text-muted-foreground">{env.description}</span>}</span></TableCell>
      <TableCell>{env.runtimeImageId ? <Badge tone="info" className="font-mono">{env.runtimeImageId}</Badge> : <span className="text-muted-foreground">{t("agents.environments.runtimeImageDefault")}</span>}</TableCell>
      <TableCell title={env.values.map((v) => v.key).join(separator)}>{t("agents.environments.variableCount", { count: env.values.length })}</TableCell>
      <TableCell title={env.usedBy.map((u) => u.flowName).join(separator)}>{env.usedBy.length ? t("agents.environments.userCount", { count: env.usedBy.length }) : <span className="text-muted-foreground">{t("agents.environments.unused")}</span>}</TableCell>
      <TableCell className="hidden text-muted-foreground @3xl:table-cell">{t("agents.environments.revision", { revision: env.revision })}</TableCell>
      <TableCell onClick={(e) => e.stopPropagation()}>
        {canEdit && <RowActions primary={<Button variant="outline" size="sm" aria-label={t("agents.environments.editNamed", { name: env.name })} onClick={onEdit}><SlidersHorizontal className="size-3.5" aria-hidden="true" />{t("agents.action.edit")}</Button>} menu={
          <DropdownMenu>
            <DropdownMenuTrigger asChild><Button variant="ghost" size="icon" aria-label={t("agents.environments.moreActions", { name: env.name })}><MoreHorizontal className="size-4" aria-hidden="true" /></Button></DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem variant="destructive" onSelect={onDelete}>{t("agents.action.delete")}</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        } />}
      </TableCell>
    </TableRow>
  );
}

/** 有流程在用时不能删除，只说明原因。列表没有显示使用方时，以删除接口返回的使用方为准。 */
function DeleteEnvironmentDialog({ env, onClose }: { env: RunEnvironment; onClose: () => void }) {
  const { t } = useI18n();
  const deleteEnvironment = useDeleteEnvironment();
  const busy = deleteEnvironment.isPending;
  const [users, setUsers] = useState(env.usedBy);
  const failure = deleteEnvironment.error instanceof EnvironmentInUseError ? null : deleteEnvironment.error;
  const inUse = users.length > 0;
  const remove = () => deleteEnvironment.mutate(env.id, {
    onSuccess: onClose,
    onError: (error) => { if (error instanceof EnvironmentInUseError) setUsers(error.users); },
  });
  return (
    <Dialog open title={t(inUse ? "agents.environments.cannotDelete" : "agents.environments.deleteTitle", { name: env.name })} onClose={onClose} busy={busy}
      footer={<div className="flex justify-end gap-2">{inUse ? <Button onClick={onClose}>{t("agents.environments.gotIt")}</Button> : <><Button variant="ghost" onClick={onClose}>{t("agents.action.cancel")}</Button><Button variant="destructive" disabled={busy} onClick={remove}>{t("agents.action.delete")}</Button></>}</div>}>
      {inUse
        ? <div className="grid gap-1 text-sm"><p>{t("agents.environments.usedBy", { names: users.map((u) => u.flowName).join(t("agents.ui.listSeparator")) })}</p><p>{t("agents.environments.moveFirst")}</p></div>
        : <p className="text-sm">{t("agents.environments.runsKept")}</p>}
      {failure && <p role="alert" className="mt-2 text-sm text-destructive">{formatTranslatedError(t, failure, "agents.environments.deleteFailed")}<TraceIdButton error={failure} inline /></p>}
    </Dialog>
  );
}
