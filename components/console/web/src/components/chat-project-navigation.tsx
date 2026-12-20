import { isChatAgentServerUnavailable } from "../lib/agent-conversation-availability";
import { countSidebarStatuses, sidebarAccessDenied, sidebarConversationStatus, sortSidebarConversations } from "../lib/sidebar-thread-status";
import { useConsoleStateMutation as useMutation, useConsoleStateQueryClient as useQueryClient } from "./console-state-provider";
import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { Archive, Plus, X } from "lucide-react";
import { useLocation, useNavigate } from "react-router-dom";
import { archiveQuickChatConversation, type ArchivedQuickChatsPage } from "../api/chat-conversation-archive";
import { chatLocationHref } from "../lib/chat-location";
import { executionEnvironmentKey, parseExecutionEnvironment } from "../lib/execution-environment";
import type { ChatProject } from "../api/chat-projects";
import { useChatNavigationData } from "./skybot-conversation-actions";
import type { ChatConversation } from "../lib/types";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { sidebarItemVariants } from "./ui/sidebar-item";
import { cn } from "../lib/utils";
import { ChatConversationRow } from "./chat-conversation-row";
import { ChatNavigationSection, ProjectNavigationGroup } from "./chat-navigation-section";
import { ProjectRestoreButton } from "./project-restore-button";
import { SidebarStatusBadges } from "./sidebar-status-presentation";
import type { SessionCreationInitial } from "./session-creation-dialog";

type Props = { workspaceId: string; userId?: string; en: boolean; search: string; cloudEnvironmentAvailable?: boolean };
type ArchivedNotice = { kind: "project"; id: string } | { kind: "conversation"; conversation: ChatConversation };

const ProjectMemoryDialog = lazy(() => import("./project-memory-dialog").then((module) => ({ default: module.ProjectMemoryDialog })));
const ProjectSettingsDialog = lazy(() => import("./chat-project-dialogs").then((module) => ({ default: module.ProjectSettingsDialog })));
const ProjectArchiveDialog = lazy(() => import("./project-archive-dialog").then((module) => ({ default: module.ProjectArchiveDialog })));
const SessionCreationDialog = lazy(() => import("./session-creation-dialog").then((module) => ({ default: module.SessionCreationDialog })));
const cloudEnvironment = { kind: "cloud" } as const;
const environmentKey = executionEnvironmentKey(cloudEnvironment);

export function ChatProjectNavigation(props: Props) {
  const { t } = useI18n();
  const location = useLocation();
  if (parseExecutionEnvironment(new URLSearchParams(location.search).get("environment")).kind === "machine") {
    return <p role="status" className="mt-3 px-2 text-xs text-muted-foreground">{t("environment.cloudOnly.disabled")}</p>;
  }
  return <CloudProjectNavigation key={`${props.workspaceId}:${props.userId ?? ""}`} {...props} />;
}

function groupConversationsByProject(items: ChatConversation[], selectedConversationId?: string | null) {
  const quick: ChatConversation[] = [];
  const byProject = new Map<string, ChatConversation[]>();
  for (const item of items) {
    if (item.type === "assistant_chat" || item.archived) continue;
    const emptyPrepared = item.id !== selectedConversationId && item.projectRole !== "main" && !item.lastTurnStatus && !item.runningTurnCount && !item.lastMessagePreview && item.id.startsWith("chat-prepared-");
    if (emptyPrepared) continue;
    if (item.projectId) {
      const list = byProject.get(item.projectId);
      if (list) list.push(item);
      else byProject.set(item.projectId, [item]);
    } else if (!item.threadId) {
      quick.push(item);
    }
  }
  return { quickConversations: sortSidebarConversations(quick), projectConversations: byProject };
}

