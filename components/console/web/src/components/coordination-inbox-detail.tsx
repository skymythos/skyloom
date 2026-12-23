import { useRef } from "react";
import { Link, useNavigate } from "react-router-dom";
import { Archive, ArrowUpRight, Bookmark, CalendarClock, Check, CheckCheck, X } from "lucide-react";
import { useConsoleStateMutation as useMutation, useConsoleStateQuery as useQuery, useConsoleStateQueryClient as useQueryClient } from "./console-state-provider";
import { listInboxTaskQuestions, listNativeInbox, taskQuestionHref, taskQuestionStatus, type InboxItem, type NativeInboxItem } from "../api/coordination";
import type { SkybotScheduleTriageItem } from "../api/generated/models";
import { skybotScheduleRunArchive, skybotScheduleRunMarkRead } from "../api/generated/skybot-schedules/skybot-schedules";
import { httpClient } from "../api/client";
import type { ApiEnvelope } from "../api/errors";
import { respondTaskQuestion, respondChatQuestion, resolveChatSessionPermission, deliverChatQuestion, sendChatMessage, decideChatProposal } from "../lib/http-api";
import { currentExecutionEnvironment, executionEnvironmentKey } from "../lib/execution-environment";
import { adaptivePollInterval } from "../lib/query-feedback";
import { createRequestId } from "../lib/request-id";
import { formatTranslatedError, LocalizedError } from "../lib/i18n-errors";
import { useI18n } from "./use-i18n";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { toast } from "./ui/sonner";
import { Textarea } from "./ui/textarea";
import { PageState } from "./product/page";
import { AgentPermissionDetail, permissionOptionLabel } from "./agent-permission-detail";
import { AgentUserQuestionCard, type AgentUserQuestion } from "./agent-user-question-card";
import { InteractionSurface } from "./assistant-interaction/interaction-surface";
import type { MessageKey } from "../lib/i18n";
import { cn } from "../lib/utils";

const knownStatuses = ["pending", "pending_review", "resolved", "open", "paused", "failed", "running", "queued", "completed", "succeeded", "canceled", "cancelled", "cancelling", "waiting", "creating", "expired", "approved", "applied", "rejected"] as const;
export function InboxStatus({ status }: { status: string }) {
  const { t } = useI18n();
  const key: MessageKey = knownStatuses.includes(status as typeof knownStatuses[number]) ? `coordination.status.${status as typeof knownStatuses[number]}` : "coordination.status.unknown";
  return <span className="text-xs">{t(key)}</span>;
}

