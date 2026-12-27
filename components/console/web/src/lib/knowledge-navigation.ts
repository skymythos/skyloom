import { fallbackTranslator } from "./i18n";
import { formatTranslatedError } from "./i18n-errors";
import { translate, type Translator } from "./i18n";
import type { KnowledgeDocumentSummary } from "./types";
const safeIdPattern = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$/;

export function knowledgeBaseHref(workspaceId: string, baseId: string) {
  return `/w/${encodeURIComponent(workspaceId)}/knowledge/bases/${encodeURIComponent(baseId)}`;
}

export function knowledgeRetrievalHref(
  workspaceId: string,
  options: {
    knowledgeBaseId?: string;
    mode?: "chat" | "direct";
    conversation?: string;
    q?: string;
    new?: boolean;
  } = {},
) {
  const query = new URLSearchParams();
  if (options.mode && options.mode !== "chat") query.set("mode", options.mode);
  if (options.knowledgeBaseId) query.set("knowledgeBaseId", options.knowledgeBaseId);
  if (options.conversation) query.set("conversation", options.conversation);
  if (options.q) query.set("q", options.q);
  if (options.new) query.set("new", "1");
  return `/w/${encodeURIComponent(workspaceId)}/knowledge/search${query.size ? `?${query}` : ""}`;
}

export function parseKnowledgeDocumentHref(href: string, expectedWorkspaceId?: string) {
  const trimmed = href.trim();
  if (!trimmed) return null;
  let url: URL;
  try {
    url = new URL(trimmed, "https://console.local");
  } catch {
    return null;
  }
  if (/^https?:/i.test(trimmed) && typeof window !== "undefined" && url.origin !== window.location.origin) {
    return null;
  }
  const match = /^\/w\/([^/]+)\/knowledge\/bases\/([^/]+)\/documents\/([^/]+)$/.exec(url.pathname);
  if (!match) return null;
  try {
    const workspaceId = decodeURIComponent(match[1]);
    const knowledgeBaseId = decodeURIComponent(match[2]);
    const documentId = decodeURIComponent(match[3]);
    if (!safeIdPattern.test(workspaceId) || !safeIdPattern.test(knowledgeBaseId) || !safeIdPattern.test(documentId)) {
      return null;
    }
    if (expectedWorkspaceId && workspaceId !== expectedWorkspaceId) return null;
    const rawRevision = url.searchParams.get("revisionId") ?? url.searchParams.get("revision") ?? undefined;
    const revisionId = rawRevision && safeIdPattern.test(rawRevision) ? rawRevision : undefined;
    return { workspaceId, knowledgeBaseId, documentId, revisionId };
  } catch {
    return null;
  }
}

export function knowledgeDocumentHref(
  workspaceId: string,
  baseId: string,
  documentId: string,
  options: { revisionId?: string; returnTo?: string } = {},
) {
  const query = new URLSearchParams();
  if (options.revisionId) query.set("revisionId", options.revisionId);
  if (options.returnTo) query.set("returnTo", options.returnTo);
  return `${knowledgeBaseHref(workspaceId, baseId)}/documents/${encodeURIComponent(documentId)}${query.size ? `?${query}` : ""}`;
}

export function knowledgeFolderPath(document: {
  folderPath?: string;
  path?: string;
}) {
  return (
    document.folderPath ??
    document.path?.split("/").slice(0, -1).join("/") ??
    ""
  );
}

export function knowledgeDate(value?: string, t: Translator = fallbackTranslator, locale: string = "zh-CN") {
  return value && Number.isFinite(Date.parse(value))
    ? new Intl.DateTimeFormat(locale, {
        month: "2-digit",
        day: "2-digit",
        hour: "2-digit",
        minute: "2-digit",
      }).format(new Date(value))
    : t("knowledge.knowledgeNavigation.notProvided");
}

export function knowledgeError(error: unknown, t: Translator = fallbackTranslator) {
  return formatTranslatedError(t, error, "knowledge.knowledgeNavigation.theRequestFailedPleaseTryAgain");
}

export function knowledgeSourceLabel(document: KnowledgeDocumentSummary, t: Translator = fallbackTranslator) {
  const kind = document.sourceKind ?? "unknown";
  return {
    manual: t("knowledge.knowledgeNavigation.manualMaintenance"),
    upload: t("knowledge.knowledgeNavigation.fileUpload"),
    feishu: t("knowledgeSync.source.feishu"),
    lark: "Lark",
    slack: "Slack",
    dingtalk: t("knowledgeSync.source.dingtalk"),
    wecom: t("knowledgeSync.source.wecom"),
    github_wiki: t("knowledgeSync.source.github_wiki"),
    api: t("knowledgeSync.source.api"),
    unknown: t("knowledge.knowledgeNavigation.sourceNotRecorded"),
  }[kind];
}
