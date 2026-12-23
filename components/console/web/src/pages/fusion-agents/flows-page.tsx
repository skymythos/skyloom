import { useState } from "react";
import { Pencil, Play, Plus } from "lucide-react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { usePermissions } from "../../lib/permissions";
import { DegradedHint, isDegraded } from "../../components/fusion-agents/degraded-hint";
import { RunStatusText, SampleDataNotice, useAgentsHref } from "../../components/fusion-agents/primitives";
import { PageColumn, PageFrame, PageHeader } from "../../components/product/page";
import { Checkbox } from "../../components/ui/checkbox";
import { FilterSelect, ResourceTable, RowActions, usePagination } from "../../components/fusion-agents/resource-table";
import { QueryState } from "../../components/query-state";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import { useEnvironments, useFlows } from "../../lib/fusion-agents/api-context";
import type { FlowDeleteTarget } from "../../lib/fusion-agents/mutations";
import { FlowBulkDeleteDialog } from "./flow-bulk-delete";
import type { FlowState } from "../../lib/fusion-agents/contract";
import type { MessageKey } from "../../lib/i18n";
import { triggerLabel } from "../../lib/fusion-agents/flow-rules";
import { canRun } from "../../lib/fusion-agents/flow-state";
import { formatRunCost } from "../../lib/fusion-agents/run-format";
import { FlowActions } from "./flow-actions";

const PUBLICATION_LABELS: Record<FlowState, MessageKey> = {
  draft: "template.lifecycle.incomplete",
  active: "template.lifecycle.active",
  paused: "agents.flows.statusPaused",
};

type StateFilter = "all" | FlowState;
const STATE_OPTION_KEYS: { value: StateFilter; key: MessageKey }[] = [{ value: "all", key: "agents.flows.filterAll" }, { value: "draft", key: "template.lifecycle.incomplete" }, { value: "active", key: "template.lifecycle.active" }, { value: "paused", key: "agents.term.paused" }];

