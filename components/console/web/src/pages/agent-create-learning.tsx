import { useEffect, useId, useState } from "react";
import { PageFormField, PageSection, PageState } from "../components/product/page";
import { AssistantTextarea } from "../components/assistant-textarea";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { Disclosure } from "../components/ui/disclosure";
import { useI18n } from "../components/use-i18n";
import type { EmployeeDraftPatch } from "../components/employee/employee-draft-context";
import { colleagueApi } from "../lib/colleague-api";
import { colleagueFailure, type ColleagueScope, type LearningOperation } from "../store/colleague-store";
import { useFormationController } from "./my-ai/formation-controller";
import { FormationSources } from "./my-ai/formation-sources";
import { FormationSourceDetails } from "./my-ai/formation-source-details";

type LearningState = ReturnType<typeof useFormationController>;
function planDraft(operation: LearningOperation): EmployeeDraftPatch {
  const plan = operation.plan!;
  const sources = (operation.sourceDetails ?? []).map(source => `${source.title}\n${source.content}`);
  return { displayName: plan.name, description: plan.responsibility, instructions: [plan.responsibility, ...sources].filter(Boolean).join("\n\n") };
}
function canUsePlan(operation: LearningOperation) {
  return operation.status === "awaiting_confirmation" && !operation.training && Boolean(operation.plan) && Boolean(operation.sourceDetails?.length) && operation.sourceDetails!.every(source => source.available);
}

/** 分析只读取所选经验；应用方案仅更新当前表单，页面保存前不发布或雇佣员工。 */
export function AgentCreateLearning({ scope, active, dirty, onUse }: { scope: ColleagueScope; active: boolean; dirty: boolean; onUse: (patch: EmployeeDraftPatch) => void }) {
  const { t } = useI18n();
  const state = useFormationController(scope, colleagueApi);
  const [pending, setPending] = useState<EmployeeDraftPatch>();
  useEffect(() => { if (!active) setPending(undefined); }, [active]);
  function usePlan() {
    if (!active || !state.operation || !canUsePlan(state.operation)) return;
    const patch = planDraft(state.operation);
    if (dirty) setPending(patch); else onUse(patch);
  }
  return <div className="grid min-w-0 gap-6">
    {state.operationId ? <LearningResult state={state} onUse={usePlan} /> : <LearningSelection state={state} scope={scope} />}
    <Dialog open={active && Boolean(pending)} title={t("agentCreate.replaceDraftTitle")} onClose={() => setPending(undefined)} footer={<><Button variant="outline" onClick={() => setPending(undefined)}>{t("agentCreate.cancel")}</Button><Button onClick={() => { if (pending && active) onUse(pending); setPending(undefined); }}>{t("agentCreate.replaceDraft")}</Button></>}><p className="text-sm text-muted-foreground">{t("agentCreate.replaceDraftHelp")}</p></Dialog>
  </div>;
}

function LearningSelection({ state, scope }: { state: LearningState; scope: ColleagueScope }) {
  const { t } = useI18n();
  const id = useId();
  return <>
    <PageSection><PageFormField label={t("formationFlow.goal")} htmlFor={id} hint={t("formationFlow.goalHint")}><AssistantTextarea id={id} value={state.goal} maxLength={4000} disabled={state.busy} onValueChange={state.setGoal} assistanceLabel={t("formationFlow.goal")} purpose="responsibility" placeholder={t("formationFlow.goalPlaceholder")} /></PageFormField></PageSection>
    <FormationSources scope={scope} api={colleagueApi} selected={state.selected} onChange={state.setSelected} disabled={state.busy} />
    {state.analysis.isError && <p role="alert" className="text-xs text-destructive">{colleagueFailure(state.analysis.error, t)}</p>}
    <div><Button type="button" disabled={!state.goal.trim() || !state.selected.length || state.busy} onClick={() => state.submit(() => state.analysis.mutate())}>{t(state.busy ? "formationFlow.submitting" : "formationFlow.analyze")}</Button></div>
  </>;
}

function LearningResult({ state, onUse }: { state: LearningState; onUse: () => void }) {
  const { t } = useI18n();
  if (state.query.isError) return <PageState kind="error" title={t("formationFlow.operationLoadFailed")} description={colleagueFailure(state.query.error, t)} action={<Button variant="outline" onClick={() => void state.query.refetch()}>{t("formationFlow.reload")}</Button>} />;
  const operation = state.operation;
  if (!operation) return <PageState kind="loading" title={t("formationFlow.loading")} />;
  const analyzing = ["pending", "running"].includes(operation.status);
  return <>
    <PageSection title={t("formationFlow.goal")}><p className="whitespace-pre-wrap text-sm">{operation.goal}</p></PageSection>
    <FormationSourceDetails sources={operation.sourceDetails ?? []} />
    {canUsePlan(operation) ? <LearningPlanPreview operation={operation} busy={state.busy} onUse={onUse} onReselect={() => void state.reselect()} /> : <PageState kind={analyzing ? "loading" : "error"} title={t(analyzing ? "formationFlow.loading" : "agentCreate.learningNotReady")} description={operation.errors.join("\n")} action={state.canReselect ? <Button variant="outline" disabled={state.busy} onClick={() => void state.reselect()}>{t("formationFlow.reselect")}</Button> : undefined} />}
  </>;
}

function LearningPlanPreview({ operation, busy, onUse, onReselect }: { operation: LearningOperation; busy: boolean; onUse: () => void; onReselect: () => void }) {
  const { t } = useI18n();
  const plan = operation.plan!;
  return <>
    <PageSection title={t("agentCreate.learningReady")} description={t("agentCreate.learningPreviewHint")}><div className="grid gap-3 text-sm"><strong>{plan.name}</strong><p className="whitespace-pre-wrap">{plan.responsibility}</p>{plan.skills.map(skill => <div key={skill.name}><p className="font-medium">{skill.name}</p><p className="text-xs text-muted-foreground">{skill.description}</p></div>)}</div></PageSection>
    <Disclosure title={t("agentCreate.previewInstructions")}><p className="whitespace-pre-wrap text-sm">{planDraft(operation).instructions}</p></Disclosure>
    <div className="flex items-center justify-between gap-3"><Button variant="outline" disabled={busy} onClick={onReselect}>{t("formationFlow.reselect")}</Button><Button disabled={busy} onClick={onUse}>{t("agentCreate.useLearning")}</Button></div>
  </>;
}
