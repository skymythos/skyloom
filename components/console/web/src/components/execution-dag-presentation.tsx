import { useI18n } from "./use-i18n";
import { translate, type Translator } from "../lib/i18n";
import { cva } from "class-variance-authority";
import { CheckCircle2, Circle, Clock3, LoaderCircle, RotateCcw, TriangleAlert } from "lucide-react";
import type { StageSnapshot, StageStatus } from "../lib/types";

export const executionDagCanvasClassName = "rounded-xl border border-console-separator-soft text-border-strong bg-[radial-gradient(currentColor_0.7px,transparent_0.7px)] bg-[size:16px_16px]";

/** Workflow 与 Chat 共用节点外观；只有 Workflow 提供选中和点击状态。 */
export const executionNodeVariants = cva(
  "grid h-12 w-31.5 grid-cols-[16px_minmax(0,1fr)] items-center gap-2 rounded-lg border border-border bg-surface-raised/95 px-2 py-1.5 text-left text-2xs font-normal leading-normal whitespace-normal text-muted-foreground shadow-console-card",
  { variants: {
    status: {
      pending: "", running: "", superseded: "",
      completed: "[&_[data-slot=execution-stage-status]]:text-foreground",
      failed: "[&_[data-slot=execution-stage-status]]:text-destructive",
    },
    current: { true: "border-muted-foreground" },
    attention: { true: "[&_[data-slot=execution-stage-status]]:text-warning" },
    inspected: { true: "border-foreground bg-foreground text-surface-raised shadow-console-popover [&_[data-slot=execution-stage-status]]:text-surface-raised [&_small]:text-surface-raised [&_strong]:text-surface-raised" },
    interactive: { true: "transition hover:-translate-y-px hover:border-muted-foreground hover:bg-surface-raised/95 hover:text-muted-foreground" },
  }, compoundVariants: [
    { inspected: true, interactive: true, className: "hover:bg-foreground hover:text-surface-raised" },
  ] },
);

function statusLabels(t: Translator = (key, values) => translate("zh-CN", key, values)) { return {
  pending: t("workflow.executionDagPresentation.notStarted"), running: t("workflow.executionDagPresentation.running"), completed: t("environment.agentEnvironmentOnboarding.completed"), failed: t("task.taskListPage.failed"), superseded: t("workflow.executionDagPresentation.superseded"),
}; }

export function ExecutionNodeContent({ stage, sequence, current, attentionLabel }: {
  stage: StageSnapshot;
  sequence: number;
  current?: boolean;
  attentionLabel?: string;
}) {
  const { t } = useI18n();
  return <>
    {attentionLabel ? <Clock3 data-slot="execution-stage-status" size={17} /> : <StageQueueStatus status={stage.status} />}
    <span className="grid min-w-0 gap-0.5">
      <small className="font-mono text-3xs font-normal leading-[1.15] uppercase">
        {String(sequence).padStart(2, "0")}{attentionLabel ? ` · ${attentionLabel}` : current && stage.status === "running" ? t("workflow.detail.live") : ""}
      </small>
      <strong className="truncate text-2xs font-semibold text-console-secondary" title={stage.title}>{stage.title}</strong>
      <span className="sr-only">{attentionLabel ?? statusLabels(t)[stage.status]}</span>
    </span>
  </>;
}

export function StageQueueStatus({ status }: { status: StageStatus }) {
  if (status === "completed") return <CheckCircle2 data-slot="execution-stage-status" size={17} />;
  if (status === "running") return <LoaderCircle className="animate-spin" data-slot="execution-stage-status" size={17} />;
  if (status === "failed") return <TriangleAlert data-slot="execution-stage-status" size={17} />;
  if (status === "superseded") return <RotateCcw data-slot="execution-stage-status" size={17} />;
  return <Circle data-slot="execution-stage-status" size={17} />;
}
