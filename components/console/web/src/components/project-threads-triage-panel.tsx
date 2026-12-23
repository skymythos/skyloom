import { useEffect, useMemo, useRef, useState } from "react";
import {
  cleanupChatProjectThread,
  type ChatProject,
  type ChatProjectThread,
} from "../api/chat-projects";
import { archiveChatProjectThread } from "../api/chat-thread-lifecycle";
import { isResourceAccessError } from "../api/errors";
import { listProjectPullRequests } from "../api/project-pull-requests";
import type { ProjectWorkItem } from "../api/project-workbench";
import { executionEnvironmentKey, type ExecutionEnvironment } from "../lib/execution-environment";
import { listAgentRuntimeCatalog } from "../lib/http-api";
import { formatTranslatedError } from "../lib/i18n-errors";
import type { ProjectPullRequest } from "../lib/project-pull-requests";
import {
  computeTriageCounts,
  matchesTriageFilters,
  type TriageFilterChip,
  type TriageLayout,
} from "../lib/project-thread-triage";
import { compareThreadAttention, threadAttentionRank } from "../lib/project-workbench-order";
import { useConsoleStateQuery as useQuery } from "./console-state-provider";
import { ProjectPullRequests } from "./project-pull-requests";
import { useProjectThreadDispatchStatus } from "./project-thread-dispatches";
import { type ThreadDetailView } from "./project-thread-detail";
import { isExecuting } from "./project-thread-list";
import { ProjectThreadTriageInspector } from "./project-thread-triage-inspector";
import { ProjectThreadsTriageList } from "./project-threads-triage-list";
import { ProjectThreadsTriageToolbar } from "./project-threads-triage-toolbar";
import { AlertDialog } from "./ui/alert-dialog";
import { Button } from "./ui/button";
import { SleepingEnvironmentWakeNotice } from "./sleeping-environment-wake";
import { toast } from "./ui/sonner";
import { useI18n } from "./use-i18n";
import { useProjectCommandIdentity } from "./use-project-command-identity";
import { useThreadQuickActions } from "./use-thread-quick-actions";

type TriagePanelWorkbench = {
  loading: boolean;
  stale: boolean;
  error?: unknown;
  unauthorized: boolean;
  refresh: () => void;
  snapshot?: {
    threads: ChatProjectThread[];
    workItems: ProjectWorkItem[];
    observedAt: string;
  };
};

type Props = {
  workspaceId: string;
  project: ChatProject;
  conversationId: string;
  environment: ExecutionEnvironment;
  initialLayout?: "list" | "kanban";
  focusTarget?: { threadId: string; view?: ThreadDetailView; nonce: number };
  workbench: TriagePanelWorkbench;
  onViewChange?: (view: "list" | "kanban") => void;
  onOpenThread: (thread: ChatProjectThread, workspace: boolean) => void;
  onCleanupThread: (thread: ChatProjectThread, origin?: HTMLElement | null) => void;
  onNewDiscussion?: () => void;
  cleanupOpen?: boolean;
};

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false;
  return Boolean(
    target.closest(
      'input, textarea, select, [contenteditable="true"], [data-slot="select-trigger"], [data-slot="select-content"], [data-slot="combobox-input"], [role="menu"], [role="dialog"], [role="alertdialog"]',
    ),
  );
}

