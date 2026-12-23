import { useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Check, LayoutGrid, List, Trash2, X } from "lucide-react";
import { Link } from "react-router-dom";
import { canDeleteWorkspaceResource, canManageWorkspaceResource } from "../lib/access";
import { colleagueApi } from "../lib/colleague-api";
import { deleteWorkNode, listFlowDefinitions, listWorkNodeDefinitions } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import type { Employee } from "../store/colleague-store";
import { formatWorkflowFeedback, workflowFailure, workflowMessage, type WorkflowFeedback } from "../lib/i18n/workflow-feedback";
import { useWorkspaceActorResolver } from "../lib/workflow-resource-display";
import { findWorkNodeFlowReferences } from "../lib/worknode-flow-references";
import { workNodeRecordFromRPC, type WorkNodeRecord } from "../lib/worknode-records";
import { CatalogPagination } from "./catalog-pagination";
import { CATALOG_CARD_GRID_CLASS } from "./flow-catalog-card";
import { PageSearch, PageState, PageToolbar } from "./product/page";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { SelectControl } from "./ui/select";
import { ToggleGroup, ToggleGroupItem } from "./ui/toggle-group";
import { useI18n } from "./use-i18n";
import { WorkNodeCatalogCard, WorkNodeTable } from "./worknode-catalog-card";

export type CatalogScopeFilter = "all" | "workspace_private" | "public";
export type CatalogViewMode = "cards" | "table";

