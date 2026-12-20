import { lazy, Suspense, useCallback, useMemo, useRef, useState } from "react";
import { useLocation, useParams } from "react-router-dom";
import {
  archiveQuickChatConversation,
  archivedQuickChatsQueryKey,
  listArchivedQuickChats,
  type ArchivedQuickChatsPage,
} from "../api/chat-conversation-archive";
import { listChatProjects, purgeChatProject, updateChatProject, type ChatProject } from "../api/chat-projects";
import { isChatAgentServerUnavailable } from "../lib/agent-conversation-availability";
import { chatLocationHref, readChatLocation } from "../lib/chat-location";
import { executionEnvironmentKey } from "../lib/execution-environment";
import { deleteChatConversation } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { formatTranslatedError } from "../lib/i18n-errors";
import { createRequestId } from "../lib/request-id";
import { sidebarAccessDenied } from "../lib/sidebar-thread-status";
import type { ChatConversation } from "../lib/types";
import { useConsoleStateQuery as useQuery, useConsoleStateQueryClient as useQueryClient } from "../components/console-state-provider";
import { PageFrame, PageColumn, PageHeader, PageState } from "../components/product/page";
import {
  SkybotArchiveControls,
  SkybotArchiveRows,
  type ArchiveItem,
  type ArchiveTab,
  type ProjectWithPurgeState,
} from "../components/skybot-archive-list";
import { Button } from "../components/ui/button";
import { useI18n } from "../components/use-i18n";

const ProjectSettingsDialog = lazy(() =>
  import("../components/chat-project-dialogs").then((module) => ({ default: module.ProjectSettingsDialog })),
);

const cloudEnvironmentKey = executionEnvironmentKey({ kind: "cloud" });
const BATCH_CONCURRENCY = 4;

function resolveReturnHref(workspaceId: string, state: unknown): string {
  const fallback = chatLocationHref(workspaceId, { mode: "agent", new: "1" });
  const candidate = (state as { returnChatHref?: unknown } | null)?.returnChatHref;
  if (typeof candidate !== "string" || !candidate.startsWith(`/w/${encodeURIComponent(workspaceId)}/chat`)) {
    return fallback;
  }
  const parsed = new URL(candidate, "http://console.test");
  const loc = readChatLocation(parsed.searchParams);
  if (loc.view === "archived") return fallback;
  return `${parsed.pathname}${parsed.search}`;
}

async function runBatchConcurrency<T>(
  targets: T[],
  t: ReturnType<typeof useI18n>["t"],
  worker: (target: T) => Promise<void>,
): Promise<{ succeeded: T[]; failed: T[]; firstError: string }> {
  const succeeded: T[] = [];
  const failed: T[] = [];
  let firstError = "";
  let cursor = 0;

  async function next() {
    while (cursor < targets.length) {
      const idx = cursor++;
      const target = targets[idx];
      try {
        await worker(target);
        succeeded.push(target);
      } catch (error) {
        failed.push(target);
        if (!firstError) firstError = formatTranslatedError(t, error);
      }
    }
  }

  const workers = Array.from({ length: Math.min(BATCH_CONCURRENCY, targets.length) }, () => next());
  await Promise.all(workers);
  return { succeeded, failed, firstError };
}

function buildArchiveItems(
  archivedConversations: ChatConversation[],
  archivedProjects: ProjectWithPurgeState[],
  noPreviewText: string,
): ArchiveItem[] {
  const quickItems: ArchiveItem[] = archivedConversations.map((conversation) => {
    const preview = conversation.lastMessagePreview?.trim() ?? "";
    return {
      kind: "quick",
      key: `quick:${conversation.id}`,
      id: conversation.id,
      title: conversation.title,
      subtitle: preview || noPreviewText,
      hasPreview: preview.length > 0,
      updatedAt: conversation.updatedAt,
      conversation,
      restorable: true,
    };
  });

  const projectItems: ArchiveItem[] = archivedProjects.map((project) => ({
    kind: "project",
    key: `project:${project.id}`,
    id: project.id,
    title: project.name,
    subtitle: project.rootPath || "",
    updatedAt: project.updatedAt,
    project,
    purgeState: project.purgeState,
    restorable: project.purgeState !== "purging" && project.purgeState !== "failed",
  }));

  return [...quickItems, ...projectItems].sort((a, b) => {
    const diff = Date.parse(b.updatedAt || "0") - Date.parse(a.updatedAt || "0");
    return diff !== 0 ? diff : a.id.localeCompare(b.id);
  });
}