export function InboxDetail({ workspaceId, userId, item, following, followDisabled, onFollow, onHandled, onDismissed, onClose, draft, onDraft }: {
  workspaceId: string; userId: string; item: InboxItem; following: boolean; followDisabled: boolean;
  onFollow: () => void; onHandled: () => void; onDismissed?: () => void; onClose: () => void;
  draft: Record<string, unknown>; onDraft: (value: Record<string, unknown>) => void;
}) {
  const { t, formatDateTime } = useI18n();
  const taskQuestion = item.payload.type === "task" ? item.payload : undefined;
  const triageEntry = item.payload.type === "triage" ? item.payload.value : undefined;
  const triageHasConversation = Boolean(triageEntry?.run.conversationId);
  const questions = useQuery({
    queryKey: ["inbox-task-questions", userId, workspaceId, taskQuestion?.taskId],
    queryFn: ({ signal }) => listInboxTaskQuestions(workspaceId, taskQuestion!.taskId, userId, signal),
    enabled: Boolean(taskQuestion),
    refetchOnMount: "always", staleTime: 0,
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 10_000, maxMs: 60_000 }),
  });
  const current = questions.isFetchedAfterMount ? questions.data?.find(question => question.id === taskQuestion?.questionId) : undefined;
  const checking = questions.isPending || (!questions.isFetchedAfterMount && questions.isFetching);
  const showItem = !taskQuestion || Boolean(current && !questions.isError);
  const sourceHref = current ? taskQuestionHref(workspaceId, item.resourceId, current.taskScope?.workNodeId) : item.href;
  return <section className="flex min-h-0 min-w-0 flex-col" aria-label={t("coordination.preview")} data-slot="inbox-detail">
    <div className="flex min-h-11 shrink-0 items-center justify-between gap-2 border-b border-border px-5 text-xs text-muted-foreground">
      <span className="flex items-center gap-2"><span>{t(`coordination.source.${item.source}`)}</span><span aria-hidden="true">/</span><span>{t(`coordination.${item.kind}`)}</span></span>
      <Button variant="ghost" size="icon" className="size-7" aria-label={t("common.close")} onClick={onClose}><X aria-hidden="true" className="size-4" /></Button>
    </div>
    <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-5">
      {showItem && <div className="mb-5 grid min-w-0 gap-3">
        <h2 className="break-words text-base font-semibold leading-6">{item.title}</h2>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-muted-foreground"><InboxStatus status={current ? taskQuestionStatus(current.state) : item.status} /><time dateTime={item.createdAt}>{formatDateTime(item.createdAt)}</time></div>
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant={following ? "secondary" : "outline"} disabled={!following && followDisabled} onClick={onFollow}><Bookmark aria-hidden="true" className="size-3.5" fill={following ? "currentColor" : "none"} />{t(following ? "coordination.unfollow" : "coordination.follow")}</Button>
          {(!triageEntry || triageHasConversation) && <Button asChild size="sm" variant="ghost"><Link to={sourceHref}>{t(triageEntry ? "skybot.schedules.openConversation" : "coordination.openSource")}<ArrowUpRight aria-hidden="true" className="size-3.5" /></Link></Button>}
        </div>
      </div>}
      {item.payload.type === "native" ? <NativeActions key={item.id} workspaceId={workspaceId} userId={userId} item={item.payload.value} draft={draft} onDraft={onDraft} onHandled={onHandled} /> :
        item.payload.type === "triage" ? <ScheduleTriageActions key={item.id} workspaceId={workspaceId} entry={item.payload.value} onDismissed={onDismissed ?? onHandled} /> :
        item.payload.type === "acceptance" ? <AcceptanceActions workspaceId={workspaceId} userId={userId} itemId={item.payload.value.itemId} draft={draft} onDraft={onDraft} /> :
        item.payload.type === "wait" ? <WaitDecision workspaceId={workspaceId} waitId={item.payload.value.id} summary={item.summary} onHandled={onHandled} /> :
        showItem && current ? <InboxTaskQuestion record={current} workspaceId={workspaceId} taskId={item.resourceId} refreshing={questions.isFetching} draft={draft} onDraft={onDraft}
          onUpdated={() => void questions.refetch()} onHandled={onHandled} /> :
          <PageState kind={checking ? "loading" : "error"} title={t(checking ? "workOverview.loading" : "coordination.loadFailed")}
            action={checking ? undefined : <Button onClick={() => void questions.refetch()}>{t("common.retry")}</Button>} />}
    </div>
  </section>;
}

function ScheduleTriageActions({ workspaceId, entry, onDismissed }: { workspaceId: string; entry: SkybotScheduleTriageItem; onDismissed: () => void }) {
  const { t, formatError } = useI18n();
  const queryClient = useQueryClient();
  const { run, scheduleName, sessionMode } = entry;
  const failed = run.status === "failed" || run.outcome === "failed";
  const body = failed
    ? (run.errorMessage || run.errorCode || t("skybot.schedules.detailFailedTitle"))
    : (run.inboxSummary || t("skybot.schedules.detailNoSummary"));
  const invalidateScheduleCaches = () => {
    void queryClient.invalidateQueries({ queryKey: ["skybot-schedule-triage", workspaceId] });
    void queryClient.invalidateQueries({ queryKey: ["skybot-schedules", workspaceId] });
    void queryClient.invalidateQueries({ queryKey: ["shell-inbox-summary", workspaceId] });
    onDismissed();
  };
  const readMutation = useMutation({
    mutationFn: () => skybotScheduleRunMarkRead(encodeURIComponent(workspaceId), encodeURIComponent(run.id), { read: true }),
    onSuccess: invalidateScheduleCaches,
    onError: err => toast.error(formatError(err, "skybot.schedules.operationFailed")),
  });
  const archiveMutation = useMutation({
    mutationFn: () => skybotScheduleRunArchive(encodeURIComponent(workspaceId), encodeURIComponent(run.id)),
    onSuccess: () => { toast.success(t("skybot.schedules.archivedToast")); invalidateScheduleCaches(); },
    onError: err => toast.error(formatError(err, "skybot.schedules.operationFailed")),
  });
  const busy = readMutation.isPending || archiveMutation.isPending;
  const scheduleHref = `/w/${encodeURIComponent(workspaceId)}/skybot/schedules?schedule=${encodeURIComponent(run.scheduleId)}`;
  return (
    <div className="grid gap-4 border-t border-border pt-4">
      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <Badge tone={failed ? "destructive" : run.outcome === "no_update" ? "muted" : "info"}>
          {t(failed ? "skybot.schedules.outcomeFailed" : run.outcome === "no_update" ? "skybot.schedules.outcomeNoUpdate" : "skybot.schedules.outcomeFinding")}
        </Badge>
        <span className="inline-flex items-center gap-1">
          <CalendarClock aria-hidden="true" className="size-3.5" />
          {scheduleName}
        </span>
        <span aria-hidden="true">·</span>
        <span>{t(sessionMode === "thread" ? "skybot.schedules.sessionThread" : "skybot.schedules.sessionFresh")}</span>
      </div>
      <p className={cn("m-0 whitespace-pre-wrap break-words text-sm leading-6", failed ? "rounded-lg border border-destructive/30 bg-destructive-soft p-3 text-destructive" : "text-foreground")}>
        {body}
      </p>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" size="sm" disabled={busy} onClick={() => readMutation.mutate()}>
          <CheckCheck aria-hidden="true" className="size-3.5" />
          {t("skybot.schedules.markRead")}
        </Button>
        {!failed && (
          <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => archiveMutation.mutate()}>
            <Archive aria-hidden="true" className="size-3.5" />
            {t("skybot.schedules.archiveAction")}
          </Button>
        )}
        <Button asChild size="sm" variant="ghost">
          <Link to={scheduleHref}>
            {t("skybot.schedules.triageInspectSchedule")}
            <ArrowUpRight aria-hidden="true" className="size-3.5" />
          </Link>
        </Button>
      </div>
    </div>
  );
}

