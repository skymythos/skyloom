import { useCallback, useMemo, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Upload } from "lucide-react";
import { parseDocument } from "yaml";
import { FlowDesignWorkbench } from "../components/flow-design-workbench";
import { StandaloneCreationStageOne, resourceCreationStageOneConfig } from "../components/resource-creation-stage-one";
import { TaskCreationAssistant } from "../components/task-creation-assistant";
import { useHasTaskCreationStageOneHost, useTaskCreationBinding } from "../components/task-creation-context";
import { PageBackLink, PageFormField, PageFormGrid, PageFrame, PageHeader, PageState } from "../components/product/page";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { Textarea } from "../components/ui/textarea";
import { useI18n } from "../components/use-i18n";
import { hasWorkspacePermission } from "../lib/permissions";
import { useClientDraftScope } from "../lib/client-draft-scope";
import { importFlowArtifact, type FlowDefinitionView } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { type WorkflowFeedback, formatWorkflowFeedback, workflowFailure } from "../lib/i18n/workflow-feedback";
import { useAuthoringDraft } from "../lib/use-authoring-draft";
import { useOnboardingScope } from "./use-onboarding-scope";

type Scope = "workspace_private" | "public";
type Props = { workspaceId: string; returnHref: string; detailHref: (name: string) => string; marketplaceContext: boolean; generated?: { draftKey: string; yaml: string } };
type Draft = { yaml: string; scope: Scope };

const blankYAML = `apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: ""\nspec:\n  title: ""\n  description: ""\n  worknodes: []\n`;
const blankDraft = (): Draft => ({ yaml: blankYAML, scope: "workspace_private" });

/** 新建页面仅维护本地草稿，明确保存时才创建服务端 Flow。 */
export function FlowCreatePage(props: Props) {
  const { t } = useI18n();
  const draftScope = useClientDraftScope(props.workspaceId);
  const identity = useCurrentIdentity();
  if (identity.isPending) return <PageFrame><PageState kind="loading" title={t("common.loading")} /></PageFrame>;
  if (identity.isError) return <PageFrame><PageState kind="error" title={t("feedback.loadFailed.title")} action={<Button variant="outline" onClick={() => void identity.refetch()}>{t("common.retry")}</Button>} /></PageFrame>;
  if (!draftScope.isActive || draftScope.workspaceId !== props.workspaceId || (draftScope.userId !== "standalone" && draftScope.userId !== identity.data.userId)) return <PageFrame><PageState kind="loading" title={t("common.loading")} /></PageFrame>;
  if (!hasWorkspacePermission(identity.data, props.workspaceId, "workflow.flow:write")) return <PageFrame><PageState kind="error" title={t("workspaceSettings.denied")} /></PageFrame>;
  return <CreationForm key={`${identity.data.userId}:${props.workspaceId}`} {...props} userId={identity.data.userId} />;
}

export function readFields(yaml: string) {
  const document = parseDocument(yaml, { keepSourceTokens: true });
  if (document.errors.length) return undefined;
  try {
    const value = document.toJS({ maxAliasCount: 0 }) as { metadata?: { name?: unknown }; spec?: { title?: unknown; description?: unknown; worknodes?: unknown } } | null;
    if (!value || typeof value !== "object" || (value.metadata && (typeof value.metadata !== "object" || Array.isArray(value.metadata))) || !value.spec || typeof value.spec !== "object" || Array.isArray(value.spec)) return undefined;
    return {
      name: typeof value.metadata?.name === "string" ? value.metadata.name : "",
      title: typeof value.spec.title === "string" ? value.spec.title : "",
      description: typeof value.spec.description === "string" ? value.spec.description : "",
      hasWorknodes: Array.isArray(value.spec.worknodes),
      assignedWorknodes: Array.isArray(value.spec.worknodes) && value.spec.worknodes.length > 0 && value.spec.worknodes.every(node => {
        const hasEmployee = typeof node?.employee?.id === "string" && Boolean(node.employee.id.trim());
        const hasTemplate = typeof node?.template?.name === "string" && Boolean(node.template.name.trim());
        const hasDirect = !hasEmployee && !hasTemplate && typeof node?.prompt === "string" && Boolean(node.prompt.trim()) && typeof node?.model === "string" && Boolean(node.model.trim());
        return Number(hasEmployee) + Number(hasTemplate) + Number(hasDirect) === 1;
      }),
    };
  } catch {
    return undefined;
  }
}

export function setField(yaml: string, path: string[], value: string) {
  const document = parseDocument(yaml, { keepSourceTokens: true });
  if (document.errors.length) return yaml;
  try {
    document.setIn(path, value);
    return document.toString({ lineWidth: 0 });
  } catch {
    return yaml;
  }
}

