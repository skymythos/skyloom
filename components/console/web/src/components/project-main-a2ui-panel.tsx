import { useState } from "react";
import { AlertTriangle, ArrowUpRight, CheckCircle, ChevronLeft, ChevronRight, CirclePause, ClipboardCheck, GitBranch, MessageCircleQuestion, ShieldAlert } from "lucide-react";
import { captureChatProjectDelivery, getChatProjectThread, reviewChatProjectThread, type ChatProjectThread, type ThreadDispatchOperation } from "../api/chat-projects";
import { executionEnvironmentKey, type ExecutionEnvironment } from "../lib/execution-environment";
import { deliverChatQuestion, listChatQuestions, respondChatQuestion } from "../lib/http-api";
import { formatTranslatedError } from "../lib/i18n-errors";
import { meaningfulThreadProgressSummary } from "../lib/i18n/project-thread-progress-summary";
import type { MessageKey } from "../lib/i18n";
import { type A2uiBatchEntry, type A2uiItemKind } from "../lib/project-main-a2ui";
import { threadOverview } from "../lib/project-thread-overview";
import { cn } from "../lib/utils";
import { AgentUserQuestionCard, type AgentUserQuestion } from "./agent-user-question-card";
import { useConsoleStateMutation as useMutation, useConsoleStateQuery as useQuery, useConsoleStateQueryClient as useQueryClient } from "./console-state-provider";
import { DispatchCard } from "./project-thread-dispatches";
import type { ThreadDetailView } from "./project-thread-detail";
import { useProjectCommandIdentity } from "./use-project-command-identity";
import { useI18n } from "./use-i18n";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Input } from "./ui/input";

type CommonCallbacks = {
  onOpenThread: (threadId: string) => void;
  onOpenOverview: (threadId: string, view?: ThreadDetailView) => void;
  onSettled: () => void;
};

const pendingMeta: Record<A2uiItemKind, { icon: typeof AlertTriangle; headKey: MessageKey; textTone: string; borderTone: string }> = {
  failed: { icon: AlertTriangle, headKey: "chat.projectA2ui.failedHead", textTone: "text-destructive", borderTone: "border-l-destructive" },
  approval: { icon: ShieldAlert, headKey: "chat.projectA2ui.approvalHead", textTone: "text-approval", borderTone: "border-l-approval" },
  question: { icon: MessageCircleQuestion, headKey: "chat.projectA2ui.questionHead", textTone: "text-warning", borderTone: "border-l-warning" },
  review: { icon: ClipboardCheck, headKey: "chat.projectA2ui.reviewHead", textTone: "text-review", borderTone: "border-l-review" },
};

const outcomeKeys: Record<NonNullable<A2uiBatchEntry["outcome"]>, MessageKey> = {
  retried: "chat.projectA2ui.outcomeRetried",
  approved: "chat.projectA2ui.outcomeApproved",
  rejected: "chat.projectA2ui.outcomeRejected",
  decided: "chat.projectA2ui.outcomeDecided",
  accepted: "chat.projectA2ui.outcomeAccepted",
  rework: "chat.projectA2ui.outcomeRework",
};

