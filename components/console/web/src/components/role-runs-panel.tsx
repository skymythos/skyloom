import { renderChatFeedback, type ChatFeedback } from "../lib/i18n/chat-feedback";
import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiClientError } from "../api/errors";
import { controlRoleRun, getRoleRuns, type RoleRun, type RoleRunControl } from "../api/role-runs";
import { adaptivePollInterval } from "../lib/query-feedback";
import { Button } from "./ui/button";
import { Badge } from "./ui/badge";
import { Dialog } from "./ui/dialog";
import { Disclosure } from "./ui/disclosure";

type Props = { viewerId: string; workspaceId: string; conversationId: string };
const labels = (t: Translator = fallbackTranslator): Record<string, string> => ({
  active: t("chat.roleRunsPanel.running"), paused: t("chat.roleRunsPanel.subsequentDistributionHasBeenSuspended"), cancelling: t("chat.roleRunsPanel.cancelingWaitingForOriginalTargetToExit"), completed: t("chat.roleRunsPanel.completed"), failed: t("chat.roleRunsPanel.failed"), cancelled: t("chat.roleRunsPanel.canceled"), expired: t("chat.roleRunsPanel.expired"),
  admitted: t("chat.roleRunsPanel.waitingForDispatch"), dispatching: t("chat.roleRunsPanel.startupResultsToBeVerified"), accepted: t("chat.roleRunsPanel.accepted"), waiting_input: t("chat.roleRunsPanel.waitingForUser"), unknown: t("chat.roleRunsPanel.executionResultsToBeVerified"), succeeded: t("chat.roleRunsPanel.completed"), abandoned: t("chat.roleRunsPanel.notStartedWithdrawn"),
});
function failure(error: unknown, t: Translator = fallbackTranslator) {
  return error instanceof ApiClientError && error.status === 409 ? t("chat.roleRunsPanel.theTaskStatusHasChangedPleaseRefresh")
    : error instanceof ApiClientError && error.status === 403 ? t("chat.roleRunsPanel.youCurrentlyDoNotHavePermissionTo") : t("chat.roleRunsPanel.theStatusCannotBeVerifiedTemporarilyPlease");
}
export function RoleRunsDialog(props: Props) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  return <><Button size="sm" variant="outline" onClick={() => setOpen(true)}>{t("chat.roleRunsPanel.automaticCollaborationStatus")}</Button>
    <Dialog layer="nested" open={open} title={t("chat.roleRunsPanel.automatedCollaborationTasks")} className="w-[min(52rem,calc(100vw-4rem))]" onClose={() => setOpen(false)}>
      {open && <RoleRunsPanel key={`${props.viewerId}:${props.workspaceId}:${props.conversationId}`} {...props} />}
    </Dialog></>;
}
function RoleRunsPanel({ viewerId, workspaceId, conversationId }: Props) {
  const { locale, t } = useI18n();
  const queryClient = useQueryClient();
  const key = ["role-runs", viewerId, workspaceId, conversationId];
  const query = useQuery({ queryKey: key, queryFn: ({ signal }) => getRoleRuns({ workspaceId, conversationId }, signal), retry: false, gcTime: 0, refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000 }) });
  const [pending, setPending] = useState("");
  const [error, setError] = useState<ChatFeedback>("");
  const request = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => {
    request.current?.abort();
    void queryClient.cancelQueries({ queryKey: ["role-runs", viewerId, workspaceId, conversationId] });
    queryClient.removeQueries({ queryKey: ["role-runs", viewerId, workspaceId, conversationId] });
  }, [queryClient, viewerId, workspaceId, conversationId]);
  async function act(run: RoleRun, action: RoleRunControl["action"]) {
    if (request.current) return;
    const controller = new AbortController(); request.current = controller;
    setPending(run.id); setError("");
    try { await controlRoleRun({ workspaceId, conversationId, rootId: run.id, revision: run.revision, action }, controller.signal); if (!controller.signal.aborted) await query.refetch(); }
    catch (e) { if (!controller.signal.aborted) { setError({ render: (currentT) => failure(e, currentT) }); void query.refetch(); } }
    finally { if (request.current === controller) { request.current = undefined; if (!controller.signal.aborted) setPending(""); } }
  }
  return <section className="min-w-0 space-y-4" aria-label={t("chat.roleRunsPanel.automatedCollaborationStatusDetails")}>
    <p className="text-sm text-muted-foreground">{t("chat.roleRunsPanel.pausingPreventsNewDelegationsAndTheNext")}</p>
    <Button variant="ghost" size="sm" disabled={query.isFetching} onClick={() => void query.refetch()}>{t("chat.roleRunsPanel.refreshStatus")}</Button>
    {(error || query.isError) && <p role="alert" className="text-sm text-destructive">{renderChatFeedback(t, error) || failure(query.error, t)}</p>}
    {query.isPending && <p role="status">{t("chat.roleRunsPanel.loadingTaskStatus")}</p>}
    {query.data?.length === 0 && <p className="text-sm text-muted-foreground">{t("chat.roleRunsPanel.thereAreNoAutomatedCollaborationTasksFor")}</p>}
    {query.data?.map((run) => <article key={run.id} aria-label={t("chat.roleRunsPanel.collaborationTask", { value1: run.id })} className="min-w-0 space-y-3 border-t border-border pt-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Badge>{labels(t)[run.state] ?? run.state}</Badge>
        <div className="flex flex-wrap gap-2">
          {run.state === "active" && <Button size="sm" variant="outline" disabled={Boolean(pending) || query.isError} onClick={() => void act(run, "pause")}>{t("chat.roleRunsPanel.suspendSubsequentDistribution")}</Button>}
          {run.state === "paused" && <Button size="sm" disabled={Boolean(pending) || query.isError} onClick={() => void act(run, "resume")}>{t("chat.roleRunsPanel.reviewAndRestore")}</Button>}
          {(run.state === "active" || run.state === "paused") && <Button size="sm" variant="outline" disabled={Boolean(pending) || query.isError} onClick={() => void act(run, "cancel")}>{t("chat.roleRunsPanel.cancelTask")}</Button>}
        </div>
      </div>
      {pending === run.id && <p role="status" className="text-sm">{t("chat.roleRunsPanel.submitting")}</p>}
      <dl className="grid grid-cols-3 gap-3 text-sm">
        <div><dt className="text-muted-foreground">{t("chat.roleRunsPanel.activeMembers")}</dt><dd>{run.activeCount}</dd></div>
        <div><dt className="text-muted-foreground">{t("chat.roleRunsPanel.totalDelegations")}</dt><dd>{run.admittedCount}</dd></div>
        <div><dt className="text-muted-foreground">{t("chat.roleRunsPanel.resultContinuation")}</dt><dd>{run.continuationCount}</dd></div>
      </dl>
      <p className="text-xs text-muted-foreground">{t("chat.roleRunsPanel.toBeVerifiedWaitingForUser", { value1: run.budgetMode === "none" ? t("chat.roleRunsPanel.noShareCountDurationTokenOrCost") : t("chat.roleRunsPanel.executeRootTasksWithAFixedShared"), value2: run.unknownCount, value3: run.waitingInputCount })}</p>
      <Disclosure title={t("chat.roleRunsPanel.membersAndDiagnosticPositioning")}>
        <div className="min-w-0 space-y-3 text-xs">
          <p className="break-all">{t("chat.roleRunsPanel.taskID", { value1: run.id })}</p>
          {run.delegations.map((d) => <div key={d.id} className="min-w-0 space-y-1 border-t border-border pt-2">
            <p className="break-all">{d.agentId} · {labels(t)[d.state] ?? d.state}</p>
            <p className="break-all text-muted-foreground">{t("chat.roleRunsPanel.delegateExecute", { value1: d.id, value2: d.executionId || t("chat.roleRunsPanel.notConfirmedYet") })}</p>
            <p className="break-all text-muted-foreground">{d.targetKind === "personal_machine" ? t("chat.roleRunsPanel.personalMachine") : t("chat.roleRunsPanel.developmentEnvironment")} {d.targetId}</p>
            {d.reason && <p className="break-all text-muted-foreground">{t("chat.roleRunsPanel.diagnosticCode", { value1: d.reason })}</p>}
          </div>)}
          <ol aria-label={t("chat.roleRunsPanel.recentStatusEvents")} className="space-y-1 text-muted-foreground">{run.events.map((event, i) => <li key={`${event.type}:${event.createdAt}:${i}`} className="break-all">{new Date(event.createdAt).toLocaleString(locale)} · {event.type}</li>)}</ol>
        </div>
      </Disclosure>
    </article>)}
  </section>;
}
