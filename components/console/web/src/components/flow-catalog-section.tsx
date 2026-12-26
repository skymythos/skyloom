import { useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { CheckCircle2, Copy, Eye, LayoutGrid, List, Pencil } from "lucide-react";
import { Link } from "react-router-dom";
import { canDeleteWorkspaceResource, canManageWorkspaceResource } from "../lib/access";
import { flowDefinitionYAML } from "../lib/flow-registry-definition";
import { deleteFlowDefinition, importFlowArtifact, listFlowDefinitions, type FlowDefinitionView } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { formatWorkflowFeedback, workflowFailure, workflowMessage, type WorkflowFeedback } from "../lib/i18n/workflow-feedback";
import { resourceDate } from "../lib/resource-date";
import { useWorkspaceActorResolver } from "../lib/workflow-resource-display";
import { CatalogPagination } from "./catalog-pagination";
import { CATALOG_CARD_GRID_CLASS, FlowCatalogCard, toFlowCatalogRecord, type FlowCatalogRecord } from "./flow-catalog-card";
import { PageSearch, PageState, PageToolbar } from "./product/page";
import { ResourceAudit } from "./resource-audit";
import { ResourceDeleteAction } from "./resource-delete-action";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { Input } from "./ui/input";
import { SelectControl } from "./ui/select";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableMoreButton, TableRow } from "./ui/table";
import { ToggleGroup, ToggleGroupItem } from "./ui/toggle-group";
import { useI18n } from "./use-i18n";
import type { CatalogScopeFilter, CatalogViewMode } from "./worknode-catalog-section";

type FlowAction = { kind: "delete"; flow: FlowCatalogRecord };

const noticeClass =
  "flow-notice mb-3 flex min-w-0 items-center gap-2 rounded-lg border border-success bg-success-soft px-3 py-2.5 text-xs text-success";

