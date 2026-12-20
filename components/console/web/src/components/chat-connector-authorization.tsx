import { ExternalLink, KeyRound } from "lucide-react";
import type { ChatConversationEvent } from "../lib/types";
import { parseConnectorAuthorization, type ConnectorAuthorizationRequired } from "./agent-acp-frames";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

function authorizationKey(item: ConnectorAuthorizationRequired) {
  const kind = item.connectorKind ?? "lark";
  if (kind !== "lark") return `${kind}:${item.connectorId ?? item.provider ?? "connector"}`;
  return `${kind}:${item.provider ?? "enterprise"}`;
}

// 恢复操作只投影平台持久事件，绝不从助手正文或工具返回的 URL 构造入口。
function authorizations(events: ChatConversationEvent[], turnId: string, workspaceId: string) {
  const entries = new Map<string, ConnectorAuthorizationRequired>();
  for (const event of events) {
    if (event.turnId !== turnId) continue;
    const parsed = parseConnectorAuthorization(event);
    if (!parsed || parsed.workspaceId !== workspaceId) continue;
    entries.set(authorizationKey(parsed), parsed);
  }
  return [...entries.values()];
}

function connectorHref(workspaceId: string, required: ConnectorAuthorizationRequired) {
  const base = `/w/${encodeURIComponent(workspaceId)}/connectors`;
  const kind = required.connectorKind ?? "lark";
  if (kind === "lark") {
    const query = new URLSearchParams({ type: "enterprise" });
    if (required.provider) query.set("connector", `enterprise:${required.provider}`);
    return `${base}?${query}`;
  }
  const prefix = kind === "custom_mcp" ? "mcp" : kind;
  const query = new URLSearchParams({
    connector: required.connectorId ? `${prefix}:${required.connectorId}` : prefix,
  });
  return `${base}?${query}`;
}

export function ChatConnectorAuthorization({
  events,
  turnId,
  workspaceId,
  authorizations: projected,
  onContinue,
}: {
  events: ChatConversationEvent[];
  turnId: string;
  workspaceId?: string;
  authorizations?: readonly ConnectorAuthorizationRequired[];
  onContinue?: (item: ConnectorAuthorizationRequired) => void;
}) {
  const { t } = useI18n();
  if (!workspaceId) return null;
  const items = projected !== undefined
    ? projected.filter((item) => item.workspaceId === workspaceId)
    : authorizations(events, turnId, workspaceId);
  return items.map((required) => {
    const key = authorizationKey(required);
    const isLark = !required.connectorKind || required.connectorKind === "lark";
    const isAuthorized = required.waitState === "authorized";
    const isPendingWait = required.waitState === "pending";
    const canContinueManually = required.reason !== "application_scope_missing" && !isAuthorized && Boolean(onContinue);
    const titleKey = isLark ? "chat.authorization.title" : "chat.authorization.connectorTitle";
    const headlineKey = required.reason === "application_scope_missing"
      ? "chat.authorization.applicationMissing"
      : required.reason === "connection_unavailable"
        ? (isLark ? "chat.authorization.unavailable" : "chat.authorization.connectorUnavailable")
        : (isLark ? "chat.authorization.required" : "chat.authorization.connectorRequired");
    return (
      <section key={key} aria-label={t(titleKey)} className="my-4 flex min-w-0 flex-wrap items-start gap-3 rounded-xl border border-border bg-muted/30 p-4">
        <KeyRound aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
        <div className="min-w-0 flex-1 text-xs">
          <p className="font-medium">{t(headlineKey)}</p>
          {required.reason !== "application_scope_missing" && (
            isAuthorized ? (
              <p role="status" className="mt-1 font-medium text-foreground">{t("chat.authorization.statusAuthorized")}</p>
            ) : (
              <>
                {isPendingWait && <p className="mt-1 text-foreground">{t("chat.authorization.statusPending")}</p>}
                <p className="mt-1 text-muted-foreground">{t("chat.authorization.continue")}</p>
              </>
            )
          )}
          {required.reason === "application_scope_missing" && (
            <p className="mt-1 text-muted-foreground">{t("chat.authorization.continue")}</p>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {canContinueManually && (
            <Button type="button" variant="secondary" size="sm" onClick={() => onContinue?.(required)}>
              {t("chat.authorization.manualContinue")}
            </Button>
          )}
          <Button asChild variant="outline" size="sm">
            <a href={connectorHref(workspaceId, required)} target="_blank" rel="noopener noreferrer">
              {t("chat.authorization.open")}
              <ExternalLink aria-hidden="true" className="ml-2 size-3.5" />
            </a>
          </Button>
        </div>
      </section>
    );
  });
}
