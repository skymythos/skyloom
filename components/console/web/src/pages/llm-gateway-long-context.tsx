import { X } from "lucide-react";
import type { Translator } from "../lib/i18n";
import type { LLMLongContextPrices } from "../lib/types";
import { Button } from "../components/ui/button";

const longContextFields = [
  ["inputUsdPerMillion", "settings.llmGatewaySettingsPage.input"],
  ["outputUsdPerMillion", "settings.llmGatewaySettingsPage.output"],
  ["reasoningUsdPerMillion", "settings.llmGatewaySettingsPage.reasoning"],
  ["cacheReadUsdPerMillion", "settings.llmGatewaySettingsPage.cacheReads"],
  ["cacheWriteUsdPerMillion", "settings.llmGatewaySettingsPage.cacheWrites"],
] as const;

export function longContextSummary(locale: string, t: Translator, prices: LLMLongContextPrices | undefined): string {
  if (!prices) return t("settings.llmGatewaySettingsPage.noLongContextPricing");
  const rates = longContextFields.flatMap(([key, label]) => prices[key] ? [`${t(label)} ${prices[key]}`] : []).join(" · ");
  return t("settings.llmGatewaySettingsPage.longContextAbove", { value0: prices.thresholdTokens.toLocaleString(locale), value1: rates });
}

export function sameLongContext(left: LLMLongContextPrices | undefined, right: LLMLongContextPrices | undefined): boolean {
  if (!left || !right) return left === right;
  return left.thresholdTokens === right.thresholdTokens && longContextFields.every(([key]) => (left[key] ?? 0) === (right[key] ?? 0));
}

/** 长上下文价格只能从目录采用，这里只读显示并允许清除。清除后焦点移到同组的第一个价格输入框。 */
export function LongContextPricing({ locale, t, modelId, prices, disabled, onClear }: { locale: string; t: Translator; modelId: string; prices: LLMLongContextPrices | undefined; disabled: boolean; onClear: () => void }) {
  if (!prices) return null;
  return <div className="mt-3 flex min-w-0 items-center justify-between gap-2 text-xs" data-slot="gateway-model-long-context">
    <div className="min-w-0"><span className="font-medium">{t("settings.llmGatewaySettingsPage.longContextPricing")}</span><span className="ml-2 text-muted-foreground">{longContextSummary(locale, t, prices)}</span></div>
    <Button type="button" size="icon" variant="ghost" aria-label={t("settings.llmGatewaySettingsPage.clearLongContextPricing", { value0: modelId })} disabled={disabled} onClick={(event) => { const fieldset = event.currentTarget.closest("fieldset"); onClear(); fieldset?.querySelector("input")?.focus(); }}><X size={14} /></Button>
  </div>;
}
