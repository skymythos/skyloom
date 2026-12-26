import { useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient, useConsoleStateQuery as useQuery } from "../components/console-state-provider";
import { formatTranslatedError } from "../lib/i18n-errors";
import { adaptivePollInterval } from "../lib/query-feedback";
import { type WorkflowFeedback, workflowFailure, formatWorkflowFeedback } from "../lib/i18n/workflow-feedback";
import { useI18n } from "../components/use-i18n";
import { translate, type Translator } from "../lib/i18n";
import { useCallback, useEffect, useRef, useState } from "react";
import { ArrowUpRight, Boxes, Eye, GitBranch, Plus, RotateCcw, Trash2, Workflow } from "lucide-react";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { readTaskFlowSelection, readTaskRequest, taskFlowSelectionState, taskRequestState } from "../lib/task-request-navigation";
import { CreateTaskDrawer } from "../components/create-task-drawer";
import { createTaskDraftFromSnapshot, type CreateTaskInitialDraft } from "./create-task-page";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { SelectControl } from "../components/ui/select";
import { CatalogPagination } from "../components/catalog-pagination";
import { PageFrame, PageHeader, PageSearch, PageState, PageToolbar } from "../components/product/page";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { deleteTask } from "../lib/http-api";
import type { TaskSnapshot } from "../lib/types";
import { listTaskQueuePage, hasPendingTaskQueue, taskQueueStatuses, type TaskQueueItem, type TaskQueueStatus } from "../lib/task-queue-api";
import { cn } from "../lib/utils";

export function TaskListPage(props: { initialCreateOpen?: boolean }) {
  const { workspaceId = "" } = useParams();
  return <TaskListContent key={workspaceId} {...props} />;
}

