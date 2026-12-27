import { Globe2, Hash, MessageCircle } from "lucide-react";
import type { Translator } from "../../lib/i18n";
import type { EnterpriseProvider, EnterpriseProviderCapabilities, EnterpriseProviderConfiguration } from "../../lib/types";

export type SupportedProvider = EnterpriseProvider;

export const providers: SupportedProvider[] = ["lark", "feishu", "slack", "wecom", "dingtalk"];

export function isSupportedEnterpriseProvider(value: string): value is SupportedProvider {
	return providers.includes(value as SupportedProvider);
}

export const imOnly = (provider: SupportedProvider) => provider === "wecom" || provider === "dingtalk";
export const supportsEnterpriseTenantField = (provider: SupportedProvider) => provider === "slack" || imOnly(provider);
export const providerName = (t: Translator, provider: SupportedProvider) =>
	provider === "lark" ? "Lark" : provider === "feishu" ? t("settings.enterpriseConnectorSettingsPage.lark") : provider === "wecom" ? t("settings.enterpriseConnectorSettingsPage.wecom") : provider === "dingtalk" ? t("settings.enterpriseConnectorSettingsPage.dingtalk") : "Slack";
export const supportsLarkCLI = (provider: SupportedProvider): provider is "lark" | "feishu" => provider === "lark" || provider === "feishu";
export const supportsPlatformBot = (provider: SupportedProvider): boolean => providers.includes(provider);
export const providerRegion = (provider: SupportedProvider): EnterpriseProviderConfiguration["region"] =>
	provider === "lark" ? "lark" : provider === "feishu" ? "feishu" : imOnly(provider) ? "china" : "global";
export const providerDescription = (t: Translator, provider: SupportedProvider) =>
	imOnly(provider) ? t("settings.enterpriseConnectorSettingsPage.imOnlyDescription") : supportsLarkCLI(provider) ? t("settings.enterpriseConnectorSettingsPage.platformBotDocumentAuthorizationAndEnterpriseLogin") : t("settings.enterpriseConnectorSettingsPage.enterpriseLoginAndPersonalAuthorization");
export const providerIcon = (provider: SupportedProvider) => provider === "lark" ? Globe2 : provider === "feishu" ? MessageCircle : Hash;

export const providerGuide = (provider: SupportedProvider) => provider === "lark" ? {
	consoleURL: "https://open.larksuite.com/app",
	credentialURL: "https://open.larksuite.com/document/server-docs/authentication-management/access-token/tenant_access_token_internal",
	redirectURL: "https://open.larksuite.com/document/common-capabilities/sso/web-application-sso/web-app-overview",
} : provider === "feishu" ? {
	consoleURL: "https://open.feishu.cn/app",
	credentialURL: "https://open.feishu.cn/document/server-docs/authentication-management/access-token/tenant_access_token_internal",
	redirectURL: "https://www.feishu.cn/content/7317091221654224898",
} : provider === "dingtalk" ? {
	consoleURL: "https://open-dev.dingtalk.com",
	credentialURL: "https://open.dingtalk.com/document/orgapp/obtain-identity-credentials",
	redirectURL: "https://open.dingtalk.com/document/orgapp/tutorial-obtaining-user-personal-information",
} : provider === "wecom" ? {
	consoleURL: "https://work.weixin.qq.com/wework_admin/frame#apps",
	credentialURL: "https://developer.work.weixin.qq.com/document/path/91039",
	redirectURL: "https://developer.work.weixin.qq.com/document/path/98151",
} : {
	consoleURL: "https://api.slack.com/apps",
	credentialURL: "https://api.slack.com/authentication/oauth-v2",
	redirectURL: "https://api.slack.com/authentication/oauth-v2#asking",
};

export function capabilitiesForProvider(_provider: SupportedProvider): EnterpriseProviderCapabilities {
	return { accountLogin: true, documents: true, imChatBot: true, organizationIM: true, autoProvision: true };
}

export const blankConfiguration = (t: Translator, organizationId: string, provider: SupportedProvider): EnterpriseProviderConfiguration => ({
	organizationId,
	id: provider,
	name: providerName(t, provider),
	region: providerRegion(provider),
	appId: "",
	botId: "",
	capabilities: capabilitiesForProvider(provider),
	externalTenantId: "",
	secretConfigured: false,
	publicBaseUrl: "",
	loginEnabled: false,
	contentEnabled: false,
	...(supportsLarkCLI(provider) ? { larkCLIEnabled: false } : {}),
	messageEnabled: false,
	autoProvision: false,
	revision: 0,
	active: false,
	policyRevision: 0,
});

export function appIdFieldLabel(t: Translator, provider: SupportedProvider): string {
	if (provider === "slack") return t("catalog.final.clientId");
	if (provider === "dingtalk") return t("settings.enterpriseConnectorSettingsPage.dingtalkAppKey");
	if (provider === "wecom") return t("settings.enterpriseConnectorSettingsPage.wecomAgentId");
	return t("catalog.final.appId");
}

export function appSecretFieldLabel(t: Translator, provider: SupportedProvider): string {
	if (provider === "slack") return t("catalog.final.clientSecret");
	if (provider === "dingtalk") return t("settings.enterpriseConnectorSettingsPage.dingtalkAppSecret");
	if (provider === "wecom") return t("settings.enterpriseConnectorSettingsPage.wecomSecret");
	return t("catalog.final.appSecret");
}

export function tenantFieldLabel(t: Translator, provider: SupportedProvider): string {
	if (provider === "dingtalk") return t("settings.enterpriseConnectorSettingsPage.dingtalkCorpId");
	if (provider === "wecom") return t("settings.enterpriseConnectorSettingsPage.wecomCorpId");
	return t("catalog.final.slackWorkspaceId");
}
