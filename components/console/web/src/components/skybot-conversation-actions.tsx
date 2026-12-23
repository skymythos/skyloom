import { useEffect, useRef, useState } from "react";
import { MessagesSquare, Plus, Search } from "lucide-react";
import { Link, useNavigate } from "react-router-dom";
import { listChatProjects, type ChatProject } from "../api/chat-projects";
import { archivedQuickChatsQueryKey, listArchivedQuickChats } from "../api/chat-conversation-archive";
import { listChatConversations, listDevelopmentEnvironments } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { agentEnvironmentState, isSeamlessChatEnvironmentState } from "../lib/agent-environment-readiness";
import { isChatAgentServerUnavailable } from "../lib/agent-conversation-availability";
import { adaptivePollInterval } from "../lib/query-feedback";
import { parseExecutionEnvironment } from "../lib/execution-environment";
import { useLocalDirectorySync } from "../lib/local-chat-store/directory-sync";
import { createRequestId } from "../lib/request-id";
import { sidebarAccessDenied } from "../lib/sidebar-thread-status";
import { useConsoleStateQuery as useQuery, useConsoleStateQueryClient as useQueryClient } from "./console-state-provider";
import { chatProjectURL } from "./chat-navigation-section";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { sidebarItemVariants } from "./ui/sidebar-item";

export function useChatNavigationData(workspaceId: string, userId: string | undefined, available: boolean) {
  const client = useQueryClient();
  const projectsKey = ["chat-projects", workspaceId, "cloud", userId] as const;
  const conversationsKey = ["chat-conversations", workspaceId, "cloud", "agent_session", userId] as const;
  const archivedKey = archivedQuickChatsQueryKey(workspaceId, userId);
  const projects = useQuery({
    queryKey: projectsKey,
    queryFn: () => listChatProjects(workspaceId, { kind: "cloud" }),
    enabled: Boolean(workspaceId && userId && available),
    retry: false,
    staleTime: 0,
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: (query) => !isChatAgentServerUnavailable(query.state.error) }),
    refetchIntervalInBackground: false,
  });
  const conversations = useQuery({
    queryKey: conversationsKey,
    queryFn: () => listChatConversations(workspaceId, "agent_session"),
    enabled: Boolean(workspaceId && userId && available),
    retry: false,
    staleTime: 0,
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: (query) => !isChatAgentServerUnavailable(query.state.error) }),
    refetchIntervalInBackground: false,
  });
  const archivedConversations = useQuery({
    queryKey: archivedKey,
    queryFn: () => listArchivedQuickChats(workspaceId),
    enabled: Boolean(workspaceId && userId && available),
    retry: false,
    staleTime: 30_000,
    refetchInterval: false,
  });
  useLocalDirectorySync({
    enabled: Boolean(workspaceId && userId && available),
    userId,
    workspaceId,
    environmentKey: "cloud",
    kind: "projects",
    queryKey: projectsKey,
    queryClient: client,
    data: projects.data,
  });
  useLocalDirectorySync({
    enabled: Boolean(workspaceId && userId && available),
    userId,
    workspaceId,
    environmentKey: "cloud",
    kind: "conversations",
    queryKey: conversationsKey,
    queryClient: client,
    data: conversations.data,
  });
  return { projects, conversations, archivedConversations };
}