function TaskListContent({ initialCreateOpen = false }: { initialCreateOpen?: boolean }) {
  const { t, language } = useI18n();
  const en = language === "en";
  const { workspaceId } = useParams();
  const navigate = useNavigate();
  const location = useLocation();
  const [searchParams, setSearchParams] = useSearchParams();
  const queryClient = useQueryClient();
  const legacyResearch = searchParams.get("kind") === "research";
  const queueParams = new URLSearchParams(searchParams);
  if (legacyResearch) {
    for (const [key, legacy] of [["query", "workQuery"], ["status", "workState"], ["page", "workPage"], ["size", "workSize"]]) {
      if (!queueParams.has(key) && queueParams.has(legacy)) queueParams.set(key, queueParams.get(legacy)!);
    }
    if (queueParams.get("status") === "active") queueParams.set("status", "running");
    if (queueParams.get("status") === "cancelled") queueParams.set("status", "canceled");
  }
  const request = initialCreateOpen ? readTaskRequest(location.state, workspaceId ?? "") || searchParams.get("request")?.trim() || "" : "";
  const preselectedFlow = initialCreateOpen ? readTaskFlowSelection(location.state, workspaceId ?? "") || searchParams.get("flowId")?.trim() || "" : "";
  useEffect(() => {
    if (!searchParams.has("kind") && !searchParams.has("request") && !searchParams.has("flowId")) return;
    const next = new URLSearchParams(queueParams);
    for (const key of ["kind", "workQuery", "workState", "workPage", "workSize", "request", "flowId"]) next.delete(key);
    const query = next.toString();
    const nextState = {
      ...(location.state as Record<string, unknown> | null),
      ...(request && workspaceId ? taskRequestState(workspaceId, request) : {}),
      ...(preselectedFlow && workspaceId ? taskFlowSelectionState(workspaceId, preselectedFlow) : {}),
    };
    navigate(`${location.pathname}${query ? `?${query}` : ""}${location.hash}`, {
      replace: true,
      state: Object.keys(nextState).length ? nextState : location.state,
    });
  }, [location.pathname, location.hash, location.state, navigate, preselectedFlow, request, searchParams, workspaceId]);
  const query = queueParams.get("query") ?? "";
  const filter = taskQueueStatuses.find((value) => value === queueParams.get("status")) ?? "all";
  const requestedPage = Number(queueParams.get("page"));
  const page = Number.isSafeInteger(requestedPage) && requestedPage > 0 ? requestedPage : 1;
  const pageSize = [5, 10, 20, 50].includes(Number(queueParams.get("size"))) ? Number(queueParams.get("size")) : 20;
  const updateListQuery = (values: Record<string, string | undefined>) => setSearchParams((current) => {
    const next = new URLSearchParams(current);
    for (const [key, value] of Object.entries(values)) { if (value) next.set(key, value); else next.delete(key); }
    return next;
  }, { replace: true });
  const [createOpen, setCreateOpen] = useState(initialCreateOpen);
  const [createDraft, setCreateDraft] = useState<CreateTaskInitialDraft | undefined>(() =>
    request || preselectedFlow ? createTaskDraftFromRequest(request, preselectedFlow) : undefined,
  );
  const [toastTaskId, setToastTaskId] = useState("");
  const [action, setAction] = useState<TaskSnapshot>();
  const searchRef = useRef<HTMLInputElement>(null);
  const [actionError, setActionError] = useState<WorkflowFeedback>("");
  const mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const tasks = useQuery({
    queryKey: ["tasks", workspaceId, "queue", page, pageSize, query.trim(), filter],
    queryFn: ({ signal }) => listTaskQueuePage(workspaceId!, { page, size: pageSize, query: query.trim() || undefined, status: filter === "all" ? undefined : filter as TaskQueueStatus }, signal),
    enabled: Boolean(workspaceId),
    refetchInterval: adaptivePollInterval({ baseMs: 1_000, maxMs: 15_000, when: (query) => hasPendingTaskQueue(query.state.data?.items) }),
  });
  useEffect(() => {
    if (!tasks.data) return;
    const lastPage = Math.max(1, Math.ceil(tasks.data.total / pageSize));
    if (page > lastPage) setSearchParams((current) => { const next = new URLSearchParams(current); next.set("page", String(lastPage)); return next; }, { replace: true });
  }, [page, pageSize, setSearchParams, tasks.data]);
  const statusLabel: Record<TaskQueueStatus, string> = {
    creating: t("task.taskListPage.creating"),
    running: t("task.taskListPage.running"),
    paused: t("work.paused"),
    completed: t("environment.agentEnvironmentOnboarding.completed"),
    failed: t("task.taskListPage.failed"),
		canceled: t("task.taskListPage.canceled"),
  };
  const visible = tasks.data?.items ?? [];
  const remove = useMutation({ mutationFn: (task: TaskSnapshot) => deleteTask(workspaceId!, task.taskId) });
  const closeCreate = useCallback(() => {
    setCreateOpen(false);
    setCreateDraft(undefined);
    if (initialCreateOpen) navigate(`/w/${workspaceId}/tasks`, { replace: true });
  }, [initialCreateOpen, navigate, workspaceId]);
  const openCreate = useCallback(() => {
    setCreateDraft(undefined);
    setCreateOpen(true);
    navigate(`/w/${workspaceId}/tasks/new`, { replace: false });
  }, [navigate, workspaceId]);

  useEffect(() => {
    const shortcut = (event: KeyboardEvent) => {
      const target = event.target;
      if (event.key.toLowerCase() !== "n" || createOpen || event.metaKey || event.ctrlKey || event.altKey || target instanceof HTMLInputElement || target instanceof HTMLTextAreaElement || (target instanceof HTMLElement && target.isContentEditable)) return;
      event.preventDefault();
      openCreate();
    };
    document.addEventListener("keydown", shortcut);
    return () => document.removeEventListener("keydown", shortcut);
  }, [createOpen, openCreate]);

  useEffect(() => {
    if (!toastTaskId) return undefined;
    const timer = window.setTimeout(() => setToastTaskId(""), 2600);
    return () => window.clearTimeout(timer);
  }, [toastTaskId]);

  const openAction = (next: TaskSnapshot) => { setActionError(""); setAction(next); };
  const confirmAction = async () => {
    if (!action) return;
    setActionError("");
    try {
      await remove.mutateAsync(action);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["tasks", workspaceId] }),
        queryClient.invalidateQueries({ queryKey: ["work-overview", workspaceId] }),
        queryClient.invalidateQueries({ queryKey: ["team-dashboard", workspaceId] }),
      ]);
      if (mounted.current) setAction(undefined);
    } catch (error) {
      if (!mounted.current) return;
      setActionError(workflowFailure(error, "task.taskListPage.theOperationFailedTryAgain"));
    }
  };
  const actionPending = remove.isPending;
  const filteredEmpty = query.trim().length > 0 || filter !== "all";
  const clearFilters = () => updateListQuery({ query: undefined, status: undefined, page: undefined });
  const filterOptions = (["all", ...taskQueueStatuses] as const).map((value) => ({ value, label: value === "all" ? t("workflow.detail.all") : statusLabel[value] }));

  return (
    <PageFrame data-slot="task-list">
      <div>
        <PageHeader
          title={t("work.tasks")}
          description={t("taskQueue.description")}
          actions={
            <>
              <Button asChild variant="outline" className="w-auto">
                <Link to={`/w/${workspaceId}/flows`}>
                  <Workflow size={14} aria-hidden="true" />
                  {t("shell.navigation.flowTemplate")}
                </Link>
              </Button>
              <Button asChild variant="outline" className="w-auto">
                <Link to={`/w/${workspaceId}/flows?tab=nodes`}>
                  <Boxes size={14} aria-hidden="true" />
                  {t("workflow.flowsPage.worknodeLibrary")}
                </Link>
              </Button>
              <Button className="w-auto" onClick={openCreate}><Plus size={14} />{t("task.taskListPage.createTask")}</Button>
            </>
          }
        />
      </div>
      <section className="min-w-0" aria-label={t("task.taskListPage.taskWorkQueue")}>
        <PageToolbar>
          <PageSearch ref={searchRef} label={t("task.taskListPage.searchTasks")} placeholder={t("task.taskListPage.searchTaskNameOrId")} value={query} onChange={(event) => updateListQuery({ query: event.target.value || undefined, page: undefined })} />
          <SelectControl triggerClassName="w-40" placeholder={t("task.taskListPage.taskStatusFilter")} ariaLabel={t("task.taskListPage.taskStatusFilter")} value={filter} options={filterOptions} onChange={(value) => updateListQuery({ status: value === "all" ? undefined : value, page: undefined })} />
        </PageToolbar>
        {tasks.isLoading
          ? <PageState kind="loading" title={t("task.taskListPage.loadingTasks")} />
          : tasks.isError
            ? <PageState kind="error" title={t("task.taskListPage.theOperationFailedTryAgain")} action={<Button variant="outline" onClick={() => void tasks.refetch()}>{t("task.taskListPage.retry")}</Button>} />
          : visible.length === 0
            ? <PageState kind="empty" title={filteredEmpty ? t("task.taskListPage.noMatchingTasksAdjustTheQueryOr") : t("task.taskListPage.thereAreNoTasksYetUseCreate")} action={filteredEmpty ? <Button variant="outline" size="sm" onClick={clearFilters}>{t("task.taskListPage.clearFilters")}</Button> : undefined} />
            : <TaskTable items={visible} workspaceId={workspaceId!} statusLabel={statusLabel} en={en} onOpen={(task) => navigate(`/w/${workspaceId}/tasks/${task.taskId}`)} onRebuild={(task) => { setCreateDraft(createTaskDraftFromSnapshot(task)); setCreateOpen(true); }} onDelete={openAction} />}
        {tasks.isSuccess && <CatalogPagination total={tasks.data.total} page={page} pageSize={pageSize} onPageChange={(value) => updateListQuery({ page: String(value) })} onPageSizeChange={(value) => updateListQuery({ size: String(value), page: undefined })} />}
      </section>

      {createOpen && <CreateTaskDrawer initialDraft={createDraft} onClose={closeCreate} onCreated={(taskId) => { clearFilters(); setToastTaskId(taskId); closeCreate(); navigate(`/w/${workspaceId}/tasks/${taskId}`); }} />}
      {toastTaskId && <div className="fixed z-[110] grid gap-1 rounded-2xl border border-border bg-surface-raised p-3 text-foreground shadow-popover inset-x-auto bottom-6 right-6 max-w-[calc(100vw-3rem)] px-4"><strong className="text-sm">{t("task.taskListPage.taskCreated")}</strong><span className="text-xs text-muted-foreground">{t("task.taskListPage.preflightIsRunningForValue", { value1: toastTaskId })}</span></div>}

      {action && <Dialog open title={t("task.taskListPage.deleteTask")} eyebrow={t("workflow.interface.taskOperation")} busy={actionPending} closeDisabled={actionPending} initialFocusSelector="[data-delete-cancel]" fallbackFocusRef={searchRef} className="max-w-lg" onClose={() => setAction(undefined)} footer={<><Button data-delete-cancel variant="outline" disabled={actionPending} onClick={() => setAction(undefined)}>{t("environment.environmentDetail.cancel")}</Button><Button variant="destructive" disabled={actionPending} onClick={confirmAction}>{actionPending ? (t("task.taskListPage.working")) : (t("environment.environmentDetail.confirmDelete"))}</Button></>}><div data-slot="task-delete-dialog" className="grid gap-4"><p className="text-sm leading-relaxed text-muted-foreground">{t("task.taskListPage.permanentlyDeleteThisTaskRecordAndReclaim")}</p><div className="grid gap-1 rounded-xl border border-border bg-surface-subtle p-3"><span className="font-medium">{action.title}</span><code className="truncate text-xs text-muted-foreground">{action.taskId}</code></div>{actionError && <div className="rounded-xl border border-destructive/20 bg-destructive-soft p-3 text-sm text-destructive" role="alert">{formatWorkflowFeedback(t, actionError)}</div>}</div></Dialog>}
    </PageFrame>
  );
}

