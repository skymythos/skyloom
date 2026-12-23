import { PersistedToolArtifact } from "../../components/assistant-ui/generative-ui/persisted-tool-artifact";
import { useAgentsScope } from "../../lib/fusion-agents/api-context";
import { useRef, useState } from "react";
import { ChevronRight } from "lucide-react";
import { Badge } from "../../components/ui/badge";
import { Button } from "../../components/ui/button";
import { DisclosureRoot, DisclosureTrigger, DisclosureContent } from "../../components/ui/disclosure";
import { TableCell, TableRow } from "../../components/ui/table";
import { useI18n } from "../../components/use-i18n";
import type { RunToolCall } from "../../lib/fusion-agents/contract";
import { formatDurationMillis } from "../../lib/fusion-agents/run-format";
import { readableToolContent, toolDuration, useToolContent } from "../../lib/fusion-agents/tool-trace";
import { displayTime } from "../../lib/fusion-agents/time";
import { cn } from "../../lib/utils";
import type { MessageKey } from "../../lib/i18n";

const STATUS: Record<string, MessageKey> = { pending: "automation.tools.pending", in_progress: "automation.tools.running", completed: "automation.tools.completed", failed: "automation.tools.failed", unknown: "automation.tools.unknown" };

export function RunToolCallRow({ runId, call, nodeName, showNode, contentAllowed, focusNode, onExpand }: { runId: string; call: RunToolCall; nodeName: string; showNode: boolean; contentAllowed: boolean; focusNode: (id: string) => void; onExpand: () => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const duration = toolDuration(call);
  return <TableRow id={`tool-${call.id}`} className="border-border/30">
    <TableCell className="w-28 py-2 pr-1 text-right align-top"><Badge tone="warning" className="min-h-0 rounded-sm px-2 py-1 text-xs font-semibold">{t("automation.traces.tools")}</Badge></TableCell>
    <TableCell className="py-0 pl-1">
      <DisclosureRoot open={open} onOpenChange={(value) => { setOpen(value); if (value) onExpand(); }} onKeyDown={(event) => { if (event.key === "Escape" && open) { event.stopPropagation(); setOpen(false); trigger.current?.focus(); } }}>
        <div className="flex min-w-0 items-center gap-3">
          {showNode && <Button variant="link" size="inline" className="max-w-32 truncate text-xs font-normal text-muted-foreground" aria-label={t("automation.traces.focusNode", { name: nodeName })} onClick={() => focusNode(call.nodeId)}>{nodeName}</Button>}
          <DisclosureTrigger asChild><Button ref={trigger} variant="file" size="inline" className="min-w-0 flex-1 justify-start rounded-none py-2 text-left text-sm font-normal" aria-label={t("automation.tools.inspect", { name: call.name || call.kind, number: call.attempt })}>
            <ChevronRight className={cn("size-3 shrink-0", open && "rotate-90")} />
            <span className="min-w-0 flex-1 truncate font-mono">{call.name || call.kind || call.toolCallId}</span>
            <span className="shrink-0 text-xs text-muted-foreground">{t("automation.tools.attempt", { number: call.attempt })}</span>
            <span className={cn("shrink-0 text-xs text-muted-foreground", call.status === "failed" && "text-destructive")}>{t(STATUS[call.status] ?? "automation.tools.unknown")}</span>
            {duration !== undefined && <span className="shrink-0 pr-3 text-xs tabular-nums text-muted-foreground">{formatDurationMillis(duration)}</span>}
          </Button></DisclosureTrigger>
        </div>
        <DisclosureContent role="region" aria-label={t("automation.tools.details", { name: call.name || call.kind })} className="border-t border-border/30 py-3 pr-4 pl-5 text-xs">
          {open && <ToolCallDetails runId={runId} call={call} allowed={contentAllowed} />}
        </DisclosureContent>
      </DisclosureRoot>
    </TableCell>
  </TableRow>;
}

function ToolCallDetails({ runId, call, allowed }: { runId: string; call: RunToolCall; allowed: boolean }) {
  const { t } = useI18n();
  const content = useToolContent(runId, call, allowed);
  const { root } = useAgentsScope();
  return <div className="grid min-w-0 gap-3">
    {allowed && !content.isError && !content.isPending && content.data?.runtimeGeneration === call.runtimeGeneration && root[1] && content.data?.status === "completed" && content.data.output ? <PersistedToolArtifact text={content.data.output.text} truncated={content.data.output.truncated} binding={{ artifactId: call.id, source: { workspaceId: root[1], scopeKey: JSON.stringify([root, runId, call.nodeId, call.attemptId, call.runtimeGeneration]), messageId: call.id, toolCallId: call.toolCallId } }} /> : null}
    <div className="flex flex-wrap gap-x-5 gap-y-1 text-muted-foreground"><span>{t("automation.traces.started")}: {call.startedAt ? displayTime(call.startedAt) : t("automation.traces.notRecorded")}</span><span className="break-all font-mono">{call.toolCallId}</span></div>
    {!allowed ? <p>{t("automation.tools.restricted")}</p> : content.isError ? <div role="alert" className="flex items-center gap-3"><span>{t("automation.tools.readError")}</span><Button variant="outline" size="xs" onClick={() => void content.refetch()}>{t("automation.tools.retry")}</Button></div> : content.isPending ? <p role="status">{t("automation.tools.loading")}</p> : <div className="grid min-w-0 grid-cols-2 gap-4">
      {(["input", "output"] as const).map((field) => <div key={field} className="grid min-w-0 content-start gap-2"><span className="font-medium">{t(field === "input" ? "automation.tools.arguments" : "automation.tools.result")}</span>{content.data[field] ? <><pre tabIndex={0} aria-label={t(field === "input" ? "automation.tools.arguments" : "automation.tools.result")} className="max-h-80 overflow-auto rounded-md bg-muted/40 p-3 font-mono leading-5 whitespace-pre-wrap [overflow-wrap:anywhere]">{readableToolContent(content.data[field].text, field === "output")}</pre>{content.data[field].truncated && <p className="text-muted-foreground">{t("automation.tools.truncated")}</p>}</> : <p className="text-muted-foreground">{t("automation.traces.notRecorded")}</p>}</div>)}
    </div>}
  </div>;
}
