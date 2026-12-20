import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { History, RefreshCw } from "lucide-react";
import { useI18n } from "../../components/use-i18n";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Dialog } from "../../components/ui/dialog";
import { Disclosure } from "../../components/ui/disclosure";
import { ResourceActionButton, ResourceActionLink, ResourceActions } from "../../components/resource-actions";
import { listPersonalMemoryRecalls } from "../../lib/http-api";
import type { PersonalMemoryRecallEvent } from "../../lib/types";
import { colleagueFailure, type ColleagueScope } from "../../store/colleague-store";
import { dedupePersonalRecallEvents, type CleanedPersonalRecallEvent } from "./recall-query-clean";

export function PersonalRecallPanel({scope}: {scope: ColleagueScope}) {
  const query = useQuery({queryKey: ["root-personal-memory", scope.ownerId, scope.workspaceId, "recalls"], queryFn: () => listPersonalMemoryRecalls(100), retry: false, gcTime: 0});
  return <RecallRecords events={query.data ?? []} loading={query.isPending} error={query.error} onRefresh={() => void query.refetch()} embedded workspaceId={scope.workspaceId} />;
}
function RecallRecords({
  events,
  loading,
  error,
  onRefresh,
  embedded,
  workspaceId,
}: {
  events: PersonalMemoryRecallEvent[];
  loading: boolean;
  error?: unknown;
  onRefresh: () => void;
  embedded: boolean;
  workspaceId: string;
}) {
  const { t, formatDateTime } = useI18n();
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(1);
  const [snapshotModal, setSnapshotModal] = useState<{
    event: CleanedPersonalRecallEvent;
    entry: CleanedPersonalRecallEvent["selected"][number];
  } | null>(null);
  const contextRecallFallback = t("memory.rootMemoryPanel.contextRecall");
  const cleanedEvents = useMemo(
    () => dedupePersonalRecallEvents(events, contextRecallFallback),
    [events, contextRecallFallback],
  );
  const needle = search.trim().toLocaleLowerCase();
  const filtered = cleanedEvents.filter((event) =>
    `${event.cleanQuery}\n${event.selected.map((entry) => entry.title).join("\n")}`
      .toLocaleLowerCase()
      .includes(needle),
  );
  const currentPage = Math.min(
    page,
    Math.max(1, Math.ceil(filtered.length / 10)),
  );
  return (
    <section aria-label={t("memory.rootMemoryPanel.personalMemoryRecallRecord")} className="space-y-3 pt-3">
      {!embedded && (
        <header className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0">
            <h2 className="text-sm font-semibold">{t("memory.rootMemoryPanel.personalMemoryRecallRecord")}</h2>
            <p className="mt-1 text-xs leading-5 text-muted-foreground">
              {t("memory.rootMemoryPanel.theLast100PersonalMemoryLogsShows")}</p>
          </div>
          <ResourceActionButton onClick={onRefresh} disabled={loading}>
            <RefreshCw size={14} />
            {t("memory.rootMemoryPanel.refreshRecord")}</ResourceActionButton>
        </header>
      )}
      <Input
        aria-label={t("memory.rootMemoryPanel.searchRecallRecords")}
        placeholder={t("memory.rootMemoryPanel.searchWorkContentOrMemoryTitles")}
        value={search}
        onChange={(event) => {
          setSearch(event.target.value);
          setPage(1);
        }}
        className="max-w-96"
      />
      {loading ? (
        <p role="status">{t("memory.rootMemoryPanel.loadingRecallRecords")}</p>
      ) : error ? (
        <MemoryReadError error={error} retry={onRefresh} />
      ) : (
        <>
          {filtered.length === 0 && (
            <p className="py-6 text-sm text-muted-foreground">
              {cleanedEvents.length
                ? t("memory.rootMemoryPanel.thereAreNoRecallRecordsThatMatch")
                : t("memory.rootMemoryPanel.thereIsNoRecordOfPersonalMemory")}
            </p>
          )}
          {filtered
            .slice((currentPage - 1) * 10, currentPage * 10)
            .map((event) => (
              <article
                key={event.id}
                className="min-w-0 space-y-2 border-b border-border py-3"
              >
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <h3 className="min-w-0 flex-1 break-words text-sm font-semibold">
                    {event.cleanQuery}
                  </h3>
                  <div className="flex flex-wrap items-center gap-2">
                    {event.hasPageContext && (
                      <Badge tone="info">
                        {event.pageTitle
                          ? t("employeeRecall.pageContextBadge", { page: event.pageTitle })
                          : t("employeeRecall.pageContextAttached")}
                      </Badge>
                    )}
                    {event.scopeEntries.length > 1 && (
                      <Badge tone="muted">
                        {t("memory.recallClean.scopeMerged", {
                          scopes: event.scopeEntries
                            .map((item) =>
                              t(
                                item.scope === "task"
                                  ? "memory.recallClean.scopeTask"
                                  : item.scope === "conversation"
                                    ? "memory.recallClean.scopeConversation"
                                    : "memory.recallClean.scopePersonal",
                              ),
                            )
                            .join(" + "),
                        })}
                      </Badge>
                    )}
                    <time className="text-xs text-muted-foreground">
                      {formatDateTime(event.createdAt)}
                    </time>
                  </div>
                </div>
                <p className="break-all text-xs text-muted-foreground">
                  {t("memory.rootMemoryPanel.select", { value1: event.scope === "task"
                    ? t("memory.rootMemoryPanel.task")
                    : event.scope === "conversation"
                      ? t("memory.rootMemoryPanel.session")
                      : t("memory.rootMemoryPanel.personalMemory"), value2: event.scopeId ? ` · ${event.scopeId}` : "", value3: " ", value4: event.selected.length })}</p>
                <Disclosure title={t("memory.rootMemoryPanel.viewTheSelectedMemoryAndRecallBasis")}>
                  {event.selected.length === 0 && (
                    <p className="text-sm text-muted-foreground">
                      {t("memory.rootMemoryPanel.noMemoryEntryIsSelectedThisTime")}</p>
                  )}
                  {event.selected.map((entry) => (
                    <div
                      key={`${entry.id}:${entry.revision}`}
                      data-slot="recalled-entry"
                      className="min-w-0 space-y-1 border-b border-border py-2.5 text-left last:border-0"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <h4 data-slot="recalled-entry-title" className="min-w-0 break-words text-sm font-semibold">
                          {entry.title} · {t("recallGraph.revision", {revision: String(entry.revision)})}
                        </h4>
                        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            onClick={() => setSnapshotModal({ event, entry })}
                          >
                            {t("memory.recallClean.viewSnapshot")}
                          </Button>
                          <ResourceActionLink
                            to={`/w/${encodeURIComponent(workspaceId)}/my-ai?section=skybot&tab=memory&memoryId=${encodeURIComponent(entry.id)}`}
                          >
                            {t("memory.recallClean.viewCurrent")}
                          </ResourceActionLink>
                        </div>
                      </div>
                      <p className="break-words text-xs text-muted-foreground">
                        {entry.reason || t("memory.rootMemoryPanel.theLogDoesNotProvideAReason")}
                      </p>
                      {entry.content && (
                        <p data-slot="recalled-entry-content" className="line-clamp-2 whitespace-pre-wrap break-words text-sm text-muted-foreground">
                          {entry.content}
                        </p>
                      )}
                    </div>
                  ))}
                  <p className="mt-2 text-xs text-muted-foreground">
                    {t("memory.rootMemoryPanel.thisIsTheRecallRecordAtThat")}</p>
                </Disclosure>
              </article>
            ))}
          {filtered.length > 10 && (
            <footer className="flex items-center justify-between gap-3 text-xs text-muted-foreground">
              <span>
                {t("memory.rootMemoryPanel.pageReadItemsThisTime", { value1: currentPage, value2: filtered.length , count: filtered.length })}</span>
              <ResourceActions>
                <ResourceActionButton
                  disabled={currentPage === 1}
                  onClick={() => setPage(currentPage - 1)}
                >
                  {t("memory.rootMemoryPanel.previousPage")}</ResourceActionButton>
                <ResourceActionButton
                  disabled={currentPage * 10 >= filtered.length}
                  onClick={() => setPage(currentPage + 1)}
                >
                  {t("memory.rootMemoryPanel.nextPage")}</ResourceActionButton>
              </ResourceActions>
            </footer>
          )}
        </>
      )}
      {snapshotModal && (
        <Dialog
          open
          title={t("memory.recallClean.snapshotDialogTitle")}
          onClose={() => setSnapshotModal(null)}
          footer={
            <div className="flex flex-wrap items-center justify-end gap-2">
              <ResourceActionLink
                to={`/w/${encodeURIComponent(workspaceId)}/my-ai?section=skybot&tab=memory&memoryId=${encodeURIComponent(snapshotModal.entry.id)}`}
                onClick={() => setSnapshotModal(null)}
              >
                {t("memory.recallClean.viewCurrent")}
              </ResourceActionLink>
              <Button type="button" variant="outline" onClick={() => setSnapshotModal(null)}>
                {t("memory.recallClean.closeSnapshot")}
              </Button>
            </div>
          }
        >
          <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h3 className="min-w-0 break-words text-sm font-semibold">
                {snapshotModal.entry.title} · {t("recallGraph.revision", {revision: String(snapshotModal.entry.revision)})}
              </h3>
            </div>
            <div>
              <h4 className="mb-1 text-xs font-semibold">{t("memory.recallClean.snapshotDialogQuestion")}</h4>
              <p className="break-words text-sm">{snapshotModal.event.cleanQuery}</p>
            </div>
            <div>
              <h4 className="mb-1 text-xs font-semibold">{t("memory.recallClean.snapshotDialogReason")}</h4>
              <p className="break-words text-sm text-muted-foreground">
                {snapshotModal.entry.reason || t("memory.rootMemoryPanel.theLogDoesNotProvideAReason")}
              </p>
            </div>
            {snapshotModal.entry.content && (
              <div>
                <h4 className="mb-1 text-xs font-semibold">{t("memory.recallClean.snapshotDialogContent")}</h4>
                <p className="whitespace-pre-wrap break-words rounded-lg border border-border bg-muted/30 p-3 text-sm leading-6">
                  {snapshotModal.entry.content}
                </p>
              </div>
            )}
          </div>
        </Dialog>
      )}
    </section>
  );
}
function MemoryReadError({
  error,
  retry,
}: {
  error: unknown;
  retry: () => void;
}) {
  const { t } = useI18n();
  return (
    <div className="flex items-center gap-3">
      <p role="alert" className="text-sm text-destructive">
        {colleagueFailure(error, t)}
      </p>
      <Button variant="outline" size="sm" onClick={retry}>
        {t("memory.rootMemoryPanel.retryLoading")}</Button>
    </div>
  );
}
