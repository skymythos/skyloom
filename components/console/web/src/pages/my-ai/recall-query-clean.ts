import { readAssistantMessageContext } from "../../lib/assistant-message-context";
import type { PersonalMemoryRecallEvent } from "../../lib/types";

type CleanedRecallCapability = {
  kind: "skill" | "mcp";
  label: string;
};

export type CleanedRecallQuery = {
  text: string;
  hasPageContext: boolean;
  pageTitle?: string;
  capabilities?: CleanedRecallCapability[];
  promptText?: string;
};

export type CleanedPersonalRecallEvent = PersonalMemoryRecallEvent & {
  cleanQuery: string;
  hasPageContext: boolean;
  pageTitle?: string;
  scopeEntries: Array<{ scope: "conversation" | "task" | "personal"; scopeId?: string }>;
};

const PAGE_CONTEXT_MARKER = /(?:\r?\n){0,2}<fusion-assistant-page-context\b/;
const CAPABILITY_LINK_RE = /\[((?:\\.|[^\]\\])+)\]\(fusion-capability:\/\/(skill|mcp)\/([^)\s]+)\)/g;
const LEADING_CAPABILITY_LINKS_RE = /^\s*(?:\[(?:\\.|[^\]\\])+\]\(fusion-capability:\/\/(?:skill|mcp)\/[^)\s]+\)\s*)+/;
const DEDUPE_WINDOW_MS = 90_000;

function unescapeCapabilityLabel(raw: string): string {
  return raw.replace(/\\([\\[\]])/g, "$1");
}

function cleanCapabilityLinks(rawBody: string, fallback: string, hasPageContext: boolean, pageTitle?: string): CleanedRecallQuery {
  const matches = [...rawBody.matchAll(CAPABILITY_LINK_RE)];
  if (!matches.length) {
    return { text: rawBody || fallback, hasPageContext, pageTitle };
  }
  const seen = new Set<string>();
  const capabilities: CleanedRecallCapability[] = [];
  for (const match of matches) {
    const kind: CleanedRecallCapability["kind"] = match[2] === "skill" ? "skill" : "mcp";
    const label = unescapeCapabilityLabel(match[1]);
    const key = `${kind}:${label}`;
    if (!seen.has(key)) {
      seen.add(key);
      capabilities.push({ kind, label });
    }
  }
  const replaceLinks = (input: string) =>
    input.replace(CAPABILITY_LINK_RE, (_full, rawLabel: string) => `[${unescapeCapabilityLabel(rawLabel)}]`).trim();
  const text = replaceLinks(rawBody) || fallback;
  const promptText = replaceLinks(rawBody.replace(LEADING_CAPABILITY_LINKS_RE, ""));
  return { text, hasPageContext, pageTitle, capabilities, promptText };
}

function extractPageTitleFromSuffix(suffix: string): { hasPageContext: boolean; pageTitle?: string } {
  const openEnd = suffix.indexOf(">");
  if (openEnd < 0) return { hasPageContext: true };
  const closeStart = suffix.indexOf("</fusion-assistant-page-context>");
  const body = (closeStart >= 0 ? suffix.slice(openEnd + 1, closeStart) : suffix.slice(openEnd + 1)).trim();
  if (!body) return { hasPageContext: true };
  try {
    const parsed = JSON.parse(body) as { association?: unknown; title?: unknown; page?: { title?: unknown } };
    if (parsed.association === "none" && Object.keys(parsed).length === 1) {
      return { hasPageContext: false };
    }
    const pageTitle = typeof parsed.page?.title === "string"
      ? parsed.page.title
      : typeof parsed.title === "string"
        ? parsed.title
        : undefined;
    return { hasPageContext: true, pageTitle };
  } catch {
    if (/^\{\s*"association"\s*:\s*"none"\s*\}/.test(body)) {
      return { hasPageContext: false };
    }
    const titleMatch = body.match(/"title"\s*:\s*"([^"\\]{1,120})"/);
    return { hasPageContext: true, pageTitle: titleMatch?.[1] };
  }
}

/** 剥离完整或截断的 `<fusion-assistant-page-context>` 标签及内联能力协议 URI，保留人类可读的提问正文与页面标题。 */
export function cleanRecallQuery(rawQuery: string, fallback: string): CleanedRecallQuery {
  const parsed = readAssistantMessageContext(rawQuery);
  if (parsed) {
    const body = parsed.body.trim();
    const pageTitle = parsed.context?.page?.title || parsed.context?.title;
    return cleanCapabilityLinks(body, fallback, Boolean(parsed.context), pageTitle);
  }
  const marker = PAGE_CONTEXT_MARKER.exec(rawQuery);
  if (marker) {
    const body = rawQuery.slice(0, marker.index).trim();
    const meta = extractPageTitleFromSuffix(rawQuery.slice(marker.index));
    return cleanCapabilityLinks(body, fallback, meta.hasPageContext, meta.pageTitle);
  }
  return cleanCapabilityLinks(rawQuery.trim(), fallback, false);
}

function selectedFingerprint(event: PersonalMemoryRecallEvent): string {
  return event.selected.map((entry) => `${entry.id}@r${entry.revision}`).join("|");
}

function appendScopeEntry(
  list: CleanedPersonalRecallEvent["scopeEntries"],
  scope: "conversation" | "task" | "personal",
  scopeId?: string,
) {
  if (!list.some((item) => item.scope === scope && item.scopeId === scopeId)) {
    list.push({ scope, scopeId });
  }
}

/** 合并同轮双路（如 personal + conversation/task）写入的重复个人记忆召回记录。 */
export function dedupePersonalRecallEvents(
  events: PersonalMemoryRecallEvent[],
  fallback: string,
): CleanedPersonalRecallEvent[] {
  const result: Array<{ item: CleanedPersonalRecallEvent; fingerprint: string; createdMs: number }> = [];
  for (const event of events) {
    const cleaned = cleanRecallQuery(event.query, fallback);
    const fingerprint = selectedFingerprint(event);
    const createdMs = Date.parse(event.createdAt);
    const scope = event.scope ?? "personal";
    const existing = result.find((entry) => {
      if (entry.item.cleanQuery !== cleaned.text || entry.fingerprint !== fingerprint) return false;
      if (Number.isFinite(createdMs) && Number.isFinite(entry.createdMs)) {
        return Math.abs(entry.createdMs - createdMs) <= DEDUPE_WINDOW_MS;
      }
      return entry.item.createdAt === event.createdAt;
    });
    if (!existing) {
      result.push({
        fingerprint,
        createdMs,
        item: {
          ...event,
          cleanQuery: cleaned.text,
          hasPageContext: cleaned.hasPageContext,
          pageTitle: cleaned.pageTitle,
          scopeEntries: [{ scope, scopeId: event.scopeId }],
        },
      });
      continue;
    }
    const target = existing.item;
    appendScopeEntry(target.scopeEntries, scope, event.scopeId);
    target.hasPageContext = target.hasPageContext || cleaned.hasPageContext;
    if (!target.pageTitle && cleaned.pageTitle) target.pageTitle = cleaned.pageTitle;
    const targetSpecific = Boolean(target.scope && target.scopeId);
    const incomingSpecific = Boolean(event.scope && event.scopeId);
    if (!targetSpecific && incomingSpecific) {
      target.id = event.id;
      target.scope = event.scope;
      target.scopeId = event.scopeId;
    }
  }
  return result.map((entry) => entry.item);
}
