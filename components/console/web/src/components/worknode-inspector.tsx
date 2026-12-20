import { useI18n } from "./use-i18n";
import { translate, type Translator } from "../lib/i18n";
import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { adaptivePollInterval } from "../lib/query-feedback";
import {
  ArrowRight, BookOpenText, Check, CheckCircle2, ChevronLeft, ChevronRight, Circle, Crosshair, ExternalLink,
  FileArchive, FileCode2, FileText, GitFork, LoaderCircle, Maximize2, Radio, RotateCcw, TriangleAlert,
} from "lucide-react";
import type {
  ObservabilitySpan,
  StageSnapshot,
  StageStatus,
  TaskContext,
  TaskSnapshot,
  TaskStatus,
} from "../lib/types";
import { stageDisplayOrder, stageTopologyLevels, executionDagLayout as miniDagLayout } from "../lib/stage-dag";
import { StageQueueStatus } from "./execution-dag-presentation";
import { cn, formatBytes } from "../lib/utils";
const DAGCanvas = lazy(() => import("./dag-canvas").then((m) => ({ default: m.DAGCanvas })));
import { StageFileBrowser } from "./worknode-file-browser";
import { getTaskObservabilityTrace } from "../lib/http-api";
import { Disclosure } from "./ui/disclosure";
import { Button } from "./ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import { PageState } from "./product/page";
import {
  centerCameraOnNode,
  ExecutionDagDialog,
  MiniExecutionDag,
  type DagCamera,
  type DagLayout,
} from "./worknode/worknode-execution-dag";
import { InspectedNodeCard, type NodeDetailView } from "./worknode/worknode-node-overview";
import {
  Agent,
  AgentConfigurationUnavailable,
  canResume,
  formatStageDuration,
  formatStageStart,
  recordedAgent,
  stageStatusLabels,
  StageTrace,
  type StageFileTarget,
} from "./worknode/worknode-stage-trace";

const ResultMarkdown = lazy(() =>
  import("./result-markdown").then((module) => ({
    default: module.ResultMarkdown,
  })),
);
export type StageView = "Overview" | "Code" | "Artifacts" | "Trace" | "Agent";
export type InspectorMode = "overview" | "topology" | "stage";
function stageTabs(t: Translator = (key, values) => translate("zh-CN", key, values)) { return [
    { id: "Overview", label: t("workflow.worknodeInspector.overview") },
    { id: "Agent", label: "Agent" },
    { id: "Trace", label: "Trace" },
    { id: "Code", label: t("workflow.worknodeInspector.workspace") },
  ]; }

