import { ChevronRight } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { TabsContent } from "../../components/ui/tabs";
import { useI18n } from "../../components/use-i18n";
import { knowledgeSyncState } from "../../components/knowledge-document-status";
import { KnowledgeError, KnowledgeLoading } from "../../components/knowledge-workspace-controls";
import { fallbackTranslator, type Translator } from "../../lib/i18n";
import { knowledgeDate, knowledgeError, knowledgeFolderPath } from "../../lib/knowledge-navigation";
import type { KnowledgeDocumentSummary } from "../../lib/types";

export const knowledgeIndexLabels = (t: Translator = fallbackTranslator) => ({
  ready: t("knowledge.knowledgeBasePage.searchable"),
  pending: t("knowledge.knowledgeBasePage.queuing"),
  processing: t("knowledge.knowledgeBasePage.processing"),
  failed: t("knowledge.knowledgeBasePage.indexFailed"),
  unknown: t("knowledge.knowledgeBasePage.statusAwaitingConfirmation"),
  unpublished: t("knowledge.knowledgeBasePage.unpublished"),
});

export interface KnowledgeOverviewProgress {
  total: number;
  ready: number;
  pending: number;
  processing: number;
  failed: number;
  unknown: number;
  unpublished: number;
  checkedAt?: string;
}

interface KnowledgeOverviewTabProps {
  progress?: KnowledgeOverviewProgress;
  indexPending: boolean;
  indexError: unknown;
  indexRefetchError: boolean;
  documentsPending: boolean;
  documentsError: unknown;
  hasDocumentsData: boolean;
  entries: KnowledgeDocumentSummary[];
  metrics: readonly (readonly [string, number, string])[];
  pendingEntries: KnowledgeDocumentSummary[];
  hasIndexing: boolean;
  hasHiddenIssues: boolean;
  onUpdateParams: (values: Record<string, string | undefined>) => void;
  onOpenDocument: (id: string) => void;
}

