import { ResourceActionLink } from "../resource-actions";
import { useI18n } from "../use-i18n";

export interface EmployeeSourceChat {
  conversationId: string;
  turnId?: string;
  messageId?: string;
  workspaceId?: string;
  title?: string;
  userName?: string;
}

/** 只有已保存的消息/轮次才承诺精确定位；旧来源仍可回到原会话。 */
export function EmployeeSourceChatLink({ source, workspaceId }: { source?: EmployeeSourceChat; workspaceId: string }) {
  const { t } = useI18n();
  if (!source?.conversationId) return null;
  const query = new URLSearchParams({ mode: "agent", conversation: source.conversationId });
  if (source.messageId) query.set("message", source.messageId);
  else if (source.turnId) query.set("turn", source.turnId);
  const action = t(source.messageId || source.turnId ? "employee.overview.sourceMessage" : "employee.overview.sourceConversation");
  return <div className="min-w-0 max-w-full">
    <ResourceActionLink to={`/w/${encodeURIComponent(source.workspaceId || workspaceId)}/chat?${query}`} aria-label={source.title ? `${source.title} · ${action}` : action} className="h-auto min-h-8 max-w-full justify-start whitespace-normal py-1.5 text-left">
      <span className="min-w-0 break-words [overflow-wrap:anywhere]">{source.title || action}</span>
    </ResourceActionLink>
    {source.userName && <p className="px-3 text-xs text-muted-foreground [overflow-wrap:anywhere]">{t("employee.overview.initiator", { value1: source.userName })}</p>}
  </div>;
}
