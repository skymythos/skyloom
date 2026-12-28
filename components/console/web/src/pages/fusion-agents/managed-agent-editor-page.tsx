import { lazy, Suspense, useEffect, useRef, useState, type FormEvent } from "react";
import { LoaderCircle, Rocket } from "lucide-react";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import type { AutopilotManagedAgent, AutopilotPublishPreview } from "../../api/generated/models";
import { ManagedAgentDeleteDialog } from "../../components/fusion-agents/managed-agent-delete-dialog";
import { ManagedAgentEmployeeImport, ManagedAgentImportAction } from "../../components/fusion-agents/publication/managed-agent-employee-import";
import { ManagedAgentPublishDialog } from "../../components/fusion-agents/publication/managed-agent-publish-dialog";
import { ManagedAgentDetail, managedAgentTab, type ManagedAgentTab } from "../../components/fusion-agents/editor/managed-agent-detail";
import { ManagedAgentStepDefine, normalizeManagedAgentSkillRefs } from "../../components/fusion-agents/managed-agent-step-define";
import { ManagedAgentStepDeploy } from "../../components/fusion-agents/managed-agent-step-deploy";
import { ManagedAgentStepMcp } from "../../components/fusion-agents/managed-agent-step-mcp";
import { useAgentsHref } from "../../components/fusion-agents/primitives";
import { useAgentCapabilityCatalog } from "../agent-capability-data";
import { PageColumn, PageFrame, PageHeader, PageState } from "../../components/product/page";
import { CreationModeCapsule, ResourceCreationStageOne } from "../../components/resource-creation-stage-one";
import { LinkedResourceDraftsBar, ResourceCandidateReviewBanner } from "../../components/resource-creation-stage-two-bars";
import { Button } from "../../components/ui/button";
import { useSettingsDraftNavigation } from "../../components/settings-draft-navigation";
import { SaveButton } from "../../components/ui/save-button";
import { useI18n } from "../../components/use-i18n";
import { hasLocalManagedAgentDraft, useManagedAgentResourceSync } from "./authoring/managed-agent-resource-sync";
import { useAutopilotAgent, usePreviewManagedAgent, usePublishManagedAgent, useSaveManagedAgent } from "../../lib/autopilot/queries";
import { useEnvironments } from "../../lib/fusion-agents/api-context";
import { managedAutomationLink } from "../../lib/autopilot/managed-agent-links";
import { createRequestId } from "../../lib/request-id";
import { classifyError, describeError } from "../../lib/query-feedback";
import { ManagedAgentWizard, type WizardStep } from "../../components/fusion-agents/editor/managed-agent-wizard";
import { EnvironmentDialog } from "./environment-sheet";


const LazyPlatformResourceForm = lazy(() =>
  import("../../components/platform-resource-form").then((module) => ({ default: module.PlatformResourceForm })),
);

function emptyAgent(workspaceId: string): AutopilotManagedAgent {
  const now = new Date().toISOString();
  return {
    id: "",
    workspaceId,
    slug: "",
    name: "",
    responsibility: "",
    sourceMode: "direct",
    employeeRefId: "",
    model: "",
    instructions: "",
    environmentId: "",
    revision: 0,
    hasDraftChanges: true,
    skills: [],
    mcpBindings: [],
    memory: { keepPerUserHistory: true, extractSharedInsights: false },
    channels: { openApiEnabled: false, imEnabled: false, imVersionMode: "follow_latest", imBindings: [] },
    createdAt: now,
    updatedAt: now,
  };
}

export function ManagedAgentEditorPage() {
  const { workspaceId, agentId } = useParams();
  return <AgentEditor key={JSON.stringify([workspaceId, agentId])} />;
}