export function FlowCatalogSection({
  workspaceId,
  marketplaceContext,
  detailHref,
  scopeFilter = "all",
  viewMode = "cards",
  onScopeFilterChange,
  onViewModeChange,
}: {
  workspaceId: string;
  marketplaceContext: boolean;
  detailHref: (name: string, editing?: boolean, sourceWorkspaceId?: string) => string;
  scopeFilter?: CatalogScopeFilter;
  viewMode?: CatalogViewMode;
  onScopeFilterChange?: (scope: CatalogScopeFilter) => void;
  onViewModeChange?: (mode: CatalogViewMode) => void;
}) {
  const { t } = useI18n();
  const searchRef = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [localScope, setLocalScope] = useState<CatalogScopeFilter>(scopeFilter);
  const [localView, setLocalView] = useState<CatalogViewMode>(viewMode);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [action, setAction] = useState<FlowAction>();
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState<WorkflowFeedback>();
  const [copying, setCopying] = useState<FlowCatalogRecord>();
  const [copyName, setCopyName] = useState("");
  const [copyTitle, setCopyTitle] = useState("");
  const [copyingPending, setCopyingPending] = useState(false);
  const [notice, setNotice] = useState<WorkflowFeedback>();

  const activeScope = onScopeFilterChange ? scopeFilter : localScope;
  const activeView = onViewModeChange ? viewMode : localView;
  const setScope = onScopeFilterChange ?? setLocalScope;
  const setView = onViewModeChange ?? setLocalView;

  const identity = useCurrentIdentity();
  const resolveActor = useWorkspaceActorResolver(workspaceId, identity.data);
  const registry = useQuery({
    queryKey: ["flows", workspaceId],
    queryFn: () => listFlowDefinitions(workspaceId),
    enabled: Boolean(workspaceId),
    retry: false,
  });
  const records = useMemo(
    () => (registry.data ?? []).map((definition) => toFlowCatalogRecord(definition, workspaceId)),
    [registry.data, workspaceId],
  );
  const visible = useMemo(
    () =>
      records.filter((flow) => {
        if (activeScope !== "all" && (flow.definition.scope === "public" ? "public" : "workspace_private") !== activeScope) return false;
        return `${flow.name} ${flow.id} ${flow.description}`.toLowerCase().includes(query.toLowerCase());
      }),
    [activeScope, query, records],
  );
  const pageCount = Math.max(1, Math.ceil(visible.length / pageSize));
  const currentPage = Math.min(page, pageCount);
  const pageRecords = visible.slice((currentPage - 1) * pageSize, currentPage * pageSize);

  const confirmAction = async () => {
    if (!action || !workspaceId || deleting) return;
    setDeleting(true);
    setDeleteError(undefined);
    try {
      await deleteFlowDefinition({
        workspaceId: action.flow.workspaceId,
        name: action.flow.id,
        expectedDraftRevision: action.flow.registry.draftRevision ?? 0,
        expectedTagRevision: action.flow.registry.tagRevision,
      });
      await registry.refetch();
      setNotice(workflowMessage("template.lifecycle.deleted", { name: action.flow.name }));
      setAction(undefined);
    } catch (reason) {
      setDeleteError(workflowFailure(reason, "agents.feedback.deleteFailed"));
    } finally {
      setDeleting(false);
    }
  };

  const copyFlow = async () => {
    if (!workspaceId || !copying || !/^[a-z][a-z0-9-]*$/.test(copyName.trim()) || !copyTitle.trim()) return;
    setCopyingPending(true);
    setNotice(undefined);
    try {
      const yaml = cloneFlowYAML(copying.definition, copyName.trim(), copyTitle.trim());
      const result = await importFlowArtifact(workspaceId, yaml);
      await registry.refetch();
      setNotice(workflowMessage("template.lifecycle.imported", { name: result.definition.name }));
      setCopying(undefined);
    } catch (reason) {
      setNotice(workflowFailure(reason, "workflow.flowsPage.unableToCopyFlow"));
    } finally {
      setCopyingPending(false);
    }
  };

  return (
    <section className="min-w-0" aria-label={t("workflow.flowsPage.flowResourceList")}>
      <PageToolbar>
        <PageSearch
          ref={searchRef}
          label={t("workflow.flowsPage.searchFlows")}
          placeholder={t("workflow.flowsPage.searchFlowNameOrId")}
          value={query}
          onChange={(event) => { setQuery(event.target.value); setPage(1); }}
        />
        <SelectControl
          triggerClassName="w-40"
          ariaLabel={t("workflow.flowsPage.scope")}
          placeholder={t("workflow.flowsPage.scope")}
          value={activeScope}
          options={[
            { value: "all", label: t("resourceLifecycle.allScopes") },
            { value: "workspace_private", label: t("template.lifecycle.workspace") },
            { value: "public", label: t("template.lifecycle.public") },
          ]}
          onChange={(value) => { setScope(value as CatalogScopeFilter); setPage(1); }}
        />
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <ToggleGroup
            type="single"
            value={activeView}
            aria-label={t("resourceLifecycle.catalogViewLabel")}
            onValueChange={(value) => { if (value === "cards" || value === "table") setView(value); }}
          >
            <ToggleGroupItem value="cards"><LayoutGrid className="size-3.5" aria-hidden="true" />{t("resourceLifecycle.cardView")}</ToggleGroupItem>
            <ToggleGroupItem value="table"><List className="size-3.5" aria-hidden="true" />{t("resourceLifecycle.tableView")}</ToggleGroupItem>
          </ToggleGroup>
          {marketplaceContext && (
            <Button asChild variant="ghost">
              <Link to={`/w/${workspaceId}/marketplace?type=worknode`}>{t("workflow.flowsPage.worknodeLibrary")}</Link>
            </Button>
          )}
        </div>
      </PageToolbar>

      {notice && (
        <div className={noticeClass} role="status">
          <CheckCircle2 className="shrink-0" size={14} />
          {formatWorkflowFeedback(t, notice)}
        </div>
      )}

      {registry.isLoading && records.length === 0 ? (
        <PageState kind="loading" title={t("workflow.flowsPage.loadingFlowDefinitions")} />
      ) : registry.isError && records.length === 0 ? (
        <PageState
          kind="error"
          title={t("workflow.flowsPage.unableToLoadFlowDefinitionsTryAgain")}
          action={<Button variant="outline" size="sm" onClick={() => void registry.refetch()}>{t("task.taskUserQuestions.retry")}</Button>}
        />
      ) : visible.length === 0 ? (
        <PageState
          kind="empty"
          title={query.trim() ? t("workflow.flowsPage.noMatchingFlowsAdjustYourSearchAnd") : t("workflow.flowsPage.noFlowDefinitionsAreAvailableInThe")}
          action={query.trim() ? <Button variant="outline" size="sm" onClick={() => setQuery("")}>{t("workflow.flowsPage.clearSearch")}</Button> : undefined}
        />
      ) : (
        <>
          {activeView === "table" ? (
            <FlowTable
              flows={pageRecords}
              canManage={(flow) => canManageWorkspaceResource(identity.data, flow.workspaceId)}
              canDelete={(flow) => canDeleteWorkspaceResource(identity.data, flow.workspaceId, flow.definition.createdBy)}
              resolveActor={resolveActor}
              detailHref={detailHref}
              onCopy={(flow) => { setCopying(flow); setCopyName(`${flow.id}-copy`); setCopyTitle(`${flow.name} Copy`); }}
              onAction={(next) => { setDeleteError(undefined); setNotice(undefined); setAction(next); }}
            />
          ) : (
            <div className="@container min-w-0">
              <div data-slot="flow-catalog-grid" className={CATALOG_CARD_GRID_CLASS}>
                {pageRecords.map((flow) => (
                  <FlowCatalogCard
                    key={`${flow.workspaceId}:${flow.id}`}
                    flow={flow}
                    currentWorkspaceId={workspaceId}
                    marketplaceContext={marketplaceContext}
                    detailHref={detailHref(flow.id, false, flow.workspaceId)}
                    editHref={detailHref(flow.id, true, flow.workspaceId)}
                    canManage={canManageWorkspaceResource(identity.data, flow.workspaceId)}
                    canDelete={canDeleteWorkspaceResource(identity.data, flow.workspaceId, flow.definition.createdBy)}
                    resolveActor={resolveActor}
                    onCopy={() => { setCopying(flow); setCopyName(`${flow.id}-copy`); setCopyTitle(`${flow.name} Copy`); }}
                    onDelete={() => { setDeleteError(undefined); setNotice(undefined); setAction({ kind: "delete", flow }); }}
                  />
                ))}
              </div>
            </div>
          )}
          {(visible.length > pageSize || pageSize !== 20) && (
            <CatalogPagination
              total={visible.length}
              page={currentPage}
              pageSize={pageSize}
              onPageChange={setPage}
              onPageSizeChange={(size) => { setPageSize(size); setPage(1); }}
            />
          )}
        </>
      )}

      {action && (
        <Dialog
          open
          tone="danger"
          eyebrow={t("workflow.interface.flowLifecycle")}
          title={t("workflow.flowsPage.deleteFlow", { name: action.flow.name })}
          closeDisabled={deleting}
          busy={deleting}
          fallbackFocusRef={searchRef}
          onClose={() => setAction(undefined)}
          footer={
            <>
              <Button type="button" variant="outline" data-dialog-cancel="" disabled={deleting} onClick={() => setAction(undefined)}>
                {t("environment.environmentDetail.cancel")}
              </Button>
              {deleteError && (
                <Button
                  type="button"
                  variant="outline"
                  disabled={deleting}
                  onClick={async () => {
                    const result = await registry.refetch();
                    if (result.isError) setDeleteError(workflowFailure(result.error, "workflow.flowsPage.unableToLoadFlowDefinitionsTryAgain"));
                    else setAction(undefined);
                  }}
                >
                  {t("workflow.flowsPage.refreshList")}
                </Button>
              )}
              <Button type="button" variant="destructive" disabled={deleting} onClick={() => void confirmAction()}>
                {deleting ? t("environment.environmentDetail.deleting") : t("environment.environmentDetail.confirmDelete")}
              </Button>
            </>
          }
        >
          {deleteError && <p role="alert" className="mb-3 text-xs text-destructive">{formatWorkflowFeedback(t, deleteError)}</p>}
          <p className="m-0 text-xs leading-6 text-muted-foreground">{t("template.lifecycle.deleteBody")}</p>
        </Dialog>
      )}

      {copying && (
        <Dialog
          open
          eyebrow={t("workflow.interface.copyFlow")}
          title={t("observe.traceExplorer.copyValue", { value1: copying.name })}
          onClose={() => setCopying(undefined)}
          footer={
            <>
              <Button variant="outline" onClick={() => setCopying(undefined)}>{t("environment.environmentDetail.cancel")}</Button>
              <Button
                disabled={copyingPending || !/^[a-z][a-z0-9-]*$/.test(copyName.trim()) || !copyTitle.trim()}
                onClick={() => void copyFlow()}
              >
                {copyingPending ? t("workflow.flowsPage.copying") : t("template.lifecycle.copy")}
              </Button>
            </>
          }
        >
          <div className="grid grid-cols-2 gap-4 [&>label]:grid [&>label]:min-w-0 [&>label]:gap-1.5 [&>label]:text-xs [&>label]:font-medium [&>label]:text-foreground [&>p]:col-span-2 [&>p]:m-0 [&>p]:text-xs [&>p]:leading-relaxed [&>p]:text-muted-foreground">
            <label>
              {t("workflow.flowsPage.newFlowId")}
              <Input aria-label={t("workflow.flowsPage.copiedFlowId")} value={copyName} onChange={(event) => setCopyName(event.target.value.toLowerCase())} />
            </label>
            <label>
              {t("workflow.flowsPage.name")}
              <Input aria-label={t("workflow.flowsPage.copiedFlowName")} value={copyTitle} onChange={(event) => setCopyTitle(event.target.value)} />
            </label>
            <p>{t("template.lifecycle.copyBody")}</p>
          </div>
        </Dialog>
      )}
    </section>
  );
}

