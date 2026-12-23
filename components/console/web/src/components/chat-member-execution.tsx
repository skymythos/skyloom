import { useI18n } from "./use-i18n";
import { useState, type ReactNode } from "react";
import { ChevronDown, LoaderCircle } from "lucide-react";
import type { ChatConversationTurn } from "../lib/types";
import { cn } from "../lib/utils";
import { AgentAvatar } from "./agent-avatar";
import { Badge } from "./ui/badge";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";

/** 成员过程仅作为可展开的执行记录；需要用户操作时强制可见，避免折叠阻塞执行。 */
export function ChatMemberExecution({ name, turn, toolCount, needsAttention, avatar, children }: {
  name: string;
  turn?: ChatConversationTurn;
  toolCount: number;
  needsAttention: boolean;
  avatar?: ReactNode;
  children: ReactNode;
}) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const state = turn?.status;
  const status = needsAttention ? t("chat.chatMemberExecution.waitingForProcessing") : state === "running" ? t("chat.chatMemberExecution.executing") : state === "queued" ? t("chat.chatMemberExecution.queuing") : state === "succeeded" ? t("chat.chatMemberExecution.completed") : state === "failed" ? t("chat.chatMemberExecution.executionFailed") : state === "canceled" ? t("chat.chatMemberExecution.stopped") : t("chat.chatMemberExecution.statusUnknown");
  return <DisclosureRoot open={needsAttention || expanded} onOpenChange={setExpanded} className={cn("group/member overflow-hidden rounded-xl border", needsAttention ? "border-warning bg-warning-soft" : "border-border bg-surface-subtle")} data-slot="member-execution">
    <DisclosureTrigger className="flex min-h-12 w-full min-w-0 flex-wrap items-center gap-2 px-3 py-2 text-left outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring">
      {avatar ?? <AgentAvatar size={20} state={state === "running" ? "working" : "idle"} label={t("chat.chatMemberExecution.executionRecord", { value1: name })} />}
      <span className="min-w-0 flex-1 break-words text-sm font-semibold">{name}</span>
      <Badge>{t("chat.chatMemberExecution.memberActivity")}</Badge>
      {needsAttention ? <Badge tone="warning">{status}</Badge> : (
        <span className={cn("inline-flex items-center gap-1", state === "failed" ? "text-xs text-destructive" : "text-xs text-muted-foreground")}>
          {(state === "running" || state === "queued") && <LoaderCircle size={12} aria-hidden="true" className="shrink-0 motion-safe:animate-spin" />}
          {status}
        </span>
      )}
      <ChevronDown size={14} aria-hidden="true" className="shrink-0 transition-transform group-data-[state=open]/member:rotate-180" />
      <span className={cn("w-full pl-7 text-xs", needsAttention ? "font-medium text-warning" : "text-muted-foreground")}>{toolCount ? t("chat.chatMemberExecution.toolCalls", { value1: toolCount , count: toolCount }) : ""}{needsAttention ? t("chat.chatMemberExecution.pleaseProcessTheRequestBelow") : t("chat.chatMemberExecution.viewExecutionProcess")}</span>
    </DisclosureTrigger>
    <DisclosureContent className="min-w-0 border-t border-border bg-background p-3">{children}</DisclosureContent>
  </DisclosureRoot>;
}
