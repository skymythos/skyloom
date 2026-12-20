import { useState, type ReactNode } from "react";
import { ArrowUpRight } from "lucide-react";
import type { ChatProjectThread, ThreadDispatchOperation } from "../api/chat-projects";
import { executionEnvironmentKey, type ExecutionEnvironment } from "../lib/execution-environment";
import { deliverChatQuestion, listChatQuestions, respondChatQuestion } from "../lib/http-api";
import { formatTranslatedError } from "../lib/i18n-errors";
import { threadOverview } from "../lib/project-thread-overview";
import { formatRelativeThreadTime, isFailedTriageThread, shortenDigest } from "../lib/project-thread-triage";
import { cn } from "../lib/utils";
import { AgentUserQuestionCard, type AgentUserQuestion } from "./agent-user-question-card";
import { useConsoleStateMutation as useMutation, useConsoleStateQuery as useQuery, useConsoleStateQueryClient as useQueryClient } from "./console-state-provider";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";
import { useProjectCommandIdentity } from "./use-project-command-identity";

export function TriageKeyValueRow({ label, value, mono = false }: { label: string; value: ReactNode; mono?: boolean }) {
  return (
    <div className="flex items-baseline justify-between gap-3 border-b border-border-soft py-1.5 text-xs last:border-b-0 last:pb-0">
      <span className="shrink-0 text-muted-foreground">{label}</span>
      <span className={cn("min-w-0 break-all text-right text-foreground", mono && "font-mono text-2xs")}>{value}</span>
    </div>
  );
}

export function TriageApprovalCallout({
  dispatch,
  busy,
  onApprove,
  onReject,
}: {
  dispatch: ThreadDispatchOperation;
  busy?: boolean;
  onApprove: () => void;
  onReject: () => void;
}) {
  const { t } = useI18n();
  const [snapshot, setSnapshot] = useState(dispatch);
  const stale = snapshot.revision !== dispatch.revision || snapshot.requestSha256 !== dispatch.requestSha256;

  return (
    <section className="space-y-2 rounded-lg border border-approval/60 bg-surface-raised p-3" aria-label={t("chat.threadHub.triage.sectionApproval")}>
      <div className="flex items-center justify-between gap-2 border-b border-border-soft pb-1.5">
        <span className="text-xs font-semibold text-approval">{t("chat.threadHub.triage.sectionApproval")}</span>
        <span className="font-mono text-2xs text-muted-foreground">{t("chat.threadHub.triage.dispatchRevision", { op: snapshot.operationRevision, rev: snapshot.revision })}</span>
      </div>
      {snapshot.context && <p className="whitespace-pre-wrap break-words text-xs text-console-secondary">{snapshot.context}</p>}
      <TriageKeyValueRow label={t("chat.threads.dispatch.digest")} value={shortenDigest(snapshot.requestSha256)} mono />
      {stale ? (
        <div className="space-y-2">
          <p role="status" className="text-xs text-warning">{t("chat.threads.dispatch.changed")}</p>
          <Button type="button" size="xs" variant="outline" onClick={() => setSnapshot(dispatch)}>
            {t("chat.threads.dispatch.recheck")}
          </Button>
        </div>
      ) : (
        <div className="flex flex-wrap gap-2 pt-0.5">
          <Button type="button" size="xs" variant="default" disabled={busy} onClick={onApprove}>
            {t("chat.threads.dispatch.approve")}
          </Button>
          <Button type="button" size="xs" variant="outline" disabled={busy} onClick={onReject}>
            {t("chat.threads.dispatch.reject")}
          </Button>
        </div>
      )}
    </section>
  );
}

