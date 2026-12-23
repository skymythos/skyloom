import { useAuthoringDraft } from "../lib/use-authoring-draft";
import { useCallback, useMemo, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { parseDocument, stringify } from "yaml";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearchParams } from "react-router-dom";
import { Upload } from "lucide-react";
import { PageBackLink, PageColumn, PageFrame, PageHeader, PageState } from "../components/product/page";
import { StandaloneCreationStageOne, resourceCreationStageOneConfig } from "../components/resource-creation-stage-one";
import { TaskCreationAssistant } from "../components/task-creation-assistant";
import { useHasTaskCreationStageOneHost, useTaskCreationBinding } from "../components/task-creation-context";
import { SelectControl } from "../components/ui/select";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { useI18n } from "../components/use-i18n";
import { hasWorkspacePermission } from "../lib/permissions";
import { importWorkNodeArtifact, listAgentRuntimeCatalog, listAvailableModels, listCapabilities, listWorkNodeDefinitions, saveWorkNodeDraft } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import type { WorkNodeDefinition } from "../lib/types";
import { useOnboardingScope } from "./use-onboarding-scope";
import { blankWorkNode, specFromValues, valuesFromSpec, WorkNodeEditor, worknodeAgentValid, type WorkNodeValues } from "./worknode-definition-form";

type Props = { workspaceId: string; returnHref: string; detailHref: (name: string) => string; generated?: { draftKey: string; name: string; title: string } };
type CreationCatalog = ReturnType<typeof useCreationCatalog>;
type Guard = () => void;

export function useCreationCatalog(workspaceId: string) {
  const identity = useCurrentIdentity();
  const definitions = useQuery({ queryKey: ["worknode-definitions", workspaceId], queryFn: () => listWorkNodeDefinitions(workspaceId), retry: false });
  const models = useQuery({ queryKey: ["available-models", workspaceId, "worknodes"], queryFn: () => listAvailableModels(workspaceId), retry: false });
  const runtimes = useQuery({ queryKey: ["agent-runtime-catalog", workspaceId], queryFn: () => listAgentRuntimeCatalog(workspaceId), retry: false });
  const skills = useQuery({ queryKey: ["capabilities", workspaceId, "skill", "worknodes"], queryFn: () => listCapabilities({ workspaceId, kind: "skill" }), retry: false });
  const mcp = useQuery({ queryKey: ["capabilities", workspaceId, "mcp", "worknodes"], queryFn: () => listCapabilities({ workspaceId, kind: "mcp" }), retry: false });
  const required = [identity, definitions, models, runtimes];
  return {
    identity, definitions, models, runtimes, skills, mcp,
    loading: required.some(query => query.isPending),
    failed: required.some(query => query.isError && query.data === undefined),
    retry: () => { for (const query of required) void query.refetch(); },
  };
}

/** 新建只持有本地完整定义；保存或显式导入才创建执行库草稿。 */
export function WorkNodeCreatePage(props: Props) {
  const { t } = useI18n();
  const catalog = useCreationCatalog(props.workspaceId);
  const allowed = hasWorkspacePermission(catalog.identity.data, props.workspaceId, "workflow.flow:write");
  if (catalog.identity.isSuccess && !allowed) {
    return <PageFrame><PageColumn className="gap-5"><PageHeader title={t("workflow.worknodesPage.newWorknode")} description={t(props.generated ? "task.taskDetailPage.generatedWorkNodeSourceHint" : "workflow.worknodesPage.createFormHint")} back={{ label: t("cowork.agentCoworkPage.backToList"), to: props.returnHref }} /><PageState kind="error" title={t("workspaceSettings.denied")} /></PageColumn></PageFrame>;
  }
  if (catalog.failed) {
    return <PageFrame><PageColumn className="gap-5"><PageHeader title={t("workflow.worknodesPage.newWorknode")} description={t(props.generated ? "task.taskDetailPage.generatedWorkNodeSourceHint" : "workflow.worknodesPage.createFormHint")} back={{ label: t("cowork.agentCoworkPage.backToList"), to: props.returnHref }} /><PageState kind="error" title={t("feedback.loadFailed.title")} action={<Button variant="outline" onClick={catalog.retry}>{t("common.retry")}</Button>} /></PageColumn></PageFrame>;
  }
  if (catalog.loading) {
    return <PageFrame><PageColumn className="gap-5"><PageHeader title={t("workflow.worknodesPage.newWorknode")} description={t(props.generated ? "task.taskDetailPage.generatedWorkNodeSourceHint" : "workflow.worknodesPage.createFormHint")} back={{ label: t("cowork.agentCoworkPage.backToList"), to: props.returnHref }} /><PageState kind="loading" title={t("common.loading")} /></PageColumn></PageFrame>;
  }
  return <CreationForm key={`${catalog.identity.data!.userId}:${props.workspaceId}`} {...props} catalog={catalog} />;
}

