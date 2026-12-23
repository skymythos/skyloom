import { type ReactNode } from "react";
import {
  Activity,
  ArchiveRestore,
  ArrowLeft,
  BookOpenText,
  CircleStop,
  FileCode2,
  FileDiff,
  GitBranch,
  Inbox,
  Pause,
  Radio,
  SlidersHorizontal,
  Workflow,
} from "lucide-react";
import { Link } from "react-router-dom";
import type { StageFileTarget } from "../worknode/worknode-stage-trace";
import { TaskPublicationLink } from "../task-publication-link";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Toolbar, ToolbarButton } from "../ui/toolbar";
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from "../ui/tooltip";
import { useI18n } from "../use-i18n";
import type { TaskSnapshot } from "../../lib/types";
import { cn } from "../../lib/utils";
import { statusLabel, type StageSurfaceView } from "./task-detail-surfaces";

export type TaskStageSurface = {
  workNodeId: string;
  view: StageSurfaceView;
  file?: StageFileTarget;
};

type TaskDetailHeaderProps = {
  workspaceId: string;
  taskId: string;
  snapshot: TaskSnapshot;
  connected: boolean;
  runtimeState: string;
  creationOnly: boolean;
  completedCount: number;
  selectedStage?: TaskSnapshot["worknodes"][number];
  stageSurface: TaskStageSurface | null;
  inspectorVisible: boolean;
  hasGeneratedWorknodes: boolean;
  taskControlPending: boolean;
  onOpenRestore: () => void;
  onChangeStageSurface: (surface: TaskStageSurface | null) => void;
  onSetInspectorVisible: (visible: boolean | ((value: boolean) => boolean)) => void;
  onCloseWorkflowDrawer: () => void;
  onOpenSaveGenerated: () => void;
  onOpenContext: () => void;
  onPauseTask: () => void;
  onCancelTask: (reason: string) => void;
};

