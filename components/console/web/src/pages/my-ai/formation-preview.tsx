import { PageField, PageSection, PageState } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import type { LearningOperation } from "../../store/colleague-store";
import { formationSourceKey } from "./formation-sources";

export function FormationPreview({ operation, pending, enabled, onConfirm, training = false }: { operation: LearningOperation; pending: boolean; enabled: boolean; onConfirm: () => void; training?: boolean }) {
  const { t } = useI18n();
  const plan = operation.plan;
  const sources = new Map(operation.sourceDetails?.map(source => [formationSourceKey(source), source]));
  if (!plan) return <PageState kind="error" title={t("formationFlow.missingPlan")} />;
  const sourcesAvailable = plan.skills.every(skill => skill.sourceKeys.length > 0 && skill.sourceKeys.every(key => sources.get(key)?.available === true));
  return <PageSection title={t(training ? "employee.workbench.trainPreview" : "formationFlow.preview")} description={t(training ? "resourceLifecycle.trainingPreview" : "formationFlow.previewHint")}>
    <PageField label={t("formationFlow.name")}>{plan.name}</PageField>
    <PageField label={t("formationFlow.responsibility")} alignTop><p className="whitespace-pre-wrap break-words text-sm">{plan.responsibility}</p></PageField>
    <h3 className="mb-3 mt-5 text-xs font-semibold">{t("formationFlow.skillsTitle")}</h3>
    {!plan.skills.length && <p className="text-xs text-muted-foreground">{t("formationFlow.noSkills")}</p>}
    <ol className="divide-y divide-border">
      {plan.skills.map((skill, index) => <li key={`${index}:${skill.name}`} className="py-4 first:pt-0">
        <h4 className="text-sm font-medium">{skill.name}</h4>
        <p className="mt-1 whitespace-pre-wrap break-words text-xs text-muted-foreground">{skill.description}</p>
        <ul className="mt-3 space-y-2 border-l border-border pl-3">{skill.sourceKeys.map(key => {
          const source = sources.get(key);
          return <li key={key} className="text-xs"><p>{source ? `${source.employeeName} · ${source.title} · ${t("formationFlow.sourceVersion", { revision: source.revision })}` : t("formationFlow.missingSource")}</p></li>;
        })}</ul>
      </li>)}
    </ol>
    {!sourcesAvailable && <p role="alert" className="mt-4 text-xs text-destructive">{t("formationFlow.sourceUnavailable")}</p>}
    {!enabled && <p role="alert" className="mt-4 text-xs text-destructive">{t("formationFlow.unavailable")}</p>}
    <div className="mt-5"><Button disabled={pending || !enabled || !sourcesAvailable || !plan.skills.length} onClick={onConfirm}>{pending ? t("formationFlow.submitting") : t(training ? "resourceLifecycle.trainingConfirm" : "formationFlow.confirm")}</Button></div>
  </PageSection>;
}