export function StageInspector({
  workspaceId,
  taskId,
  worknodes,
  stage,
  selectedWorkNodeId,
  taskStatus,
  taskContext,
  mergeRequest,
  mode = "overview",
  view = "Overview",
  connected,
  runtimeAvailable,
  executionGeneration = 1,
  runtimeGeneration = 1,
  onResume,
  onChangeView = () => undefined,
  onSelectStage,
  onOpenReview,
  onOpenStageFile,
  onOpenTopology = () => undefined,
  onBackToOverview = () => undefined,
  onOpenTaskContext,
}: {
  workspaceId: string;
  taskId: string;
  worknodes: StageSnapshot[];
  stage?: StageSnapshot;
  selectedWorkNodeId: string | null;
  taskStatus: TaskStatus;
  taskContext: TaskContext;
  mergeRequest?: TaskSnapshot["mergeRequest"];
  mode?: InspectorMode;
  view?: StageView;
  connected: boolean;
  runtimeAvailable?: boolean;
  executionGeneration?: number;
  runtimeGeneration?: number;
  onResume?: (workNodeId: string) => void;
  onChangeView?: (view: StageView) => void;
  onSelectStage: (workNodeId: string) => void;
  onOpenReview?: (
    workNodeId: string,
    view: "changes" | "workspace" | "trace",
  ) => void;
  onOpenStageFile?: (target: StageFileTarget) => void;
  onOpenTopology?: () => void;
  onBackToOverview?: () => void;
  onOpenTaskContext: () => void;
}) {
  const { t } = useI18n();
  const metadata = stage?.agent;
  const orderedStages = stageDisplayOrder(worknodes);
  const finalWorkNodeId = orderedStages[orderedStages.length - 1]?.id;
  const completedCount = worknodes.filter(
    (item) => item.status === "completed",
  ).length;
  const runState =
    taskStatus === "completed"
      ? t("workflow.worknodeInspector.finished")
      : taskStatus === "failed"
        ? t("workflow.worknodeInspector.stopped")
        : taskStatus === "paused"
          ? t("task.taskSidebar.awaitingApproval")
          : t("workflow.executionDagPresentation.running");

  if (mode === "overview")
    return (
      <TaskExecutionOverview
        workspaceId={workspaceId}
        taskId={taskId}
        worknodes={worknodes}
        selectedWorkNodeId={selectedWorkNodeId}
        taskStatus={taskStatus}
        connected={connected}
        runtimeAvailable={runtimeAvailable}
        executionGeneration={executionGeneration}
        runtimeGeneration={runtimeGeneration}
        onSelectStage={onSelectStage}
        onOpenReview={onOpenReview}
        onOpenStageFile={onOpenStageFile}
        onOpenTaskContext={onOpenTaskContext}
        onResume={onResume}
      />
    );

  if (mode === "topology")
    return (
      <section
        className="flex min-h-0 flex-col"
        data-slot="worknode-inspector"
        data-state="topology"
      >
        <header className="flex flex-wrap items-center gap-3 border-b border-border p-4">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="h-auto px-0 text-sm font-normal text-muted-foreground hover:bg-transparent hover:text-foreground"
            onClick={onBackToOverview}
          >
            <ChevronLeft size={15} />
            {t("workflow.worknodeInspector.executionOverview")}</Button>
          <div className="grid gap-1">
            <span className="text-2xs font-semibold tracking-[0.12em] text-muted-foreground">
              {t("workflow.worknodeInspector.executionWorkflow")}</span>
            <strong className="text-sm text-foreground">
              {completedCount} / {worknodes.length} {t("workflow.worknodeInspector.worknodesCompleted")}</strong>
          </div>
          <span className="ml-auto inline-flex items-center gap-1 rounded-full bg-muted px-2 py-1 text-xs text-muted-foreground">
            <Radio size={14} />
            {runState}
          </span>
        </header>
        <div className="min-h-0 flex-1 overflow-auto" data-slot="dag-canvas">
          <Suspense fallback={<PageState kind="loading" title={t("common.loading")} />}>
            <DAGCanvas
              worknodes={worknodes}
              selectedWorkNodeId={selectedWorkNodeId}
              onSelectStage={onSelectStage}
            />
          </Suspense>
        </div>
      </section>
    );

  if (!stage)
    return (
      <section
        className="grid min-h-0 content-start gap-3 p-5 text-sm text-muted-foreground"
        data-slot="worknode-inspector"
        data-state="empty"
      >
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="h-auto justify-self-start px-0 text-left font-normal text-muted-foreground hover:bg-transparent hover:text-foreground"
          onClick={onBackToOverview}
        >
          <ChevronLeft size={15} />
          {t("workflow.worknodeInspector.executionOverview")}</Button>
        <strong className="text-base text-foreground">{t("workflow.worknodeInspector.selectAWorknode")}</strong>
        <span>{t("workflow.worknodeInspector.openItsOverviewArtifactsOrWorkspaceFrom")}</span>
      </section>
    );

  return (
    <Tabs value={view} onValueChange={(next) => onChangeView(next as StageView)} className="flex min-h-0 flex-1 flex-col">
    <section
      className="flex min-h-0 flex-col"
      data-slot="worknode-inspector"
      data-state={
        view === "Code" || view === "Artifacts" ? "file-workspace" : "detail"
      }
    >
      <header className="flex flex-wrap items-center gap-3 border-b border-border p-4">
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="h-auto px-0 text-sm font-normal text-muted-foreground hover:bg-transparent hover:text-foreground"
          onClick={onBackToOverview}
        >
          <ChevronLeft size={15} />
          {t("workflow.worknodeInspector.executionOverview")}</Button>
        <div className="grid min-w-0 gap-1">
          <span className="text-2xs font-semibold tracking-[0.12em] text-muted-foreground">
            {t("workflow.worknodeInspector.currentWorknode")}</span>
          <strong className="truncate text-sm text-foreground">
            {stage.title}
          </strong>
        </div>
        <small
          className="ml-auto text-xs text-muted-foreground"
          data-state={stage.status}
        >
          {t("workflow.interface.attempt")}{" "}{stage.attempt ?? 1} · G{stage.generation ?? 1} ·{" "}
          {stageStatusLabels(t)[stage.status]}
        </small>
      </header>
      <TabsList
        className="flex gap-1 overflow-x-auto border-b border-border px-3"
        aria-label={t("workflow.worknodeInspector.worknodeDetailView")}
      >
        {stageTabs(t).map((tab) => (
          <TabsTrigger
            key={tab.id}
            className="shrink-0 border-b-2 border-transparent px-3 py-2 text-sm text-muted-foreground data-[state=active]:border-border data-[state=active]:text-foreground"
            value={tab.id}
          >
            {tab.label}
          </TabsTrigger>
        ))}
      </TabsList>
      <TabsContent value="Overview" className="min-h-0 flex-1 overflow-auto" data-slot="stage-detail-scroll">
          <StageOverview
            stage={stage}
            taskContext={taskContext}
            mergeRequest={stage.id === finalWorkNodeId ? mergeRequest : undefined}
            onOpenTaskContext={onOpenTaskContext}
            onOpenCode={() => onChangeView("Code")}
            onOpenArtifacts={() => onChangeView("Artifacts")}
          />
      </TabsContent>
      <TabsContent value="Code" className="min-h-0 flex-1 overflow-auto" data-slot="stage-detail-scroll">
          <StageFileBrowser
            workspaceId={workspaceId}
            taskId={taskId}
            workNodeId={stage.id}
            scope="code"
          />
      </TabsContent>
      <TabsContent value="Artifacts" className="min-h-0 flex-1 overflow-auto" data-slot="stage-detail-scroll">
          <StageFileBrowser
            workspaceId={workspaceId}
            taskId={taskId}
            workNodeId={stage.id}
            scope="artifact"
            onBack={() => onChangeView("Overview")}
          />
      </TabsContent>
      <TabsContent value="Trace" className="min-h-0 flex-1 overflow-auto" data-slot="stage-detail-scroll">
          <StageTrace workspaceId={workspaceId} taskId={taskId} stage={stage} />
      </TabsContent>
      <TabsContent value="Agent" className="min-h-0 flex-1 overflow-auto" data-slot="stage-detail-scroll">
          {recordedAgent(metadata) ? (
            <Agent metadata={metadata} />
          ) : (
            <AgentConfigurationUnavailable />
          )}
      </TabsContent>
    </section>
    </Tabs>
  );
}