export function ProjectThreadsTriagePanel({
  workspaceId,
  project,
  conversationId,
  environment,
  initialLayout = "list",
  focusTarget,
  workbench,
  onViewChange,
  onOpenThread,
  onCleanupThread,
  onNewDiscussion,
  cleanupOpen = false,
}: Props) {
  const { t, formatDateTime } = useI18n();
  const dispatchStatus = useProjectThreadDispatchStatus();
  const command = useProjectCommandIdentity();
  const [chip, setChip] = useState<TriageFilterChip>("all");
  const [layout, setLayout] = useState<TriageLayout>(initialLayout);
  const [search, setSearch] = useState("");
  const [repository, setRepository] = useState("all");
  const [batchMode, setBatchMode] = useState(false);
  const [selectedBatch, setSelectedBatch] = useState<Set<string>>(() => new Set());
  const [batchCleanupOpen, setBatchCleanupOpen] = useState(false);
  const [batchBusy, setBatchBusy] = useState(false);
  const [inspectedId, setInspectedId] = useState<string | undefined>(focusTarget?.threadId);
  const [inspectedView, setInspectedView] = useState<ThreadDetailView>(focusTarget?.view ?? "overview");
  const [drawerClosed, setDrawerClosed] = useState(false);
  const lastNonce = useRef<number | undefined>(focusTarget?.nonce);

  useEffect(() => {
    setLayout(initialLayout);
  }, [initialLayout]);

  useEffect(() => {
    if (!focusTarget || focusTarget.nonce === lastNonce.current) return;
    lastNonce.current = focusTarget.nonce;
    setInspectedId(focusTarget.threadId);
    setInspectedView(focusTarget.view ?? "overview");
    setDrawerClosed(false);
  }, [focusTarget]);

  const snapshot = workbench.snapshot;
  const allItems = useMemo(
    () => snapshot?.threads.filter((thread) => !conversationId || thread.parentConversationId === conversationId) ?? [],
    [snapshot?.threads, conversationId],
  );
  const workItems = snapshot?.workItems ?? [];
  const dispatches = snapshot && conversationId ? dispatchStatus?.data ?? [] : [];
  const pendingApprovalIds = useMemo(
    () => new Set(dispatches.filter((op) => op.phase === "awaiting_approval" && op.threadId).map((op) => op.threadId!)),
    [dispatches],
  );
  const orphanApprovalCount = useMemo(
    () => dispatches.filter((op) => op.phase === "awaiting_approval" && !op.threadId).length,
    [dispatches],
  );
  const counts = useMemo(
    () => computeTriageCounts(allItems, pendingApprovalIds, orphanApprovalCount),
    [allItems, pendingApprovalIds, orphanApprovalCount],
  );

  const items = useMemo(
    () =>
      allItems
        .filter((thread) => matchesTriageFilters(thread, { chip, search, repository }, pendingApprovalIds))
        .sort((left, right) => compareThreadAttention(left, right, workItems)),
    [allItems, chip, search, repository, pendingApprovalIds, workItems],
  );

  const repositories = useMemo(() => {
    const map = new Map<string, { path: string; name: string }>();
    for (const repo of project.repositories ?? []) {
      const repoPath = repo.directory || repo.directoryName || repo.fullName || repo.repositoryUrl;
      const label = repo.directoryName || repo.fullName?.split("/").pop() || repoPath;
      if (repoPath) map.set(repoPath, { path: repoPath, name: label });
    }
    for (const thread of allItems) {
      for (const repo of thread.repositories) {
        map.set(repo.path, { path: repo.path, name: repo.name });
      }
    }
    return [...map.values()];
  }, [project.repositories, allItems]);

  const runtimesQuery = useQuery({
    queryKey: ["agent-runtime-catalog", workspaceId],
    queryFn: () => listAgentRuntimeCatalog(workspaceId),
    retry: false,
  });
  const runtimeLabels = useMemo(() => {
    const map = new Map<string, string>();
    for (const runtime of runtimesQuery.data ?? []) map.set(runtime.runtimeId, runtime.displayName);
    return map;
  }, [runtimesQuery.data]);

  const prQuery = useQuery({
    queryKey: [
      "project-pull-requests",
      workspaceId,
      executionEnvironmentKey(environment),
      project.id,
      allItems.map((item) => `${item.id}:${item.updatedAt}`).sort().join("|"),
    ],
    queryFn: () => listProjectPullRequests({ workspaceId, projectId: project.id, threads: allItems, environment }),
    enabled: false,
    retry: false,
  });
  const prByThreadId = useMemo(() => {
    const map = new Map<string, ProjectPullRequest>();
    const list = isResourceAccessError(prQuery.error) ? [] : prQuery.data?.items ?? [];
    for (const pr of list) {
      for (const id of pr.sourceThreadIds) {
        if (!map.has(id)) map.set(id, pr);
      }
    }
    return map;
  }, [prQuery.data, prQuery.error]);

  const activeThread = useMemo(() => {
    if (drawerClosed || layout === "pr" || !items.length) return undefined;
    const direct = inspectedId ? items.find((item) => item.id === inspectedId) : undefined;
    if (direct) return direct;
    return items.find((item) => threadAttentionRank(item) <= 2) ?? items[0];
  }, [drawerClosed, layout, items, inspectedId]);

  const activeIndex = activeThread ? items.findIndex((item) => item.id === activeThread.id) : -1;
  const activeDispatch = activeThread
    ? dispatches.find((op) => op.threadId === activeThread.id && !["settled", "cancelled", "rejected"].includes(op.phase))
    : undefined;

  const advanceAfterAction = () => {
    if (!activeThread) return;
    const next = items.find((item) => item.id !== activeThread.id && threadAttentionRank(item) <= 2);
    if (next) setInspectedId(next.id);
  };

  const quickActions = useThreadQuickActions({
    workspaceId,
    projectId: project.id,
    parentConversationId: conversationId,
    environment,
    onActionSettled: () => {
      workbench.refresh();
      advanceAfterAction();
    },
    onFallbackOpen: (target) => onOpenThread(target, false),
  });

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "ArrowUp" && event.key !== "ArrowDown") return;
      if (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
      if (cleanupOpen || batchCleanupOpen || layout === "pr" || !items.length) return;
      if (isEditableTarget(event.target)) return;
      event.preventDefault();
      const delta = event.key === "ArrowDown" ? 1 : -1;
      const baseIndex = activeIndex >= 0 ? activeIndex : 0;
      const next = items[Math.max(0, Math.min(items.length - 1, baseIndex + delta))];
      if (next) {
        setInspectedId(next.id);
        setDrawerClosed(false);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [items, activeIndex, layout, cleanupOpen, batchCleanupOpen]);

  const handleToggleBatch = (threadId: string, checked: boolean) => {
    setSelectedBatch((current) => {
      const next = new Set(current);
      if (checked) next.add(threadId);
      else next.delete(threadId);
      return next;
    });
  };

  const handleBatchArchive = async () => {
    const targets = allItems.filter((item) => selectedBatch.has(item.id) && !item.archived);
    if (!targets.length || batchBusy) return;
    setBatchBusy(true);
    try {
      await Promise.all(
        targets.map((target) => {
          const payload = {
            workspaceId: target.workspaceId,
            projectId: target.projectId,
            conversationId: target.id,
            archived: true,
            expectedRevision: target.revision,
          };
          return archiveChatProjectThread(
            { ...payload, idempotencyKey: command.key(`batch-archive-${target.id}`, payload) },
            environment,
          );
        }),
      );
      toast.success(t("chat.threadHub.triage.batchArchivedNotice", { count: targets.length }));
      setSelectedBatch(new Set());
      workbench.refresh();
    } catch (error) {
      toast.error(formatTranslatedError(t, error));
    } finally {
      setBatchBusy(false);
    }
  };

  const handleBatchCleanupConfirm = async () => {
    const targets = allItems.filter(
      (item) =>
        selectedBatch.has(item.id) &&
        !item.archived &&
        item.kind !== "discussion" &&
        !isExecuting(item) &&
        item.state !== "preparing" &&
        item.state !== "cleaned",
    );
    if (!targets.length || batchBusy) {
      setBatchCleanupOpen(false);
      return;
    }
    setBatchBusy(true);
    try {
      await Promise.all(
        targets.map((target) => {
          const payload = {
            workspaceId: target.workspaceId,
            projectId: target.projectId,
            conversationId: target.id,
            expectedRevision: target.revision,
            discardChanges: false,
          };
          return cleanupChatProjectThread({ ...payload, idempotencyKey: command.key(`batch-cleanup-${target.id}`, payload) });
        }),
      );
      toast.success(t("chat.threadHub.triage.batchCleanedNotice", { count: targets.length }));
      setSelectedBatch(new Set());
      setBatchCleanupOpen(false);
      workbench.refresh();
    } catch (error) {
      toast.error(formatTranslatedError(t, error));
    } finally {
      setBatchBusy(false);
    }
  };

  const title = t("chat.threads.title", { name: project.name });

  return (
    <section aria-label={title} data-slot="project-threads-panel" className="flex h-full min-h-0 w-full min-w-0 flex-col overflow-hidden bg-background">
      <ProjectThreadsTriageToolbar
        chip={chip}
        counts={counts}
        layout={layout}
        search={search}
        repository={repository}
        repositories={repositories}
        batchMode={batchMode}
        selectedBatchCount={selectedBatch.size}
        batchBusy={batchBusy}
        onChipChange={(next) => {
          setChip(next);
          setDrawerClosed(false);
        }}
        onLayoutChange={(next) => {
          setLayout(next);
          if (next === "list" || next === "kanban") onViewChange?.(next);
        }}
        onSearchChange={setSearch}
        onRepositoryChange={setRepository}
        onResetFilters={() => {
          setChip("all");
          setSearch("");
          setRepository("all");
        }}
        onToggleBatchMode={() => {
          setBatchMode((current) => {
            if (current) setSelectedBatch(new Set());
            return !current;
          });
        }}
        onBatchArchive={() => void handleBatchArchive()}
        onBatchCleanup={() => setBatchCleanupOpen(true)}
        onClearBatch={() => setSelectedBatch(new Set())}
        onNewDiscussion={onNewDiscussion}
      />

      <div className="flex min-h-0 min-w-0 flex-1 overflow-hidden">
        <div className="min-h-0 min-w-0 flex-1 overflow-auto overscroll-contain" data-slot="project-threads-scroll">
          {snapshot && conversationId && dispatchStatus?.error && <div role="alert" className="flex items-center gap-3 px-5 py-2 text-xs text-destructive"><span>{t("chat.threads.dispatch.loadFailed")}</span><Button variant="outline" size="xs" onClick={dispatchStatus.retry}>{t("common.retry")}</Button></div>}
          {snapshot && workbench.stale && (
            <div role="status" className="flex flex-wrap items-center gap-2 px-5 py-2 text-xs text-warning">
              <span>
                {t("chat.status.refreshFailed")}{" "}
                <time dateTime={snapshot.observedAt}>
                  {snapshot.observedAt && !Number.isNaN(Date.parse(snapshot.observedAt)) ? formatDateTime(snapshot.observedAt) : "—"}
                </time>
              </span>
              <Button size="sm" variant="outline" onClick={workbench.refresh}>{t("chat.status.refresh")}</Button>
            </div>
          )}
          {workbench.loading && <p role="status" className="p-5 text-xs text-muted-foreground">{t("common.loading")}</p>}
          {workbench.unauthorized && (
            <div role="alert" className="flex flex-wrap items-center gap-3 p-5 text-xs text-destructive">
              <span>{t("consoleState.unauthorized")}</span>
              <Button size="sm" variant="outline" onClick={workbench.refresh}>{t("chat.status.recheckAccess")}</Button>
            </div>
          )}
          {!snapshot && !workbench.unauthorized && Boolean(workbench.error) && (
            <SleepingEnvironmentWakeNotice
              environment={environment}
              error={workbench.error}
              onRetry={workbench.refresh}
              onReady={workbench.refresh}
              className="p-5 text-xs"
              fallback={
                <div className="flex items-center gap-3 text-destructive">
                  <span>{t("chat.threads.loadFailed")} {formatTranslatedError(t, workbench.error)}</span>
                  <Button size="sm" variant="outline" onClick={workbench.refresh}>{t("common.retry")}</Button>
                </div>
              }
            />
          )}
          {snapshot && layout === "pr" && (
            <ProjectPullRequests workspaceId={workspaceId} projectId={project.id} threads={allItems} environment={environment} onOpen={onOpenThread} />
          )}
          {snapshot && layout !== "pr" && (
            <ProjectThreadsTriageList
              workspaceId={workspaceId}
              projectId={project.id}
              conversationId={conversationId}
              environment={environment}
              items={items}
              allThreads={allItems}
              workItems={workItems}
              dispatches={dispatches}
              pendingApprovalIds={pendingApprovalIds}
              prByThreadId={prByThreadId}
              runtimeLabels={runtimeLabels}
              selectedId={activeThread?.id}
              layout={layout}
              batchMode={batchMode}
              selectedBatchIds={selectedBatch}
              busyThreadId={quickActions.busyId}
              onToggleBatch={handleToggleBatch}
              onInspect={(thread) => {
                setInspectedId(thread.id);
                setDrawerClosed(false);
              }}
              onOpen={onOpenThread}
              onApproveDispatch={(id, op) => void quickActions.decideDispatch(id, op, "approve")}
              onStopThread={(target, op) => void quickActions.stopThread(target, op)}
              onRetryThread={(target) => void quickActions.retryThread(target)}
              onCleanup={onCleanupThread}
              onLifecycleChanged={workbench.refresh}
            />
          )}
        </div>

        {activeThread && (
          <ProjectThreadTriageInspector
            thread={activeThread}
            allThreads={allItems}
            workItems={workItems}
            dispatch={activeDispatch}
            pendingApproval={pendingApprovalIds.has(activeThread.id)}
            pr={prByThreadId.get(activeThread.id)}
            runtimeLabel={activeThread.runtimeId ? runtimeLabels.get(activeThread.runtimeId) ?? activeThread.runtimeId : undefined}
            environment={environment}
            view={inspectedView}
            index={activeIndex}
            total={items.length}
            busy={quickActions.busyId === activeThread.id}
            onStepPrev={() => {
              const prev = activeIndex > 0 ? items[activeIndex - 1] : undefined;
              if (prev) { setInspectedId(prev.id); setDrawerClosed(false); }
            }}
            onStepNext={() => {
              const next = activeIndex >= 0 ? items[activeIndex + 1] : undefined;
              if (next) { setInspectedId(next.id); setDrawerClosed(false); }
            }}
            onSelectThreadById={(id) => {
              setInspectedId(id);
              setInspectedView("overview");
              setDrawerClosed(false);
            }}
            onViewChange={setInspectedView}
            onOpenThread={onOpenThread}
            onApproveDispatch={(id, op) => void quickActions.decideDispatch(id, op, "approve")}
            onRejectDispatch={(id, op) => void quickActions.decideDispatch(id, op, "reject")}
            onStopThread={(target, op) => void quickActions.stopThread(target, op)}
            onRetryThread={(target) => void quickActions.retryThread(target)}
            onToggleArchive={(target) => void quickActions.toggleArchive(target)}
            onRequestCleanup={onCleanupThread}
            onActionSettled={() => {
              workbench.refresh();
              advanceAfterAction();
            }}
            onClose={() => setDrawerClosed(true)}
          />
        )}
      </div>

      {batchCleanupOpen && (
        <AlertDialog
          open
          title={t("chat.threadHub.triage.batchCleanupTitle", { count: selectedBatch.size })}
          description={t("chat.threadHub.triage.batchCleanupDescription")}
          cancelLabel={t("common.cancel")}
          actionLabel={t("chat.threads.confirmCleanup")}
          busy={batchBusy}
          onCancel={() => setBatchCleanupOpen(false)}
          onAction={() => void handleBatchCleanupConfirm()}
        />
      )}
    </section>
  );
}
