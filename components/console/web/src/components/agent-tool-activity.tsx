import type { ToolCardComponent, ToolCardRegistry } from "./assistant-ui/tool-cards";
import { agentToolStatus } from "../lib/agent-tool-status";
import { useI18n } from "./use-i18n";
import { useEffect, useState, type ReactNode } from "react";
import { Check, ChevronDown, CircleAlert, FileText, LoaderCircle, Search, Terminal, Wrench } from "lucide-react";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";
import { ChatCopyButton } from "./chat-message-presentation";
import { cn } from "../lib/utils";

type ToolCardsModule = {
  DEFAULT_TOOL_CARD_REGISTRY: ToolCardRegistry;
  resolveToolCard: (registry: ToolCardRegistry | undefined, toolName: string) => ToolCardComponent;
};

/** 仅在展开工具详情时按需加载 TDesign 工具卡片注册表，避免聊天首屏静态引入 Card/Descriptions。 */
function createToolCardLoader(importer: () => Promise<ToolCardsModule>) {
  let loaded: ToolCardsModule | undefined;
  let request: Promise<ToolCardsModule> | undefined;
  return {
    ready: () => loaded,
    load: () => (request ??= importer().then((module) => {
      loaded = {
        DEFAULT_TOOL_CARD_REGISTRY: module.DEFAULT_TOOL_CARD_REGISTRY,
        resolveToolCard: module.resolveToolCard,
      };
      return loaded;
    }).catch((error) => {
      request = undefined;
      throw error;
    })),
  };
}

export const toolCardLoader = createToolCardLoader(() => import("./assistant-ui/tool-cards"));

export type AgentToolActivityProps = {
  title: string;
  toolName?: string;
  callId?: string;
  status?: string;
  input?: string;
  output?: string;
  durationMs?: number;
  truncated?: boolean;
  children?: ReactNode;
};

