import { PageFormField, PageFormGrid } from "../../components/product/page";
import { Input } from "../../components/ui/input";
import { useI18n } from "../../components/use-i18n";
import type { EnterpriseProviderConfiguration } from "../../lib/types";
import type { SupportedProvider } from "./provider-helpers";

export interface PlatformBotSecretDraft {
	botToken: string;
	appToken: string;
	signingSecret: string;
	botSecret: string;
}

export const emptyBotSecretDraft: PlatformBotSecretDraft = {
	botToken: "",
	appToken: "",
	signingSecret: "",
	botSecret: "",
};

export function hasBotSecretChanges(draft: PlatformBotSecretDraft): boolean {
	return Boolean(draft.botToken.trim() || draft.appToken.trim() || draft.signingSecret.trim() || draft.botSecret.trim());
}

export function botCredentialsReady(provider: SupportedProvider, config: EnterpriseProviderConfiguration, secrets: PlatformBotSecretDraft): boolean {
	if (!config.messageEnabled) return true;
	if (provider === "slack") {
		const hasBotId = Boolean((config.botId || config.appId || "").trim());
		const hasBotToken = Boolean(secrets.botToken.trim() || config.botTokenConfigured);
		const hasTransport = Boolean(secrets.appToken.trim() || config.appTokenConfigured || secrets.signingSecret.trim() || config.signingSecretConfigured);
		return hasBotId && hasBotToken && hasTransport && Boolean(config.externalTenantId.trim());
	}
	if (provider === "wecom") {
		const hasBotId = Boolean((config.botId || "").trim());
		const hasBotSecret = Boolean(secrets.botSecret.trim() || config.botSecretConfigured);
		return hasBotId && hasBotSecret && Boolean(config.externalTenantId.trim());
	}
	return true;
}

export function buildBotSecretPayload(secrets: PlatformBotSecretDraft): Partial<PlatformBotSecretDraft> {
	return {
		...(secrets.botToken.trim() ? { botToken: secrets.botToken.trim() } : {}),
		...(secrets.appToken.trim() ? { appToken: secrets.appToken.trim() } : {}),
		...(secrets.signingSecret.trim() ? { signingSecret: secrets.signingSecret.trim() } : {}),
		...(secrets.botSecret.trim() ? { botSecret: secrets.botSecret.trim() } : {}),
	};
}

export function isEnterpriseDraftComplete(
	provider: SupportedProvider,
	draft: EnterpriseProviderConfiguration,
	appSecret: string,
	botSecrets: PlatformBotSecretDraft,
	validBaseURL: (value: string) => boolean,
): boolean {
	const isIMOnly = provider === "wecom" || provider === "dingtalk";
	const needsTenant = provider === "slack" || isIMOnly;
	if (isIMOnly && !draft.loginEnabled && !draft.messageEnabled) {
		return !draft.publicBaseUrl || validBaseURL(draft.publicBaseUrl);
	}
	if ((provider === "slack" || provider === "wecom") && draft.messageEnabled && !draft.loginEnabled && !draft.contentEnabled) {
		return (!draft.publicBaseUrl || validBaseURL(draft.publicBaseUrl)) && botCredentialsReady(provider, draft, botSecrets);
	}
	return Boolean(draft.appId.trim() && (draft.secretConfigured || appSecret.trim()) && validBaseURL(draft.publicBaseUrl) && (!needsTenant || draft.externalTenantId.trim()) && botCredentialsReady(provider, draft, botSecrets));
}

