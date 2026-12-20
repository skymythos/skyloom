import { useMemo, useRef } from "react";
import { Link } from "react-router-dom";
import { isChatAgentServerUnavailable } from "../lib/agent-conversation-availability";
import { adaptivePollInterval } from "../lib/query-feedback";
import { useLocalDirectorySync } from "../lib/local-chat-store/directory-sync";
import { createRequestId } from "../lib/request-id";
import { archiveChatProjectThread } from "../api/chat-thread-lifecycle";
import { useI18n } from "./use-i18n";
import { useConsoleStateQuery as useQuery, useConsoleStateQueryClient as useQueryClient } from "./console-state-provider";
import { listChatProjectThreads, type ChatProject, type ThreadDispatchOperation } from "../api/chat-projects";
import { selectSidebarThreads, sidebarAccessDenied, sidebarOverviewURL, sidebarThreadStatus, type SidebarThread } from "../lib/sidebar-thread-status";
import { sidebarNavigationLabels } from "../lib/sidebar-navigation-labels";
import { ChatProjectThreadRow } from "./chat-project-thread-row";
import { Button } from "./ui/button";
import { sidebarItemVariants } from "./ui/sidebar-item";
import { cn } from "../lib/utils";

const activeThreadStatuses = new Set(["running", "queued", "preparing"]);
type Scope = { project: ChatProject; workspaceId: string; environmentKey: string };
export function useSidebarProjectThreads({ project, workspaceId, environmentKey }: Scope) {
  const client = useQueryClient();
  const queryKey = ["chat-project-threads", workspaceId, environmentKey, project.userId, project.id];
  const query = useQuery({
    queryKey,
    queryFn: () => listChatProjectThreads(workspaceId, project.id, { kind: "cloud" }),
    retry: false,
    staleTime: 10_000,
    refetchInterval: adaptivePollInterval({
      baseMs: 5_000,
      idleMs: 30_000,
      maxMs: 60_000,
      when: (state) => {
        if (isChatAgentServerUnavailable(state.state.error)) return false;
        const threads = state.state.data?.items ?? [];
        return threads.some((item: SidebarThread & { id: string }) => item.id !== project.mainConversationId && activeThreadStatuses.has(sidebarThreadStatus(item)));
      },
    }),
  });
  useLocalDirectorySync({
    enabled: Boolean(workspaceId && project.userId && project.id),
    userId: project.userId,
    workspaceId,
    environmentKey,
    kind: "project_threads",
    projectId: project.id,
    queryKey,
    queryClient: client,
    data: query.data,
  });
  const items: SidebarThread[] = sidebarAccessDenied(query.error) ? [] : (query.data?.items ?? []).filter(item => item.id !== project.mainConversationId);
  const dispatches = project.mainConversationId
    ? client.getQueryData<ThreadDispatchOperation[]>(["chat-project-dispatches", workspaceId, environmentKey, project.id, project.mainConversationId])
    : undefined;
  const pendingApprovalIds = useMemo(() => {
    const ids = new Set<string>();
    for (const op of dispatches ?? []) {
      if (op.phase === "awaiting_approval" && op.threadId) ids.add(op.threadId);
    }
    return ids;
  }, [dispatches]);
  return { query, queryKey, items, pendingApprovalIds };
}
type Props = Scope & { en: boolean; data: ReturnType<typeof useSidebarProjectThreads> };
export function ChatProjectThreadList({ project, workspaceId, en, data }: Props) {
  const { t } = useI18n();
  const labels = sidebarNavigationLabels(t);
  const client = useQueryClient();
  const archiveKeys = useRef(new Map<string, string>());
  const { query, queryKey, items, pendingApprovalIds } = data;
  const archive = async (thread: SidebarThread) => {
    const key = `${thread.id}:${thread.revision}`;
    const idempotencyKey = archiveKeys.current.get(key) ?? createRequestId();
    archiveKeys.current.set(key, idempotencyKey);
    await archiveChatProjectThread({ workspaceId, projectId: project.id, conversationId: thread.id, archived: true, expectedRevision: thread.revision, idempotencyKey }, { kind: "cloud" });
    archiveKeys.current.delete(key);
    await client.invalidateQueries({ queryKey });
    for (const prefix of ["chat-project-threads", "chat-project-thread", "chat-project-workbench", "chat"]) {
      void client.invalidateQueries({ queryKey: [prefix, workspaceId] });
    }
  };
  const { visible, total } = selectSidebarThreads(items, pendingApprovalIds, 5);
  const coldUnavailableWithCache = Boolean(query.data && isChatAgentServerUnavailable(query.error));
  return <>
    {query.isLoading && <p role="status" className="px-2 text-xs text-muted-foreground">{labels.loading}</p>}
    {query.isError && !coldUnavailableWithCache && <p role="alert" className="px-2 text-xs text-destructive">{query.data && !sidebarAccessDenied(query.error) ? labels.stale : labels.loadFailed}<Button variant="ghost" size="sm" onClick={() => void query.refetch()}>{labels.retry}</Button></p>}
    {visible.map(item => <ChatProjectThreadRow key={item.id} thread={item} mainConversationId={project.mainConversationId || item.parentConversationId} en={en} pendingApproval={pendingApprovalIds.has(item.id)} onArchive={archive} />)}
    {total > 0 && project.mainConversationId && (
      <Link to={sidebarOverviewURL(workspaceId, project.id, project.mainConversationId)} className={cn(sidebarItemVariants(), "text-xs font-medium text-console-action")}>
        <span className="truncate">{t("chat.sidebar.overviewLink", { count: total })}</span>
      </Link>
    )}
  </>;
}