function CreationForm({ workspaceId, returnHref, detailHref, marketplaceContext, generated, userId }: Props & { userId: string }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const client = useQueryClient();
  const guard = useFlowCreationGuard(userId, workspaceId);
  const taskCreation = useTaskCreationBinding(workspaceId);
  const hasStageOneHost = useHasTaskCreationStageOneHost();
  const [stageOneElement, setStageOneElement] = useState<HTMLElement | null>(null);
  const [manualStage, setManualStage] = useState(false);
  const initialDraft = () => generated ? { ...blankDraft(), yaml: generated.yaml } : blankDraft();
  const [draft, setDraft] = useAuthoringDraft(workspaceId, generated ? `flow-create:${generated.draftKey}` : "flow-create", initialDraft);
  const [saving, setSaving] = useState(false);
  const [reading, setReading] = useState(false);
  const [error, setError] = useState<WorkflowFeedback>();
  const locked = useRef(false);
  const fields = useMemo(() => readFields(draft.yaml), [draft.yaml]);
  const valid = Boolean(fields?.hasWorknodes && (!generated || fields.assignedWorknodes) && /^[a-z][a-z0-9-]*$/.test(fields.name.trim()) && fields.title.trim());
  const busy = saving || reading;
  const definition: FlowDefinitionView = { workspaceId, name: "new-flow", scope: draft.scope, releases: [], tags: {}, tagRevision: 0 };
  const setYAML = (yaml: string) => { setDraft(current => ({ ...current, yaml })); setError(undefined); };
  const changeField = (path: string[], value: string) => { setDraft(current => ({ ...current, yaml: setField(current.yaml, path, value) })); setError(undefined); };
  const returnedFromEmployee = Boolean(searchParams.get("employeeTarget") || searchParams.get("createdEmployee"));
  const hasDraftContent = draft.yaml !== blankYAML;
  const inStageOne = !generated && !manualStage && searchParams.get("method") !== "form" && !returnedFromEmployee && !hasDraftContent;
  const enterManualForm = useCallback(() => {
    setManualStage(true);
    setSearchParams(previous => {
      const next = new URLSearchParams(previous);
      next.set("method", "form");
      return next;
    }, { replace: true });
  }, [setSearchParams]);
  const stageOneConfig = useMemo(
    () => (inStageOne ? resourceCreationStageOneConfig("flow", t, enterManualForm) : undefined),
    [inStageOne, t, enterManualForm],
  );

  const importFile = async (file: File) => {
    if (locked.current) return;
    locked.current = true;
    const check = guard();
    setReading(true);
    setError(undefined);
    try { const yaml = await file.text(); check(); setYAML(yaml); }
    catch (reason) { try { check(); setError(workflowFailure(reason, "workflow.flowsPage.unableToImportFlowYaml")); } catch { /* 已离开创建页 */ } }
    finally { locked.current = false; try { check(); setReading(false); } catch { /* 已离开创建页 */ } }
  };
  const create = async () => {
    if (locked.current || !valid || !fields) return;
    locked.current = true;
    const check = guard();
    setSaving(true);
    setError(undefined);
    const yaml = setField(setField(draft.yaml, ["metadata", "name"], fields.name.trim()), ["spec", "title"], fields.title.trim());
    try {
      check();
      const result = await importFlowArtifact(workspaceId, yaml, 0, { scope: draft.scope });
      check();
      const key = ["flows", workspaceId];
      client.setQueryData<FlowDefinitionView[]>(key, current => [...(current ?? []).filter(item => item.name !== result.definition.name || (item.workspaceId || workspaceId) !== workspaceId), result.definition]);
      void client.invalidateQueries({ queryKey: key, refetchType: "none" });
      client.setQueryData(["flow", workspaceId, result.definition.name, null], result.definition);
      flushSync(() => { if (taskCreation?.kind === "flow") taskCreation.finish(); setDraft(initialDraft()); });
      navigate(detailHref(result.definition.name), { replace: true, state: { flowImport: { missingDependencies: result.missingDependencies } } });
    } catch (reason) {
      try { check(); setError(workflowFailure(reason, "workflow.flowsPage.unableToCreateFlowDraft")); } catch { /* 已离开创建页 */ }
    } finally {
      locked.current = false;
      try { check(); setSaving(false); } catch { /* 已离开创建页 */ }
    }
  };

  return <PageFrame column={marketplaceContext ? "settings" : undefined} variant="workbench" className={inStageOne ? "pb-6" : "overflow-hidden pb-5"}>
    {!inStageOne && <PageHeader back={{ label: t("cowork.agentCoworkPage.backToList"), to: returnHref }} title={t("workflow.flowsPage.newFlowTemplate")} description={generated ? t("task.taskDetailPage.generatedFlowSourceHint") : undefined} actions={!taskCreation?.read().status.startsWith("awaiting_") && <Button disabled={busy || !valid} onClick={() => void create()}>{t(saving ? "workflow.flowsPage.creating" : "workflow.flowsPage.createAndEdit")}</Button>} />}
    <TaskCreationAssistant workspaceId={workspaceId} kind="flow" source={draft.yaml} scope={draft.scope} disabled={busy} stageOneElement={stageOneElement} stageOneConfig={stageOneConfig} onApplied={enterManualForm} onSource={setYAML}>
      {stageOneConfig ? (
        hasStageOneHost ? (
          <div className="flex min-h-0 flex-1 flex-col">
            <div className="mb-2">
              <PageBackLink to={returnHref}>{t("cowork.agentCoworkPage.backToList")}</PageBackLink>
            </div>
            <div ref={setStageOneElement} data-slot="resource-creation-stage-one" className="flex min-h-96 min-w-0 flex-1 flex-col" />
          </div>
        ) : (
          <StandaloneCreationStageOne config={stageOneConfig} back={{ label: t("cowork.agentCoworkPage.backToList"), to: returnHref }} />
        )
      ) : (
        <>
          {error && <p role="alert" className="mb-3 text-xs text-destructive">{formatWorkflowFeedback(t, error)}</p>}
          <FlowCreationFields workspaceOnly={Boolean(generated)} draft={draft} fields={fields} busy={busy} reading={reading} onField={changeField} onScope={value => setDraft(current => ({ ...current, scope: value }))} onImport={importFile} />
          <FlowDesignWorkbench workspaceId={workspaceId} definition={definition} editable={!busy} yaml={draft.yaml} onYAMLChange={setYAML} onSave={async () => false} saving={saving} onReload={async () => undefined} autoSave={false} assignExistingReference={Boolean(generated)} />
        </>
      )}
    </TaskCreationAssistant>
  </PageFrame>;
}

