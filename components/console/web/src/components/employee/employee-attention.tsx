import { useEffect, useRef } from "react";
import { useQuery } from "@tanstack/react-query";
import { CheckCircle2, RefreshCw } from "lucide-react";
import { getChatConversation, listChatConversations, listChatQuestions, type AgentUserQuestionRecord } from "../../lib/http-api";
import type { ChatConversation, ChatConversationDetail } from "../../lib/types";
import { colleagueQueryKey, type ColleagueScope } from "../../store/colleague-store";
import { isAgentServerUnavailable } from "../../pages/my-ai/personal-sandbox-banner";
import { PageSection } from "../product/page";
import { Button } from "../ui/button";
import { useI18n } from "../use-i18n";
import { EmployeeSourceChatLink } from "./employee-source-chat-link";

interface AttentionItem { id: string; text: string; userId: string; conversation: ChatConversation; turnId?: string; }
interface AttentionScan { items: AttentionItem[]; scanned: number; total: number; failures: number; runtimeUnavailable: boolean; }

function pendingItems(conversation: ChatConversation, detail?: ChatConversationDetail, questions: AgentUserQuestionRecord[] = []): AttentionItem[] {
  const sameSource = (item: { workspaceId: string; conversationId: string }) => item.workspaceId === conversation.workspaceId && item.conversationId === conversation.id;
  const proposals = (detail?.proposals ?? []).filter(item => sameSource(item) && item.status === "pending").map(item => ({ id: `proposal:${item.id}`, text: item.summary, userId: item.userId, turnId: item.turnId, conversation }));
  const pendingQuestions = questions.filter(item => sameSource(item) && item.state === "pending" && item.waitState === "waiting").map(item => ({ id: `question:${item.id}`, text: item.message, userId: item.userId, turnId: item.turnId, conversation }));
  return [...proposals, ...pendingQuestions];
}

async function scanAttention(workspaceId: string): Promise<AttentionScan> {
  const conversations = (await listChatConversations(workspaceId, "agent_session")).filter(item => item.workspaceId === workspaceId && item.type !== "assistant_chat").sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt));
  const recent = conversations.slice(0, 20);
  const results = await Promise.all(recent.map(async conversation => {
    // 问题与提案分别读取；其中一个失败不能把另一类真实待处理事项抹掉。
    const [detail, questions] = await Promise.allSettled([getChatConversation(workspaceId, conversation.id), listChatQuestions(workspaceId, conversation.id)]);
    const runtimeUnavailable = (detail.status === "rejected" && isAgentServerUnavailable(detail.reason)) || (questions.status === "rejected" && isAgentServerUnavailable(questions.reason));
    return { items: pendingItems(conversation, detail.status === "fulfilled" ? detail.value : undefined, questions.status === "fulfilled" ? questions.value : []), failures: Number(detail.status === "rejected") + Number(questions.status === "rejected"), runtimeUnavailable };
  }));
  return { items: results.flatMap(result => result.items), scanned: recent.length, total: conversations.length, failures: results.reduce((count, result) => count + result.failures, 0), runtimeUnavailable: results.some(result => result.runtimeUnavailable) };
}

/** 只聚合原会话中的明确待确认状态；处理与答复仍归原 SkyBot 会话。 */
export function EmployeeAttention({ scope, sandboxOffline = false, onSandboxUnavailable }: { scope: ColleagueScope; sandboxOffline?: boolean; onSandboxUnavailable?: () => void }) {
  const { t } = useI18n();
  const query = useQuery({ queryKey: colleagueQueryKey(scope, "attention"), queryFn: () => scanAttention(scope.workspaceId), enabled: !sandboxOffline, retry: false, staleTime: 0 });
  const runtimeUnavailable = (query.isError && isAgentServerUnavailable(query.error)) || Boolean(query.data?.runtimeUnavailable);
  const onUnavailableRef = useRef(onSandboxUnavailable);
  onUnavailableRef.current = onSandboxUnavailable;
  useEffect(() => {
    if (runtimeUnavailable) onUnavailableRef.current?.();
  }, [runtimeUnavailable]);
  const showOfflineNotice = sandboxOffline || runtimeUnavailable;
  return <PageSection variant="plain" title={t("employee.overview.attentionTitle")} actions={<Button variant="link" size="inline" disabled={query.isFetching || sandboxOffline} onClick={() => void query.refetch()}><RefreshCw aria-hidden="true" className="size-3.5" />{t("employee.overview.refreshAttention")}</Button>}>
    {showOfflineNotice && <p role="status" className="text-xs text-muted-foreground">{t(onSandboxUnavailable ? "employee.overview.attentionSandboxOffline" : "chat.agentConversationAvailability.agentSessionsAreSavedOnYourDevelopment")}</p>}
    {!showOfflineNotice && query.isFetching && <p role="status" className="text-xs text-muted-foreground">{t("employee.overview.attentionLoading")}</p>}
    {!showOfflineNotice && query.isError && <p role="alert" className="text-xs text-destructive">{t("employee.overview.attentionFailed")}</p>}
    {!showOfflineNotice && !query.isError && query.data && <>
      {!query.isFetching && query.data.items.length === 0 && query.data.failures === 0 && <p role="status" className="flex items-start gap-2 text-sm"><CheckCircle2 aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-success" />{t("employee.overview.attentionEmpty")}</p>}
      <p className="mt-2 flex flex-wrap gap-x-2 gap-y-1 text-xs text-muted-foreground"><span>{t("employee.overview.attentionCoverage", { value1: query.data.scanned, value2: query.data.total })}</span><span>{t("employee.overview.attentionScope")}</span></p>
      {query.data.failures > 0 && <p role="alert" className="mt-2 text-xs text-destructive">{t("employee.overview.attentionPartial", { count: query.data.failures })}</p>}
      {query.data.items.map(item => <article key={`${item.conversation.id}:${item.id}`} className="space-y-2 border-b border-border py-3">
        <h3 className="whitespace-pre-wrap break-words text-sm font-medium">{item.text}</h3>
        <p className="break-words text-xs text-muted-foreground">{item.conversation.title || item.conversation.id} · {t(item.conversation.originChannel === "im" ? "employee.overview.fromIm" : "employee.overview.fromSkybot")} · {t("employee.overview.initiator", { value1: item.userId })}</p>
        <EmployeeSourceChatLink workspaceId={scope.workspaceId} source={{ conversationId: item.conversation.id, turnId: item.turnId }} />
      </article>)}
    </>}
  </PageSection>;
}