function TaskExecutionOverview({
  workspaceId,
  taskId,
  worknodes,
  selectedWorkNodeId: _selectedWorkNodeId,
  taskStatus,
  connected,
  runtimeAvailable,
  executionGeneration,
  runtimeGeneration,
  onSelectStage,
  onOpenReview,
  onOpenStageFile,
  onOpenTaskContext,
  onResume,
}: {
  workspaceId: string;
  taskId: string;
  worknodes: StageSnapshot[];
  selectedWorkNodeId: string | null;
  taskStatus: TaskStatus;
  connected: boolean;
  runtimeAvailable?: boolean;
  executionGeneration: number;
  runtimeGeneration: number;
  onSelectStage: (workNodeId: string) => void;
  onOpenReview?: (
    workNodeId: string,
    view: "changes" | "workspace" | "trace",
  ) => void;
  onOpenStageFile?: (target: StageFileTarget) => void;
  onOpenTaskContext: () => void;
  onResume?: (workNodeId: string) => void;
}) {
  const { t } = useI18n();
  const traceQuery = useQuery({
    queryKey: ["task-observability-trace", workspaceId, taskId],
    queryFn: () => getTaskObservabilityTrace(workspaceId, taskId),
    refetchInterval: adaptivePollInterval({ baseMs: 2_500, maxMs: 20_000, when: () => taskStatus === "running" }),
  });
  const completedCount = worknodes.filter(
    (stage) => stage.status === "completed",
  ).length;
  const progressMax = Math.max(worknodes.length, 1);
  const taskState =
    taskStatus === "completed"
      ? t("environment.agentEnvironmentOnboarding.completed")
      : taskStatus === "failed"
        ? t("workflow.worknodeInspector.stopped")
        : taskStatus === "paused"
          ? t("task.taskSidebar.awaitingApproval")
          : t("workflow.executionDagPresentation.running");
  const connectionState =
    runtimeAvailable === false
      ? t("workflow.worknodeInspector.runtimeUnavailable")
      : taskStatus === "running"
        ? connected
          ? "Live"
          : "Reconnecting"
        : taskStatus === "paused"
          ? "Paused"
          : "Final";
  const levels = useMemo(() => stageTopologyLevels(worknodes), [worknodes]);
  const graphLayout = useMemo(() => miniDagLayout(levels), [levels]);
  const orderedStages = stageDisplayOrder(worknodes);
  const currentNodeId =
    orderedStages.find((stage) => stage.status === "running")?.id ??
    [...orderedStages].reverse().find((stage) => stage.status === "failed")
      ?.id ??
    [...orderedStages].reverse().find((stage) => stage.status === "completed")
      ?.id ??
    orderedStages[0]?.id ??
    null;
  const [inspectedNodeId, setInspectedNodeId] = useState(currentNodeId);
  const [followCurrent, setFollowCurrent] = useState(true);
  const [detailOpen, setDetailOpen] = useState(true);
  const [detailView, setDetailView] = useState<NodeDetailView>("Agent");
  const [fullscreenOpen, setFullscreenOpen] = useState(false);
  const [replayActive, setReplayActive] = useState(false);
  const replayTimer = useRef<number | undefined>(undefined);
  const [dagCamera, setDagCamera] = useState<DagCamera>(() => ({
    centerX: graphLayout.width / 2,
    centerY: graphLayout.height / 2,
    zoom: 1,
  }));
  const parallelLevelCount = levels.filter((level) => level.length > 1).length;
  const inspectedStage =
    orderedStages.find((stage) => stage.id === inspectedNodeId) ??
    orderedStages.find((stage) => stage.id === currentNodeId);
  const inspectedSpan = inspectedStage
    ? currentAttemptSpan(traceQuery.data?.spans ?? [], inspectedStage)
    : undefined;

  useEffect(() => {
    if (!followCurrent || !currentNodeId) return;
    setInspectedNodeId(currentNodeId);
    setDagCamera((camera) =>
      centerCameraOnNode(camera, graphLayout, currentNodeId),
    );
  }, [currentNodeId, followCurrent, graphLayout]);
  useEffect(
    () => () => {
      if (replayTimer.current !== undefined)
        window.clearTimeout(replayTimer.current);
    },
    [],
  );

  const inspectNode = (workNodeId: string) => {
    setInspectedNodeId(workNodeId);
    onSelectStage(workNodeId);
    setDetailOpen(true);
    setDetailView("Agent");
    if (workNodeId !== currentNodeId) setFollowCurrent(false);
    setDagCamera((camera) => centerCameraOnNode(camera, graphLayout, workNodeId));
  };
  const locateCurrent = () => {
    if (!currentNodeId) return;
    setInspectedNodeId(currentNodeId);
    onSelectStage(currentNodeId);
    setDetailOpen(true);
    setFollowCurrent(true);
    setDagCamera((camera) =>
      centerCameraOnNode(camera, graphLayout, currentNodeId),
    );
  };
  const replayGraph = () => {
    if (replayTimer.current !== undefined)
      window.clearTimeout(replayTimer.current);
    setReplayActive(true);
    replayTimer.current = window.setTimeout(() => setReplayActive(false), 900);
  };

  return (
    <aside
      className="h-full min-h-0 min-w-0 w-full overflow-y-auto overflow-x-hidden overscroll-contain [scrollbar-width:none] [&::-webkit-scrollbar]:hidden"
      data-slot="task-execution-inspector"
      aria-label={t("workflow.worknodeInspector.taskExecutionOverview")}
    >
      <header className="flex flex-wrap items-start justify-between gap-2 px-4 pt-2.5 pb-1.5">
        <div className="grid shrink-0 gap-1">
          <span className="text-xs text-muted-foreground">{t("workflow.interface.executionGraph")}</span>
          <strong className="text-base tracking-[-.025em]">
            {completedCount} / {worknodes.length} {t("workflow.worknodeInspector.nodesCompleted")}</strong>
        </div>
        <div className="flex items-center gap-2">
          <span
            className={`inline-flex items-center gap-1.5 rounded-full bg-foreground px-2.5 py-1 text-2xs text-surface-raised whitespace-nowrap ${taskStatus === "failed" || taskStatus === "canceled" ? "bg-destructive-soft text-destructive" : taskStatus === "completed" ? "bg-border-soft text-console-secondary" : ""}`}
            data-state={taskStatus}
          >
            <i className="size-1.5 rounded-full bg-current" />
            {taskState}
          </span>
          <div className="flex items-center gap-1.5">
            <Button
              type="button"
              variant="outline"
              size="icon"
              className="size-7.5 min-h-7.5 rounded-lg border-border bg-surface-raised text-muted-foreground hover:border-foreground hover:bg-foreground hover:text-surface-raised"
              aria-label={t("workflow.worknodeInspector.replayExecutionGraphAnimation")}
              title={t("workflow.worknodeInspector.replayExecutionGraphAnimation")}
              onClick={replayGraph}
            >
              <RotateCcw size={13} />
            </Button>
            <Button
              type="button"
              variant="outline"
              size="icon"
              data-state={followCurrent ? "active" : "idle"}
              className={cn(
                "size-7.5 min-h-7.5 rounded-lg border-border bg-surface-raised text-muted-foreground hover:border-foreground hover:bg-foreground hover:text-surface-raised",
                followCurrent &&
                  "border-foreground bg-foreground text-surface-raised hover:bg-foreground hover:text-surface-raised",
              )}
              aria-label={t("workflow.worknodeInspector.followCurrentNode")}
              title={t("workflow.worknodeInspector.followCurrentNode")}
              onClick={locateCurrent}
            >
              <Crosshair size={13} />
            </Button>
            <Button
              type="button"
              variant="outline"
              size="icon"
              className="size-7.5 min-h-7.5 rounded-lg border-border bg-surface-raised text-muted-foreground hover:border-foreground hover:bg-foreground hover:text-surface-raised"
              aria-label={t("workflow.worknodeInspector.viewExecutionGraphInFullscreen")}
              title={t("workflow.worknodeInspector.viewExecutionGraphInFullscreen")}
              onClick={() => setFullscreenOpen(true)}
            >
              <Maximize2 size={13} />
            </Button>
          </div>
        </div>
      </header>
      <div className="grid gap-2 px-4 pt-1 pb-2.5">
        <div className="relative h-1 overflow-hidden rounded-full bg-border-soft">
          <progress
            className="absolute inset-0 h-1 w-full opacity-0"
            aria-label={t("workflow.worknodeInspector.completedValueValueNodes", { value1: completedCount, value2: worknodes.length })}
            max={progressMax}
            value={completedCount}
          />
          <span
            key={replayActive ? "replay" : "settled"}
            data-testid="execution-replay-progress"
            className={cn(
              "absolute inset-y-0 left-0 origin-left bg-foreground transition-transform duration-700 ease-out motion-reduce:transition-none",
              replayActive && "starting:scale-x-0",
            )}
            style={{
              width: `${worknodes.length ? (completedCount / worknodes.length) * 100 : 0}%`,
            }}
          />
        </div>
        <div className="flex justify-between gap-2 text-3xs text-muted-foreground">
          <span>
            {levels.length} {t("workflow.worknodeInspector.topologicalLayers")}{parallelLevelCount ? t("workflow.worknodeInspector.valueParallelGroups", { value1: parallelLevelCount , count: Number(parallelLevelCount)}) : ""}
          </span>
          <span>
            <code>{connectionState}</code>
            <i>·</i>
            <code>
              G{executionGeneration}/R{runtimeGeneration}
            </code>
          </span>
        </div>
      </div>
      <section
        className="shrink-0 border-b border-border-soft px-3 pb-3"
        data-slot="execution-graph"
      >
        <MiniExecutionDag
          worknodes={orderedStages}
          layout={graphLayout}
          inspectedNodeId={inspectedStage?.id ?? null}
          currentNodeId={currentNodeId}
          camera={dagCamera}
          onCameraChange={setDagCamera}
          onInspect={inspectNode}
          replayActive={replayActive}
        />
      </section>
      {inspectedStage && detailOpen && (
        <InspectedNodeCard
          stage={inspectedStage}
          worknodes={orderedStages}
          span={inspectedSpan}
          spans={traceQuery.data?.spans ?? []}
          current={inspectedStage.id === currentNodeId}
          view={detailView}
          onChangeView={setDetailView}
          onCollapse={() => setDetailOpen(false)}
          onOpenReview={
            onOpenReview
              ? (reviewView) => onOpenReview(inspectedStage.id, reviewView)
              : undefined
          }
          onOpenStageFile={onOpenStageFile}
          onOpenTaskContext={onOpenTaskContext}
          onResume={
            onResume
              ? () => onResume(inspectedStage.id)
              : undefined
          }
        />
      )}
      {!detailOpen && inspectedStage && (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="mx-3 mt-2.5 h-auto min-h-7.5 w-[calc(100%-1.5rem)] justify-between gap-1.5 rounded-md bg-border-soft px-2.5 text-3xs font-normal text-console-secondary hover:bg-border hover:text-foreground"
          data-slot="reopen-node"
          onClick={() => setDetailOpen(true)}
        >
          {t("workflow.worknodeInspector.expandNodeDetails")}<ChevronRight size={13} />
        </Button>
      )}
      <footer className="flex min-h-11 shrink-0 items-center justify-between gap-2.5 px-3.5 text-3xs text-muted-foreground">
        <Button
          type="button"
          variant="ghost"
          size="sm"
          data-state={followCurrent ? "active" : "idle"}
          className={cn(
            "h-auto min-h-7.5 gap-1.5 px-0 text-3xs font-normal text-muted-foreground hover:bg-transparent hover:text-foreground",
            followCurrent && "text-console-secondary",
          )}
          onClick={() =>
            followCurrent ? setFollowCurrent(false) : locateCurrent()
          }
        >
          <Crosshair size={11} />
          {followCurrent ? t("workflow.worknodeInspector.followingCurrentExecution") : t("workflow.worknodeInspector.followCurrentExecution")}
        </Button>
        <span data-state={taskStatus}>
          {taskStatus === "running" && <i />}
          {connectionState}
        </span>
      </footer>
      <ExecutionDagDialog
        open={fullscreenOpen}
        worknodes={orderedStages}
        layout={graphLayout}
        inspectedNodeId={inspectedStage?.id ?? null}
        currentNodeId={currentNodeId}
        camera={dagCamera}
        onCameraChange={setDagCamera}
        onInspect={inspectNode}
        onLocateCurrent={locateCurrent}
        onClose={() => setFullscreenOpen(false)}
      />
    </aside>
  );
}



