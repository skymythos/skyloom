import type { ReactNode } from "react";
import { Bot, Building2, GitBranch, PlugZap, Ticket } from "lucide-react";
import { Link } from "react-router-dom";
import { useI18n } from "../components/use-i18n";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Switch } from "../components/ui/switch";
import { ConnectorBrandIcon } from "../assets/connectors";

export type ConnectorConfigurationSummary = {
  kind: "git" | "llm" | "enterprise" | "custom" | "tracker";
  provider?: string;
  type: string;
  fields: Array<{ label: string; value: string }>;
};

type ConnectorConfigurationCardProps = {
  item: { name: string; exposed: boolean } | { name: string; enabled: boolean };
  summary: ConnectorConfigurationSummary;
  pending: boolean;
  capabilityControl?: ReactNode;
  onToggle?: () => void;
  configureHref?: string;
  onConfigure?: (trigger: HTMLElement) => void;
  configureLabel?: string;
  onWebhook?: () => void;
  onDelete?: () => void;
  deleting?: boolean;
};

const connectorIcons = { git: GitBranch, llm: Bot, enterprise: Building2, custom: PlugZap, tracker: Ticket };

export function ConnectorConfigurationCard({ item, summary, pending, onToggle, configureHref, onConfigure, configureLabel, onWebhook, onDelete, deleting = false, capabilityControl }: ConnectorConfigurationCardProps) {
  const { t } = useI18n();
  const Icon = connectorIcons[summary.kind];
  const service = "enabled" in item;
  const checked = service ? item.enabled : item.exposed;
  const state = service ? checked ? "enabled" : "disabled" : checked ? "exposed" : "hidden";
  const toggleLabel = service ? t("settings.platformSettingsPages.trackerServiceEnabledNamed", { name: item.name }) : t("settings.connector.visibilityNamed", { name: item.name });
  const statusLabel = service ? t(checked ? "settings.gitServicesSettingsPage.enabled" : "settings.gitServicesSettingsPage.disabled") : t(checked ? "settings.gitUnified.workspaceVisible" : "settings.gitUnified.workspaceHidden");
  return <article role="listitem" aria-label={item.name} data-slot="connector-card" data-state={state} className="flex min-w-0 flex-col gap-5 rounded-xl border border-border bg-background p-5">
    <header className="flex min-w-0 items-center gap-3">
      <span aria-hidden="true" className="grid size-9 shrink-0 place-items-center rounded-lg bg-muted text-muted-foreground"><ConnectorBrandIcon provider={summary.provider} fallback={<Icon size={18} />} /></span>
      <h2 className="min-w-0 flex-1 break-words text-sm font-semibold leading-5 text-foreground">{item.name}</h2>
      <Badge tone="muted" className="shrink-0 font-medium">{summary.type}</Badge>
    </header>
    <dl data-slot="connector-configuration-summary" className="grid min-w-0 gap-2.5 text-xs leading-5">
      {summary.fields.map((field) => <div key={field.label} className="flex min-w-0 items-start gap-3">
        <dt className="w-18 shrink-0 text-muted-foreground">{field.label}</dt>
        <dd className="min-w-0 flex-1 break-all text-foreground">{field.value || t("settings.connector.notConfigured")}</dd>
      </div>)}
    </dl>
    {capabilityControl}
    <footer className="mt-auto flex min-w-0 flex-wrap items-center justify-between gap-3 border-t border-border pt-4">
      {onToggle ? <label className="inline-flex cursor-pointer items-center gap-2 text-xs text-muted-foreground"><Switch aria-label={toggleLabel} checked={checked} disabled={pending} onCheckedChange={onToggle} /><span>{service ? statusLabel : t("settings.connector.visible")}</span></label> : <span className="text-xs text-muted-foreground">{statusLabel}</span>}
      <div className="flex shrink-0 items-center gap-2">
        {onWebhook && <Button variant="outline" size="sm" aria-label={`${item.name} · ${t("connectors.webhook.title")}`} onClick={onWebhook}>Webhook</Button>}
        {configureHref && <Button asChild variant="outline" size="sm"><Link to={configureHref} aria-label={t("settings.connector.configureNamed", { name: item.name })}>{t("settings.connector.configure")}</Link></Button>}
        {onConfigure && <Button variant="outline" size="sm" aria-label={configureLabel ?? t("settings.connector.configureNamed", { name: item.name })} onClick={(event) => onConfigure(event.currentTarget)}>{t("settings.connector.configure")}</Button>}
        {onDelete && <Button variant="outline" size="sm" disabled={deleting} onClick={onDelete}>{t("settings.platformSettingsPages.delete")}</Button>}
      </div>
    </footer>
  </article>;
}