function CloudProjectNavigation({ workspaceId, userId, en, search, cloudEnvironmentAvailable = true }: Props) {
  const { t } = useI18n();
  const location = useLocation();
  const navigate = useNavigate();
  const client = useQueryClient();
  const [archiveTarget, setArchiveTarget] = useState<ChatProject>();
  const [archivedNotice, setArchivedNotice] = useState<ArchivedNotice>();
  const archiveEntry = useRef<HTMLButtonElement>(null);
  const archiveFocus = useRef<HTMLElement | null>(null);
  const navigationRegion = useRef<HTMLDivElement>(null);
  const [creation, setCreation] = useState<SessionCreationInitial>();
  const [settings, setSettings] = useState<{ project: ChatProject; initialTab?: "general" | "agents" | "repositories" }>();
  const { projects, conversations, archivedConversations } = useChatNavigationData(workspaceId, userId, cloudEnvironmentAvailable);
  const params = new URLSearchParams(search);
  const selectedConversationId = params.get("conversation");
  const selectedConversation = conversations.data?.find((item) => item.id === selectedConversationId);
  const currentProjectId = selectedConversation?.projectId ?? params.get("project");
  const allProjects = cloudEnvironmentAvailable && !sidebarAccessDenied(projects.error) ? projects.data?.items ?? [] : [];
  const visibleConversations = cloudEnvironmentAvailable && !sidebarAccessDenied(conversations.error) ? conversations.data ?? [] : [];
  const owner = userId ?? allProjects[0]?.userId ?? conversations.data?.[0]?.userId;
  const targetMemoryId = params.get("memoryId");
  const memoryProject = targetMemoryId || params.get("memory") === "1" ? allProjects.find((item) => item.id === params.get("project")) : undefined;
  const archivedProjects = useMemo(() => allProjects.filter((project) => project.archived), [allProjects]);
  const noticeProject = archivedNotice?.kind === "project" ? archivedProjects.find((project) => project.id === archivedNotice.id) : undefined;
  const projectsColdCached = Boolean(projects.data && isChatAgentServerUnavailable(projects.error));
  const conversationsColdCached = Boolean(conversations.data && isChatAgentServerUnavailable(conversations.error));
  const navigationLoadError = (projects.isError && !projectsColdCached) || (conversations.isError && !conversationsColdCached);
  const { quickConversations, projectConversations } = useMemo(() => groupConversationsByProject(visibleConversations, selectedConversationId), [visibleConversations, selectedConversationId]);
  const quickCounts = useMemo(
    () => countSidebarStatuses(quickConversations.map((item) => sidebarConversationStatus(item))),
    [quickConversations],
  );
  useEffect(() => {
    if (!cloudEnvironmentAvailable || sidebarAccessDenied(projects.error)) {
      setArchiveTarget(undefined);
      setArchivedNotice(undefined);
    }
  }, [cloudEnvironmentAvailable, projects.error]);
  useEffect(() => { if (memoryProject) setSettings(undefined); }, [memoryProject?.id]);
  const updateCache = (project: ChatProject) => {
    client.setQueryData(["chat-projects", workspaceId, environmentKey, userId], (current: { items: ChatProject[]; total: number } | undefined) => {
      const items = current?.items ?? [];
      const exists = items.some((item) => item.id === project.id);
      return { items: exists ? items.map((item) => (item.id === project.id ? project : item)) : [...items, project], total: (current?.total ?? 0) + Number(!exists) };
    });
  };
  const onRestored = async (project: ChatProject) => {
    await client.cancelQueries({ queryKey: ["chat-projects", workspaceId, environmentKey, userId] });
    updateCache(project);
    setArchivedNotice((current) => (current?.kind === "project" && current.id === project.id ? undefined : current));
  };
  const sectionKey = (section: string) => (owner ? `fusion-chat-section-collapsed:${JSON.stringify([owner, workspaceId, environmentKey, section])}` : undefined);
  const groups = { projects: allProjects.filter((project) => !project.archived) };
  const activePath = `${location.key}:${search}`;
  const archivedViewActive = params.get("mode") === "agent" && params.get("view") === "archived";
  const archivedCountReady = Boolean(projects.data || archivedConversations.data);
  const archivedTotalCount = archivedProjects.length + (archivedConversations.data?.total ?? 0);

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2">
      <div
        className="min-h-0 flex-1 overflow-y-auto outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
        ref={navigationRegion}
        data-slot="chat-project-scroll"
        role="region"
        aria-label={t("chat.chatProjectNavigation.projectAndSessionList")}
        tabIndex={0}
      >
        {!cloudEnvironmentAvailable && (
          <p className="mb-2 px-2 text-xs text-muted-foreground">{t("chat.chatProjectNavigation.cloudProjectsCanBeUsedAfterThe")}</p>
        )}
        {cloudEnvironmentAvailable && (projects.isLoading || conversations.isLoading) && (
          <p role="status" className="px-2 text-xs text-muted-foreground">{t("chat.chatProjectNavigation.loadingProjects")}</p>
        )}
        {cloudEnvironmentAvailable && navigationLoadError && (
          <div role="alert" className="flex flex-wrap items-center gap-2 px-2 text-xs text-destructive">
            <span>{(projects.data || conversations.data) && !sidebarAccessDenied(projects.error) && !sidebarAccessDenied(conversations.error) ? t("chat.sidebar.stale") : t("chat.chatProjectNavigation.unableToLoadProjects")}</span>
            <Button size="sm" variant="outline" onClick={() => { void projects.refetch(); void conversations.refetch(); }}>{t("chat.sidebar.reload")}</Button>
          </div>
        )}
        <ChatNavigationSection
          key={`quick:${owner ?? ""}`}
          title={t("chat.navigation.quickChats")}
          section="quick-chats"
          storageKey={sectionKey("quick")}
          revealKey={selectedConversationId && !currentProjectId ? activePath : undefined}
          badges={
            <SidebarStatusBadges
              counts={quickCounts}
              labels={{
                failed: (count) => t("chat.sidebar.quickFailedCount", { count }),
                approval: (count) => t("chat.sidebar.quickApprovalCount", { count }),
                waiting: (count) => t("chat.sidebar.quickWaitingCount", { count }),
                running: (count) => t("chat.sidebar.quickRunningCount", { count }),
              }}
            />
          }
        >
          <QuickConversations
            items={quickConversations}
            en={en}
            loaded={conversations.isSuccess || Boolean(conversations.data)}
            onArchived={(archived) => setArchivedNotice({ kind: "conversation", conversation: archived })}
          />
        </ChatNavigationSection>
        <ChatNavigationSection
          key={`projects:${owner ?? ""}`}
          title={t("chat.navigation.projects")}
          section="projects"
          storageKey={sectionKey("projects")}
          revealKey={currentProjectId ? activePath : undefined}
          action={<NavigationCreateButton scene="project" disabled={!cloudEnvironmentAvailable || !userId} onClick={() => setCreation({ scene: "project" })} />}
        >
          {groups.projects.map((project) => (
            <ProjectNavigationGroup
              key={`${project.userId}:${workspaceId}:${environmentKey}:${project.id}`}
              project={project}
              workspaceId={workspaceId}
              environmentKey={environmentKey}
              en={en}
              items={projectConversations.get(project.id) ?? []}
              current={currentProjectId === project.id}
              revealKey={currentProjectId === project.id ? activePath : undefined}
              onArchive={(trigger) => { archiveFocus.current = trigger; setArchiveTarget({ ...project }); }}
              onMemory={() => navigate(`/w/${workspaceId}/my-ai?section=skybot&tab=memory&memorySource=project&project=${encodeURIComponent(project.id)}&fromChat=1`)}
              onSettings={() => setSettings({ project })}
              onAgents={() => setSettings({ project, initialTab: "agents" })}
              onNewSession={() => navigate(`/w/${workspaceId}/chat?${new URLSearchParams({ mode: "agent", project: project.id, new: "1", projectRole: "discussion" })}`)}
            />
          ))}
          {projects.isSuccess && !groups.projects.length && (
            <p className="px-3 py-2 text-2xs leading-5 text-muted-foreground">{t("chat.navigation.emptyProjects")}</p>
          )}
        </ChatNavigationSection>
      </div>
      <ChatProjectArchiveFooter
        workspaceId={workspaceId}
        userId={userId ?? owner ?? ""}
        noticeProject={noticeProject}
        noticeConversation={archivedNotice?.kind === "conversation" ? archivedNotice.conversation : undefined}
        archivedViewActive={archivedViewActive}
        archivedCountReady={archivedCountReady}
        archivedTotalCount={archivedTotalCount}
        entryDisabled={!cloudEnvironmentAvailable || !userId || !archivedCountReady || sidebarAccessDenied(projects.error)}
        archiveEntryRef={archiveEntry}
        onDismissNotice={() => setArchivedNotice(undefined)}
        onProjectRestored={async (project) => {
          await onRestored(project);
          requestAnimationFrame(() => archiveEntry.current?.focus());
        }}
        onConversationRestored={() => {
          setArchivedNotice(undefined);
          requestAnimationFrame(() => archiveEntry.current?.focus());
        }}
        onOpenArchive={() => {
          const returnChatHref = !archivedViewActive ? `${location.pathname}${location.search}` : undefined;
          navigate(chatLocationHref(workspaceId, { mode: "agent", view: "archived" }), {
            state: returnChatHref ? { returnChatHref } : undefined,
          });
        }}
      />
      {archiveTarget && cloudEnvironmentAvailable && (
        <Suspense fallback={null}>
          <ProjectArchiveDialog
            workspaceId={workspaceId}
            project={archiveTarget}
            fallbackFocusRef={archiveFocus}
            onCancel={() => {
              const target = archiveFocus.current;
              setArchiveTarget(undefined);
              requestAnimationFrame(() => { if (target?.isConnected) target.focus(); });
            }}
            onArchived={async (project) => {
              await client.cancelQueries({ queryKey: ["chat-projects", workspaceId, environmentKey, userId] });
              updateCache(project);
              archiveFocus.current = navigationRegion.current;
              setArchiveTarget(undefined);
              setArchivedNotice({ kind: "project", id: project.id });
              if (currentProjectId === project.id) navigate(`/w/${workspaceId}/chat?mode=agent&new=1`, { replace: true });
              requestAnimationFrame(() => navigationRegion.current?.focus());
            }}
          />
        </Suspense>
      )}
      {creation && userId && cloudEnvironmentAvailable && (
        <Suspense fallback={null}>
          <SessionCreationDialog
            workspaceId={workspaceId}
            userId={userId}
            projects={allProjects}
            initial={creation}
            onClose={() => setCreation(undefined)}
            onCreated={(target) => {
              if (target.project) updateCache(target.project);
              setCreation(undefined);
              navigate(target.href);
            }}
          />
        </Suspense>
      )}
      {settings && cloudEnvironmentAvailable && allProjects.some((project) => project.id === settings.project.id) && (
        <Suspense fallback={null}>
          <ProjectSettingsDialog
            key={settings.project.id + ":" + (settings.initialTab ?? "general")}
            workspaceId={workspaceId}
            environmentKey={environmentKey}
            project={settings.project}
            initialTab={settings.initialTab}
            onClose={() => setSettings(undefined)}
            onUpdated={(project) => {
              updateCache(project);
              setSettings((current) => (current ? { ...current, project } : undefined));
            }}
          />
        </Suspense>
      )}
      {memoryProject && (
        <Suspense fallback={null}>
          <ProjectMemoryDialog
            key={memoryProject.id}
            workspaceId={workspaceId}
            environmentKey={environmentKey}
            project={memoryProject}
            targetMemoryId={targetMemoryId ?? ""}
            onClose={() => {
              const next = new URLSearchParams(location.search);
              next.delete("memoryId");
              next.delete("memory");
              navigate(`${location.pathname}?${next}`, { replace: true });
            }}
          />
        </Suspense>
      )}
      {cloudEnvironmentAvailable && params.get("project") && projects.isSuccess && !allProjects.some((item) => item.id === params.get("project") && !item.archived) && (
        <p role="alert" className="px-2 text-xs text-destructive">{t("chat.chatProjectNavigation.theProjectIsArchivedOrUnavailable")}</p>
      )}
    </div>
  );
}