type InboxTaskQuestionRecord = Awaited<ReturnType<typeof listInboxTaskQuestions>>[number];

function InboxTaskQuestion({ record, workspaceId, taskId, refreshing, draft, onDraft, onUpdated, onHandled }: {
  record: InboxTaskQuestionRecord; workspaceId: string; taskId: string; refreshing: boolean;
  draft: Record<string, unknown>; onDraft: (draft: Record<string, unknown>) => void;
  onUpdated: () => void; onHandled: () => void;
}) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const keys = useRef(new Map<string, string>());
  const scope = record.taskScope;
  const runnable = scope?.taskId === taskId && scope.workNodeId && scope.attempt > 0 && scope.executionGeneration > 0;
  const response = useMutation({
    mutationFn: (input: Parameters<Parameters<typeof AgentUserQuestionCard>[0]["onRespond"]>[0]) => {
      if (!runnable || refreshing || record.state !== "pending" || input.questionId !== record.id || input.expectedRevision !== record.revision) {
        throw new LocalizedError("coordination.actionFailed");
      }
      const signature = JSON.stringify(input);
      const idempotencyKey = keys.current.get(signature) ?? createRequestId();
      keys.current.set(signature, idempotencyKey);
      return respondTaskQuestion({ workspaceId, taskId, ...input, workNodeId: scope.workNodeId,
        attempt: scope.attempt, expectedExecutionGeneration: scope.executionGeneration, idempotencyKey });
    },
    onSuccess: () => { keys.current.clear(); onUpdated(); onHandled(); },
    onError: onUpdated,
  });
  const question: AgentUserQuestion = {
    id: record.id, revision: record.revision, message: record.message, schema: record.schema as AgentUserQuestion["schema"],
    status: record.state, answers: record.answers, source: { memberId: record.memberId, workNodeTitle: scope?.workNodeId },
    wait: { status: record.waitState, reason: record.waitReason }, delivery: { status: record.deliveryState },
  };
  const error = !runnable ? t("task.taskUserQuestions.thisQuestionHasNoWorknodeAssociatedWith2")
    : response.isError ? formatTranslatedError(t, response.error, "task.taskUserQuestions.submissionFailedYourDraftIsPreservedTry") : undefined;
  return <AgentUserQuestionCard question={question} draft={Object.keys(draft).length ? draft : record.answers} onDraftChange={onDraft}
    pending={refreshing || response.isPending || !runnable} error={error} onRespond={input => response.mutate(input)}
    onOpenWorkNode={runnable ? () => navigate(taskQuestionHref(workspaceId, taskId, scope.workNodeId)) : undefined} />;
}