function A2uiQuestionPanel({ workspaceId, thread, environment, onOpenThread, onOpenOverview, onSettled }: {
  workspaceId: string; thread: ChatProjectThread; environment: ExecutionEnvironment;
} & CommonCallbacks) {
  const { t } = useI18n();
  const client = useQueryClient();
  const command = useProjectCommandIdentity();
  const [draft, setDraft] = useState<Record<string, unknown>>();
  const blocker = threadOverview(thread)?.blocker;
  const queryKey = ["chat-thread-questions", workspaceId, executionEnvironmentKey(environment), thread.id];
  const questions = useQuery({ queryKey, queryFn: () => listChatQuestions(workspaceId, thread.id), retry: false, staleTime: 5_000 });
  const pendingQuestion = questions.data?.find((item) => item.state === "pending");
  const refresh = () => {
    void client.invalidateQueries({ queryKey });
    void client.invalidateQueries({ queryKey: ["chat-project-workbench", workspaceId] });
    void client.invalidateQueries({ queryKey: ["chat-project-threads", workspaceId] });
    onSettled();
  };
  const respond = useMutation({
    mutationFn: (input: { questionId: string; expectedRevision: number; action: "accept" | "decline" | "cancel"; answers?: Record<string, unknown> }) =>
      respondChatQuestion({ workspaceId, conversationId: thread.id, ...input, idempotencyKey: command.key(`a2ui-q-${thread.id}`, input) }),
    onSuccess: refresh,
  });
  const deliver = useMutation({
    mutationFn: (input: { questionId: string; expectedRevision: number }) =>
      deliverChatQuestion({ workspaceId, conversationId: thread.id, ...input, idempotencyKey: command.key(`a2ui-q-deliver-${thread.id}`, input) }),
    onSuccess: refresh,
  });

  if (questions.isPending) return <p role="status" className="text-xs text-muted-foreground">{t("chat.projectA2ui.questionLoading")}</p>;
  if (pendingQuestion) {
    return (
      <AgentUserQuestionCard
        a2uiScopeKey={`main-a2ui:${workspaceId}:${thread.id}`}
        draft={draft}
        onDraftChange={setDraft}
        question={{ id: pendingQuestion.id, revision: pendingQuestion.revision, message: pendingQuestion.message, schema: pendingQuestion.schema, status: pendingQuestion.state, answers: pendingQuestion.answers, source: { turnId: pendingQuestion.turnId, memberId: pendingQuestion.memberId }, wait: { status: pendingQuestion.waitState, reason: pendingQuestion.waitReason }, delivery: { status: pendingQuestion.deliveryState } } as AgentUserQuestion}
        pending={respond.isPending || deliver.isPending}
        error={respond.isError || deliver.isError ? t("chat.workspaceChatPage.submissionFailedTheDraftHasBeenReserved") : undefined}
        onRespond={(input) => respond.mutate(input)}
        onDeliver={(input) => deliver.mutate(input)}
      />
    );
  }
  return (
    <div className="space-y-2">
      <p className="text-xs text-console-secondary">{blocker?.reason ?? t("chat.projectA2ui.questionFallbackAction")}</p>
      {blocker?.nextAction && <p className="text-2xs text-muted-foreground">{blocker.nextAction}</p>}
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" size="xs" onClick={() => onOpenThread(thread.id)}>{t("chat.projectA2ui.openThread")}<ArrowUpRight className="size-3" aria-hidden="true" /></Button>
        <Button type="button" variant="ghost" size="xs" onClick={() => onOpenOverview(thread.id, "overview")}>{t("chat.projectA2ui.viewDetails")}</Button>
      </div>
    </div>
  );
}

