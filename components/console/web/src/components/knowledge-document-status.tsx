import { fallbackTranslator, type Translator } from "../lib/i18n";
import { CircleCheck, CircleHelp, Clock3, LoaderCircle, RefreshCw, TriangleAlert } from "lucide-react";
import type { KnowledgeDocumentDetail, KnowledgeDocumentSummary } from "../lib/types";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

export function knowledgeSyncState(document: KnowledgeDocumentSummary, unavailable = false) {
  const evidence = document.indexing;
  if (unavailable) return "unknown";
  if (!evidence) return (document.currentRevisionId || document.publishedRevisionId) ? "unknown" : "unpublished";
  if (evidence.status === "ready" && (!evidence.currentRevision || evidence.revisionId !== (document.currentRevisionId || document.publishedRevisionId) || !evidence.checkedAt || !Number.isFinite(Date.parse(evidence.checkedAt)))) return "unknown";
  if (evidence.status === "unknown" && !evidence.revisionId && !(document.currentRevisionId || document.publishedRevisionId)) return "unpublished";
  return evidence.status;
}

export function knowledgeIndexFailureMessage(reason?: string, t: Translator = fallbackTranslator) {
  const messages: Record<string, string> = {
    model_authentication_failed: t("knowledge.knowledgeDocumentStatus.indexServiceAuthenticationFailed"),
    model_rate_limited: t("knowledge.knowledgeDocumentStatus.indexServiceRateLimited"),
    model_timeout: t("knowledge.knowledgeDocumentStatus.indexServiceTimedOut"),
    embedding_dimension_mismatch: t("knowledge.knowledgeDocumentStatus.indexConfigurationNeedsAdmin"),
    index_evidence_missing: t("knowledge.knowledgeDocumentStatus.missingChunkedIndexEvidencePleaseResyncThe"),
    index_status_unavailable: t("knowledge.knowledgeDocumentStatus.theIndexStatusCannotBeReadAt"),
  };
  return messages[reason ?? ""] ?? reason;
}

export function KnowledgeDocumentSyncStatus({ document, refreshing, unavailable, retrying = false, onRefresh, onRetryIndex = () => {} }: { document: KnowledgeDocumentDetail; refreshing: boolean; unavailable: boolean; retrying?: boolean; onRefresh: () => void; onRetryIndex?: () => void }) {
  const { t, formatDateTime } = useI18n();
  if (document.kind === "attachment") return null;
  const state = knowledgeSyncState(document, unavailable);
  const evidence = document.indexing;
  const labels = { unknown: "knowledge.syncUnknown", unpublished: "knowledge.syncUnpublished", pending: "knowledge.syncPending", processing: "knowledge.syncProcessing", ready: "knowledge.syncReady", failed: "knowledge.syncFailed" } as const;
  const Icon = state === "ready" ? CircleCheck : state === "failed" ? TriangleAlert : state === "processing" ? LoaderCircle : state === "pending" ? Clock3 : CircleHelp;
  const recoveryAction = document.canManage && evidence?.revisionId && (state === "failed" || state === "unknown" || state === "ready")
    ? state === "ready" ? "resync" : "retry"
    : null;
  return <section aria-label={t("knowledge.syncLabel")} className="border-b border-border bg-muted/20 py-3 px-[clamp(1.5rem,5vw,4.5rem)]">
    <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
      <div className="flex min-w-0 flex-wrap items-center gap-2 text-xs"><span className="font-medium">{t("knowledgeAdmin.indexStatus")}</span><Badge><Icon aria-hidden="true" className={state === "processing" ? "motion-safe:animate-spin" : undefined} size={13} /><span role="status">{t(labels[state])}</span></Badge></div>
      <div className="flex flex-wrap items-center gap-1">
        {recoveryAction && <Button variant={recoveryAction === "retry" ? "default" : "outline"} size="sm" onClick={onRetryIndex} disabled={retrying} aria-label={t(recoveryAction === "retry" ? "knowledge.indexRetry" : "knowledge.indexResync")}><RefreshCw size={13} className={retrying ? "motion-safe:animate-spin" : undefined} />{t(retrying ? "knowledge.indexResyncing" : recoveryAction === "retry" ? "knowledge.indexRetry" : "knowledge.indexResync")}</Button>}
        <Button variant="ghost" size="sm" onClick={onRefresh} disabled={refreshing || retrying} aria-label={t("knowledge.syncRefresh")}><RefreshCw size={13} className={refreshing ? "motion-safe:animate-spin" : undefined} />{t(refreshing ? "knowledge.syncRefreshing" : "knowledge.syncRefresh")}</Button>
      </div>
    </div>
    <div className="mt-1.5 grid min-w-0 gap-1 text-xs leading-relaxed text-muted-foreground">
      {unavailable ? <p>{t("knowledge.syncRefreshFailed")}</p> : state === "unknown" ? <p>{t("knowledge.syncUnknownHelp")}</p> : state === "ready" ? <p>{t("knowledge.syncReadyHelp")}</p> : state === "failed" ? <p className="break-words text-destructive">{knowledgeIndexFailureMessage(evidence?.failureReason, t) || t("knowledge.syncFailedHelp")}</p> : null}
      {evidence?.revisionId && <div className="flex min-w-0 flex-wrap gap-x-3 gap-y-1"><span className="min-w-0 break-all">{t("knowledge.syncRevision")} <code title={evidence.revisionId}>{evidence.revisionId.slice(0, 12)}</code></span>{evidence.checkedAt && Number.isFinite(Date.parse(evidence.checkedAt)) && <time dateTime={evidence.checkedAt}>{t("knowledge.syncCheckedAt", { time: formatDateTime(evidence.checkedAt) })}</time>}</div>}
    </div>
  </section>;
}