function filterArchiveItems(items: ArchiveItem[], tab: ArchiveTab, search: string): ArchiveItem[] {
  const term = search.trim().toLocaleLowerCase();
  return items.filter((item) => {
    if (tab === "quick" && item.kind !== "quick") return false;
    if (tab === "projects" && item.kind !== "project") return false;
    if (!term) return true;
    return (
      item.title.toLocaleLowerCase().includes(term) ||
      item.subtitle.toLocaleLowerCase().includes(term) ||
      item.id.toLocaleLowerCase().includes(term)
    );
  });
}

export function SkybotArchivePage() {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const location = useLocation();
  const queryClient = useQueryClient();
  const returnHref = useMemo(() => resolveReturnHref(workspaceId, location.state), [workspaceId, location.state]);

  const identity = useCurrentIdentity();
  const userId = identity.data?.userId;

  const projectsKey = ["chat-projects", workspaceId, cloudEnvironmentKey, userId] as const;
  const archivedKey = archivedQuickChatsQueryKey(workspaceId, userId);

  const projectsQuery = useQuery({
    queryKey: projectsKey,
    queryFn: () => listChatProjects(workspaceId, { kind: "cloud" }),
    enabled: Boolean(workspaceId && userId),
    retry: false,
    staleTime: 0,
  });
  const archivedQuickChatsQuery = useQuery({
    queryKey: archivedKey,
    queryFn: () => listArchivedQuickChats(workspaceId),
    enabled: Boolean(workspaceId && userId),
    retry: false,
    staleTime: 0,
  });

  const [tab, setTab] = useState<ArchiveTab>("all");
  const [search, setSearch] = useState("");
  const [selectedKeys, setSelectedKeys] = useState<Set<string>>(() => new Set());
  const [busy, setBusy] = useState(false);
  const [pendingRowKey, setPendingRowKey] = useState<string | null>(null);
  const [statusNotice, setStatusNotice] = useState<{ tone: "success" | "error"; text: string } | null>(null);
  const [settingsProject, setSettingsProject] = useState<ProjectWithPurgeState>();
  const lastClickedIndex = useRef<number | null>(null);
  const purgeKeysRef = useRef<Map<string, string>>(new Map());

  const allArchivedProjects = useMemo(
    () => (projectsQuery.data?.items ?? []).filter((project) => project.archived) as ProjectWithPurgeState[],
    [projectsQuery.data],
  );
  const allArchivedQuickChats = archivedQuickChatsQuery.data?.items ?? [];

  const allItems = useMemo(
    () => buildArchiveItems(allArchivedQuickChats, allArchivedProjects, t("chat.archive.noPreview")),
    [allArchivedQuickChats, allArchivedProjects, t],
  );
  const visibleItems = useMemo(() => filterArchiveItems(allItems, tab, search), [allItems, tab, search]);
  const counts = useMemo(
    () => ({ all: allItems.length, quick: allArchivedQuickChats.length, projects: allArchivedProjects.length }),
    [allItems.length, allArchivedQuickChats.length, allArchivedProjects.length],
  );

  const selectedVisibleItems = useMemo(
    () => visibleItems.filter((item) => selectedKeys.has(item.key)),
    [visibleItems, selectedKeys],
  );
  const restorableSelectedItems = useMemo(
    () => selectedVisibleItems.filter((item) => item.restorable),
    [selectedVisibleItems],
  );
  const allVisibleSelected = visibleItems.length > 0 && selectedVisibleItems.length === visibleItems.length;
  const someVisibleSelected = selectedVisibleItems.length > 0 && selectedVisibleItems.length < visibleItems.length;

  const updateProjectCache = useCallback(
    (project: ChatProject, removed?: boolean) => {
      queryClient.setQueriesData<{ items: ChatProject[]; total: number }>(
        { queryKey: ["chat-projects", workspaceId, cloudEnvironmentKey] },
        (current) => {
          if (!current || !Array.isArray(current.items)) return current;
          if (removed) {
            const items = current.items.filter((item) => item.id !== project.id);
            return { items, total: Math.max(0, current.total - Number(items.length < current.items.length)) };
          }
          return {
            ...current,
            items: current.items.map((item) => (item.id === project.id ? project : item)),
          };
        },
      );
    },
    [queryClient, workspaceId],
  );

  const updateConversationCache = useCallback(
    (conversation: ChatConversation, mode: "restored" | "deleted") => {
      queryClient.setQueriesData<ArchivedQuickChatsPage>(
        { queryKey: ["chat-archived-conversations", workspaceId, cloudEnvironmentKey] },
        (current) => {
          if (!current) return current;
          const items = current.items.filter((item) => item.id !== conversation.id);
          return { items, total: Math.max(0, current.total - Number(items.length < current.items.length)) };
        },
      );
      if (mode === "restored") {
        queryClient.setQueriesData<ChatConversation[]>(
          { queryKey: ["chat-conversations", workspaceId, cloudEnvironmentKey] },
          (items) => (items ? [conversation, ...items.filter((item) => item.id !== conversation.id)] : items),
        );
      }
    },
    [queryClient, workspaceId],
  );

  const syncAllCaches = useCallback(() => {
    void queryClient.invalidateQueries({ queryKey: ["chat-projects", workspaceId, cloudEnvironmentKey] });
    void queryClient.invalidateQueries({ queryKey: ["chat-conversations", workspaceId, cloudEnvironmentKey] });
    void queryClient.invalidateQueries({ queryKey: ["chat-archived-conversations", workspaceId, cloudEnvironmentKey] });
  }, [queryClient, workspaceId]);

  const handleTabChange = (nextTab: ArchiveTab) => {
    setTab(nextTab);
    setSelectedKeys(new Set());
    lastClickedIndex.current = null;
    setStatusNotice(null);
  };

  const handleSearchChange = (value: string) => {
    setSearch(value);
    setSelectedKeys(new Set());
    lastClickedIndex.current = null;
    setStatusNotice(null);
  };

  const handleToggleAll = () => {
    if (allVisibleSelected) {
      setSelectedKeys(new Set());
    } else {
      setSelectedKeys(new Set(visibleItems.map((item) => item.key)));
    }
    lastClickedIndex.current = null;
  };

  const handleToggleRow = (key: string, index: number, shiftKey: boolean) => {
    setSelectedKeys((current) => {
      const next = new Set(current);
      const shouldSelect = !current.has(key);
      if (shiftKey && lastClickedIndex.current !== null && lastClickedIndex.current !== index) {
        const start = Math.min(lastClickedIndex.current, index);
        const end = Math.max(lastClickedIndex.current, index);
        for (let i = start; i <= end; i++) {
          const itemKey = visibleItems[i]?.key;
          if (!itemKey) continue;
          if (shouldSelect) next.add(itemKey);
          else next.delete(itemKey);
        }
      } else if (shouldSelect) {
        next.add(key);
      } else {
        next.delete(key);
      }
      return next;
    });
    lastClickedIndex.current = index;
  };

  const executeRestoreItem = async (item: ArchiveItem) => {
    if (item.kind === "quick") {
      const restored = await archiveQuickChatConversation({
        workspaceId,
        conversationId: item.id,
        archived: false,
      });
      updateConversationCache(restored, "restored");
      return;
    }
    const updated = await updateChatProject(
      {
        workspaceId,
        projectId: item.project.id,
        name: item.project.name,
        instructions: item.project.instructions ?? "",
        archived: false,
        expectedRevision: item.project.revision,
        idempotencyKey: createRequestId(),
      },
      { kind: "cloud" },
    );
    updateProjectCache(updated, false);
  };

  const executeDeleteItem = async (item: ArchiveItem) => {
    if (item.kind === "quick") {
      await deleteChatConversation(workspaceId, item.id);
      updateConversationCache(item.conversation, "deleted");
      return;
    }
    const purgeCacheKey = `${item.project.id}:${item.project.revision}`;
    let idempotencyKey = purgeKeysRef.current.get(purgeCacheKey);
    if (!idempotencyKey) {
      idempotencyKey = createRequestId();
      purgeKeysRef.current.set(purgeCacheKey, idempotencyKey);
    }
    await purgeChatProject({
      workspaceId,
      projectId: item.project.id,
      confirmName: item.project.name,
      expectedRevision: item.project.revision,
      idempotencyKey,
    });
    purgeKeysRef.current.delete(purgeCacheKey);
    updateProjectCache(item.project, true);
  };

  const runBatchAction = async (targets: ArchiveItem[], kind: "restore" | "delete") => {
    if (targets.length === 0 || busy) return;
    setBusy(true);
    setStatusNotice(null);
    const result = await runBatchConcurrency(targets, t, (item) =>
      kind === "restore" ? executeRestoreItem(item) : executeDeleteItem(item),
    );
    setBusy(false);
    const failedKeys = new Set(result.failed.map((item) => item.key));
    setSelectedKeys(failedKeys);
    syncAllCaches();
    if (result.failed.length > 0) {
      setStatusNotice({
        tone: "error",
        text: t(kind === "restore" ? "chat.archive.partialRestoreError" : "chat.archive.partialDeleteError", {
          succeeded: result.succeeded.length,
          failed: result.failed.length,
          reason: result.firstError,
        }),
      });
      return;
    }
    setStatusNotice({
      tone: "success",
      text: t(kind === "restore" ? "chat.archive.restoredSuccess" : "chat.archive.deletedSuccess", {
        count: result.succeeded.length,
      }),
    });
  };

  const runSingleAction = async (item: ArchiveItem, kind: "restore" | "delete") => {
    if (busy || pendingRowKey) return;
    setPendingRowKey(item.key);
    setStatusNotice(null);
    try {
      if (kind === "restore") await executeRestoreItem(item);
      else await executeDeleteItem(item);
      setSelectedKeys((current) => {
        if (!current.has(item.key)) return current;
        const next = new Set(current);
        next.delete(item.key);
        return next;
      });
      syncAllCaches();
      setStatusNotice({
        tone: "success",
        text: t(kind === "restore" ? "chat.archive.restoredSuccess" : "chat.archive.deletedSuccess", { count: 1 }),
      });
    } catch (error) {
      syncAllCaches();
      setStatusNotice({ tone: "error", text: formatTranslatedError(t, error) });
    } finally {
      setPendingRowKey(null);
    }
  };

  const initialLoading =
    (!projectsQuery.data && projectsQuery.isLoading) ||
    (!archivedQuickChatsQuery.data && archivedQuickChatsQuery.isLoading);

  const loadFailed =
    ((projectsQuery.isError && !projectsQuery.data && !isChatAgentServerUnavailable(projectsQuery.error)) ||
      (archivedQuickChatsQuery.isError &&
        !archivedQuickChatsQuery.data &&
        !isChatAgentServerUnavailable(archivedQuickChatsQuery.error))) &&
    !sidebarAccessDenied(projectsQuery.error);

  return (
    <PageFrame>
      <PageColumn variant="form" className="gap-5 pb-12">
        <PageHeader
          back={{ label: t("chat.archive.backToChat"), to: returnHref }}
          title={t("chat.archive.title")}
          description={t("chat.archive.description")}
        />
        <SkybotArchiveControls
          tab={tab}
          onTabChange={handleTabChange}
          search={search}
          onSearchChange={handleSearchChange}
          counts={counts}
          visibleCount={visibleItems.length}
          selectedCount={selectedVisibleItems.length}
          restorableSelectedCount={restorableSelectedItems.length}
          allVisibleSelected={allVisibleSelected}
          someVisibleSelected={someVisibleSelected}
          busy={busy || pendingRowKey !== null}
          onToggleAll={handleToggleAll}
          onClearSelection={() => {
            setSelectedKeys(new Set());
            lastClickedIndex.current = null;
          }}
          onRestoreSelected={() => void runBatchAction(restorableSelectedItems, "restore")}
          onDeleteSelected={() => void runBatchAction(selectedVisibleItems, "delete")}
          onDeleteAllVisible={() => void runBatchAction(visibleItems, "delete")}
        />
        {statusNotice && (
          <div
            role={statusNotice.tone === "error" ? "alert" : "status"}
            className={
              statusNotice.tone === "error"
                ? "rounded-lg border border-destructive/40 bg-destructive-soft px-4 py-3 text-xs text-destructive"
                : "rounded-lg border border-border bg-surface-subtle px-4 py-3 text-xs text-foreground"
            }
          >
            {statusNotice.text}
          </div>
        )}
        {initialLoading ? (
          <PageState kind="loading" title={t("chat.archive.loading")} />
        ) : loadFailed ? (
          <PageState
            kind="error"
            title={t("chat.archive.loadFailed")}
            action={
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => {
                  void projectsQuery.refetch();
                  void archivedQuickChatsQuery.refetch();
                }}
              >
                {t("chat.archive.retry")}
              </Button>
            }
          />
        ) : (
          <SkybotArchiveRows
            items={visibleItems}
            selectedKeys={selectedKeys}
            busy={busy}
            pendingRowKey={pendingRowKey}
            hasSearch={search.trim().length > 0}
            onClearSearch={() => handleSearchChange("")}
            onToggleRow={handleToggleRow}
            onRestoreSingle={(item) => void runSingleAction(item, "restore")}
            onDeleteSingle={(item) => void runSingleAction(item, "delete")}
            onOpenProjectSettings={(project) => setSettingsProject(project)}
          />
        )}
        {settingsProject && (
          <Suspense fallback={null}>
            <ProjectSettingsDialog
              key={settingsProject.id}
              workspaceId={workspaceId}
              environmentKey={cloudEnvironmentKey}
              project={settingsProject}
              onClose={() => setSettingsProject(undefined)}
              onUpdated={(updated) => {
                updateProjectCache(updated, false);
                setSettingsProject(updated);
              }}
            />
          </Suspense>
        )}
      </PageColumn>
    </PageFrame>
  );
}
