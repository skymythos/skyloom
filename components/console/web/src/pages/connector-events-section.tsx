import { useQuery } from "@tanstack/react-query";
import { connectorEventsConnectors } from "../api/generated/connector-events/connector-events";
import { useI18n } from "../components/use-i18n";
import type { AuthIdentity } from "../lib/types";
import { cn } from "../lib/utils";

export type ConnectorEventsContext = { workspaceId: string; identity: AuthIdentity };
export type ConnectorEventsProvider = "github" | "linear" | "jira";
export function connectorEventsProvider(value: string | undefined): ConnectorEventsProvider {
  return value === "linear" || value === "jira" ? value : "github";
}

export function ConnectorEventsSection({ workspaceId, connectorId }: ConnectorEventsContext & { connectorId: string; provider?: string; embedded?: boolean }) {
  const { t } = useI18n();
  const sources = useQuery({ queryKey: ["connector-events", "connectors", workspaceId], queryFn: async () => (await connectorEventsConnectors({ workspaceId })).data.connectors, retry: false });
  const source = sources.data?.find(item => item.id === connectorId);
  if (!source) return null;
  return (
    <div className="flex items-center gap-2 rounded-xl border border-border-card px-3.5 py-2.5 text-xs text-muted-foreground">
      <span
        className={cn(
          "size-1.5 shrink-0 rounded-full",
          source.ready
            ? "bg-success"
            : source.reason === "disabled" || source.reason === "webhook_disabled"
              ? "bg-warning"
              : "bg-muted-foreground",
        )}
        aria-hidden="true"
      />
      <span className="min-w-0">
        {t("connectors.webhook.personalStatus")}: {t(source.ready ? "connectors.webhook.verified" : source.reason === "disabled" ? "connectors.webhook.connectorDisabled" : source.reason === "webhook_disabled" ? "connectors.webhook.disabled" : "connectors.webhook.waiting")}
      </span>
    </div>
  );
}
