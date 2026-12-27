import type { ReactNode } from "react";
import type { Translator } from "../lib/i18n";
import { useI18n } from "../components/use-i18n";
import { useQuery } from "@tanstack/react-query";
import { MessageCircle, RefreshCw } from "lucide-react";
import { Button } from "../components/ui/button";
import { Switch } from "../components/ui/switch";
import { getEnterpriseMessageChannelStatus } from "../lib/http-api";
import { adaptivePollInterval } from "../lib/query-feedback";
import type { EnterpriseMessageChannelState } from "../lib/types";
import { EnterpriseBotPermissions } from "./enterprise-bot-permissions";
import type { SupportedProvider } from "./enterprise-connectors/provider-helpers";

const messageChannelStateCopy: (t: Translator) => Record<EnterpriseMessageChannelState, string> = (t: Translator) => ({
	disabled: t("settings.enterpriseMessageChannelSettings.disabled"),
	connecting: t("settings.enterpriseMessageChannelSettings.connecting"),
	connected: t("settings.enterpriseMessageChannelSettings.connected"),
	reconnecting: t("settings.enterpriseMessageChannelSettings.reconnecting"),
	disconnected: t("settings.enterpriseMessageChannelSettings.disconnectedWaitingToReconnect"),
	connection_failed: t("settings.enterpriseMessageChannelSettings.connectionFailedCheckCredentialsBotCapabilitiesEventSubscriptionsAnd"),
	configuration_unavailable: t("settings.enterpriseMessageChannelSettings.unableToLoadConfigurationPersistentConnectionStopped"),
});

const stateTone = (state: EnterpriseMessageChannelState | undefined) => state === "connected" ? "ok" : state === "connection_failed" || state === "configuration_unavailable" ? "error" : state === "disabled" || !state ? "idle" : "pending";

export function EnterpriseMessageChannelSettings({ organizationId, provider, providerLabel, enabled, savedEnabled, revision, disabled, conflict, onChange, children }: {
	organizationId: string;
	provider: SupportedProvider;
	providerLabel: string;
	enabled: boolean;
	savedEnabled: boolean;
	revision: number;
	disabled?: boolean;
	conflict?: string;
	onChange: (value: boolean) => void;
	children?: ReactNode;
}) { const { t } = useI18n();
	const isLark = provider === "lark" || provider === "feishu";
	const status = useQuery({ queryKey: ["admin", "enterprise-connector", "message-status", organizationId, provider, revision], queryFn: () => getEnterpriseMessageChannelStatus(organizationId, provider), enabled: Boolean(organizationId) && revision > 0, refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000 }), retry: false });
	const state = status.data?.state;
	const tone = stateTone(state);
	const label = status.isError ? t("settings.enterpriseMessageChannelSettings.unableToLoadStatus") : status.data ? messageChannelStateCopy(t)[state ?? "disabled"] ?? t("settings.enterpriseMessageChannelSettings.unknownStatus") : revision > 0 ? t("settings.enterpriseMessageChannelSettings.loading") : t("settings.enterpriseMessageChannelSettings.connectsAfterSavingConfiguration");
	return <section className="py-4" aria-labelledby="message-channel-title" data-slot="message-channel">
		<div className="flex items-start gap-3">
			<MessageCircle className="mt-0.5 shrink-0 text-muted-foreground" size={17} aria-hidden="true" />
			<div className="min-w-0 flex-1">
				<label id="message-channel-title" className="cursor-pointer text-sm font-medium text-foreground" htmlFor="enterprise-message-enabled">{t("settings.enterpriseMessageChannelSettings.platformBot")}</label>
				<p id="enterprise-message-desc" className="mt-1 text-xs leading-5 text-muted-foreground">{t("catalog.sentences.enterprise_message_channel_settings.use30", { value0: providerLabel })}</p>
				{conflict && !enabled && <p role="alert" className="mt-1.5 text-xs leading-5 text-destructive">{t("catalog.sentences.enterprise_message_channel_settings.the31", { value0: conflict, value1: providerLabel })}</p>}
			</div>
			<Switch id="enterprise-message-enabled" aria-label={t("settings.enterpriseMessageChannelSettings.platformBot")} aria-describedby="enterprise-message-desc" checked={enabled} disabled={disabled} onCheckedChange={onChange} />
		</div>
		{isLark && <EnterpriseBotPermissions key={provider} providerLabel={providerLabel} />}
		{children}
		{(enabled || savedEnabled || status.isError || Boolean(status.data?.lastError)) && <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2 pl-7">
			<div role="status" aria-label={t("settings.enterpriseMessageChannelSettings.persistentConnectionStatus")} className="flex min-w-0 flex-wrap items-center gap-2 text-xs text-muted-foreground" data-state={tone}>
				<span className={`inline-block size-2 shrink-0 rounded-full ${tone === "ok" ? "bg-success" : tone === "error" ? "bg-destructive" : tone === "pending" ? "bg-warning" : "bg-muted-foreground"}`} aria-hidden="true" />
				<span>{t("settings.enterpriseMessageChannelSettings.serverStatus")}<strong className="font-medium text-foreground">{label}</strong></span>
				{enabled !== savedEnabled && <span className="text-muted-foreground">· {enabled ? t("settings.enterpriseMessageChannelSettings.theConnectionWillStartAfterSaving") : t("settings.enterpriseMessageChannelSettings.theConnectionWillStopAfterSaving")}</span>}
				{status.data?.lastError && <span className="w-full break-words text-xs text-destructive">{status.data.lastError}</span>}
			</div>
			{revision > 0 && <Button type="button" size="xs" variant="ghost" disabled={status.isFetching} aria-label={t("settings.enterpriseMessageChannelSettings.refreshConnectionStatus")} onClick={() => void status.refetch()}><RefreshCw className="size-3" aria-hidden="true" />{t("settings.enterpriseMessageChannelSettings.refresh")}</Button>}
		</div>}
	</section>;
}
