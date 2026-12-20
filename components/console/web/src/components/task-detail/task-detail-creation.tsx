import { memo } from "react";
import { CheckCircle2, ExternalLink } from "lucide-react";
import { AgentAvatar } from "../agent-avatar";
import { Button } from "../ui/button";
import { useI18n } from "../use-i18n";
import { formatDisplayVersion } from "../../lib/format-version";
import { translate, type Translator } from "../../lib/i18n";
import { formatTranslatedError } from "../../lib/i18n-errors";
import type { TaskSnapshot } from "../../lib/types";
import { cn } from "../../lib/utils";

export function creationPhaseLabel(
  t: Translator = (key, values) => translate("zh-CN", key, values),
) {
  return {
    accepted: t("task.taskDetailPage.requestAccepted"),
    freezing: t("task.taskDetailPage.freezingTaskInputs"),
    provisioning: t("task.taskDetailPage.creatingSandbox"),
    waiting_ready: t("task.taskDetailPage.waitingForRuntimeReadiness"),
    starting: t("task.taskDetailPage.startingTaskExecution"),
    done: t("task.taskDetailPage.taskCreated"),
  } as const;
}

function creationSteps(
  t: Translator = (key, values) => translate("zh-CN", key, values),
) {
  return [
    {
      phase: "accepted",
      title: t("task.taskDetailPage.acceptTask"),
      detail: t("task.taskDetailPage.writeTaskRecordAndCreationRun"),
    },
    {
      phase: "freezing",
      title: t("task.taskDetailPage.prepareExecutionInputs"),
      detail: t("task.taskDetailPage.freezeFlowModelAndGitAssembleLive"),
    },
    {
      phase: "provisioning",
      title: t("task.taskDetailPage.createSandbox"),
      detail: t("task.taskDetailPage.idempotentlyCreateAnIsolatedRuntimeFromThe"),
    },
    {
      phase: "waiting_ready",
      title: t("task.taskDetailPage.waitForSandboxRuntime"),
      detail: t("task.taskDetailPage.waitForRunnerReadinessAndCompleteRuntime"),
    },
    {
      phase: "starting",
      title: t("task.taskDetailPage.startFlowExecution"),
      detail: t("task.taskDetailPage.submitFrozenFlowExecutionToTheRunner"),
    },
  ];
}

export function formatLifecycleTime(value: string, locale: string = "zh-CN") {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "—";
  return new Intl.DateTimeFormat(locale, {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  }).format(date);
}

export const TaskInspectorContext = memo(function TaskInspectorContext({
  snapshot,
  onOpenTaskContext,
}: {
  snapshot: TaskSnapshot;
  onOpenTaskContext: () => void;
}) {
  const { t, locale } = useI18n();
  const frozenAt = formatLifecycleTime(snapshot.context.frozenAt, locale);
  return (
    <div className="grid min-w-0 w-full gap-5 overflow-x-hidden px-4 py-4.5 pb-5">
      <section className="grid gap-2">
        <span>{t("workflow.interface.execution")}</span>
        <dl className="grid gap-2 m-0">
          <div className="grid grid-cols-[72px_minmax(0,1fr)] gap-2.5 text-2xs">
            <dt className="text-muted-foreground">Flow</dt>
            <dd className="grid min-w-0 gap-0.5 m-0 text-console-secondary">
              {snapshot.flowId}
              <code
                className="truncate font-mono text-3xs leading-[1.45] text-muted-foreground"
                title={snapshot.flowVersion}
              >
                {formatDisplayVersion(snapshot.flowVersion)}
              </code>
            </dd>
          </div>
          <div className="grid grid-cols-[72px_minmax(0,1fr)] gap-2.5 text-2xs">
            <dt className="text-muted-foreground">{t("observe.analytics.model")}</dt>
            <dd className="grid min-w-0 gap-0.5 m-0 text-console-secondary">
              {snapshot.model.profile || t("workflow.worknodeInspector.notRecorded")}
              <code className="truncate font-mono text-3xs leading-[1.45] text-muted-foreground">
                {snapshot.model.providerId && snapshot.model.modelId
                  ? `${snapshot.model.providerId}/${snapshot.model.modelId}`
                  : t("workflow.detail.notResolved")}
              </code>
            </dd>
          </div>
          <div className="grid grid-cols-[72px_minmax(0,1fr)] gap-2.5 text-2xs">
            <dt className="text-muted-foreground">{t("workflow.interface.repository")}</dt>
            <dd className="grid min-w-0 gap-0.5 m-0 text-console-secondary">
              {snapshot.repository}
              <code className="truncate font-mono text-3xs leading-[1.45] text-muted-foreground">
                {snapshot.baseBranch}
              </code>
            </dd>
          </div>
          <div className="grid grid-cols-[72px_minmax(0,1fr)] gap-2.5 text-2xs">
            <dt className="text-muted-foreground">{t("workflow.interface.taskBranch")}</dt>
            <dd className="grid min-w-0 gap-0.5 m-0 text-console-secondary">
              <code className="truncate font-mono text-3xs leading-[1.45] text-muted-foreground">
                fusion/{snapshot.taskId}
              </code>
            </dd>
          </div>
        </dl>
      </section>
      <section className="grid gap-2">
        <span>{t("workflow.interface.frozenSnapshot")}</span>
        <div className="rounded-xl bg-surface-subtle p-3">
          <strong className="block text-2xs text-console-secondary">
            {t("workflow.interface.revision")}{" "}{snapshot.context.revision}
          </strong>
          <small className="mt-1 block font-mono text-3xs leading-[1.45] text-muted-foreground">
            {t("task.taskDetailPage.frozenAt")}{" "}{frozenAt}
          </small>
          <p className="mt-2.5 text-2xs leading-[1.6] text-console-secondary">
            {snapshot.context.objective || snapshot.title}
          </p>
        </div>
      </section>
      <section className="grid gap-2">
        <span>{t("workflow.interface.inputs")}</span>
        <div className="grid grid-cols-2 gap-2">
          <span className="grid gap-0.5 rounded-lg border border-border-soft p-2.5 text-3xs text-muted-foreground">
            <strong className="text-base text-console-secondary">
              {snapshot.context.documents.length}
            </strong>{" "}
            {t("workflow.interface.documents")}</span>
          <span className="grid gap-0.5 rounded-lg border border-border-soft p-2.5 text-3xs text-muted-foreground">
            <strong className="text-base text-console-secondary">
              {snapshot.context.workItems.length}
            </strong>{" "}
            {t("workflow.interface.workItems")}</span>
        </div>
      </section>
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="min-h-9 w-full rounded-lg border-border bg-surface-raised text-2xs font-normal text-console-secondary hover:border-muted-foreground hover:text-foreground"
        onClick={onOpenTaskContext}
      >
        {t("task.taskDetailPage.viewFullTaskContext")}{" "}<ExternalLink size={12} />
      </Button>
    </div>
  );
});

