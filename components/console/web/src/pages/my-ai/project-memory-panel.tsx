import { CursorPagination, useCursorPagination } from "../../components/cursor-pagination";
import { useEffect, useMemo, useReducer, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";
import { ExternalLink, FolderGit2, History, MessagesSquare, Pencil, Plus, Trash2 } from "lucide-react";
import {
  deleteChatProjectMemory,
  listChatProjectMemories,
  listChatProjects,
  upsertChatProjectMemory,
  type ChatProject,
  type ChatProjectMemory,
} from "../../api/chat-projects";
import { ProjectMemoryHistoryDialog } from "../../features/project-memory/project-memory-history-dialog";
import { ApiClientError, isResourceAccessError } from "../../api/errors";
import { ResourceActionLink } from "../../components/resource-actions";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Tabs, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { Textarea } from "../../components/ui/textarea";
import { useI18n } from "../../components/use-i18n";
import { useProjectCommandIdentity } from "../../components/use-project-command-identity";
import { useClientDraftScope, type ClientDraftScope } from "../../lib/client-draft-scope";
import { formatTranslatedError } from "../../lib/i18n-errors";
import { cn } from "../../lib/utils";
import type { ColleagueScope } from "../../store/colleague-store";
import { QueryError } from "./query-error";

type ProjectMemoryDraft = {
  editingId?: string;
  revision: number;
  disabled?: boolean;
  title: string;
  content: string;
  conflict: boolean;
};

const projectMemoryDrafts = new WeakMap<ClientDraftScope, Map<string, ProjectMemoryDraft>>();

function draftStoreFor(scope: ClientDraftScope) {
  let store = projectMemoryDrafts.get(scope);
  if (!store) {
    store = new Map();
    projectMemoryDrafts.set(scope, store);
    scope.onClear(() => {
      store?.clear();
      projectMemoryDrafts.delete(scope);
    });
  }
  return store;
}

function emptyDraft(): ProjectMemoryDraft {
  return { revision: 0, title: "", content: "", conflict: false };
}

function draftMapKey(scope: ColleagueScope, projectId: string) {
  return `${scope.ownerId}:${scope.workspaceId}:${projectId}`;
}

function projectAgentsHref(workspaceId: string, project: ChatProject) {
  const search = new URLSearchParams({
    mode: "agent",
    project: project.id,
    projectSettings: "agents",
    ...(project.mainConversationId ? { conversation: project.mainConversationId } : {}),
  });
  return `/w/${encodeURIComponent(workspaceId)}/chat?${search}`;
}

function projectMemoryChatHref(workspaceId: string, projectId: string, conversationId: string) {
  const search = new URLSearchParams({
    mode: "agent",
    project: projectId,
    conversation: conversationId,
  });
  return `/w/${encodeURIComponent(workspaceId)}/chat?${search}`;
}

export function ProjectMemoryPanel({ scope }: { scope: ColleagueScope }) {
  const { t } = useI18n();
  const [params, setParams] = useSearchParams();
  const queryClient = useQueryClient();
  const projectsQuery = useQuery({
    queryKey: ["chat-projects", scope.ownerId, scope.workspaceId, "skybot-memory"],
    queryFn: () => listChatProjects(scope.workspaceId),
    retry: false,
    gcTime: 0,
  });

  useEffect(
    () => () => {
      void queryClient.cancelQueries({ queryKey: ["chat-projects", scope.ownerId, scope.workspaceId, "skybot-memory"] });
    },
    [queryClient, scope.ownerId, scope.workspaceId],
  );

  const activeProjects = useMemo(
    () => (projectsQuery.data?.items ?? []).filter((item) => !item.archived),
    [projectsQuery.data],
  );
  const requestedProjectId = params.get("project") ?? "";
  const activeProject = activeProjects.find((item) => item.id === requestedProjectId) ?? activeProjects[0];

  useEffect(() => {
    if (!activeProject || requestedProjectId === activeProject.id) return;
    setParams((current) => {
      const next = new URLSearchParams(current);
      next.set("project", activeProject.id);
      return next;
    }, { replace: true });
  }, [activeProject, requestedProjectId, setParams]);

  function selectProject(projectId: string) {
    if (!projectId || projectId === activeProject?.id) return;
    setParams((current) => {
      const next = new URLSearchParams(current);
      next.set("tab", "memory");
      next.set("memorySource", "project");
      next.delete("memoryId");
      next.delete("memoryScope");
      next.set("project", projectId);
      return next;
    });
  }

  return (
    <section aria-label={t("skybot.memory.projectRegion")} className="min-w-0 space-y-4">
      {projectsQuery.isPending && <p role="status" className="text-sm text-muted-foreground">{t("common.loading")}</p>}
      {projectsQuery.isError && <QueryError error={projectsQuery.error} retry={() => void projectsQuery.refetch()} />}
      {projectsQuery.isSuccess && activeProjects.length === 0 && (
        <div className="flex min-h-48 flex-col items-center justify-center gap-3 rounded-2xl border border-dashed border-border bg-muted/15 p-6 text-center">
          <FolderGit2 aria-hidden="true" className="size-7 text-muted-foreground" />
          <h3 className="text-sm font-semibold">{t("skybot.memory.projectEmpty")}</h3>
          <p className="max-w-md text-xs leading-5 text-muted-foreground">{t("skybot.memory.projectEmptyDescription")}</p>
          <ResourceActionLink tone="primary" to={`/w/${encodeURIComponent(scope.workspaceId)}/chat?mode=agent`}>
            {t("skybot.memory.projectGoChat")}
          </ResourceActionLink>
        </div>
      )}
      {activeProject && (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <Tabs value={activeProject.id} activationMode="manual" onValueChange={selectProject} className="min-w-0 max-w-full">
              <TabsList className="max-w-full overflow-x-auto whitespace-nowrap" aria-label={t("skybot.memory.projectSelectorLabel")}>
                {activeProjects.map((project) => (
                  <TabsTrigger key={project.id} value={project.id}>
                    {project.name}
                  </TabsTrigger>
                ))}
              </TabsList>
            </Tabs>
            <ResourceActionLink to={projectAgentsHref(scope.workspaceId, activeProject)}>
              <ExternalLink aria-hidden="true" className="size-3.5" />
              {t("skybot.memory.openProjectAgents")}
            </ResourceActionLink>
          </div>
          <ScopedProjectMemoryBody key={draftMapKey(scope, activeProject.id)} scope={scope} project={activeProject} />
        </div>
      )}
    </section>
  );
}

function ScopedProjectMemoryBody({ scope, project }: { scope: ColleagueScope; project: ChatProject }) {
  const { t, formatDateTime } = useI18n();
  const draftScope = useClientDraftScope(scope.workspaceId);
  const store = draftStoreFor(draftScope);
  const key = draftMapKey(scope, project.id);
  const [draft, setDraftState] = useState<ProjectMemoryDraft>(() => store.get(key) ?? emptyDraft());
  const [historyTarget, setHistoryTarget] = useReducer((_cur: ChatProjectMemory | undefined, next: ChatProjectMemory | undefined) => next, undefined);
  const command = useProjectCommandIdentity();

  useEffect(() => {
    setDraftState(store.get(key) ?? emptyDraft());
  }, [store, key]);

  function updateDraft(next: ProjectMemoryDraft) {
    store.set(key, next);
    setDraftState(next);
  }

  const paging = useCursorPagination(key);
  const memoriesQuery = useQuery({
    queryKey: ["chat-project-memories", scope.ownerId, scope.workspaceId, project.id, paging.cursor],
    queryFn: ({signal}) => listChatProjectMemories(scope.workspaceId, project.id, {cursor: paging.cursor}, signal),
    retry: false,
    gcTime: 0,
  });

  const payload = {
    workspaceId: scope.workspaceId,
    projectId: project.id,
    id: draft.editingId,
    title: draft.title.trim(),
    content: draft.content.trim(),
    disabled: draft.disabled,
    expectedRevision: draft.editingId ? draft.revision : 0,
  };

  const saveMutation = useMutation({
    mutationFn: () => upsertChatProjectMemory({ ...payload, idempotencyKey: command.key("memory-editor", payload) }),
    onSuccess: () => {
      command.reset("memory-editor");
      updateDraft(emptyDraft());
      void memoriesQuery.refetch();
    },
    onError: (error) => {
      if (isResourceAccessError(error)) {
        store.delete(key);
        draftScope.clear();
        return;
      }
      if (error instanceof ApiClientError && error.status === 409) {
        const current = store.get(key) ?? draft;
        updateDraft({ ...current, conflict: true });
      }
    },
  });

  const toggleMutation = useMutation({
    mutationFn: (item: ChatProjectMemory) => {
      const togglePayload = {
        workspaceId: scope.workspaceId,
        projectId: project.id,
        id: item.id,
        title: item.title,
        content: item.content,
        disabled: !item.disabled,
        expectedRevision: item.revision,
      };
      return upsertChatProjectMemory({ ...togglePayload, idempotencyKey: command.key(`memory-toggle:${item.id}`, togglePayload) });
    },
    onSuccess: (_next, item) => {
      command.reset(`memory-toggle:${item.id}`);
      void memoriesQuery.refetch();
    },
    onError: (error) => {
      if (error instanceof ApiClientError && error.status === 409) {
        const current = store.get(key) ?? draft;
        updateDraft({ ...current, conflict: true });
      }
    },
  });

  const removeMutation = useMutation({
    mutationFn: (item: ChatProjectMemory) => {
      const deletePayload = {
        workspaceId: scope.workspaceId,
        projectId: project.id,
        id: item.id,
        expectedRevision: item.revision,
      };
      return deleteChatProjectMemory({ ...deletePayload, idempotencyKey: command.key(`memory-delete:${item.id}`, deletePayload) });
    },
    onSuccess: (_next, item) => {
      command.reset(`memory-delete:${item.id}`);
      if (draft.editingId === item.id) updateDraft(emptyDraft());
      void memoriesQuery.refetch();
    },
    onError: (error) => {
      if (error instanceof ApiClientError && error.status === 409) {
        const current = store.get(key) ?? draft;
        updateDraft({ ...current, conflict: true });
      }
    },
  });

  async function reloadLatest() {
    const result = await memoriesQuery.refetch();
    if (result.isError) return;
    const items = result.data?.items ?? [];
    const current = store.get(key) ?? draft;
    const latest = current.editingId ? items.find((item) => item.id === current.editingId) : undefined;
    if (current.editingId && !latest) return;
    updateDraft({
      ...current,
      revision: latest ? latest.revision : 0,
      disabled: latest ? latest.disabled : current.disabled,
      conflict: false,
    });
    saveMutation.reset();
    toggleMutation.reset();
    removeMutation.reset();
  }

  const busy = saveMutation.isPending || toggleMutation.isPending || removeMutation.isPending;
  const items = memoriesQuery.data?.items ?? [];
  const enabledCount = items.filter((item) => !item.disabled).length;
  const activeError = saveMutation.error ?? toggleMutation.error ?? removeMutation.error;

  return (
    <div className="space-y-4">
      <div role="note" className="rounded-lg border border-border bg-muted/40 px-3 py-2 text-xs leading-5 text-muted-foreground">
        {t("skybot.memory.projectIsolationNote", { name: project.name })}
      </div>

      <div className="grid gap-3 rounded-xl border border-border p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-semibold">
            {draft.editingId ? t("skybot.memory.editTitle") : t("skybot.memory.addTitle")}
          </h3>
          {draft.editingId && (
            <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => updateDraft(emptyDraft())}>
              {t("skybot.memory.cancelEdit")}
            </Button>
          )}
        </div>
        <Input
          aria-label={t("skybot.memory.titleLabel")}
          placeholder={t("skybot.memory.titlePlaceholder")}
          value={draft.title}
          disabled={busy}
          onChange={(event) => updateDraft({ ...draft, title: event.target.value })}
        />
        <Textarea
          aria-label={t("skybot.memory.contentLabel")}
          placeholder={t("skybot.memory.contentPlaceholder")}
          value={draft.content}
          disabled={busy}
          rows={3}
          onChange={(event) => updateDraft({ ...draft, content: event.target.value })}
        />
        {draft.conflict && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-warning bg-warning-soft px-3 py-2 text-xs">
            <p role="alert" className="min-w-0 flex-1 text-warning">{t("skybot.memory.conflictNotice")}</p>
            <Button type="button" size="sm" variant="outline" onClick={() => void reloadLatest()}>
              {t("skybot.memory.conflictReload")}
            </Button>
          </div>
        )}
        {activeError && !draft.conflict && (
          <p role="alert" className="text-xs text-destructive">{formatTranslatedError(t, activeError)}</p>
        )}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-xs text-muted-foreground">
            {memoriesQuery.isSuccess ? t("skybot.memory.countSummary", { total: items.length, enabled: enabledCount }) : null}
          </span>
          <Button
            type="button"
            size="sm"
            disabled={!draft.title.trim() || !draft.content.trim() || draft.conflict || busy}
            onClick={() => saveMutation.mutate()}
          >
            {!draft.editingId && <Plus aria-hidden="true" className="size-3.5" />}
            {draft.editingId ? t("skybot.memory.saveAction") : t("skybot.memory.createAction")}
          </Button>
        </div>
      </div>

      {memoriesQuery.isPending && <p role="status" className="text-sm text-muted-foreground">{t("common.loading")}</p>}
      {memoriesQuery.isError && <QueryError error={memoriesQuery.error} retry={() => void memoriesQuery.refetch()} />}
      {memoriesQuery.isSuccess && items.length === 0 && (
        <p className="py-4 text-sm text-muted-foreground">{t("skybot.memory.listEmpty")}</p>
      )}
      {items.length > 0 && (
        <div className="divide-y divide-border rounded-xl border border-border">
          {items.map((item) => (
            <article key={item.id} className={cn("space-y-2 p-4", item.disabled && "opacity-70")}>
              <div className="flex flex-wrap items-start justify-between gap-2">
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <h4 className="min-w-0 break-words text-sm font-semibold">{item.title}</h4>
                    {item.disabled && <Badge tone="muted">{t("skybot.memory.disabledBadge")}</Badge>}
                    {item.sourceStatus === "manual" ? (
                      <Badge tone="muted">{t("skybot.memory.manualBadge")}</Badge>
                    ) : (
                      <Badge tone="info">{t("skybot.memory.fromConversation")}</Badge>
                    )}
                    <time className="text-xs text-muted-foreground">{formatDateTime(item.updatedAt)}</time>
                  </div>
                  <p className="whitespace-pre-wrap break-words text-sm leading-6 text-muted-foreground">{item.content}</p>
                </div>
                <div className="flex shrink-0 flex-wrap items-center gap-1">
                  {item.sourceConversationId && item.sourceStatus !== "unavailable" && (
                    <Link
                      to={projectMemoryChatHref(scope.workspaceId, project.id, item.sourceConversationId)}
                      className="inline-flex h-8 items-center gap-1 rounded-full px-2.5 text-xs font-medium text-muted-foreground hover:bg-surface-hover hover:text-foreground"
                    >
                      <MessagesSquare aria-hidden="true" className="size-3.5" />
                      {t("skybot.memory.sourceConversation")}
                    </Link>
                  )}
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    disabled={busy}
                    onClick={() => updateDraft({ editingId: item.id, revision: item.revision, disabled: item.disabled, title: item.title, content: item.content, conflict: false })}
                  >
                    <Pencil aria-hidden="true" className="size-3.5" />
                    {t("skybot.memory.editAction")}
                  </Button>
                  <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => setHistoryTarget(item)}>
                    <History aria-hidden="true" className="size-3.5" />
                    {t("memory.actions.history")}
                  </Button>
                  <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => toggleMutation.mutate(item)}>
                    {item.disabled ? t("skybot.memory.enableAction") : t("skybot.memory.disableAction")}
                  </Button>
                  <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => removeMutation.mutate(item)}>
                    <Trash2 aria-hidden="true" className="size-3.5" />
                    {t("skybot.memory.deleteAction")}
                  </Button>
                </div>
              </div>
            </article>
          ))}
        </div>
      )}
      <CursorPagination page={paging.page} nextCursor={memoriesQuery.data?.nextCursor} busy={memoriesQuery.isFetching} onPrevious={paging.previous} onNext={() => paging.next(memoriesQuery.data?.nextCursor ?? "")} />
      {historyTarget && (
        <ProjectMemoryHistoryDialog
          workspaceId={scope.workspaceId}
          projectId={project.id}
          memory={historyTarget}
          onClose={() => setHistoryTarget(undefined)}
          onRestored={(restored) => {
            setHistoryTarget(undefined);
            if (draft.editingId === restored.id) {
              updateDraft({ editingId: restored.id, revision: restored.revision, disabled: restored.disabled, title: restored.title, content: restored.content, conflict: false });
            }
            void memoriesQuery.refetch();
          }}
        />
      )}
    </div>
  );
}
