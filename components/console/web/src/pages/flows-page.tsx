import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, CheckCircle2, Pencil, Play, Plus } from "lucide-react";
import { Link, Navigate, useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { FlowCatalogSection } from "../components/flow-catalog-section";
import { FlowDesignWorkbench } from "../components/flow-design-workbench";
import { PageFrame, PageHeader, PageState } from "../components/product/page";
import { ResourceAudit } from "../components/resource-audit";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { SelectControl } from "../components/ui/select";
import { Tabs, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import { WorkNodeCatalogSection, type CatalogScopeFilter, type CatalogViewMode } from "../components/worknode-catalog-section";
import { ActionGuard } from "../components/permission-guard";
import { hasWorkspacePermission } from "../lib/permissions";
import { flowDefinitionYAML, flowDraftYAML, selectedFlowRelease } from "../lib/flow-registry-definition";
import { importFlowArtifact, listFlowDefinitions, type FlowDefinitionView } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { formatWorkflowFeedback, workflowFailure, type WorkflowFeedback } from "../lib/i18n/workflow-feedback";
import { taskFlowSelectionState } from "../lib/task-request-navigation";
import { useAuthoringDraft } from "../lib/use-authoring-draft";
import { displayReleaseVersion, hasUnpublishedFlowDraft, useWorkspaceActorResolver } from "../lib/workflow-resource-display";
import { FlowCreatePage } from "./flow-create-page";
import { WorkNodeCreatePage } from "./worknode-create-page";

const noticeClass =
  "flow-notice mb-3 flex min-w-0 items-center gap-2 rounded-lg border border-success bg-success-soft px-3 py-2.5 text-xs text-success";

export type FlowPageContext = "workflow" | "marketplace";
type FlowCatalogTab = "flows" | "nodes";

export function FlowsPage({ context }: { context?: FlowPageContext }) {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const navigate = useNavigate();
  const location = useLocation();
  const [searchParams, setSearchParams] = useSearchParams();
  const marketplaceContext = context === "marketplace" || (context === undefined && searchParams.get("from") === "marketplace");
  const marketplaceHref = `/w/${workspaceId}/marketplace?type=flow`;
  const activeTab: FlowCatalogTab = !marketplaceContext && searchParams.get("tab") === "nodes" ? "nodes" : "flows";
  const scopeFilter: CatalogScopeFilter =
    searchParams.get("scope") === "workspace_private" || searchParams.get("scope") === "public"
      ? (searchParams.get("scope") as CatalogScopeFilter)
      : "all";
  const viewMode: CatalogViewMode = searchParams.get("view") === "table" ? "table" : "cards";

  const detailHref = (name: string, editing = false, sourceWorkspaceId = workspaceId) => {
    const search = new URLSearchParams();
    if (editing) search.set("mode", "edit");
    if (sourceWorkspaceId && sourceWorkspaceId !== workspaceId) search.set("sourceWorkspaceId", sourceWorkspaceId);
    const prefix = marketplaceContext ? `/w/${workspaceId}/marketplace/flows` : `/w/${workspaceId}/flows`;
    return `${prefix}/${encodeURIComponent(name)}${search.size ? `?${search}` : ""}`;
  };
  const nodeDetailHref = (name: string, sourceWorkspaceId = workspaceId) => {
    const search = new URLSearchParams();
    if (sourceWorkspaceId && sourceWorkspaceId !== workspaceId) search.set("sourceWorkspaceId", sourceWorkspaceId);
    return `/w/${workspaceId}/worknodes/${encodeURIComponent(name)}${search.size ? `?${search}` : ""}`;
  };

  const identity = useCurrentIdentity();
  const canManage = hasWorkspacePermission(identity.data, workspaceId, "workflow.flow:write");

  const listSearch = new URLSearchParams(searchParams);
  for (const key of ["create", "method", "employeeTarget", "createdEmployee", "createdEmployeeRevision"]) listSearch.delete(key);
  const listHref = `${location.pathname}${listSearch.size ? `?${listSearch}` : ""}`;
  if (searchParams.get("create") === "1" && workspaceId) {
    if (activeTab === "nodes") {
      return (
        <WorkNodeCreatePage
          workspaceId={workspaceId}
          returnHref={listHref}
          detailHref={(name) => nodeDetailHref(name)}
        />
      );
    }
    return (
      <FlowCreatePage
        key={workspaceId}
        workspaceId={workspaceId}
        returnHref={listHref}
        detailHref={(name) => detailHref(name, true)}
        marketplaceContext={marketplaceContext}
      />
    );
  }

  const updateCatalogParam = (patch: Record<string, string | undefined>) => {
    setSearchParams((current) => {
      const next = new URLSearchParams(current);
      for (const [key, value] of Object.entries(patch)) {
        if (value) next.set(key, value);
        else next.delete(key);
      }
      return next;
    }, { replace: true });
  };

  const openCreate = () => {
    listSearch.set("create", "1");
    navigate(`${location.pathname}?${listSearch}`);
  };

  return (
    <PageFrame column={marketplaceContext ? "settings" : undefined}>
      <PageHeader
        breadcrumb={marketplaceContext && <>{t("product.marketplace")} <span aria-hidden="true">/</span> {t("workflow.interface.flowTemplate")}</>}
        title={marketplaceContext ? t("workflow.interface.flowTemplate") : t("resourceLifecycle.taskFlow")}
        description={
          marketplaceContext
            ? t("workflow.flowsPage.flowTemplatesAvailableToFreezeAndExecute")
            : activeTab === "nodes"
              ? t("resourceLifecycle.nodeDescription")
              : t("resourceLifecycle.flowDescription")
        }
        actions={
          <>
            {marketplaceContext && (
              <Button asChild variant="outline">
                <Link to={marketplaceHref}>
                  <ArrowLeft size={15} />
                  {t("workflow.flowsPage.backToMarketplace")}
                </Link>
              </Button>
            )}
            <ActionGuard mode="hide" allowed={canManage}>
              <Button onClick={openCreate}>
                <Plus size={16} />
                {activeTab === "nodes" ? t("workflow.worknodesPage.newWorknode") : t("workflow.flowsPage.newFlowTemplate")}
              </Button>
            </ActionGuard>
          </>
        }
      />

      {!marketplaceContext && (
        <Tabs
          value={activeTab}
          onValueChange={(value) => updateCatalogParam({ tab: value === "nodes" ? "nodes" : undefined })}
        >
          <TabsList variant="underline" className="w-full justify-start" aria-label={t("resourceLifecycle.taskFlow")}>
            <TabsTrigger variant="underline" value="flows">{t("resourceLifecycle.flowOrchestrationTab")}</TabsTrigger>
            <TabsTrigger variant="underline" value="nodes">
              {t("resourceLifecycle.reusableNodesTab")} · {t("resourceLifecycle.taskNode")}
            </TabsTrigger>
          </TabsList>
        </Tabs>
      )}

      {activeTab === "nodes" ? (
        <WorkNodeCatalogSection
          workspaceId={workspaceId}
          marketplaceContext={false}
          detailHref={nodeDetailHref}
          scopeFilter={scopeFilter}
          viewMode={viewMode}
          onScopeFilterChange={(scope) => updateCatalogParam({ scope: scope === "all" ? undefined : scope })}
          onViewModeChange={(view) => updateCatalogParam({ view: view === "table" ? "table" : undefined })}
        />
      ) : (
        <FlowCatalogSection
          workspaceId={workspaceId}
          marketplaceContext={marketplaceContext}
          detailHref={detailHref}
          scopeFilter={scopeFilter}
          viewMode={viewMode}
          onScopeFilterChange={(scope) => updateCatalogParam({ scope: scope === "all" ? undefined : scope })}
          onViewModeChange={(view) => updateCatalogParam({ view: view === "table" ? "table" : undefined })}
        />
      )}
    </PageFrame>
  );
}

export function FlowDetailPage({ context }: { context?: FlowPageContext }) {
  const { t } = useI18n();
  const { workspaceId, flowId } = useParams();
  const [searchParams, setSearchParams] = useSearchParams();
  const marketplaceContext = context === "marketplace" || (context === undefined && searchParams.get("from") === "marketplace");
  const returnHref = marketplaceContext ? `/w/${workspaceId}/marketplace?type=flow` : `/w/${workspaceId}/flows`;
  const identity = useCurrentIdentity();
  const sourceWorkspaceId = searchParams.get("sourceWorkspaceId");
  const registryFlow = useQuery({
    queryKey: ["flow", workspaceId, flowId, sourceWorkspaceId],
    queryFn: async () => {
      const candidates = (await listFlowDefinitions(workspaceId!)).filter((item) => item.name === flowId);
      if (sourceWorkspaceId) return candidates.find((item) => (item.workspaceId || workspaceId) === sourceWorkspaceId) ?? null;
      const local = candidates.find((item) => !item.workspaceId || item.workspaceId === workspaceId);
      if (local) return local;
      const shared = candidates.filter((item) => item.scope === "public");
      if (shared.length > 1) throw Object.assign(new Error("Multiple public Flows have this name"), { code: "workflow.flow.ambiguous" });
      return shared[0] ?? null;
    },
    enabled: Boolean(workspaceId && flowId && flowId !== "new"),
    retry: false,
  });
  const canManage = hasWorkspacePermission(identity.data, registryFlow.data?.workspaceId || workspaceId, "workflow.flow:write");
  const editing = canManage && searchParams.get("mode") === "edit";

  if (flowId === "new" && workspaceId) {
    return (
      <Navigate
        replace
        to={
          marketplaceContext
            ? `/w/${encodeURIComponent(workspaceId)}/marketplace?create=flow`
            : `/w/${encodeURIComponent(workspaceId)}/flows?create=1`
        }
      />
    );
  }

  if (registryFlow.data) {
    return (
      <RegistryFlowDetail
        workspaceId={workspaceId!}
        definition={registryFlow.data}
        canManage={canManage}
        editing={editing}
        marketplaceContext={marketplaceContext}
        returnHref={returnHref}
        onCancel={() =>
          setSearchParams((previous) => {
            const next = new URLSearchParams(previous);
            next.delete("mode");
            return next;
          })
        }
        onSaved={() => registryFlow.refetch()}
      />
    );
  }
  if (registryFlow.isLoading) {
    return (
      <PageFrame column={marketplaceContext ? "settings" : undefined}>
        <PageState kind="loading" title={t("workflow.flowsPage.loadingFlow")} />
      </PageFrame>
    );
  }
  if (registryFlow.error && "code" in registryFlow.error && registryFlow.error.code === "workflow.flow.ambiguous") {
    return (
      <PageFrame column={marketplaceContext ? "settings" : undefined}>
        <PageState
          kind="error"
          title={t("template.lifecycle.ambiguousSource")}
          action={<Button asChild variant="outline"><Link to={returnHref}>{t("workflow.flowsPage.backToFlows")}</Link></Button>}
        />
      </PageFrame>
    );
  }
  return (
    <PageFrame column={marketplaceContext ? "settings" : undefined}>
      <PageHeader back={{ label: t("workflow.flowsPage.backToFlows"), to: returnHref }} title={t("workflow.flowsPage.flowNotFound")} />
      <PageState kind="empty" title={t("workflow.flowsPage.itMayHaveBeenRemovedByThe")} />
    </PageFrame>
  );
}

function RegistryFlowDetail({
  workspaceId,
  definition,
  canManage,
  editing,
  marketplaceContext,
  returnHref,
  onCancel,
  onSaved,
}: {
  workspaceId: string;
  definition: FlowDefinitionView;
  canManage: boolean;
  editing: boolean;
  marketplaceContext: boolean;
  returnHref: string;
  onCancel: () => void;
  onSaved: () => Promise<unknown>;
}) {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  const resolveActor = useWorkspaceActorResolver(workspaceId, identity.data);
  const location = useLocation();
  const missingDependencies = (location.state as { flowImport?: { missingDependencies?: string[] } } | null)?.flowImport?.missingDependencies;
  const [detailSearch] = useSearchParams();
  const editSearch = new URLSearchParams({ mode: "edit" });
  const sourceWorkspaceId = detailSearch.get("sourceWorkspaceId");
  if (sourceWorkspaceId) editSearch.set("sourceWorkspaceId", sourceWorkspaceId);
  const [yaml, setYAML] = useAuthoringDraft(workspaceId, `flow:${definition.name}:${editing}`, () => (editing ? flowDraftYAML(definition) : flowDefinitionYAML(definition)));
  const [notice, setNotice] = useState<WorkflowFeedback>();
  const [saving, setSaving] = useState(false);
  const [scope, setScope] = useState<"workspace_private" | "public">(definition.scope === "public" ? "public" : "workspace_private");
  const serverYAML = useRef(yaml);
  const submittedYAML = useRef<string | undefined>(undefined);
  const editingRef = useRef(editing);
  const savingRef = useRef(false);
  const latest = selectedFlowRelease(definition);
  const displayVersion = displayReleaseVersion(latest?.version);
  const showDraftBadge = hasUnpublishedFlowDraft(definition);
  const spec = definition.draft?.spec ?? latest?.spec;
  const activeScope = editing ? scope : definition.scope === "public" ? "public" : "workspace_private";

  useEffect(() => {
    const next = editing ? flowDraftYAML(definition) : flowDefinitionYAML(definition);
    const modeChanged = editingRef.current !== editing;
    const previous = serverYAML.current;
    setYAML((current) => (modeChanged || current === previous || current === submittedYAML.current ? next : current));
    serverYAML.current = next;
    editingRef.current = editing;
  }, [definition, editing]);

  const saveDraft = async () => {
    if (savingRef.current) return false;
    savingRef.current = true;
    submittedYAML.current = yaml;
    setSaving(true);
    setNotice(undefined);
    try {
      await importFlowArtifact(definition.workspaceId || workspaceId, yaml, definition.draft?.revision ?? 0, {
        expectedName: definition.name,
        scope,
      });
      await onSaved();
      return true;
    } catch (reason) {
      setNotice(workflowFailure(reason, "workflow.flowsPage.unableToSaveFlowDraft"));
      return false;
    } finally {
      savingRef.current = false;
      setSaving(false);
    }
  };

  return (
    <PageFrame
      column={marketplaceContext ? "settings" : undefined}
      variant="workbench"
      className="overflow-hidden pb-5"
    >
      <PageHeader
        back={{ label: t("cowork.agentCoworkPage.backToList"), to: returnHref }}
        title={<span className="break-words">{spec?.title ?? definition.name}</span>}
        description={spec?.description ?? t("workflow.detail.workspacePrivateFlow")}
        meta={
          <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5">
            <span>
              {marketplaceContext ? t("workflow.detail.marketplaceFlowTemplates") : t("workflow.detail.flowTemplate")} / {definition.name}
            </span>
            <Badge tone={activeScope === "public" ? "info" : "default"}>
              {t(activeScope === "public" ? "template.lifecycle.public" : "template.lifecycle.workspace")}
            </Badge>
            {displayVersion && <Badge tone="muted">{t("taskQueue.version", { version: displayVersion })}</Badge>}
            {showDraftBadge && <Badge tone="warning">{t("workflow.flowsPage.draft")}</Badge>}
            <ResourceAudit
              variant="inline"
              createdBy={resolveActor(definition.createdBy)}
              createdAt={definition.createdAt}
              updatedBy={resolveActor(definition.updatedBy)}
              updatedAt={definition.updatedAt}
            />
          </div>
        }
        actions={
          editing ? (
            <>
              <SelectControl
                width="auto"
                placeholder={t("template.lifecycle.scope")}
                ariaLabel={t("template.lifecycle.scope")}
                value={scope}
                options={[
                  { value: "workspace_private", label: t("template.lifecycle.workspace") },
                  { value: "public", label: t("template.lifecycle.public") },
                ]}
                onChange={(value) => setScope(value as "workspace_private" | "public")}
              />
              <Button variant="outline" onClick={onCancel}>{t("workflow.flowsPage.cancelEditing")}</Button>
              <Button disabled={saving} onClick={() => void saveDraft()}>
                <Pencil size={14} />
                {saving ? t("workflow.flowsPage.saving") : t("template.lifecycle.save")}
              </Button>
            </>
          ) : (
            <>
              {!marketplaceContext && latest && (
                <Button asChild>
                  <Link
                    to={`/w/${encodeURIComponent(workspaceId)}/tasks/new?flowId=${encodeURIComponent(definition.name)}`}
                    state={taskFlowSelectionState(workspaceId, definition.name)}
                  >
                    <Play className="size-3.5" aria-hidden="true" />
                    {t("resourceLifecycle.runTask")}
                  </Link>
                </Button>
              )}
              {canManage && (
                <Button asChild variant="outline">
                  <Link to={`?${editSearch}`}>
                    <Pencil size={14} />
                    {t("environment.environmentManagementPage.edit")}
                  </Link>
                </Button>
              )}
            </>
          )
        }
      />

      {!!missingDependencies?.length && (
        <div className={noticeClass} role="status">
          {t("template.lifecycle.importedMissing", { name: definition.name, dependencies: missingDependencies.join("、") })}
        </div>
      )}
      {notice && (
        <div className={noticeClass} role="status">
          <CheckCircle2 className="shrink-0" size={14} />
          {formatWorkflowFeedback(t, notice)}
        </div>
      )}
      <FlowDesignWorkbench
        workspaceId={workspaceId}
        definition={definition}
        editable={editing}
        yaml={yaml}
        onYAMLChange={setYAML}
        onSave={saveDraft}
        saving={saving}
        onReload={onSaved}
      />
    </PageFrame>
  );
}
