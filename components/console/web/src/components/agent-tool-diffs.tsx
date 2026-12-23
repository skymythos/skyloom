import { ChevronRight } from "lucide-react";
import type { ACPTool } from "./agent-acp-frames";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";
import { useI18n } from "./use-i18n";

export type ACPToolDiff = NonNullable<ACPTool["diffs"]>[number];

/** 渲染已上报的文件修改前后对比列表，供工具详情卡片与执行详情共用。 */
export function ACPToolDiffList({ diffs }: { diffs: ACPToolDiff[] }) {
  const { t } = useI18n();
  return <div className="min-w-0">
    {diffs.map((diff, index) => <DisclosureRoot key={`${diff.path}-${index}`} className="group/diff min-w-0 border-b border-border last:border-b-0">
      <DisclosureTrigger className="flex min-h-9 w-full min-w-0 items-center gap-2 rounded-lg px-2 py-2 text-left font-mono text-xs outline-none hover:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring">
        <ChevronRight aria-hidden="true" className="size-3 shrink-0 transition-transform group-data-[state=open]/diff:rotate-90 motion-reduce:transition-none" />
        <span className="min-w-0 truncate" title={diff.path}>{diff.path}</span>
      </DisclosureTrigger>
      <DisclosureContent>
        <div className="grid gap-2 pb-2">
          {diff.truncated && <p className="text-xs text-muted-foreground">{t("chat.agentToolActivity.theCurrentOutputPreviewIsTruncated")}</p>}
          <p className="text-xs text-muted-foreground">{t("chat.execution.before")}</p>
          <pre tabIndex={0} aria-label={`${diff.path} · ${t("chat.execution.before")}`} className="max-h-72 min-w-0 overflow-auto whitespace-pre rounded-lg bg-destructive/5 p-2 text-xs leading-5 text-foreground">{diff.oldText}</pre>
          <p className="text-xs text-muted-foreground">{t("chat.execution.after")}</p>
          <pre tabIndex={0} aria-label={`${diff.path} · ${t("chat.execution.after")}`} className="max-h-72 min-w-0 overflow-auto whitespace-pre rounded-lg bg-success/5 p-2 text-xs leading-5 text-foreground">{diff.newText}</pre>
        </div>
      </DisclosureContent>
    </DisclosureRoot>)}
  </div>;
}
