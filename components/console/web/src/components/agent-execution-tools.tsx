import { useState } from "react";
import { ToolCard, type ACPTool } from "./agent-acp-timeline";
import { ACPToolDiffList } from "./agent-tool-diffs";
import { useI18n } from "./use-i18n";
import { SelectControl } from "./ui/select";

export const ACP_TOOL_KINDS = ["read", "edit", "delete", "move", "search", "execute", "think", "fetch", "switch_mode", "other"] as const;

// 未识别和扩展 kind 保留在“其他”，不从工具标题或输入猜测协议类型。
export function acpToolKind(kind?: string): typeof ACP_TOOL_KINDS[number] {
  return ACP_TOOL_KINDS.find(value => value === kind) ?? "other";
}

export function ACPExecutionTools({ tools, query }: {
  tools: ACPTool[]; query: string;
}) {
  const { t } = useI18n();
  const [kind, setKind] = useState("all");
  const [view, setView] = useState("calls");
  const filtered = tools.filter(tool => kind === "all" || acpToolKind(tool.kind) === kind);
  const fileCount = new Set(filtered.flatMap(tool => tool.diffs ?? []).map(diff => diff.path)).size;
  const matches = (value: string) => value.toLocaleLowerCase().includes(query.toLocaleLowerCase());
  const visible = filtered.filter(tool => matches(`${tool.title} ${tool.input ?? ""} ${tool.content ?? ""} ${tool.locations.join(" ")}`));
  const options = [
    { value: "all", label: `${t("chat.execution.allTools")} · ${tools.length}` },
    ...ACP_TOOL_KINDS.map(value => ({ value, label: `${t(`chat.execution.toolKind.${value}`)} · ${tools.filter(tool => acpToolKind(tool.kind) === value).length}` })),
  ];
  return <div className="grid min-w-0 gap-3">
    <div className="flex min-w-0 flex-wrap gap-2">
      <SelectControl ariaLabel={t("chat.execution.toolKind")} placeholder={t("chat.execution.allTools")} value={kind} options={options} onChange={setKind} triggerClassName="w-auto min-w-0 max-w-full text-xs" />
      <SelectControl ariaLabel={t("chat.execution.toolView")} placeholder={t("chat.execution.toolCalls")} value={view} options={[{ value: "calls", label: t("chat.execution.toolCalls") }, { value: "changes", label: `${t("chat.execution.fileChanges")} · ${fileCount}` }]} onChange={setView} triggerClassName="w-auto min-w-0 max-w-full text-xs" />
    </div>
    {view === "changes" ? <ACPToolChanges tools={filtered} query={query} /> : visible.length ? <div className="grid gap-2">{visible.map(tool => <ToolCard key={tool.id} tool={tool} />)}</div> : <p className="text-sm text-muted-foreground">{t("chat.execution.empty")}</p>}
  </div>;
}

function ACPToolChanges({ tools, query }: { tools: ACPTool[]; query: string }) {
  const { t } = useI18n();
  const diffs = tools.flatMap(tool => tool.diffs ?? []);
  const visible = diffs.filter(diff => `${diff.path} ${diff.oldText} ${diff.newText}`.toLocaleLowerCase().includes(query.toLocaleLowerCase()));
  if (!visible.length) return <p className="text-sm text-muted-foreground">{t(!query && !diffs.length ? "chat.execution.noReportedDiffs" : "chat.execution.empty")}</p>;
  return <ACPToolDiffList diffs={visible} />;
}