function useCreationActions({ workspaceId, detailHref }: Props, userId: string, onCreated: () => void) {
  const navigate = useNavigate();
  const client = useQueryClient();
  const taskCreation = useTaskCreationBinding(workspaceId);
  const bind = useOnboardingScope(`${userId}:${workspaceId}:worknode-create`);
  const locked = useRef(false);
  const completed = (definition: WorkNodeDefinition, guard: Guard, state?: unknown) => {
    try { guard(); } catch { return; }
    flushSync(() => { taskCreation?.finish(); onCreated(); });
    const queryKey = ["worknode-definitions", workspaceId];
    client.setQueryData<WorkNodeDefinition[]>(queryKey, current => [...(current ?? []).filter(item => item.name !== definition.name), definition]);
    void client.invalidateQueries({ queryKey });
    navigate(detailHref(definition.name), { replace: true, state });
  };
  const save = useMutation({
    mutationFn: ({ draft, guard, scope }: { draft: WorkNodeValues; guard: Guard; scope: "workspace_private" | "public" }) => {
      guard();
      return saveWorkNodeDraft({ workspaceId, name: draft.name, expectedRevision: 0, scope, spec: specFromValues(draft) });
    },
    onSuccess: (definition, { guard }) => completed(definition, guard),
    onSettled: () => { locked.current = false; },
  });
  const importing = useMutation({
    mutationFn: async ({ file, guard, scope }: { file: File; guard: Guard; scope: "workspace_private" | "public" }) => {
      const text = await file.text();
      guard();
      return importWorkNodeArtifact(workspaceId, text, 0, { scope });
    },
    onSuccess: (result, { guard }) => completed(result.definition, guard, { worknodeImport: { suggestedVersion: result.suggestedVersion, missingDependencies: result.missingDependencies } }),
    onSettled: () => { locked.current = false; },
  });
  const start = (action: (guard: Guard) => void) => {
    if (locked.current) return;
    locked.current = true;
    action(bind());
  };
  return {
    save, importing, pending: save.isPending || importing.isPending,
    saveDraft: (draft: WorkNodeValues, scope: "workspace_private" | "public") => start(guard => save.mutate({ draft, guard, scope })),
    importFile: (file: File, scope: "workspace_private" | "public") => start(guard => importing.mutate({ file, guard, scope })),
  };
}

