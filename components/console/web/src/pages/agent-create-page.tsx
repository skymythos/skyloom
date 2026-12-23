import { splitToolPolicies, withToolPolicies } from "../lib/employee/mcp-policies";
import { employeeCreationReturn, createdEmployeeReturn } from "../lib/employee-creation-return";
import { employeeMarketPath, employeeMarketSearch } from "../lib/employee-market-location";
import { employeeConfiguration, useAgentCreationDraft, type AgentForm } from "./agent-creation-draft";
import { AgentRoleFields } from "./agent-role-fields";
import { EmployeeDefinitionAvatarField } from "./employee-definition-avatar";
import { ModelIcon } from "../components/model-icon";
import { useEffect, useId, useRef, useState, lazy, Suspense, type FormEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import { parseDocument, stringify } from "yaml";
import { ChevronLeft, LockKeyhole, ArrowLeft, ArrowRight, LoaderCircle } from "lucide-react";
import { PageColumn, PageFormField, PageFormGrid, MyAiPageFrame as PageFrame, PageHeader, PageSection, PageState } from "../components/product/page";
import { useI18n } from "../components/use-i18n";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { AssistantTextarea } from "../components/assistant-textarea";
import { canManageWorkspaceResource } from "../lib/access";
import { createMarketplaceAssetDraft, listManagedRoleModels } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { colleagueApi } from "../lib/colleague-api";
import { colleagueQueryKey, type Employee, type EmployeeConfiguration } from "../store/colleague-store";
import type { AuthIdentity, ChatAvailableModels, MarketplaceAsset, MarketplaceVisibility, ModelRef } from "../lib/types";
import { AgentCreateCapabilities } from "./agent-create-capabilities";
import { emptyFusionManagedRole, readFusionManagedRole, type FusionManagedRole } from "./fusion-managed-role";
import { useRegisterEmployeeDraftBinding, type EmployeeDraftBinding, type EmployeeDraftPatch } from "../components/employee/employee-draft-context";
import { useRegisterResourceCreationPage } from "../components/resource-creation-session";
import { CreationModeCapsule, ResourceCreationStageOne } from "../components/resource-creation-stage-one";
import { LinkedResourceDraftsBar, ResourceCandidateReviewBanner } from "../components/resource-creation-stage-two-bars";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { AgentCreateLearning } from "./agent-create-learning";
import { CreationPreview } from "../components/employee/creation/employee-creation-preview";
import { EmployeeEditorBody, EmployeeEditorNavigation, useEmployeeEditorSections } from "../components/employee/employee-editor-layout";
import { EmployeeMcpEditor } from "../components/employee/employee-mcp-editor";
import { EmployeeTeachEditor, type EmployeeTeachValue } from "../components/employee/employee-teach-editor";

type Field = "name" | "instructions" | "model";
type Errors = Partial<Record<Field, string>>;
type FormProps = { formId: string; form: AgentForm; update: <K extends keyof AgentForm>(key: K, value: AgentForm[K]) => void; errors: Errors };
const modelKey = (model?: ModelRef) => model ? JSON.stringify([model.gatewayId, model.model]) : "";
const LazyPlatformResourceForm = lazy(() => import("../components/platform-resource-form").then(module => ({ default: module.PlatformResourceForm })));

function parseEmployeeProposalSource(source: string): FusionManagedRole | undefined {
  try {
    const doc = parseDocument(source);
    if (doc.errors.length) return undefined;
    const raw = doc.toJS({ maxAliasCount: 0 });
    if (!raw || typeof raw !== "object") return undefined;
    const record = raw as Record<string, unknown>;
    const normalized = record.metadata && typeof record.metadata === "object" && record.spec && typeof record.spec === "object"
      ? { ...(record.metadata as Record<string, unknown>), ...(record.spec as Record<string, unknown>) }
      : record;
    return readFusionManagedRole({ ...emptyFusionManagedRole(), ...normalized });
  } catch {
    return undefined;
  }
}

export function AgentCreatePage() {
  const { workspaceId = "" } = useParams();
  return <EmployeeCreationFlow key={workspaceId} workspaceId={workspaceId} />;
}

export type EmployeeCreationDraft = EmployeeDraftPatch & { defaultModel?: ModelRef };
type EmployeeCreationFlowProps = { workspaceId: string; initialRole?: FusionManagedRole; assetName?: string; embedded?: boolean; onEmployeeCreated?: (employee: Employee) => void; onCancel?: () => void; onBusyChange?: (busy: boolean) => void; onDraftChange?: (patch: EmployeeCreationDraft) => void; controlledRevision?: number; disabled?: boolean; isBindingCurrent?: () => boolean };

/** 创建员工三步：教它做事 → 选择 MCP → 按需试做；试做不通过也不伪造验收。 */
export function EmployeeCreationFlow(props: EmployeeCreationFlowProps) {
  const key = JSON.stringify([props.workspaceId, props.embedded ? props.assetName : undefined]);
  const binding = useRef({ key, epoch: 0 });
  if (binding.current.key !== key) binding.current = { key, epoch: binding.current.epoch + 1 };
  const epoch = binding.current.epoch;
  return <EmployeeCreationFlowContent key={key} {...props} isBindingCurrent={() => binding.current.epoch === epoch} />;
}

function EmployeeCreationFlowContent({ workspaceId, initialRole, assetName, embedded = false, onEmployeeCreated, onCancel, onBusyChange, onDraftChange, controlledRevision, disabled, isBindingCurrent }: EmployeeCreationFlowProps) {
  const { t } = useI18n();
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const hub = employeeCreationReturn(workspaceId, params) ?? employeeMarketPath(workspaceId, params);
  const leave = () => { if (onCancel) onCancel(); else if (!embedded) navigate(hub); };
  const state = useAgentCreation(workspaceId, {
    createEmployee: true,
    initialRole,
    assetName,
    onEmployeeCreated,
    onEmployeeSaved: (employee) => resourceSessionRef.current?.notifyCreated({
      resourceKind: "employee",
      resourceId: employee.id,
      receipt: { workspaceId, revision: employee.revision },
    }),
    onCancel: embedded || onCancel ? leave : undefined,
    onBusyChange,
    isBindingCurrent,
    registerDraft: !embedded,
    persistDraft: !embedded,
  });
  const [embeddedStep, setEmbeddedStep] = useState("teach");
  const requested = embedded ? embeddedStep : params.get("step");
  const canCreate = Boolean(state.form.name.trim() && state.form.instructions.trim() && state.form.model);
  const step = requested === "mcp" || (requested === "trial" && canCreate) ? requested : "teach";
  const [cancel, setCancel] = useState(false);
  const [manualStage, setManualStage] = useState(false);
  const hasLocalEmployeeDraft = Boolean(params.get("step") || state.form.name.trim() || state.form.summary.trim() || state.form.instructions.trim() || state.form.capabilities.length);
  const enterManualForm = () => {
    setManualStage(true);
    setParams(prev => {
      const next = new URLSearchParams(prev);
      next.set("method", "form");
      return next;
    }, { replace: true });
  };
  const returnToAssistant = () => {
    setManualStage(false);
    setParams(prev => { const next = new URLSearchParams(prev); next.delete("method"); return next; }, { replace: true });
  };
  const resourceSession = useRegisterResourceCreationPage({
    enabled: !embedded && !initialRole,
    instanceKey: `${workspaceId}:employee-create`,
    kind: "employee",
    scope: state.form.scope,
    hasLocalDraft: hasLocalEmployeeDraft || manualStage || params.get("method") === "form",
    onEnterManual: enterManualForm,
    onReturnToAssistant: returnToAssistant,
  });
  const resourceSessionRef = useRef(resourceSession);
  resourceSessionRef.current = resourceSession;
  const handledDraftVersion = useRef("");
  const applyingCandidateRef = useRef(false);
  const manualEditedRef = useRef(false);
  const previousFormSnapshotRef = useRef("");
  const [conflictCandidate, setConflictCandidate] = useState<{ draftId: string; source: string; role: FusionManagedRole }>();
  const formSnapshot = JSON.stringify({
    name: state.form.name,
    summary: state.form.summary,
    instructions: state.form.instructions,
    capabilities: state.form.capabilities,
    roles: state.form.roles,
    model: state.form.model,
    avatarPreset: state.form.avatarPreset,
  });
  useEffect(() => {
    if (!previousFormSnapshotRef.current) {
      previousFormSnapshotRef.current = formSnapshot;
      return;
    }
    if (previousFormSnapshotRef.current === formSnapshot) return;
    previousFormSnapshotRef.current = formSnapshot;
    if (!applyingCandidateRef.current && resourceSession?.primaryDraft) {
      manualEditedRef.current = true;
    }
  }, [formSnapshot, Boolean(resourceSession?.primaryDraft)]);
  useEffect(() => {
    const primary = resourceSession?.primaryDraft;
    if (!primary || primary.resourceKind !== "employee") {
      handledDraftVersion.current = "";
      manualEditedRef.current = false;
      setConflictCandidate(undefined);
      return;
    }
    const candidateSource = primary.pending ? primary.pending.candidate.source : primary.source;
    const versionKey = `${primary.draftId}:${primary.revision}:${primary.pending?.proposalId ?? ""}`;
    if (handledDraftVersion.current === versionKey) return;
    const hadPreviousVersion = handledDraftVersion.current !== "";
    handledDraftVersion.current = versionKey;
    const role = parseEmployeeProposalSource(candidateSource);
    if (!role) return;
    if (primary.pending || (hadPreviousVersion && manualEditedRef.current)) {
      setConflictCandidate({ draftId: primary.draftId, source: candidateSource, role });
      return;
    }
    applyingCandidateRef.current = true;
    const result = state.applyGenerated(primary.originProposalId, {
      displayName: role.displayName ?? role.name,
      description: role.description,
      instructions: role.instructions,
      capabilityRefs: role.capabilityRefs,
    });
    if (result === false) {
      applyingCandidateRef.current = false;
      setConflictCandidate({ draftId: primary.draftId, source: candidateSource, role });
    } else if (result === true) {
      if (role.roles?.length) state.update("roles", role.roles);
      if (role.defaultModel) state.update("model", role.defaultModel);
      if (role.avatarPreset) state.update("avatarPreset", role.avatarPreset);
      manualEditedRef.current = false;
      setConflictCandidate(undefined);
      queueMicrotask(() => { applyingCandidateRef.current = false; });
    } else if (hadPreviousVersion) {
      applyingCandidateRef.current = true;
      state.applyControlled(role);
      manualEditedRef.current = false;
      setConflictCandidate(undefined);
      queueMicrotask(() => { applyingCandidateRef.current = false; });
    } else {
      applyingCandidateRef.current = false;
    }
  }, [resourceSession?.primaryDraft, state.applyGenerated]);
  const go = (next: string) => { if (embedded) { setEmbeddedStep(next); return; } const value = new URLSearchParams(params); value.set("step", next); setParams(value, { replace: true }); };
  const suppressNotification = useRef(false);
  const appliedRevision = useRef(controlledRevision);
  useEffect(() => {
    if (controlledRevision === undefined || appliedRevision.current === controlledRevision || !initialRole || state.busy || disabled) return;
    appliedRevision.current = controlledRevision;
    const incoming = JSON.stringify({ displayName: initialRole.displayName ?? initialRole.name, description: initialRole.description, instructions: initialRole.instructions, capabilityRefs: initialRole.capabilityRefs, defaultModel: initialRole.defaultModel });
    const current = JSON.stringify({ displayName: state.form.name, description: state.form.summary, instructions: state.form.instructions, capabilityRefs: state.form.capabilities, defaultModel: state.form.model });
    if (incoming === current) return;
    suppressNotification.current = true;
    state.applyControlled(initialRole);
  }, [controlledRevision, initialRole, state.busy, disabled]);
  useNotifyEmployeeDraftChange(state.form, state.isDraftCurrent, onDraftChange, suppressNotification);
  useRegisterEmployeeDraftBinding(embedded ? undefined : {
    workspaceId,
    draftId: state.draftId,
    read: () => ({ displayName: state.form.name, description: state.form.summary, instructions: state.form.instructions, capabilityRefs: state.form.capabilities }),
    applyGenerated: (...args) => { const applied = state.applyGenerated(...args); if (applied === true) go("teach"); return applied; },
    apply: (...args) => { const applied = state.applyDraft(...args); if (applied) go("teach"); return applied; },
  });
  const inStageOne = !embedded && !initialRole && !manualStage && params.get("method") !== "form" && params.get("method") !== "experience" && !hasLocalEmployeeDraft && (!resourceSession || resourceSession.stage === "stage1");
  const selectedChildDraft = resourceSession?.active && resourceSession.selectedDraftId !== "primary"
    ? resourceSession.childDrafts.find(draft => draft.draftId === resourceSession.selectedDraftId)
    : undefined;
  const disabledHint = !canCreate ? t("agentCreate.disabledRequiredHint") : undefined;
  const canSwitchMode = !embedded && !initialRole && !selectedChildDraft && !hasLocalEmployeeDraft && !(resourceSession?.controller.drafts.length);
  const exitAction = <div className="flex flex-wrap items-center gap-2">
    {canSwitchMode && <CreationModeCapsule value="form" onValueChange={next => { if (next === "assistant") { if (resourceSession) resourceSession.returnToAssistantMode(); else returnToAssistant(); } }} />}
    {resourceSession?.primaryDraft && !selectedChildDraft && <Button type="button" disabled={!canCreate || state.busy} title={disabledHint} onClick={state.create}>{t(state.busy ? "employee.platform.creation.creating" : "resourceCreation.confirmCreateEmployee")}</Button>}
    <Button type="button" variant="outline" disabled={state.busy} onClick={() => setCancel(true)}>{t("employee.platform.creation.exit")}</Button>
  </div>;
  const cancelDialog = cancel && <Dialog open title={t("employee.platform.creation.exitTitle")} busy={state.busy} closeDisabled={state.busy} onClose={() => setCancel(false)} footer={<><Button type="button" variant="ghost" disabled={state.busy} onClick={() => { setManualStage(false); state.cancel(); }}>{t("employee.platform.creation.discard")}</Button><Button type="button" variant="outline" disabled={state.busy} onClick={() => setCancel(false)}>{t("employee.platform.creation.continue")}</Button>{!embedded && <Button type="button" disabled={state.busy} onClick={leave}>{t("employee.platform.creation.saveExit")}</Button>}</>}>
      <p className="text-sm leading-7 text-muted-foreground">{t("employee.platform.creation.exitHint")}</p>
    </Dialog>;
  if (inStageOne) {
    return <PageFrame variant="workbench" className="pb-6">
      <ResourceCreationStageOne
        kind="employee"
        back={{
          label: t(employeeCreationReturn(workspaceId, params) ? "cowork.agentCoworkPage.backToList" : "employee.catalog.market"),
          to: hub,
        }}
        onManualCreate={() => {
          if (resourceSession) resourceSession.enterManualMode();
          else enterManualForm();
        }}
      />
      {cancelDialog}
    </PageFrame>;
  }
  const activeFormBody = selectedChildDraft && resourceSession ? (
    <Suspense fallback={<p role="status" className="flex items-center gap-2 text-xs text-muted-foreground"><LoaderCircle aria-hidden="true" className="size-4 animate-spin" />{t("common.loading")}</p>}>
      <LazyPlatformResourceForm
        key={selectedChildDraft.draftId}
        workspaceId={workspaceId}
        draftId={selectedChildDraft.draftId}
        kind={selectedChildDraft.resourceKind}
        source={selectedChildDraft.source}
        scope={selectedChildDraft.scope}
        revision={selectedChildDraft.revision}
        disabled={resourceSession.controller.busy.includes(selectedChildDraft.draftId)}
        onChange={(source, scope) => resourceSession.controller.store.edit(selectedChildDraft.draftId, source, scope)}
        onCreated={(result) => {
          resourceSession.controller.created(selectedChildDraft.draftId, result);
        }}
        onBusyChange={(busy) => resourceSession.controller.store.busy(selectedChildDraft.draftId, busy)}
        onCancel={() => resourceSession.setSelectedDraftId("primary")}
      />
    </Suspense>
  ) : <EmployeeCreationEditor workspaceId={workspaceId} state={disabled ? { ...state, busy: true, update: () => undefined } : state} step={step} canCreate={canCreate} go={go} />;
  const content = <>
    {resourceSession?.active && resourceSession.childDrafts.length ? (
      <LinkedResourceDraftsBar
        primaryKind="employee"
        primaryTitle={state.form.name.trim() || undefined}
        primaryDraft={resourceSession.primaryDraft}
        childDrafts={resourceSession.childDrafts}
        selectedDraftId={resourceSession.selectedDraftId}
        onSelectDraft={resourceSession.setSelectedDraftId}
      />
    ) : null}
    {conflictCandidate && !selectedChildDraft && (
      <ResourceCandidateReviewBanner
        currentContent={stringify({ displayName: state.form.name, description: state.form.summary, instructions: state.form.instructions, capabilityRefs: state.form.capabilities })}
        candidateContent={conflictCandidate.source}
        disabled={state.busy}
        onKeep={() => {
          if (resourceSession?.primaryDraft?.pending) resourceSession.controller.store.review(conflictCandidate.draftId, false);
          setConflictCandidate(undefined);
        }}
        onAdopt={() => {
          applyingCandidateRef.current = true;
          state.applyControlled(conflictCandidate.role);
          manualEditedRef.current = false;
          if (resourceSession?.primaryDraft?.pending) resourceSession.controller.store.review(conflictCandidate.draftId, true);
          setConflictCandidate(undefined);
          queueMicrotask(() => { applyingCandidateRef.current = false; });
        }}
      />
    )}
    {activeFormBody}
    {cancelDialog}
  </>;
  if (embedded) return <div className="flex min-h-0 min-w-0 flex-1 flex-col">{onCancel && <div className="flex shrink-0 justify-end">{exitAction}</div>}{content}</div>;
  return <PageFrame variant="workbench" className="pb-6 [&>[data-slot=page-header]]:shrink-0">
    <PageHeader title={t("employee.platform.creation.title")} description={t("employee.platform.creation.description")} actions={exitAction} />
    {content}
  </PageFrame>;
}

function useNotifyEmployeeDraftChange(form: AgentForm, isCurrent: () => boolean, onDraftChange?: (patch: EmployeeCreationDraft) => void, suppress?: React.MutableRefObject<boolean>) {
  const callback = useRef(onDraftChange);
  const current = useRef(isCurrent);
  const lastSnapshot = useRef<string | undefined>(undefined);
  callback.current = onDraftChange;
  current.current = isCurrent;
  const observing = Boolean(onDraftChange);
  const snapshot = JSON.stringify({ displayName: form.name, description: form.summary, instructions: form.instructions, capabilityRefs: form.capabilities, defaultModel: form.model });
  useEffect(() => {
    if (!observing) { lastSnapshot.current = undefined; return; }
    if (suppress?.current) { suppress.current = false; return; }
    if (!current.current() || lastSnapshot.current === snapshot) return;
    lastSnapshot.current = snapshot;
    callback.current?.(JSON.parse(snapshot) as EmployeeDraftPatch);
  }, [observing, snapshot]);
}

function EmployeeCreationEditor({ workspaceId, state, step, canCreate, go }: { workspaceId: string; state: ReturnType<typeof useAgentCreation>; step: string; canCreate: boolean; go: (step: string) => void }) {
  const { t } = useI18n();
  const sections = useEmployeeEditorSections("creation");
  function updateTeach(patch: Partial<EmployeeTeachValue>) {
    if (patch.name !== undefined) state.update("name", patch.name);
    if (patch.responsibility !== undefined) state.update("summary", patch.responsibility);
    if (patch.instructions !== undefined) state.update("instructions", patch.instructions);
    if (patch.capabilities !== undefined) state.update("capabilities", patch.capabilities);
    if (patch.model !== undefined) state.update("model", patch.model);
  }
  function finish() {
    if (state.busy || !canCreate) return;
    state.create();
  }
  const disabledHint = !canCreate ? t("agentCreate.disabledRequiredHint") : undefined;
  return <Tabs value={step} onValueChange={go} className="flex min-h-0 flex-1 flex-col">
      <EmployeeEditorNavigation items={sections} active={step} creation canTrial={canCreate} label={t("employee.platform.creation.steps")} />
      <EmployeeEditorBody workbench>
        <TabsContent value="teach" className="h-full">
          <EmployeeTeachEditor stretchPrompt value={{ name: state.form.name, responsibility: state.form.summary, instructions: state.form.instructions, capabilities: state.form.capabilities, model: state.form.model }} onChange={updateTeach} workspaceId={workspaceId} disabled={state.busy} footer={
            <div className="flex justify-end"><Button type="button" disabled={!canCreate || state.busy} title={disabledHint} onClick={() => go("mcp")}>{t("employee.platform.creation.nextMcp")}<ArrowRight aria-hidden="true" /></Button></div>
          } />
        </TabsContent>
        <TabsContent value="mcp">
          <EmployeeMcpEditor showConnectionsLink capabilities={state.form.capabilities} onChange={next => state.update("capabilities", next)} workspaceId={workspaceId} footer={
            <div className="flex flex-wrap items-center justify-between gap-3"><Button type="button" variant="ghost" onClick={() => go("teach")}><ArrowLeft aria-hidden="true" />{t("employee.platform.creation.backTeach")}</Button><Button type="button" disabled={!canCreate || state.busy} title={disabledHint} onClick={() => go("trial")}>{t("employee.platform.creation.nextTrial")}<ArrowRight aria-hidden="true" /></Button></div>
          } />
        </TabsContent>
        <TabsContent value="trial">
          <div className="grid min-w-0 gap-6" data-slot="employee-creation-trial">
            <div className="grid gap-2">
              <h2 className="text-lg font-semibold">{t("employee.platform.creation.trialTitle")}</h2>
              <p className="text-sm leading-7 text-muted-foreground">{t("employee.platform.creation.trialHint")}</p>
            </div>
            <div className="flex flex-wrap items-center gap-3">
              <Button type="button" variant="outline" disabled={!canCreate || state.busy || state.preview.pending} title={disabledHint} onClick={state.preview.run}>{t(state.preview.pending ? "employee.platform.creation.previewing" : "employee.platform.creation.previewRun")}</Button>
              <Button type="button" disabled={!canCreate || state.busy || state.preview.pending} title={disabledHint} onClick={finish}>{t(state.busy ? "employee.platform.creation.creating" : "employee.platform.creation.finish")}</Button>
              <span className="text-xs text-muted-foreground">{t("employee.platform.creation.previewOptional")}</span>
            </div>
            {state.preview.error && <p role="alert" className="text-sm text-destructive">{state.preview.error}</p>}
            {state.preview.data && <CreationPreview data={state.preview.data} />}
            <div className="flex justify-start"><Button type="button" variant="ghost" disabled={state.busy || state.preview.pending} onClick={() => go("mcp")}><ArrowLeft aria-hidden="true" />{t("employee.platform.creation.backMcp")}</Button></div>
          </div>
        </TabsContent>
        {state.error && <p role="alert" className="mt-5 text-xs text-destructive">{state.error}</p>}
      </EmployeeEditorBody>
    </Tabs>;
}

type CreateOptions = { registerDraft?: boolean; persistDraft?: boolean; initialRole?: FusionManagedRole; assetName?: string; createEmployee?: boolean; onCreated?: (asset: MarketplaceAsset) => void; onEmployeeCreated?: (employee: Employee) => void; onEmployeeSaved?: (employee: Employee) => void; onCancel?: () => void; onBusyChange?: (busy: boolean) => void; isBindingCurrent?: () => boolean };

type CreationSubmission = { input: Parameters<typeof createMarketplaceAssetDraft>[0]; draft: ReturnType<typeof useAgentCreationDraft>; onBusyChange?: (busy: boolean) => void };
type EmployeeCreationSubmission = { draft: ReturnType<typeof useAgentCreationDraft>; displayName: string; configuration: EmployeeConfiguration; idempotencyKey: string; onBusyChange?: (busy: boolean) => void; onEmployeeCreated?: (employee: Employee) => void; isBindingCurrent?: () => boolean };

function useAgentCreation(workspaceId: string, options: CreateOptions) {
  const { t, formatError } = useI18n();
  const navigate = useNavigate();
  const [marketParams] = useSearchParams();
  const client = useQueryClient();
  const draft = useAgentCreationDraft(workspaceId, options.initialRole, options.persistDraft ?? !options.onCreated);
  const { form } = draft;
  const requestId = options.assetName ? options.createEmployee && options.persistDraft === false ? `employee-create:${encodeURIComponent(workspaceId)}:${options.assetName}` : `employee-create:${options.assetName}` : draft.requestId;
  const assetName = options.assetName ?? `agent-${requestId}`;
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const [errors, setErrors] = useState<Errors>({});
  const models = useQuery({ queryKey: ["managed-role-default-models", workspaceId], queryFn: () => listManagedRoleModels(workspaceId), enabled: Boolean(workspaceId), retry: false });
  const identity = useCurrentIdentity();
  const selectedModel = form.model ?? models.data?.defaultModelRef;
  const model = models.data?.models.find(item => modelKey(item.modelRef) === modelKey(selectedModel))?.modelRef;
  const hub = options.createEmployee ? employeeCreationReturn(workspaceId, marketParams) ?? employeeMarketPath(workspaceId, marketParams) : employeeMarketPath(workspaceId, marketParams);
  const mutation = useMutation({
    mutationFn: (submission: CreationSubmission) => createMarketplaceAssetDraft(submission.input),
    onMutate: submission => submission.onBusyChange?.(true),
    onSuccess: (asset, submission) => { if (!submission.draft.isCurrent()) return; submission.onBusyChange?.(false); submission.draft.clear(); void client.invalidateQueries({ queryKey: ["marketplace-assets"] }); if (!mounted.current) return; if (options.onCreated) options.onCreated(asset); else { const next = employeeMarketSearch(marketParams); next.set("from", "market"); navigate(`/w/${encodeURIComponent(workspaceId)}/my-ai/agents/${encodeURIComponent(asset.id)}?${next}`); } },
    onSettled: (_data, _error, submission) => { if (mounted.current && submission.draft.isCurrent()) submission.onBusyChange?.(false); submission.draft.endSubmit(); },
  });
  const ownerId = identity.data?.userId ?? "";
  const employeeMutation = useMutation({
    mutationFn: (submission: EmployeeCreationSubmission) => colleagueApi.save({
      ownerId,
      workspaceId,
      expectedRevision: 0,
      displayName: submission.displayName,
      configuration: submission.configuration,
      idempotencyKey: submission.idempotencyKey,
    }),
    onMutate: submission => { if (submission.isBindingCurrent?.() !== false) submission.onBusyChange?.(true); },
    onSuccess: (employee, submission) => {
      if (!submission.draft.isCurrent() || submission.isBindingCurrent?.() === false) return;
      submission.onBusyChange?.(false);
      submission.draft.clear();
      client.setQueryData(colleagueQueryKey({ ownerId, workspaceId }, "employee", employee.id), employee);
      void client.invalidateQueries({ queryKey: colleagueQueryKey({ ownerId, workspaceId }) });
      void client.invalidateQueries({ queryKey: ["marketplace-assets"] });
      void client.invalidateQueries({ queryKey: ["chat-mention-agents", workspaceId] });
      options.onEmployeeSaved?.(employee);
      if (submission.onEmployeeCreated) { submission.onEmployeeCreated(employee); return; }
      if (!mounted.current) return;
      const next = new URLSearchParams({ section: "employees", employee: employee.id });
      navigate(createdEmployeeReturn(workspaceId, marketParams, employee.id, employee.revision) ?? `/w/${encodeURIComponent(workspaceId)}/my-ai?${next}`);
    },
    onSettled: (_data, _error, submission) => { if (submission.draft.isCurrent() && submission.isBindingCurrent?.() !== false) submission.onBusyChange?.(false); submission.draft.endSubmit(); },
  });
  const previewMutation = useMutation({
    mutationFn: async () => {
      if (!colleagueApi.preview) throw new Error("preview unavailable");
      return colleagueApi.preview({ workspaceId, displayName: form.name.trim(), configuration: employeeConfiguration(form, model), prompt: form.instructions.trim() });
    },
  });
  const activeMutation = options.createEmployee ? employeeMutation : mutation;
  function update<K extends keyof AgentForm>(key: K, value: AgentForm[K]) {
    draft.updateForm(current => ({ ...current, [key]: value }));
    setErrors(current => ({ ...current, [key]: undefined }));
    previewMutation.reset();
  }
  function validate(): Errors {
    return { ...(!form.name.trim() ? { name: t("agentCreate.nameRequired") } : {}), ...(!form.instructions.trim() ? { instructions: t("agentCreate.instructionsRequired") } : {}), ...(!model ? { model: t("agentCreate.modelRequired") } : {}) };
  }
  function submitCreation(submissionDraft: ReturnType<typeof useAgentCreationDraft>, onBusyChange?: (busy: boolean) => void) {
    if (options.createEmployee) {
      employeeMutation.mutate({ draft: submissionDraft, onBusyChange, onEmployeeCreated: options.onEmployeeCreated, isBindingCurrent: options.isBindingCurrent, displayName: form.name.trim(), configuration: employeeConfiguration(form, model), idempotencyKey: requestId });
      return;
    }
    const { capabilities, mcpToolPolicies } = splitToolPolicies(form.capabilities, options.initialRole?.mcpToolPolicies);
    mutation.mutate({ draft: submissionDraft, onBusyChange, input: { kind: "agent", name: assetName, displayName: form.name.trim(), scope: form.scope, workspaceId, idempotencyKey: requestId, content: { ...(options.initialRole ?? emptyFusionManagedRole()), version: "1.0.0", avatarPreset: form.avatarPreset, name: assetName, displayName: form.name.trim(), description: form.summary.trim(), instructions: form.instructions.trim(), defaultModel: model, capabilityRefs: capabilities, mcpToolPolicies, roles: form.roles } } });
  }
  function create() {
    if (draft.pending || !draft.isCurrent()) return;
    const next = validate();
    setErrors(next);
    const first = (["name", "instructions", "model"] as const).find(field => next[field]);
    if (first) return;
    if (!draft.beginSubmit()) return;
    submitCreation(draft, options.onBusyChange);
  }
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    event.stopPropagation();
    if (draft.pending || !draft.isCurrent()) return;
    const next = validate();
    setErrors(next);
    const first = (["name", "instructions", "model"] as const).find(field => next[field]);
    if (first) { event.currentTarget.querySelector<HTMLElement>(`[data-agent-field="${first}"]`)?.focus(); return; }
    if (!draft.beginSubmit()) return;
    submitCreation(draft, options.onBusyChange);
  }
  function patchForm(current: AgentForm, patch: Parameters<EmployeeDraftBinding["apply"]>[0]) {
    return { ...current, ...(patch.displayName !== undefined ? { name: patch.displayName } : {}), ...(patch.description !== undefined ? { summary: patch.description } : {}), ...(patch.instructions !== undefined ? { instructions: patch.instructions } : {}), ...(patch.capabilityRefs !== undefined ? { capabilities: patch.capabilityRefs } : {}) };
  }
  const applyDraft: EmployeeDraftBinding["apply"] = patch => {
    const applied = draft.updateForm(current => patchForm(current, patch));
    if (applied) { setErrors({}); previewMutation.reset(); }
    return applied;
  };
  const applyGenerated: EmployeeDraftBinding["applyGenerated"] = (proposalId, patch) => {
    const applied = draft.updateGenerated(proposalId, current => patchForm(current, patch));
    if (applied === true) { setErrors({}); previewMutation.reset(); }
    return applied;
  };
  const applyControlled = (role: FusionManagedRole) => {
    draft.updateForm(current => ({ ...current, name: role.displayName ?? role.name, summary: role.description, instructions: role.instructions, capabilities: withToolPolicies(role.capabilityRefs, role.mcpToolPolicies), model: role.defaultModel, roles: role.roles ?? current.roles }));
  };
  return { applyControlled, draftId: draft.requestId, isDraftCurrent: draft.isCurrent, form: { ...form, model: selectedModel }, update, applyDraft, applyGenerated, errors, submit, create, validate, models, identityQuery: identity, identity: identity.data, busy: draft.pending, preview: { data: previewMutation.data, error: previewMutation.isError ? formatError(previewMutation.error, "employee.platform.creation.previewFailed") : "", pending: previewMutation.isPending, run: () => { if (!draft.pending && !previewMutation.isPending) previewMutation.mutate(); }, reset: previewMutation.reset }, error: activeMutation.isError ? formatError(activeMutation.error, "agentCreate.saveFailed") : "", cancel: () => { if (!draft.pending && draft.isCurrent()) { draft.clear(); if (options.onCancel) options.onCancel(); else navigate(hub); } } };
}