export function TriageQuestionCallout({
  thread,
  environment,
  onOpenThread,
  onSettled,
}: {
  thread: ChatProjectThread;
  environment: ExecutionEnvironment;
  onOpenThread: () => void;
  onSettled: () => void;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const command = useProjectCommandIdentity();
  const [draft, setDraft] = useState<Record<string, unknown>>();
  const blocker = threadOverview(thread)?.blocker;
  const queryKey = ["chat-thread-questions", thread.workspaceId, executionEnvironmentKey(environment), thread.id];
  const questions = useQuery({
    queryKey,
    queryFn: () => listChatQuestions(thread.workspaceId, thread.id),
    retry: false,
    staleTime: 5_000,
  });
  const pendingQuestion = questions.data?.find((item) => item.state === "pending");
  const refresh = () => {
    void client.invalidateQueries({ queryKey });
    void client.invalidateQueries({ queryKey: ["chat-project-workbench", thread.workspaceId] });
    void client.invalidateQueries({ queryKey: ["chat-project-threads", thread.workspaceId] });
    onSettled();
  };
  const respond = useMutation({
    mutationFn: (input: { questionId: string; expectedRevision: number; action: "accept" | "decline" | "cancel"; answers?: Record<string, unknown> }) =>
      respondChatQuestion({
        workspaceId: thread.workspaceId,
        conversationId: thread.id,
        ...input,
        idempotencyKey: command.key(`triage-q-${thread.id}`, input),
      }),
    onSuccess: refresh,
  });
  const deliver = useMutation({
    mutationFn: (input: { questionId: string; expectedRevision: number }) =>
      deliverChatQuestion({
        workspaceId: thread.workspaceId,
        conversationId: thread.id,
        ...input,
        idempotencyKey: command.key(`triage-q-deliver-${thread.id}`, input),
      }),
    onSuccess: refresh,
  });

  return (
    <section className="space-y-2 rounded-lg border border-warning/60 bg-surface-raised p-3" aria-label={t("chat.threadHub.triage.sectionQuestion")}>
      <div className="border-b border-border-soft pb-1.5 text-xs font-semibold text-warning">
        {t("chat.threadHub.triage.sectionQuestion")}
      </div>
      {questions.isPending ? (
        <p role="status" className="text-xs text-muted-foreground">{t("chat.projectA2ui.questionLoading")}</p>
      ) : pendingQuestion ? (
        <AgentUserQuestionCard
          a2uiScopeKey={`triage-q:${thread.workspaceId}:${thread.id}`}
          draft={draft}
          onDraftChange={setDraft}
          question={{
            id: pendingQuestion.id,
            revision: pendingQuestion.revision,
            message: pendingQuestion.message,
            schema: pendingQuestion.schema,
            status: pendingQuestion.state,
            answers: pendingQuestion.answers,
            source: { turnId: pendingQuestion.turnId, memberId: pendingQuestion.memberId },
            wait: { status: pendingQuestion.waitState, reason: pendingQuestion.waitReason },
            delivery: { status: pendingQuestion.deliveryState },
          } as AgentUserQuestion}
          pending={respond.isPending || deliver.isPending}
          error={respond.isError || deliver.isError ? formatTranslatedError(t, respond.error ?? deliver.error) : undefined}
          onRespond={(input) => respond.mutate(input)}
          onDeliver={(input) => deliver.mutate(input)}
        />
      ) : (
        <div className="space-y-1.5">
          <p className="text-xs text-foreground">{blocker?.reason ?? t("chat.projectA2ui.questionFallbackAction")}</p>
          {blocker?.nextAction && <p className="text-xs text-console-secondary">{blocker.nextAction}</p>}
          <Button type="button" size="xs" variant="outline" onClick={onOpenThread}>
            <span>{t("chat.threadHub.triage.openChat")}</span>
            <ArrowUpRight className="size-3" aria-hidden="true" />
          </Button>
        </div>
      )}
    </section>
  );
}

export function TriageBlockerCallout({ thread, busy, onRetry }: { thread: ChatProjectThread; busy?: boolean; onRetry: () => void }) {
  const { t, formatDateTime } = useI18n();
  const blocker = threadOverview(thread)?.blocker;
  if (!blocker) return null;
  const failed = isFailedTriageThread(thread);
  return (
    <section
      className={cn(
        "space-y-1.5 rounded-lg border px-3 py-2.5 text-xs",
        failed ? "border-destructive/40 bg-destructive-soft/50 text-destructive" : "border-warning/40 bg-warning-soft/50 text-warning",
      )}
    >
      <p className="font-semibold text-foreground">{blocker.reason}</p>
      <p className="text-console-secondary">
        {`${t("chat.threads.owner")}: ${blocker.owner ?? t("chat.threads.detail.unconfirmed")}`}
        {blocker.waitingSince && ` · ${formatRelativeThreadTime(blocker.waitingSince, t, formatDateTime)}`}
      </p>
      {blocker.nextAction && <p className="text-foreground">{`${t("chat.threads.nextAction")}: ${blocker.nextAction}`}</p>}
      {!thread.archived && thread.state !== "cleaned" && failed && (
        <div className="pt-1">
          <Button type="button" size="xs" variant="default" disabled={busy} onClick={onRetry}>
            {t("chat.threadHub.triage.retryExecution")}
          </Button>
        </div>
      )}
    </section>
  );
}
