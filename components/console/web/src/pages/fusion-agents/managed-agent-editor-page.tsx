import { useEffect, useRef, useState, type FormEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import type { AutopilotAgentTrigger, AutopilotManagedAgent, AutopilotPublishPreview } from "../../api/generated/models";
import { environmentDependencies } from "../../components/fusion-agents/environment-capability-editor";
import {
  emptyManagedAgentDraft,
  ManagedAgentCreateScaffold,
} from "../../components/fusion-agents/editor/managed-agent-create-form";
import { ManagedAgentDetail, managedAgentTab, type ManagedAgentTab } from "../../components/fusion-agents/editor/managed-agent-detail";
import { ManagedAgentDeleteDialog } from "../../components/fusion-agents/managed-agent-delete-dialog";
import { normalizeManagedAgentSkillRefs } from "../../components/fusion-agents/managed-agent-step-define";
import { useAgentsHref } from "../../components/fusion-agents/primitives";
import { ManagedAgentPublishDialog } from "../../components/fusion-agents/publication/managed-agent-publish-dialog";
import { PageColumn, PageFrame, PageHeader, PageState } from "../../components/product/page";
import { CreationModeCapsule, ResourceCreationStageOne } from "../../components/resource-creation-stage-one";
import { useSettingsDraftNavigation } from "../../components/settings-draft-navigation";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import { managedAutomationLink } from "../../lib/autopilot/managed-agent-links";
import {
  useAutopilotAgent,
  usePreviewManagedAgent,
  usePublishManagedAgent,
  useSaveManagedAgent,
  useSetManagedAgentIMState,
} from "../../lib/autopilot/queries";
import { useCurrentIdentity } from "../../lib/auth-api";
import { colleagueApi } from "../../lib/colleague-api";
import { environmentVariableDrafts, resolveVariableDraft } from "../../lib/environment-variable-draft";
import { useEnvironments, useSettledCapabilities } from "../../lib/fusion-agents/api-context";
import { classifyError, describeError } from "../../lib/query-feedback";
import { createRequestId } from "../../lib/request-id";
import { useAgentCapabilityCatalog } from "../agent-capability-data";
import { hasLocalManagedAgentDraft, useManagedAgentResourceSync } from "./authoring/managed-agent-resource-sync";
import { EnvironmentDialog } from "./environment-sheet";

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
  const [params, setParams] = useSearchParams();
  const initialEmployee = isNew ? params.get("employeeId") : null;
  const automation = isNew ? managedAutomationLink(workspaceId, params) : null;

  const identity = useCurrentIdentity();
  const agentQuery = useAutopilotAgent(workspaceId, agentId);
  const envsQuery = useEnvironments();
  const capabilityCatalog = useAgentCapabilityCatalog(workspaceId);
  const saveMutation = useSaveManagedAgent(workspaceId);
  const publishMutation = usePublishManagedAgent(workspaceId);
  const previewMutation = usePreviewManagedAgent(workspaceId);
  const setIMStateMutation = useSetManagedAgentIMState(workspaceId);

  const employeesQuery = useQuery({
    queryKey: ["managed-create-employees", workspaceId, identity.data?.userId],
    queryFn: ({ signal }) => colleagueApi.list({ ownerId: identity.data?.userId ?? "", workspaceId, page: 1, size: 100, kind: "professional" }, signal),
    enabled: Boolean(isNew && workspaceId && identity.data?.userId),
    staleTime: 60_000,
    retry: false,
  });

  const tab = managedAgentTab(params.get("tab"));
  const switchTab = (next: ManagedAgentTab) => {
    setParams((previous) => {
      const updated = new URLSearchParams(previous);
      if (next === "triggers") updated.delete("tab");
      else updated.set("tab", next);
      return updated;
    });
  };

  const cancelAutomationCreate = () => {
    if (automation) navigate(automation.returnTo, { replace: true, state: { managedAgentCreation: automation } });
  };

  const [preview, setPreview] = useState<{ agentId: string; result: AutopilotPublishPreview; key: string; agent: AutopilotManagedAgent }>();
  const [previewConflict, setPreviewConflict] = useState(false);
  const [baseline, setBaseline] = useState("");
  const [draft, setDraft] = useState<AutopilotManagedAgent>(() => emptyManagedAgentDraft(workspaceId, initialEmployee));
  const [validationError, setValidationError] = useState("");
  const [hydratedId, setHydratedId] = useState<string>(() => (isNew ? "__new__" : "__init__"));
  const [envDialog, setEnvDialog] = useState<{ mode: "create" | "edit"; addKeys?: string[] } | null>(null);
  const [deleting, setDeleting] = useState(false);

  const busy =
    saveMutation.isPending ||
    previewMutation.isPending ||
    publishMutation.isPending ||
    setIMStateMutation.isPending;
  const hasUnsavedFields = draft.id ? JSON.stringify(draft) !== baseline : hasLocalManagedAgentDraft(draft);
  const { allowNavigation } = useSettingsDraftNavigation(!isNew && hasUnsavedFields, !isNew && busy);

  useEffect(() => {
    if (isNew || preview) return;
    if (
      agentQuery.data &&
      (hydratedId !== agentQuery.data.id ||
        (agentQuery.data.revision >= draft.revision &&
          JSON.stringify(draft) === baseline &&
          JSON.stringify(agentQuery.data) !== baseline))
    ) {
      setDraft(agentQuery.data);
      setBaseline(JSON.stringify(agentQuery.data));
      setHydratedId(agentQuery.data.id);
    }
  }, [agentQuery.data, baseline, draft, hydratedId, isNew, preview]);

  const employees = employeesQuery.data?.items ?? [];
  useEffect(() => {
    if (!isNew || !initialEmployee || !employees.length) return;
    const matched = employees.find((item) => item.id === initialEmployee);
    if (!matched) return;
    setDraft((prev) => ({
      ...prev,
      sourceMode: "employee",
      employeeRefId: matched.id,
      name: prev.name.trim() ? prev.name : matched.name,
      responsibility: prev.responsibility?.trim() ? prev.responsibility : matched.responsibility,
    }));
  }, [employees, initialEmployee, isNew]);

  const creation = useManagedAgentResourceSync({ workspaceId, isNew, draft, setDraft });
  const resourceSessionRef = useRef(creation.resourceSession);
  resourceSessionRef.current = creation.resourceSession;
  const workspaceMcpRefStrings = (draft.mcpBindings ?? [])
    .filter((b) => b.credentialMode !== "obo" && b.credentialMode !== "bot")
    .map((b) => b.mcpId.trim())
    .filter((ref) => ref.startsWith("mcp/"));
  const settledCapabilities = useSettledCapabilities(workspaceMcpRefStrings);

  if (!isNew && (agentQuery.isLoading || (agentQuery.isSuccess && hydratedId !== agentId))) {
    return (
      <PageFrame>
        <PageColumn variant="settings">
          <PageState kind="loading" title={t("common.loading")} />
        </PageColumn>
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
            action={
              <Button variant="outline" onClick={() => void agentQuery.refetch()}>
                {t("common.retry")}
              </Button>
            }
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
          back={{ label: t("autopilot.agents.simplifiedTitle"), to: href("managed") }}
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
  const selectedEnv = environments.find((e) => e.id === draft.environmentId) ?? environments[0] ?? null;
  const requiredDeps = environmentDependencies(
    workspaceMcpRefStrings.map((ref) => ({ kind: "mcp" as const, ref })),
    settledCapabilities.data?.capabilities ?? [],
  );
  const missingEnvKeys = requiredDeps
    .filter((dep) => {
      if (!selectedEnv) return true;
      const inValues = (selectedEnv.values ?? []).some((v) => v.key === dep.key);
      if (inValues) return false;
      return resolveVariableDraft(dep.key, environmentVariableDrafts(selectedEnv.variables ?? [])).missing.length > 0;
    })
    .map((dep) => dep.key);

  const validateAndBuildPayload = (override?: Partial<AutopilotManagedAgent>): AutopilotManagedAgent | null => {
    const merged = { ...draft, ...override };
    const cleanName = merged.name.trim();
    if (!cleanName) {
      setValidationError(t("autopilot.editor.validationMissing"));
      requestAnimationFrame(() => document.getElementById("ma-name")?.focus());
      return null;
    }
    const cleanEmpId = merged.employeeRefId?.trim() ?? "";
    return {
      ...merged,
      workspaceId,
      name: cleanName,
      slug: merged.slug.trim(),
      sourceMode: cleanEmpId ? "employee" : merged.sourceMode,
      employeeRefId: cleanEmpId || undefined,
      responsibility: merged.responsibility?.trim(),
      model: merged.model?.trim(),
      instructions: merged.instructions?.trim(),
      skills: normalizeManagedAgentSkillRefs(merged.skills, capabilityCatalog.data ?? []),
    };
  };

  const applySavedDraft = (saved: AutopilotManagedAgent) => {
    setPreviewConflict(false);
    setDraft(saved);
    setBaseline(JSON.stringify(saved));
    setHydratedId(saved.id);
    resourceSessionRef.current?.notifyCreated({
      resourceKind: "managed_agent",
      resourceId: saved.id,
      receipt: { workspaceId, revision: saved.revision },
    });
  };

  const handleCreateSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const payload = validateAndBuildPayload();
    if (!payload) return;
    saveMutation.mutate(
      { agent: payload, expectedRevision: draft.revision },
      {
        onSuccess: (saved) => {
          applySavedDraft(saved);
          if (isNew && !automation) navigate(href(`managed/${saved.id}`), { replace: true });
        },
      },
    );
  };

  const handleSaveAndPreview = () => {
    const payload = validateAndBuildPayload();
    if (!payload) return;
    publishMutation.reset();
    previewMutation.reset();
    saveMutation.mutate(
      { agent: payload, expectedRevision: draft.revision },
      {
        onSuccess: (saved) => {
          applySavedDraft(saved);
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
        },
      },
    );
  };

  const confirmPublish = () => {
    if (!preview) return;
    publishMutation.mutate(
      {
        agentId: preview.agentId,
        expectedDraftRevision: preview.result.draftRevision,
        previewDigest: preview.result.previewDigest,
        idempotencyKey: preview.key,
      },
      {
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
            navigate(automation.returnTo, {
              replace: true,
              state: {
                managedAgentCreation: {
                  ...automation,
                  version: version.version,
                  agentId: version.agentId,
                  name: version.snapshot.name,
                },
              },
            });
          } else if (isNew) {
            navigate(href(`managed/${version.agentId}`), { replace: true });
          }
        },
      },
    );
  };

  const savePatch = async (nextPatch: Partial<AutopilotManagedAgent>): Promise<AutopilotManagedAgent> => {
    const payload = validateAndBuildPayload(nextPatch);
    if (!payload) throw new Error(t("autopilot.editor.validationMissing"));
    const saved = await saveMutation.mutateAsync({ agent: payload, expectedRevision: draft.revision });
    applySavedDraft(saved);
    return saved;
  };

  const saveTriggers = async (nextTriggers: AutopilotAgentTrigger[]): Promise<AutopilotManagedAgent> =>
    savePatch({ triggers: nextTriggers });

  const toggleIM = async (provider: string, enabled: boolean): Promise<void> => {
    const updated = await setIMStateMutation.mutateAsync({ agentId: draft.id, provider, enabled });
    applySavedDraft(updated);
  };

  const mutationErr = saveMutation.error ?? previewMutation.error ?? setIMStateMutation.error;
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

  const canSwitchCreationMode =
    isNew && !automation && !creation.selectedChildDraft && !hasUnsavedFields && !draft.id && !(creation.resourceSession?.controller.drafts.length);

  return (
    <PageFrame className="@container">
      <PageColumn variant="settings">
        {isNew ? (
          <>
            <PageHeader
              back={
                automation
                  ? { label: t("automation.managedAgent.backToFlow"), to: automation.returnTo, onClick: (e) => { e.preventDefault(); cancelAutomationCreate(); } }
                  : { label: t("autopilot.agents.simplifiedTitle"), to: href("managed") }
              }
              title={t("autopilot.create.title")}
              description={t("autopilot.create.subtitle")}
              actions={canSwitchCreationMode ? <CreationModeCapsule value="form" onValueChange={(next) => { if (next === "assistant") creation.returnToAssistant(); }} /> : undefined}
            />
            <ManagedAgentCreateScaffold
              workspaceId={workspaceId}
              draft={draft}
              employees={employees}
              employeesPending={employeesQuery.isPending}
              automation={automation}
              creation={creation}
              busy={busy}
              savePending={saveMutation.isPending}
              previewPending={previewMutation.isPending}
              feedback={feedback}
              onPatch={patch}
              onSubmit={handleCreateSubmit}
              onSaveAndPreview={handleSaveAndPreview}
            />
          </>
        ) : (
          <ManagedAgentDetail
            draft={draft}
            missingEnvKeys={missingEnvKeys}
            hasWorkspaceMcps={workspaceMcpRefStrings.length > 0}
            busy={busy}
            tab={tab}
            onTab={switchTab}
            feedback={feedback}
            onSavePatch={savePatch}
            onSaveTriggers={saveTriggers}
            onToggleIM={toggleIM}
            onAgentUpdated={applySavedDraft}
            onOpenCredentials={(addKeys) => {
              const empId = draft.employeeSource?.employeeId ?? (draft.sourceMode === "employee" ? draft.employeeRefId : "") ?? "";
              if (empId) {
                const returnTo = href(`managed/${draft.id}`);
                navigate(`/w/${encodeURIComponent(workspaceId)}/connectors?scope=shared&employeeId=${encodeURIComponent(empId)}&returnTo=${encodeURIComponent(returnTo)}`);
                return;
              }
              setEnvDialog({ mode: selectedEnv ? "edit" : "create", addKeys });
            }}
            onDelete={() => setDeleting(true)}
          />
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
                void savePatch({ environmentId: savedEnvironment.id });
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
