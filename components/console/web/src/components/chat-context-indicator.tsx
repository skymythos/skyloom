import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "./ui/popover";
import { ContextBreakdownBar, ContextBreakdownList, contextBreakdownItems, type ContextSegment } from "./context-breakdown";
import { contextStatTime, type ContextUsage } from "../lib/context-usage";

export type ChatContextSegment = ContextSegment;
export type ChatContextUsage = ContextUsage;

export function ChatContextIndicator({ usage, compact = false }: { usage?: ChatContextUsage; compact?: boolean }) {
  const { locale, t } = useI18n();
  const { used, capacity, percent } = contextMeter(usage);
  const observedAt = contextStatTime(usage?.observedAt, locale);
  const showLabel = !compact || (percent ?? 0) >= 60;
  const percentText = percent === undefined ? "—" : `${percent}%`;
  return <Popover>
    <PopoverTrigger asChild>
      <Button type="button" variant="ghost" size="sm" className="min-h-8 shrink-0 gap-1 px-1.5" aria-label={t("chat.chatContextIndicator.contextUsageDetails")} title={compact ? `${t("chat.chatContextIndicator.usageLabel")} ${percentText}` : undefined}>
        <svg viewBox="0 0 20 20" className="size-4 -rotate-90" aria-hidden="true" fill="none">
          <circle cx="10" cy="10" r="7" className="stroke-border" strokeWidth="2" />
          <circle cx="10" cy="10" r="7" className="stroke-muted-foreground" strokeWidth="2" pathLength="100" strokeDasharray={`${percent ?? 0} 100`} />
        </svg>{showLabel && <span className="text-2xs">{t("chat.chatContextIndicator.usageLabel")}</span>}<span className="text-2xs tabular-nums">{percentText}</span>
      </Button>
    </PopoverTrigger>
    <PopoverContent side="top" aria-label={t("chat.chatContextIndicator.contextWindow")} className="max-h-[var(--radix-popover-content-available-height)] w-96 overflow-y-auto overscroll-contain p-3 text-xs leading-5">
      <div className="flex items-baseline justify-between gap-3">
        <p className="font-medium">{t("chat.chatContextIndicator.contextWindow")}</p>
        <p className="text-muted-foreground">{percent === undefined ? t("chat.chatContextIndicator.usagePercentageUnknown") : t("chat.chatContextIndicator.usedRemaining", { value1: percent, value2: 100 - percent })}</p>
      </div>
      <p className="tabular-nums text-muted-foreground">{used === undefined ? t("chat.chatContextIndicator.noUsageStatisticsYet") : t("chat.chatContextIndicator.tokens", { value1: used.toLocaleString(locale), value2: capacity?.toLocaleString(locale) ?? t("chat.chatContextIndicator.capacityUnknown") })}{used !== undefined && usage?.estimated ? t("chat.chatContextIndicator.estimate") : ""}</p>
      {used !== undefined && <p className="text-2xs text-muted-foreground">{t("chat.chatContextIndicator.totalObservedAt", { value1: observedAt ?? t("chat.chatContextIndicator.timeUnknown") })}</p>}
      <ContextDetails usage={usage} />
    </PopoverContent>
  </Popover>;
}

function contextMeter(usage?: ChatContextUsage) {
  const used = contextMeterValue(usage?.usedTokens, 0);
  const capacity = contextMeterValue(usage?.capacityTokens, 1);
  const percent = used !== undefined && capacity !== undefined ? Math.min(100, Math.round(used / capacity * 100)) : undefined;
  return { used, capacity, percent };
}

function contextMeterValue(value: number | undefined, minimum: number) {
  return value !== undefined && Number.isSafeInteger(value) && value >= minimum ? value : undefined;
}

function ContextDetails({ usage }: { usage?: ChatContextUsage }) {
  const { locale, t } = useI18n();
  const items = contextBreakdownItems(usage?.breakdown, usage?.usedTokens, t);
  const detailTotal = contextDetailsTotal(usage, items);
  const detailAt = contextStatTime(usage?.breakdownObservedAt, locale);
  return <>
      {items.length > 0 && <>
        <div className="mt-3 flex justify-between gap-2 border-t border-border pt-2 text-2xs text-muted-foreground"><span>{t(usage?.breakdownEstimated === false ? "chat.chatContextIndicator.itemTokens" : "chat.chatContextIndicator.estimatedItemTokens")}</span><span>{t("chat.chatContextIndicator.shareOfUsedContext")}</span></div>
        <ContextBreakdownBar items={items} scale={detailTotal} className="mt-1" />
        <ContextBreakdownList items={items} total={detailTotal} estimated={usage?.breakdownEstimated !== false} percentageTone="category" className="mt-2" />
        <p className="mt-2 text-2xs text-muted-foreground">{t("chat.chatContextIndicator.detailsObservedAt", { value1: detailAt ?? t("chat.chatContextIndicator.timeUnknown") })}</p>
        {usage?.breakdownStatus === "stale" && <p role="status" className="mt-1 text-2xs text-warning">{t("chat.chatContextIndicator.previousDetails", { value1: detailTotal.toLocaleString(locale) })}</p>}
        {usage?.breakdownEstimated !== false && <p className="mt-1 text-2xs text-muted-foreground">{t("chat.chatContextIndicator.itemsAreEstimatedBasedOnContentAnd")}</p>}
      </>}
      {items.length === 0 && <p role="status" className="mt-2 border-t border-border pt-2 text-2xs text-muted-foreground">{t("chat.chatContextIndicator.detailsUnavailable")} {contextDetailReason(usage?.breakdownReason, t)}</p>}
      {items.length > 0 && ["timeout", "error", "empty", "unsupported"].includes(usage?.breakdownReason ?? "") && <p role="status" className="mt-1 text-2xs text-warning">{contextDetailReason(usage?.breakdownReason, t)}</p>}
  </>;
}

function contextDetailsTotal(usage: ChatContextUsage | undefined, items: ReturnType<typeof contextBreakdownItems>) {
  return usage?.breakdownUsedTokens ?? usage?.usedTokens ?? items.reduce((sum, item) => sum + item.tokens, 0);
}

function contextDetailReason(reason: string | undefined, t: ReturnType<typeof useI18n>["t"]) {
  if (reason === "pending") return t("chat.chatContextIndicator.detailsPending");
  if (reason === "timeout") return t("chat.chatContextIndicator.detailsTimeout");
  if (reason === "error") return t("chat.chatContextIndicator.detailsFailed");
  if (reason === "unsupported") return t("chat.chatContextIndicator.detailsUnsupported");
  return t("chat.chatContextIndicator.detailsNotReported");
}