function AgentEditor() {
  const { t } = useI18n();
  const { workspaceId = "", agentId } = useParams();
  const isNew = !agentId;
  const navigate = useNavigate();
  const href = useAgentsHref();
  const agentQuery = useAutopilotAgent(workspaceId, agentId);
  const envsQuery = useEnvironments();
  const capabilityCatalog = useAgentCapabilityCatalog(workspaceId);
  const saveMutation = useSaveManagedAgent(workspaceId);
  const publishMutation = usePublishManagedAgent(workspaceId);
  const previewMutation = usePreviewManagedAgent(workspaceId);
  const [params, setParams] = useSearchParams();
  const tab = managedAgentTab(params.get("tab"));
  const switchTab = (next: ManagedAgentTab) => {
    setParams(previous => {
      const updated = new URLSearchParams(previous);
      updated.delete("usage");
      if (next === "summary") updated.delete("tab");
      else updated.set("tab", next);
      return updated;
    });
  };
  const [channelBusy, setChannelBusy] = useState(false);
  const initialEmployee = isNew ? params.get("employeeId") : null;
  const automation = isNew ? managedAutomationLink(workspaceId, params) : null;
  const cancelAutomationCreate = () => {
    if (automation) navigate(automation.returnTo, { replace: true, state: { managedAgentCreation: automation } });
  };

  const [step, setStep] = useState<WizardStep>("teach");
  const [showImport, setShowImport] = useState(Boolean(initialEmployee));
  const [preview, setPreview] = useState<{ agentId: string; result: AutopilotPublishPreview; key: string; agent: AutopilotManagedAgent }>();
  const [previewConflict, setPreviewConflict] = useState(false);
  const [baseline, setBaseline] = useState("");
  const [draft, setDraft] = useState<AutopilotManagedAgent>(() => emptyAgent(workspaceId));
  const [validationError, setValidationError] = useState("");
  const [hydratedId, setHydratedId] = useState<string>(() => isNew ? "__new__" : "__init__");
  const [envDialog, setEnvDialog] = useState<{ mode: "create" | "edit"; addKeys?: string[] } | null>(null);
  const [deleting, setDeleting] = useState(false);

  const busy = channelBusy || saveMutation.isPending || previewMutation.isPending || publishMutation.isPending;
  const hasUnsavedFields = draft.id ? JSON.stringify(draft) !== baseline : hasLocalManagedAgentDraft(draft);
  const { allowNavigation } = useSettingsDraftNavigation(!isNew && hasUnsavedFields, !isNew && busy);

  useEffect(() => {
    if (isNew || preview) return;
    if (agentQuery.data && (hydratedId !== agentQuery.data.id || (agentQuery.data.revision >= draft.revision && JSON.stringify(draft) === baseline && JSON.stringify(agentQuery.data) !== baseline))) {
      setDraft(agentQuery.data);
      setBaseline(JSON.stringify(agentQuery.data));
      setHydratedId(agentQuery.data.id);
    }
  }, [agentQuery.data, baseline, draft, hydratedId, isNew, preview]);

  const creation = useManagedAgentResourceSync({ workspaceId, isNew, draft, setDraft });
  const resourceSessionRef = useRef(creation.resourceSession);
  resourceSessionRef.current = creation.resourceSession;

  if (!isNew && (agentQuery.isLoading || (agentQuery.isSuccess && hydratedId !== agentId))) {
    return (
      <PageFrame>
        <PageColumn variant="settings"><PageState kind="loading" title={t("common.loading")} /></PageColumn>
      </PageFrame>
    );
  }
  if (!isNew && agentQuery.isError) {
    return (
      <PageFrame>
        <PageColumn variant="settings">
          <PageState
            kind="error"
            title={describeError(agentQuery.error, { t }).message}
            action={<Button variant="outline" onClick={() => void agentQuery.refetch()}>{t("common.retry")}</Button>}
          />
        </PageColumn>
      </PageFrame>
    );
  }

  if (creation.inStageOne) {
    return (
      <PageFrame variant="workbench" className="pb-6">
        <ResourceCreationStageOne
          kind="managed_agent"
          back={{ label: t("autopilot.agents.title"), to: href("managed") }}
          onManualCreate={() => {
            if (creation.resourceSession) creation.resourceSession.enterManualMode();
            else creation.enterManualForm();
          }}
        />
      </PageFrame>
    );
  }

  const patch = (next: Partial<AutopilotManagedAgent>) => {
    setValidationError("");
    setDraft((prev) => ({ ...prev, ...next }));
  };

  const environments = (envsQuery.data ?? []).filter((e) => e.scope === "workspace");
  const selectedEnv = environments.find((e) => e.id === draft.environmentId) ?? null;

  const validateAndBuildPayload = (): AutopilotManagedAgent | null => {
    const cleanName = draft.name.trim();
    if (!cleanName) {
      setValidationError(t("autopilot.editor.validationMissing"));
      if (isNew) setStep("teach");
      else if (tab !== "config") switchTab("config");
      requestAnimationFrame(() => document.getElementById("ma-name")?.focus());
      return null;
    }
    return {
      ...draft,
      workspaceId,
      name: cleanName,
      slug: draft.slug.trim(),
      employeeRefId: draft.employeeRefId?.trim(),
      responsibility: draft.responsibility?.trim(),
      model: draft.model?.trim(),
      instructions: draft.instructions?.trim(),
      skills: normalizeManagedAgentSkillRefs(draft.skills, capabilityCatalog.data ?? []),
    };
  };

  const notifyCreatedReceipt = (saved: AutopilotManagedAgent) => {
    resourceSessionRef.current?.notifyCreated({
      resourceKind: "managed_agent",
      resourceId: saved.id,
      receipt: { workspaceId, revision: saved.revision },
    });
  };

  const applySavedDraft = (saved: AutopilotManagedAgent) => {
    setPreviewConflict(false);
    setDraft(saved);
    setBaseline(JSON.stringify(saved));
    setHydratedId(saved.id);
    notifyCreatedReceipt(saved);
  };

  const saveDraftNow = () => {
    if (busy || (!isNew && !hasUnsavedFields)) return;
    const payload = validateAndBuildPayload();
    if (!payload) return;
    saveMutation.mutate(
      { agent: payload, expectedRevision: draft.revision },
      { onSuccess: (saved) => {
        applySavedDraft(saved);
        if (isNew && !automation) navigate(href(`managed/${saved.id}?tab=config`), { replace: true });
      } },
    );
  };

  const handleSave = (event: FormEvent) => {
    event.preventDefault();
    saveDraftNow();
  };

  const handleSaveAndPreview = () => {
    const payload = validateAndBuildPayload();
    if (!payload) return;
    const previewDraft = (saved: AutopilotManagedAgent) => {
      previewMutation.mutate(saved.id, {
        onSuccess: (result) => {
          if (!isNew && saved.revision !== result.draftRevision) {
            setPreviewConflict(true);
            return;
          }
          setPreviewConflict(false);
          setPreview({ agentId: saved.id, result, key: createRequestId(), agent: saved });
        },
      });
    };
    publishMutation.reset();
    previewMutation.reset();
    if (draft.id && baseline === JSON.stringify(payload) && !(draft.sourceMode === "employee" && !draft.employeeSource)) {
      previewDraft(payload);
      return;
    }
    saveMutation.mutate(
      { agent: payload, expectedRevision: draft.revision },
      { onSuccess: (saved) => { applySavedDraft(saved); previewDraft(saved); } },
    );
  };

  const confirmPublish = () => {
    if (!preview) return;
    publishMutation.mutate({
      agentId: preview.agentId,
      expectedDraftRevision: preview.result.draftRevision,
      previewDigest: preview.result.previewDigest,
      idempotencyKey: preview.key,
    }, {
      onSuccess: (version) => {
        setPreview(undefined);
        const publishedDraft = {
          ...preview.agent,
          revision: preview.result.draftRevision + 1,
          publishedVersion: version.version,
          hasDraftChanges: false,
          updatedAt: version.publishedAt,
        };
        setDraft(publishedDraft);
        setBaseline(JSON.stringify(publishedDraft));
        if (automation && version.automationAvailable) {
          navigate(automation.returnTo, { replace: true, state: {
            managedAgentCreation: { ...automation, version: version.version, agentId: version.agentId, name: version.snapshot.name },
          } });
        } else if (isNew) {
          navigate(href(`managed/${version.agentId}`), { replace: true });
        } else if (tab !== "summary") {
          switchTab("summary");
        }
      },
    });
  };

  const closeImport = () => {
    setShowImport(false);
    if (!initialEmployee) return;
    setParams((previous) => {
      const next = new URLSearchParams(previous);
      next.delete("employeeId");
      return next;
    }, { replace: true });
  };

  const { resourceSession, selectedChildDraft, conflictCandidate } = creation;

  const importAction = (
    <ManagedAgentImportAction workspaceId={workspaceId} draft={draft} busy={busy} hasUnsavedFields={hasUnsavedFields} onOpen={() => setShowImport(true)} />
  );
  const mcp = (
    <ManagedAgentStepMcp
      mcpOnly={!isNew}
      workspaceId={workspaceId}
      draft={draft}
      selectedEnv={selectedEnv}
      environments={environments}
      onPatch={patch}
      onConfigureEnvironment={(mode, addKeys) => setEnvDialog({ mode, addKeys })}
    />
  );
  const ensureDraftSavedForIM = async (): Promise<AutopilotManagedAgent | null> => {
    if (draft.id && !hasUnsavedFields) return draft;
    const payload = validateAndBuildPayload();
    if (!payload) return null;
    const saved = await saveMutation.mutateAsync({ agent: payload, expectedRevision: draft.revision });
    applySavedDraft(saved);
    return saved;
  };
  const deployment = (
    <ManagedAgentStepDeploy
      detail={isNew ? undefined : { dirty: hasUnsavedFields, onBusyChange: setChannelBusy, onSaveDraft: saveDraftNow, savePending: saveMutation.isPending }}
      workspaceId={workspaceId}
      draft={draft}
      environments={environments}
      onPatch={patch}
      onEnsureDraftSaved={ensureDraftSavedForIM}
      onAgentUpdated={(updated) => { setDraft(updated); setBaseline(JSON.stringify(updated)); setHydratedId(updated.id); }}
      onOpenEnvironmentDialog={() => setEnvDialog({ mode: "create" })}
    />
  );
  const actions = (
    <>
      <SaveButton form="managed-agent-form" variant="outline" pending={saveMutation.isPending} disabled={busy || (!isNew && !hasUnsavedFields)}>
        {t("autopilot.editor.saveDraft")}
      </SaveButton>
      <Button type="button" disabled={busy} onClick={handleSaveAndPreview}>
        <Rocket className="size-4" aria-hidden="true" />
        {previewMutation.isPending ? t("common.loading") : t("autopilot.publish.preview")}
      </Button>
    </>
  );
  const mutationErr = saveMutation.error ?? previewMutation.error;
  const isConflict = !validationError && !isNew && (previewConflict || classifyError(mutationErr) === "conflict");
  const feedback = Boolean(validationError || mutationErr || previewConflict) && (
    <div role="alert" className="flex flex-wrap items-center gap-3 py-3 text-xs text-destructive">
      <span>{validationError || (isConflict ? t("autopilot.editor.conflictHint") : describeError(mutationErr, { t }).message)}</span>
      {isConflict && (
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={agentQuery.isFetching || busy}
          onClick={() => {
            void agentQuery.refetch().then((res) => {
              if (res.isSuccess) {
                applySavedDraft(res.data);
                saveMutation.reset();
                previewMutation.reset();
              }
            });
          }}
        >
          {t("autopilot.editor.reloadLatest")}
        </Button>
      )}
    </div>
  );

  const canSwitchCreationMode = isNew && !automation && !selectedChildDraft && !hasUnsavedFields && !draft.id && !(resourceSession?.controller.drafts.length);
  return (
    <PageFrame className="@container">
      <PageColumn variant="settings">
        {isNew && <PageHeader
          back={automation ? { label: t("automation.managedAgent.backToFlow"), to: automation.returnTo, onClick: (event) => { event.preventDefault(); cancelAutomationCreate(); } } : { label: t("autopilot.agents.title"), to: href("managed") }}
          title={t("autopilot.editor.newTitle")}
          description={t("autopilot.editor.subtitle")}
          actions={canSwitchCreationMode ? (
            <CreationModeCapsule value="form" onValueChange={(next) => { if (next === "assistant") creation.returnToAssistant(); }} />
          ) : undefined}
        />}

        {isNew && resourceSession?.active && resourceSession.childDrafts.length ? (
          <LinkedResourceDraftsBar
            primaryKind="managed_agent"
            primaryTitle={draft.name.trim() || undefined}
            primaryDraft={resourceSession.primaryDraft}
            childDrafts={resourceSession.childDrafts}
            selectedDraftId={resourceSession.selectedDraftId}
            onSelectDraft={resourceSession.setSelectedDraftId}
          />
        ) : null}

        {conflictCandidate && !selectedChildDraft && (
          <ResourceCandidateReviewBanner
            currentContent={creation.draftSnapshot}
            candidateContent={conflictCandidate.source}
            disabled={busy}
            onKeep={creation.keepManualDraft}
            onAdopt={creation.adoptConflictCandidate}
          />
        )}

        {selectedChildDraft && resourceSession ? (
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
              onBusyChange={(childBusy) => resourceSession.controller.store.busy(selectedChildDraft.draftId, childBusy)}
              onCancel={() => resourceSession.setSelectedDraftId("primary")}
            />
          </Suspense>
        ) : (
          <form id="managed-agent-form" onSubmit={handleSave}>
            {!isNew ? (
              <fieldset disabled={busy} inert={busy || undefined} className="min-w-0">
                <ManagedAgentDetail
                  draft={draft}
                  tab={tab}
                  onTab={switchTab}
                  dirty={hasUnsavedFields}
                  busy={busy}
                  actions={actions}
                  feedback={feedback}
                  deployment={deployment}
                  configuration={<ManagedAgentStepDefine workspaceId={workspaceId} draft={draft} onPatch={patch} detail={{ actions: importAction, mcp }} />}
                  onDelete={() => setDeleting(true)}
                />
              </fieldset>
            ) : (
              <ManagedAgentWizard
                draft={draft}
                step={step}
                setStep={setStep}
                definition={<>{importAction}<ManagedAgentStepDefine workspaceId={workspaceId} draft={draft} onPatch={patch} /></>}
                mcp={mcp}
                deployment={deployment}
                feedback={feedback}
                actions={actions}
              />
            )}
          </form>
        )}

        {showImport && (
          <ManagedAgentEmployeeImport workspaceId={workspaceId} draft={draft}
            initialEmployeeId={draft.employeeSource?.employeeId ?? (draft.employeeRefId || undefined) ?? initialEmployee ?? undefined}
            onClose={closeImport}
            onImported={(saved) => {
              applySavedDraft(saved);
              closeImport();
              if (isNew && !automation) navigate(href(`managed/${saved.id}?tab=config`), { replace: true });
            }} />
        )}
        {preview && (
          <ManagedAgentPublishDialog
            preview={preview.result}
            agent={preview.agent}
            environmentName={selectedEnv?.name}
            automationFlow={Boolean(automation)}
            pending={publishMutation.isPending}
            publishError={publishMutation.isError ? publishMutation.error : null}
            onClose={() => setPreview(undefined)}
            onConfirm={confirmPublish}
          />
        )}
        {envDialog && (
          <EnvironmentDialog
            env={envDialog.mode === "edit" ? selectedEnv : null}
            scope={envDialog.mode === "edit" ? "values" : "full"}
            addKeys={envDialog.addKeys}
            onClose={() => setEnvDialog(null)}
            onSaved={(_, savedEnvironment) => {
              if (envDialog.mode === "create" || !draft.environmentId) {
                patch({ environmentId: savedEnvironment.id });
              }
              void envsQuery.refetch();
            }}
          />
        )}
        <ManagedAgentDeleteDialog
          workspaceId={workspaceId}
          agent={deleting && !isNew && agentQuery.data ? agentQuery.data : null}
          onClose={() => setDeleting(false)}
          onDeleted={() => {
            setDeleting(false);
            allowNavigation(() => navigate(href("managed"), { replace: true }));
          }}
        />
      </PageColumn>
    </PageFrame>
  );
}