export function FlowsPage() {
  const { t, locale } = useI18n();
  const { workspaceId = "" } = useParams();
  const { canDelete, canWorkspace } = usePermissions(workspaceId);
  const canCreate = canWorkspace("automation.schedule:write");
  const navigate = useNavigate();
  const href = useAgentsHref();
  const flows = useFlows();
  const environments = useEnvironments();
  const envs = environments.data ?? [];
  const [query, setQuery] = useState("");
  const [state, setState] = useState<StateFilter>("all");
  const [selected, setSelected] = useState<string[]>([]);
  const [removing, setRemoving] = useState<FlowDeleteTarget[] | null>(null);
  const [deletedCount, setDeletedCount] = useState(0);
  const q = query.trim().toLowerCase();
  const untitled = t("agents.flows.untitled");
  const shown = (flows.data ?? []).filter((f) => (state === "all" || f.state === state) && (!q || (f.name || untitled).toLowerCase().includes(q) || f.id === q));
  const pager = usePagination(shown, `${q}|${state}`);
  const selectedFlows = shown.filter(flow => selected.includes(flow.id));
  const deletableRows = pager.rows.filter(flow => canDelete("automation.schedule:delete_any", "automation.schedule:delete_own", flow.createdBy).allowed);
  const pageSelected = deletableRows.filter(flow => selected.includes(flow.id)).length;
  const toggle = (ids: string[], checked: boolean) => setSelected(current => checked ? [...new Set([...current, ...ids])] : current.filter(id => !ids.includes(id)));
  const create = () => navigate(href("flows/new"));
  const filtered = (Boolean(q) || state !== "all") && Boolean(flows.data?.length);
  const clearFilters = () => { setQuery(""); setState("all"); };
  const createButton = canCreate ? <Button onClick={create}><Plus className="size-4" aria-hidden="true" />{t("agents.flows.create")}</Button> : undefined;
  const stateOptions = STATE_OPTION_KEYS.map((o) => ({ value: o.value, label: t(o.key) }));
  return (
    <PageFrame className="@container"><PageColumn variant="settings">
      <PageHeader title={t("agents.flows.productName")} description={t("agents.flows.productDescription")} meta={<><SampleDataNotice /><DegradedHint active={isDegraded(environments)} message={t("agents.degraded.flowEnvironments")} onRetry={() => void environments.refetch()} /></>} actions={createButton} />
      {deletedCount > 0 && <p role="status" className="mb-3 text-xs text-success">{t("automation.flows.bulkDeleted", { count: deletedCount })}</p>}
      <ResourceTable label={t("agents.term.flows")} search={query} onSearch={value => { setQuery(value); setSelected([]); }} searchPlaceholder={t("agents.flows.searchPlaceholder")} pager={pager}
        filter={<><FilterSelect label={t("agents.flows.filterStatus")} value={state} options={stateOptions} onChange={value => { setState(value); setSelected([]); }} />
          <div className="ml-auto flex flex-wrap items-center gap-2">
            {selectedFlows.length > 0 && <><span className="text-xs text-muted-foreground">{t("automation.flows.selected", { count: selectedFlows.length })}</span><Button variant="ghost" onClick={() => setSelected([])}>{t("automation.flows.clearSelection")}</Button></>}
            <Button variant="outline" disabled={!selectedFlows.length || flows.isError || flows.isPending} onClick={() => { setDeletedCount(0); setRemoving(selectedFlows); }}>{t("automation.flows.bulkDelete")}</Button>
          </div></>}>
        <QueryState query={flows} isEmpty={shown.length === 0} empty={{ title: t("agents.flows.emptyNone"), action: createButton }} filteredEmpty={filtered ? { title: t("agents.flows.emptyNoMatch"), onClear: clearFilters } : undefined}>
        <Table stickyActions className="text-xs">
          <TableHeader><TableRow><TableHead><span className="flex items-center gap-3"><Checkbox aria-label={t("automation.flows.selectPage")} disabled={deletableRows.length === 0} checked={pageSelected > 0 && pageSelected < deletableRows.length ? "indeterminate" : pageSelected > 0} onCheckedChange={checked => toggle(deletableRows.map(flow => flow.id), checked === true)} />{t("agents.flows.columnName")}</span></TableHead><TableHead>{t("template.lifecycle.state")}</TableHead><TableHead>{t("agents.term.trigger")}</TableHead><TableHead className="hidden @3xl:table-cell">{t("agents.term.environment")}</TableHead><TableHead>{t("agents.flows.columnLastRun")}</TableHead><TableHead className="text-right">{t("agents.flows.columnTotalRuns")}</TableHead><TableHead className="text-right">{t("agents.flows.columnSuccessRate")}</TableHead><TableHead className="text-right">{t("agents.flows.columnTotalCost")}</TableHead><TableHead className="hidden @2xl:table-cell">{t("agents.flows.columnUpdated")}</TableHead><TableHead className="w-20"><span className="sr-only">{t("agents.flows.columnActions")}</span></TableHead></TableRow></TableHeader>
          <TableBody>
            {pager.rows.map((f) => { const name = f.name || untitled; const deletable = canDelete("automation.schedule:delete_any", "automation.schedule:delete_own", f.createdBy).allowed; const environmentNames = envs.filter((e) => e.usedBy.some((u) => u.flowId === f.id)).map((e) => e.name).join(t("agents.flows.listSeparator")); return (
              <TableRow key={f.id}>
                <TableCell className="min-w-32 whitespace-normal">
                  <div className="flex items-start gap-3">
                    <Checkbox className="mt-0.5" disabled={!deletable} aria-label={t("automation.flows.selectNamed", { name })} checked={selected.includes(f.id)} onCheckedChange={checked => toggle([f.id], checked === true)} />
                    <div className="min-w-0">
                      <Link to={href(`flows/${f.id}`)} className="font-semibold break-words hover:underline focus-visible:rounded-sm focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-focus-soft">{name}</Link>
                      <code className="mt-1 block truncate font-mono text-xs text-muted-foreground" title={f.id}>{f.id}</code>
                    </div>
                  </div>
                </TableCell>
                <TableCell><Badge tone={f.state === "active" ? "success" : f.state === "paused" ? "warning" : "muted"}>{t(PUBLICATION_LABELS[f.state])}</Badge></TableCell>
                <TableCell>{triggerLabel(f.trigger, t)}</TableCell>
                <TableCell className="hidden @3xl:table-cell">{environmentNames || <span className="text-muted-foreground">{t(environments.isPending ? "agents.flows.environmentLoading" : environments.isError ? "agents.flows.environmentUnavailable" : "agents.flows.environmentNotConfigured")}</span>}</TableCell>
                <TableCell>{f.lastRun ? <RunStatusText status={f.lastRun.status} /> : <span className="text-xs text-muted-foreground">{t("agents.flows.neverRun")}</span>}</TableCell>
                <TableCell className="text-right tabular-nums">{f.statistics?.totalRuns.toLocaleString(locale) ?? "—"}</TableCell>
                <TableCell className="text-right tabular-nums" title={t("agents.flows.successRateHelp")}>{f.statistics?.completedRuns ? new Intl.NumberFormat(locale, { style: "percent", maximumFractionDigits: 1 }).format(f.statistics.succeededRuns / f.statistics.completedRuns) : "—"}</TableCell>
                <TableCell className="text-right tabular-nums" title={f.statistics?.totalRuns && !f.statistics.costKnown ? t("agents.flows.costIncomplete") : undefined}>{f.statistics?.totalRuns ? formatRunCost({ inputTokens: 0, outputTokens: 0, ...f.statistics }, locale) : "--"}</TableCell>
                <TableCell className="hidden text-muted-foreground @2xl:table-cell">{f.updatedAt}</TableCell>
                <TableCell>
                  <RowActions variant="icon" menu={<FlowActions flow={f} />} primary={canRun(f)
                    ? <Button variant="ghost" size="icon" title={t("agents.action.run")} aria-label={t("agents.flows.runNamed", { name })} onClick={() => navigate(href(`flows/${f.id}/run`))}><Play className="size-4" aria-hidden="true" /></Button>
                    : <Button variant="ghost" size="icon" title={t("agents.action.edit")} aria-label={t("agents.flows.editNamed", { name })} onClick={() => navigate(href(`flows/${f.id}`))}><Pencil className="size-4" aria-hidden="true" /></Button>} />
                </TableCell>
              </TableRow>
            ); })}
          </TableBody>
        </Table>
        </QueryState>
      </ResourceTable>
      {removing && <FlowBulkDeleteDialog flows={removing} onClose={() => setRemoving(null)} onDeleted={ids => { setSelected(current => current.filter(id => !ids.includes(id))); setDeletedCount(count => count + ids.length); }} />}
    </PageColumn></PageFrame>
  );
}
