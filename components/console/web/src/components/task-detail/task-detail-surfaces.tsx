import { lazy, memo, Suspense, type ReactNode } from "react";
import {
  Activity,
  BookOpenText,
  CheckCircle2,
  FileCode2,
  FileDiff,
  X,
} from "lucide-react";
import { AgentAvatar, type AgentAvatarState } from "../agent-avatar";
import { PageColumn, PageField, PageFrame, PageHeader, PageSection } from "../product/page";
import { TaskDiffPanel } from "../task-diff-drawer";
import { TaskWorkspacePanel } from "../task-workspace-panel";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Tabs, TabsList, TabsTrigger } from "../ui/tabs";
import { useI18n } from "../use-i18n";
import { StageFileBrowser } from "../worknode-file-browser";
import type { StageFileTarget } from "../worknode/worknode-stage-trace";
import { translate, type Translator } from "../../lib/i18n";
import { formatTranslatedError } from "../../lib/i18n-errors";
import { formatWorkflowFeedback, type WorkflowFeedback } from "../../lib/i18n/workflow-feedback";
import type { StageSnapshot, TaskSnapshot } from "../../lib/types";
import { cn } from "../../lib/utils";
import {
  CreationPipeline,
  creationPhaseLabel,
  formatLifecycleTime,
  TaskInspectorContext,
} from "./task-detail-creation";

const StageTrace = lazy(() =>
  import("../worknode/worknode-stage-trace").then((module) => ({
    default: module.StageTrace,
  })),
);

export type LifecycleView = "progress" | "context";
export type StageSurfaceView = "changes" | "workspace" | "trace" | "file";

export function statusLabel(
  t: Translator = (key, values) => translate("zh-CN", key, values),
) {
  return {
    creating: t("task.taskListPage.creating"),
    running: t("task.taskListPage.running"),
    paused: t("task.taskDetailPage.paused"),
    completed: t("environment.agentEnvironmentOnboarding.completed"),
    failed: t("task.taskListPage.failed"),
    canceled: t("task.taskListPage.canceled"),
  };
}

export function WorkspaceLoading({ label }: { label: string }) {
  return (
    <div
      data-slot="workspace-loading"
      className="grid size-full place-content-center gap-3 p-6 text-center text-sm text-muted-foreground"
    >
      <span className="mx-auto size-5 animate-spin rounded-full border-2 border-border border-t-accent" />
      {label}
    </div>
  );
}

export const PersonalSubscriptionTaskDetail = memo(function PersonalSubscriptionTaskDetail({
  snapshot,
  canceling,
  onCancel,
  error,
}: {
  snapshot: TaskSnapshot;
  canceling: boolean;
  onCancel: () => void;
  error: WorkflowFeedback | null;
}) {
  const { t } = useI18n();
  const execution = snapshot.personalSubscription;
  if (!execution) return null;
  const active = snapshot.status === "running" || snapshot.status === "creating";
  return (
    <PageFrame data-slot="task-detail">
      <PageColumn>
        <PageHeader
          back={{ to: `/w/${snapshot.workspaceId}/tasks`, label: t("task.taskDetailPage.backToTasks") }}
          title={snapshot.title}
          meta={<Badge>{statusLabel(t)[snapshot.status]}</Badge>}
          actions={
            active ? (
              <Button type="button" variant="outline" disabled={canceling} onClick={onCancel}>
                {t("task.taskDetailPage.cancelTask")}
              </Button>
            ) : undefined
          }
        />
        {error && <p role="alert" className="text-sm text-destructive">{formatWorkflowFeedback(t, error)}</p>}
        <PageSection>
          <PageField label={t("connectors.skybot.modelSource")}>{t("connectors.skybot.name")}</PageField>
          <PageField label={t("connectors.skybot.runtime")}>
            {t(execution.runtimeId === "pi" ? "connectors.skybot.pi" : "connectors.skybot.codex")}
          </PageField>
          <PageField label={t("connectors.skybot.selectedModel")}>{execution.model}</PageField>
          <PageField label={t("task.createTaskPage.taskRequirement")}>
            <p className="whitespace-pre-wrap break-words">{execution.prompt}</p>
          </PageField>
        </PageSection>
        <PageSection title={t("connectors.skybot.taskResult")}>
          {snapshot.status === "completed" ? (
            <p className="whitespace-pre-wrap break-words text-sm">{execution.result}</p>
          ) : snapshot.status === "failed" ? (
            <p role="alert" className="text-sm text-destructive">{t("connectors.skybot.taskFailed")}</p>
          ) : (
            <p role="status" className="text-sm text-muted-foreground">
              {t(snapshot.status === "canceled" ? "connectors.skybot.taskCanceled" : "connectors.skybot.taskInProgress")}
            </p>
          )}
        </PageSection>
      </PageColumn>
    </PageFrame>
  );
});

