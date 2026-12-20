import { lazy, Suspense } from "react";
import { PanelRightClose } from "lucide-react";
import { ExperienceLearningDetails, ExperienceLearningSummary, learningSummary } from "../experience-learning";
import { TaskArchiveDetails, TaskArchiveFooter, type useTaskConversationArchive } from "../task-conversation-archive";
import { ResizableSplitPane } from "../resizable-split-pane";
import { Button } from "../ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "../ui/popover";
import { useI18n } from "../use-i18n";
import { getTaskEventContent } from "../../lib/http-api";
import { formatTranslatedError, LocalizedError } from "../../lib/i18n-errors";
import type { SessionMessageModel, TaskEvent, TaskSnapshot } from "../../lib/types";
import { cn } from "../../lib/utils";
import { TaskPreparationWorkspace } from "./task-detail-creation";
import type { TaskStageSurface } from "./task-detail-header";
import {
  type LifecycleView,
  TaskLifecycleInspector,
  TaskStageSurface as TaskStageSurfacePanel,
  WorkspaceLoading,
} from "./task-detail-surfaces";

const SessionTimeline = lazy(() =>
  import("../session-timeline").then((module) => ({
    default: module.SessionTimeline,
  })),
);
const StageInspector = lazy(() =>
  import("../worknode-inspector").then((module) => ({
    default: module.StageInspector,
  })),
);

type TaskDetailWorkbenchProps = {
  workspaceId: string;
  taskId: string;
  snapshot: TaskSnapshot;
  events: TaskEvent[];
  connected: boolean;
  selectedWorkNodeId: string | null;
  selectedStage?: TaskSnapshot["worknodes"][number];
  surfaceStage?: TaskSnapshot["worknodes"][number];
  activeStages: TaskSnapshot["worknodes"];
  completedCount: number;
  followsActiveStage: boolean;
  flowAvailable: boolean;
  creationOnly: boolean;
  inspectorVisible: boolean;
  workflowDrawerOpen: boolean;
  workflowView: "overview" | "learning" | "archive";
  lifecycleView: LifecycleView;
  stageSurface: TaskStageSurface | null;
  archiveStatus: ReturnType<typeof useTaskConversationArchive>;
  archiveDocument: ReturnType<typeof useTaskConversationArchive>;
  retryCapturePending: boolean;
  retryCaptureIsError: boolean;
  retryCaptureError: unknown;
  retryCreationPending: boolean;
  sendSessionMessagePending: boolean;
  onRetryCapture: () => void;
  onRetryCreation: () => void;
  onSelectStage: (workNodeId: string) => void;
  onFollowActive: () => void;
  onSendSessionMessage: (input: {
    workNodeId: string;
    message: string;
    force: boolean;
    selection?: SessionMessageModel;
  }) => Promise<void>;
  onSetResumeRequest: (req: { workNodeId: string; initialText?: string }) => void;
  onSetLifecycleView: (view: LifecycleView) => void;
  onSetInspectorVisible: (visible: boolean | ((value: boolean) => boolean)) => void;
  onSetWorkflowDrawerOpen: (open: boolean) => void;
  onSetWorkflowView: (view: "overview" | "learning" | "archive") => void;
  onSetStageSurface: (surface: TaskStageSurface | null) => void;
  onOpenContext: () => void;
};