export function AgentCreateForm({ workspaceId, ...options }: { workspaceId: string } & CreateOptions) {
  const { t } = useI18n();
  const state = useAgentCreation(workspaceId, options);
  const formId = useId();
  const [params, setParams] = useSearchParams();
  const mode = params.get("method") === "form" ? "form" : params.get("method") === "experience" || params.get("create") === "experience" ? "experience" : "form";
  const [learningVisited, setLearningVisited] = useState(mode === "experience");
  function selectMode(value: string) { if (value === "experience") setLearningVisited(true); const next = new URLSearchParams(params); next.set("method", value); setParams(next, { replace: true }); }
  useRegisterEmployeeDraftBinding(options.registerDraft === false ? undefined : { workspaceId, draftId: state.draftId, read: () => ({ displayName: state.form.name, description: state.form.summary, instructions: state.form.instructions, capabilityRefs: state.form.capabilities }), applyGenerated: options.onCreated ? undefined : (...args) => { const applied = state.applyGenerated(...args); if (applied === true && mode !== "form") selectMode("form"); return applied; }, apply: (...args) => { const applied = state.applyDraft(...args); if (applied && !options.onCreated) selectMode("form"); return applied; } });
  const form = (<form id={formId} noValidate onSubmit={state.submit} className="grid min-w-0 gap-7" aria-busy={state.busy}>
      <fieldset disabled={state.busy} className="grid min-w-0 gap-7">
        <AgentBasicFields formId={formId} form={state.form} update={state.update} errors={state.errors} identity={state.identity} workspaceId={workspaceId} />
        <AgentWorkFields formId={formId} form={state.form} update={state.update} errors={state.errors} models={state.models.data} loading={state.models.isPending} failed={state.models.isError} onRetry={() => void state.models.refetch()} />
        <AgentCreateCapabilities workspaceId={workspaceId} value={state.form.capabilities} onChange={value => state.update("capabilities", value)} disabled={state.busy} />
      </fieldset>
      {state.error && <p role="alert" className="text-xs text-destructive">{state.error}</p>}
      <p className="flex items-start gap-1.5 pb-2 text-2xs text-muted-foreground"><LockKeyhole aria-hidden="true" className="size-3 shrink-0" />{t("resourceLifecycle.savedImmediately")}</p>
    </form>);
  const actions = <><Button type="button" variant="ghost" disabled={state.busy} onClick={state.cancel}>{t("agentCreate.cancel")}</Button><Button type="submit" form={formId} disabled={state.busy}>{t(state.busy ? "agentCreate.creating" : "agentCreate.create")}</Button></>;
  if (options.onCreated) return <div className="grid min-w-0 gap-5">{form}<div className="flex justify-end gap-2">{actions}</div></div>;
  return <PageFrame><PageColumn><PageHeader breadcrumb={<Button type="button" variant="ghost" size="xs" disabled={state.busy} onClick={state.cancel}><ChevronLeft aria-hidden="true" className="size-3.5" />{t("employee.catalog.market")}</Button>} title={t("agentCreate.title")} description={t("agentCreate.creationHelp")} actions={mode === "form" ? actions : undefined} />
    <Tabs value={mode} onValueChange={selectMode} className="grid min-w-0 gap-6">
      <TabsList variant="cards" className="grid-cols-2" aria-label={t("agentCreate.methods")}><TabsTrigger variant="card" value="experience" disabled={state.busy}>{t("agentCreate.learn")}</TabsTrigger><TabsTrigger variant="card" value="form" disabled={state.busy}>{t("agentCreate.direct")}</TabsTrigger></TabsList>
      <TabsContent value="form" forceMount hidden={mode !== "form"} inert={mode !== "form"}>{form}</TabsContent>
      <TabsContent value="experience" forceMount hidden={mode !== "experience"} inert={mode !== "experience"}>{learningVisited && (state.identity?.userId ? <AgentCreateLearning active={mode === "experience"} scope={{ ownerId: state.identity.userId, workspaceId }} dirty={Boolean(state.form.name || state.form.summary || state.form.instructions)} onUse={patch => { if (state.applyDraft(patch)) selectMode("form"); }} /> : <PageState kind={state.identityQuery.isError ? "error" : "loading"} title={t(state.identityQuery.isError ? "agentCreate.learningUnavailable" : "formationFlow.loading")} action={state.identityQuery.isError ? <Button variant="outline" onClick={() => void state.identityQuery.refetch()}>{t("agentCreate.retry")}</Button> : undefined} />)}</TabsContent>
    </Tabs>
  </PageColumn></PageFrame>;
}