/** Flow 模板表格：保留给列表切换视图。 */
function FlowTable({
  flows,
  canManage,
  canDelete,
  resolveActor,
  detailHref,
  onCopy,
  onAction,
}: {
  flows: FlowCatalogRecord[];
  canManage: (flow: FlowCatalogRecord) => boolean;
  canDelete: (flow: FlowCatalogRecord) => boolean;
  resolveActor?: (actor?: string) => string | undefined;
  detailHref: (name: string, editing?: boolean, sourceWorkspaceId?: string) => string;
  onCopy: (flow: FlowCatalogRecord) => void;
  onAction: (action: FlowAction) => void;
}) {
  const { t, locale } = useI18n();
  return (
    <Table aria-label={t("workflow.flowsPage.flowTemplates")} className="min-w-224 table-fixed text-xs">
      <TableHeader>
        <TableRow>
          <TableHead>{t("workflow.flowsPage.nameAndPurpose")}</TableHead>
          <TableHead className="w-24">{t("workflow.flowsPage.scope")}</TableHead>
          <TableHead className="w-44">{t("resourceLifecycle.audit")}</TableHead>
          <TableHead className="w-28">{t("workflow.flowsPage.updated")}</TableHead>
          <TableHead className="w-64 text-right">{t("cowork.agentCoworkPage.actions")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {flows.map((flow) => (
          <TableRow key={`${flow.workspaceId}:${flow.id}`}>
            <TableCell className="whitespace-normal">
              <Link
                className="block min-w-0 break-words font-semibold text-foreground hover:underline"
                aria-label={t("workflow.flowsPage.viewValueDetailsByName", { value1: flow.name })}
                to={detailHref(flow.id, false, flow.workspaceId)}
              >
                {flow.name}
              </Link>
              <p className="mt-1 line-clamp-1 max-w-xl text-muted-foreground">
                {flow.description || t("workflow.flowsPage.valueWorknodes", { value1: flow.worknodes, count: Number(flow.worknodes) })}
              </p>
              <code className="block break-all text-xs text-muted-foreground">{flow.id}</code>
            </TableCell>
            <TableCell className="text-muted-foreground">
              {t(flow.definition.scope === "public" ? "template.lifecycle.public" : "template.lifecycle.workspace")}
            </TableCell>
            <TableCell>
              <ResourceAudit
                variant="list"
                createdBy={resolveActor ? resolveActor(flow.definition.createdBy) : flow.definition.createdBy}
                updatedBy={resolveActor ? resolveActor(flow.definition.updatedBy) : flow.definition.updatedBy}
              />
            </TableCell>
            <TableCell className="text-muted-foreground">{resourceDate(flow.utime, locale)}</TableCell>
            <TableCell className="text-right">
              <TableActions>
                <TableActionButton asChild>
                  <Link aria-label={t("workflow.flowsPage.viewValueDetails", { value1: flow.name })} to={detailHref(flow.id, false, flow.workspaceId)}>
                    <Eye aria-hidden="true" />
                    {t("workflow.flowsPage.details")}
                  </Link>
                </TableActionButton>
                {canManage(flow) && (
                  <>
                    <TableActionButton asChild>
                      <Link aria-label={t("environment.environmentManagementPage.editValue", { value1: flow.name })} to={detailHref(flow.id, true, flow.workspaceId)}>
                        <Pencil aria-hidden="true" />
                        {t("environment.environmentManagementPage.edit")}
                      </Link>
                    </TableActionButton>
                    <ResourceDeleteAction
                      allowed={canDelete(flow)}
                      creatorKnown={Boolean(flow.definition.createdBy)}
                      label={t("workflow.flowsPage.deleteFlow", { name: flow.name })}
                      onDelete={() => onAction({ kind: "delete", flow })}
                    />
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <TableMoreButton aria-label={t("environment.developmentEnvironmentsPage.moreActionsForValue", { value1: flow.name })} />
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuItem onSelect={() => onCopy(flow)}>
                          <Copy className="size-4" aria-hidden="true" />
                          {t("template.lifecycle.copy")}
                        </DropdownMenuItem>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </>
                )}
              </TableActions>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

function cloneFlowYAML(definition: FlowDefinitionView, name: string, title: string) {
  const yaml = flowDefinitionYAML(definition);
  return yaml.replace(/^(\s*name:\s*).+$/m, `$1${name}`).replace(/^(\s*title:\s*).+$/m, `$1${title}`);
}