export { agentToolStatus } from "../lib/agent-tool-status";
// 各入口负责事件适配；本组件只接收可展示的数据，不解析协议或执行工具。
export function AgentToolActivity({ title, toolName, callId, status, input, output, durationMs, truncated, children }: AgentToolActivityProps) {
  const { t } = useI18n();
  const presentation = agentToolStatus(status, t);
  const failed = presentation.state === "failed";
  const [disclosure, setDisclosure] = useState({ failed, open: failed });
  // 工具首次进入 failed 终态时自动展开详情，手动折叠后不再强行重新展开。
  if (disclosure.failed !== failed) {
    setDisclosure({ failed, open: failed ? true : disclosure.open });
  }
  const { open } = disclosure;
  const [toolCards, setToolCards] = useState<ToolCardsModule | undefined>(() => toolCardLoader.ready());
  useEffect(() => {
    if (!open || toolCards) return;
    let active = true;
    void toolCardLoader.load().then((loaded) => {
      if (active) setToolCards(loaded);
    }).catch(() => {});
    return () => { active = false; };
  }, [open, toolCards]);
  const name = title.trim() || toolName?.trim() || t("chat.agentToolActivity.toolCall");
  const kind = `${toolName ?? ""} ${name}`.toLowerCase();
  const Icon = /shell|bash|command|exec|terminal|命令/.test(kind) ? Terminal : /search|grep|搜索/.test(kind) ? Search : /read|file|读取|文件/.test(kind) ? FileText : Wrench;
  const duration = durationMs !== undefined && Number.isFinite(durationMs) && durationMs >= 0 ? durationMs < 1000 ? `${durationMs}ms` : `${(durationMs / 1000).toFixed(1)}s` : undefined;
  const ToolCard = toolCards?.resolveToolCard(toolCards.DEFAULT_TOOL_CARD_REGISTRY, toolName || name);
  const detailNode = (
    <div className="grid min-w-0 gap-3">
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground"><span className="min-w-0 break-words [overflow-wrap:anywhere]">{toolName || name}</span>{duration && <span className="tabular-nums">{duration}</span>}</div>
      {input && <AgentToolOutput label={t("chat.agentToolActivity.input")} text={input} />}
      {output && <AgentToolOutput label={t("chat.agentToolActivity.output")} text={output} />}
      {!input && !output && !children && <p className="text-xs text-muted-foreground">{presentation.state === "running" ? t("chat.agentToolActivity.waitingForToolOutput") : t("chat.agentToolActivity.noExecutionDetailsAreProvidedForThis")}</p>}
      {truncated && <p className="text-xs text-muted-foreground">{t("chat.agentToolActivity.theCurrentOutputPreviewIsTruncated")}</p>}
      {children}
      <footer className="flex min-w-0 flex-wrap items-center justify-between gap-2 border-t border-border pt-2 text-xs text-muted-foreground">
        {callId && <span className="min-w-0 break-all font-mono">{t("chat.agentToolActivity.callID", { value1: callId })}</span>}
        <span className={cn("ml-auto inline-flex shrink-0 items-center gap-1", presentation.state === "failed" && "text-destructive")}>{presentation.state === "completed" && <Check size={13} aria-hidden="true" />}{presentation.label}</span>
      </footer>
    </div>
  );
  return <DisclosureRoot open={open} onOpenChange={(nextOpen) => setDisclosure({ failed, open: nextOpen })} className="group/tool min-w-0" data-slot="agent-tool-activity" data-status={presentation.state}>
    <DisclosureTrigger className="flex min-h-9 w-full min-w-0 items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs text-muted-foreground outline-none transition-colors hover:bg-surface-subtle hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring" aria-label={`${name} · ${presentation.label}`}>
      {presentation.state === "running" ? <LoaderCircle size={14} aria-hidden="true" className="shrink-0 motion-safe:animate-spin" /> : presentation.state === "failed" ? <CircleAlert size={14} aria-hidden="true" className="shrink-0 text-destructive" /> : <Icon size={14} aria-hidden="true" className="shrink-0" />}
      <span className="min-w-0 flex-1 truncate" title={name}>{name}</span>
      <span className={cn("shrink-0 text-xs", presentation.state === "failed" && "text-destructive")}>{presentation.label}</span>
      <ChevronDown size={14} aria-hidden="true" className="shrink-0 transition-transform group-data-[state=open]/tool:rotate-180 motion-reduce:transition-none" />
    </DisclosureTrigger>
    <DisclosureContent className="min-w-0 pb-2 pt-1" data-slot="agent-tool-detail">
      {ToolCard ? (
        <ToolCard toolName={toolName || name} toolCallId={callId || ""} messageId={callId || ""} args={parseToolPayload(input)} result={parseToolPayload(output)} status={presentation.state} detailOnly detail={detailNode} />
      ) : (
        <div className="min-w-0 rounded-lg border border-border bg-surface-raised p-3" data-testid="tool-card" data-tool-call-id={callId || ""} data-tool-name={toolName || name} data-tool-status={presentation.state}>
          {detailNode}
        </div>
      )}
    </DisclosureContent>
  </DisclosureRoot>;
}

export function AgentToolOutput({ label, text }: { label: string; text: string }) {
  const { t } = useI18n();
  return <section className="min-w-0" aria-label={label}>
    <div className="mb-1 flex items-center justify-between gap-2 text-xs text-muted-foreground"><span>{label}</span><ChatCopyButton text={text} label={t("chat.agentToolActivity.copy", { value1: label })} /></div>
    <pre tabIndex={0} aria-label={t("chat.agentToolActivity.content", { value1: label })} className="max-h-72 min-w-0 overflow-auto overscroll-contain rounded-md bg-background p-2 font-mono text-xs leading-5 text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"><code>{text}</code></pre>
  </section>;
}

/** 原始文本仍由详情提供复制；结构化内容只用于只读卡片投影。 */
function parseToolPayload(text?: string): unknown {
  if (text === undefined) return undefined;
  try { return JSON.parse(text); } catch { return text; }
}
