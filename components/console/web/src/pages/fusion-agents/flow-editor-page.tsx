import { useHubSteps } from "../../components/fusion-agents/hub-agent-summary";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useLocation, useSearchParams } from "react-router-dom";
import { useAgentsHref } from "../../components/fusion-agents/primitives";
import { PageColumn, PageFrame, PageHeader } from "../../components/product/page";
import { QueryState } from "../../components/query-state";
import { useSettingsDraftNavigation } from "../../components/settings-draft-navigation";
import { Button } from "../../components/ui/button";
import { Empty, EmptyAvatar, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "../../components/ui/empty";
import { SelectControl } from "../../components/ui/select";
import { Skeleton } from "../../components/ui/skeleton";
import { useI18n } from "../../components/use-i18n";
import { useCapabilities, useEnvironments, useFusionAgentsApi } from "../../lib/fusion-agents/api-context";
import type { FlowDefinition, ManagedAgentReference, RunEnvironment } from "../../lib/fusion-agents/contract";
import { flowEnvironments } from "../../lib/fusion-agents/flow-rules";
import { useSaveEnvironment } from "../../lib/fusion-agents/mutations";
import { formatTranslatedError } from "../../lib/i18n-errors";
import { usePublishedManagedAgents } from "../../lib/autopilot/queries";
import { managedAutomationCreateHref } from "../../lib/autopilot/managed-agent-links";
import { FlowEditorWorkbench } from "./authoring/flow-editor-workbench";
import { AutomationCreationAssistant } from "./automation-creation-assistant";
import { editorSource, useDraft, type NewFlowCreationStage } from "./flow-draft";

function EditorSkeleton() { return <div className="grid gap-4" aria-hidden="true"><Skeleton className="h-8 w-48" /><Skeleton className="h-64" /></div>; }

/** 编辑与新建页：新建路由全程保存在客户端内存中，表单阶段可通过胶囊切换回 Assistant 对话引导。 */
export function FlowEditorPage({ isNew = false }: { isNew?: boolean }) {
  const { flowId = "" } = useParams();
  return <FlowEditorWorkspace key={isNew ? "new" : flowId} flowId={flowId} isNew={isNew} />;
}

function FlowEditorWorkspace({ flowId, isNew }: { flowId: string; isNew: boolean }) {
  const { t } = useI18n();
  const href = useAgentsHref();
  const api = useFusionAgentsApi();
  const { workspaceId = "" } = useParams();
  const {
    draft,
    isDirty,
    creationStage,
    setCreationStage,
    resetNewDraft,
    resetVersion,
    update,
    saveNow,
    saveDraftNow,
    discardLocalChanges,
    discardUnpublishedDraft,
    query,
    save,
  } = useDraft(flowId, { isNew, workspaceId });
  const navigate = useNavigate();
  const location = useLocation();
  const [creationParams, setCreationParams] = useSearchParams();
  const creating = isNew || creationParams.get("create") === "1";

  const { steps: sourceSteps, queries: hubQueries } = useHubSteps(draft?.steps ?? []);
  const versions = usePublishedManagedAgents(workspaceId, undefined, sourceSteps.some((step) => !!step.managedAgentRef));
  const steps = sourceSteps.map((step) => {
    if (!step.managedAgentRef || step.agentName) return step;
    const version = versions.data?.find((item) => item.agentId === step.managedAgentRef?.agentId && item.version === step.managedAgentRef.version);
    return version ? { ...step, agentName: version.name } : step;
  });
  const capabilitiesQuery = useCapabilities(steps.flatMap((step) => step.capabilities));
  const catalog = capabilitiesQuery.data ?? [];
  const environmentsQuery = useEnvironments(catalog);
  const targetWorkspaceId = isNew && api.sample && flowEnvironments(environmentsQuery.data ?? [], workspaceId).length === 0
    ? (environmentsQuery.data ?? []).find((e) => e.scope !== "platform" && e.workspaceId)?.workspaceId ?? workspaceId
    : draft?.workspaceId || workspaceId;
  const environments = flowEnvironments(environmentsQuery.data ?? [], targetWorkspaceId);
  const effectiveDraft = isNew && draft
    ? { ...draft, workspaceId: targetWorkspaceId }
    : draft;
  const env = environments.find((e) => e.id === effectiveDraft?.environmentId);
  const source = editorSource(isNew ? null : query, environmentsQuery, ...hubQueries, capabilitiesQuery);
  const envMissing = source.status === "success" && !!effectiveDraft && !env && (effectiveDraft.authoringVersion !== 2 || Boolean(effectiveDraft.environmentId));

  const receipt = location.state?.managedAgentCreation as
    | ({ flowId: string; nodeId: string; name?: string } & Partial<ManagedAgentReference>)
    | undefined;
  const returnedNode = receipt?.flowId === effectiveDraft?.id ? receipt?.nodeId : undefined;
  const hasNewDraftContent = Boolean(
    isDirty
    || effectiveDraft?.name.trim()
    || effectiveDraft?.steps.some((step) => step.task.trim() || step.managedAgentRef),
  );
  const effectiveStage: NewFlowCreationStage = !isNew
    ? "form"
    : creationParams.get("method") === "form" || returnedNode || hasNewDraftContent
      ? "form"
      : creationStage;

  const focusNameOnForm = useRef(false);
  const enterManualForm = useCallback(() => {
    focusNameOnForm.current = true;
    setCreationStage("form");
    setCreationParams((previous) => { const next = new URLSearchParams(previous); next.set("method", "form"); return next; }, { replace: true });
  }, [setCreationParams, setCreationStage]);
  const returnToAssistant = useCallback(() => {
    setCreationStage("assistant");
    setCreationParams((previous) => { const next = new URLSearchParams(previous); next.delete("method"); return next; }, { replace: true });
  }, [setCreationParams, setCreationStage]);
  const appliedFromAssistant = useCallback(() => {
    setCreationStage("form");
    setCreationParams((previous) => { const next = new URLSearchParams(previous); next.set("method", "form"); return next; }, { replace: true });
  }, [setCreationParams, setCreationStage]);

  const busySaving = save.status === "saving";
  const draftSaveAndLeaveRef = useRef({ effectiveDraft, steps, isNew, saveDraftNow, resetNewDraft });
  draftSaveAndLeaveRef.current = { effectiveDraft, steps, isNew, saveDraftNow, resetNewDraft };
  const draftNavigationCopy = useMemo(
    () => ({
      title: t("agents.flows.unsavedLeaveTitle"),
      description: t(isNew ? "agents.flows.unsavedLeaveBodyNew" : "agents.flows.unsavedLeaveBodyExisting"),
      leaveLabel: t("agents.flows.discardChangesAction"),
      saveAndLeaveLabel: t("agents.flows.saveAsDraftAndLeave"),
      onSaveAndLeave: async () => {
        const current = draftSaveAndLeaveRef.current;
        if (!current.effectiveDraft) return false;
        try {
          await current.saveDraftNow({ ...current.effectiveDraft, steps: current.steps });
          if (current.isNew) current.resetNewDraft();
          return true;
        } catch {
          return false;
        }
      },
    }),
    [isNew, t],
  );
  const { allowNavigation } = useSettingsDraftNavigation(
    isDirty,
    busySaving,
    draftNavigationCopy,
  );

  const createAgent = (nodeId: string) => {
    if (!effectiveDraft) return;
    allowNavigation(() => navigate(managedAutomationCreateHref(
      workspaceId,
      location.pathname + location.search,
      effectiveDraft.id,
      nodeId,
    )));
  };

  const [restoredNode, setRestoredNode] = useState<string>();
  const readReceipt = useRef<unknown>(null);
  useEffect(() => {
    if (!receipt || !effectiveDraft || !returnedNode || readReceipt.current === receipt) return;
    readReceipt.current = receipt;
    if (effectiveDraft.steps.some((step) => step.id === returnedNode)) {
      setRestoredNode(returnedNode);
      const { agentId, version } = receipt;
      if (effectiveDraft.authoringVersion === 2 && agentId && version && Number.isSafeInteger(version) && version > 0) {
        update({
          steps: effectiveDraft.steps.map((step) => step.id === returnedNode ? {
            ...step,
            managedAgentRef: { agentId, version },
            agentName: receipt.name,
          } : step),
        });
      }
    }
    allowNavigation(() => navigate(location.pathname + location.search, { replace: true, state: null }));
  }, [allowNavigation, effectiveDraft, location.pathname, location.search, navigate, receipt, returnedNode, update]);

  const handleCreatedSaved = useCallback((saved: FlowDefinition) => {
    if (!isNew) return;
    resetNewDraft();
    allowNavigation(() => navigate(href(`flows/${saved.id}`), { replace: true }));
  }, [allowNavigation, href, isNew, navigate, resetNewDraft]);

  const editor = effectiveDraft && !envMissing ? (
    <FlowEditorWorkbench
      key={`${effectiveDraft.id}:${resetVersion}`}
      flow={{ ...effectiveDraft, steps }}
      env={env}
      environments={environments}
      catalog={catalog}
      isNew={isNew}
      isDirty={isDirty}
      focusTitle={focusNameOnForm.current}
      onTitleFocused={() => { focusNameOnForm.current = false; }}
      update={update}
      saveNow={saveNow}
      saveDraftNow={saveDraftNow}
      discardLocalChanges={discardLocalChanges}
      discardUnpublishedDraft={discardUnpublishedDraft}
      onCreatedSaved={handleCreatedSaved}
      allowNavigation={allowNavigation}
      save={save}
      restoredNode={returnedNode ?? restoredNode}
      sample={Boolean(api.sample)}
      onCreate={createAgent}
    />
  ) : <EditorSkeleton />;

  const content = envMissing
    ? <EnvironmentMissing environments={environments} onChoose={(environmentId) => update({ environmentId })} />
    : <QueryState query={source} isEmpty={false} empty={{ title: t("agents.flows.loadFailed") }} skeleton={<EditorSkeleton />}>{editor}</QueryState>;

  const showFallbackHeader = effectiveStage === "form" && (!effectiveDraft || source.status === "error" || envMissing);
  const inAssistantStageOne = Boolean(effectiveDraft && creating && effectiveStage === "assistant");

  return (
    <PageFrame variant={inAssistantStageOne ? "workbench" : "catalog"} className={inAssistantStageOne ? "pb-6" : undefined}>
      <PageColumn className={inAssistantStageOne ? "flex min-h-0 flex-1 flex-col" : undefined}>
        {showFallbackHeader && <PageHeader back={{ label: t("agents.flows.productName"), to: href("flows") }} title={effectiveDraft?.name ?? ""} />}
        {effectiveDraft && creating ? (
          <AutomationCreationAssistant
            flow={effectiveDraft}
            disabled={save.status === "conflict"}
            stage={effectiveStage}
            backTo={href("flows")}
            onEnterManual={enterManualForm}
            onReturnToAssistant={isNew && !returnedNode && !hasNewDraftContent ? returnToAssistant : undefined}
            onApplied={appliedFromAssistant}
            update={update}
          >
            {content}
          </AutomationCreationAssistant>
        ) : content}
      </PageColumn>
    </PageFrame>
  );
}

/** 环境缺失或不属于流程工作区时，保留草稿并由用户明确选择可用环境或一键创建默认环境。 */
function EnvironmentMissing({ environments, onChoose }: { environments: RunEnvironment[]; onChoose: (environmentId: string) => void }) {
  const { t } = useI18n();
  const href = useAgentsHref();
  const queryClient = useQueryClient();
  const saveEnvironment = useSaveEnvironment(false);
  const [createError, setCreateError] = useState<unknown>(null);

  const createDefault = async () => {
    setCreateError(null);
    try {
      const created = await saveEnvironment.mutateAsync({
        id: null,
        input: {
          name: t("agents.flows.envMissing.defaultName"),
          description: t("agents.flows.envMissing.defaultDescription"),
          capabilities: [],
          variables: [],
          values: [],
          assetValues: [],
        },
      });
      await queryClient.invalidateQueries({ queryKey: ["fusion-agents"], predicate: ({ queryKey }) => queryKey[2] === "environments" });
      onChoose(created.id);
    } catch (error) {
      setCreateError(error);
    }
  };

  return (
    <Empty data-view="environmentMissing">
      <EmptyHeader>
        <EmptyAvatar state="idle" />
        <EmptyTitle>{t("agents.flows.envMissing.title")}</EmptyTitle>
        <EmptyDescription>{t(environments.length > 0 ? "agents.flows.envMissing.description" : "agents.flows.envMissing.descriptionNone")}</EmptyDescription>
      </EmptyHeader>
      <EmptyContent>
        {environments.length > 0 ? (
          <div className="w-56"><SelectControl ariaLabel={t("agents.flows.envMissing.choose")} value="" placeholder={t("agents.flows.envMissing.choose")} options={environments.map((e) => ({ value: e.id, label: e.name }))} onChange={onChoose} /></div>
        ) : (
          <Button size="sm" disabled={saveEnvironment.isPending} onClick={() => void createDefault()}>
            {t(saveEnvironment.isPending ? "agents.flows.envMissing.creatingDefault" : "agents.flows.envMissing.createDefault")}
          </Button>
        )}
        {Boolean(createError) && <p role="alert" className="text-xs text-destructive">{formatTranslatedError(t, createError)}</p>}
        <Button asChild variant="outline" size="sm"><Link to={href("environments")}>{t("agents.flows.envMissing.goToEnvironments")}</Link></Button>
      </EmptyContent>
    </Empty>
  );
}
