import { cva } from "class-variance-authority";
import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { cn } from "../lib/utils";

export type ContextSegment = { category: string; tokens: number };

// 顺序与 contracts/agentbot/v1 ContextUsageCategories 一致；未知分类不展示。
const CATEGORIES = (t: Translator = fallbackTranslator) => ([
  { id: "system_prompt", label: t("chat.contextBreakdown.systemPrompt"), fill: "fill-context-system", dot: "bg-context-system", text: "text-context-system" },
  { id: "rules", label: t("chat.contextBreakdown.rulesAndProjectContext"), fill: "fill-context-rules", dot: "bg-context-rules", text: "text-context-rules" },
  { id: "skills", label: "Skills", fill: "fill-context-skills", dot: "bg-context-skills", text: "text-context-skills" },
  { id: "agents", label: t("chat.contextBreakdown.customAgent"), fill: "fill-context-agents", dot: "bg-context-agents", text: "text-context-agents" },
  { id: "tools", label: t("chat.contextBreakdown.toolDefinition"), fill: "fill-context-tools", dot: "bg-context-tools", text: "text-context-tools" },
  { id: "mcp_tools", label: t("chat.contextBreakdown.mcpTools"), fill: "fill-context-mcp", dot: "bg-context-mcp", text: "text-context-mcp" },
  { id: "messages", label: t("chat.contextBreakdown.conversationMessage"), fill: "fill-context-user", dot: "bg-context-user", text: "text-context-user" },
  { id: "user_messages", label: t("chat.contextBreakdown.userMessages"), fill: "fill-context-user", dot: "bg-context-user", text: "text-context-user" },
  { id: "assistant_messages", label: t("chat.contextBreakdown.assistantReply"), fill: "fill-context-assistant", dot: "bg-context-assistant", text: "text-context-assistant" },
  { id: "tool_results", label: t("chat.contextBreakdown.toolResults"), fill: "fill-context-tool-results", dot: "bg-context-tool-results", text: "text-context-tool-results" },
  { id: "summaries", label: t("chat.contextBreakdown.compressedSummary"), fill: "fill-context-summaries", dot: "bg-context-summaries", text: "text-context-summaries" },
  { id: "extension_messages", label: t("chat.contextBreakdown.injectedExtensions"), fill: "fill-context-extension", dot: "bg-context-extension", text: "text-context-extension" },
  { id: "other", label: t("chat.contextBreakdown.other"), fill: "fill-muted-foreground", dot: "bg-muted-foreground", text: "text-muted-foreground" },
] as const);

export type ContextBreakdownItem = (ReturnType<typeof CATEGORIES>)[number] & { tokens: number };

export function contextBreakdownItems(breakdown: ContextSegment[] | undefined, used: number | undefined, t: Translator = fallbackTranslator): ContextBreakdownItem[] {
  if (!breakdown?.length || !used) return [];
  return CATEGORIES(t).flatMap((category) => {
    const tokens = breakdown.find((segment) => segment.category === category.id)?.tokens;
    return typeof tokens === "number" && Number.isFinite(tokens) && tokens > 0 ? [{ ...category, tokens }] : [];
  });
}

export function contextBreakdownSummary(items: ContextBreakdownItem[], locale: string = "zh-CN") {
  return items.map((item) => `${item.label} ${item.tokens.toLocaleString(locale)}`).join("，");
}

// label 存在时条形图自身承担可访问名称；否则由相邻明细列表提供文本。
export function ContextBreakdownBar({ items, scale, label, className }: { items: ContextBreakdownItem[]; scale: number; label?: string; className?: string }) {
  let offset = 0;
  return <svg viewBox="0 0 100 4" preserveAspectRatio="none" className={cn("h-1.5 w-full overflow-hidden rounded-full", className)} {...(label ? { role: "img", "aria-label": label } : { "aria-hidden": true })}>
    <rect x="0" y="0" width="100" height="4" className="fill-border" />
    {scale > 0 && items.map((item) => {
      const width = item.tokens / scale * 100;
      const x = offset;
      offset += width;
      return <rect key={item.id} x={x} y="0" width={width} height="4" className={item.fill} />;
    })}
  </svg>;
}

const percentageRecipe = cva("w-14 text-right tabular-nums", {
  variants: { tone: { muted: "text-muted-foreground", category: "" } }, defaultVariants: { tone: "muted" },
});

export function ContextBreakdownList({ items, total, estimated = true, percentageTone = "muted", className }: {
  items: ContextBreakdownItem[]; total?: number; estimated?: boolean; percentageTone?: "muted" | "category"; className?: string;
}) {
  const { locale, t } = useI18n();
  const denominator = total ?? items.reduce((sum, item) => sum + item.tokens, 0);
  const percentage = (tokens: number) => denominator > 0 ? `${new Intl.NumberFormat(locale, { minimumFractionDigits: 1, maximumFractionDigits: 1 }).format(tokens / denominator * 100)}%` : "—";
  return <ul className={cn("grid gap-1", className)} aria-label={t("chat.contextBreakdown.contextUsageBreakdown")}>
    {items.map((item) => <li key={item.id} className="flex items-center gap-2">
      <span className={cn("size-2 shrink-0 rounded-full", item.dot)} aria-hidden="true" />
      <span className="min-w-0 flex-1 truncate">{item.label}</span>
      <span className="tabular-nums text-muted-foreground">{estimated ? "~" : ""}{item.tokens.toLocaleString(locale)}</span>
      <span className={cn(percentageRecipe({ tone: percentageTone }), percentageTone === "category" && item.text)}>{percentage(item.tokens)}</span>
    </li>)}
  </ul>;
}