function CreationForm(props: Props & { catalog: CreationCatalog }) {
  const { workspaceId, catalog, generated } = props;
  const { t, formatError } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const hasStageOneHost = useHasTaskCreationStageOneHost();
  const [stageOneElement, setStageOneElement] = useState<HTMLElement | null>(null);
  const [manualStage, setManualStage] = useState(false);
  const blank = () => ({ ...blankWorkNode(generated?.name ?? "", generated?.title ?? "", catalog.models.data ?? [], catalog.runtimes.data ?? []), prompt: "" });
  const [draft, setDraft] = useAuthoringDraft(workspaceId, generated ? `worknode-create:${generated.draftKey}` : "worknode-create", blank);
  const actions = useCreationActions(props, catalog.identity.data!.userId, () => setDraft(blank()));
  const [scope, setScope] = useState<"workspace_private" | "public">("workspace_private");
  const duplicate = catalog.definitions.data?.some(item => item.name === draft.name);
  const nameError = duplicate ? t("workflow.worknodesPage.thisWorknodeNameAlreadyExists") : draft.name && !/^[a-z][a-z0-9-]*$/.test(draft.name) ? t("workflow.flowDesignWorkbench.useLowercaseLettersDigitsAndHyphensStart") : undefined;
  const valid = Boolean(draft.title.trim() && /^[a-z][a-z0-9-]*$/.test(draft.name) && !duplicate && worknodeAgentValid(draft, catalog.models.data ?? [], catalog.runtimes.data ?? []));
  const source = stringify({ apiVersion: "fusion.io/v1alpha1", kind: "WorkNode", metadata: { name: draft.name }, spec: specFromValues(draft) });
  const returnedFromEmployee = Boolean(searchParams.get("employeeTarget") || searchParams.get("createdEmployee"));
  const hasDraftContent = Boolean(draft.name.trim() || draft.title.trim() || draft.prompt.trim() || draft.skills.length || draft.mcp.length);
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
    () => (inStageOne ? resourceCreationStageOneConfig("worknode", t, enterManualForm) : undefined),
    [inStageOne, t, enterManualForm],
  );
  return <PageFrame variant={inStageOne ? "workbench" : "catalog"} className={inStageOne ? "pb-6" : undefined}>
    <PageColumn className={inStageOne ? "flex min-h-0 flex-1 flex-col" : "gap-5"}>
      {!inStageOne && <PageHeader title={t("workflow.worknodesPage.newWorknode")} description={t(generated ? "task.taskDetailPage.generatedWorkNodeSourceHint" : "workflow.worknodesPage.createFormHint")} back={{ label: t("cowork.agentCoworkPage.backToList"), to: props.returnHref }} />}
      <TaskCreationAssistant workspaceId={workspaceId} kind="worknode" source={source} scope={scope} disabled={actions.pending} stageOneElement={stageOneElement} stageOneConfig={stageOneConfig} onApplied={enterManualForm} onSource={yaml => { const value = parseDocument(yaml).toJS({ maxAliasCount: 0 }); setDraft(valuesFromSpec(value.metadata.name, value.spec, draft)); actions.save.reset(); }}>
        {stageOneConfig ? (
          hasStageOneHost ? (
            <div className="flex min-h-0 flex-1 flex-col">
              <div className="mb-2">
                <PageBackLink to={props.returnHref}>{t("cowork.agentCoworkPage.backToList")}</PageBackLink>
              </div>
              <div ref={setStageOneElement} data-slot="resource-creation-stage-one" className="flex min-h-96 min-w-0 flex-1 flex-col" />
            </div>
          ) : (
            <StandaloneCreationStageOne config={stageOneConfig} back={{ label: t("cowork.agentCoworkPage.backToList"), to: props.returnHref }} />
          )
        ) : (
          <div className="grid min-w-0 gap-5" role="region" aria-label={t("workflow.worknodesPage.createForm")}>
            {!generated && <label className="grid max-w-sm gap-2 text-xs">{t("template.lifecycle.scope")}<SelectControl placeholder={t("template.lifecycle.scope")} ariaLabel={t("template.lifecycle.scope")} value={scope} disabled={actions.pending} options={[{ value: "workspace_private", label: t("template.lifecycle.workspace") }, { value: "public", label: t("template.lifecycle.public") }]} onChange={value => setScope(value as "workspace_private" | "public")} /></label>}
            <fieldset disabled={actions.pending} className="min-w-0">
              <WorkNodeEditor workspaceId={workspaceId} disabled={actions.pending} identityEditable nameError={nameError} value={draft} skills={catalog.skills.data ?? []} mcpServers={catalog.mcp.data ?? []} models={catalog.models.data ?? []} runtimes={catalog.runtimes.data ?? []} capabilitiesLoading={catalog.skills.isPending || catalog.mcp.isPending} capabilitiesError={catalog.skills.isError || catalog.mcp.isError} onChange={patch => { setDraft(current => ({ ...current, ...patch })); actions.save.reset(); }} />
            </fieldset>
            {(actions.save.isError || actions.importing.isError) && <p role="alert" className="text-xs text-destructive">{formatError(actions.save.error ?? actions.importing.error, "workflow.worknodesPage.worknodeRegistryOperationFailed")}</p>}
            <CreationFooter scope={scope} returnHref={props.returnHref} actions={actions} valid={valid} onSave={() => actions.saveDraft({ ...draft, title: draft.title.trim() }, scope)} />
          </div>
        )}
      </TaskCreationAssistant>
    </PageColumn>
  </PageFrame>;
}

function CreationFooter({ scope, returnHref, actions, valid, onSave }: { scope: "workspace_private" | "public"; returnHref: string; actions: ReturnType<typeof useCreationActions>; valid: boolean; onSave: () => void }) {
  const { t } = useI18n();
  return <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4">
    <label className="flex cursor-pointer items-center gap-2 text-xs text-muted-foreground focus-within:ring-2 focus-within:ring-ring"><Upload className="size-3.5" />{t(actions.importing.isPending ? "workflow.flowsPage.importing" : "workflow.worknodesPage.importWorknodeYaml")}<Input type="file" accept=".yaml,.yml,application/yaml,text/yaml" aria-label={t("workflow.worknodesPage.importWorknodeYaml")} className="sr-only" disabled={actions.pending} onChange={event => { const file = event.target.files?.[0]; if (file) actions.importFile(file, scope); event.currentTarget.value = ""; }} /></label>
    <div className="flex items-center gap-2">
      <Button asChild variant="outline" disabled={actions.pending}><Link to={returnHref} onClick={event => { if (actions.pending) event.preventDefault(); }}>{t("common.cancel")}</Link></Button>
      <Button disabled={!valid || actions.pending} onClick={() => { if (valid) onSave(); }}>{t(actions.save.isPending ? "common.saving" : "template.lifecycle.save")}</Button>
    </div>
  </div>;
}