export function WorkNodeCatalogSection({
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
  detailHref: (name: string, sourceWorkspaceId?: string) => string;
  scopeFilter?: CatalogScopeFilter;
  viewMode?: CatalogViewMode;
  onScopeFilterChange?: (scope: CatalogScopeFilter) => void;
  onViewModeChange?: (mode: CatalogViewMode) => void;
}) {
  const { t, locale } = useI18n();
  const worknodeQuery = useQuery({
    queryKey: ["worknode-definitions", workspaceId],
    queryFn: () => listWorkNodeDefinitions(workspaceId),
  });
  const flowsQuery = useQuery({
    queryKey: ["flows", workspaceId],
    queryFn: () => listFlowDefinitions(workspaceId),
    enabled: Boolean(workspaceId),
    retry: false,
  });
  const identity = useCurrentIdentity();
  const resolveActor = useWorkspaceActorResolver(workspaceId, identity.data);
  const hasEmployeeBackedWorkNode = Boolean(
    worknodeQuery.data?.some((definition) => {
      const spec = definition.draft?.spec ?? definition.releases[0]?.spec;
      return Boolean(spec?.employee?.id && !spec?.prompt);
    }),
  );
  const employeesQuery = useQuery({
    queryKey: ["worknode-catalog-employees", workspaceId, identity.data?.userId],
    queryFn: async ({ signal }) => {
      const result = new Map<string, Employee>();
      for (let page = 1; ; page += 1) {
        const res = await colleagueApi.list({ ownerId: identity.data!.userId, workspaceId, page, size: 100 }, signal);
        for (const emp of res.items) result.set(emp.id, emp);
        if (result.size >= res.total || res.items.length < 100) break;
      }
      return result;
    },
    enabled: Boolean(workspaceId && identity.data?.userId && hasEmployeeBackedWorkNode),
    retry: false,
  });
  const searchRef = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [localScope, setLocalScope] = useState<CatalogScopeFilter>(scopeFilter);
  const [localView, setLocalView] = useState<CatalogViewMode>(viewMode);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [operationError, setOperationError] = useState<WorkflowFeedback>();
  const [operationNotice, setOperationNotice] = useState<WorkflowFeedback>();
  const [deleteTarget, setDeleteTarget] = useState<WorkNodeRecord>();
  const [deleting, setDeleting] = useState(false);

  const activeScope = onScopeFilterChange ? scopeFilter : localScope;
  const activeView = onViewModeChange ? viewMode : localView;
  const setScope = onScopeFilterChange ?? setLocalScope;
  const setView = onViewModeChange ?? setLocalView;

  const canManage = canManageWorkspaceResource(identity.data, workspaceId);
  const records = useMemo(
    () => (worknodeQuery.data ?? []).map((definition) => workNodeRecordFromRPC(definition, locale, workspaceId)),
    [worknodeQuery.data, locale, workspaceId],
  );
  const filtered = useMemo(
    () =>
      records.filter((item) => {
        if (activeScope !== "all" && item.scope !== activeScope) return false;
        const spec = item.draft ?? item.releases[0];
        return `${item.name} ${spec?.title ?? ""} ${spec?.prompt ?? ""}`.toLowerCase().includes(query.toLowerCase());
      }),
    [activeScope, query, records],
  );
  const pageCount = Math.max(1, Math.ceil(filtered.length / pageSize));
  const currentPage = Math.min(page, pageCount);
  const pageRecords = filtered.slice((currentPage - 1) * pageSize, currentPage * pageSize);

  const confirmDeleteWorkNode = async () => {
    if (!deleteTarget || deleting) return;
    setDeleting(true);
    setOperationError(undefined);
    try {
      await deleteWorkNode({
        workspaceId: deleteTarget.workspaceId,
        name: deleteTarget.name,
        expectedDraftRevision: deleteTarget.draftRevision,
        expectedTagRevision: deleteTarget.tagRevision,
      });
      await worknodeQuery.refetch();
      setOperationNotice(workflowMessage("workflow.worknodesPage.valueDeletedFrozenSnapshotsInExistingTasks", { value1: deleteTarget.name }));
      setDeleteTarget(undefined);
    } catch (error) {
      setOperationError(workflowFailure(error, "workflow.worknodesPage.unableToDeleteWorknode"));
    } finally {
      setDeleting(false);
    }
  };

  return (
    <section className="min-w-0" aria-label={t("workflow.worknodesPage.worknodeLibraryResourceList")}>
      <PageToolbar>
        <PageSearch
          ref={searchRef}
          label={t("workflow.worknodesPage.searchWorknodes")}
          placeholder={t("workflow.worknodesPage.searchWorknodeName")}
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
              <Link aria-label={t("workflow.worknodesPage.flowDefinitions")} to={`/w/${workspaceId}/marketplace?type=flow`}>
                {t("workflow.worknodesPage.flowDefinitions")}
              </Link>
            </Button>
          )}
        </div>
      </PageToolbar>

      {operationError && !deleteTarget && (
        <div role="alert" className="mb-3 flex items-center gap-2 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2.5 text-xs text-destructive">
          <X size={15} />
          {formatWorkflowFeedback(t, operationError)}
        </div>
      )}
      {operationNotice && (
        <div className="mb-3 flex items-center gap-2 rounded-lg border border-success bg-success-soft px-3 py-2.5 text-xs text-success">
          <Check size={15} />
          {formatWorkflowFeedback(t, operationNotice)}
        </div>
      )}

      {worknodeQuery.isLoading ? (
        <PageState kind="loading" title={t("workflow.worknodesPage.loadingWorknodeDefinitions")} />
      ) : worknodeQuery.isError ? (
        <PageState
          kind="error"
          title={t("workflow.worknodesPage.unableToLoadWorknodeRegistryTryAgain")}
          action={<Button variant="outline" size="sm" onClick={() => void worknodeQuery.refetch()}>{t("task.taskUserQuestions.retry")}</Button>}
        />
      ) : filtered.length === 0 ? (
        <PageState
          kind="empty"
          title={
            query.trim()
              ? t("workflow.worknodesPage.noMatchingWorknodesAdjustYourSearchAnd")
              : canManage
                ? t("workflow.worknodesPage.thisWorkspaceHasNoWorknodesYetSelect")
                : t("workflow.worknodesPage.noWorknodesAvailableInThisWorkspace")
          }
          action={query.trim() ? <Button variant="outline" size="sm" onClick={() => setQuery("")}>{t("workflow.flowsPage.clearSearch")}</Button> : undefined}
        />
      ) : (
        <>
          {activeView === "table" ? (
            <WorkNodeTable
              workspaceId={workspaceId}
              definitions={worknodeQuery.data ?? []}
              items={pageRecords}
              canManage={(item) => canManageWorkspaceResource(identity.data, item.workspaceId)}
              canDelete={(item) => canDeleteWorkspaceResource(identity.data, item.workspaceId, item.createdBy)}
              resolveActor={resolveActor}
              detailHref={detailHref}
              onDelete={(item) => { setOperationError(undefined); setOperationNotice(undefined); setDeleteTarget(item); }}
            />
          ) : (
            <div className="@container min-w-0">
              <div data-slot="worknode-catalog-grid" className={CATALOG_CARD_GRID_CLASS}>
                {pageRecords.map((item) => {
                  const referenceCount = findWorkNodeFlowReferences(
                    flowsQuery.data ?? [],
                    { workspaceId, name: item.name, sourceWorkspaceId: item.workspaceId },
                    worknodeQuery.data ?? [],
                  ).length;
                  const spec = item.draft ?? item.releases[0];
                  const employeeId = spec?.employee?.id;
                  const matchedEmployee = employeeId ? employeesQuery.data?.get(employeeId) : undefined;
                  const employeeCanResolve = Boolean(
                    employeeId &&
                      !spec?.prompt &&
                      employeesQuery.isSuccess &&
                      matchedEmployee &&
                      matchedEmployee.lifecycle === "active" &&
                      matchedEmployee.status === "ready" &&
                      (!matchedEmployee.ownerUserId || !identity.data?.userId || matchedEmployee.ownerUserId === identity.data.userId),
                  );
                  return (
                    <WorkNodeCatalogCard
                      key={item.id}
                      workspaceId={workspaceId}
                      item={item}
                      referenceCount={referenceCount}
                      detailHref={detailHref(item.name, item.workspaceId)}
                      canManage={canManageWorkspaceResource(identity.data, item.workspaceId)}
                      canDelete={canDeleteWorkspaceResource(identity.data, item.workspaceId, item.createdBy)}
                      resolveActor={resolveActor}
                      employeeCanResolve={employeeCanResolve}
                      fallbackEmployeePurpose={matchedEmployee?.configuration?.instructions || matchedEmployee?.responsibility}
                      onDelete={() => { setOperationError(undefined); setOperationNotice(undefined); setDeleteTarget(item); }}
                    />
                  );
                })}
              </div>
            </div>
          )}
          {(filtered.length > pageSize || pageSize !== 20) && (
            <CatalogPagination
              total={filtered.length}
              page={currentPage}
              pageSize={pageSize}
              onPageChange={setPage}
              onPageSizeChange={(size) => { setPageSize(size); setPage(1); }}
            />
          )}
        </>
      )}

      <Dialog
        open={Boolean(deleteTarget)}
        tone="danger"
        title={t("workflow.worknodesPage.deleteWorknodeValue", { value1: deleteTarget?.name ?? "" })}
        closeDisabled={deleting}
        busy={deleting}
        fallbackFocusRef={searchRef}
        onClose={() => setDeleteTarget(undefined)}
        footer={
          <>
            <Button variant="outline" data-dialog-cancel="" disabled={deleting} onClick={() => setDeleteTarget(undefined)}>
              {t("environment.environmentDetail.cancel")}
            </Button>
            {operationError && (
              <Button
                variant="outline"
                disabled={deleting}
                onClick={async () => {
                  const result = await worknodeQuery.refetch();
                  if (result.isError) setOperationError(workflowFailure(result.error, "workflow.worknodesPage.unableToLoadWorknodeRegistryTryAgain"));
                  else { setDeleteTarget(undefined); setOperationError(undefined); }
                }}
              >
                {t("workflow.flowsPage.refreshList")}
              </Button>
            )}
            <Button variant="destructive" disabled={deleting} onClick={() => void confirmDeleteWorkNode()}>
              <Trash2 size={15} />
              {deleting ? t("environment.environmentDetail.deleting") : t("environment.environmentDetail.confirmDelete")}
            </Button>
          </>
        }
      >
        {operationError && <p role="alert" className="mb-3 text-xs text-destructive">{formatWorkflowFeedback(t, operationError)}</p>}
        <p className="text-xs leading-6 text-muted-foreground">{t("template.lifecycle.deleteBody")}</p>
      </Dialog>
    </section>
  );
}