function AcceptanceActions({ workspaceId, userId, itemId, draft, onDraft }: { workspaceId: string; userId: string; itemId: string; draft: Record<string, unknown>; onDraft: (value: Record<string, unknown>) => void }) {
  const drafts = Object.fromEntries(Object.entries(draft).filter((entry): entry is [string, string] => typeof entry[1] === "string"));
  return <InteractionSurface workspaceId={workspaceId} userId={userId} visible target={{ kind: "item", id: itemId }} selectedId={itemId} onSelectedIdChange={() => {}} drafts={drafts} onDraftsChange={onDraft} onClose={() => {}} />;
}

function WaitDecision({ workspaceId, waitId, summary, onHandled }: { workspaceId: string; waitId: string; summary: string; onHandled: () => void }) {
  const { t } = useI18n();
  const keys = useRef(new Map<string, string>());
  const mutation = useMutation({ mutationFn: (decision: "approve" | "reject") => {
    const idempotencyKey = keys.current.get(decision) ?? createRequestId();
    keys.current.set(decision, idempotencyKey);
    return httpClient<ApiEnvelope<unknown>>("/api/v1/cowork/wait-resolve", { method: "POST", headers: { "Content-Type": "application/json", "Idempotency-Key": idempotencyKey }, body: JSON.stringify({ workspaceId, waitId, decision }) });
  }, onSuccess: onHandled });
  return <div className="grid gap-4 border-t border-border pt-4"><p className="break-words text-sm">{summary}</p><p className="text-xs leading-5 text-muted-foreground">{t("coordination.progressHint")}</p><div className="flex gap-2"><Button size="sm" disabled={mutation.isPending || mutation.isSuccess} onClick={() => mutation.mutate("approve")}><Check className="size-3.5" />{t("coordination.approve")}</Button><Button size="sm" variant="outline" disabled={mutation.isPending || mutation.isSuccess} onClick={() => mutation.mutate("reject")}>{t("coordination.reject")}</Button></div>{mutation.isSuccess && <p role="status" className="text-xs text-muted-foreground">{t("coordination.actionSaved")}</p>}{mutation.isError && <p role="alert" className="text-xs text-destructive">{formatTranslatedError(t, mutation.error, "coordination.actionFailed")}</p>}</div>;
}

type NativeIntent = { type: "question"; input: Parameters<typeof respondChatQuestion>[0] } | { type: "answer"; action: "accept" | "decline" | "cancel"; answer?: string } | { type: "permission"; optionId: string } | { type: "deliver"; revision: number } | { type: "proposal"; decision: "reject" };

