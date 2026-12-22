import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, Box, Check, Pencil, Plus, Trash2, X } from "lucide-react";
import { Link, Navigate, useLocation, useNavigate, useParams } from "react-router-dom";
import { parseDocument } from "yaml";
import { useRegisterAgentDesignBinding } from "../components/agent-page-context";
import { PageFrame, PageHeader, PageState } from "../components/product/page";
import { ResourceAudit } from "../components/resource-audit";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import { WorkNodeCatalogSection } from "../components/worknode-catalog-section";
import { WorkNodeReferencingFlowsPanel, WorkNodeReleasesPanel } from "../components/worknode-detail-tabs";
import { WorkNodeContractStrip, WorkNodeDefinitionSplit } from "../components/worknode-detail-workbench";
import type { FlowReturnContext } from "../components/worknode-reference-details";
import { ActionGuard } from "../components/permission-guard";
import { canDeleteWorkspaceResource } from "../lib/access";
import { hasWorkspacePermission } from "../lib/permissions";
import {
  applyWorkNodeDesignChanges,
  deleteWorkNode,
  importWorkNodeArtifact,
  listAgentRuntimeCatalog,
  listAvailableModels,
  listCapabilities,
  listFlowDefinitions,
  listWorkNodeDefinitions,
  saveWorkNodeDraft,
  type WorkNodeDesignOperation,
} from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { formatWorkflowFeedback, workflowFailure, workflowMessage, type WorkflowFeedback } from "../lib/i18n/workflow-feedback";
import { createRequestId } from "../lib/request-id";
import type { WorkNodeDefinition } from "../lib/types";
import { useAuthoringDraft } from "../lib/use-authoring-draft";
import { displayReleaseVersion, useWorkspaceActorResolver } from "../lib/workflow-resource-display";
import { findWorkNodeFlowReferences } from "../lib/worknode-flow-references";
import { workNodeRecordFromRPC, workNodeRecordYAML, type WorkNodeRecord } from "../lib/worknode-records";
import { WorkNodeCreatePage } from "./worknode-create-page";
import { editableValues, specFromValues, worknodeAgentValid, type WorkNodeValues } from "./worknode-definition-form";

type DetailTab = "definition" | "flows" | "releases";
type YamlPaneMode = "preview" | "source";
export type WorkNodePageContext = "workflow" | "marketplace";

export function WorkNodesPage({ context }: { context?: WorkNodePageContext }) {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const location = useLocation();
  const navigate = useNavigate();
  const search = new URLSearchParams(location.search);
  const marketplaceContext = context === "marketplace" || (context === undefined && search.get("from") === "marketplace");
  const marketplaceHref = `/w/${workspaceId}/marketplace?type=worknode`;
  const detailHref = (name: string, sourceWorkspaceId = workspaceId) =>
    `${marketplaceContext ? `/w/${workspaceId}/marketplace/worknodes` : `/w/${workspaceId}/worknodes`}/${encodeURIComponent(name)}${sourceWorkspaceId !== workspaceId ? `?${new URLSearchParams({ sourceWorkspaceId })}` : ""}`;

  const identity = useCurrentIdentity();
  const canManage = hasWorkspacePermission(identity.data, workspaceId, "workflow.flow:write");

  if (search.get("create") === "1") {
    return (
      <WorkNodeCreatePage
        workspaceId={workspaceId}
        returnHref={marketplaceContext ? marketplaceHref : `/w/${workspaceId}/flows?tab=nodes`}
        detailHref={detailHref}
      />
    );
  }

  if (!marketplaceContext) {
    const redirectParams = new URLSearchParams();
    redirectParams.set("tab", "nodes");
    const scope = search.get("scope");
    if (scope === "workspace_private" || scope === "public") redirectParams.set("scope", scope);
    if (search.get("view") === "table") redirectParams.set("view", "table");
    return <Navigate replace to={`/w/${workspaceId}/flows?${redirectParams}`} />;
  }

  return (
    <PageFrame column={marketplaceContext ? "settings" : undefined}>
      <PageHeader
        breadcrumb={<>{t("product.marketplace")} <span aria-hidden="true">/</span> WorkNode</>}
        title="WorkNode"
        description={t("workflow.worknodesPage.worknodesAvailableForFlowCompositionAndTask")}
        actions={
          <>
            <Button asChild variant="outline">
              <Link to={marketplaceHref}>
                <ArrowLeft size={15} />
                {t("workflow.flowsPage.backToMarketplace")}
              </Link>
            </Button>
            <ActionGuard mode="hide" allowed={canManage}>
              <Button
                onClick={() => {
                  const nextSearch = new URLSearchParams(location.search);
                  nextSearch.delete("method");
                  nextSearch.set("create", "1");
                  navigate(`${location.pathname}?${nextSearch}`);
                }}
              >
                <Plus size={16} />
                {t("workflow.worknodesPage.newWorknode")}
              </Button>
            </ActionGuard>
          </>
        }
      />
      <WorkNodeCatalogSection
        workspaceId={workspaceId}
        marketplaceContext
        detailHref={detailHref}
      />
    </PageFrame>
  );
}