export function StageOverview({
  stage,
  taskContext,
  mergeRequest,
  onOpenTaskContext,
  onOpenCode,
  onOpenArtifacts,
}: {
  stage: StageSnapshot;
  taskContext: TaskContext;
  mergeRequest?: TaskSnapshot["mergeRequest"];
  onOpenTaskContext: () => void;
  onOpenCode: () => void;
  onOpenArtifacts: () => void;
}) {
  const { t } = useI18n();
  const taskInputs =
    stage.inputs?.filter((input) => input.startsWith("task.")) ?? [];
  const inputs = stage.inputs?.length
    ? stage.inputs
    : [stage.dependsOn?.length ? t("workflow.worknodeInspector.upstreamWorknodeArtifacts") : "task.request"];
  const outputs = stage.outputs?.length ? stage.outputs : [`${stage.id}.md`];
  const artifactCount = stage.artifacts?.length ?? 0;
  const status = outcomeFor(stage, artifactCount, t);
  const StatusIcon = status.icon;

  return (
    <div className="grid gap-4 p-5" data-slot="stage-overview">
      <section
        className="flex gap-3 rounded-2xl border border-border bg-surface-subtle p-4"
        data-slot="stage-outcome"
        data-state={stage.status}
      >
        <span className="grid size-10 shrink-0 place-items-center rounded-xl bg-surface-raised text-console-secondary">
          <StatusIcon
            className={stage.status === "running" ? "animate-spin" : undefined}
            size={20}
          />
        </span>
        <div className="min-w-0">
          <span className="block text-xs font-medium text-muted-foreground">
            {status.label}
          </span>
          <strong className="mt-1 block text-sm text-foreground">
            {status.summary}
          </strong>
          {stage.failure && (
            <p className="mt-2 text-xs leading-5 text-destructive">
              {stage.failure}
            </p>
          )}
        </div>
      </section>

      <section
        className="rounded-2xl border border-border bg-surface-raised"
        aria-labelledby="stage-artifact-title"
        data-slot="stage-artifacts"
      >
        <header className="flex items-end justify-between gap-3 border-b border-border p-4">
          <div>
            <span className="text-2xs font-semibold tracking-[0.12em] text-muted-foreground">
              {t("workflow.interface.worknodeOutputs")}</span>
            <h3
              id="stage-artifact-title"
              className="mt-1 text-sm font-semibold text-foreground"
            >
              {t("workflow.worknodeInspector.thisWorknodeSArtifacts")}</h3>
          </div>
          <Button
            className="h-auto gap-1 px-0 text-xs font-normal text-muted-foreground hover:bg-transparent hover:text-foreground"
            variant="ghost"
            size="sm"
            type="button"
            onClick={onOpenArtifacts}
          >
            {t("workflow.worknodeInspector.viewAll")}{" "}<ArrowRight size={13} />
          </Button>
        </header>
        {stage.artifacts?.length ? (
          <ul className="divide-y divide-border">
            {stage.artifacts.map((artifact) => (
              <li key={`${artifact.path}-${artifact.sha256}`}>
                <Button
                  className="grid h-auto w-full grid-cols-[auto_minmax(0,1fr)_auto_auto] items-center gap-3 rounded-none p-4 text-left font-normal hover:bg-surface-subtle"
                  variant="ghost"
                  type="button"
                  onClick={onOpenArtifacts}
                >
                  <FileText className="text-muted-foreground" size={16} />
                  <span className="min-w-0">
                    <strong className="block truncate text-sm font-medium text-foreground">
                      {artifact.name}
                    </strong>
                    <small
                      className="block truncate text-xs text-muted-foreground"
                      title={artifact.path}
                    >
                      {artifact.path}
                    </small>
                  </span>
                  <code className="font-mono text-2xs text-muted-foreground">
                    {formatBytes(artifact.size)}
                  </code>
                  <ChevronRight className="text-muted-foreground" size={14} />
                </Button>
              </li>
            ))}
          </ul>
        ) : (
          <div
            className="flex items-start gap-3 p-4 text-muted-foreground"
            data-slot="empty-artifacts"
          >
            <FileArchive size={17} />
            <span>
              <strong className="block text-sm font-medium text-console-secondary">
                {t("workflow.worknodeInspector.noDeclaredArtifactsYet")}</strong>
              <small className="mt-1 block text-xs leading-5">
                {stage.status === "pending" || stage.status === "running"
                  ? t("workflow.worknodeInspector.actualFilesAppearHereAfterTheWorknode")
                  : t("workflow.worknodeInspector.theCurrentAttemptHasNoFrozenArtifacts")}
              </small>
            </span>
          </div>
        )}
      </section>

      {(stage.result || mergeRequest) && (
        <section
          className="rounded-2xl border border-border bg-surface-raised"
          aria-labelledby="stage-summary-title"
          data-slot="stage-result"
        >
          <header className="border-b border-border p-4">
            <span className="text-2xs font-semibold tracking-[0.12em] text-muted-foreground">
              {t("workflow.interface.worknodeSummary")}</span>
            <h3
              id="stage-summary-title"
              className="mt-1 text-sm font-semibold text-foreground"
            >
              {t("workflow.worknodeInspector.completionSummary")}</h3>
          </header>
          {stage.result && (
            <div className="p-4" data-slot="result-markdown">
              <Suspense
                fallback={
                  <span className="text-sm text-muted-foreground">{t("workflow.worknodeInspector.rendering")}</span>
                }
              >
                <ResultMarkdown
                  key={`${stage.id}-${stage.attempt ?? 1}`}
                  content={stage.result}
                />
              </Suspense>
            </div>
          )}
          {mergeRequest && (
            <div
              className={cn(
                "grid gap-3 bg-surface-subtle p-4 grid-cols-[minmax(0,1fr)_auto] items-center",
                stage.result && "border-t border-border",
              )}
              aria-label={t("workflow.worknodeInspector.taskControlledPublicationResult")}
              data-slot="stage-publication-result"
            >
              <div className="flex items-start gap-2">
                <CheckCircle2 className="mt-0.5 text-success" size={16} />
                <span>
                  <small className="block text-xs text-muted-foreground">
                    {t("workflow.worknodeInspector.worknodeControlledPublicationResult")}</small>
                  <strong className="block text-sm text-foreground">
                    {mergeRequest.provider === "github" ? "PR" : "MR"} #
                    {mergeRequest.number} {t("workflow.worknodeInspector.created")}</strong>
                </span>
              </div>
              <code className="font-mono text-2xs text-muted-foreground">
                {mergeRequest.branch}
              </code>
              <a
                className="inline-flex min-w-0 items-center gap-1 text-xs text-info hover:underline col-span-2"
                aria-label={t("workflow.worknodeInspector.openValueValue", { value1: mergeRequest.provider === "github" ? "PR" : "MR", value2: mergeRequest.number })}
                href={mergeRequest.url}
                target="_blank"
                rel="noreferrer"
              >
                <span className="truncate">{mergeRequest.url}</span>
                <ExternalLink size={13} />
              </a>
            </div>
          )}
        </section>
      )}

      <section
        className="grid gap-3"
        aria-label={t("workflow.worknodeInspector.worknodeExecutionDetails")}
        data-slot="stage-progressive-details"
      >
        <Disclosure
          title={t("workflow.worknodeInspector.inputAndOutputContracts")}
          icon={<GitFork size={15} />}
          meta={
            <>
              <Check size={13} />
              {t("workflow.worknodeInspector.validated")}</>
          }
        >
          <div className="p-3">
            <div className="grid gap-3 grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] items-center">
              <div>
                <span className="text-xs text-muted-foreground">{t("workflow.worknodeInspector.read")}</span>
                <div className="mt-2 flex flex-wrap gap-2">
                  {inputs.map((input) => (
                    <code
                      className="rounded bg-muted px-2 py-1 font-mono text-2xs"
                      key={input}
                    >
                      {input}
                    </code>
                  ))}
                </div>
              </div>
              <ArrowRight
                className="text-muted-foreground block"
                size={18}
              />
              <div>
                <span className="text-xs text-muted-foreground">{t("workflow.worknodeInspector.generated")}</span>
                <div className="mt-2 flex flex-wrap gap-2">
                  {outputs.map((output) => (
                    <code
                      className="rounded bg-muted px-2 py-1 font-mono text-2xs"
                      key={output}
                    >
                      {output}
                    </code>
                  ))}
                </div>
              </div>
            </div>
          </div>
        </Disclosure>
        <Disclosure
          title={t("workflow.worknodeInspector.contextAndVerificationEvidence")}
          icon={<BookOpenText size={15} />}
          meta={
            taskInputs.length > 0
              ? `Context r${taskContext.revision}`
              : t("workflow.worknodeInspector.codeSnapshot")
          }
        >
          <div className="grid gap-2 p-3" data-slot="stage-evidence-links">
            {taskInputs.length > 0 && (
              <Button
                className="h-auto w-full justify-start gap-3 rounded-xl p-2 text-left font-normal hover:bg-surface-subtle"
                variant="ghost"
                type="button"
                onClick={onOpenTaskContext}
              >
                <BookOpenText size={16} />
                <span className="min-w-0 flex-1">
                  <strong className="block text-sm">{t("task.createTaskPage.taskContext")}</strong>
                  <small className="block text-xs text-muted-foreground">
                    {taskContext.documents.length} {t("workflow.worknodeInspector.documents")}{" "}
                    {taskContext.workItems.length} {t("workflow.worknodeInspector.workItems")}</small>
                </span>
                <ArrowRight size={15} />
              </Button>
            )}
            <Button
              className="h-auto w-full justify-start gap-3 rounded-xl p-2 text-left font-normal hover:bg-surface-subtle"
              variant="ghost"
              type="button"
              onClick={onOpenCode}
            >
              <FileCode2 size={16} />
              <span className="min-w-0 flex-1">
                <strong className="block text-sm">{t("workflow.worknodeInspector.codeSnapshot")}</strong>
                <small className="block text-xs text-muted-foreground">
                  {stage.codeRevision
                    ? stage.codeRevision.slice(0, 10)
                    : t("workflow.worknodeInspector.noFrozenCodeForTheCurrentWorknode")}
                </small>
              </span>
              <ArrowRight size={15} />
            </Button>
          </div>
        </Disclosure>
      </section>
    </div>
  );
}

