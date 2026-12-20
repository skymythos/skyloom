import { useState } from "react";
import { Network, Plus } from "lucide-react";
import type { ChatProjectThread } from "../api/chat-projects";
import type { ChatConversationMessage, RoleAgentSession, TaskSnapshot } from "../lib/types";
import type { MessageKey } from "../lib/i18n";
import { parseChatFileMessage } from "./chat-file-message";
import { referenceLabel, type FileReference } from "./session-editor-state";
import { TaskRuntimeList } from "./task-runtime-list";
import { Button } from "./ui/button";
import { AgentAvatar } from "./agent-avatar";
import { FileTypeIcon } from "./file-type-icon";
import { RuntimeSummarySection } from "./runtime-summary-section";
import { SessionChangesSummary } from "./session-changes-summary";
import type { SessionRepositoryAccess } from "./session-repository-changes";
import { useI18n } from "./use-i18n";

const agentLabels: Record<RoleAgentSession["status"], MessageKey> = { ready: "chat.chatRuntimeUsage.ready", working: "chat.chatRuntimeUsage.running", input_required: "chat.chatRuntimeUsage.waitingForInput", failed: "chat.chatRuntimeUsage.failed", left: "chat.chatRuntimeUsage.ended" };
/** Only dispatched sessions count as subagents; recommendations and tasks are separate facts. */
export function executedSubagents(sessions: RoleAgentSession[]) {
  return sessions.filter(session => Boolean(session.executionId || session.lastInvocationId));
}
export function conversationSources(messages: ChatConversationMessage[], workspaceId: string, conversationId: string) {
  const sources = new Map<string, ReturnType<typeof parseChatFileMessage>["references"][number]>();
  for (const message of messages.filter(item => item.role === "user")) {
    for (const reference of parseChatFileMessage(message.text, workspaceId, conversationId).references) sources.set(JSON.stringify(reference), reference);
  }
  return [...sources.values()];
}
export function ThreadRuntimeSummary({ thread, tasks, sessions, messages, repositoryAccess, changesPollInterval, onNavigate, onInspector, onOpenChanges, onAddSource, onOpenSource }: {
  thread: ChatProjectThread; tasks: TaskSnapshot[];
  sessions: RoleAgentSession[]; messages: ChatConversationMessage[];
  repositoryAccess?: SessionRepositoryAccess; changesPollInterval?: number | false;
  onNavigate: (path: string) => void; onInspector: (tab: "collaboration" | "context") => void;
  onOpenChanges: () => void; onAddSource?: () => void; onOpenSource?: (source: FileReference) => void;
}) {
  const { t } = useI18n();
  const [allSources, setAllSources] = useState(false);
  const agents = executedSubagents(sessions);
  const sources = conversationSources(messages, thread.workspaceId, thread.id);
  const activity = (Object.keys(agentLabels) as RoleAgentSession["status"][]).flatMap(status => {
    const count = agents.filter(agent => agent.status === status).length;
    return count ? [`${count} ${t(agentLabels[status])}`] : [];
  }).join(" · ");
  return <div data-slot="thread-runtime-summary" className="min-w-0 space-y-4 px-4 pt-1 pb-3">
    <SessionChangesSummary workspaceId={thread.workspaceId} conversationId={thread.id} access={repositoryAccess} pollInterval={changesPollInterval} onOpen={onOpenChanges} />
    <RuntimeSummarySection title={t("chat.threadRuntime.subagents")} count={agents.length || undefined} defaultOpen={agents.length > 0}>
      {agents.length ? <Button variant="ghost" className="h-auto min-w-0 w-full justify-start gap-2 px-0 py-1 text-left" aria-label={t("chat.workspaceChatPage.openAgentCollaboration")} title={agents.map(agent => agent.agent.displayName).join("、")} onClick={() => onInspector("collaboration")}>
        <span className="flex shrink-0 -space-x-1">{agents.slice(0, 4).map(agent => <span key={agent.id} className="rounded-full bg-surface-raised ring-2 ring-background"><AgentAvatar size={20} state={agent.status === "working" ? "working" : agent.status === "failed" ? "error" : "idle"} label={agent.agent.displayName} /></span>)}</span>
        <span className="min-w-0 whitespace-normal text-xs font-normal text-muted-foreground">{activity}</span>
      </Button> : <><p className="text-muted-foreground">{t("chat.workspaceChatPage.notStartedYet")}</p><Button variant="ghost" size="xs" className="mt-1 px-0" onClick={() => onInspector("collaboration")}>{t("chat.workspaceChatPage.openAgentCollaboration")}</Button></>}
    </RuntimeSummarySection>
    <RuntimeSummarySection title={t("chat.workspaceChatPage.tasks")} count={tasks.length}>
      <TaskRuntimeList tasks={tasks} onOpenTask={taskId => onNavigate(`tasks/${taskId}`)} />
    </RuntimeSummarySection>
    <RuntimeSummarySection title={t("chat.threadRuntime.sources")} count={sources.length} defaultOpen={sources.length > 0} action={onAddSource && <Button variant="ghost" size="icon" className="size-7 min-h-7 text-muted-foreground" aria-label={t("chat.threadRuntime.addSource")} onClick={onAddSource}><Plus className="size-4" /></Button>}>
      {!sources.length && <p className="text-muted-foreground">{t("chat.threadRuntime.emptySources")}</p>}
      <ul className="space-y-1">{(allSources ? sources : sources.slice(0, 3)).map(source => {
        const label = referenceLabel(source);
        return <li key={JSON.stringify(source)}><Button variant="ghost" disabled={!onOpenSource} className="h-auto min-h-7 w-full min-w-0 justify-start gap-2 px-0 py-1 font-normal text-muted-foreground" title={label} aria-label={t("chat.threadRuntime.openSource", { name: label })} onClick={() => onOpenSource?.(source)}><FileTypeIcon path={source.path} className="size-4 shrink-0" /><span className="min-w-0 truncate">{label.split("/").at(-1)}</span></Button></li>;
      })}</ul>
      {!allSources && sources.length > 3 && <Button variant="ghost" size="sm" className="mt-1 justify-start gap-2 px-0 font-normal text-muted-foreground" onClick={() => setAllSources(true)}><Network className="size-4" />{t("chat.threadRuntime.viewAllSources")}</Button>}
    </RuntimeSummarySection>
    <Button variant="ghost" size="sm" className="justify-start gap-2 px-0 font-normal text-muted-foreground" onClick={() => onInspector("context")}><Network className="size-4" />{t("contextObservation.contextTab")}</Button>
  </div>;
}
