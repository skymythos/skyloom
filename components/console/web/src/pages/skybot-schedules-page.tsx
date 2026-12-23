import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { adaptivePollInterval } from "../lib/query-feedback";
import {
  ChevronDown,
  MessageSquarePlus,
  Plus,
  SlidersHorizontal,
} from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { Navigate, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { listChatProjects } from "../api/chat-projects";
import type { SkybotSchedule, SkybotScheduleInput } from "../api/generated/models";
import {
  skybotScheduleCreate,
  skybotScheduleDelete,
  skybotScheduleList,
  skybotScheduleRunNow,
  skybotScheduleUpdate,
} from "../api/generated/skybot-schedules/skybot-schedules";
import { MyAiPageFrame as PageFrame, PageHeader, PageSearch, PageState, PageToolbar } from "../components/product/page";
import { SkybotScheduleDetailPanel } from "../components/skybot-schedule-detail-panel";
import {
  SkybotScheduleDeleteDialog,
  SkybotScheduleFormDialog,
  type SkybotScheduleFormSeed,
} from "../components/skybot-schedule-dialogs";
import { Alert, AlertDescription } from "../components/ui/alert";
import { Button } from "../components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { ToggleGroup, ToggleGroupItem } from "../components/ui/toggle-group";
import { useI18n } from "../components/use-i18n";
import { HTTPClientError } from "../lib/http-api";
import { createRequestId } from "../lib/request-id";
import { cn } from "../lib/utils";
import {
  scheduleToInput,
  type ScheduleSuggestionPreset,
} from "../lib/skybot-schedule-cadence";
import { SkybotScheduleListRow, SkybotScheduleSuggestionsSection } from "../components/skybot-schedules-sections";

type ScheduleFilter = "all" | "unread" | "active" | "paused" | "completed";

export function SkyBotSchedulesPage() {
  const { workspaceId = "" } = useParams();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const { t, formatError } = useI18n();
  const queryClient = useQueryClient();

  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<ScheduleFilter>("all");
  const [editing, setEditing] = useState<SkybotSchedule | null>(null);
  const [createSeed, setCreateSeed] = useState<SkybotScheduleFormSeed | null>(null);
  const [deleting, setDeleting] = useState<SkybotSchedule | null>(null);

  const selectedId = searchParams.get("schedule") ?? "";
  const redirectToGlobalInbox = searchParams.get("view") === "triage";

  useEffect(() => {
    if (searchParams.get("create") !== "1") return;
    const conversationId = searchParams.get("conversation") ?? undefined;
    setCreateSeed({
      ...(conversationId ? { conversationId, sessionMode: "thread" as const } : {}),
    });
    const next = new URLSearchParams(searchParams);
    next.delete("create");
    next.delete("conversation");
    setSearchParams(next, { replace: true });
  }, [searchParams, setSearchParams]);

  const schedulesQuery = useQuery<SkybotSchedule[]>({
    queryKey: ["skybot-schedules", workspaceId],
    enabled: Boolean(workspaceId && !redirectToGlobalInbox),
    retry: false,
    refetchIntervalInBackground: false,
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, idleMs: 30_000, maxMs: 60_000, when: (query) => Boolean(query.state.data?.some((item: { activeRunId?: string | null }) => Boolean(item.activeRunId))) }),
    queryFn: async ({ signal }) => {
      const response = await skybotScheduleList(encodeURIComponent(workspaceId), { signal });
      return response.data?.items ?? [];
    },
  });

  const projectsQuery = useQuery({
    queryKey: ["chat-projects", workspaceId, "cloud"],
    enabled: Boolean(workspaceId && !redirectToGlobalInbox),
    staleTime: 30_000,
    retry: false,
    queryFn: () => listChatProjects(workspaceId, { kind: "cloud" }),
  });

  const projects = useMemo(
    () =>
      (Array.isArray(projectsQuery.data?.items) ? projectsQuery.data.items : [])
        .filter((item) => !item.archived)
        .map((item) => ({ id: item.id, name: item.name })),
    [projectsQuery.data],
  );
  const projectNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const project of projects) map.set(project.id, project.name);
    return map;
  }, [projects]);

  const invalidateSchedules = () => {
    void queryClient.invalidateQueries({ queryKey: ["skybot-schedules", workspaceId] });
    void queryClient.invalidateQueries({ queryKey: ["skybot-schedule-triage", workspaceId] });
    void queryClient.invalidateQueries({ queryKey: ["shell-inbox-summary", workspaceId] });
    void queryClient.invalidateQueries({ queryKey: ["coordination-inbox"] });
  };

  function selectSchedule(id: string | null) {
    const next = new URLSearchParams(searchParams);
    next.delete("view");
    if (id) next.set("schedule", id);
    else next.delete("schedule");
    setSearchParams(next, { replace: true });
  }

  const createMutation = useMutation({
    mutationFn: async ({ input, runImmediately }: { input: SkybotScheduleInput; runImmediately: boolean }) => {
      const created = await skybotScheduleCreate(encodeURIComponent(workspaceId), input);
      if (runImmediately && created.data?.id) {
        await skybotScheduleRunNow(encodeURIComponent(workspaceId), encodeURIComponent(created.data.id));
      }
      return created.data;
    },
    onSuccess: (created) => {
      setCreateSeed(null);
      if (created?.id) selectSchedule(created.id);
      invalidateSchedules();
    },
  });

  const updateMutation = useMutation({
    mutationFn: async ({ id, input, runImmediately }: { id: string; input: SkybotScheduleInput; runImmediately: boolean }) => {
      const updated = await skybotScheduleUpdate(encodeURIComponent(workspaceId), encodeURIComponent(id), input);
      if (runImmediately) {
        await skybotScheduleRunNow(encodeURIComponent(workspaceId), encodeURIComponent(id));
      }
      return updated.data;
    },
    onSuccess: () => {
      setEditing(null);
      invalidateSchedules();
    },
  });

  const toggleMutation = useMutation({
    meta: { feedback: { error: "skybot.schedules.operationFailed" } },
    mutationFn: (schedule: SkybotSchedule) =>
      skybotScheduleUpdate(
        encodeURIComponent(workspaceId),
        encodeURIComponent(schedule.id),
        scheduleToInput(schedule, { enabled: !schedule.enabled }),
      ),
    onSuccess: invalidateSchedules,
  });

  const runNowMutation = useMutation({
    meta: { feedback: { success: "skybot.schedules.runTriggered", error: "skybot.schedules.operationFailed" } },
    mutationFn: (schedule: SkybotSchedule) =>
      skybotScheduleRunNow(encodeURIComponent(workspaceId), encodeURIComponent(schedule.id)),
    onSuccess: (_res, schedule) => {
      invalidateSchedules();
      void queryClient.invalidateQueries({ queryKey: ["skybot-schedule-runs", workspaceId, schedule.id] });
    },
  });

  const deleteMutation = useMutation({
    meta: { feedback: { success: "skybot.schedules.deleted", error: "skybot.schedules.operationFailed" } },
    mutationFn: (schedule: SkybotSchedule) =>
      skybotScheduleDelete(encodeURIComponent(workspaceId), encodeURIComponent(schedule.id)),
    onSuccess: (_res, schedule) => {
      setDeleting(null);
      if (selectedId === schedule.id) selectSchedule(null);
      invalidateSchedules();
    },
  });

  const allItems = useMemo(() => schedulesQuery.data ?? [], [schedulesQuery.data]);
  const totalUnread = useMemo(() => allItems.reduce((sum, item) => sum + (item.unreadCount ?? 0), 0), [allItems]);

  useEffect(() => {
    if (!workspaceId || !schedulesQuery.data) return;
    queryClient.setQueryData(["skybot-schedule-triage", workspaceId, "unread"], totalUnread);
  }, [queryClient, schedulesQuery.data, totalUnread, workspaceId]);

  const filteredItems = useMemo(() => {
    const query = search.trim().toLocaleLowerCase();
    return allItems.filter((item) => {
      if (filter === "unread" && !(item.unreadCount > 0)) return false;
      if (filter === "active" && (!item.enabled || item.status === "completed")) return false;
      if (filter === "paused" && (item.enabled || item.status === "completed")) return false;
      if (filter === "completed" && item.status !== "completed") return false;
      if (!query) return true;
      const projectName = item.projectId ? (projectNameById.get(item.projectId) ?? item.projectId) : "";
      return `${item.name} ${item.prompt} ${item.latestRunTitle ?? ""} ${item.latestRunSummary ?? ""} ${item.cronExpr ?? ""} ${projectName}`
        .toLocaleLowerCase()
        .includes(query);
    });
  }, [allItems, filter, projectNameById, search]);

  const selectedSchedule = useMemo(
    () => allItems.find((item) => item.id === selectedId) ?? null,
    [allItems, selectedId],
  );

  function openCreateWithChat() {
    const params = new URLSearchParams({
      mode: "agent",
      new: "1",
      draft: createRequestId(),
      prompt: t("skybot.schedules.createChatPrompt"),
    });
    navigate(`/w/${encodeURIComponent(workspaceId)}/chat?${params.toString()}`);
  }

  function openSuggestion(preset: ScheduleSuggestionPreset) {
    createMutation.reset();
    setCreateSeed({
      name: t(preset.titleKey),
      prompt: t(preset.promptKey),
      cadence: preset.cadence,
      sessionMode: preset.sessionMode,
      autoArchive: preset.autoArchive,
    });
  }

  if (redirectToGlobalInbox) {
    return <Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/inbox?view=triage`} />;
  }

  const now = new Date();

  return (
    <PageFrame variant="workbench" className="min-h-0 [&>[data-slot=page-header]]:shrink-0">
      <PageHeader
        title={t("skybot.schedules.pageTitle")}
        description={t("skybot.schedules.pageDesc")}
        actions={
          <div className="inline-flex items-center">
            <Button
              type="button"
              size="sm"
              className="rounded-r-none"
              onClick={() => {
                createMutation.reset();
                setCreateSeed({});
              }}
            >
              <Plus className="size-3.5" aria-hidden="true" />
              {t("skybot.schedules.createAction")}
            </Button>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  type="button"
                  size="sm"
                  className="rounded-l-none border-l border-primary-foreground/20 px-2"
                  aria-label={t("skybot.schedules.createMoreAria")}
                >
                  <ChevronDown className="size-3.5" aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuItem onSelect={openCreateWithChat}>
                  <MessageSquarePlus className="size-4" aria-hidden="true" />
                  {t("skybot.schedules.createWithChat")}
                </DropdownMenuItem>
                <DropdownMenuItem
                  onSelect={() => {
                    createMutation.reset();
                    setCreateSeed({});
                  }}
                >
                  <SlidersHorizontal className="size-4" aria-hidden="true" />
                  {t("skybot.schedules.createManual")}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        }
      />

      <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
        {allItems.length > 0 && (
          <PageToolbar className="shrink-0 border-t border-border pt-4 pb-2">
            <PageSearch
              label={t("skybot.schedules.searchLabel")}
              placeholder={t("skybot.schedules.searchPlaceholder")}
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
            <ToggleGroup
              type="single"
              value={filter}
              onValueChange={(val) => {
                if (val) setFilter(val as ScheduleFilter);
              }}
            >
              <ToggleGroupItem value="all">{t("skybot.schedules.filterAll")}</ToggleGroupItem>
              {totalUnread > 0 && (
                <ToggleGroupItem value="unread">
                  {t("skybot.schedules.filterUnread", { count: totalUnread })}
                </ToggleGroupItem>
              )}
              <ToggleGroupItem value="active">{t("skybot.schedules.filterActive")}</ToggleGroupItem>
              <ToggleGroupItem value="paused">{t("skybot.schedules.filterPaused")}</ToggleGroupItem>
              <ToggleGroupItem value="completed">{t("skybot.schedules.filterCompleted")}</ToggleGroupItem>
            </ToggleGroup>
          </PageToolbar>
        )}

        <div className="@container/split flex min-h-0 flex-1 overflow-hidden">
          <div className={cn("@container min-h-0 min-w-0 flex-1 overflow-y-auto py-5 pb-10", selectedSchedule && "pr-5")}>
            {runNowMutation.error instanceof HTTPClientError && runNowMutation.error.status === 409 && (
              <Alert variant="warning" className="mb-3">
                <AlertDescription className="text-xs">{t("skybot.schedules.conflictRunning")}</AlertDescription>
              </Alert>
            )}
            {schedulesQuery.isPending ? (
              <PageState kind="loading" title={t("common.loading")} />
            ) : schedulesQuery.isError ? (
              <PageState
                kind="error"
                title={formatError(schedulesQuery.error, "skybot.schedules.loadError")}
                action={
                  <Button type="button" size="sm" variant="outline" onClick={() => void schedulesQuery.refetch()}>
                    {t("common.retry")}
                  </Button>
                }
              />
            ) : allItems.length === 0 ? (
              <PageState
                kind="empty"
                size="compact"
                title={t("skybot.schedules.emptyTitle")}
                description={t("skybot.schedules.emptyDesc")}
                action={
                  <Button type="button" size="sm" variant="outline" onClick={openCreateWithChat}>
                    <MessageSquarePlus className="size-3.5" aria-hidden="true" />
                    {t("skybot.schedules.createWithChat")}
                  </Button>
                }
              />
            ) : filteredItems.length === 0 ? (
              <PageState kind="empty" size="compact" title={t("skybot.schedules.emptyFiltered")} />
            ) : (
              <div role="list" aria-label={t("skybot.schedules.listAria")} className="divide-y divide-border-soft">
                {filteredItems.map((item) => (
                  <SkybotScheduleListRow
                    key={item.id}
                    item={item}
                    selected={item.id === selectedId}
                    projectLabel={item.projectId ? (projectNameById.get(item.projectId) ?? item.projectId) : ""}
                    now={now}
                    togglePending={toggleMutation.isPending}
                    runNowPending={runNowMutation.isPending}
                    onSelect={() => selectSchedule(item.id)}
                    onToggle={() => toggleMutation.mutate(item)}
                    onRunNow={() => runNowMutation.mutate(item)}
                    onEdit={() => {
                      updateMutation.reset();
                      setEditing(item);
                    }}
                    onDelete={() => setDeleting(item)}
                  />
                ))}
              </div>
            )}

            <SkybotScheduleSuggestionsSection onSelectSuggestion={openSuggestion} />
          </div>

          {selectedSchedule && (
            <SkybotScheduleDetailPanel
              workspaceId={workspaceId}
              schedule={selectedSchedule}
              runBusy={runNowMutation.isPending}
              toggleBusy={toggleMutation.isPending}
              onRunNow={() => runNowMutation.mutate(selectedSchedule)}
              onEdit={() => {
                updateMutation.reset();
                setEditing(selectedSchedule);
              }}
              onToggleEnabled={() => toggleMutation.mutate(selectedSchedule)}
              onDelete={() => setDeleting(selectedSchedule)}
              onClose={() => selectSchedule(null)}
            />
          )}
        </div>
      </div>

      {createSeed !== null && (
        <SkybotScheduleFormDialog
          workspaceId={workspaceId}
          projects={projects}
          seed={createSeed}
          busy={createMutation.isPending}
          error={createMutation.error}
          onClose={() => {
            createMutation.reset();
            setCreateSeed(null);
          }}
          onSubmit={(input, runImmediately) => createMutation.mutate({ input, runImmediately })}
        />
      )}

      {editing && (
        <SkybotScheduleFormDialog
          workspaceId={workspaceId}
          projects={projects}
          initial={editing}
          busy={updateMutation.isPending}
          error={updateMutation.error}
          onClose={() => {
            updateMutation.reset();
            setEditing(null);
          }}
          onDelete={() => {
            const target = editing;
            setEditing(null);
            setDeleting(target);
          }}
          onSubmit={(input, runImmediately) => updateMutation.mutate({ id: editing.id, input, runImmediately })}
        />
      )}

      {deleting && (
        <SkybotScheduleDeleteDialog
          schedule={deleting}
          busy={deleteMutation.isPending}
          onClose={() => setDeleting(null)}
          onConfirm={() => deleteMutation.mutate(deleting)}
        />
      )}
    </PageFrame>
  );
}