export function SkybotConversationActions({ workspaceId, search, action }: { workspaceId: string; search: string; action: "create" | "search" }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [searchOpen, setSearchOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const identity = useCurrentIdentity();
  const machines = useQuery({ queryKey: ["personal-development-environment"], queryFn: () => listDevelopmentEnvironments(), staleTime: 30_000 });
  const environment = machines.data?.find(item => !item.deletedAt && item.status !== "deleted");
  const localDisabled = parseExecutionEnvironment(new URLSearchParams(search).get("environment")).kind === "machine";
  const cloudState = agentEnvironmentState(environment, machines.isPending, machines.isError);
  const available = isSeamlessChatEnvironmentState(cloudState, environment) && !localDisabled;
  const enabled = Boolean(identity.data?.userId && available);
  useEffect(() => { setSearchOpen(false); }, [enabled, workspaceId, identity.data?.userId]);
  if (localDisabled) return null;
  return <div className="flex shrink-0 items-center" data-slot="skybot-conversation-actions" data-action={action}>
    {action === "create" ? <Button variant="outline" className="min-w-0 flex-1 justify-start gap-2 rounded-lg border-border-soft bg-surface-subtle text-foreground shadow-none hover:bg-surface-hover" disabled={!enabled} onClick={() => navigate(`/w/${workspaceId}/chat?${new URLSearchParams({ mode: "agent", new: "1", draft: createRequestId() })}`)}><Plus className="size-3.5" aria-hidden />{t("chat.creation.title")}</Button> : <Button ref={trigger} type="button" variant="ghost" size="icon" aria-label={t("chat.sidebar.search")} title={t("chat.sidebar.search")} aria-haspopup="dialog" disabled={!enabled} onClick={() => setSearchOpen(true)}><Search className="size-4" aria-hidden /></Button>}
    {searchOpen && enabled && <ChatNavigationSearch key={`${workspaceId}:${identity.data?.userId}`} workspaceId={workspaceId} userId={identity.data!.userId} fallbackFocusRef={trigger} onClose={() => setSearchOpen(false)} />}
  </div>;
}

type SearchProps = { workspaceId: string; userId: string; fallbackFocusRef: React.RefObject<HTMLElement | null>; onClose: () => void };
function ChatNavigationSearch({ workspaceId, userId, fallbackFocusRef, onClose }: SearchProps) {
  const { t } = useI18n();
  const [text, setText] = useState("");
  const [limit, setLimit] = useState(20);
  const { projects, conversations } = useChatNavigationData(workspaceId, userId, true);
  const term = text.trim().toLocaleLowerCase();
  const allProjects = sidebarAccessDenied(projects.error) ? [] : projects.data?.items ?? [];
  const activeProjects = allProjects.filter(project => !project.archived);
  const hiddenProjects = new Set(allProjects.filter(project => project.archived).map(project => project.id));
  const projectById = new Map(activeProjects.map(project => [project.id, project]));
  const projectResults = activeProjects.filter(project => project.name.toLocaleLowerCase().includes(term)).map(project => ({ id: `project:${project.id}`, title: project.name, detail: t("chat.navigation.projects"), href: chatProjectURL(workspaceId, project) }));
  const sessionResults = (sidebarAccessDenied(conversations.error) ? [] : conversations.data ?? []).filter(item => item.type !== "assistant_chat" && !item.archived && !hiddenProjects.has(item.projectId ?? "") && item.title.toLocaleLowerCase().includes(term)).map(item => ({ id: `conversation:${item.id}`, title: item.title, detail: item.projectId ? projectById.get(item.projectId)?.name : t("chat.navigation.quickChats"), href: conversationURL(workspaceId, item.id, item.projectId, projectById.get(item.projectId ?? ""), item.threadId) }));
  const results = [...projectResults, ...sessionResults];
  const projectsFailed = Boolean(projects.isError && !(projects.data && isChatAgentServerUnavailable(projects.error)));
  const conversationsFailed = Boolean(conversations.isError && !(conversations.data && isChatAgentServerUnavailable(conversations.error)));
  const failed = projectsFailed || conversationsFailed;
  return <Dialog open title={t("chat.sidebar.search")} fallbackFocusRef={fallbackFocusRef} onClose={onClose} bodyClassName="flex min-h-0 flex-col gap-3" className="w-[min(40rem,calc(100vw-2rem))]">
    <Input type="search" aria-label={t("chat.sidebar.search")} placeholder={t("chat.sidebar.search")} value={text} onChange={event => { setText(event.target.value); setLimit(20); }} />
    <div className="min-h-0 overflow-y-auto" role="region" aria-label={t("chat.chatProjectNavigation.projectAndSessionList")}>
      {(projects.isPending || conversations.isPending) && <p role="status" className="px-2 py-3 text-xs text-muted-foreground">{t("chat.chatProjectNavigation.loadingProjects")}</p>}
      {failed && <div role="alert" className="flex items-center gap-2 px-2 py-3 text-xs text-destructive"><span>{t("chat.chatProjectNavigation.unableToLoadProjects")}</span><Button variant="outline" size="sm" onClick={() => { void projects.refetch(); void conversations.refetch(); }}>{t("chat.sidebar.reload")}</Button></div>}
      {results.slice(0, limit).map(result => <Link key={result.id} aria-label={result.title} className={sidebarItemVariants()} to={result.href} onClick={onClose}><MessagesSquare className="size-4 shrink-0" aria-hidden /><span className="min-w-0 flex-1 truncate">{result.title}</span><span className="max-w-32 truncate text-2xs text-muted-foreground">{result.detail}</span></Link>)}
      {!failed && projects.isSuccess && conversations.isSuccess && !results.length && <p role="status" className="px-2 py-3 text-xs text-muted-foreground">{t("chat.sidebar.noMatches")}</p>}
      {results.length > limit && <Button variant="ghost" className="mt-2 w-full" onClick={() => setLimit(current => current + 20)}>{t("chat.interactionSurface.loadMore")}</Button>}
    </div>
  </Dialog>;
}

function conversationURL(workspaceId: string, id: string, projectId?: string, project?: ChatProject, threadId?: string) {
  const params = new URLSearchParams({ mode: "agent", conversation: id });
  if (projectId) params.set("project", projectId);
  if (threadId && project?.mainConversationId) {
    params.set("conversation", project.mainConversationId);
    params.set("thread", threadId);
    params.set("panel", "threads");
  }
  return `/w/${workspaceId}/chat?${params}`;
}
