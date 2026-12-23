import type { MessageKey, Translator } from "./i18n";

const OFFICIAL_MCP_DESCRIPTION_KEYS: Record<string, MessageKey> = {
  context7: "builtinMcp.description.context7",
  github: "builtinMcp.description.github",
  linear: "builtinMcp.description.linear",
  jira: "builtinMcp.description.jira",
  lark: "builtinMcp.description.lark",
};

const HAN_CHARACTER = /[\u4e00-\u9fff]/;

/** Localizes built-in and official preset MCP descriptions when UI language is non-Chinese. */
export function officialMCPDescription(
  t: Translator,
  name: string | undefined,
  rawDescription: string | undefined,
  options?: { builtin?: boolean },
): string {
  const trimmed = rawDescription?.trim() ?? "";
  const slug = name?.trim().toLowerCase() ?? "";
  const key = OFFICIAL_MCP_DESCRIPTION_KEYS[slug];
  if (!key) return trimmed;
  const localized = t(key);
  if (!HAN_CHARACTER.test(localized)) {
    if (!trimmed) return localized;
    if (options?.builtin && HAN_CHARACTER.test(trimmed)) return localized;
    return trimmed;
  }
  return trimmed || localized;
}