function AgentBasicFields({ formId, form, update, errors, identity, workspaceId }: FormProps & { identity?: AuthIdentity; workspaceId: string }) {
  const { t } = useI18n();
  const scopeOptions = [{ value: "workspace", label: t("agentCreate.scopeWorkspace") }, ...(canManageWorkspaceResource(identity, workspaceId) ? [{ value: "public", label: t("agentCreate.scopePublic") }] : [])];
  return <PageSection title={t("agentCreate.basic")}><PageFormGrid>
    <EmployeeDefinitionAvatarField value={form.avatarPreset} onChange={preset => update("avatarPreset", preset)} />
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_12rem] gap-5">
      <PageFormField label={<>{t("agentCreate.name")} <span className="text-muted-foreground">*</span></>} htmlFor={`${formId}-name`}><Input id={`${formId}-name`} data-agent-field="name" required value={form.name} onChange={event => update("name", event.target.value)} placeholder={t("agentCreate.namePlaceholder")} aria-invalid={Boolean(errors.name)} aria-describedby={errors.name ? `${formId}-name-error` : undefined} /><FieldError formId={formId} field="name" error={errors.name} /></PageFormField>
      <PageFormField label={t("agentCreate.scope")}><SelectControl ariaLabel={t("agentCreate.scope")} value={form.scope} placeholder={t("agentCreate.scope")} options={scopeOptions} onChange={value => update("scope", value as MarketplaceVisibility)} /></PageFormField>
    </div>
    <AgentRoleFields workspaceId={workspaceId} value={form.roles} onChange={value => update("roles", value)} />
    <PageFormField label={<>{t("agentCreate.summary")} <span className="ml-1 font-normal text-muted-foreground">{t("agentCreate.optional")}</span></>} htmlFor={`${formId}-summary`}><Input id={`${formId}-summary`} value={form.summary} onChange={event => update("summary", event.target.value)} placeholder={t("agentCreate.summaryPlaceholder")} /></PageFormField>
  </PageFormGrid></PageSection>;
}

