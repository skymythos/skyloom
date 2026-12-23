import { useEffect, useLayoutEffect } from "react";
import { isResourceAccessError } from "../../api/errors";
import {
  useConsoleStateMutation as useMutation,
  useConsoleStateQuery as useQuery,
  useConsoleStateQueryClient as useQueryClient,
} from "../console-state-provider";
import {
  cancelTask,
  getGeneratedFlow,
  getTaskSnapshot,
  interveneSession,
  listRuntimeSnapshots,
  pauseTask,
  queueSessionMessage,
  restoreTaskRuntime,
  resumeWorkNode,
  retryTaskCreation,
  subscribeToTask,
} from "../../lib/http-api";
import { retryTaskLearningCapture } from "../../lib/experience-learning";
import { workflowFailure, type WorkflowFeedback } from "../../lib/i18n/workflow-feedback";
import { createRequestId } from "../../lib/request-id";
import type { SessionMessageModel, TaskEvent, TaskSnapshot } from "../../lib/types";
import { useTaskStore } from "../../store/task-store";
import type { TaskStageSurface } from "./task-detail-header";
import type { TaskResumeSubmission } from "./task-detail-overlays";

type UseTaskDetailControllerInput = {
  workspaceId: string;
  taskId: string;
  targetWorkNodeId: string;
  interactionEvidencePath: string;
  snapshot: TaskSnapshot | null;
  events: TaskEvent[];
  runEpoch: number;
  restoreOpen: boolean;
  setRunEpoch: React.Dispatch<React.SetStateAction<number>>;
  setRestoreOpen: (open: boolean) => void;
  setResumeRequest: (req: { workNodeId: string; initialText?: string } | null) => void;
  setStageSurface: React.Dispatch<React.SetStateAction<TaskStageSurface | null>>;
  setInspectorVisible: (visible: boolean) => void;
  reset: () => void;
  setSnapshot: (snapshot: TaskSnapshot) => void;
  applyEvent: (event: TaskEvent) => void;
  setConnected: (connected: boolean) => void;
  selectStage: (workNodeId: string) => void;
  setError: (error: WorkflowFeedback | null) => void;
};