export const CreationPipeline = memo(function CreationPipeline({
  snapshot,
  complete,
  retrying,
  onRetry,
}: {
  snapshot: TaskSnapshot;
  complete: boolean;
  retrying: boolean;
  onRetry: () => void;
}) {
  const { t, locale } = useI18n();
  const activePhase = snapshot.creation?.phase ?? "starting";
  const activeIndex = creationSteps(t).findIndex(
    (step) => step.phase === activePhase,
  );
  const failed = Boolean(snapshot.creation?.failure);
  const headline = failed
    ? t("task.taskDetailPage.taskCreationFailed")
    : complete
      ? t("task.taskDetailPage.taskCreated")
      : creationPhaseLabel(t)[activePhase];
  const activeStep =
    creationSteps(t)[Math.max(activeIndex, 0)] ?? creationSteps(t)[0];
  return (
    <section
      className="min-w-0 border-y border-border-soft py-6"
      aria-labelledby="creation-pipeline-title"
      role={failed ? "alert" : "status"}
    >
      <header className="mb-6">
        <div className="grid gap-1">
          <span className="font-mono text-3xs tracking-[.12em] text-muted-foreground uppercase">
            {t("workflow.interface.taskCreation")}</span>
          <strong
            className="text-lg font-semibold tracking-[-0.02em] text-foreground"
            id="creation-pipeline-title"
          >
            {headline}
          </strong>
        </div>
      </header>
      <div className="relative">
        <span
          className="pointer-events-none absolute top-6 bottom-6 left-6 w-px bg-border min-[1280px]:top-6 min-[1280px]:right-[10%] min-[1280px]:bottom-auto min-[1280px]:left-[10%] min-[1280px]:h-px min-[1280px]:w-auto"
          aria-hidden="true"
        />
        <ol
          className="relative z-1 m-0 grid list-none gap-0 p-0 min-[1280px]:grid-cols-5"
          aria-label={t("task.taskDetailPage.taskCreationPipeline")}
        >
          {creationSteps(t).map((step, index) => {
            const state = complete
              ? "completed"
              : index < activeIndex
                ? "completed"
                : index === activeIndex
                  ? failed
                    ? "failed"
                    : "running"
                  : "pending";
            return (
              <li
                key={step.phase}
                className={cn(
                  state,
                  "relative grid min-h-18 grid-cols-[48px_minmax(0,1fr)] items-center gap-3 pb-4 last:min-h-12 last:pb-0 min-[1280px]:min-h-0 min-[1280px]:grid-cols-1 min-[1280px]:justify-items-center min-[1280px]:gap-2.5 min-[1280px]:pb-0 min-[1280px]:text-center",
                )}
              >
                <span className="relative z-1 grid size-12 place-items-center rounded-full bg-surface-raised">
                  {state === "completed" ? (
                    <span className="grid size-7 place-items-center rounded-full bg-success-soft text-success">
                      <CheckCircle2 size={17} />
                    </span>
                  ) : state === "running" ? (
                    <span className="grid size-12 place-items-center rounded-full bg-surface-raised shadow-console-card ring-1 ring-border">
                      <AgentAvatar
                        state="working"
                        size={39}
                        label={t("task.taskDetailPage.assistantIsValue", { value1: step.title })}
                      />
                    </span>
                  ) : state === "failed" ? (
                    <span className="grid size-12 place-items-center rounded-full bg-destructive-soft ring-1 ring-destructive/30">
                      <AgentAvatar
                        state="error"
                        size={39}
                        label={t("task.taskDetailPage.valueFailed", { value1: step.title })}
                      />
                    </span>
                  ) : (
                    <span className="size-3 rounded-full border border-muted-foreground bg-surface-raised" />
                  )}
                </span>
                <span className="grid min-w-0 gap-0.5">
                  <strong
                    className={cn(
                      "text-xs font-medium text-muted-foreground",
                      state === "completed" && "text-console-secondary",
                      (state === "running" || state === "failed") &&
                        "font-semibold text-foreground",
                    )}
                  >
                    {step.title}
                  </strong>
                  <small className="sr-only">{step.detail}</small>
                  {state === "running" && (
                    <small className="font-mono text-3xs tracking-[.08em] text-muted-foreground uppercase">
                      {t("workflow.interface.agentWorking")}</small>
                  )}
                  {state === "failed" && (
                    <small className="font-mono text-3xs tracking-[.08em] text-destructive uppercase">
                      {t("workflow.interface.needsAttention")}</small>
                  )}
                </span>
              </li>
            );
          })}
        </ol>
      </div>
      <div
        className={cn(
          "mt-5 grid gap-3 rounded-xl bg-surface-subtle px-4 py-3 grid-cols-[minmax(0,1fr)_auto] items-center",
          failed && "bg-destructive-soft",
        )}
      >
        <div className="grid min-w-0 gap-1">
          <span className="flex min-w-0 items-center gap-2">
            <i
              className={cn(
                "size-1.5 shrink-0 rounded-full bg-accent not-italic",
                complete && "bg-success",
                failed && "bg-destructive",
              )}
            />
            <strong
              className={cn(
                "truncate text-xs font-semibold text-foreground",
                failed && "text-destructive",
              )}
            >
              {failed
                ? formatTranslatedError(t, snapshot.creation?.failure, "task.creation.failure")
                : complete
                  ? t("task.taskDetailPage.runtimeEnvironmentAndExecutionInputsAreReady")
                  : activeStep.detail}
            </strong>
          </span>
          {failed && snapshot.creation?.failure && (
            <code className="ml-3.5 w-fit font-mono text-3xs text-destructive">
              {snapshot.creation.failure.code}
            </code>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-3 text-3xs text-muted-foreground justify-end">
          <span className="font-mono tabular-nums">
            {t("observe.observabilityRunsPage.page")}{" "}{Math.max(snapshot.creation?.attempt ?? 1, 1)} {t("task.taskDetailPage.attempts")}</span>
          {snapshot.creation?.updatedAt && (
            <time
              className="font-mono tabular-nums"
              dateTime={snapshot.creation.updatedAt}
            >
              {formatLifecycleTime(snapshot.creation.updatedAt, locale)}
            </time>
          )}
          {failed && snapshot.status === "failed" && (
            <Button
              size="sm"
              className="h-auto rounded-lg bg-foreground px-3 py-2 text-2xs font-semibold text-surface-raised outline-none transition-opacity hover:bg-foreground hover:opacity-80 focus-visible:ring-3 focus-visible:ring-focus-soft disabled:cursor-wait disabled:opacity-55"
              type="button"
              disabled={retrying}
              onClick={onRetry}
            >
              {retrying ? t("task.taskDetailPage.requeuing") : t("task.taskDetailPage.recreateSandboxRuntime")}
            </Button>
          )}
        </div>
      </div>
    </section>
  );
});

export const TaskPreparationWorkspace = memo(function TaskPreparationWorkspace({
  snapshot,
  retrying,
  inspectorVisible,
  onRetry,
}: {
  snapshot: TaskSnapshot;
  retrying: boolean;
  inspectorVisible: boolean;
  onRetry: () => void;
}) {
  const { t } = useI18n();
  const stopped = Boolean(snapshot.creation?.failure);
  const complete =
    snapshot.creation?.status === "succeeded" ||
    snapshot.creation?.phase === "done";
  return (
    <section
      className="flex min-h-0 min-w-0 flex-col bg-surface-raised text-foreground"
      role="region"
      aria-label={t("task.taskDetailPage.taskCreationWorkspace")}
    >
      <header className="flex min-h-18 shrink-0 items-center justify-between gap-4.5 border-b border-border-soft px-6">
        <div className="grid gap-1">
          <span className="font-mono text-3xs tracking-[.06em] text-muted-foreground uppercase">
            {t("workflow.interface.taskWorkspace")}</span>
          <strong className="text-base font-semibold">
            {stopped ? t("task.taskDetailPage.creationStopped") : t("task.taskDetailPage.preparingRuntimeEnvironment")}
          </strong>
        </div>
        <span
          className={cn(
            "text-2xs text-console-secondary",
            stopped && "text-destructive",
          )}
        >
          {stopped
            ? t("task.taskDetailPage.actionRequired")
            : creationPhaseLabel(t)[snapshot.creation?.phase ?? "accepted"]}
        </span>
      </header>
      <div
        data-slot="task-preparation-body"
        className={cn("min-h-0 w-full flex-1 overflow-auto py-6 px-8 pb-10", inspectorVisible && "pr-103 pl-8")}
      >
        <div className="mx-auto grid w-full max-w-260 gap-6">
          <section>
            <span className="text-2xs text-muted-foreground">{t("task.taskDetailPage.taskGoal")}</span>
            <p className="mt-2 max-w-[65ch] text-lg leading-[1.55] font-medium text-pretty text-foreground">
              {snapshot.context.objective || snapshot.title}
            </p>
          </section>
          <CreationPipeline
            snapshot={snapshot}
            complete={complete}
            retrying={retrying}
            onRetry={onRetry}
          />
          <dl className="m-0 grid border-t border-border-soft grid-cols-2">
            <div className="grid min-w-0 grid-cols-[88px_minmax(0,1fr)] items-center gap-3 border-b border-border-soft py-3 min-h-18 pr-5">
              <dt className="text-2xs text-muted-foreground">Flow</dt>
              <dd className="m-0 grid min-w-0 gap-1">
                <strong className="break-all text-sm font-medium text-console-secondary">
                  {snapshot.flowId}
                </strong>
                <code className="truncate font-mono text-3xs text-muted-foreground" title={snapshot.flowVersion}>
                  {formatDisplayVersion(snapshot.flowVersion)}
                </code>
              </dd>
            </div>
            <div className="grid min-w-0 grid-cols-[88px_minmax(0,1fr)] items-center gap-3 border-b border-border-soft py-3 min-h-18 border-l pl-5">
              <dt className="text-2xs text-muted-foreground">{t("workflow.interface.repository")}</dt>
              <dd className="m-0 grid min-w-0 gap-1">
                <strong className="break-all text-sm font-medium text-console-secondary">
                  {snapshot.repository}
                </strong>
                <code className="font-mono text-3xs text-muted-foreground">
                  {snapshot.baseBranch}
                </code>
              </dd>
            </div>
            <div className="grid min-w-0 grid-cols-[88px_minmax(0,1fr)] items-center gap-3 border-b border-border-soft py-3 min-h-18 pr-5">
              <dt className="text-2xs text-muted-foreground">{t("workflow.interface.model")}</dt>
              <dd className="m-0 grid min-w-0 gap-1">
                <strong className="break-all text-sm font-medium text-console-secondary">
                  {snapshot.model.profile || t("task.taskDetailPage.unresolved")}
                </strong>
                <code className="break-all font-mono text-3xs text-muted-foreground">
                  {snapshot.model.modelId || t("task.taskDetailPage.awaitingResolution")}
                </code>
              </dd>
            </div>
            <div className="grid min-w-0 grid-cols-[88px_minmax(0,1fr)] items-center gap-3 border-b border-border-soft py-3 min-h-18 border-l pl-5">
              <dt className="text-2xs text-muted-foreground">{t("workflow.interface.context")}</dt>
              <dd className="m-0 grid min-w-0 gap-1">
                <strong className="break-all text-sm font-medium text-console-secondary">
                  {t("workflow.interface.countedDocuments", { count: snapshot.context.documents.length })}</strong>
                <code className="font-mono text-3xs text-muted-foreground">
                  {t("workflow.interface.countedWorkItems", { count: snapshot.context.workItems.length })}</code>
              </dd>
            </div>
          </dl>
          <p className="max-w-180 text-2xs leading-[1.6] text-muted-foreground">
            {stopped
              ? t("task.taskDetailPage.failedNodesAndCreationRecordsArePreserved")
              : t("task.taskDetailPage.thisViewSwitchesToALiveAgent")}
          </p>
        </div>
      </div>
    </section>
  );
});