export function TaskDetailHeader({
  workspaceId,
  taskId,
  snapshot,
  connected,
  runtimeState,
  creationOnly,
  completedCount,
  selectedStage,
  stageSurface,
  inspectorVisible,
  hasGeneratedWorknodes,
  taskControlPending,
  onOpenRestore,
  onChangeStageSurface,
  onSetInspectorVisible,
  onCloseWorkflowDrawer,
  onOpenSaveGenerated,
  onOpenContext,
  onPauseTask,
  onCancelTask,
}: TaskDetailHeaderProps) {
  const { t, formatNumber } = useI18n();
  const hasPrimaryActions = Boolean(snapshot.mergeRequest) || snapshot.runtimeAvailable === false;

  const toggleStageView = (view: StageSurfaceView) => {
    if (!selectedStage) return;
    if (stageSurface?.workNodeId === selectedStage.id && stageSurface.view === view) {
      onChangeStageSurface(null);
      return;
    }
    onChangeStageSurface({ workNodeId: selectedStage.id, view });
    onSetInspectorVisible(true);
  };

  return (
    <header className="flex min-h-12 shrink-0 flex-row items-center justify-between gap-3 border-b border-border-soft bg-surface-raised px-4 py-1.5">
      <div
        data-slot="task-heading"
        className="flex min-w-0 flex-1 items-center gap-2.5"
      >
        <Link
          className="inline-grid size-8 shrink-0 place-items-center rounded-md border border-border bg-transparent text-console-secondary hover:border-muted-foreground hover:bg-border-soft hover:text-foreground"
          aria-label={t("task.taskDetailPage.backToTasks")}
          to={`/w/${workspaceId}/tasks`}
        >
          <ArrowLeft size={16} />
        </Link>
        <div className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)] gap-0.5">
          <div className="flex min-w-0 items-center gap-2">
            <h1
              className="min-w-0 truncate text-sm font-semibold text-foreground"
              title={snapshot.title}
            >
              {snapshot.title}
            </h1>
            <Badge
              data-task-slot="task-status-badge"
              className={cn(
                "shrink-0 rounded-md border border-border bg-surface px-1.5 py-0 text-3xs text-console-secondary",
                snapshot.status === "running" &&
                  "border-accent/55 bg-accent-soft text-foreground",
                snapshot.status === "creating" &&
                  "border-warning/55 text-foreground",
                snapshot.status,
              )}
            >
              <span
                className={cn(
                  "size-1.5 rounded-full bg-muted-foreground",
                  snapshot.status === "running" &&
                    "animate-pulse bg-success",
                )}
              />
              {snapshot.status === "paused" && snapshot.pendingApproval
                ? t("task.taskSidebar.awaitingApproval")
                : statusLabel(t)[snapshot.status]}
            </Badge>
            {snapshot.status === "running" && (
              <span className="inline-flex shrink-0 items-center gap-1 text-3xs text-muted-foreground">
                <Radio
                  size={11}
                  className={connected ? "text-success" : ""}
                />
                {runtimeState}
              </span>
            )}
          </div>
          <div className="flex max-w-full items-center gap-1.5 overflow-x-auto text-3xs leading-4 text-muted-foreground [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
            {!creationOnly && (
              <>
                <span data-slot="task-stage-progress" className="inline-flex shrink-0 items-center">
                  <strong className="font-medium text-console-secondary tabular-nums">
                    {formatNumber(completedCount)}
                  </strong>
                  <i className="not-italic text-border-strong">/</i>
                  {formatNumber(snapshot.worknodes.length)} {t("workflow.interface.nodes")}
                </span>
                <span aria-hidden="true" className="shrink-0 text-border-strong">·</span>
                <span
                  data-slot="execution-generation"
                  className="shrink-0 font-mono"
                >
                  {t("workflow.interface.executionG2")}{snapshot.executionGeneration ?? 1}
                </span>
                <span aria-hidden="true" className="shrink-0 text-border-strong">·</span>
                <span
                  data-slot="runtime-generation"
                  className="shrink-0 font-mono"
                >
                  {t("workflow.interface.runtimeG")}{snapshot.runtimeGeneration ?? 1}
                </span>
                <span aria-hidden="true" className="shrink-0 text-border-strong">·</span>
              </>
            )}
            <span className="inline-flex min-w-0 max-w-64 items-center gap-1 overflow-hidden text-ellipsis whitespace-nowrap font-mono">
              <GitBranch className="shrink-0" size={11} />
              fusion/{taskId}
            </span>
          </div>
        </div>
      </div>
      <TooltipProvider delayDuration={120} skipDelayDuration={80}>
        <Toolbar
          data-slot="task-action-toolbar"
          aria-label={t("task.taskDetailPage.taskActions")}
          className="w-auto max-w-full shrink-0 flex-nowrap justify-end gap-1.5 overflow-x-auto overscroll-x-contain [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
        >
          {hasPrimaryActions && (
            <>
              <div
                role="group"
                aria-label={t("task.taskDetailPage.primaryActions")}
                className="inline-flex shrink-0 items-center gap-1.5"
              >
                <TaskPublicationLink publication={snapshot.mergeRequest} />
                {snapshot.runtimeAvailable === false && (
                  <ToolbarButton
                    type="button"
                    variant="outline"
                    onClick={onOpenRestore}
                  >
                    <ArchiveRestore size={15} aria-hidden="true" />
                    {t("runtime.runtimeRestoreDialog.restoreFromSnapshot")}
                  </ToolbarButton>
                )}
              </div>
              <span
                role="separator"
                aria-orientation="vertical"
                className="mx-0.5 h-4 shrink-0 border-l border-border"
              />
            </>
          )}
          <div
            role="group"
            aria-label={t("task.taskDetailPage.viewActions")}
            className="inline-flex shrink-0 items-center gap-1"
          >
            {selectedStage && (selectedStage.codeRevision || selectedStage.status === "completed") && (
              <TaskActionTooltip
                label={t("workflow.interface.changes")}
                detail={t("task.taskDetailPage.openFrozenChangesForTheCurrentWorknode")}
              >
                <ToolbarButton
                  type="button"
                  variant="ghost"
                  size="icon"
                  aria-pressed={stageSurface?.view === "changes"}
                  aria-label={t("task.taskDetailPage.openCurrentNodeChanges")}
                  onClick={() => toggleStageView("changes")}
                >
                  <FileDiff size={17} aria-hidden="true" />
                </ToolbarButton>
              </TaskActionTooltip>
            )}
            {selectedStage && (
              <TaskActionTooltip
                label={t("workflow.worknodeInspector.workspace")}
                detail={t("task.taskDetailPage.viewValueFrozenCodeSnapshot", { value1: selectedStage.title })}
              >
                <ToolbarButton
                  type="button"
                  variant="ghost"
                  size="icon"
                  aria-pressed={stageSurface?.view === "workspace"}
                  aria-label={t("task.taskDetailPage.openCurrentNodeWorkspace")}
                  onClick={() => toggleStageView("workspace")}
                >
                  <FileCode2 size={17} aria-hidden="true" />
                </ToolbarButton>
              </TaskActionTooltip>
            )}
            {selectedStage && (
              <TaskActionTooltip
                label="Trace"
                detail={t("task.taskDetailPage.viewValueAttemptTraceInThePage", { value1: selectedStage.title })}
              >
                <ToolbarButton
                  type="button"
                  variant="ghost"
                  size="icon"
                  aria-pressed={stageSurface?.view === "trace"}
                  aria-label={t("task.taskDetailPage.openCurrentNodeTrace")}
                  onClick={() => toggleStageView("trace")}
                >
                  <Activity size={17} aria-hidden="true" />
                </ToolbarButton>
              </TaskActionTooltip>
            )}
            <TaskActionTooltip
              className="inline-flex"
              label={creationOnly ? t("workflow.detail.progress") : t("workflow.detail.workflow")}
              detail={
                creationOnly
                  ? t("task.taskDetailPage.showOrHideTaskCreationProgress")
                  : t("task.taskDetailPage.showOrHideWorkflowDagAndWorknode")
              }
            >
              <ToolbarButton
                type="button"
                variant="ghost"
                size="icon"
                aria-pressed={!stageSurface && inspectorVisible}
                aria-label={
                  stageSurface
                    ? t("task.taskDetailPage.closeReviewAndReturnToSession")
                    : inspectorVisible
                      ? creationOnly
                        ? t("task.taskDetailPage.hideProgress")
                        : t("task.taskDetailPage.hideWorkflow")
                      : creationOnly
                        ? t("task.taskDetailPage.showProgress")
                        : t("task.taskDetailPage.showWorkflow")
                }
                onClick={() => {
                  if (stageSurface) {
                    onChangeStageSurface(null);
                    onSetInspectorVisible(true);
                    onCloseWorkflowDrawer();
                    return;
                  }
                  onCloseWorkflowDrawer();
                  onSetInspectorVisible((value) => !value);
                }}
              >
                <SlidersHorizontal size={17} aria-hidden="true" />
              </ToolbarButton>
            </TaskActionTooltip>
          </div>
          <span
            role="separator"
            aria-orientation="vertical"
            className="mx-0.5 h-4 shrink-0 border-l border-border"
          />
          <div
            role="group"
            aria-label={t("task.taskDetailPage.contextAndControlActions")}
            className="inline-flex shrink-0 items-center gap-1"
          >
            {hasGeneratedWorknodes && (
              <TaskActionTooltip
                label={t("task.taskDetailPage.saveGeneratedAssets")}
                detail={t("task.taskDetailPage.chooseGeneratedAssets")}
              >
                <ToolbarButton
                  type="button"
                  variant="ghost"
                  size="icon"
                  aria-label={t("task.taskDetailPage.saveGeneratedFlowOrWorknode")}
                  onClick={onOpenSaveGenerated}
                >
                  <Workflow size={17} aria-hidden="true" />
                </ToolbarButton>
              </TaskActionTooltip>
            )}
            {!snapshot.pendingApproval && (
              <TaskActionTooltip
                label={t("task.taskDetailPage.viewResultsInAssistant")}
                detail={t("task.taskDetailPage.openAssistantContextForThisTask")}
              >
                <Button asChild variant="ghost" size="icon" aria-label={t("task.taskDetailPage.viewResultsInAssistant")}>
                  <Link to={`/w/${encodeURIComponent(workspaceId)}/inbox?view=acceptance&source=task`}>
                    <Inbox size={17} aria-hidden="true" />
                  </Link>
                </Button>
              </TaskActionTooltip>
            )}
            <TaskActionTooltip
              label={t("workflow.interface.taskContext")}
              detail={t("task.taskDetailPage.valueDocumentsValueWorkItems", { value1: snapshot.context.documents.length, value2: snapshot.context.workItems.length, count: Number(snapshot.context.documents.length) })}
            >
              <ToolbarButton
                type="button"
                variant="ghost"
                size="icon"
                aria-label={t("task.taskDetailPage.openTaskContextValueDocumentsValueWork", { value1: snapshot.context.documents.length, value2: snapshot.context.workItems.length, count: Number(snapshot.context.documents.length) })}
                onClick={onOpenContext}
              >
                <BookOpenText size={17} aria-hidden="true" />
              </ToolbarButton>
            </TaskActionTooltip>
            {snapshot.status === "running" && (
              <>
                <TaskActionTooltip
                  label={t("task.taskDetailPage.pauseTask")}
                  detail={t("task.taskDetailPage.submitPauseCommandToTheCurrentRunner")}
                >
                  <ToolbarButton
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={t("task.taskDetailPage.pauseTask")}
                    disabled={taskControlPending}
                    onClick={onPauseTask}
                  >
                    <Pause size={17} aria-hidden="true" />
                  </ToolbarButton>
                </TaskActionTooltip>
                <TaskActionTooltip
                  label={t("task.taskDetailPage.cancelTask")}
                  detail={t("task.taskDetailPage.cancelCurrentExecutionAndPreserveAuditEvents")}
                >
                  <ToolbarButton
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={t("task.taskDetailPage.cancelTask")}
                    disabled={taskControlPending}
                    onClick={() => {
                      if (
                        !window.confirm(
                          t("task.taskDetailPage.cancelTheCurrentTaskCompletedWorknodesAnd"),
                        )
                      )
                        return;
                      const reason =
                        window.prompt(
                          t("task.taskDetailPage.cancellationReasonOptional"),
                          t("task.taskDetailPage.canceledByUserFromConsole"),
                        ) ?? "";
                      onCancelTask(reason);
                    }}
                  >
                    <CircleStop size={17} aria-hidden="true" />
                  </ToolbarButton>
                </TaskActionTooltip>
              </>
            )}
          </div>
        </Toolbar>
      </TooltipProvider>
    </header>
  );
}

function TaskActionTooltip({
  label,
  detail,
  children,
  className,
}: {
  label: string;
  detail: string;
  children: ReactNode;
  className?: string;
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span
          className={cn("inline-flex shrink-0 items-center", className)}
        >
          {children}
        </span>
      </TooltipTrigger>
      <TooltipContent
        side="bottom"
        align="end"
        className="grid min-w-38 gap-1"
      >
        <strong className="text-2xs font-semibold">{label}</strong>
        <small className="text-3xs leading-snug text-muted-foreground">
          {detail}
        </small>
      </TooltipContent>
    </Tooltip>
  );
}