export function WorkNodesDetailPage({ context }: { context?: WorkNodePageContext }) {
  const { t, locale } = useI18n();
  const { workspaceId = "", worknodeName = "" } = useParams();
  const location = useLocation();
  const navigate = useNavigate();
  const queryParams = new URLSearchParams(location.search);
  const marketplaceContext = context === "marketplace" || (context === undefined && queryParams.get("from") === "marketplace");
  const returnHref = marketplaceContext ? `/w/${workspaceId}/marketplace?type=worknode` : `/w/${workspaceId}/flows?tab=nodes`;
  const editIntentHandledRef = useRef(false);
  const currentWorkspaceRef = useRef(workspaceId);
  currentWorkspaceRef.current = workspaceId;

  const rawFlowReturn = (location.state as { flowReturn?: FlowReturnContext } | null)?.flowReturn;
  const flowReturn =
    rawFlowReturn &&
    rawFlowReturn.workspaceId === workspaceId &&
    rawFlowReturn.href.startsWith(`/w/${workspaceId}/`)
      ? rawFlowReturn
      : undefined;

  const identity = useCurrentIdentity();
  const resolveActor = useWorkspaceActorResolver(workspaceId, identity.data);
  const sourceWorkspaceId = queryParams.get("sourceWorkspaceId");
  const isNewAlias = worknodeName === "new";
  const worknodeQuery = useQuery({
    queryKey: ["worknode-definitions", workspaceId],
    queryFn: () => listWorkNodeDefinitions(workspaceId),
    enabled: Boolean(workspaceId && !isNewAlias),
  });
  const flowsQuery = useQuery({
    queryKey: ["flows", workspaceId],
    queryFn: () => listFlowDefinitions(workspaceId),
    enabled: Boolean(workspaceId && !isNewAlias),
    retry: false,
  });
  const skillQuery = useQuery({
    queryKey: ["capabilities", workspaceId, "skill", "worknodes"],
    queryFn: () => listCapabilities({ workspaceId, kind: "skill" }),
    enabled: Boolean(workspaceId && !isNewAlias),
  });
  const mcpQuery = useQuery({
    queryKey: ["capabilities", workspaceId, "mcp", "worknodes"],
    queryFn: () => listCapabilities({ workspaceId, kind: "mcp" }),
    enabled: Boolean(workspaceId && !isNewAlias),
  });
  const modelQuery = useQuery({
    queryKey: ["available-models", workspaceId, "worknodes"],
    queryFn: () => listAvailableModels(workspaceId),
    enabled: Boolean(workspaceId && !isNewAlias),
  });
  const runtimeQuery = useQuery({
    queryKey: ["agent-runtime-catalog", workspaceId],
    queryFn: () => listAgentRuntimeCatalog(workspaceId),
    enabled: Boolean(workspaceId && !isNewAlias),
  });

  const initialTab = (search: string): DetailTab => {
    const param = new URLSearchParams(search).get("tab");
    if (param === "flows") return "flows";
    if (param === "releases") return "releases";
    return "definition";
  };

  const [registry, setRegistry] = useAuthoringDraft<WorkNodeRecord[]>(workspaceId, `worknode:${worknodeName}`, () => []);
  const [registryWorkspace, setRegistryWorkspace] = useState("");
  const [selectedID, setSelectedID] = useState("");
  const [tab, setTab] = useState<DetailTab>(() => initialTab(location.search));
  const [yamlMode, setYamlMode] = useState<YamlPaneMode>("preview");
  const [editing, setEditing] = useState(false);
  const [notice, setNotice] = useState<WorkflowFeedback>();
  const imported = (location.state as { worknodeImport?: { suggestedVersion: string; missingDependencies: string[] } } | null)?.worknodeImport;
  const [operationError, setOperationError] = useState<WorkflowFeedback>();
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [sourceYAML, setSourceYAML] = useState("");
  const [pendingAgentChange, setPendingAgentChange] = useState<{ operations: WorkNodeDesignOperation[]; baseRevision: number; risk?: "low" | "high" }>();

  useEffect(() => { setTab(initialTab(location.search)); }, [location.search]);

  useEffect(() => {
    editIntentHandledRef.current = false;
    setRegistryWorkspace("");
    setSelectedID("");
    setOperationError(undefined);
    setYamlMode("preview");
  }, [worknodeName, workspaceId]);

  useEffect(() => {
    if (!worknodeQuery.data) return;
    const loaded = worknodeQuery.data.map((definition) => workNodeRecordFromRPC(definition, locale, workspaceId));
    setRegistry((current) =>
      loaded.map((item) => {
        const prior = current.find((entry) => entry.id === item.id);
        return prior?.draft && prior.draftRevision === item.draftRevision ? { ...item, draft: prior.draft } : item;
      }),
    );
    setRegistryWorkspace(workspaceId);
    const candidates = loaded.filter((item) => item.name === worknodeName);
    const requested = sourceWorkspaceId
      ? candidates.find((item) => item.workspaceId === sourceWorkspaceId)
      : candidates.find((item) => item.workspaceId === workspaceId) ?? (candidates.length === 1 ? candidates[0] : undefined);
    setSelectedID(requested?.id ?? "");
    const modeEdit = new URLSearchParams(location.search).get("mode") === "edit";
    setEditing(Boolean(requested && (requested.hasUnpublishedDraft || (modeEdit && hasWorkspacePermission(identity.data, requested.workspaceId, "workflow.flow:write")))));
  }, [worknodeName, worknodeQuery.data, workspaceId, sourceWorkspaceId, locale]);

  useEffect(() => {
    if (!notice) return;
    const timer = window.setTimeout(() => setNotice(undefined), 2600);
    return () => window.clearTimeout(timer);
  }, [notice]);

  const visibleRegistry = registryWorkspace === workspaceId ? registry : ([] as WorkNodeRecord[]);
  const selected = visibleRegistry.find((item) => item.id === selectedID);
  const canManage = Boolean(selected) && hasWorkspacePermission(identity.data, selected?.workspaceId, "workflow.flow:write");
  const canDelete = Boolean(selected) && canDeleteWorkspaceResource(identity.data, selected?.workspaceId, selected?.createdBy);
  const ambiguousSource = !sourceWorkspaceId && !selected && visibleRegistry.filter((item) => item.name === worknodeName && item.scope === "public").length > 1;
  const viewingDraft = editing;
  const release = selected?.releases.find((item) => item.version === selected.latest) ?? selected?.releases[0];
  const displayVersion = displayReleaseVersion(release?.version);
  const values = selected?.draft ?? release;
  const previewYAML = useMemo(
    () => (selected && values ? workNodeRecordYAML(selected.name, values, selected.scope) : ""),
    [selected, values],
  );

  useEffect(() => {
    if (!selected || !values) return;
    setSourceYAML(workNodeRecordYAML(selected.name, values));
  }, [release?.version, selected?.id, viewingDraft]);

  const referencingFlows = useMemo(
    () =>
      selected
        ? findWorkNodeFlowReferences(
            flowsQuery.data ?? [],
            { workspaceId, name: selected.name, sourceWorkspaceId: selected.workspaceId },
            worknodeQuery.data ?? [],
          )
        : [],
    [flowsQuery.data, selected, worknodeQuery.data, workspaceId],
  );

  const updateDraft = (patch: Partial<WorkNodeValues>) => {
    if (!canManage || !selected?.draft) return;
    const { name: _immutableName, ...mutablePatch } = patch;
    setRegistry((current) =>
      current.map((record) =>
        record.id === selected.id ? { ...record, draft: { ...record.draft!, ...mutablePatch } } : record,
      ),
    );
  };

  const replaceDefinition = (definition: WorkNodeDefinition, responseWorkspace: string) => {
    const replacement = workNodeRecordFromRPC(definition, locale, selected?.workspaceId || workspaceId);
    if (responseWorkspace !== currentWorkspaceRef.current) return replacement;
    setRegistry((current) =>
      current.some((record) => record.id === replacement.id)
        ? current.map((record) => (record.id === replacement.id ? replacement : record))
        : [replacement, ...current],
    );
    setSelectedID(replacement.id);
    return replacement;
  };

  useRegisterAgentDesignBinding(
    canManage && viewingDraft && selected?.draft
      ? {
          assetKind: "worknode",
          assetName: selected.name,
          baseRevision: selected.draftRevision,
          onApplied: async () => {
            const refreshed = await worknodeQuery.refetch();
            const definition = refreshed.data?.find((item) => item.name === selected.name && (item.workspaceId || workspaceId) === selected.workspaceId);
            if (definition) replaceDefinition(definition, workspaceId);
            setNotice(workflowMessage("workflow.flowDesignWorkbench.assistantChangeSetAppliedTheEditorIs"));
          },
          onPending: (event) => {
            const operations = (event.operations ?? []) as WorkNodeDesignOperation[];
            if (operations.length && event.baseRevision) {
              setPendingAgentChange({ operations, baseRevision: event.baseRevision, risk: event.risk });
            }
          },
        }
      : undefined,
  );

  const runOperation = async (operation: () => Promise<void>) => {
    setOperationError(undefined);
    try {
      await operation();
    } catch (error) {
      setOperationError(workflowFailure(error, "workflow.worknodesPage.worknodeRegistryOperationFailed"));
    }
  };

  const createDraft = () => {
    if (!selected || !values) return;
    setRegistry((current) =>
      current.map((record) =>
        record.id === selected.id
          ? { ...record, draft: editableValues(values, modelQuery.data ?? [], runtimeQuery.data ?? []) }
          : record,
      ),
    );
    setEditing(true);
    setTab("definition");
  };

  useEffect(() => {
    if (!canManage || !selected || !values || editIntentHandledRef.current || new URLSearchParams(location.search).get("mode") !== "edit") return;
    editIntentHandledRef.current = true;
    createDraft();
    const nextSearch = new URLSearchParams(location.search);
    nextSearch.delete("mode");
    navigate(`${location.pathname}${nextSearch.size ? `?${nextSearch}` : ""}`, { replace: true });
  }, [canManage, selected, values, location.pathname, location.search, navigate]);

  const saveDraft = () =>
    void runOperation(async () => {
      if (!selected?.draft) return;
      const definition = await saveWorkNodeDraft({
        workspaceId: selected.workspaceId,
        name: selected.name,
        expectedRevision: selected.draftRevision,
        scope: selected.scope,
        spec: specFromValues(selected.draft),
      });
      replaceDefinition(definition, workspaceId);
      setNotice(workflowMessage("template.lifecycle.saved"));
    });

  const saveSourceDraft = () =>
    void runOperation(async () => {
      if (!selected?.draft) return;
      const document = parseDocument(sourceYAML);
      if (document.errors.length) throw document.errors[0];
      if (document.getIn(["metadata", "name"]) !== selected.name) {
        setOperationError(workflowMessage("workflow.worknodesPage.sourceNameMismatch", { value1: selected.name }));
        return;
      }
      const result = await importWorkNodeArtifact(selected.workspaceId, sourceYAML, selected.draftRevision, { scope: selected.scope });
      replaceDefinition(result.definition, workspaceId);
      setNotice(workflowMessage("template.lifecycle.saved"));
    });

  const confirmAgentChanges = () =>
    void runOperation(async () => {
      if (!selected?.draft || !pendingAgentChange?.operations.length) return;
      const result = await applyWorkNodeDesignChanges({
        workspaceId: selected.workspaceId,
        name: selected.name,
        baseRevision: pendingAgentChange.baseRevision,
        idempotencyKey: createRequestId(),
        confirmHighRisk: true,
        operations: pendingAgentChange.operations,
      });
      replaceDefinition(result.definition, workspaceId);
      setPendingAgentChange(undefined);
      setNotice(result.auditSummary || t("workflow.worknodesPage.assistantWorknodeChangeSetApplied"));
    });

  const deleteDefinition = async () => {
    if (!selected || deleting) return;
    setDeleting(true);
    setOperationError(undefined);
    try {
      await deleteWorkNode({
        workspaceId: selected.workspaceId,
        name: selected.name,
        expectedDraftRevision: selected.draftRevision,
        expectedTagRevision: selected.tagRevision,
      });
      if (workspaceId === currentWorkspaceRef.current) {
        navigate(returnHref);
      }
    } catch (error) {
      setOperationError(workflowFailure(error, "workflow.worknodesPage.unableToDeleteWorknode"));
    } finally {
      setDeleting(false);
    }
  };

  const draftValid = Boolean(
    selected?.draft &&
      selected.draft.title.trim() &&
      /^[a-z][a-z0-9-]*$/.test(selected.draft.name) &&
      worknodeAgentValid(selected.draft, modelQuery.data ?? [], runtimeQuery.data ?? []),
  );

  if (isNewAlias && workspaceId) {
    return (
      <Navigate
        replace
        to={
          marketplaceContext
            ? `/w/${encodeURIComponent(workspaceId)}/marketplace?create=worknode`
            : `/w/${encodeURIComponent(workspaceId)}/flows?tab=nodes&create=1`
        }
      />
    );
  }

  if (!worknodeQuery.isLoading && !selected) {
    return (
      <PageFrame column={marketplaceContext ? "settings" : undefined}>
        <PageHeader
          back={{ label: t("workflow.worknodesPage.backToWorknodeLibrary"), to: returnHref }}
          title={t("workflow.worknodesPage.worknodeNotFound")}
        />
        <PageState
          kind={ambiguousSource ? "error" : "empty"}
          title={t(ambiguousSource ? "template.lifecycle.ambiguousSource" : "workflow.worknodesPage.itMayHaveBeenDeletedOrUnavailable")}
        />
      </PageFrame>
    );
  }

  return (
    <PageFrame
      column={marketplaceContext ? "settings" : undefined}
      variant="workbench"
      className="overflow-hidden"
    >
      <PageHeader
        back={{ label: t("cowork.agentCoworkPage.backToList"), to: returnHref }}
        title={<span className="truncate">{values?.title ?? worknodeName}</span>}
        meta={
          <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5">
            {flowReturn && (
              <Link
                to={flowReturn.href}
                className="inline-flex items-center gap-1 font-medium text-console-action hover:underline"
              >
                <ArrowLeft className="size-3" aria-hidden="true" />
                {t("resourceLifecycle.returnToFlowNamed", { title: flowReturn.flowTitle })}
              </Link>
            )}
            <span>
              {marketplaceContext ? t("workflow.detail.marketplaceWorknode") : t("workflow.detail.worknodeLibrary")} / {worknodeName}
            </span>
            {selected && (
              <>
                <Badge tone={selected.scope === "public" ? "info" : "default"}>
                  {t(selected.scope === "public" ? "template.lifecycle.public" : "template.lifecycle.workspace")}
                </Badge>
                {displayVersion && <Badge tone="muted">{t("taskQueue.version", { version: displayVersion })}</Badge>}
                {selected.hasUnpublishedDraft && <Badge tone="warning">{t("workflow.flowsPage.draft")}</Badge>}
              </>
            )}
            <ResourceAudit
              variant="inline"
              createdBy={resolveActor(selected?.createdBy)}
              createdAt={selected?.createdAt}
              updatedBy={resolveActor(selected?.updatedBy)}
              updatedAt={selected?.updatedAt}
            />
          </div>
        }
        actions={
          canManage && selected && values ? (
            <>
              {viewingDraft ? (
                <>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      const nextSearch = new URLSearchParams(location.search);
                      if (nextSearch.has("mode")) {
                        nextSearch.delete("mode");
                        navigate(`${location.pathname}${nextSearch.size ? `?${nextSearch}` : ""}`, { replace: true });
                      }
                      setEditing(false);
                      setYamlMode("preview");
                      void worknodeQuery.refetch();
                    }}
                  >
                    {t("common.cancel")}
                  </Button>
                  <Button
                    size="sm"
                    disabled={tab === "definition" && yamlMode === "preview" && !draftValid}
                    onClick={yamlMode === "source" ? saveSourceDraft : saveDraft}
                  >
                    {t("template.lifecycle.save")}
                  </Button>
                </>
              ) : (
                <Button variant="outline" size="sm" onClick={createDraft}>
                  <Pencil size={15} />
                  {t("environment.environmentManagementPage.edit")}
                </Button>
              )}
              {canDelete && (
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    setOperationError(undefined);
                    setDeleteOpen(true);
                  }}
                >
                  <Trash2 size={15} />
                  {t("cowork.agentCoworkPage.deleteWorknode")}
                </Button>
              )}
            </>
          ) : null
        }
      />

      {imported && (
        <p role="status" className="mb-2 text-xs text-muted-foreground">
          {t(imported.missingDependencies.length ? "template.lifecycle.importedMissing" : "template.lifecycle.imported", {
            name: worknodeName,
            dependencies: imported.missingDependencies.join("、"),
          })}
        </p>
      )}
      {notice && (
        <div className="mb-3 flex shrink-0 items-center gap-2 rounded-lg border border-success bg-success-soft px-3 py-2.5 text-xs text-success">
          <Check size={15} />
          {formatWorkflowFeedback(t, notice)}
        </div>
      )}
      {((operationError && !deleteOpen) || worknodeQuery.isError) && (
        <div role="alert" className="mb-3 flex shrink-0 items-center gap-2 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2.5 text-xs text-destructive">
          <X size={15} />
          {formatWorkflowFeedback(t, operationError) || t("workflow.worknodesPage.unableToLoadWorknodeRegistry")}
        </div>
      )}

      {selected && values && !viewingDraft && (
        <WorkNodeContractStrip
          workspaceId={workspaceId}
          values={values}
          referencingFlowCount={referencingFlows.length}
          onOpenFlows={() => setTab("flows")}
        />
      )}

      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        {selected && values ? (
          <Tabs value={tab} onValueChange={(value) => setTab(value as DetailTab)} className="flex min-h-0 min-w-0 flex-1 flex-col">
            <TabsList variant="underline" className="w-full shrink-0 justify-start" aria-label={t("workflow.worknodesPage.worknodeEditorView")}>
              <TabsTrigger variant="underline" value="definition">{t("resourceLifecycle.nodeDefinitionTab")}</TabsTrigger>
              <TabsTrigger variant="underline" value="flows">
                {t("resourceLifecycle.referencingFlowsTab")} ({referencingFlows.length})
              </TabsTrigger>
              <TabsTrigger variant="underline" value="releases">
                {t("resourceLifecycle.releasesTab")} ({selected.releases.length})
              </TabsTrigger>
            </TabsList>

            <TabsContent value="definition" className="flex min-h-0 min-w-0 flex-1 flex-col data-[state=inactive]:hidden">
              <WorkNodeDefinitionSplit
                workspaceId={workspaceId}
                name={selected.name}
                scope={selected.scope}
                values={values}
                draftValues={selected.draft}
                viewingDraft={viewingDraft}
                canManage={canManage}
                yamlMode={yamlMode}
                sourceYAML={sourceYAML}
                previewYAML={previewYAML}
                skills={skillQuery.data ?? []}
                mcpServers={mcpQuery.data ?? []}
                runtimes={runtimeQuery.data ?? []}
                models={modelQuery.data ?? []}
                capabilitiesLoading={skillQuery.isLoading || mcpQuery.isLoading}
                capabilitiesError={skillQuery.isError || mcpQuery.isError}
                onScopeChange={(nextScope) =>
                  setRegistry((current) =>
                    current.map((record) => (record.id === selected.id ? { ...record, scope: nextScope } : record)),
                  )
                }
                onDraftChange={updateDraft}
                onYamlModeChange={setYamlMode}
                onSourceYAMLChange={setSourceYAML}
              />
            </TabsContent>

            <TabsContent value="flows" className="flex min-h-0 min-w-0 flex-1 flex-col data-[state=inactive]:hidden">
              <WorkNodeReferencingFlowsPanel
                workspaceId={workspaceId}
                matches={referencingFlows}
                isLoading={flowsQuery.isLoading}
                isError={flowsQuery.isError}
                onRetry={() => void flowsQuery.refetch()}
              />
            </TabsContent>

            <TabsContent value="releases" className="flex min-h-0 min-w-0 flex-1 flex-col data-[state=inactive]:hidden">
              <WorkNodeReleasesPanel selected={selected} />
            </TabsContent>
          </Tabs>
        ) : (
          <aside className="flex min-h-80 flex-col items-center justify-center gap-3 p-6 text-center text-muted-foreground">
            <Box size={24} />
            <strong>{t("workflow.worknodesPage.createOrSelectAWorknode")}</strong>
          </aside>
        )}
      </div>

      {pendingAgentChange && (
        <Dialog
          open
          title={
            pendingAgentChange.risk === "low"
              ? t("workflow.worknodesPage.confirmAssistantWorknodeChanges")
              : t("workflow.worknodesPage.confirmHighRiskAssistantWorknodeChanges")
          }
          eyebrow={pendingAgentChange.risk === "low" ? "Confirmation required by mode" : "High-risk change"}
          onClose={() => setPendingAgentChange(undefined)}
          footer={
            <>
              <Button variant="ghost" onClick={() => setPendingAgentChange(undefined)}>
                {t("environment.environmentDetail.cancel")}
              </Button>
              <Button variant={pendingAgentChange.risk === "low" ? "default" : "destructive"} onClick={confirmAgentChanges}>
                {t("workflow.flowDesignWorkbench.confirmApplication")}
              </Button>
            </>
          }
        >
          <p className="m-0 text-sm leading-6 text-muted-foreground">
            {pendingAgentChange.risk === "low"
              ? t("workflow.flowDesignWorkbench.thisSessionRequiresConfirmationForEveryChange")
              : t("workflow.worknodesPage.changesToRuntimesModelsSkillsOrMcp")}{" "}
            {t("workflow.worknodesPage.theControlPlaneChecksConflictsAgainstThe")}
          </p>
        </Dialog>
      )}

      <Dialog
        open={deleteOpen && Boolean(selected)}
        title={t("workflow.worknodesPage.deleteWorknodeValue", { value1: selected?.name ?? "" })}
        closeDisabled={deleting}
        busy={deleting}
        onClose={() => setDeleteOpen(false)}
        footer={
          <>
            {operationError && (
              <Button
                variant="outline"
                disabled={deleting}
                onClick={async () => {
                  const result = await worknodeQuery.refetch();
                  if (result.isError) setOperationError(workflowFailure(result.error, "workflow.worknodesPage.unableToLoadWorknodeRegistryTryAgain"));
                  else {
                    setDeleteOpen(false);
                    setOperationError(undefined);
                  }
                }}
              >
                {t("workflow.flowsPage.refreshList")}
              </Button>
            )}
            <Button variant="ghost" disabled={deleting} onClick={() => setDeleteOpen(false)}>
              {t("environment.environmentDetail.cancel")}
            </Button>
            <Button variant="destructive" disabled={deleting} onClick={() => void deleteDefinition()}>
              <Trash2 size={15} />
              {deleting ? t("environment.environmentDetail.deleting") : t("environment.environmentDetail.confirmDelete")}
            </Button>
          </>
        }
      >
        {operationError && <p role="alert" className="mb-3 text-sm text-destructive">{formatWorkflowFeedback(t, operationError)}</p>}
        <p className="text-sm leading-relaxed text-muted-foreground">{t("template.lifecycle.deleteBody")}</p>
      </Dialog>
    </PageFrame>
  );
}
