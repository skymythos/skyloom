import { formatTranslatedError } from "../lib/i18n-errors";
import { useI18n } from "./use-i18n";
import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, Download, FileJson } from "lucide-react";
import { Button } from "./ui/button";
import { Disclosure } from "./ui/disclosure";
import { downloadTaskConversationArchive, getTaskConversationArchive } from "../lib/task-conversation-archive";
import { adaptivePollInterval } from "../lib/query-feedback";
import { AgentAvatar } from "./agent-avatar";
import { ChatReply, ChatUserMessage } from "./chat-message-presentation";
import { MessageContentRenderer } from "./assistant-ui/message-content-renderer";
import { readChatContent } from "../lib/chat-message-content";
import { Users } from "lucide-react";

export function useTaskConversationArchive(workspaceId: string, taskId: string, executionGeneration: number | undefined, enabled: boolean, metadataOnly: boolean) {
  return useQuery({
    queryKey: ["task-conversation-archive", workspaceId, taskId, executionGeneration, metadataOnly ? "metadata" : "document"],
    queryFn: () => getTaskConversationArchive(workspaceId, taskId, metadataOnly),
    enabled: enabled && Boolean(workspaceId && taskId),
    retry: false,
    staleTime: metadataOnly ? Number.POSITIVE_INFINITY : 10_000,
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: (query) => query.state.data?.status === "pending" || (metadataOnly && query.state.data?.status === "not_started") }),
  });
}

export function TaskArchiveFooter({ archive, onOpen }: { archive: ReturnType<typeof useTaskConversationArchive>; onOpen: () => void }) {
  const { t } = useI18n();
  const status = archive.data?.status;
  const label = archive.isError ? t("task.taskConversationArchive.unableToLoadRecord") : status === "ready" ? t("task.taskConversationArchive.conversationArchived") : status === "pending" ? t("task.taskConversationArchive.archivingConversation") : status === "failed" ? t("task.taskConversationArchive.archiveFailed") : status === "unavailable" ? t("task.taskConversationArchive.thisTaskDoesNotSupportArchiving") : status === "not_started" ? t("task.taskConversationArchive.conversationNotArchivedYet") : t("task.taskConversationArchive.loadingRecordStatus");
  return <footer className="flex min-h-10 items-center justify-between gap-2 border-t border-border px-4 text-xs text-muted-foreground"><span>{label}</span><Button variant="link" className="h-auto p-0 text-xs font-normal" onClick={onOpen}><FileJson size={12} />{t("task.taskConversationArchive.viewRecord")}</Button></footer>;
}

export function TaskArchiveDetails({ archive, onBack, workspaceId, taskId, executionGeneration }: { archive: ReturnType<typeof useTaskConversationArchive>; onBack: () => void; workspaceId: string; taskId: string; executionGeneration?: number }) {
  const { t , locale } = useI18n();
  const candidate = archive.data?.document;
  const document = !archive.isError && candidate?.workspaceId === workspaceId && candidate.taskId === taskId ? candidate : undefined;
  return <section className="flex min-h-0 flex-col" aria-label={t("task.taskConversationArchive.taskConversationRecord")}>
    <header className="flex min-h-12 items-center gap-2 border-b border-border px-3"><Button variant="ghost" size="icon" className="size-7 min-h-7" aria-label={t("task.taskConversationArchive.returnToSummaryCard")} onClick={onBack}><ArrowLeft size={15} /></Button><strong className="flex-1 text-sm">{t("task.taskConversationArchive.conversationRecord")}</strong>{archive.data?.status === "ready" && document && <Button variant="outline" size="sm" onClick={() => downloadTaskConversationArchive(document)}><Download size={13} />{t("task.taskConversationArchive.downloadJson")}</Button>}</header>
    <div className="max-h-[min(580px,calc(100dvh-12rem))] overflow-y-auto overscroll-contain p-4 text-xs">
      {archive.isPending && <p role="status">{t("task.taskConversationArchive.loadingConversationArchive")}</p>}
      {archive.isError && <div role="alert" className="grid gap-2"><p>{t("task.taskConversationArchive.unableToLoadRecord2")}{formatTranslatedError(t, archive.error, "task.taskConversationArchive.tryAgainLater")}</p><Button variant="outline" size="sm" className="justify-self-start" onClick={() => void archive.refetch()}>{t("task.taskConversationArchive.reload")}</Button></div>}
      {archive.data?.status === "not_started" && <p>{t("task.taskConversationArchive.thisTaskHasNoConversationArchiveYet")}</p>}
      {archive.data?.status === "pending" && <p>{t("task.taskConversationArchive.theConversationIsBeingArchivedViewAnd")}<Button variant="link" className="ml-1 h-auto p-0" onClick={() => void archive.refetch()}>{t("task.taskConversationArchive.reload")}</Button></p>}
      {archive.data?.status === "failed" && <p role="alert">{t("task.taskConversationArchive.conversationArchivingFailedReloadStatusLater")}</p>}
      {archive.data?.status === "unavailable" && <p>{t("task.taskConversationArchive.thisTaskSEnvironmentDoesNotSupport")}</p>}
      {!archive.isError && archive.data?.status === "ready" && !document && <p role="alert">{t("task.taskConversationArchive.theArchiveIsReadyButItsContent")}</p>}
      {document && <><p className="mb-3 text-muted-foreground">{t("workflow.interface.countedConversationMessages", { count: document.messages.length })}</p><Disclosure title={t("task.taskConversationArchive.recordMetadata")} className="mb-3"><p>{t("task.taskConversationArchive.executionGeneration")}{" "}{document.executionGeneration} {t("task.taskConversationArchive.throughEvent")}{" "}{document.throughSequence}</p><p className="mt-1 break-all">{t("task.taskConversationArchive.snapshot")}{" "}{archive.data?.snapshotId ?? t("observe.analytics.unknown")}</p></Disclosure><ol>{document.messages.map((message) => {
        const heading = `${message.role === "user" ? t("task.taskConversationArchive.user") : message.role === "assistant" ? t("task.taskConversationArchive.assistant") : message.role === "system" ? t("chat.chatMessagePresentation.system") : message.role}${message.workNodeId ? ` · ${message.workNodeId}` : ""}`;
        const time = new Date(message.at).toLocaleString(locale);
        const content = <MessageContentRenderer content={message.content === undefined ? undefined : readChatContent(message.content)} text={message.text ?? ""} contentRevision={message.contentRevision} source={{ workspaceId, scopeKey: JSON.stringify([workspaceId, taskId, executionGeneration, document.executionGeneration, message.executionGeneration, archive.data?.snapshotId, message.workNodeId, message.sessionId, message.attempt]), messageId: message.id }} renderText={text => <p className="whitespace-pre-wrap break-words text-sm leading-5">{text}</p>} />;
        return <li key={`${message.sequence}:${message.id}`}>{message.role === "user" ? <ChatUserMessage heading={heading} time={time}><div className="rounded-xl bg-info/10 px-3.5 py-2.5">{content}</div></ChatUserMessage> : <ChatReply layout="slack" heading={heading} time={time} avatar={message.role === "assistant" ? <AgentAvatar state="idle" size={20} label={heading} /> : <Users className="size-5 text-muted-foreground" />}>{content}</ChatReply>}</li>;
      })}</ol></>}
    </div>
  </section>;
}