function A2uiReviewPanel({ thread, environment, unlocked, onOpenThread, onOpenOverview, onSettled }: {
  thread: ChatProjectThread; environment: ExecutionEnvironment; unlocked: Array<{ id: string; title: string }>;
} & CommonCallbacks) {
  const { t } = useI18n();
  const client = useQueryClient();
  const command = useProjectCommandIdentity();
  const [note, setNote] = useState("");
  const [snapshot, setSnapshot] = useState(() => ({ revision: thread.revision, overview: thread.overview }));
  const overview = threadOverview(thread);
  const delivery = snapshot.overview?.latestDelivery;
  const stale = snapshot.revision !== thread.revision || delivery?.id !== overview?.latestDelivery?.id || delivery?.digest !== overview?.latestDelivery?.digest;
  const hasRepoChanges = Boolean(thread.repositories.length) && delivery?.hasRepositoryChanges !== false;
  const reviewSummary = delivery?.summary?.trim() || meaningfulThreadProgressSummary(overview?.progress?.summary);
  const visibleVerification = (delivery?.verification ?? []).filter(
    (v) => hasRepoChanges || !(v.name === "tests" && v.status === "not_run"),
  );
  const review = useMutation({
    mutationFn: async (status: "accepted" | "rejected") => {
      if (!delivery || stale) throw new Error(t("chat.threads.dispatch.changed"));
      let expectedRevision = snapshot.revision;
      let targetOverview = snapshot.overview;
      let targetDelivery = delivery;
      let latestThread: ChatProjectThread | undefined;
      try {
        if (status === "accepted" && delivery.missingEvidence?.includes("repository_snapshot")) {
          const captured = await captureChatProjectDelivery(
            { workspaceId: thread.workspaceId, projectId: thread.projectId, conversationId: thread.id, deliveryId: delivery.id, idempotencyKey: command.key(`a2ui-capture-${thread.id}`, { deliveryId: delivery.id }) },
            environment,
          );
          latestThread = await getChatProjectThread(thread.workspaceId, thread.projectId, thread.id, environment);
          expectedRevision = latestThread.revision;
          targetOverview = threadOverview(latestThread) ?? snapshot.overview;
          targetDelivery = targetOverview?.latestDelivery ?? captured ?? delivery;
        }
        const payload = { workspaceId: thread.workspaceId, projectId: thread.projectId, conversationId: thread.id, expectedRevision, status, note, deliveryId: targetDelivery.id, deliveryDigest: targetDelivery.digest, requirementsRevision: targetOverview?.requirementsRevision, executionGeneration: targetOverview?.executionGeneration };
        return await reviewChatProjectThread({ ...payload, idempotencyKey: command.key(`a2ui-review-${thread.id}`, payload) }, environment);
      } catch (error) {
        if (latestThread) {
          setSnapshot({ revision: latestThread.revision, overview: latestThread.overview });
          void client.invalidateQueries({ queryKey: ["chat-project-thread", thread.workspaceId, executionEnvironmentKey(environment), thread.projectId, thread.id] });
          void client.invalidateQueries({ queryKey: ["chat-project-threads", thread.workspaceId] });
          void client.invalidateQueries({ queryKey: ["chat-project-workbench", thread.workspaceId] });
        }
        throw error;
      }
    },
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ["chat-project-thread", thread.workspaceId, executionEnvironmentKey(environment), thread.projectId, thread.id] });
      void client.invalidateQueries({ queryKey: ["chat-project-threads", thread.workspaceId] });
      void client.invalidateQueries({ queryKey: ["chat-project-workbench", thread.workspaceId] });
      onSettled();
    },
  });

  return (
    <div className="space-y-2.5">
      <p className="text-xs text-console-secondary">{reviewSummary ?? t("chat.projectA2ui.reviewSummaryFallback")}</p>
      {visibleVerification.length ? (
        <ul className="space-y-1">
          {visibleVerification.map((v, idx) => (
            <li key={`${v.name}:${idx}`} className="flex items-center justify-between gap-2 rounded-md bg-surface px-2 py-1 text-2xs">
              <span className="min-w-0 truncate font-mono">{v.name}</span>
              <span className={cn("shrink-0 font-semibold", v.status === "passed" ? "text-success" : v.status === "failed" ? "text-destructive" : "text-muted-foreground")}>{t(`chat.threads.verification.${v.status}`)}</span>
            </li>
          ))}
        </ul>
      ) : null}
      {unlocked.length > 0 && <p className="flex items-center gap-1.5 text-2xs text-info"><GitBranch className="size-3 shrink-0" aria-hidden="true" /><span>{t("chat.projectA2ui.unlocksDownstream", { titles: unlocked.map((u) => u.title).join(" · ") })}</span></p>}
      {stale && <div className="flex items-center justify-between gap-2 rounded-md bg-warning-soft px-2.5 py-1.5 text-2xs text-warning" role="status"><span>{t("chat.threads.dispatch.changed")}</span><Button type="button" size="xs" variant="outline" onClick={() => { setSnapshot({ revision: thread.revision, overview: thread.overview }); review.reset(); }}>{t("chat.threads.dispatch.recheck")}</Button></div>}
      {delivery && !thread.archived ? (
        <>
          <Input aria-label={t("chat.threads.detail.reviewNote")} value={note} maxLength={8000} disabled={review.isPending || stale} placeholder={t("chat.projectA2ui.reviewNotePlaceholder")} onChange={(e) => setNote(e.target.value)} className="h-8 bg-surface text-xs" />
          {review.isError && <p role="alert" className="text-xs text-destructive">{formatTranslatedError(t, review.error)}</p>}
          <div className="flex flex-wrap items-center gap-1.5">
            <Button type="button" size="xs" disabled={review.isPending || stale} onClick={() => review.mutate("accepted")}>{t("chat.threads.detail.accept")}</Button>
            <Button type="button" size="xs" variant="outline" disabled={review.isPending || stale || !note.trim()} onClick={() => review.mutate("rejected")}>{t("chat.threads.detail.reject")}</Button>
            <Button type="button" size="xs" variant="ghost" onClick={() => onOpenThread(thread.id)}>{t("chat.projectA2ui.openThread")}<ArrowUpRight className="size-3" aria-hidden="true" /></Button>
            {hasRepoChanges && <Button type="button" size="xs" variant="ghost" onClick={() => onOpenOverview(thread.id, "diff")}>{t("chat.projectA2ui.viewDiff")}<ArrowUpRight className="size-3" aria-hidden="true" /></Button>}
          </div>
        </>
      ) : (
        <div className="flex flex-wrap items-center gap-1.5">
          <Button type="button" size="xs" variant="outline" onClick={() => onOpenOverview(thread.id, "delivery")}>{t("chat.projectA2ui.viewDelivery")}</Button>
          <Button type="button" size="xs" variant="ghost" onClick={() => onOpenThread(thread.id)}>{t("chat.projectA2ui.openThread")}<ArrowUpRight className="size-3" aria-hidden="true" /></Button>
        </div>
      )}
    </div>
  );
}

