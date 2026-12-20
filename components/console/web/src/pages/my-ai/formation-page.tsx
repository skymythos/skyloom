import { PageColumn, PageFormField, MyAiPageFrame as PageFrame, PageHeader, PageSection, PageState } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { AssistantTextarea } from "../../components/assistant-textarea";
import { useI18n } from "../../components/use-i18n";
import { colleagueFailure, type ColleagueApi, type ColleagueScope, type Employee } from "../../store/colleague-store";
import { useFormationController } from "./formation-controller";
import { FormationSteps } from "./formation-steps";
import { FormationSources } from "./formation-sources";
import { FormationPreview } from "./formation-preview";
import { FormationSourceDetails } from "./formation-source-details";
import { FormationProgressPanel } from "./formation-progress";

/** 分析只产生方案；已受理操作由 URL 标识恢复，页面加载不会提交写请求。 */
export function FormationPage({ scope, api, trainingEmployee }: { scope: ColleagueScope; api: ColleagueApi; trainingEmployee?: Employee }) {
  const { t } = useI18n();
  const { goal, setGoal, selected, setSelected, operationId, query, operation, analysis, command, busy, submit, reselect, canReselect } = useFormationController(scope, api, trainingEmployee);
  const title = t(trainingEmployee ? "employee.workbench.train" : "formationFlow.title");
  const workspacePath = `/w/${encodeURIComponent(scope.workspaceId)}/my-ai`;
  const backTo = trainingEmployee ? `${workspacePath}?section=employees&employee=${encodeURIComponent(trainingEmployee.id)}&tab=overview` : `${workspacePath}?section=creations`;
  if (operation?.training && !operation.employeeId) return <PageState kind="error" title={t("employee.workbench.trainingTargetMissing")} />;
  if (operation && Boolean(operation.training) !== Boolean(trainingEmployee)) return <PageState kind="loading" title={t("formationFlow.loading")} />;
  return <section className="h-full min-h-0 min-w-0 overflow-auto" aria-label={title}>
    <PageFrame><PageColumn className="gap-5">
      <PageHeader title={title} description={t(trainingEmployee ? "resourceLifecycle.trainingDescription" : "formationFlow.description")} back={{ label: t(trainingEmployee ? "employee.workbench.backEmployee" : "formationFlow.back"), to: backTo }} />
      {trainingEmployee && <p className="text-sm">{t("employee.workbench.target")} · {trainingEmployee.name}</p>}
      <FormationSteps training={Boolean(trainingEmployee)} operation={operation} hasGoal={Boolean(goal.trim())} />
      {!operationId ? <form className="grid min-w-0 gap-6" onSubmit={event => { event.preventDefault(); if (goal.trim() && selected.length && api.formationSources) submit(() => analysis.mutate()); }}>
        <PageSection>
          <PageFormField label={t(trainingEmployee ? "employee.workbench.trainGoal" : "formationFlow.goal")} htmlFor="formation-goal" hint={t("formationFlow.goalHint")}><AssistantTextarea id="formation-goal" required maxLength={4000} value={goal} disabled={busy} placeholder={t("formationFlow.goalPlaceholder")} onValueChange={setGoal} assistanceLabel={t(trainingEmployee ? "employee.workbench.trainGoal" : "formationFlow.goal")} purpose="responsibility" /></PageFormField>
        </PageSection>
        <FormationSources scope={scope} api={api} selected={selected} onChange={setSelected} disabled={busy} />
        <p className="text-xs text-muted-foreground">{t(trainingEmployee ? "employee.workbench.trainCredentials" : "formationFlow.credentials")}</p>
        {analysis.isError && <p role="alert" className="text-xs text-destructive">{colleagueFailure(analysis.error, t)}</p>}
        <div><Button type="submit" disabled={!goal.trim() || !selected.length || !api.formationSources || busy}>{busy ? t("formationFlow.submitting") : t(trainingEmployee ? "employee.workbench.trainAnalyze" : "formationFlow.analyze")}</Button></div>
      </form> : <>
        {query.isPending && !operation && <PageState kind="loading" title={t("formationFlow.loading")} />}
        {query.isError && <PageState kind="error" title={t("formationFlow.operationLoadFailed")} description={colleagueFailure(query.error, t)} action={<Button variant="outline" onClick={() => void query.refetch()}>{t("formationFlow.reload")}</Button>} />}
        {operation && <>
          <PageSection title={t(trainingEmployee ? "employee.workbench.trainGoal" : "formationFlow.goal")} actions={canReselect ? <Button variant="outline" disabled={busy} onClick={() => void reselect()}>{t("formationFlow.reselect")}</Button> : undefined}><p className="whitespace-pre-wrap break-words text-sm">{operation.goal}</p></PageSection>
          <FormationSourceDetails sources={operation.sourceDetails ?? []} />
          {operation.status === "awaiting_confirmation" && <FormationPreview training={Boolean(trainingEmployee)} operation={operation} pending={busy} enabled={Boolean(api.confirmFormation) && !query.isError} onConfirm={() => submit(() => command.mutate())} />}
          <FormationProgressPanel trainingReturnTo={trainingEmployee ? backTo : undefined} operation={operation} pending={busy || query.isError} error={command.isError ? colleagueFailure(command.error, t) : undefined} onRetry={() => submit(() => command.mutate())} />
          {command.isError && <div><Button variant="outline" disabled={query.isFetching || busy} onClick={() => void query.refetch()}>{t("formationFlow.reloadStatus")}</Button></div>}
          <p className="text-xs text-muted-foreground">{t(trainingEmployee ? "employee.workbench.trainCredentials" : "formationFlow.credentials")}</p>
        </>}
      </>}
    </PageColumn></PageFrame>
  </section>;
}