function outcomeFor(stage: StageSnapshot, artifactCount: number, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  if (stage.status === "failed")
    return {
      label: t("workflow.stageNode.executionFailed"),
      summary: t("workflow.worknodeInspector.theCurrentWorknodeHasNotPassedCheck"),
      icon: TriangleAlert,
    };
  if (stage.status === "running")
    return {
      label: t("workflow.worknodeInspector.running"),
      summary: t("workflow.worknodeInspector.theAgentIsProcessingThisWorknodeResults"),
      icon: LoaderCircle,
    };
  if (stage.status === "pending")
    return {
      label: t("workflow.stageNode.waitingToRun"),
      summary: t("workflow.worknodeInspector.thisWorknodeStartsAutomaticallyWhenUpstreamDependencies"),
      icon: Circle,
    };
  if (stage.status === "superseded")
    return {
      label: t("workflow.stageNode.supersededByANewExecution"),
      summary: t("workflow.worknodeInspector.thisIsAHistoricalAttemptRetainedFor"),
      icon: RotateCcw,
    };
  return {
    label: t("workflow.worknodeInspector.executionComplete"),
    summary:
      artifactCount > 0
        ? t("workflow.worknodeInspector.generatedValueDeclaredArtifactsAndFrozeThe", { value1: artifactCount , count: Number(artifactCount)})
        : t("workflow.worknodeInspector.theWorknodeContractPassedAndExecutionResults"),
    icon: CheckCircle2,
  };
}

function currentAttemptSpan(spans: ObservabilitySpan[], stage: StageSnapshot) {
  return spans.find(
    (span) =>
      span.name === "stage.attempt" &&
      span.workNodeId === stage.id &&
      span.attempt === (stage.attempt ?? 1),
  );
}