function NativeActions({ workspaceId, userId, item, draft, onDraft, onHandled }: { workspaceId: string; userId: string; item: NativeInboxItem; draft: Record<string, unknown>; onDraft: (value: Record<string, unknown>) => void; onHandled: () => void }) {
  const { t } = useI18n();
  const keys = useRef(new Map<string, string>());
  const environment = executionEnvironmentKey(currentExecutionEnvironment());
  const result = useQuery({ queryKey: ["inbox-native-item", userId, workspaceId, environment, item.id], refetchOnMount: "always", staleTime: 0, queryFn: ({ signal }) => listNativeInbox(workspaceId, { itemIds: item.id }, signal), retry: false, refetchInterval: adaptivePollInterval({ baseMs: 10_000, maxMs: 60_000 }) });
  const current = result.isFetchedAfterMount ? result.data?.items.find(value => value.id === item.id && value.source === item.source &&
    value.sourceRef.conversationId === item.sourceRef.conversationId && value.sourceRef.turnId === item.sourceRef.turnId &&
    value.sourceRef.resourceId === item.sourceRef.resourceId) : undefined;
  const mutation = useMutation({ mutationFn: async (intent: NativeIntent) => {
    if (environment !== executionEnvironmentKey(currentExecutionEnvironment()) || !current || result.isError || result.isFetching || intent.type !== "deliver" && current.state !== "pending") throw new LocalizedError("coordination.actionFailed");
    const signature = JSON.stringify(intent);
    const key = keys.current.get(signature) ?? createRequestId(); keys.current.set(signature, key);
    const conversationId = current.sourceRef.conversationId;
    if (intent.type === "question") await respondChatQuestion({ ...intent.input, workspaceId, conversationId, idempotencyKey: key });
    if (intent.type === "deliver" && current.question) await deliverChatQuestion({ workspaceId, conversationId, questionId: current.question.id, expectedRevision: intent.revision, idempotencyKey: key });
    if (intent.type === "permission" && current.permission) await resolveChatSessionPermission({ workspaceId, conversationId, turnId: current.sourceRef.turnId, requestId: current.permission.id, optionId: intent.optionId });
    if (intent.type === "proposal" && current.proposal) await decideChatProposal(workspaceId, current.proposal.id, intent.decision, current.proposal.revision, key);
    if (intent.type === "answer" && current.nativeQuestion) await sendChatMessage(workspaceId, intent.answer || t("coordination.reject"), conversationId, key, undefined, undefined, "assistant_chat", undefined, { turnId: current.sourceRef.turnId, questionId: current.nativeQuestion.id, action: intent.action, answer: intent.answer });
  }, onSuccess: () => { onHandled(); void result.refetch(); }, onError: () => void result.refetch() });
  if (result.isError || result.isFetchedAfterMount && !current) return <PageState kind="error" title={t("coordination.loadFailed")} action={<Button onClick={() => void result.refetch()}>{t("common.retry")}</Button>} />;
  if (!current) return <PageState kind="loading" title={t("workOverview.loading")} />;
  const disabled = result.isFetching || mutation.isPending;
  const error = mutation.isError ? formatTranslatedError(t, mutation.error, "coordination.actionFailed") : undefined;
  if (current.question) {
    const value = current.question;
    const question: AgentUserQuestion = { id: value.id, revision: value.revision, message: value.message, schema: value.schema as AgentUserQuestion["schema"], status: value.state, answers: value.answers, source: { turnId: value.turnId, memberId: value.memberId }, wait: { status: value.waitState, reason: value.waitReason }, delivery: { status: value.deliveryState } };
    return <AgentUserQuestionCard question={question} pending={disabled} error={error} draft={draft} onDraftChange={onDraft} onRespond={input => mutation.mutate({ type: "question", input: { ...input, workspaceId, conversationId: current.sourceRef.conversationId, idempotencyKey: "" } })} onDeliver={input => mutation.mutate({ type: "deliver", revision: input.expectedRevision })} />;
  }
  const editable = current.state === "pending" && !disabled;
  return <div className="grid gap-4 border-t border-border pt-4">
    {current.nativeQuestion ? <><p className="whitespace-pre-wrap break-words text-sm leading-6">{current.nativeQuestion.message}</p><div className="flex flex-wrap gap-2">{current.nativeQuestion.options?.map(option => <Button size="sm" variant="outline" key={option} disabled={!editable} onClick={() => onDraft({ answer: option })}>{option}</Button>)}</div><label className="grid gap-2 text-xs">{t("coordination.answerLabel")}<Textarea value={typeof draft.answer === "string" ? draft.answer : ""} disabled={!editable} maxLength={32768} onChange={event => onDraft({ answer: event.target.value })} /></label><div className="flex flex-wrap gap-2"><Button size="sm" disabled={!editable || typeof draft.answer !== "string" || !draft.answer.trim()} onClick={() => mutation.mutate({ type: "answer", action: "accept", answer: String(draft.answer).trim() })}>{t("coordination.answer")}</Button><Button size="sm" variant="outline" disabled={!editable} onClick={() => mutation.mutate({ type: "answer", action: "decline" })}>{t("coordination.reject")}</Button></div></> :
      current.permission ? (() => {
        const primaryAllowId = current.permission.options.find(option => option.kind.startsWith("allow"))?.id;
        return <><AgentPermissionDetail permission={current.permission} showIcon={false} /><div className="flex flex-wrap gap-2">{current.permission.options.map(option => {
          const isAllow = option.kind.startsWith("allow");
          const variant = isAllow && option.id === primaryAllowId ? "default" : isAllow ? "secondary" : "outline";
          return <Button key={option.id} size="sm" variant={variant} disabled={!editable} onClick={() => mutation.mutate({ type: "permission", optionId: option.id })}>{permissionOptionLabel(option, t)}</Button>;
        })}</div></>;
      })() :
      current.proposal ? <><p className="break-words text-sm">{current.proposal.summary}</p><p className="text-xs leading-5 text-muted-foreground">{t("coordination.proposalHint")}</p>{editable && <Button size="sm" variant="outline" className="w-fit" onClick={() => mutation.mutate({ type: "proposal", decision: "reject" })}>{t("coordination.reject")}</Button>}</> : null}
    {current.state === "resolved" && <p role="status" className="text-xs text-muted-foreground">{t(mutation.isSuccess ? "coordination.actionSaved" : "coordination.status.resolved")}</p>}
    {error && <p role="alert" className="text-xs text-destructive">{error}</p>}
  </div>;
}
