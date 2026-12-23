import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { Link, useLocation, useParams, useSearchParams } from "react-router-dom";
import { stringify } from "yaml";
import { TaskUserQuestions } from "../components/task-user-questions";
import { useTaskConversationArchive } from "../components/task-conversation-archive";
import { TaskDetailHeader, type TaskStageSurface } from "../components/task-detail/task-detail-header";
import {
  TaskDetailApprovalBanner,
  TaskDetailOverlays,
} from "../components/task-detail/task-detail-overlays";
import {
  type LifecycleView,
  PersonalSubscriptionTaskDetail,
  WorkspaceLoading,
} from "../components/task-detail/task-detail-surfaces";
import { TaskDetailWorkbench } from "../components/task-detail/task-detail-workbench";
import { useTaskDetailController } from "../components/task-detail/use-task-detail-controller";
import { Button } from "../components/ui/button";
import { useI18n } from "../components/use-i18n";
import { workflowFailure, formatWorkflowFeedback } from "../lib/i18n/workflow-feedback";
import { isTaskStatusActive } from "../lib/task-polling";
import { useTaskStore } from "../store/task-store";

const FlowCreatePage = lazy(() => import("./flow-create-page").then((m) => ({ default: m.FlowCreatePage })));
const WorkNodeCreatePage = lazy(() => import("./worknode-create-page").then((m) => ({ default: m.WorkNodeCreatePage })));

function generatedTemplateName(value: string, fallback: string) {
  return value.toLowerCase().replace(/^[^a-z]+/, "").replace(/[^a-z0-9]+/g, "-").slice(0, 63).replace(/-$/, "") || fallback;
}

