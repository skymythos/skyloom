import { useI18n } from "../../components/use-i18n";
import type { LearningOperation } from "../../store/colleague-store";

export function FormationSteps({ operation, hasGoal, training = false }: { operation?: LearningOperation; hasGoal: boolean; training?: boolean }) {
  const { t } = useI18n();
  const current = operation ? (operation.phase === "creation" || operation.outputs.length > 0 || operation.status === "completed") ? 3 : operation.status === "awaiting_confirmation" ? 2 : 1 : hasGoal ? 1 : 0;
  const labels = training ? ["employee.workbench.trainGoal", "formationFlow.stepSources", "employee.workbench.trainPreview", "employee.workbench.trainResult"] as const : ["formationFlow.stepGoal", "formationFlow.stepSources", "formationFlow.stepPlan", "formationFlow.stepResult"] as const;
  return <ol aria-label={t(training ? "employee.workbench.trainSteps" : "formationFlow.steps")} className="grid grid-cols-4 gap-3 text-xs">
    {labels.map((label, index) => <li key={label} aria-current={index === current ? "step" : undefined} className="flex items-center gap-2 border-b border-border pb-3 text-muted-foreground aria-[current=step]:border-foreground aria-[current=step]:font-semibold aria-[current=step]:text-foreground"><span aria-hidden="true">{index + 1}</span>{t(label)}</li>)}
  </ol>;
}