function A2uiFailedPanel({ thread, onOpenThread, onOpenOverview }: { thread: ChatProjectThread } & Pick<CommonCallbacks, "onOpenThread" | "onOpenOverview">) {
  const { t } = useI18n();
  const overview = threadOverview(thread);
  const summary = overview?.blocker?.reason ?? meaningfulThreadProgressSummary(overview?.progress?.summary) ?? thread.objective;
  return (
    <div className="space-y-2">
      <p className="text-xs text-destructive">{summary}</p>
      {overview?.blocker?.nextAction && (
        <p className="text-2xs text-console-secondary">{overview.blocker.nextAction}</p>
      )}
      <div className="flex flex-wrap items-center gap-1.5">
        <Button type="button" size="xs" onClick={() => onOpenThread(thread.id)}>{t("chat.projectA2ui.inspectThread")}<ArrowUpRight className="size-3" aria-hidden="true" /></Button>
        <Button type="button" size="xs" variant="ghost" onClick={() => onOpenOverview(thread.id, "overview")}>{t("chat.projectA2ui.viewDetails")}</Button>
      </div>
    </div>
  );
}

export function ProjectMainA2uiPanel({
  workspaceId, environment, entry, thread, dispatch, unlockedDownstream, activeIndex, totalItems,
  onStepPrev, onStepNext, onOpenThread, onOpenOverview, onSettled,
}: {
  workspaceId: string;
  environment: ExecutionEnvironment;
  entry: A2uiBatchEntry;
  thread?: ChatProjectThread;
  dispatch?: ThreadDispatchOperation;
  unlockedDownstream: Array<{ id: string; title: string }>;
  activeIndex: number;
  totalItems: number;
  onStepPrev: () => void;
  onStepNext: () => void;
} & CommonCallbacks) {
  const { t } = useI18n();
  const meta = pendingMeta[entry.kind];
  const Icon = entry.pending ? meta.icon : entry.outcome === "rework" ? AlertTriangle : entry.outcome === "rejected" ? CirclePause : CheckCircle;
  const borderClass = entry.pending ? meta.borderTone : entry.outcome === "rework" ? "border-l-warning" : entry.outcome === "rejected" ? "border-l-border-strong" : "border-l-success";
  const headColor = entry.pending ? meta.textTone : entry.outcome === "rework" ? "text-warning" : entry.outcome === "rejected" ? "text-muted-foreground" : "text-success";

  return (
    <div className={cn("flex min-w-0 flex-col gap-2.5 border-l-3 bg-surface-subtle p-3", borderClass)} data-a2ui-panel={entry.key} data-a2ui-settled={String(!entry.pending)}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className={cn("inline-flex min-w-0 items-center gap-1.5 text-xs font-semibold", headColor)}>
          <Icon className="size-3.5 shrink-0" aria-hidden="true" />
          <span className="truncate">{entry.pending ? `${t(meta.headKey)} · ${entry.title}` : t(outcomeKeys[entry.outcome ?? "retried"])}</span>
        </span>
        {thread?.repositories.length ? <div className="flex flex-wrap gap-1">{thread.repositories.map((repo) => <Badge key={repo.path} tone="default" className="text-3xs font-normal">{repo.name}</Badge>)}</div> : null}
      </div>

      {!entry.pending ? (
        <div className="space-y-2">
          <p className="text-xs font-medium text-foreground">{entry.title}{entry.note ? <span className="font-normal text-console-secondary"> — {t("chat.projectA2ui.summaryNote", { note: entry.note })}</span> : null}</p>
          <Button type="button" size="xs" variant="outline" onClick={() => onOpenThread(entry.threadId)}>{t("chat.projectA2ui.openThread")}<ArrowUpRight className="size-3" aria-hidden="true" /></Button>
        </div>
      ) : entry.kind === "approval" && dispatch ? (
        <DispatchCard key={entry.key} operation={dispatch} environment={environment} onChanged={onSettled} />
      ) : entry.kind === "question" && thread ? (
        <A2uiQuestionPanel key={entry.key} workspaceId={workspaceId} thread={thread} environment={environment} onOpenThread={onOpenThread} onOpenOverview={onOpenOverview} onSettled={onSettled} />
      ) : entry.kind === "review" && thread ? (
        <A2uiReviewPanel key={entry.key} thread={thread} environment={environment} unlocked={unlockedDownstream} onOpenThread={onOpenThread} onOpenOverview={onOpenOverview} onSettled={onSettled} />
      ) : thread ? (
        <A2uiFailedPanel key={entry.key} thread={thread} onOpenThread={onOpenThread} onOpenOverview={onOpenOverview} />
      ) : null}

      {totalItems > 1 && (
        <div className="flex items-center justify-end gap-1 pt-0.5 text-2xs tabular-nums text-muted-foreground" data-slot="a2ui-stepper">
          <Button type="button" size="icon" variant="outline" className="size-6 min-h-6" aria-label={t("chat.projectA2ui.prevItem")} disabled={activeIndex <= 0} onClick={onStepPrev}><ChevronLeft className="size-3.5" aria-hidden="true" /></Button>
          <span className="px-1.5">{t("chat.projectA2ui.position", { current: activeIndex + 1, total: totalItems })}</span>
          <Button type="button" size="icon" variant="outline" className="size-6 min-h-6" aria-label={t("chat.projectA2ui.nextItem")} disabled={activeIndex >= totalItems - 1} onClick={onStepNext}><ChevronRight className="size-3.5" aria-hidden="true" /></Button>
        </div>
      )}
    </div>
  );
}