/** 任务队列表格：列宽固定，整行可点击打开任务。 */
function TaskTable({ items, workspaceId, statusLabel, en, onOpen, onRebuild, onDelete }: { items: TaskQueueItem[]; workspaceId: string; statusLabel: Record<TaskQueueStatus, string>; en: boolean; onOpen: (task: TaskSnapshot) => void; onRebuild: (task: TaskSnapshot) => void; onDelete: (task: TaskSnapshot) => void }) {
  const { t } = useI18n();
  return <Table stickyActions className="w-full min-w-200 table-fixed text-xs">
    <TableHeader><TableRow><TableHead scope="col" className="w-20">{t("task.taskListPage.status")}</TableHead><TableHead scope="col">{t("task.taskListPage.task")}</TableHead><TableHead scope="col">{t("taskQueue.execution")}</TableHead><TableHead scope="col">{t("work.context")}</TableHead><TableHead scope="col" className="w-52 text-right">{t("task.taskListPage.actions")}</TableHead></TableRow></TableHeader>
    <TableBody>{items.map(item => <TaskRow key={item.id} task={item.task} workspaceId={workspaceId} statusLabel={statusLabel} en={en} onOpen={() => onOpen(item.task)} onRebuild={() => onRebuild(item.task)} onDelete={() => onDelete(item.task)} />)}</TableBody>
  </Table>;
}

