import { useQuery } from "@tanstack/react-query";
import { ExternalLink, FileCode2, LockKeyhole, Maximize2, Minimize2, RefreshCw } from "lucide-react";
import { useCallback, useMemo } from "react";
import { acquireAgentIDE, acquireAgentIDEControl, createSandboxAccess, type AgentIDERequest } from "../lib/http-api";
import { formatTranslatedError } from "../lib/i18n-errors";
import type { AgentIDELease, StageSnapshot } from "../lib/types";
import { connectIDESession, type IDESession } from "../lib/sandbox-ide-session";
import { useIDEFullscreen, useIDEWindow } from "./task-workspace-actions";
import { useIDESessionRenewal } from "./use-ide-session-renewal";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

export interface TaskWorkspaceProps {
  workspaceId: string;
  taskId: string;
  runtimeGeneration: number;
  stage: StageSnapshot;
}
type WorkspaceAccess = { lease: AgentIDELease; controlUnavailable: boolean; session: IDESession };

async function acquireWorkspaceIDE(request: AgentIDERequest, running: boolean, signal?: AbortSignal): Promise<WorkspaceAccess> {
  const observe = await acquireAgentIDE(request);
  let lease = observe;
  let controlUnavailable = false;
  if (running) {
    try { lease = await acquireAgentIDEControl(request); }
    catch { controlUnavailable = true; }
  }
  signal?.throwIfAborted();
  const session = await connectIDESession(lease.launchPath, request, signal);
  return { lease: { ...lease, launchPath: session.url }, controlUnavailable, session };
}

export function TaskIDEWorkspace({ workspaceId, taskId, runtimeGeneration, stage }: TaskWorkspaceProps) {
  const { t } = useI18n();
  const request = useMemo(() => ({ workspaceId, taskId, runtimeGeneration, workNodeId: stage.id, attempt: stage.attempt ?? 1 }), [workspaceId, taskId, runtimeGeneration, stage.id, stage.attempt]);
  const renew = useCallback(async (signal: AbortSignal) => {
    // 连接凭据和编辑控制租约分别续用，避免将 control Cookie 覆盖成 observe。
    const launch = await createSandboxAccess(workspaceId, taskId, "agent", { workNodeId: request.workNodeId, attempt: request.attempt });
    signal.throwIfAborted();
    return connectIDESession(launch.url, request, signal);
  }, [request]);
  const query = useQuery({
    queryKey: ["agent-ide", workspaceId, taskId, runtimeGeneration, stage.id, request.attempt, stage.status],
    queryFn: ({ signal }) => acquireWorkspaceIDE(request, stage.status === "running", signal),
    retry: false,
    // 一次性凭据由 Console 交换；续期只更新会话，不重新加载编辑器。
    staleTime: 0, gcTime: 0, refetchOnWindowFocus: false, refetchOnReconnect: false,
  });
  const renewalFailed = useIDESessionRenewal(query.data?.session, renew);
  const fullscreen = useIDEFullscreen();
  const separateWindow = useIDEWindow(() => acquireWorkspaceIDE(request, stage.status === "running"));
  const editable = query.data?.lease.mode === "control";
  return <div ref={fullscreen.rootRef} className="flex size-full min-h-0 min-w-0 flex-col overflow-hidden bg-surface-raised text-foreground" data-slot="task-workspace-panel" data-mode={query.data?.lease.mode}>
    <header className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border px-3 py-2">
      <span className="inline-flex min-w-0 flex-1 items-center gap-2 text-xs"><FileCode2 size={14} className="shrink-0" /><strong className="shrink-0">{t("task.workspace.vscode")}</strong><span className="truncate text-muted-foreground" title={stage.title}>{stage.title} {t("workflow.interface.attempt2")} {request.attempt}</span></span>
      <div className="flex shrink-0 items-center gap-1">
        <Button variant="ghost" size="sm" disabled={query.isFetching} onClick={() => void query.refetch()} aria-label={t("task.workspace.reconnect")} title={t("task.workspace.reconnect")}><RefreshCw size={14} /></Button>
        <Button variant="ghost" size="sm" disabled={!query.data || separateWindow.opening} onClick={() => void separateWindow.open()} aria-label={t("task.workspace.openWindow")} title={t("task.workspace.openWindow")}><ExternalLink size={14} /></Button>
        <Button ref={fullscreen.triggerRef} variant="ghost" size="sm" aria-pressed={fullscreen.active} onClick={() => void fullscreen.toggle()} aria-label={t(fullscreen.active ? "task.workspace.exitFullscreen" : "task.workspace.fullscreen")} title={t(fullscreen.active ? "task.workspace.exitFullscreen" : "task.workspace.fullscreen")}>{fullscreen.active ? <Minimize2 size={14} /> : <Maximize2 size={14} />}</Button>
      </div>
    </header>
    {query.data && <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border px-3 py-1 text-3xs text-muted-foreground">{editable ? <FileCode2 size={12} className="shrink-0" /> : <LockKeyhole size={12} className="shrink-0" />}{t(editable ? "task.taskDetailPage.controlledEditingAutosavedToCurrentAttemptWorktree" : "task.taskDetailPage.readOnlyInspectionTerminalAttemptsRejectWrites")}{query.data.controlUnavailable && <span>{t("task.taskDetailPage.controlTemporarilyUnavailable")}</span>}</div>}
    {(fullscreen.error || separateWindow.error) && <p role="alert" className="m-0 shrink-0 px-3 py-2 text-xs text-destructive">{fullscreen.error || separateWindow.error}</p>}
    {renewalFailed && <p role="alert" className="m-0 shrink-0 px-3 py-2 text-xs text-destructive">{t("task.workspace.renewalFailed")}</p>}
    {query.data && query.error && <p role="alert" className="m-0 shrink-0 px-3 py-2 text-xs text-destructive">{formatTranslatedError(t, query.error, "task.taskDetailPage.unableToAcquireIdeLeaseForThe")}</p>}
    <IDEConnection access={query.data} loading={query.isLoading} error={query.error} stage={stage} retry={() => void query.refetch()} />
  </div>;
}

function IDEConnection({ access, loading, error, stage, retry }: { access?: WorkspaceAccess; loading: boolean; error: unknown; stage: StageSnapshot; retry: () => void }) {
  const { t } = useI18n();
  if (loading) return <div role="status" className="grid min-h-0 flex-1 place-content-center text-xs text-muted-foreground">{t("task.taskDetailPage.connectingWorknodeWorkspace")}</div>;
  if (!access) return <div role="alert" className="grid min-h-0 flex-1 place-content-center justify-items-center gap-3 p-6 text-center">
    <FileCode2 className="text-muted-foreground" size={24} /><strong className="text-sm">{t("task.taskDetailPage.worknodeWorkspaceUnavailable")}</strong>
    <p className="max-w-md text-xs leading-5 text-muted-foreground">{formatTranslatedError(t, error, "task.taskDetailPage.unableToAcquireIdeLeaseForThe")}</p>
    <Button variant="secondary" size="sm" onClick={retry}>{t("task.workspace.reconnect")}</Button>
  </div>;
  return <iframe className="min-h-0 w-full flex-1 border-0 bg-background" allow="fullscreen" title={t("task.taskDetailPage.valueAgentIdeWorkspace", { value1: stage.title })} src={access.lease.launchPath} />;
}