function AgentWorkFields({ formId, form, update, errors, models, loading, failed, onRetry }: FormProps & { models?: ChatAvailableModels; loading: boolean; failed: boolean; onRetry: () => void }) {
  const { t } = useI18n();
  const options = (models?.models ?? []).map(item => ({ value: modelKey(item.modelRef), label: item.displayName, icon: <ModelIcon modelId={item.modelId} iconBrand={item.iconBrand} /> }));
  const modelHost = useRef<HTMLDivElement>(null);
  return <PageSection title={t("agentCreate.work")}><PageFormGrid>
    <div className="grid min-w-0 gap-2">
      <AssistantTextarea id={`${formId}-instructions`} aria-label={t("agentCreate.work")} data-agent-field="instructions" required className="min-h-44" rows={7} value={form.instructions} onValueChange={value => update("instructions", value)} assistanceLabel={t("agentCreate.work")} purpose="instructions" placeholder={t("agentCreate.instructionsPlaceholder")} aria-invalid={Boolean(errors.instructions)} aria-describedby={errors.instructions ? `${formId}-instructions-error` : undefined} /><FieldError formId={formId} field="instructions" error={errors.instructions} />
    </div>
    <PageFormField label={<>{t("agentCreate.model")} <span className="text-muted-foreground">*</span></>} hint={t("agentCreate.modelHint")}>
      <div ref={modelHost} data-agent-field="model" tabIndex={-1} onFocus={event => { if (event.target === event.currentTarget) modelHost.current?.querySelector<HTMLButtonElement>("button")?.focus(); }} className="max-w-md" aria-describedby={errors.model ? `${formId}-model-error` : undefined}>
        <SelectControl ariaLabel={t("agentCreate.model")} value={modelKey(form.model)} placeholder={t("agentCreate.modelPlaceholder")} options={options} disabled={loading || failed || !options.length} onChange={value => update("model", models?.models.find(item => modelKey(item.modelRef) === value)?.modelRef)} />
      </div>
      <FieldError formId={formId} field="model" error={errors.model} />
      {loading && <p role="status" className="text-xs text-muted-foreground">{t("agentCreate.modelsLoading")}</p>}
      {!loading && !failed && !options.length && <p role="status" className="text-xs text-muted-foreground">{t("agentCreate.modelsEmpty")}</p>}
      {failed && <div className="flex items-center gap-2"><p role="alert" className="text-xs text-destructive">{t("agentCreate.modelsFailed")}</p><Button type="button" variant="outline" size="sm" onClick={onRetry}>{t("agentCreate.retry")}</Button></div>}
    </PageFormField>
  </PageFormGrid></PageSection>;
}

function FieldError({ formId, field, error }: { formId: string; field: Field; error?: string }) {
  return error ? <p id={`${formId}-${field}-error`} role="alert" className="text-xs text-destructive">{error}</p> : null;
}
