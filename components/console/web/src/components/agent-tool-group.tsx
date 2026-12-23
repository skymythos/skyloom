import { useI18n } from "./use-i18n";
import { useState, type ReactNode } from "react";
import { ChevronDown, CircleAlert, LoaderCircle, Wrench } from "lucide-react";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";
import { agentToolStatus } from "./agent-tool-activity";

// 只共享相邻工具的折叠与状态汇总；协议事件的合并与顺序由调用方维护。
export function AgentToolGroup({ statuses, children }: { statuses: Array<string | undefined>; children: ReactNode }) {
  const { t } = useI18n();
  const grouped = statuses.length > 1;
  const presentations = statuses.map(status => agentToolStatus(status, t));
  const failed = presentations.some((status) => status.state === "failed");
  const finished = grouped && presentations.every(status => ["completed", "failed", "cancelled"].includes(status.state));
  const [disclosure, setDisclosure] = useState({ finished, open: !grouped || failed });
  // 仅在整组进入终态时收起；含失败工具时保持展开，避免 MCP/工具错误被折叠隐藏。
  if (disclosure.finished !== finished) setDisclosure({ finished, open: finished ? failed : disclosure.open });
  const { open } = disclosure;
  const summary = ["failed", "running", "pending", "cancelled", "unknown", "completed"].flatMap((state) => {
    const matches = presentations.filter((status) => status.state === state);
    return matches.length ? [`${matches.length} ${matches[0]!.label}`] : [];
  }).join(" · ");
  const running = presentations.some((status) => status.state === "running");
  const Icon = running ? LoaderCircle : failed ? CircleAlert : Wrench;
  return <DisclosureRoot open={open || !grouped} onOpenChange={open => setDisclosure({ finished, open })} className="group/tools min-w-0" data-slot={grouped ? "agent-tool-group" : "agent-tool-single"}>
    {grouped && <DisclosureTrigger className="flex min-h-9 w-full min-w-0 items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs text-muted-foreground outline-none transition-colors hover:bg-surface-subtle hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring" aria-label={t("chat.agentToolGroup.toolCalls_79011e", { value1: statuses.length, value2: summary , count: statuses.length })}>
      <Icon size={14} aria-hidden="true" className={running ? "shrink-0 motion-safe:animate-spin text-primary" : failed ? "shrink-0 text-destructive" : "shrink-0"} />
      <span className="shrink-0">{t("chat.agentToolGroup.toolCalls", { value1: statuses.length , count: statuses.length })}</span>
      <span className={`min-w-0 flex-1 truncate text-right ${failed ? "text-destructive" : ""}`} title={summary}>{summary}</span>
      <ChevronDown size={14} aria-hidden="true" className="shrink-0 transition-transform group-data-[state=open]/tools:rotate-180 motion-reduce:transition-none" />
    </DisclosureTrigger>}
    <DisclosureContent forceMount hidden={grouped && !open} className={grouped ? "ml-2 grid min-w-0 gap-1 border-l border-border pl-2 data-[state=closed]:hidden" : "min-w-0"} data-slot="agent-tool-group-items">
      {children}
    </DisclosureContent>
  </DisclosureRoot>;
}
