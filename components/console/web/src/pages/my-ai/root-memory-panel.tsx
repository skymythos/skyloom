import { memorySourceHref } from "../../lib/memory-source";
import { CursorPagination, useCursorPagination } from "../../components/cursor-pagination";
import { MemoryEntryCard } from "../../components/memory-entry-card";
import { useI18n } from "../../components/use-i18n";
import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router-dom";
import { MemoryEntryActions, MemoryForgetDialog } from "../../components/memory-entry-actions";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { SelectControl } from "../../components/ui/select";
import {
  ResourceActionButton,
  ResourceActionLink,
} from "../../components/resource-actions";
import {
  listPersonalMemories,
  changePersonalMemoryState,
  removePersonalMemory,
} from "../../lib/http-api";
import type {
  PersonalMemory,
} from "../../lib/types";
import {
  colleagueFailure,
  type ColleagueScope,
} from "../../store/colleague-store";
import { MemoryEntryEditor, MemoryEntryHistory } from "./memory-entry-dialogs";

/** 个人通用记忆由原生 fusion_agent_memory 引擎管理，执行记录由员工召回页展示。 */
export function RootMemoryPanel({
  scope,
  embedded = false,
}: {
  scope: ColleagueScope;
  embedded?: boolean;
}) {
  return (
    <ScopedRootMemoryPanel
      key={`${scope.ownerId}:${scope.workspaceId}`}
      scope={scope}
      embedded={embedded}
    />
  );
}
function ScopedRootMemoryPanel({
  scope,
  embedded,
}: {
  scope: ColleagueScope;
  embedded: boolean;
}) {
  const { t, formatDateTime } = useI18n();
  const queryClient = useQueryClient();
  const queryKey = [
    "root-personal-memory",
    scope.ownerId,
    scope.workspaceId,
  ] as const;
  const [params] = useSearchParams();
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState("all");
  const [editing, setEditing] = useState<PersonalMemory | null>(null);
  const [history, setHistory] = useState<PersonalMemory | null>(null);
  const [deleting, setDeleting] = useState<PersonalMemory | null>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  const targetId = params.get("memoryId") ?? "";
  const paging = useCursorPagination(JSON.stringify([search,status,targetId]));
  const overview = useQuery({
    queryKey: [...queryKey, "entries", search, status, targetId, paging.cursor],
    queryFn: ({signal}) => listPersonalMemories({query: search, state: status as "all" | "enabled" | "disabled", id: targetId, cursor: paging.cursor, size: 20},signal),
    retry: false,
    gcTime: 0,
  });
  useEffect(
    () => () => {
      void queryClient.cancelQueries({
        queryKey: ["root-personal-memory", scope.ownerId, scope.workspaceId],
      });
      queryClient.removeQueries({
        queryKey: ["root-personal-memory", scope.ownerId, scope.workspaceId],
      });
    },
    [queryClient, scope.ownerId, scope.workspaceId],
  );
  function changed() {
    void queryClient.invalidateQueries({ queryKey });
    void queryClient.invalidateQueries({
      queryKey: ["about-me", scope.ownerId],
    });
    void queryClient.invalidateQueries({
      queryKey: ["personal-memory", "overview"],
    });
  }
  const change = useMutation({
    mutationFn: async ({
      memory,
      remove,
    }: {
      memory: PersonalMemory;
      remove?: boolean;
    }) => {
      if (remove) await removePersonalMemory(memory);
      else await changePersonalMemoryState(memory);
    },
    onSuccess: () => { changed(); setDeleting(null); },
  });
  const memories = overview.data?.items ?? [];
  const items = memories;
  return (
    <section
      aria-label={t("memory.rootMemoryPanel.personalUniversalMemory")}
      className="min-w-0 space-y-3"
    >
      {!embedded && <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 className="text-sm font-semibold">{t("memory.rootMemoryPanel.personalUniversalMemory")}</h2>
          <p className="mt-1 text-xs leading-5 text-muted-foreground">
            {t("memory.rootMemoryPanel.theLongTermAccountsAndExperiencesPreviously")}</p>
        </div>
      </header>}
      {(overview.isSuccess || search || status !== "all") && (
          <div className="flex items-center gap-3">
            <Input
              ref={searchRef}
              aria-label={t("memory.rootMemoryPanel.searchMyUniversalMemory")}
              placeholder={t("memory.rootMemoryPanel.searchTitleOrContent")}
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              className="max-w-96"
            />
            <SelectControl
              ariaLabel={t("memory.rootMemoryPanel.myMemoryStatus")}
              placeholder={t("memory.rootMemoryPanel.selectStatus")}
              value={status}
              onChange={setStatus}
              triggerClassName="w-40"
              options={[
                { value: "all", label: t("memory.rootMemoryPanel.allStatus") },
                { value: "enabled", label: t("memory.actions.active") },
                { value: "disabled", label: t("memory.actions.paused") },
              ]}
            />
          </div>
        )}
      {overview.isPending && (
        <p role="status" className="text-sm">
          {t("memory.rootMemoryPanel.loadingMyUniversalMemory")}</p>
      )}
      {overview.isError && (
        <MemoryReadError
          error={overview.error}
          retry={() => void overview.refetch()}
        />
      )}
      {overview.isSuccess && items.length === 0 && (
        <p className="py-3 text-sm text-muted-foreground">
          {targetId
            ? t("memory.rootMemoryPanel.thisEntryIsNotInMyCurrent")
            : memories.length
              ? t("memory.rootMemoryPanel.noMemoriesMatchTheFilter")
              : t("memory.rootMemoryPanel.thereIsCurrentlyNoUniversalMemoryIn")}
          {!targetId && (search || status !== "all") && <ResourceActionButton className="ml-2" onClick={() => { setSearch(""); setStatus("all"); }}>
            {t("skybot.settings.clearFilters")}
          </ResourceActionButton>}
        </p>
      )}
      {overview.isSuccess &&
        items.map((memory) => (
          <MemoryEntryCard
            id={memory.id}
            key={memory.id}
            title={memory.title}
            status={memory.enabled ? undefined : t("memory.actions.paused")}
            actions={<MemoryEntryActions
              title={memory.title}
              disabled={change.isPending}
              onEdit={() => setEditing(memory)}
              onForget={() => { change.reset(); setDeleting(memory); }}
              onHistory={() => setHistory(memory)}
              onToggle={() => change.mutate({ memory })}
              paused={!memory.enabled}
              source={<>
                {memorySourceHref(memory.source.workspaceId ?? scope.workspaceId, memory.source.uri) && <ResourceActionLink to={memorySourceHref(memory.source.workspaceId ?? scope.workspaceId, memory.source.uri)!}>{t("employee.employeeComponents.source_c63f79")}</ResourceActionLink>}
                <p className="break-words text-sm text-muted-foreground">{t("memory.rootMemoryPanel.sourceUpdatedOn", { value1: memory.source.label, value2: formatDateTime(memory.updatedAt) })}</p>
              </>}
            />}
          >
            <p className="mt-2 whitespace-pre-wrap break-words text-sm">{memory.content}</p>
          </MemoryEntryCard>
        ))}
      {deleting && <MemoryForgetDialog title={deleting.title} busy={change.isPending} error={change.isError ? colleagueFailure(change.error, t) : undefined} onClose={() => setDeleting(null)} onConfirm={() => change.mutate({ memory: deleting, remove: true })} fallbackFocusRef={searchRef} />}
      {change.isError && !deleting && (
        <p role="alert" className="text-sm text-destructive">
          {colleagueFailure(change.error, t)}
        </p>
      )}
      <CursorPagination page={paging.page} nextCursor={overview.data?.nextCursor} busy={overview.isFetching} onPrevious={paging.previous} onNext={() => paging.next(overview.data?.nextCursor ?? "")} />
      {editing && (
        <MemoryEntryEditor
          memory={editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            changed();
            setEditing(null);
          }}
        />
      )}
      {history && (
        <MemoryEntryHistory
          ownerId={scope.ownerId}
          memory={history}
          onClose={() => setHistory(null)}
          onRestored={() => {
            changed();
            setHistory(null);
          }}
        />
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
