import { TriangleAlert } from "lucide-react";
import { Link } from "react-router-dom";
import { RuntimeRestoreDialog } from "../runtime-restore-dialog";
import { StageResumeDialog } from "../stage-resume-dialog";
import { TaskContextDrawer } from "../task-context-drawer";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { useI18n } from "../use-i18n";
import { formatTranslatedError, LocalizedError } from "../../lib/i18n-errors";
import type { RuntimeSnapshotRecord, TaskSnapshot } from "../../lib/types";

export type TaskResumeSubmission = {
  workNodeId: string;
  text: string;
  markdown: string;
  filename: string;
  confirmSideEffects: boolean;
};

type TaskDetailOverlaysProps = {
  workspaceId: string;
  snapshot: TaskSnapshot;
  generated?: { worknodes: Array<{ id: string; title?: string }> };
  saveGeneratedOpen: boolean;
  onCloseSaveGenerated: () => void;
  templateHref: (kind: "flow" | "worknode", stageId?: string) => string;
  contextOpen: boolean;
  onCloseContext: () => void;
  resumeRequest: { workNodeId: string; initialText?: string } | null;
  onCloseResume: () => void;
  resumeSubmitting: boolean;
  onSubmitResume: (submission: TaskResumeSubmission) => Promise<unknown>;
  restoreOpen: boolean;
  onCloseRestore: () => void;
  runtimeSnapshots: RuntimeSnapshotRecord[];
  runtimeSnapshotsLoading: boolean;
  runtimeSnapshotsError?: unknown;
  restoreSubmitting: boolean;
  onRestoreSnapshot: (snapshotId: string) => Promise<unknown>;
};

export function TaskDetailApprovalBanner({
  workspaceId,
  snapshot,
}: {
  workspaceId: string;
  snapshot: TaskSnapshot;
}) {
  const { t, locale } = useI18n();
  if (snapshot.status !== "paused" || !snapshot.pendingApproval) return null;
  return (
    <section
      data-slot="task-approval"
      className="grid gap-4 border-b border-warning bg-warning-soft p-5"
      aria-labelledby="task-approval-title"
    >
      <div className="flex items-start gap-3">
        <TriangleAlert
          className="mt-0.5 shrink-0 text-warning"
          size={17}
        />
        <span className="grid min-w-0 gap-1">
          <strong id="task-approval-title">{t("task.taskDetailPage.technicalDesignAwaitingApproval")}</strong>
          <small className="text-xs text-warning">
            {snapshot.pendingApproval.workNodeId} {t("workflow.interface.attempt2")}{" "}
            {snapshot.pendingApproval.attempt} {t("task.taskDetailPage.deadline")}{" "}
            {new Date(snapshot.pendingApproval.expiresAt).toLocaleString(locale)}
          </small>
          <code className="truncate text-3xs text-warning">
            {snapshot.pendingApproval.artifact.sha256}
          </code>
        </span>
      </div>
      <Button asChild variant="outline" size="sm" className="w-fit">
        <Link to={`/w/${encodeURIComponent(workspaceId)}/inbox?view=acceptance&source=task`}>
          {t("task.taskDetailPage.viewPendingItemsInAssistant")}
        </Link>
      </Button>
    </section>
  );
}

export function TaskDetailOverlays({
  snapshot,
  generated,
  saveGeneratedOpen,
  onCloseSaveGenerated,
  templateHref,
  contextOpen,
  onCloseContext,
  resumeRequest,
  onCloseResume,
  resumeSubmitting,
  onSubmitResume,
  restoreOpen,
  onCloseRestore,
  runtimeSnapshots,
  runtimeSnapshotsLoading,
  runtimeSnapshotsError,
  restoreSubmitting,
  onRestoreSnapshot,
}: TaskDetailOverlaysProps) {
  const { t } = useI18n();
  return (
    <>
      <Dialog
        open={saveGeneratedOpen}
        eyebrow={t("workflow.interface.smartOrchestration")}
        title={t("task.taskDetailPage.saveGeneratedAssets")}
        onClose={onCloseSaveGenerated}
      >
        <div className="grid gap-4 text-sm">
          <p className="text-muted-foreground">{t("task.taskDetailPage.generatedTemplateHint")}</p>
          <Button asChild variant="outline">
            <Link to={templateHref("flow")} onClick={onCloseSaveGenerated}>
              {t("task.taskDetailPage.createGeneratedFlow")}
            </Link>
          </Button>
          <div className="grid max-h-60 gap-2 overflow-y-auto">
            {generated?.worknodes.map((node) => (
              <Button key={node.id} asChild variant="outline">
                <Link to={templateHref("worknode", node.id)} onClick={onCloseSaveGenerated}>
                  {t("task.taskDetailPage.createGeneratedWorkNode", { name: node.title || node.id })}
                </Link>
              </Button>
            ))}
          </div>
        </div>
      </Dialog>
      <TaskContextDrawer
        open={contextOpen}
        snapshot={snapshot}
        onClose={onCloseContext}
      />
      <StageResumeDialog
        open={resumeRequest !== null}
        stage={snapshot.worknodes.find(
          (stage) => stage.id === resumeRequest?.workNodeId,
        )}
        worknodes={snapshot.worknodes}
        executionGeneration={snapshot.executionGeneration ?? 1}
        initialText={resumeRequest?.initialText}
        hasSideEffects={Boolean(snapshot.mergeRequest)}
        submitting={resumeSubmitting}
        onClose={onCloseResume}
        onSubmit={(submission) =>
          resumeRequest
            ? onSubmitResume({
                ...submission,
              })
            : Promise.reject(new LocalizedError("task.taskDetailPage.noWorknodeSelectedForRerun"))
        }
      />
      <RuntimeRestoreDialog
        open={restoreOpen}
        snapshots={runtimeSnapshots}
        loading={runtimeSnapshotsLoading}
        submitting={restoreSubmitting}
        error={
          runtimeSnapshotsError
            ? formatTranslatedError(t, runtimeSnapshotsError)
            : undefined
        }
        onClose={onCloseRestore}
        onRestore={(snapshotId) => onRestoreSnapshot(snapshotId)}
      />
    </>
  );
}