function ChatProjectArchiveFooter({
  workspaceId,
  userId,
  noticeProject,
  noticeConversation,
  archivedViewActive,
  archivedCountReady,
  archivedTotalCount,
  entryDisabled,
  archiveEntryRef,
  onDismissNotice,
  onProjectRestored,
  onConversationRestored,
  onOpenArchive,
}: {
  workspaceId: string;
  userId: string;
  noticeProject?: ChatProject;
  noticeConversation?: ChatConversation;
  archivedViewActive: boolean;
  archivedCountReady: boolean;
  archivedTotalCount: number;
  entryDisabled: boolean;
  archiveEntryRef: React.RefObject<HTMLButtonElement | null>;
  onDismissNotice: () => void;
  onProjectRestored: (project: ChatProject) => Promise<void>;
  onConversationRestored: () => void;
  onOpenArchive: () => void;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const restoreConversation = useMutation({
    mutationFn: (conversationId: string) => archiveQuickChatConversation({ workspaceId, conversationId, archived: false }),
    onSuccess: async (restored) => {
      await client.cancelQueries({ queryKey: ["chat-conversations", workspaceId, environmentKey] });
      await client.cancelQueries({ queryKey: ["chat-archived-conversations", workspaceId, environmentKey] });
      client.setQueriesData<ChatConversation[]>(
        { queryKey: ["chat-conversations", workspaceId, environmentKey] },
        (items) => {
          if (!items) return items;
          return [restored, ...items.filter((item) => item.id !== restored.id)];
        },
      );
      client.setQueriesData<ArchivedQuickChatsPage>(
        { queryKey: ["chat-archived-conversations", workspaceId, environmentKey] },
        (current) => {
          if (!current) return current;
          const nextItems = current.items.filter((item) => item.id !== restored.id);
          return { items: nextItems, total: Math.max(0, current.total - Number(nextItems.length < current.items.length)) };
        },
      );
      void client.invalidateQueries({ queryKey: ["chat-conversations", workspaceId, environmentKey] });
      void client.invalidateQueries({ queryKey: ["chat-archived-conversations", workspaceId, environmentKey] });
      onConversationRestored();
    },
  });

  return (
    <div className="shrink-0 border-t border-border pt-3" data-slot="chat-project-archive-footer">
      {noticeProject && (
        <div className="mb-2 rounded-lg bg-muted/40 p-3 text-xs" data-slot="project-archive-notice">
          <div className="flex items-start gap-2">
            <p role="status" className="min-w-0 flex-1 break-words leading-5">
              {t("chat.projectArchive.archived", { name: noticeProject.name })}
            </p>
            <Button size="icon" variant="ghost" className="size-6 min-h-6 shrink-0" aria-label={t("chat.projectArchive.dismiss")} onClick={onDismissNotice}>
              <X className="size-3.5" aria-hidden />
            </Button>
          </div>
          <ProjectRestoreButton
            workspaceId={workspaceId}
            userId={userId}
            environmentKey={environmentKey}
            project={noticeProject}
            actionLabel={t("chat.projectArchive.undo")}
            onRestored={onProjectRestored}
          />
        </div>
      )}
      {noticeConversation && (
        <div className="mb-2 rounded-lg bg-muted/40 p-3 text-xs" data-slot="conversation-archive-notice">
          <div className="flex items-start gap-2">
            <p role="status" className="min-w-0 flex-1 break-words leading-5">
              {t("chat.archive.conversationArchivedNotice", { name: noticeConversation.title })}
            </p>
            <Button size="icon" variant="ghost" className="size-6 min-h-6 shrink-0" aria-label={t("chat.projectArchive.dismiss")} onClick={onDismissNotice}>
              <X className="size-3.5" aria-hidden />
            </Button>
          </div>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="mt-2"
            disabled={restoreConversation.isPending}
            onClick={() => restoreConversation.mutate(noticeConversation.id)}
          >
            {restoreConversation.isPending ? t("chat.archive.restoring") : t("chat.projectArchive.undo")}
          </Button>
        </div>
      )}
      <Button
        ref={archiveEntryRef}
        type="button"
        variant="ghost"
        className={cn(sidebarItemVariants(), archivedViewActive && "bg-surface-selected font-medium text-foreground")}
        disabled={entryDisabled}
        aria-current={archivedViewActive ? "page" : undefined}
        aria-label={t("chat.projectPurge.manager")}
        onClick={onOpenArchive}
      >
        <Archive aria-hidden />
        <span className="min-w-0 flex-1 truncate text-left">{t("chat.projectPurge.manager")}</span>
        {archivedCountReady && (
          <span className="rounded-md bg-muted px-1.5 py-0.5 text-2xs tabular-nums text-muted-foreground" aria-hidden>
            {archivedTotalCount}
          </span>
        )}
      </Button>
    </div>
  );
}

function QuickConversations({
  items,
  en,
  loaded,
  onArchived,
}: {
  items: ChatConversation[];
  en: boolean;
  loaded: boolean;
  onArchived: (conversation: ChatConversation) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="grid gap-0.5" data-slot="ungrouped-conversations">
      {items.map((item) => (
        <ChatConversationRow key={item.id} conversation={item} en={en} mode="agent" presentation="sidebar" onArchived={onArchived} />
      ))}
      {loaded && !items.length && <p className="px-2 py-2 text-2xs leading-5 text-muted-foreground">{t("chat.navigation.emptyQuickChats")}</p>}
    </div>
  );
}

function NavigationCreateButton({ scene, disabled, onClick }: { scene: SessionCreationInitial["scene"]; disabled: boolean; onClick: () => void }) {
  const { t } = useI18n();
  const label = t(scene === "project" ? "chat.creation.projectTitle" : scene === "repositories" ? "chat.navigation.createRepositoryGroup" : "chat.creation.title");
  return (
    <Button type="button" variant="ghost" size="icon" className="size-7 min-h-7 shrink-0" aria-label={label} title={label} disabled={disabled} onClick={onClick}>
      <Plus className="size-3.5" aria-hidden="true" />
    </Button>
  );
}