export function PlatformBotCredentialsFields({
	provider,
	draft,
	secrets,
	disabled,
	onChangeDraft,
	onChangeSecrets,
}: {
	provider: SupportedProvider;
	draft: EnterpriseProviderConfiguration;
	secrets: PlatformBotSecretDraft;
	disabled?: boolean;
	onChangeDraft: (patch: Partial<EnterpriseProviderConfiguration>) => void;
	onChangeSecrets: (patch: Partial<PlatformBotSecretDraft>) => void;
}) {
	const { t } = useI18n();
	if (provider === "lark" || provider === "feishu") return null;
	if (provider === "dingtalk") {
		return <div className="mt-3 pl-7" data-slot="platform-bot-credentials">
			<PageFormGrid columns={2}>
				<PageFormField htmlFor="platform-bot-id" label={t("settings.enterpriseMessageChannelSettings.dingtalkRobotCode")}>
					<Input id="platform-bot-id" autoComplete="off" spellCheck={false} disabled={disabled} value={draft.botId ?? ""} onChange={(e) => onChangeDraft({ botId: e.target.value })} placeholder={draft.appId || t("settings.enterpriseConnectorSettingsPage.dingtalkAppKeyPlaceholder")} />
				</PageFormField>
			</PageFormGrid>
		</div>;
	}
	if (provider === "wecom") {
		return <div className="mt-3 pl-7" data-slot="platform-bot-credentials">
			<PageFormGrid columns={2}>
				<PageFormField htmlFor="platform-bot-id" label={t("settings.enterpriseMessageChannelSettings.wecomBotId")}>
					<Input id="platform-bot-id" autoComplete="off" spellCheck={false} disabled={disabled} value={draft.botId ?? ""} onChange={(e) => onChangeDraft({ botId: e.target.value })} />
				</PageFormField>
				<PageFormField htmlFor="platform-bot-secret" label={t("settings.enterpriseMessageChannelSettings.wecomBotSecret")}>
					<Input id="platform-bot-secret" type="password" autoComplete="new-password" disabled={disabled} value={secrets.botSecret} onChange={(e) => onChangeSecrets({ botSecret: e.target.value })} placeholder={draft.botSecretConfigured ? t("settings.enterpriseConnectorSettingsPage.configuredEnterANewSecretToRotate") : undefined} />
				</PageFormField>
			</PageFormGrid>
		</div>;
	}
	const webhookURL = draft.publicBaseUrl ? `${draft.publicBaseUrl.replace(/\/+$/, "")}/api/v1/channels/slack/events` : "";
	return <div className="mt-3 space-y-3 pl-7" data-slot="platform-bot-credentials">
		<PageFormGrid columns={2}>
			<PageFormField htmlFor="platform-bot-id" label={t("settings.enterpriseMessageChannelSettings.slackBotAppId")}>
				<Input id="platform-bot-id" autoComplete="off" spellCheck={false} disabled={disabled} value={draft.botId ?? ""} onChange={(e) => onChangeDraft({ botId: e.target.value })} placeholder={t("settings.enterpriseMessageChannelSettings.slackBotAppIdPlaceholder")} />
			</PageFormField>
			<PageFormField htmlFor="platform-bot-token" label={t("settings.enterpriseMessageChannelSettings.slackBotToken")}>
				<Input id="platform-bot-token" type="password" autoComplete="new-password" disabled={disabled} value={secrets.botToken} onChange={(e) => onChangeSecrets({ botToken: e.target.value })} placeholder={draft.botTokenConfigured ? t("settings.enterpriseConnectorSettingsPage.configuredEnterANewSecretToRotate") : "xoxb-..."} />
			</PageFormField>
			<PageFormField htmlFor="platform-app-token" label={t("settings.enterpriseMessageChannelSettings.slackAppToken")}>
				<Input id="platform-app-token" type="password" autoComplete="new-password" disabled={disabled} value={secrets.appToken} onChange={(e) => onChangeSecrets({ appToken: e.target.value })} placeholder={draft.appTokenConfigured ? t("settings.enterpriseConnectorSettingsPage.configuredEnterANewSecretToRotate") : "xapp-..."} />
			</PageFormField>
			<PageFormField htmlFor="platform-signing-secret" label={t("settings.enterpriseMessageChannelSettings.slackSigningSecret")}>
				<Input id="platform-signing-secret" type="password" autoComplete="new-password" disabled={disabled} value={secrets.signingSecret} onChange={(e) => onChangeSecrets({ signingSecret: e.target.value })} placeholder={draft.signingSecretConfigured ? t("settings.enterpriseConnectorSettingsPage.configuredEnterANewSecretToRotate") : undefined} />
			</PageFormField>
		</PageFormGrid>
		{webhookURL && <p className="font-mono text-xs text-muted-foreground">{t("settings.enterpriseMessageChannelSettings.slackWebhookUrl")}: {webhookURL}</p>}
	</div>;
}