export function createTaskDraftFromRequest(request: string, selectedFlow = "intelligent"): CreateTaskInitialDraft {
  const normalized = request.trim();
  const taskName = normalized.length > 80 ? `${normalized.slice(0, 77)}…` : normalized;
  return {
    requirementText: normalized,
    taskName,
    selectedFlow: selectedFlow || "intelligent",
    selectedGitConnectorId: "",
    repository: "",
    branch: "",
    documents: [],
    workItems: [],
    flowInputs: normalized ? { request: normalized } : {},
  };
}

function TaskRow({ task, workspaceId, statusLabel, en, onOpen, onRebuild, onDelete }: { task: TaskSnapshot; workspaceId: string; statusLabel: Record<TaskQueueStatus, string>; en: boolean; onOpen: () => void; onRebuild: () => void; onDelete: () => void }) {
  const { t } = useI18n();
  const personal = task.personalSubscription;
  const worknodes = task.worknodes ?? [];
  const completed = worknodes.filter((stage) => stage.status === "completed").length;
  const progress = worknodes.length === 0 ? 0 : Math.round((completed / worknodes.length) * 100);
  const active = worknodes.find((stage) => stage.status === "running") ?? [...worknodes].reverse().find((stage) => stage.status === "completed");
  const creationStep = task.creation && task.creation.status !== "succeeded" && task.creation.phase !== "done" ? creationPhase(task.creation.phase, en, t) : undefined;
  const current = (task.creation?.failure ? formatTranslatedError(t, task.creation.failure, "task.creation.failure") : undefined) ?? creationStep?.label ?? active?.title ?? (t("task.taskListPage.preparingSandbox"));
  const progressLabel = creationStep ? `${creationStep.index}/5` : `${progress}%`;
  const title = task.title;
  const mergeRequestKind = task.mergeRequest?.provider === "github" ? "PR" : "MR";
  const labels = { status: t("workflow.worknodeInspector.status"), task: t("cowork.agentCoworkRunsPage.task"), execution: t("taskQueue.execution"), repository: t("work.context"), actions: t("cowork.agentCoworkPage.actions") };
  return <TableRow className="cursor-pointer" onClick={onOpen}>
    <TableCell data-label={labels.status}><span className={cn("inline-flex items-center gap-2 whitespace-nowrap font-medium text-muted-foreground")}><span className={cn("size-1.75 shrink-0 rounded-full", task.status === "creating" && "bg-warning", task.status === "running" && "bg-info", task.status === "completed" && "bg-success", task.status === "failed" && "bg-destructive")} />{task.status === "paused" ? t("task.taskListPage.approval") : statusLabel[task.status]}</span></TableCell>
    <TableCell data-label={labels.task} className="min-w-0 overflow-hidden"><strong className="block truncate font-semibold text-foreground" title={title}>{title}</strong><small className="mt-1 block truncate text-xs text-muted-foreground">{task.taskId}</small></TableCell>
    <TableCell data-label={labels.execution} className="min-w-0 overflow-hidden">{personal ? <>
      <span className="block truncate text-foreground">{t("connectors.skybot.name")} · {t(personal.runtimeId === "pi" ? "connectors.skybot.pi" : "connectors.skybot.codex")}</span>
      <small className="mt-1 block truncate text-xs text-muted-foreground" title={personal.model}>{personal.model}</small>
    </> : <><span className="block truncate text-foreground"><span>{task.flowId}</span> · {t("taskQueue.version", { version: task.flowVersion })}</span><small className="mt-1 block truncate text-xs text-muted-foreground" title={task.creation?.failure?.message}><span>{current}</span> · <span>{progressLabel}</span> · <span>{t("workflow.interface.attempt")} {task.creation?.attempt ?? active?.attempt ?? 1}</span></small></>}</TableCell>
    <TableCell data-label={labels.repository} className="min-w-0 overflow-hidden">{personal ? <span className="block truncate" title={personal.prompt}>{personal.prompt}</span> : <><span className="flex min-w-0 items-center gap-1.5 text-foreground"><GitBranch className="shrink-0" size={13} /><span className="truncate">{task.repository}</span></span><small className="mt-1 flex min-w-0 items-center gap-2 overflow-hidden text-xs text-muted-foreground"><span className="truncate">{task.baseBranch} → fusion/{task.taskId}</span>{task.mergeRequest && <a className="inline-flex shrink-0 items-center gap-0.5 font-semibold text-muted-foreground" aria-label={t("task.taskListPage.valueValueValue", { value1: t("workflow.detail.open"), value2: mergeRequestKind, value3: task.mergeRequest.number })} href={task.mergeRequest.url} target="_blank" rel="noreferrer" onClick={(event) => event.stopPropagation()}>{mergeRequestKind} #{task.mergeRequest.number}<ArrowUpRight size={11} /></a>}</small></>}</TableCell>
    <TableCell data-label={labels.actions} className="whitespace-nowrap text-right"><TableActions><TableActionButton asChild><Link aria-label={t("environment.environmentBindingSelect.valueValue", { value1: t("workflow.detail.view"), value2: title })} onClick={(event) => event.stopPropagation()} to={`/w/${workspaceId}/tasks/${task.taskId}`}><Eye aria-hidden="true" />{t("task.taskListPage.view")}</Link></TableActionButton>{!personal && <><TableActionButton aria-label={t("environment.environmentBindingSelect.valueValue", { value1: t("workflow.detail.rebuild"), value2: title })} onClick={(event) => { event.stopPropagation(); onRebuild(); }}><RotateCcw aria-hidden="true" />{t("task.taskListPage.rebuild")}</TableActionButton><TableActionButton variant="destructive-ghost" aria-label={t("environment.environmentBindingSelect.valueValue", { value1: t("workflow.detail.delete"), value2: title })} onClick={(event) => { event.stopPropagation(); onDelete(); }}><Trash2 aria-hidden="true" />{t("task.taskListPage.delete")}</TableActionButton></>}</TableActions></TableCell>
  </TableRow>;
}

function creationPhase(phase: NonNullable<TaskSnapshot["creation"]>["phase"], en: boolean, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  const phases = {
    accepted: [1, t("task.taskListPage.accepted")],
    freezing: [2, t("task.taskListPage.freezingInputs")],
    provisioning: [3, t("task.taskListPage.provisioningSandbox")],
    waiting_ready: [4, t("task.taskListPage.waitingForRuntime")],
    starting: [5, t("task.taskListPage.startingExecution")],
    done: [5, t("task.taskListPage.created")],
  } as const;
  const [index, label] = phases[phase];
  return { index, label };
}
