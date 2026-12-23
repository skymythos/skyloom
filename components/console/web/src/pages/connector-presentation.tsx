import { Bot, Building2, GitBranch, KeyRound, Plug, Search, Ticket } from "lucide-react";
import { ConnectorBrandIcon } from "../assets/connectors";
import { useI18n } from "../components/use-i18n";
import { cn } from "../lib/utils";
import { mcpAssetVariables } from "../lib/mcp-assets-api";
import { marketplacePublisher } from "../lib/marketplace-publisher";
import { personalModelConnectorId } from "../lib/skybot-personal-models";
import { connectorMCPContent, type ConnectorEntry, type ConnectorStatus } from "./connector-types";

export function ConnectorLogo({ entry, size = "sm" }: { entry: ConnectorEntry; size?: "sm" | "md" }) {
  let provider: string | undefined;
  if (entry.kind === "git" || entry.kind === "tracker") provider = entry.site.provider;
  else if (entry.kind === "enterprise") provider = entry.provider.id;
  else if (entry.kind === "mcp") {
    const name = entry.asset.name.toLowerCase();
    provider = name.startsWith("notion") ? "notion" : entry.asset.builtin ? name : undefined;
  }
  const Icon = entry.kind === "git" ? GitBranch : entry.kind === "model" ? Bot : entry.kind === "enterprise" ? Building2 : entry.kind === "tracker" ? Ticket : entry.kind === "custom" ? KeyRound : entry.name.toLowerCase().includes("search") ? Search : Plug;
  return <span className={cn(
    "grid shrink-0 place-items-center text-muted-foreground",
    size === "md" ? "size-10 rounded-xl border border-border-card bg-surface-subtle" : "size-9 rounded-lg bg-muted/40",
  )}><ConnectorBrandIcon provider={provider} className="size-7" fallback={<Icon className="size-5" aria-hidden="true" />} /></span>;
}

export function connectorStatusText(
  t: ReturnType<typeof useI18n>["t"],
  status: ConnectorStatus,
  { oauth = false, workspaceShared = false }: { oauth?: boolean; workspaceShared?: boolean } = {},
) {
  return status === "connected"
    ? t(workspaceShared ? "connectors.workspaceShared" : oauth ? "connectors.authorized" : "connectors.connected")
    : status === "disconnected"
      ? t(oauth ? "connectors.unauthorized" : "connectors.disconnected")
      : status === "loading"
        ? t("common.loading")
        : t(({ reauthorize: "connectors.reauthorize", ready: "connectors.ready", runtime: "connectors.runtime", unknown: "connectors.unknown" } as const)[status]);
}

export function ConnectorStatusLabel({ status, oauth = false, workspaceShared = false }: { status: ConnectorStatus; oauth?: boolean; workspaceShared?: boolean }) {
  const { t } = useI18n();
  const label = connectorStatusText(t, status, { oauth, workspaceShared });
  return <span className={cn("inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap text-2xs", status === "connected" || status === "ready" ? "text-success" : status === "reauthorize" ? "text-warning" : "text-muted-foreground")}><span className="size-1.5 rounded-full bg-current" aria-hidden="true" />{label}</span>;
}

export function useConnectorLabels() {
  const { t } = useI18n();
  const kind = (entry: ConnectorEntry) => t(({ git: "connectors.git", model: "connectors.model", enterprise: "connectors.enterprise", tracker: "connectors.tracker", custom: "connectors.custom", mcp: "connectors.mcp", registry: "connectors.mcp" } as const)[entry.kind]);
  const method = (entry: ConnectorEntry) => {
    if (entry.kind === "git") return t("connectors.oauth");
    if (entry.kind === "model") return entry.id === personalModelConnectorId ? t("connectors.skybot.authorizationMethod") : "API Key";
    if (entry.kind === "tracker") return t("connectors.trackerMethod");
    if (entry.kind === "enterprise" || entry.kind === "custom") return t("connectors.oauth");
    if (entry.kind === "registry") return t("connectors.runtime");
    const content = connectorMCPContent(entry.asset);
    const authType = Object.values(content?.mcpServers ?? {})[0]?.auth?.type;
    if (authType === "oauth") return t("connectors.oauth");
    if (authType === "enterprise_connector") return t("connectors.enterpriseAuth");
    return content && mcpAssetVariables(content).length ? t("connectors.parameters") : t("connectors.noAuth");
  };
  return { kind, method, publisher: (entry: ConnectorEntry) => entry.kind === "mcp" && entry.asset.builtin ? marketplacePublisher(t, entry.asset).label : "" };
}