export function KnowledgeOverviewTab({
  progress,
  indexPending,
  indexError,
  indexRefetchError,
  documentsPending,
  documentsError,
  hasDocumentsData,
  entries,
  metrics,
  pendingEntries,
  hasIndexing,
  hasHiddenIssues,
  onUpdateParams,
  onOpenDocument,
}: KnowledgeOverviewTabProps) {
  const { t, formatDateTime } = useI18n();
  const labels = knowledgeIndexLabels(t);

  return (
    <TabsContent value="overview" className="@container/overview min-w-0 py-5">
      <h2 className="text-sm font-semibold">{t("knowledge.knowledgeBasePage.contentAndIndex")}</h2>
      {!progress && (indexPending || (!indexError && documentsPending)) ? (
        <KnowledgeLoading label={t("knowledge.knowledgeBasePage.loadingDocumentStatistics")} />
      ) : !progress && (Boolean(indexError) || (Boolean(documentsError) && !hasDocumentsData)) ? (
        <KnowledgeError
          title={t("knowledge.knowledgeBasePage.unableToReadContentStatus")}
          detail={knowledgeError(indexError ?? documentsError, t)}
        />
      ) : (
        <>
          {indexRefetchError && progress && (
            <p role="alert" className="mt-3 text-xs text-destructive">
              {t("knowledge.knowledgeBasePage.indexProgressRefreshFailed")}
            </p>
          )}
          <div className="mt-3 grid grid-cols-2 gap-px border-y border-border bg-border @xl/overview:grid-cols-4">
            {metrics.map(([label, value, filter]) => (
              <Button
                key={label}
                aria-label={`${label} ${value}`}
                variant="ghost"
                className="group h-auto min-w-0 justify-between gap-3 rounded-none border-0 bg-background px-4 py-4 text-left"
                onClick={() => onUpdateParams({ tab: "documents", allFolders: "1", state: filter === "all" ? undefined : filter, folder: undefined, q: undefined, source: undefined })}
              >
                <span className="min-w-0">
                  <span className="block whitespace-normal text-xs text-muted-foreground">{label}</span>
                  <strong className="mt-2 block text-xl font-semibold text-foreground">{value}</strong>
                </span>
                <ChevronRight size={14} className="text-muted-foreground group-hover:text-foreground" aria-hidden="true" />
              </Button>
            ))}
          </div>
          {progress?.checkedAt && Number.isFinite(Date.parse(progress.checkedAt)) && (
            <p className="mt-3 text-xs text-muted-foreground">
              <time dateTime={progress.checkedAt}>
                {t("knowledge.knowledgeBasePage.indexProgressCheckedAt", { time: formatDateTime(progress.checkedAt) })}
              </time>
            </p>
          )}
          <div className="mt-6 grid min-w-0 grid-cols-1 gap-6 @2xl/overview:grid-cols-2 @2xl/overview:gap-8">
            <section className="min-w-0">
              <h3 className="mb-3 text-sm font-semibold">{t("knowledge.knowledgeBasePage.latestUpdates")}</h3>
              {documentsPending ? (
                <KnowledgeLoading label={t("knowledge.knowledgeBasePage.loadingRecentDocuments")} />
              ) : documentsError ? (
                <KnowledgeError title={t("knowledge.knowledgeBasePage.unableToReadRecentDocuments")} detail={knowledgeError(documentsError, t)} />
              ) : (
                [...entries]
                  .sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt))
                  .slice(0, 5)
                  .map((doc) => (
                    <div key={doc.id} className="border-b border-border">
                      <Button
                        variant="ghost"
                        className="h-auto w-full justify-between gap-3 rounded-none border-0 px-0 py-3 text-left"
                        onClick={() => onOpenDocument(doc.id)}
                      >
                        <span className="min-w-0 flex-1">
                          <span className="block truncate text-sm" title={doc.title}>{doc.title}</span>
                          <span className="mt-1 block truncate text-xs text-muted-foreground" title={knowledgeFolderPath(doc) || t("knowledge.knowledgeBasePage.rootDirectory")}>
                            {knowledgeFolderPath(doc) || t("knowledge.knowledgeBasePage.rootDirectory")}
                          </span>
                        </span>
                        <time dateTime={doc.updatedAt} className="shrink-0 text-xs tabular-nums text-muted-foreground">
                          {knowledgeDate(doc.updatedAt, t)}
                        </time>
                      </Button>
                    </div>
                  ))
              )}
              {!documentsPending && !documentsError && !entries.length && (
                <p className="text-xs text-muted-foreground">
                  {t("knowledge.knowledgeBasePage.thereIsNoDocumentYetCreateA")}
                </p>
              )}
            </section>
            <section className="min-w-0">
              <h3 className="mb-3 text-sm font-semibold">{t("knowledge.knowledgeBasePage.pending")}</h3>
              {pendingEntries.slice(0, 5).map((doc) => (
                <div key={doc.id} className="border-b border-border">
                  <Button
                    variant="ghost"
                    className="h-auto w-full justify-between gap-3 rounded-none border-0 px-0 py-3 text-left"
                    onClick={() => onOpenDocument(doc.id)}
                  >
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-sm" title={doc.title}>{doc.title}</span>
                      <span className="mt-1 block truncate text-xs text-muted-foreground" title={knowledgeFolderPath(doc) || t("knowledge.knowledgeBasePage.rootDirectory")}>
                        {knowledgeFolderPath(doc) || t("knowledge.knowledgeBasePage.rootDirectory")}
                      </span>
                    </span>
                    <Badge tone="muted" className="shrink-0">
                      {labels[knowledgeSyncState(doc)]}
                    </Badge>
                  </Button>
                </div>
              ))}
              {hasIndexing && (
                <p className="mt-3 text-xs leading-5 text-muted-foreground">
                  {t("knowledge.knowledgeBasePage.documentsAreBeingIndexed")}
                </p>
              )}
              {!pendingEntries.length && hasHiddenIssues && (
                <p className="text-xs text-muted-foreground">
                  {t("knowledge.knowledgeBasePage.indexIssuesNeedMaintainer")}
                </p>
              )}
              {!pendingEntries.length && !hasIndexing && !hasHiddenIssues && (progress || (!documentsPending && !documentsError)) && (
                <p className="text-xs text-muted-foreground">
                  {t("knowledge.knowledgeBasePage.thereAreCurrentlyNoPendingIndexingOr")}
                </p>
              )}
              <Button variant="link" className="mt-4 px-0" onClick={() => onUpdateParams({ tab: "quality" })}>
                {t("knowledge.knowledgeBasePage.checkQualityAndUsage")}<ChevronRight size={13} />
              </Button>
            </section>
          </div>
        </>
      )}
    </TabsContent>
  );
}
