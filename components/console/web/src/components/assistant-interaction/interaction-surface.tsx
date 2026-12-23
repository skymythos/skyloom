import { useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "../console-state-provider";
import { renderChatFeedback, type ChatFeedback } from "../../lib/i18n/chat-feedback";
import { expiryTime, useExpiryRefresh } from "./use-expiry-refresh";
import { useI18n } from "../use-i18n";
import { fallbackTranslator, type Translator } from "../../lib/i18n";
import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { ArrowLeft, ExternalLink, RefreshCw } from "lucide-react";
import { getInteractionItem, getInteractionOperation, listInteractionItems, lookupInteractionOperation, submitInteractionAction, type InteractionItem, type InteractionReceipt } from "../../api/interaction";
import { ApiClientError, isResourceAccessError } from "../../api/errors";
import { adaptivePollInterval } from "../../lib/query-feedback";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { Textarea } from "../ui/textarea";
import type { AssistantTarget } from "./target";
import { createRequestId } from "../../lib/request-id";
import { readBrowserStorage, writeBrowserStorage } from "../../lib/browser-storage";

interface PendingIntent { workspaceId: string; itemId: string; requestVersion: string; actionId: string; key: string; operationId?: string }
const storageName = (userId: string, workspaceId: string) => `fusion-interaction-intent:${userId}:${workspaceId}`;
function readPending(userId: string, workspaceId: string): PendingIntent | null {
  try {
    const raw = readBrowserStorage("sessionStorage", storageName(userId, workspaceId));
    if (!raw) return null;
    const value: unknown = JSON.parse(raw);
    if (!value || typeof value !== "object") return null;
    const pending = value as Record<string, unknown>;
    if (pending.workspaceId !== workspaceId || ![pending.itemId, pending.requestVersion, pending.actionId, pending.key].every(value => typeof value === "string" && value.length > 0)) return null;
    if (pending.operationId !== undefined && typeof pending.operationId !== "string") return null;
    return pending as unknown as PendingIntent;
  } catch { return null; }
}
function savePending(userId: string, workspaceId: string, pending: PendingIntent | null) {
  // 当前组件保留同一意图和操作键，存储失败不能阻止提交或触发另一次请求。
  writeBrowserStorage("sessionStorage", storageName(userId, workspaceId), pending ? JSON.stringify(pending) : null);
}
function updateIntent(userId: string, intent: PendingIntent, next: PendingIntent | null) {
  if (readPending(userId, intent.workspaceId)?.key !== intent.key) return;
  savePending(userId, intent.workspaceId, next);
  if (!next) window.dispatchEvent(new CustomEvent("fusion:interaction-intent-settled", {
    detail: { userId, workspaceId: intent.workspaceId, key: intent.key },
  }));
}

function receiptMessage(receipt: InteractionReceipt, t: Translator = fallbackTranslator): string {
  switch (receipt.state) {
    case "accepted": return t("chat.interactionSurface.theOperationHasBeenAcceptedAndThe");
    case "executing": return t("chat.interactionSurface.theSourceIsBeingProcessedAndHas");
    case "reconciling": return t("chat.interactionSurface.theResultNeedsToBeVerifiedPlease");
    case "confirmed": {
      switch (receipt.domainOutcome?.decision) {
        case "approve": return t("chat.interactionSurface.theReviewHasBeenPassedWaitingFor");
        case "request_changes": return t("chat.interactionSurface.modificationHasBeenRequestedPleaseCheckThe");
        case "reject": return t("chat.interactionSurface.rejectedPleaseCheckTheOriginalDetailsFor");
        case "timeout": return t("chat.interactionSurface.approvalHasTimedOut");
        default: return t("chat.interactionSurface.theDecisionHasBeenConfirmedPleaseCheck");
      }
    }
    case "rejected": return t("chat.interactionSurface.operationNotCompleted", { value1: receipt.failureCode ? `：${receipt.failureCode}` : "" });
  }
}
function decisionLabel(outcome: InteractionItem["domainOutcome"], t: Translator = fallbackTranslator): string {
  switch (outcome?.decision) {
    case "approve": return t("chat.interactionSurface.theReviewHasBeenPassedPleaseCheck");
    case "request_changes": return t("chat.interactionSurface.modificationRequested");
    case "reject": return t("chat.interactionSurface.rejected");
    case "timeout": return t("chat.interactionSurface.approvalHasTimedOut");
    default: return t("chat.interactionSurface.theRequestHasEndedAndTheDecision");
  }
}
function errorMessage(error: unknown, t: Translator = fallbackTranslator) {
  if (error instanceof ApiClientError) {
    switch (error.code) {
      case "interaction.version_conflict": return t("chat.interactionSurface.theRequestedVersionHasChangedPleaseRefresh");
      case "interaction.already_resolved": return t("chat.interactionSurface.theRequestHasBeenProcessedPleaseRefresh");
      case "interaction.source_unavailable": return t("chat.interactionSurface.theSourceIsTemporarilyUnavailableAndThe");
      case "interaction.idempotency_conflict": return t("chat.interactionSurface.theOriginalOperationIntentionIsInconsistentWith");
      case "interaction.forbidden": return t("chat.interactionSurface.theCurrentAccountDoesNotHaveThe");
    }
  }
  return t("chat.interactionSurface.theSubmissionResultIsTemporarilyUncertainYou");
}

/** 结构化事项与原聊天隔离；所有按钮只对最新授权且 fresh 的 item 开放。 */
export function InteractionSurface({ workspaceId, userId, visible, target, selectedId, onSelectedIdChange, drafts, onDraftsChange, onItemContextChange, onClose }: {
  workspaceId: string; userId: string; visible: boolean; target: AssistantTarget | null;
  selectedId: string; onSelectedIdChange: (id: string) => void;
  drafts: Record<string, string>; onDraftsChange: (drafts: Record<string, string>) => void;
  onItemContextChange?: (item: InteractionItem | null) => void;
  onClose: () => void;
}) {
  const { locale, t } = useI18n();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [cursor, setCursor] = useState("");
  const [items, setItems] = useState<InteractionItem[]>([]);
  const [pending, setPending] = useState<PendingIntent | null>(() => readPending(userId, workspaceId));
  const [receipt, setReceipt] = useState<InteractionReceipt | null>(null);
  const [reasonAction, setReasonAction] = useState<InteractionItem["actions"][number] | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<ChatFeedback>("");
  const submittingRef = useRef(false);
  const taskId = target?.kind === "task" ? target.id : undefined;
  const itemId = target?.kind === "item" ? target.id : selectedId;
  const scope = ["interaction", userId, workspaceId] as const;

  useEffect(() => { setCursor(""); setItems([]); setReceipt(null); setSubmitError(""); }, [target?.kind, target?.id, workspaceId, userId]);
  useEffect(() => {
    const onSettled = (event: Event) => {
      const detail = (event as CustomEvent).detail;
      if (detail?.userId === userId && detail.workspaceId === workspaceId) {
        setPending(value => value?.key === detail.key ? null : value);
      }
    };
    window.addEventListener("fusion:interaction-intent-settled", onSettled);
    return () => window.removeEventListener("fusion:interaction-intent-settled", onSettled);
  }, [userId, workspaceId]);
  const list = useQuery({ queryKey: [...scope, "items", taskId ?? "all", cursor], queryFn: ({ signal }) => listInteractionItems(workspaceId, { cursor, limit: 30, taskId }, signal), enabled: visible && target?.kind !== "item", retry: false, refetchInterval: adaptivePollInterval({ baseMs: 10_000, maxMs: 60_000, when: () => visible }) });
  useEffect(() => {
    if (!list.data) return;
    setItems(previous => cursor ? [...previous.filter(item => !list.data!.items.some(next => next.itemId === item.itemId)), ...list.data.items] : list.data.items);
  }, [list.data, cursor]);
  const item = useQuery({ queryKey: [...scope, "item", itemId], queryFn: ({ signal }) => getInteractionItem(workspaceId, itemId, signal), enabled: visible && !!itemId, retry: false, refetchOnMount: "always", staleTime: 0, refetchInterval: adaptivePollInterval({ baseMs: 10_000, maxMs: 60_000, when: () => visible }) });
  const current = item.isFetchedAfterMount && !isResourceAccessError(item.error) && item.data?.itemId === itemId && item.data?.workspaceId === workspaceId ? item.data : undefined;
  useEffect(() => { onItemContextChange?.(current ?? null); }, [current, onItemContextChange]);
  const expires = expiryTime(current?.expiresAt);
  useExpiryRefresh(expires);
  const expired = expires <= Date.now();
  const reasonKey = current ? `${current.itemId}:${current.requestVersion}` : "";
  const reason = drafts[reasonKey] ?? "";
  useEffect(() => { setReasonAction(null); }, [current?.itemId, current?.requestVersion]);
  const pendingForCurrent = current && pending?.itemId === current.itemId && pending.requestVersion === current.requestVersion ? pending : null;
  const receiptForCurrent = current && receipt?.itemId === current.itemId && receipt.requestVersion === current.requestVersion ? receipt : null;
  const operation = useQuery({
    queryKey: [...scope, "operation", pending?.key, pending?.operationId],
    queryFn: ({ signal }) => pending!.operationId ? getInteractionOperation(workspaceId, pending!.operationId, signal) : lookupInteractionOperation(workspaceId, pending!.key, signal),
    enabled: visible && !!pending && !submitting,
    retry: false,
    refetchInterval: query => query.state.data?.state === "confirmed" || query.state.data?.state === "rejected" ? false : Math.min(Math.max(query.state.data?.nextPollAfterMs ?? 2_000, 2_000), 10_000),
  });
  useEffect(() => {
    const next = operation.data;
    if (!next || !pending || next.itemId !== pending.itemId || next.requestVersion !== pending.requestVersion) return;
    setReceipt(next);
    if (next.operationId !== pending.operationId && next.state !== "confirmed" && next.state !== "rejected") {
      const accepted = { ...pending, operationId: next.operationId };
      updateIntent(userId, pending, accepted);
      setPending(accepted);
    }
    if (next.state === "confirmed" || next.state === "rejected") {
      updateIntent(userId, pending, null);
      setPending(null);
      void queryClient.invalidateQueries({ queryKey: [...scope, "item", next.itemId] });
      void queryClient.invalidateQueries({ queryKey: [...scope, "items"] });
      void queryClient.invalidateQueries({ queryKey: ["tasks", workspaceId] });
      window.dispatchEvent(new CustomEvent("fusion:interaction-settled", { detail: { workspaceId, userId, itemId: next.itemId, ...(current?.itemId === next.itemId && current.sourceKind === "task_completion_approval" ? { taskId: current.sourceRef.resourceId } : {}) } }));
    }
  }, [operation.data, pending, queryClient, userId, workspaceId, current?.itemId, current?.sourceKind, current?.sourceRef.resourceId]);

  async function submit(action: InteractionItem["actions"][number]) {
    if (!current || expires <= Date.now() || submittingRef.current || item.isError || item.isFetching || current.freshness !== "fresh" || current.state !== "pending") return;
    if (action.requiresReason && !reason.trim()) return;
    if (pending && !pendingForCurrent) { setSubmitError({ render: (currentT) => currentT("chat.interactionSurface.thereIsOneOperationThatHasNot") }); return; }
    if (pendingForCurrent && pendingForCurrent.actionId !== action.actionId) { setSubmitError({ render: (currentT) => currentT("chat.interactionSurface.pleaseCheckTheOriginalOperationResultsBefore") }); return; }
    const intent = pendingForCurrent ?? { workspaceId, itemId: current.itemId, requestVersion: current.requestVersion, actionId: action.actionId, key: createRequestId() };
    submittingRef.current = true;
    setSubmitting(true); setSubmitError(""); setPending(intent);
    savePending(userId, workspaceId, intent);
    window.dispatchEvent(new CustomEvent("fusion:interaction-submitted", { detail: { workspaceId, userId, itemId: current.itemId } }));
    try {
      const result = await submitInteractionAction({ workspaceId, itemId: current.itemId, expectedRequestVersion: current.requestVersion, actionId: action.actionId, inputs: action.requiresReason ? { reason: reason.trim() } : {} }, intent.key);
      setReceipt(result);
      const next = result.state === "confirmed" || result.state === "rejected" ? null : { ...intent, operationId: result.operationId };
      updateIntent(userId, intent, next);
      setPending(next);
      setReasonAction(null);
      if (!next) {
        void item.refetch();
        void queryClient.invalidateQueries({ queryKey: [...scope, "items"] });
        void queryClient.invalidateQueries({ queryKey: ["tasks", workspaceId] });
        if (current.sourceKind === "task_completion_approval") window.dispatchEvent(new CustomEvent("fusion:interaction-settled", { detail: { workspaceId, userId, taskId: current.sourceRef.resourceId, itemId: current.itemId } }));
      }
    } catch (error) {
      setSubmitError({ render: (currentT) => errorMessage(error, currentT) });
      // 只有本次首次提交得到明确的前置拒绝，才可丢弃刚生成的 key；
      // 原 key 曾经结果不明时，后续 4xx 也不能反推旧请求未被受理。
      if (!pendingForCurrent && error instanceof ApiClientError && ["interaction.version_conflict", "interaction.already_resolved", "interaction.invalid_input"].includes(error.code)) {
        updateIntent(userId, intent, null);
        setPending(null);
        void item.refetch();
      }
    }
    finally { submittingRef.current = false; setSubmitting(false); }
  }

  const canAct = !expired && !!current && current.state === "pending" && current.freshness === "fresh" && !item.isFetching && !item.isError && !submitting &&
    (!pending || (!!pendingForCurrent && !pendingForCurrent.operationId && !receiptForCurrent));
  const taskPath = current?.sourceKind === "task_completion_approval" && current.sourceRef.resourceId
    ? `/w/${encodeURIComponent(workspaceId)}/tasks/${encodeURIComponent(current.sourceRef.resourceId)}` : "";
  const evidenceQuery = current ? new URLSearchParams({ stage: current.sourceRef.workNodeId, interactionItem: current.itemId, interactionVersion: current.requestVersion, interactionEvidence: current.evidence.path }) : null;
  return <section className="flex min-h-0 flex-1 flex-col" aria-label={t("chat.interactionSurface.assistantItems")}>
    {itemId ? <div className="flex items-center gap-2 border-b border-border px-4 py-2"><Button variant="ghost" size="sm" onClick={() => onSelectedIdChange("")} disabled={target?.kind === "item"}><ArrowLeft size={14}/>{t("chat.interactionSurface.pendingItems")}</Button><span className="min-w-0 truncate font-mono text-2xs text-muted-foreground">{itemId}</span></div> : null}
    <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
      {!itemId && <>
        {pending && <Button variant="outline" size="sm" className="mb-3 w-full justify-start" onClick={() => onSelectedIdChange(pending.itemId)}>{t("chat.interactionSurface.checkThePreviousOperation")}</Button>}
        {taskId && <p className="mb-2 text-xs text-muted-foreground">{t("chat.interactionSurface.currentTask")}<code>{taskId}</code></p>}
        {list.isPending && <p role="status" className="py-6 text-sm text-muted-foreground">{t("chat.interactionSurface.loadingPendingItems")}</p>}
        {list.isError && <p role="alert" className="py-5 text-sm">{t("chat.interactionSurface.unableToLoadItems")}<Button variant="ghost" size="sm" onClick={() => void list.refetch()}>{t("chat.interactionSurface.retry")}</Button></p>}
        {list.data && <><p className="mb-3 text-xs text-muted-foreground">{list.data.count === null ? t("chat.interactionSurface.loadedItemsTotalCountUnknown", { value1: items.length , count: items.length }) : t("chat.interactionSurface.itemsInTotal", { value1: list.data.count , count: list.data.count })} {list.data.coverage !== "complete" && t("chat.interactionSurface.incompleteSourceCoverage")}</p>
          {!items.length && <p className="py-6 text-sm text-muted-foreground">{t("chat.interactionSurface.thereAreCurrentlyNoItemsToView")}</p>}
          <ul className="divide-y divide-border">{items.map(row => <li key={row.itemId}><Button variant="ghost" className="h-auto w-full justify-start rounded-none px-1 py-3 text-left whitespace-normal" onClick={() => onSelectedIdChange(row.itemId)}><span className="grid min-w-0 gap-1"><strong className="text-sm">{row.title}</strong><span className="text-xs text-muted-foreground">{row.state === "pending" ? t("chat.interactionSurface.pending") : row.state === "resolved" ? t("chat.interactionSurface.processed") : t("chat.interactionSurface.expired")} · {row.freshness === "stale" ? t("chat.interactionSurface.sourceToBeRefreshed") : new Date(row.requestedAt).toLocaleString(locale)}</span></span></Button></li>)}</ul>
          {list.data.nextCursor && <Button variant="outline" size="sm" className="mt-3" onClick={() => setCursor(list.data!.nextCursor!)}>{t("chat.interactionSurface.loadMore")}</Button>}
        </>}
      </>}
      {itemId && <>
        {(item.isPending || (!item.isFetchedAfterMount && item.isFetching)) && <p role="status" className="py-6 text-sm">{t("chat.interactionSurface.checkingItem")}</p>}
        {item.isError && <p role="alert" className="py-5 text-sm">{t("chat.interactionSurface.theItemIsInaccessibleOrFailedTo")}<Button variant="ghost" size="sm" onClick={() => void item.refetch()}>{t("chat.interactionSurface.retry")}</Button></p>}
        {current && <div className="grid min-w-0 gap-4">
          <div className="min-w-0 border-b border-border pb-3"><h2 className="break-words text-sm font-semibold">{current.title}</h2><p className="mt-1 break-all text-xs text-muted-foreground">{t("chat.interactionSurface.requestVersion", { value1: current.state === "pending" ? t("chat.interactionSurface.pending") : current.state === "resolved" ? t("chat.interactionSurface.reviewHistory") : t("chat.interactionSurface.expired") })}<code className="break-all">{current.requestVersion}</code></p>{current.state === "resolved" && <p className="mt-2 text-xs font-medium">{decisionLabel(current.domainOutcome, t)}</p>}{current.freshness === "stale" && <p role="status" className="mt-2 text-xs text-warning">{t("chat.interactionSurface.theSourceInformationHasExpiredAndThe")}</p>}</div>
          <section aria-label={t("chat.interactionSurface.reviewBasis")} className="grid min-w-0 gap-2 text-xs"><h3 className="font-semibold">{t("chat.interactionSurface.reviewBasis")}</h3><p>{current.evidence.name || t("chat.interactionSurface.noArtifactNameProvided")}</p><p className="break-all text-muted-foreground">{current.evidence.path || t("chat.interactionSurface.noArtifactPathProvided")}</p><p className="break-all font-mono text-muted-foreground">{current.evidence.digest || t("chat.interactionSurface.noSummaryProvided")}</p><p className="text-muted-foreground">{t("chat.interactionSurface.automaticVerificationInformationIsNotProvidedPlease")}</p>{taskPath && <Button variant="outline" size="sm" className="w-fit" onClick={() => { navigate(`${taskPath}?${evidenceQuery}`); onClose(); }}><ExternalLink size={13}/>{t("chat.interactionSurface.viewFullEvidence")}</Button>}</section>
          {current.state === "pending" && <div className="flex flex-wrap gap-2">{current.actions.map(action => <Button key={action.actionId} variant={action.actionId === "reject" ? "destructive" : action.actionId === "approve" ? "default" : "outline"} size="sm" disabled={!canAct || (!!pendingForCurrent && pendingForCurrent.actionId !== action.actionId)} onClick={() => action.requiresReason ? setReasonAction(action) : void submit(action)}>{action.label}</Button>)}</div>}
          {(receiptForCurrent || pendingForCurrent) && <div role="status" className="grid gap-1 border-t border-border pt-3 text-xs"><strong>{t("chat.interactionSurface.operationReceipt")}</strong>{receiptForCurrent ? <p>{receiptMessage(receiptForCurrent, t)}</p> : operation.isError ? <p>{t("chat.interactionSurface.receiptQueryFailedPleaseTryAgain")}</p> : <p>{pendingForCurrent?.operationId ? t("chat.interactionSurface.checkingOperationResults") : t("chat.interactionSurface.acceptanceHasNotBeenObservedYetKeep")}</p>}{receiptForCurrent?.operationId && <code className="break-all text-muted-foreground">{receiptForCurrent.operationId}</code>}{operation.isError && <Button variant="ghost" size="sm" className="w-fit" onClick={() => void operation.refetch()}><RefreshCw size={13}/>{t("chat.interactionSurface.recheck")}</Button>}</div>}
          {submitError && <p role="alert" className="text-xs text-destructive">{renderChatFeedback(t, submitError)}</p>}
        </div>}
      </>}
    </div>
    <Dialog open={!!current && !expired && !!reasonAction} title={t("chat.interactionSurface.message", { value1: reasonAction?.label ?? t("chat.interactionSurface.process"), value2: current?.title ?? t("chat.interactionSurface.items") })} onClose={() => setReasonAction(null)} busy={submitting} closeDisabled={submitting} layer="nested" footer={<><Button variant="outline" disabled={submitting} onClick={() => setReasonAction(null)}>{t("chat.interactionSurface.cancel")}</Button><Button disabled={submitting || !reason.trim() || !canAct} onClick={() => reasonAction && void submit(reasonAction)}>{submitting ? t("chat.interactionSurface.submitting") : t("chat.interactionSurface.confirmSubmission")}</Button></>}><label className="grid gap-2 text-sm"><span>{t("chat.interactionSurface.reasonRequired")}</span><Textarea aria-label={t("chat.interactionSurface.processingReason")} value={reason} onChange={event => onDraftsChange({ ...drafts, [reasonKey]: event.target.value })} disabled={submitting} /></label>{submitError && <p role="alert" className="mt-3 text-xs text-destructive">{renderChatFeedback(t, submitError)}</p>}</Dialog>
  </section>;
}