export const TaskStageSurface = memo(function TaskStageSurface({
  workspaceId,
  taskId,
  runtimeGeneration,
  executionGeneration,
  stage,
  view,
  file,
  onChangeView,
  onClose,
}: {
  workspaceId: string;
  taskId: string;
  runtimeGeneration: number;
  executionGeneration: number;
  stage: StageSnapshot;
  view: StageSurfaceView;
  file?: StageFileTarget;
  onChangeView: (view: StageSurfaceView) => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const workspace = view === "workspace";
  const changes = view === "changes";
  const fileView = view === "file" && Boolean(file);
  return (
    <Tabs
      value={view}
      onValueChange={(value) => onChangeView(value as StageSurfaceView)}
      asChild
    >
      <section
        className="grid size-full min-h-0 min-w-0 translate-x-0 overflow-hidden bg-surface-raised text-foreground opacity-100 transition-[opacity,transform] duration-200 starting:translate-x-1 starting:opacity-0 motion-reduce:transition-none grid-rows-[auto_minmax(0,1fr)]"
        aria-label={t("environment.environmentBindingSelect.valueValue", {
          value1: stage.title,
          value2: changes
            ? "Changes"
            : workspace
              ? t("workflow.detail.workspace")
              : fileView
                ? t("workflow.detail.frozenFiles")
                : t("workflow.detail.traceWorkspace"),
        })}
      >
        <header className="flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-2 border-b border-border px-4 py-2.5">
          <div className="flex min-w-0 flex-1 basis-56 items-center gap-2.5">
            <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-foreground text-surface-raised">
              {fileView ? (
                <BookOpenText size={15} />
              ) : changes ? (
                <FileDiff size={15} />
              ) : workspace ? (
                <FileCode2 size={15} />
              ) : (
                <Activity size={15} />
              )}
            </span>
            <div className="grid min-w-0 gap-0.5">
              <small className="font-mono text-3xs leading-[1.2] tracking-[.08em] text-muted-foreground uppercase">
                {fileView
                  ? file?.kind === "input"
                    ? t("workflow.detail.frozenInput")
                    : t("workflow.detail.frozenOutput")
                  : changes
                    ? t("workflow.detail.reviewChanges")
                    : workspace
                      ? t("workflow.detail.attemptWorkspace")
                      : t("workflow.detail.attemptTrace")}
              </small>
              <strong className="truncate text-sm font-semibold text-foreground">
                {fileView ? file?.path : stage.title}
              </strong>
              <code className="truncate font-mono text-3xs leading-[1.3] text-muted-foreground">
                {t("workflow.interface.node")}{" "}{stage.id} {t("workflow.interface.attempt2")}{" "}{stage.attempt ?? 1}
              </code>
            </div>
          </div>
          <div className="ml-auto flex max-w-full shrink-0 items-center gap-1.5">
            <TabsList
              className="flex h-auto items-center rounded-lg bg-border-soft p-0.75"
              aria-label={t("task.taskDetailPage.reviewWorkspace")}
            >
              {fileView && (
                <TabsTrigger
                  value="file"
                  className="min-h-7 gap-1.5 rounded-lg px-2 text-3xs data-[state=active]:bg-surface-raised data-[state=active]:text-foreground data-[state=active]:shadow-sm"
                >
                  <BookOpenText size={13} />
                  {t("workflow.interface.file")}</TabsTrigger>
              )}
              <TabsTrigger
                value="changes"
                className="min-h-7 gap-1.5 rounded-lg px-2 text-3xs data-[state=active]:bg-surface-raised data-[state=active]:text-foreground data-[state=active]:shadow-sm"
                onClick={() => onChangeView("changes")}
              >
                <FileDiff size={13} />
                {t("workflow.interface.changes")}</TabsTrigger>
              <TabsTrigger
                value="workspace"
                className="min-h-7 gap-1.5 rounded-lg px-2 text-3xs data-[state=active]:bg-surface-raised data-[state=active]:text-foreground data-[state=active]:shadow-sm"
                onClick={() => onChangeView("workspace")}
              >
                <FileCode2 size={13} />
                {t("workflow.interface.workspace")}</TabsTrigger>
              <TabsTrigger
                value="trace"
                className="min-h-7 gap-1.5 rounded-lg px-2 text-3xs data-[state=active]:bg-surface-raised data-[state=active]:text-foreground data-[state=active]:shadow-sm inline-flex"
                onClick={() => onChangeView("trace")}
              >
                <Activity size={13} />
                Trace
              </TabsTrigger>
            </TabsList>
            <Button
              variant="ghost"
              size="icon"
              className="size-7.5 min-h-7.5 rounded-lg bg-transparent text-muted-foreground hover:bg-border-soft hover:text-foreground"
              type="button"
              aria-label={t("task.taskDetailPage.closeReview")}
              title={t("task.taskDetailPage.closeReview")}
              onClick={onClose}
            >
              <X size={16} />
            </Button>
          </div>
        </header>
        <div
          className={cn(
            "min-h-0 min-w-0 overflow-hidden",
            view === "trace" && "overflow-auto px-5 pb-5",
          )}
        >
          {fileView && file ? (
            <div className="size-full min-h-0 p-4">
              <StageFileBrowser
                workspaceId={workspaceId}
                taskId={taskId}
                workNodeId={file.workNodeId}
                scope="artifact"
                initialPath={file.path}
              />
            </div>
          ) : changes ? (
            <TaskDiffPanel
              workspaceId={workspaceId}
              taskId={taskId}
              workNodeId={stage.id}
            />
          ) : workspace ? (
            <TaskWorkspacePanel
              workspaceId={workspaceId}
              taskId={taskId}
              runtimeGeneration={runtimeGeneration}
              executionGeneration={executionGeneration}
              stage={stage}
              active={stage.status === "running"}
            />
          ) : (
            <Suspense
              fallback={<WorkspaceLoading label={t("task.taskDetailPage.loadingAttemptTrace")} />}
            >
              <StageTrace
                workspaceId={workspaceId}
                taskId={taskId}
                stage={stage}
              />
            </Suspense>
          )}
        </div>
      </section>
    </Tabs>
  );
});

const CreationProgressSummary = memo(function CreationProgressSummary({
  snapshot,
  complete,
}: {
  snapshot: TaskSnapshot;
  complete: boolean;
}) {
  const { t, locale } = useI18n();
  const failed = Boolean(snapshot.creation?.failure);
  const activePhase = snapshot.creation?.phase ?? "accepted";
  const avatarState: AgentAvatarState = failed
    ? "error"
    : complete
      ? "success"
      : "working";
  return (
    <section
      className="grid gap-3 p-4"
      aria-live="polite"
      aria-label={t("task.taskDetailPage.taskCreationSummary")}
    >
      <div className="flex items-center gap-3">
        <span className="grid size-11 shrink-0 place-items-center rounded-xl bg-surface-subtle">
          <AgentAvatar
            state={avatarState}
            size={34}
            label={
              failed
                ? t("task.taskDetailPage.assistantDetectedCreationFailure")
                : complete
                  ? t("task.taskDetailPage.assistantCompletedSetup")
                  : t("task.taskDetailPage.assistantIsPreparingTheTask")
            }
          />
        </span>
        <span className="grid min-w-0 flex-1 gap-1">
          <strong className="text-sm font-semibold text-foreground">
            {failed
              ? t("task.taskDetailPage.taskCreationFailed")
              : complete
                ? t("task.taskDetailPage.taskCreated")
                : t("task.taskDetailPage.assistantIsPreparing")}
          </strong>
          <small
            className={cn(
              "truncate text-2xs text-muted-foreground",
              failed && "text-destructive",
            )}
          >
            {failed
              ? formatTranslatedError(t, snapshot.creation?.failure, "task.creation.failure")
              : complete
                ? t("task.taskDetailPage.runtimeEnvironmentAndExecutionInputsAreReady")
                : creationPhaseLabel(t)[activePhase]}
          </small>
        </span>
        <small className="shrink-0 font-mono text-3xs text-muted-foreground">
          {t("observe.observabilityRunsPage.page")}{" "}{Math.max(snapshot.creation?.attempt ?? 1, 1)} {t("task.taskDetailPage.attempts")}</small>
      </div>
      <div className="flex items-center justify-between gap-3 border-t border-border-soft pt-3 text-3xs text-muted-foreground">
        <span>{t("task.taskDetailPage.theCompleteCreationPathAppearsInThe")}</span>
        {snapshot.creation?.updatedAt && (
          <time
            className="shrink-0 font-mono"
            dateTime={snapshot.creation.updatedAt}
          >
            {formatLifecycleTime(snapshot.creation.updatedAt, locale)}
          </time>
        )}
      </div>
    </section>
  );
});

export const TaskLifecycleInspector = memo(function TaskLifecycleInspector({
  snapshot,
  view,
  flowAvailable,
  retrying,
  onRetryCreation,
  onChangeView,
  onClose,
  onOpenTaskContext,
  children,
}: {
  snapshot: TaskSnapshot;
  view: LifecycleView;
  flowAvailable: boolean;
  retrying: boolean;
  onRetryCreation: () => void;
  onChangeView: (view: LifecycleView) => void;
  onClose: () => void;
  onOpenTaskContext: () => void;
  children: ReactNode;
}) {
  const { t } = useI18n();
  const creationDone =
    snapshot.creation?.status === "succeeded" ||
    flowAvailable ||
    snapshot.status === "running" ||
    snapshot.status === "paused" ||
    snapshot.status === "completed";
  return (
    <aside
      data-slot="task-lifecycle-inspector"
      className="flex h-auto min-h-0 min-w-0 max-h-[calc(100dvh-9.5rem)] flex-col overflow-hidden rounded-2xl border border-border bg-surface-raised/95 text-foreground shadow-popover backdrop-blur-xl"
      aria-label={t("task.taskDetailPage.taskAndFlowStatus")}
    >
      <Tabs
        className="contents"
        value={view}
        onValueChange={(value) => onChangeView(value as LifecycleView)}
      >
        <TabsList
          className="grid h-auto min-h-14.5 shrink-0 grid-cols-[repeat(2,minmax(0,1fr))_auto] rounded-none border-b border-border-soft bg-surface p-0"
          aria-label={t("task.taskDetailPage.taskStatusLayer")}
        >
          <TabsTrigger
            value="progress"
            className="h-full min-w-0 justify-start rounded-none border-b-2 border-r border-border-soft border-b-transparent bg-transparent px-4.5 text-sm data-[state=active]:border-b-accent data-[state=active]:bg-transparent data-[state=active]:text-foreground data-[state=active]:shadow-none"
            onClick={() => onChangeView("progress")}
          >
            {t("workflow.interface.progress")}</TabsTrigger>
          <TabsTrigger
            value="context"
            className="h-full min-w-0 justify-start rounded-none border-b-2 border-b-transparent bg-transparent px-4.5 text-sm data-[state=active]:border-b-accent data-[state=active]:bg-transparent data-[state=active]:text-foreground data-[state=active]:shadow-none"
            onClick={() => onChangeView("context")}
          >
            {t("workflow.interface.context")}</TabsTrigger>
          <Button
            variant="ghost"
            size="icon"
            type="button"
            className="size-7.5 min-h-7.5 self-center rounded-full bg-transparent text-muted-foreground hover:bg-border-soft hover:text-foreground"
            aria-label={t("task.taskDetailPage.closeProgressPanel")}
            onClick={onClose}
          >
            <X size={14} />
          </Button>
        </TabsList>
        <div className="flex min-h-0 min-w-0 w-full flex-1 overflow-y-auto overflow-x-hidden [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
          {view === "context" ? (
            <TaskInspectorContext
              snapshot={snapshot}
              onOpenTaskContext={onOpenTaskContext}
            />
          ) : (
            <div className="flex min-h-0 min-w-0 w-full flex-1 flex-col overflow-hidden">
              {flowAvailable ? (
                <>
                  <details className="shrink-0 border-b border-border-soft">
                    <summary className="grid min-h-17 cursor-pointer grid-cols-[22px_minmax(0,1fr)_16px] items-center gap-2.5 px-4 py-3 list-none [&::-webkit-details-marker]:hidden">
                      <CheckCircle2
                        className="text-success"
                        size={18}
                      />
                      <span className="grid gap-0.5">
                        <strong className="text-xs font-semibold">
                          {t("task.taskDetailPage.taskCreated")}</strong>
                        <small className="text-3xs text-muted-foreground">
                          {t("task.taskDetailPage.expandCreationDagHistory")}</small>
                      </span>
                      <i
                        className="text-center text-sm not-italic text-muted-foreground"
                        aria-hidden="true"
                      >
                        ⌄
                      </i>
                    </summary>
                    <div className="p-3">
                      <CreationPipeline
                        snapshot={snapshot}
                        complete
                        retrying={retrying}
                        onRetry={onRetryCreation}
                      />
                    </div>
                  </details>
                  {children}
                </>
              ) : (
                <CreationProgressSummary
                  snapshot={snapshot}
                  complete={creationDone}
                />
              )}
            </div>
          )}
        </div>
      </Tabs>
    </aside>
  );
});
