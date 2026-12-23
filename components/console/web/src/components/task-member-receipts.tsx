import type { TaskEvent } from "../lib/types";
import { useI18n } from "./use-i18n";
import { DisclosureRoot, DisclosureTrigger, DisclosureContent } from "./ui/disclosure";
import { buttonVariants } from "./ui/button";
import { ChevronRight, Users } from "lucide-react";

type Member = { name: string; status: string; text: string; conversationId?: string; sessionId?: string };

function receipts(value: unknown): Member[] {
  if (!value || typeof value !== "object" || !("members" in value) || !Array.isArray(value.members)) return [];
  return value.members.filter((row): row is Member => Boolean(row) && typeof row === "object" && typeof row.name === "string" && typeof row.status === "string" && typeof row.text === "string");
}

export function TaskMemberReceipts({ event, workspaceId }: { event: TaskEvent; workspaceId?: string }) {
  const { t } = useI18n();
  const members = receipts(event.data?.members);
  if (event.type === "session.members.started") return <p role="status" className="flex items-center gap-2 py-2 text-xs text-muted-foreground"><Users className="size-3.5" />{t("chat.composer.membersWorking")}</p>;
  return <section aria-label={t("chat.composer.memberReceipts")} className="min-w-0 border-y border-border py-2">
    <p className="mb-2 text-xs font-medium">{t("chat.composer.memberReceipts")}</p>
    {members.map((member, index) => <DisclosureRoot key={member.sessionId ?? index} className="group min-w-0">
      <DisclosureTrigger className="flex w-full items-center gap-2 rounded-md px-2 py-2 text-left text-xs outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring">
        <ChevronRight className="size-3.5 shrink-0 transition-transform group-data-[state=open]:rotate-90" /><span className="min-w-0 flex-1 truncate">{member.name}</span><span className="text-muted-foreground">{t(member.status === "ready" ? "chat.composer.memberReady" : member.status === "working" ? "chat.composer.membersWorking" : member.status === "input_required" ? "chat.composer.memberNeedsInput" : "chat.composer.memberFailed")}</span>
      </DisclosureTrigger>
      <DisclosureContent className="min-w-0 space-y-2 px-2 pb-2"><p className="max-h-64 overflow-auto whitespace-pre-wrap break-words text-xs text-muted-foreground">{member.text}</p>
        {workspaceId && member.conversationId && <a className={buttonVariants({variant:"link",size:"sm"})} href={`/w/${encodeURIComponent(workspaceId)}/chat?conversation=${encodeURIComponent(member.conversationId)}`}>{t("chat.composer.openMemberConversation")}</a>}
      </DisclosureContent>
    </DisclosureRoot>)}
  </section>;
}