function useFlowCreationGuard(userId: string, workspaceId: string) {
  const bind = useOnboardingScope(`${userId}:${workspaceId}:flow-create`);
  const scope = useClientDraftScope(workspaceId);
  return () => {
    const mounted = bind();
    const current = scope.capture();
    return () => { mounted(); if (!current() || scope.workspaceId !== workspaceId || (scope.userId !== "standalone" && scope.userId !== userId)) throw new Error("flow_creation_scope_changed"); };
  };
}

export function FlowCreationFields({ workspaceOnly, draft, fields, busy, reading, onField, onScope, onImport }: {
  workspaceOnly?: boolean; draft: Draft; fields: ReturnType<typeof readFields>; busy: boolean; reading: boolean;
  onField: (path: string[], value: string) => void; onScope: (scope: Scope) => void; onImport: (file: File) => Promise<void>;
}) {
  const { t } = useI18n();
  return (
      <div className="@container mb-4 shrink-0">
        <PageFormGrid columns={2}>
          <PageFormField label="Flow ID" htmlFor="new-flow-id" hint={fields?.name && !/^[a-z][a-z0-9-]*$/.test(fields.name) ? t("workflow.flowDesignWorkbench.useLowercaseLettersDigitsAndHyphensStart") : undefined}><Input id="new-flow-id" value={fields?.name ?? ""} disabled={busy || !fields} onChange={event => onField(["metadata", "name"], event.target.value.toLowerCase())} placeholder="incident-response" /></PageFormField>
          <PageFormField label={t("workflow.flowsPage.name")} htmlFor="new-flow-title"><Input id="new-flow-title" aria-label={t("workflow.flowsPage.flowName")} value={fields?.title ?? ""} disabled={busy || !fields} onChange={event => onField(["spec", "title"], event.target.value)} placeholder={t("workflow.flowsPage.incidentResponse")} /></PageFormField>
          <PageFormField label={t("catalog.fusionManagedRoleForm.description")} htmlFor="new-flow-description"><Textarea id="new-flow-description" rows={2} value={fields?.description ?? ""} disabled={busy || !fields} onChange={event => onField(["spec", "description"], event.target.value)} /></PageFormField>
          {!workspaceOnly && <PageFormField label={t("template.lifecycle.scope")}><SelectControl placeholder={t("template.lifecycle.scope")} ariaLabel={t("template.lifecycle.scope")} value={draft.scope} disabled={busy} options={[{ value: "workspace_private", label: t("template.lifecycle.workspace") }, { value: "public", label: t("template.lifecycle.public") }]} onChange={value => onScope(value as Scope)} /></PageFormField>}
        </PageFormGrid>
        <label className="mt-3 inline-flex cursor-pointer items-center gap-2 text-xs text-muted-foreground focus-within:ring-2 focus-within:ring-ring"><Upload className="size-3.5" />{t(reading ? "workflow.flowsPage.importing" : "workflow.flowsPage.importFlowYaml")}<Input type="file" accept=".yaml,.yml,application/yaml,text/yaml" aria-label={t("workflow.flowsPage.importFlowYaml")} className="sr-only" disabled={busy} onChange={event => { const file = event.target.files?.[0]; if (file) void onImport(file); event.currentTarget.value = ""; }} /></label>
      </div>
  );
}
