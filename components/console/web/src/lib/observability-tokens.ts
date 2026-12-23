import { translate, type Translator } from "./i18n";
export type ObservabilityTokenBreakdown = {
  input: number;
  output: number;
  unclassified?: number;
  reasoning?: number;
  cacheRead?: number;
  cacheWrite?: number;
};

export type IndexedRunTokens = {
  inputTokens: number;
  outputTokens: number;
  unclassifiedTokens?: number;
  reasoningTokens?: number;
  cacheReadTokens?: number;
  cacheWriteTokens?: number;
};

// 可观测 API 的 input 是未缓存输入，output 已包含 reasoning。
// 缓存读写是独立输入桶，合计时分别累加且不再重复累加 reasoning.
export function totalTokens(tokens: ObservabilityTokenBreakdown) {
  return tokens.input + tokens.output + (tokens.cacheRead ?? 0) + (tokens.cacheWrite ?? 0) + (tokens.unclassified ?? 0);
}

export function tokenComposition(tokens: ObservabilityTokenBreakdown) {
  const reasoning = Math.min(Math.max(tokens.reasoning ?? 0, 0), Math.max(tokens.output, 0));
  return {
    input: tokens.input,
    visibleOutput: Math.max(0, tokens.output - reasoning),
    reasoning,
    cache: (tokens.cacheRead ?? 0) + (tokens.cacheWrite ?? 0),
    unclassified: tokens.unclassified ?? 0,
  };
}

export function formatTokenBreakdown(tokens: ObservabilityTokenBreakdown, t: Translator = (key, values) => translate("zh-CN", key, values), locale: string = "zh-CN") {
  const composition = tokenComposition(tokens);
  return t("observe.observabilityTokens.inputUncachedValueOutputValueVisibleValue", { value1: formatTokenNumber(tokens.input, locale), value2: formatTokenNumber(tokens.output, locale), value3: formatTokenNumber(composition.visibleOutput, locale), value4: formatTokenNumber(composition.reasoning, locale), value5: formatTokenNumber(tokens.cacheRead ?? 0, locale), value6: formatTokenNumber(tokens.cacheWrite ?? 0, locale), value7: formatTokenNumber(tokens.unclassified ?? 0, locale) });
}

export function totalIndexedRunTokens(tokens: IndexedRunTokens) {
  return totalTokens({ input: tokens.inputTokens, output: tokens.outputTokens, cacheRead: tokens.cacheReadTokens, cacheWrite: tokens.cacheWriteTokens, unclassified: tokens.unclassifiedTokens });
}

export function formatIndexedRunTokenBreakdown(tokens: IndexedRunTokens, t: Translator = (key, values) => translate("zh-CN", key, values), locale: string = "zh-CN") {
  const reasoning = Math.min(Math.max(tokens.reasoningTokens ?? 0, 0), Math.max(tokens.outputTokens, 0));
  return t("observe.observabilityTokens.inputUncachedValueOutputValueVisibleValue", { value1: formatTokenNumber(tokens.inputTokens, locale), value2: formatTokenNumber(tokens.outputTokens, locale), value3: formatTokenNumber(Math.max(0, tokens.outputTokens - reasoning), locale), value4: formatTokenNumber(reasoning, locale), value5: formatTokenNumber(tokens.cacheReadTokens ?? 0, locale), value6: formatTokenNumber(tokens.cacheWriteTokens ?? 0, locale), value7: formatTokenNumber(tokens.unclassifiedTokens ?? 0, locale) });
}

function formatTokenNumber(value: number, locale: string = "zh-CN") {
  return new Intl.NumberFormat(locale, { notation: value >= 10_000 ? "compact" : "standard", maximumFractionDigits: 1 }).format(value);
}