export function useTaskDetailController({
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
}: UseTaskDetailControllerInput) {
  const queryClient = useQueryClient();

  const retryCapture = useMutation({
    mutationFn: () => retryTaskLearningCapture(workspaceId, taskId, createRequestId()),
    onSuccess: async () => setSnapshot(await getTaskSnapshot(workspaceId, taskId)),
  });

  const retryCreation = useMutation({
    mutationFn: () => retryTaskCreation(workspaceId, taskId),
    onSuccess: () => {
      setError(null);
      setRunEpoch((current) => current + 1);
      void queryClient.invalidateQueries({ queryKey: ["tasks", workspaceId] });
    },
    onError: (reason) =>
      setError(
        workflowFailure(reason, "task.taskDetailPage.unableToRecreateSandboxRuntime"),
      ),
  });

  const runtimeSnapshots = useQuery({
    queryKey: ["runtime-snapshots", workspaceId, taskId],
    queryFn: () => listRuntimeSnapshots(workspaceId, taskId),
    enabled: restoreOpen,
    staleTime: 5_000,
  });

  const generatedFlow = useQuery({
    queryKey: ["generated-flow", workspaceId, taskId],
    queryFn: () => getGeneratedFlow(workspaceId, taskId),
    enabled: snapshot?.flowId === "generated",
    retry: false,
  });

  const resumeMutation = useMutation({
    mutationFn: ({
      workNodeId,
      text,
      markdown,
      filename,
      confirmSideEffects,
    }: TaskResumeSubmission) =>
      resumeWorkNode({
        workspaceId,
        taskId,
        workNodeId,
        expectedExecutionGeneration: snapshot?.executionGeneration ?? 1,
        expectedRuntimeGeneration: snapshot?.runtimeGeneration ?? 1,
        expectedAttempt: snapshot?.worknodes.find((stage) => stage.id === workNodeId)?.attempt ?? 1,
        expectedSessionId:
          [...events]
            .reverse()
            .find(
              (event) =>
                event.workNodeId === workNodeId &&
                event.type === "session.started" &&
                (event.attempt ?? 1) ===
                  (snapshot?.worknodes.find((stage) => stage.id === workNodeId)?.attempt ?? 1),
            )?.sessionId ?? "",
        text,
        markdown,
        filename,
        confirmSideEffects,
      }),
    onSuccess: (_, input) => {
      setError(null);
      setResumeRequest(null);
      selectStage(input.workNodeId);
      setRunEpoch((value) => value + 1);
      void queryClient.invalidateQueries({ queryKey: ["tasks", workspaceId] });
    },
    onError: (reason) =>
      setError(
        workflowFailure(reason, "task.taskDetailPage.unableToRerunFromThisWorknode"),
      ),
  });

  const restoreMutation = useMutation({
    mutationFn: (snapshotId: string) =>
      restoreTaskRuntime(workspaceId, taskId, snapshotId, createRequestId()),
    onSuccess: (restored) => {
      setError(null);
      setRestoreOpen(false);
      setSnapshot(restored);
      setRunEpoch((value) => value + 1);
      void queryClient.invalidateQueries({
        queryKey: ["runtime-snapshots", workspaceId, taskId],
      });
      void queryClient.invalidateQueries({ queryKey: ["tasks", workspaceId] });
    },
    onError: (reason) =>
      setError(workflowFailure(reason, "task.taskDetailPage.runtimeRecoveryFailed")),
  });

  const sendSessionMessage = useMutation({
    mutationFn: ({
      workNodeId,
      message,
      force,
      selection,
    }: {
      workNodeId: string;
      message: string;
      force: boolean;
      selection?: SessionMessageModel;
    }) =>
      force
        ? interveneSession(workspaceId, taskId, workNodeId, message, selection)
        : queueSessionMessage(workspaceId, taskId, workNodeId, message, selection),
    onSuccess: () => setError(null),
    onError: (reason) =>
      setError(
        workflowFailure(reason, "task.taskDetailPage.unableToSendAgentSessionMessage"),
      ),
  });

  const taskControl = useMutation({
    mutationFn: ({
      action,
      reason = "",
    }: {
      action: "pause" | "cancel";
      reason?: string;
    }) =>
      action === "pause"
        ? pauseTask(workspaceId, taskId)
        : cancelTask(workspaceId, taskId, reason),
    onSuccess: () => {
      setError(null);
      setRunEpoch((value) => value + 1);
      void queryClient.invalidateQueries({ queryKey: ["tasks", workspaceId] });
    },
    onError: (reason) =>
      setError(
        workflowFailure(reason, "task.taskDetailPage.unableToSubmitTaskControlCommand"),
      ),
  });

  useLayoutEffect(() => {
    reset();
    return () => {
      reset();
    };
  }, [workspaceId, taskId, reset]);

  useEffect(() => {
    const onInteractionSettled = (event: Event) => {
      const detail = (event as CustomEvent<{ workspaceId: string; taskId: string }>).detail;
      if (detail?.workspaceId === workspaceId && detail.taskId === taskId) {
        setRunEpoch((value) => value + 1);
      }
    };
    window.addEventListener("fusion:interaction-settled", onInteractionSettled);
    return () => window.removeEventListener("fusion:interaction-settled", onInteractionSettled);
  }, [workspaceId, taskId]);

  useEffect(() => {
    if (!taskId) return;
    let active = true;
    let accessRevoked = false;
    let unsubscribe = () => {};
    let refreshTimer: number | undefined;
    getTaskSnapshot(workspaceId, taskId)
      .then((value) => {
        if (!active) return;
        setSnapshot(value);
        setError(null);
        if (
          targetWorkNodeId &&
          value.worknodes.some((stage) => stage.id === targetWorkNodeId)
        ) {
          selectStage(targetWorkNodeId);
          if (interactionEvidencePath) {
            setStageSurface({
              workNodeId: targetWorkNodeId,
              view: "file",
              file: { kind: "output", workNodeId: targetWorkNodeId, path: interactionEvidencePath },
            });
            setInspectorVisible(true);
          }
        }
        if (value.personalSubscription) {
          if (value.status === "creating" || value.status === "running") {
            refreshTimer = window.setTimeout(() => setRunEpoch((current) => current + 1), 1_000);
          }
          return;
        }
        if (value.status === "creating") {
          refreshTimer = window.setTimeout(
            () => setRunEpoch((current) => current + 1),
            1_000,
          );
          return;
        }
        if (!value.creation?.failure) {
          unsubscribe = subscribeToTask(
            workspaceId,
            taskId,
            0,
            applyEvent,
            setConnected,
            (error) => {
              if (!active) return;
              if (isResourceAccessError(error)) {
                accessRevoked = true;
                reset();
              }
              setError(workflowFailure(error, "errors.eventStreamUnavailable"));
            },
            () => !accessRevoked && useTaskStore.getState().snapshot?.runtimeAvailable !== false,
          );
        }
      })
      .catch((reason: unknown) => {
        if (!active) return;
        if (isResourceAccessError(reason)) {
          reset();
          setError(workflowFailure(reason, "task.taskDetailPage.unableToLoadTask"));
          return;
        }
        setError(workflowFailure(reason, "task.taskDetailPage.unableToLoadTask"));
        const last = useTaskStore.getState().snapshot;
        if (last?.status === "creating" || (last?.personalSubscription && last.status === "running")) {
          refreshTimer = window.setTimeout(
            () => setRunEpoch((current) => current + 1),
            1_000,
          );
        }
      });
    return () => {
      active = false;
      if (refreshTimer !== undefined) window.clearTimeout(refreshTimer);
      unsubscribe();
    };
  }, [workspaceId, taskId, runEpoch, targetWorkNodeId, interactionEvidencePath]);

  useEffect(() => {
    if (snapshot?.status === "completed") {
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
    }
  }, [snapshot?.status]);

  return {
    retryCapture,
    retryCreation,
    runtimeSnapshots,
    generatedFlow,
    resumeMutation,
    restoreMutation,
    sendSessionMessage,
    taskControl,
  };
}