export function TaskDetailPage() {
  const { t } = useI18n();
  const { workspaceId = "", taskId = "" } = useParams();
  const { pathname } = useLocation();
  const [searchParams] = useSearchParams();
  const targetWorkNodeId = searchParams.get("stage") ?? "";
  const interactionEvidencePath = searchParams.get("interactionEvidence") ?? "";
  const [contextOpen, setContextOpen] = useState(false);
  const [runEpoch, setRunEpoch] = useState(0);
  const [resumeRequest, setResumeRequest] = useState<{
    workNodeId: string;
    initialText?: string;
  } | null>(null);
  const [restoreOpen, setRestoreOpen] = useState(false);
  const [saveGeneratedOpen, setSaveGeneratedOpen] = useState(false);
  const [lifecycleView, setLifecycleView] = useState<LifecycleView>("progress");
  const [inspectorVisible, setInspectorVisible] = useState(true);
  const [workflowDrawerOpen, setWorkflowDrawerOpen] = useState(false);
  const [workflowView, setWorkflowView] = useState<"overview" | "learning" | "archive">("overview");
  const [stageSurface, setStageSurface] = useState<TaskStageSurface | null>(null);
  const autoSelectedFlowTask = useRef("");
  const {
    snapshot,
    events,
    connected,
    selectedWorkNodeId,
    followsActiveStage,
    error,
    reset,
    setSnapshot,
    applyEvent,
    setConnected,
    selectStage,
    followActiveStage,
    setError,
  } = useTaskStore();
  const archiveStatus = useTaskConversationArchive(workspaceId, taskId, snapshot?.executionGeneration, inspectorVisible || workflowDrawerOpen, true);
  const archiveDocument = useTaskConversationArchive(workspaceId, taskId, snapshot?.executionGeneration, workflowView === "archive", false);

  const {
    retryCapture,
    retryCreation,
    runtimeSnapshots,
    generatedFlow,
    resumeMutation,
    restoreMutation,
    sendSessionMessage,
    taskControl,
  } = useTaskDetailController({
    workspaceId,
    taskId,
    targetWorkNodeId,
    interactionEvidencePath,
    snapshot,
    events,
    runEpoch,
    restoreOpen,
    setRunEpoch,
    setRestoreOpen,
    setResumeRequest,
    setStageSurface,
    setInspectorVisible,
    reset,
    setSnapshot,
    applyEvent,
    setConnected,
    selectStage,
    setError,
  });

  const selectedStage = snapshot?.worknodes.find(
    (stage) => stage.id === selectedWorkNodeId,
  );
  const surfaceStage = snapshot?.worknodes.find(
    (stage) => stage.id === stageSurface?.workNodeId,
  );
  const activeStages =
    snapshot?.worknodes.filter((stage) => stage.status === "running") ?? [];
  const completedCount =
    snapshot?.worknodes.filter((stage) => stage.status === "completed").length ??
    0;
  const flowAvailable = Boolean(
    snapshot &&
      snapshot.status !== "creating" &&
      !snapshot.creation?.failure &&
      snapshot.worknodes.length > 0,
  );

  useEffect(() => {
    setLifecycleView("progress");
    setStageSurface(null);
    autoSelectedFlowTask.current = "";
  }, [taskId]);
  useEffect(() => {
    if (!flowAvailable || autoSelectedFlowTask.current === taskId) return;
    autoSelectedFlowTask.current = taskId;
    setLifecycleView("progress");
  }, [flowAvailable, taskId]);
  useEffect(() => {
    if (snapshot?.status === "creating" || snapshot?.creation?.failure) {
      setLifecycleView("progress");
    }
  }, [snapshot?.status, snapshot?.creation?.failure]);
  useEffect(() => {
    if (selectedWorkNodeId) {
      setStageSurface((current) =>
        current ? { ...current, workNodeId: selectedWorkNodeId } : null,
      );
    }
  }, [selectedWorkNodeId]);

  if (!snapshot) {
    if (error) {
      return (
        <div
          data-slot="task-detail-error"
          role="alert"
          className="grid min-h-screen place-content-center justify-items-center gap-3 bg-surface p-6 text-center text-foreground"
        >
          <strong className="text-base font-semibold">{formatWorkflowFeedback(t, error)}</strong>
          <small className="font-mono text-xs text-muted-foreground">{taskId}</small>
          <div className="flex flex-wrap items-center justify-center gap-2 pt-1">
            <Button type="button" variant="outline" size="sm" onClick={() => { setError(null); setRunEpoch((current) => current + 1); }}>
              {t("task.taskListPage.retry")}
            </Button>
            <Button asChild size="sm">
              <Link to={`/w/${encodeURIComponent(workspaceId)}/tasks`}>{t("task.taskDetailPage.backToTasks")}</Link>
            </Button>
          </div>
        </div>
      );
    }
    return (
      <div
        data-slot="task-detail-loading"
        className="grid min-h-screen place-content-center gap-3 bg-surface p-6 text-center text-foreground"
      >
        <span className="mx-auto size-6 animate-spin rounded-full border-2 border-border border-t-accent" />
        <strong>{t("task.taskDetailPage.connectingToTaskRuntime")}</strong>
        <small className="font-mono text-xs text-muted-foreground">
          {taskId}
        </small>
      </div>
    );
  }
  if (snapshot.personalSubscription) {
    return (
      <PersonalSubscriptionTaskDetail
        snapshot={snapshot}
        canceling={taskControl.isPending}
        onCancel={() => taskControl.mutate({ action: "cancel" })}
        error={error}
      />
    );
  }

  const templateParams = new URLSearchParams(searchParams);
  templateParams.delete("assetTemplate");
  templateParams.delete("templateStage");
  const taskHref = pathname + (templateParams.size ? `?${templateParams}` : "");
  const templateHref = (kind: "flow" | "worknode", stageId?: string) => {
    const params = new URLSearchParams(templateParams);
    params.set("assetTemplate", kind);
    if (stageId) params.set("templateStage", stageId);
    return `${pathname}?${params}`;
  };
  const generated = snapshot.flowId === "generated" ? generatedFlow.data?.snapshot : undefined;
  if (generated && searchParams.has("assetTemplate")) {
    const kind = searchParams.get("assetTemplate");
    const name = generatedTemplateName(snapshot.title, `task-${taskId.slice(-8)}`);
    const worknodes = generated.worknodes;
    const marketplace = `/w/${encodeURIComponent(workspaceId)}/marketplace`;
    if (kind === "flow" && worknodes.length) {
      const yaml = stringify({
        apiVersion: "fusion.io/v1alpha1",
        kind: "Flow",
        metadata: { name },
        spec: {
          title: snapshot.title,
          worknodes: worknodes.map(({ id, title, dependsOn, inputs, outputs }) => ({ id, title, kind: "generated", dependsOn, inputs, outputs })),
        },
      });
      return (
        <Suspense fallback={<WorkspaceLoading label={t("common.loading")} />}>
          <FlowCreatePage workspaceId={workspaceId} returnHref={taskHref} marketplaceContext detailHref={(id) => `${marketplace}/flows/${encodeURIComponent(id)}?mode=edit`} generated={{ draftKey: `${taskId}:${generated.revision}`, yaml }} />
        </Suspense>
      );
    }
    const stage = kind === "worknode" && worknodes.find((node) => node.id === searchParams.get("templateStage"));
    if (stage) {
      return (
        <Suspense fallback={<WorkspaceLoading label={t("common.loading")} />}>
          <WorkNodeCreatePage workspaceId={workspaceId} returnHref={taskHref} detailHref={(id) => `${marketplace}/worknodes/${encodeURIComponent(id)}`} generated={{ draftKey: `${taskId}:${generated.revision}:${stage.id}`, name: generatedTemplateName(`${name.slice(0, 42)}-${stage.id}`, name), title: stage.title || stage.id }} />
        </Suspense>
      );
    }
  }

  const runtimeState = connected ? "Live" : "Reconnecting";
  const creationOnly =
    snapshot.status === "creating" || Boolean(snapshot.creation?.failure);

  return (
    <div
      data-slot="task-detail-page"
      className="flex min-h-0 flex-col bg-surface text-foreground h-full"
    >
      <TaskDetailHeader
        workspaceId={workspaceId}
        taskId={taskId}
        snapshot={snapshot}
        connected={connected}
        runtimeState={runtimeState}
        creationOnly={creationOnly}
        completedCount={completedCount}
        selectedStage={selectedStage}
        stageSurface={stageSurface}
        inspectorVisible={inspectorVisible}
        hasGeneratedWorknodes={Boolean(generated && generated.worknodes.length > 0)}
        taskControlPending={taskControl.isPending}
        onOpenRestore={() => setRestoreOpen(true)}
        onChangeStageSurface={setStageSurface}
        onSetInspectorVisible={setInspectorVisible}
        onCloseWorkflowDrawer={() => setWorkflowDrawerOpen(false)}
        onOpenSaveGenerated={() => setSaveGeneratedOpen(true)}
        onOpenContext={() => setContextOpen(true)}
        onPauseTask={() => taskControl.mutate({ action: "pause" })}
        onCancelTask={(reason) => taskControl.mutate({ action: "cancel", reason })}
      />
      {!creationOnly && (
        <div className="max-h-56 shrink-0 overflow-y-auto border-b border-border px-4 py-2 [&:not(:has(>*>*))]:hidden" aria-label={t("task.taskDetailPage.workflowQuestions")}>
          <div className="mx-auto w-full max-w-144">
            <TaskUserQuestions
              workspaceId={workspaceId}
              taskId={taskId}
              snapshotQuestions={snapshot.questions}
              worknodes={snapshot.worknodes}
              active={isTaskStatusActive(snapshot.status)}
              onOpenWorkNode={(workNodeId) => {
                selectStage(workNodeId);
                setLifecycleView("progress");
                setInspectorVisible(true);
              }}
            />
          </div>
        </div>
      )}
      {error && (
        <div
          className="flex items-center justify-between gap-3 border-b border-destructive bg-destructive-soft px-4 py-2 text-sm text-destructive"
          role="alert"
        >
          {formatWorkflowFeedback(t, error ?? undefined)}
          <Button type="button" variant="ghost" size="xs" className="h-auto px-0 font-normal text-destructive underline hover:bg-transparent hover:text-destructive" onClick={() => setError(null)}>
            {t("environment.developmentEnvironmentUpgradeDialog.close")}
          </Button>
        </div>
      )}
      <TaskDetailApprovalBanner workspaceId={workspaceId} snapshot={snapshot} />
      <TaskDetailWorkbench
        workspaceId={workspaceId}
        taskId={taskId}
        snapshot={snapshot}
        events={events}
        connected={connected}
        selectedWorkNodeId={selectedWorkNodeId}
        selectedStage={selectedStage}
        surfaceStage={surfaceStage}
        activeStages={activeStages}
        completedCount={completedCount}
        followsActiveStage={followsActiveStage}
        flowAvailable={flowAvailable}
        creationOnly={creationOnly}
        inspectorVisible={inspectorVisible}
        workflowDrawerOpen={workflowDrawerOpen}
        workflowView={workflowView}
        lifecycleView={lifecycleView}
        stageSurface={stageSurface}
        archiveStatus={archiveStatus}
        archiveDocument={archiveDocument}
        retryCapturePending={retryCapture.isPending}
        retryCaptureIsError={retryCapture.isError}
        retryCaptureError={retryCapture.error}
        retryCreationPending={retryCreation.isPending}
        sendSessionMessagePending={sendSessionMessage.isPending}
        onRetryCapture={() => retryCapture.mutate()}
        onRetryCreation={() => retryCreation.mutate()}
        onSelectStage={selectStage}
        onFollowActive={followActiveStage}
        onSendSessionMessage={async (input) => {
          await sendSessionMessage.mutateAsync(input);
        }}
        onSetResumeRequest={setResumeRequest}
        onSetLifecycleView={setLifecycleView}
        onSetInspectorVisible={setInspectorVisible}
        onSetWorkflowDrawerOpen={setWorkflowDrawerOpen}
        onSetWorkflowView={setWorkflowView}
        onSetStageSurface={setStageSurface}
        onOpenContext={() => setContextOpen(true)}
      />
      <TaskDetailOverlays
        workspaceId={workspaceId}
        snapshot={snapshot}
        generated={generated}
        saveGeneratedOpen={saveGeneratedOpen}
        onCloseSaveGenerated={() => setSaveGeneratedOpen(false)}
        templateHref={templateHref}
        contextOpen={contextOpen}
        onCloseContext={() => setContextOpen(false)}
        resumeRequest={resumeRequest}
        onCloseResume={() => setResumeRequest(null)}
        resumeSubmitting={resumeMutation.isPending}
        onSubmitResume={(submission) => resumeMutation.mutateAsync(submission)}
        restoreOpen={restoreOpen}
        onCloseRestore={() => setRestoreOpen(false)}
        runtimeSnapshots={runtimeSnapshots.data ?? []}
        runtimeSnapshotsLoading={runtimeSnapshots.isLoading}
        runtimeSnapshotsError={runtimeSnapshots.isError ? runtimeSnapshots.error : undefined}
        restoreSubmitting={restoreMutation.isPending}
        onRestoreSnapshot={(snapshotId) => restoreMutation.mutateAsync(snapshotId)}
      />
    </div>
  );
}