export function TaskDetailWorkbench({
  workspaceId,
  taskId,
  snapshot,
  events,
  connected,
  selectedWorkNodeId,
  selectedStage,
  surfaceStage,
  activeStages,
  completedCount,
  followsActiveStage,
  flowAvailable,
  creationOnly,
  inspectorVisible,
  workflowDrawerOpen,
  workflowView,
  lifecycleView,
  stageSurface,
  archiveStatus,
  archiveDocument,
  retryCapturePending,
  retryCaptureIsError,
  retryCaptureError,
  retryCreationPending,
  sendSessionMessagePending,
  onRetryCapture,
  onRetryCreation,
  onSelectStage,
  onFollowActive,
  onSendSessionMessage,
  onSetResumeRequest,
  onSetLifecycleView,
  onSetInspectorVisible,
  onSetWorkflowDrawerOpen,
  onSetWorkflowView,
  onSetStageSurface,
  onOpenContext,
}: TaskDetailWorkbenchProps) {
  const { t, formatNumber } = useI18n();
  const learningTarget = { workspaceId, scope: "task" as const, scopeId: taskId };
  const learningStatus = snapshot.memoryContribution
    ? learningSummary(snapshot.memoryContribution).title
    : undefined;

  const workflowInspector = (
    <Suspense fallback={<WorkspaceLoading label={t("task.taskDetailPage.loadingFlowExecutionStatus")} />}>
      <StageInspector
        workspaceId={workspaceId}
        taskId={taskId}
        worknodes={snapshot.worknodes}
        stage={selectedStage}
        selectedWorkNodeId={selectedWorkNodeId ?? null}
        taskStatus={snapshot.status}
        taskContext={snapshot.context}
        mergeRequest={snapshot.mergeRequest}
        connected={connected}
        runtimeAvailable={snapshot.runtimeAvailable}
        executionGeneration={snapshot.executionGeneration}
        runtimeGeneration={snapshot.runtimeGeneration}
        onResume={(workNodeId) => onSetResumeRequest({ workNodeId })}
        onSelectStage={(workNodeId) => {
          onSetLifecycleView("progress");
          onSelectStage(workNodeId);
          onSetWorkflowDrawerOpen(false);
        }}
        onOpenReview={(workNodeId, view) => {
          onSelectStage(workNodeId);
          onSetStageSurface({ workNodeId, view });
          onSetInspectorVisible(true);
          onSetWorkflowDrawerOpen(false);
        }}
        onOpenStageFile={(file) => {
          onSelectStage(file.workNodeId);
          onSetStageSurface({ workNodeId: file.workNodeId, view: "file", file });
          onSetInspectorVisible(true);
          onSetWorkflowDrawerOpen(false);
        }}
        onOpenTaskContext={onOpenContext}
      />
    </Suspense>
  );

  const renderWorkflowCard = (reviewContext = false) => (
    <>
      {inspectorVisible && !reviewContext && !workflowDrawerOpen && (
        <aside
          data-slot="workflow-rail"
          className="flex h-full w-[clamp(18rem,28%,25rem)] shrink-0 min-h-0 min-w-0 flex-col overflow-hidden border-l border-border-soft bg-surface-raised text-foreground"
          aria-label={t("workflow.interface.workflow")}
        >
          {workflowView === "learning" ? (
            <ExperienceLearningDetails
              target={learningTarget}
              capture={snapshot.memoryContribution}
              onRetryCapture={onRetryCapture}
              captureRetrying={retryCapturePending}
              captureRetryError={retryCaptureIsError ? formatTranslatedError(t, retryCaptureError) : undefined}
              onBack={() => onSetWorkflowView("overview")}
            />
          ) : workflowView === "archive" ? (
            <TaskArchiveDetails
              archive={archiveDocument}
              workspaceId={workspaceId}
              taskId={taskId}
              executionGeneration={snapshot.executionGeneration}
              onBack={() => onSetWorkflowView("overview")}
            />
          ) : (
            <>
              <header className="flex min-h-10 shrink-0 items-center justify-between gap-2 border-b border-border-soft px-3.5 py-1.5">
                <span className="flex min-w-0 items-baseline gap-2">
                  <strong className="shrink-0 text-xs font-semibold">{t("workflow.interface.workflow")}</strong>
                  <small className="truncate text-3xs text-muted-foreground">
                    {t("workflow.interface.taskExecutionContext")}
                  </small>
                </span>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="size-7 min-h-7 shrink-0 text-muted-foreground hover:text-foreground"
                  aria-label={t("task.taskDetailPage.collapseWorkflow")}
                  title={t("task.taskDetailPage.collapseWorkflow")}
                  onClick={() => onSetInspectorVisible(false)}
                >
                  <PanelRightClose size={15} aria-hidden="true" />
                </Button>
              </header>
              <div
                data-slot="workflow-card-body"
                className="flex-1 min-h-0 min-w-0 overflow-y-auto overscroll-contain [&_[data-slot=node-detail-panel]]:max-h-none [&_[data-slot=node-detail-panel]]:overflow-visible [&_[data-slot=task-execution-inspector]]:h-auto [&_[data-slot=task-execution-inspector]]:overflow-visible"
              >
                {workflowInspector}
              </div>
              <ExperienceLearningSummary capture={snapshot.memoryContribution} onOpen={() => onSetWorkflowView("learning")} />
              <TaskArchiveFooter archive={archiveStatus} onOpen={() => onSetWorkflowView("archive")} />
            </>
          )}
        </aside>
      )}
      <Popover
        open={workflowDrawerOpen}
        onOpenChange={(open) => {
          onSetWorkflowDrawerOpen(open);
          if (!open) onSetWorkflowView("overview");
        }}
      >
        <PopoverTrigger asChild>
          <Button
            type="button"
            variant="outline"
            size="sm"
            data-slot="workflow-compact-trigger"
            className={cn(
              "absolute right-3 top-3 z-30 h-auto min-h-9 items-center gap-2 rounded-xl border-border bg-surface-raised px-3 text-xs font-normal text-console-secondary shadow-popover transition-colors hover:bg-surface-subtle motion-reduce:transition-none",
              reviewContext ? "inline-flex" : "hidden",
            )}
            aria-label={t("task.taskDetailPage.openWorkflowDetails")}
          >
            <span className="size-1.5 rounded-full bg-success" />
            {t("workflow.interface.workflow2")}
            {formatNumber(completedCount)}/{formatNumber(snapshot.worknodes.length)}
            {learningStatus ? ` · ${learningStatus}` : ""}
          </Button>
        </PopoverTrigger>
        <PopoverContent
          role="dialog"
          aria-label={t("workflow.interface.workflow")}
          side="bottom"
          align="end"
          className="flex max-h-[min(680px,calc(100dvh-24px))] w-[min(26.25rem,calc(100vw-24px))] min-w-0 flex-col overflow-hidden p-0"
        >
          {workflowView === "learning" ? (
            <ExperienceLearningDetails
              target={learningTarget}
              capture={snapshot.memoryContribution}
              onRetryCapture={onRetryCapture}
              captureRetrying={retryCapturePending}
              captureRetryError={retryCaptureIsError ? formatTranslatedError(t, retryCaptureError) : undefined}
              onBack={() => onSetWorkflowView("overview")}
            />
          ) : workflowView === "archive" ? (
            <TaskArchiveDetails
              archive={archiveDocument}
              workspaceId={workspaceId}
              taskId={taskId}
              executionGeneration={snapshot.executionGeneration}
              onBack={() => onSetWorkflowView("overview")}
            />
          ) : (
            <>
              <div
                data-slot="workflow-drawer"
                className="min-h-0 flex-1 overflow-y-auto overscroll-contain [&_[data-slot=node-detail-panel]]:max-h-none [&_[data-slot=node-detail-panel]]:overflow-visible [&_[data-slot=task-execution-inspector]]:h-auto [&_[data-slot=task-execution-inspector]]:overflow-visible"
              >
                {workflowInspector}
              </div>
              <ExperienceLearningSummary capture={snapshot.memoryContribution} onOpen={() => onSetWorkflowView("learning")} />
              <TaskArchiveFooter archive={archiveStatus} onOpen={() => onSetWorkflowView("archive")} />
            </>
          )}
        </PopoverContent>
      </Popover>
      {!reviewContext && !inspectorVisible && (
        <Button
          type="button"
          variant="outline"
          size="sm"
          data-slot="workflow-rail-trigger"
          className="absolute right-3 top-3 z-30 inline-flex h-auto min-h-9 items-center gap-2 rounded-xl border-border bg-surface-raised px-3 text-xs font-normal text-console-secondary shadow-popover transition-colors hover:bg-surface-subtle motion-reduce:transition-none"
          aria-label={t("task.taskDetailPage.expandWorkflowSidebar")}
          onClick={() => onSetInspectorVisible(true)}
        >
          <span className="size-1.5 rounded-full bg-success" />
          {t("workflow.interface.workflow2")}
          {formatNumber(completedCount)}/{formatNumber(snapshot.worknodes.length)}
          {learningStatus ? ` · ${learningStatus}` : ""}
        </Button>
      )}
    </>
  );

  const renderSessionWorkspace = (reviewContext = false) => (
    <div
      data-slot="agent-session-workspace"
      className="relative h-full min-h-0 min-w-0 flex-1 overflow-hidden @container/session"
    >
      <div
        data-slot="agent-session-layout"
        className="relative flex size-full min-h-0 min-w-0 overflow-hidden"
      >
        <div
          data-slot="agent-session-panel"
          className={cn(
            "flex h-full min-h-0 min-w-0 flex-1 overflow-hidden",
            (reviewContext || !inspectorVisible || workflowDrawerOpen) &&
              "[&_[data-slot=session-top-bar]]:pr-36",
          )}
        >
          <Suspense fallback={<WorkspaceLoading label={t("task.taskDetailPage.loadingAcpSession")} />}>
            <SessionTimeline
              executionGeneration={snapshot.executionGeneration ?? 1}
              runtimeGeneration={snapshot.runtimeGeneration ?? 1}
              taskId={taskId}
              workspaceId={workspaceId}
              taskModel={snapshot.model}
              stage={selectedStage}
              activeStages={activeStages}
              events={events}
              connected={connected}
              runtimeAvailable={snapshot.runtimeAvailable}
              followsActiveStage={followsActiveStage}
              sending={sendSessionMessagePending}
              awaitingInput={
                Boolean(snapshot.pendingApproval && snapshot.status === "paused") ||
                Boolean(selectedStage && snapshot.questions?.some((question) => question.taskScope?.workNodeId === selectedStage.id && question.state === "pending"))
              }
              onSelectStage={onSelectStage}
              onFollowActive={onFollowActive}
              onLoadEventContent={(contentId, offset) =>
                getTaskEventContent(workspaceId, taskId, contentId, offset)
              }
              onSend={(message, force, selection) =>
                selectedStage
                  ? onSendSessionMessage({
                      workNodeId: selectedStage.id,
                      message,
                      force,
                      selection,
                    })
                  : Promise.reject(new LocalizedError("task.taskDetailPage.noWorknodeSelected"))
              }
              onResume={(message) => {
                if (!selectedStage) return Promise.reject(new LocalizedError("task.taskDetailPage.noWorknodeSelected"));
                onSetResumeRequest({ workNodeId: selectedStage.id, initialText: message });
              }}
            />
          </Suspense>
        </div>
        {renderWorkflowCard(reviewContext)}
      </div>
    </div>
  );

  return (
    <div
      data-slot="task-workbench"
      data-stage-surface={surfaceStage ? "open" : undefined}
      className={cn(
        "relative min-h-0 flex-1 overflow-hidden bg-surface-raised text-foreground",
        surfaceStage &&
          "[&>[data-slot=resizable-split-pane]]:grid-cols-[minmax(0,var(--split-left))_9px_minmax(0,1fr)] [&>[data-slot=resizable-split-pane]>[data-slot=split-pane-left]]:flex [&>[data-slot=resizable-split-pane]>[data-slot=split-pane-divider]]:block [&>[data-slot=resizable-split-pane]>[data-slot=split-pane-right]]:flex",
        creationOnly &&
          "[&_[data-slot=resizable-split-pane]]:relative [&_[data-slot=resizable-split-pane]]:grid-cols-1 [&_[data-slot=split-pane-divider]]:hidden [&_[data-slot=split-pane-right]]:absolute [&_[data-slot=split-pane-right]]:top-4 [&_[data-slot=split-pane-right]]:right-4 [&_[data-slot=split-pane-right]]:z-30 [&_[data-slot=split-pane-right]]:flex [&_[data-slot=split-pane-right]]:h-auto [&_[data-slot=split-pane-right]]:max-h-[calc(100%-2rem)] [&_[data-slot=split-pane-right]]:w-[min(380px,calc(100%-2rem))] [&_[data-slot=split-pane-right]]:overflow-visible",
        creationOnly && !inspectorVisible && "[&_[data-slot=split-pane-right]]:hidden",
      )}
    >
      {creationOnly ? (
        <ResizableSplitPane
          key="progress"
          storageKey="fusion:task-lifecycle-split:overview"
          defaultLeftPercent={70}
          minLeftPixels={460}
          minLeftPercent={70}
          maxLeftPercent={90}
          minRightPixels={180}
          label={t("task.taskDetailPage.resizeTaskWorkspaceAndStatusPanels")}
          left={
            <TaskPreparationWorkspace
              snapshot={snapshot}
              retrying={retryCreationPending}
              inspectorVisible={inspectorVisible}
              onRetry={onRetryCreation}
            />
          }
          right={
            <TaskLifecycleInspector
              snapshot={snapshot}
              view={lifecycleView}
              flowAvailable={flowAvailable}
              retrying={retryCreationPending}
              onRetryCreation={onRetryCreation}
              onChangeView={onSetLifecycleView}
              onClose={() => onSetInspectorVisible(false)}
              onOpenTaskContext={onOpenContext}
            >
              {workflowInspector}
            </TaskLifecycleInspector>
          }
        />
      ) : surfaceStage && stageSurface ? (
        <ResizableSplitPane
          key="stage-surface"
          storageKey="fusion:task-stage-surface-split"
          defaultLeftPercent={50}
          minLeftPixels={420}
          minLeftPercent={35}
          maxLeftPercent={65}
          minRightPixels={420}
          label={t("task.taskDetailPage.resizeTaskSessionAndWorknodeWorkspacePanels")}
          left={renderSessionWorkspace(true)}
          right={
            <TaskStageSurfacePanel
              workspaceId={workspaceId}
              taskId={taskId}
              runtimeGeneration={snapshot.runtimeGeneration ?? 1}
              executionGeneration={snapshot.executionGeneration ?? 1}
              stage={surfaceStage}
              view={stageSurface.view}
              file={stageSurface.file}
              onChangeView={(view) => onSetStageSurface({ workNodeId: surfaceStage.id, view })}
              onClose={() => onSetStageSurface(null)}
            />
          }
        />
      ) : (
        renderSessionWorkspace()
      )}
    </div>
  );
}
