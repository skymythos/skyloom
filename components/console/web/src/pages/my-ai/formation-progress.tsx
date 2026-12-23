import { ResourceActionLink } from "../../components/resource-actions";
import { PageField, PageSection } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import type { Translator } from "../../lib/i18n";
import type { LearningOperation } from "../../store/colleague-store";

export const formationSettled = (operation: LearningOperation) => ["awaiting_confirmation", "completed", "failed", "partial", "needs_validation"].includes(operation.status);

function formationStatus(operation: LearningOperation, t: Translator) {
  const keys = { pending: "formationFlow.pending", running: "formationFlow.running", waiting_source: "formationFlow.waiting_source", needs_validation: "formationFlow.validation", awaiting_confirmation: "formationFlow.awaitingConfirmation", partial: "formationFlow.partial", completed: "formationFlow.completed", failed: "formationFlow.failed" } as const;
  return t(keys[operation.status]);
}

export function FormationProgressPanel({ operation, pending, error, onRetry, trainingReturnTo }: { operation: LearningOperation; pending: boolean; error?: string; onRetry: () => void; trainingReturnTo?: string }) {
  const { t } = useI18n();
  const value = { ...operation, ...operation.localized?.(t) };
  return <PageSection title={t(trainingReturnTo ? "employee.workbench.trainProgress" : "formationFlow.progress")}>
    <div aria-live="polite" role="status"><PageField label={t("formationFlow.status")}>{formationStatus(value, t)}</PageField><PageField label={t("formationFlow.stage")}>{value.stage}</PageField>{value.coverage && <p className="mt-3 text-xs text-muted-foreground">{value.coverage}</p>}</div>
    {value.errors.length > 0 && <ul role="alert" className="mt-4 list-inside list-disc space-y-1 text-xs text-destructive">{value.errors.map((message, index) => <li key={index}>{message}</li>)}</ul>}
    {error && <p role="alert" className="mt-3 text-xs text-destructive">{error}</p>}
    {trainingReturnTo && value.status === "completed" && <p role="status" className="mt-4 text-sm">{t(value.stageCode === "awaiting_publication" ? "resourceLifecycle.trainingNotSaved" : "resourceLifecycle.trainingSaved")}</p>}
    <h3 className="mb-2 mt-5 text-xs font-semibold">{t("formationFlow.outputs")}</h3>
    {value.outputs.length ? <ul className="space-y-2 text-sm">{value.outputs.map((output, index) => <li key={`${output.kind}:${index}`}>{output.href && !(trainingReturnTo && output.kind === "employee") ? <ResourceActionLink className="underline underline-offset-4" to={output.href}>{output.label}</ResourceActionLink> : output.label}</li>)}</ul> : <p className="text-xs text-muted-foreground">{t("formationFlow.noOutputs")}</p>}
    {value.retryable && <Button className="mt-5" variant="outline" disabled={pending} onClick={onRetry}>{pending ? t("formationFlow.submitting") : t("formationFlow.retry")}</Button>}
  </PageSection>;
}
