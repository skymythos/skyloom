// @vitest-environment jsdom

import { onlineManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { activateEnterpriseProvider, getCurrentIdentity, getEnterpriseMessageChannelStatus, getEnterpriseProviderConfiguration, HTTPClientError, listOrganizations, saveEnterpriseProviderConfiguration, verifyEnterpriseProviderCredentials } from "../lib/http-api";
import { saveKnowledgeSyncCapability } from "../lib/knowledge-sync-api";
import type { EnterpriseProviderConfiguration, Organization } from "../lib/types";
import { createQueryClient } from "../lib/query-feedback";
import { translate } from "../lib/i18n";
import { LARK_BOT_RECOMMENDED_PERMISSIONS_JSON } from "../lib/lark-bot-permissions";
import { EnterpriseConnectorSettingsPage } from "./enterprise-connector-settings-page";
import { SettingsPage } from "./settings-page";
import larkIcon from "../assets/connectors/lark.png";
import slackIcon from "../assets/connectors/slack.svg";
import wecomIcon from "../assets/connectors/wecom.png";
import dingtalkIcon from "../assets/connectors/dingtalk.png";

const organization: Organization = {
	id: "org-1",
	slug: "acme",
	name: "Acme",
	status: "active",
	revision: 1,
	createdAt: "2026-08-13T00:00:00Z",
	updatedAt: "2026-08-13T00:00:00Z",
	enterpriseProviders: [
		{ organizationId: "org-1", id: "lark", name: "Lark", enabled: true, loginEnabled: true, contentGrantEnabled: false, messageEnabled: false, active: true },
		{ organizationId: "org-1", id: "feishu", name: "飞书", enabled: false, active: false },
		{ organizationId: "org-1", id: "slack", name: "Slack", enabled: false, active: false },
	],
};

it("Slack、企业微信与钉钉支持启用平台 Bot 并提交对应凭据", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("slack", { botId: "", secretConfigured: false, appId: "", externalTenantId: "T012345", loginEnabled: false, active: false }));
	renderPage("/w/workspace-a/settings/enterprise-im/slack");
	const sw = await screen.findByRole("switch", { name: "平台 Bot" });
	await user.click(sw);
	await user.type(screen.getByLabelText("Bot App ID"), "A012345");
	await user.type(screen.getByLabelText("Bot User OAuth Token"), "xoxb-slack-bot");
	await user.type(screen.getByLabelText("Socket Mode App Token（长连接）"), "xapp-slack-app");
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledWith(expect.objectContaining({
		provider: "slack", messageEnabled: true, botId: "A012345", botToken: "xoxb-slack-bot", appToken: "xapp-slack-app",
	})));
	cleanup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("wecom", { region: "china", appId: "", botId: "", secretConfigured: false, externalTenantId: "ww123", loginEnabled: false, active: false }));
	renderPage("/w/workspace-a/settings/enterprise-im/wecom");
	await user.click(await screen.findByRole("switch", { name: "平台 Bot" }));
	await user.type(screen.getByLabelText("智能机器人 Bot ID"), "wb_99");
	await user.type(screen.getByLabelText("智能机器人 Secret"), "wecom-sec");
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledWith(expect.objectContaining({
		provider: "wecom", messageEnabled: true, botId: "wb_99", botSecret: "wecom-sec",
	})));
	cleanup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("dingtalk", { region: "china", appId: "dingkey", botId: "", secretConfigured: true, externalTenantId: "dingcorp", loginEnabled: false, active: false }));
	renderPage("/w/workspace-a/settings/enterprise-im/dingtalk");
	await user.click(await screen.findByRole("switch", { name: "平台 Bot" }));
	await user.type(screen.getByLabelText("机器人 RobotCode（选填）"), "robot-01");
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledWith(expect.objectContaining({
		provider: "dingtalk", messageEnabled: true, botId: "robot-01",
	})));
});

it("企业配置目录复用各提供方品牌素材，保留配置操作", async () => {
	renderPage();
	for (const [name, source] of [["Lark", larkIcon], ["飞书", larkIcon], ["Slack", slackIcon], ["企业微信", wecomIcon], ["钉钉", dingtalkIcon]]) {
		const heading = await screen.findByRole("heading", { name, level: 3 });
		const row = heading.closest("article")!;
		const img = row.querySelector("img");
		expect(img?.getAttribute("src")).toBe(source);
		expect(img?.getAttribute("alt")).toBe("");
		expect(within(row).getByRole("button", { name: `配置 ${name}` })).toBeTruthy();
	}
});

function configuration(provider: EnterpriseProviderConfiguration["id"], overrides: Partial<EnterpriseProviderConfiguration> = {}): EnterpriseProviderConfiguration {
	return {
		organizationId: "org-1",
		id: provider,
		name: provider === "lark" ? "Lark" : provider === "feishu" ? "飞书" : "Slack",
		region: provider === "lark" ? "lark" : provider === "feishu" ? "feishu" : "global",
		appId: `${provider}-app`,
		externalTenantId: provider === "slack" ? "T012345" : `${provider}-tenant`,
		secretConfigured: true,
		publicBaseUrl: "https://fusion.example.com",
		loginCallbackUrl: `https://fusion.example.com/auth/enterprise/${provider}/callback`,
		loginEnabled: provider === "lark",
		contentEnabled: false,
		messageEnabled: false,
		autoProvision: false,
		revision: 3,
		active: provider === "lark",
		policyRevision: 5,
		updatedBy: "environment",
		updatedAt: "2026-09-20T08:00:00Z",
		...overrides,
	};
}

it("removes the retired ApiGo configuration from the provider directory and old route", async () => {
	renderPage("/w/workspace-a/settings/enterprise-im/apigo");
	const channels = await screen.findByRole("list", { name: "企业身份提供方" });
	expect(channels.querySelectorAll('[role="listitem"]')).toHaveLength(5);
	expect(screen.queryByRole("button", { name: "配置 ApiGo" })).toBeNull();
	expect(screen.queryByLabelText("ApiGo Issuer")).toBeNull();
	expect(vi.mocked(getEnterpriseProviderConfiguration).mock.calls.every(([provider]) => String(provider) !== "apigo")).toBe(true);
});

vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({
        queryKey: ["auth", "me"],
        queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
        staleTime: 60_000,
        retry: false,
        ...options,
      }),
  };
});
vi.mock("../lib/http-api", async () => ({
	HTTPClientError: (await vi.importActual<typeof import("../lib/http-api")>("../lib/http-api")).HTTPClientError,
	getCurrentIdentity: vi.fn().mockResolvedValue({ userId: "admin-user", displayName: "Admin", isAdmin: true, isSystemAdmin: true }),
	listOrganizations: vi.fn().mockImplementation(async () => [organization]),
	getEnterpriseProviderConfiguration: vi.fn().mockImplementation(async (provider: EnterpriseProviderConfiguration["id"]) => ({
		organizationId: "org-1", id: provider, name: provider === "lark" ? "Lark" : provider === "feishu" ? "飞书" : provider === "wecom" ? "企业微信" : provider === "dingtalk" ? "钉钉" : "Slack", region: provider === "lark" ? "lark" : provider === "feishu" ? "feishu" : provider === "wecom" || provider === "dingtalk" ? "china" : "global", appId: `${provider}-app`, botId: "", externalTenantId: provider === "slack" ? "T012345" : `${provider}-tenant`, secretConfigured: true, publicBaseUrl: "https://fusion.example.com", loginCallbackUrl: `https://fusion.example.com/auth/enterprise/${provider}/callback`, loginEnabled: provider === "lark", contentEnabled: false, messageEnabled: false, autoProvision: false, revision: 3, active: provider === "lark", policyRevision: 5, updatedBy: "environment", updatedAt: "2026-09-20T08:00:00Z",
	})),
	saveEnterpriseProviderConfiguration: vi.fn().mockImplementation(async (input: { provider: EnterpriseProviderConfiguration["id"]; appId: string; botId?: string; externalTenantId: string; publicBaseUrl: string; loginEnabled: boolean; contentEnabled: boolean; larkCLIEnabled?: boolean; messageEnabled?: boolean; autoProvision: boolean; expectedRevision: number }) => ({
		organizationId: "org-1", id: input.provider, name: input.provider === "lark" ? "Lark" : input.provider === "feishu" ? "飞书" : input.provider === "wecom" ? "企业微信" : input.provider === "dingtalk" ? "钉钉" : "Slack", region: input.provider === "lark" ? "lark" : input.provider === "feishu" ? "feishu" : input.provider === "wecom" || input.provider === "dingtalk" ? "china" : "global", appId: input.appId, botId: input.botId, externalTenantId: input.provider === "lark" || input.provider === "feishu" ? `${input.provider}-verified-tenant` : input.externalTenantId, secretConfigured: true, publicBaseUrl: input.publicBaseUrl, loginCallbackUrl: `${input.publicBaseUrl}/auth/enterprise/${input.provider}/callback`, loginEnabled: input.loginEnabled, contentEnabled: input.contentEnabled, larkCLIEnabled: input.larkCLIEnabled, messageEnabled: input.messageEnabled, autoProvision: input.autoProvision, revision: input.expectedRevision + 1, active: input.provider === "lark", policyRevision: 5, updatedBy: "admin-user", updatedAt: "2026-09-20T09:00:00Z",
	})),
	activateEnterpriseProvider: vi.fn().mockResolvedValue({ organizationId: "org-1", activeProvider: "feishu", revision: 6 }),
	verifyEnterpriseProviderCredentials: vi.fn().mockResolvedValue({ tenantKey: "tenant-verified-1", tenantName: "示例科技" }),
	getEnterpriseMessageChannelStatus: vi.fn().mockResolvedValue({ provider: "lark", revision: 3, state: "disabled", updatedAt: "2026-09-20T08:00:00Z" }),
}));

vi.mock("../lib/knowledge-sync-api", async (original) => {
	const mod = await original<typeof import("../lib/knowledge-sync-api")>();
	return {
		...mod,
		getKnowledgeSyncCatalog: vi.fn().mockImplementation(async () => ({
			canManage: true,
			canManageCapabilities: true,
			knowledgeBases: [],
			sources: [
				{ sourceType: "feishu", connectorId: "enterprise-feishu", name: "飞书", enabled: true, exposed: true, documentSyncEnabled: false, available: false, revision: 2 },
				{ sourceType: "lark", connectorId: "enterprise-lark", name: "Lark", enabled: true, exposed: true, documentSyncEnabled: false, available: false, revision: 2 },
			],
		})),
		saveKnowledgeSyncCapability: vi.fn().mockImplementation(async (input: { connectorId: string; documentSyncEnabled: boolean; expectedRevision: number }) => ({
			sourceType: input.connectorId === "enterprise-feishu" ? "feishu" : "lark",
			connectorId: input.connectorId,
			name: input.connectorId === "enterprise-feishu" ? "飞书" : "Lark",
			enabled: true,
			exposed: true,
			documentSyncEnabled: input.documentSyncEnabled,
			available: input.documentSyncEnabled,
			revision: input.expectedRevision + 1,
		})),
	};
});

afterEach(() => {
	cleanup();
	vi.restoreAllMocks();
	vi.clearAllMocks();
});

function renderPage(initialEntry = "/w/workspace-a/settings?section=platform-im", currentOrganization = organization) {
	const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
	const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
	client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
	return { ...render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[initialEntry]}><Routes><Route path="/w/:workspaceId/settings" element={<EnterpriseConnectorSettingsPage organization={currentOrganization} onChangeOrganization={vi.fn()} embedded />} /><Route path="/w/:workspaceId/settings/enterprise-im/:enterpriseProvider" element={<EnterpriseConnectorSettingsPage organization={currentOrganization} onChangeOrganization={vi.fn()} embedded />} /></Routes></MemoryRouter></QueryClientProvider>), client, notify };
}

it("shows one application entry per provider and never exposes the legacy callback Bot editor", async () => {
	const user = userEvent.setup();
	renderPage();
	const channels = await screen.findByRole("list", { name: "企业身份提供方" });
	expect(channels.querySelectorAll('[role="listitem"]')).toHaveLength(5);
	expect(screen.queryByText("推荐权限配置")).toBeNull();
	expect(screen.getAllByText("平台 Bot、内容授权与企业登录")).toHaveLength(2);
	await user.click(screen.getByRole("button", { name: "配置 Lark" }));
	expect(await screen.findByRole("form", { name: "Lark 应用凭据" })).toBeTruthy();
	expect(screen.queryByText("Lark Bot 回调")).toBeNull();
	expect(screen.queryByRole("button", { name: "新建 Bot" })).toBeNull();
	expect(screen.queryByLabelText("Bot Verification Token")).toBeNull();
});

it.each([ ["wecom", "企业微信"], ["dingtalk", "钉钉"] ] as const)("%s 支持无凭据激活组织 IM 渠道及可选企业登录开关", async (provider, label) => {
  const user = userEvent.setup();
  const blank = configuration(provider, { name: label, region: "china", appId: "", externalTenantId: "", secretConfigured: false, publicBaseUrl: "", loginEnabled: false, contentEnabled: false, revision: 0, active: false });
  vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(blank);
  vi.mocked(saveEnterpriseProviderConfiguration).mockResolvedValueOnce({ ...blank, revision: 1 });
  renderPage(`/w/workspace-a/settings/enterprise-im/${provider}`);
  await screen.findByText(/仅激活组织 IM 渠道时可留空/);
  expect(screen.getByRole("heading", { level: 1 }).querySelector("img")?.getAttribute("src")).toBe(provider === "wecom" ? wecomIcon : dingtalkIcon);
  expect(screen.getByRole("switch", { name: "企业登录" })).toBeTruthy();
  expect(screen.getByRole("switch", { name: "个人内容授权" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledWith(expect.objectContaining({ provider, region: "china", appId: "", externalTenantId: "", loginEnabled: false, contentEnabled: false, messageEnabled: false, autoProvision: false, expectedRevision: 0 })));
  expect(vi.mocked(saveEnterpriseProviderConfiguration).mock.calls.at(-1)?.[0]).not.toHaveProperty("appSecret");
  await user.click(await screen.findByRole("button", { name: "设为组织 IM 渠道" }));
  expect(screen.getByText(/原渠道的企业登录将不可用/)).toBeTruthy();
  expect(screen.getByText(/本地账户登录不受影响/)).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "确认切换" }));
  await waitFor(() => expect(activateEnterpriseProvider).toHaveBeenCalledWith("org-1", provider, 5));
});

it("saves and verifies Lark credentials in one server operation without rendering the secret", async () => {
	const user = userEvent.setup();
	renderPage("/w/workspace-a/settings/enterprise-im/lark");
	await screen.findByRole("form", { name: "Lark 应用凭据" });
	const secret = screen.getByLabelText("Lark App Secret") as HTMLInputElement;
	await user.type(secret, "rotated-secret-value");
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledWith(expect.objectContaining({ organizationId: "org-1", provider: "lark", appId: "lark-app", appSecret: "rotated-secret-value", publicBaseUrl: "https://fusion.example.com", expectedRevision: 3 })));
	await waitFor(() => expect(secret.value).toBe(""));
	expect(screen.getByText("无未保存的修改")).toBeTruthy();
	expect(secret.value).toBe("");
	expect(screen.getByLabelText("IM 租户 ID").textContent).toBe("lark-verified-tenant");
	expect(document.body.textContent).not.toContain("rotated-secret-value");
});

it("keeps the opened revision and unsaved draft when a background refetch returns newer data", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration)
		.mockResolvedValueOnce(configuration("lark", { appId: "opened-app", revision: 3 }))
		.mockResolvedValueOnce(configuration("lark", { appId: "background-app", revision: 4 }));
	const { client } = renderPage("/w/workspace-a/settings/enterprise-im/lark");
	const appID = await screen.findByLabelText("Lark App ID") as HTMLInputElement;
	await user.clear(appID);
	await user.type(appID, "local-draft-app");
	await client.invalidateQueries({ queryKey: ["admin", "enterprise-connector", "org-1", "lark"] });
	await waitFor(() => expect(getEnterpriseProviderConfiguration).toHaveBeenCalledTimes(2));
	expect(appID.value).toBe("local-draft-app");
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledWith(expect.objectContaining({ appId: "local-draft-app", expectedRevision: 3 })));
});

it("submits a new provider secret and capabilities together without another confirmation", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("lark", { appId: "", secretConfigured: false, revision: 0, loginEnabled: false, contentEnabled: false, active: false }));
	renderPage("/w/workspace-a/settings/enterprise-im/lark");
	await user.click(await screen.findByRole("switch", { name: "个人内容授权" }));
	await user.click(screen.getByRole("switch", { name: "平台 Bot" }));
	await user.type(screen.getByLabelText("Lark App ID"), "new-app");
	await user.type(screen.getByLabelText("Lark App Secret"), "submitted-secret");
	expect(screen.getAllByRole("button", { name: "保存配置" })).toHaveLength(1);
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledTimes(1));
	expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledWith(expect.objectContaining({ appId: "new-app", appSecret: "submitted-secret", contentEnabled: true, messageEnabled: true, loginEnabled: false, expectedRevision: 0 }));
	expect(screen.queryByRole("dialog", { name: /确认|切换/ })).toBeNull();
	expect(activateEnterpriseProvider).not.toHaveBeenCalled();
});

it.each(["lark", "feishu"] as const)("saves %s CLI enablement without configuring scopes", async (provider) => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration(provider, { contentEnabled: true, larkCLIEnabled: false }));
	renderPage(`/w/workspace-a/settings/enterprise-im/${provider}`);
	await user.click(await screen.findByRole("switch", { name: "允许 Agent 使用内置飞书 / Lark MCP" }));
	expect(screen.queryByRole("heading", { name: "Lark CLI 授权" })).toBeNull();
	expect(screen.queryByRole("textbox", { name: /权限范围/ })).toBeNull();
	expect(screen.getByText(/默认关闭；成员需要在连接器完成本人授权/)).toBeTruthy();
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledTimes(1));
	const input = vi.mocked(saveEnterpriseProviderConfiguration).mock.calls[0]![0];
	expect(input).toEqual(expect.objectContaining({ provider, larkCLIEnabled: true, contentEnabled: true }));
	expect(input).not.toHaveProperty("larkCLIScopes");
});

it("offers personal authorization for content-enabled Feishu without changing the login provider", async () => {
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("feishu", { contentEnabled: true, active: false }));
	renderPage("/w/workspace-a/settings/enterprise-im/feishu");
	expect((await screen.findByRole("link", { name: "前往连接器个人授权" })).getAttribute("href")).toBe("/w/workspace-a/connectors?type=enterprise");
	expect(activateEnterpriseProvider).not.toHaveBeenCalled();
});

it("keeps the Feishu CLI switch when personal content authorization is off", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("feishu", { contentEnabled: true, larkCLIEnabled: true }));
	renderPage("/w/workspace-a/settings/enterprise-im/feishu");
	await user.click(await screen.findByRole("switch", { name: "个人内容授权" }));
	const cli = screen.getByRole("switch", { name: "允许 Agent 使用内置飞书 / Lark MCP" });
	expect(cli.hasAttribute("disabled")).toBe(true);
	expect(cli.getAttribute("data-state")).toBe("checked");
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledWith(expect.objectContaining({ provider: "feishu", contentEnabled: false, larkCLIEnabled: true })));
});

it("does not show or submit Lark CLI configuration for Slack", async () => {
	const user = userEvent.setup();
	renderPage("/w/workspace-a/settings/enterprise-im/slack");
	const login = await screen.findByRole("switch", { name: "企业登录" });
	expect(screen.queryByText("Lark CLI 授权")).toBeNull();
	expect(screen.queryByRole("switch", { name: "允许 Agent 使用内置飞书 / Lark MCP" })).toBeNull();
	await user.click(login);
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledTimes(1));
	expect(vi.mocked(saveEnterpriseProviderConfiguration).mock.calls[0]?.[0]).not.toHaveProperty("larkCLIEnabled");
	expect(vi.mocked(saveEnterpriseProviderConfiguration).mock.calls[0]?.[0]).not.toHaveProperty("larkCLIScopes");
});

it("preserves fields and a newer secret edited while the combined save is pending", async () => {
	const user = userEvent.setup();
	let resolveSave!: (value: EnterpriseProviderConfiguration) => void;
	vi.mocked(saveEnterpriseProviderConfiguration).mockImplementationOnce(() => new Promise((resolve) => { resolveSave = resolve; }));
	renderPage("/w/workspace-a/settings/enterprise-im/lark");
	const appID = await screen.findByLabelText("Lark App ID") as HTMLInputElement;
	const secret = screen.getByLabelText("Lark App Secret") as HTMLInputElement;
	await user.type(secret, "submitted-secret");
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledTimes(1));
	await user.clear(appID);
	await user.type(appID, "newer-draft-app");
	await user.clear(secret);
	await user.type(secret, "newer-secret");
	resolveSave(configuration("lark", { revision: 4 }));
	await waitFor(() => expect(screen.getByRole("button", { name: "保存配置" }).hasAttribute("disabled")).toBe(false));
	expect(appID.value).toBe("newer-draft-app");
	expect(secret.value).toBe("newer-secret");
	const footer = screen.getByRole("button", { name: "保存配置" }).closest("footer")!;
	expect(within(footer).getByRole("status").textContent).toBe("有未保存修改");
	await user.click(screen.getByRole("link", { name: "企业身份" }));
	expect(await screen.findByRole("dialog", { name: "放弃未保存的修改？" })).toBeTruthy();
});

it("shows saving and one success notification, then closes without a discard prompt", async () => {
	const user = userEvent.setup();
	let resolveSave!: (value: EnterpriseProviderConfiguration) => void;
	vi.mocked(saveEnterpriseProviderConfiguration).mockImplementationOnce(() => new Promise((resolve) => { resolveSave = resolve; }));
	const { notify } = renderPage("/w/workspace-a/settings/enterprise-im/lark");
	const url = await screen.findByLabelText("管理平台公网地址") as HTMLInputElement;
	expect(url.readOnly).toBe(true);
	expect(screen.getByText("此地址由平台公网地址统一管理。")).toBeTruthy();
	await user.type(screen.getByLabelText("Lark App Secret"), "new-secret");
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	const pending = screen.getByRole("button", { name: "正在保存…" });
	const footer = pending.closest("footer")!;
	expect(pending.getAttribute("aria-busy")).toBe("true");
	expect(pending.hasAttribute("disabled")).toBe(true);
	expect(pending.querySelector('svg[class*="animate-spin"]')).toBeTruthy();
	expect(within(footer).getByRole("status").textContent).toBe("正在保存…");
	expect(notify.success).not.toHaveBeenCalled();
	resolveSave(configuration("lark", { externalTenantId: "verified-tenant", revision: 4 }));
	await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
	await waitFor(() => expect(within(footer).getByText("无未保存的修改")).toBeTruthy());
	expect(screen.queryByText("接入设置已保存。")).toBeNull();
	expect(url.value).toBe("https://fusion.example.com");
	expect((screen.getByLabelText("Lark App Secret") as HTMLInputElement).value).toBe("");
	await user.click(screen.getByRole("link", { name: "企业身份" }));
	expect(await screen.findByRole("list", { name: "企业身份提供方" })).toBeTruthy();
	expect(screen.queryByRole("dialog", { name: "放弃未保存的修改？" })).toBeNull();
});

it.each([
	["enterprise_connector.credentials_rejected", "App ID 或 App Secret 被开放平台拒绝"],
	["enterprise_connector.scope_missing", "缺少识别企业所需的 tenant:tenant:readonly 权限"],
	["enterprise_connector.secret_unavailable", "没有可用的 App Secret"],
])("shows %s failure beside save and preserves failed close state", async (code, message) => {
	const user = userEvent.setup();
	vi.mocked(saveEnterpriseProviderConfiguration).mockRejectedValueOnce(new HTTPClientError(422, code, "rejected"));
	renderPage("/w/workspace-a/settings/enterprise-im/lark");
	const secret = await screen.findByLabelText("Lark App Secret") as HTMLInputElement;
	await user.type(secret, "kept-secret");
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	const footer = screen.getByRole("button", { name: "保存配置" }).closest("footer")!;
	expect((await within(footer).findByRole("alert")).textContent).toContain(message);
	expect(screen.getAllByRole("alert")).toHaveLength(1);
	expect(secret.value).toBe("kept-secret");
	await user.click(screen.getByRole("link", { name: "企业身份" }));
	const dialog = await screen.findByRole("dialog", { name: "放弃未保存的修改？" });
	expect(dialog.textContent).toContain("上次保存失败");
	await user.click(within(dialog).getByRole("button", { name: "放弃修改" }));
	await user.click(await screen.findByRole("button", { name: "配置 Lark" }));
	expect((await screen.findByLabelText("Lark App Secret") as HTMLInputElement).value).toBe("");
});

it.each(["Lark", "飞书"])("clears failed save feedback when reopening %s through SettingsPage", async (nextProvider) => {
	const user = userEvent.setup();
	vi.mocked(saveEnterpriseProviderConfiguration).mockRejectedValueOnce(new HTTPClientError(422, "enterprise_connector.credentials_rejected", "rejected"));
	const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
	render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-a/settings/enterprise-im/lark"]}><Routes><Route path="/w/:workspaceId/settings" element={<SettingsPage />} /><Route path="/w/:workspaceId/settings/enterprise-im/:enterpriseProvider" element={<SettingsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
	await user.type(await screen.findByLabelText("Lark App Secret"), "failed-secret");
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	expect((await screen.findByRole("alert")).textContent).toContain("保存失败");
	await user.type(screen.getByLabelText("Lark App Secret"), "-edit");
	expect(screen.getByRole("alert").textContent).toContain("保存失败");
	await user.click(screen.getByRole("link", { name: "企业身份" }));
	await user.click(within(await screen.findByRole("dialog", { name: "放弃未保存的修改？" })).getByRole("button", { name: "放弃修改" }));
	await user.click(await screen.findByRole("button", { name: `配置 ${nextProvider}` }));
	await screen.findByLabelText(`${nextProvider} App Secret`);
	const footer = screen.getByRole("button", { name: "保存配置" }).closest("footer")!;
	await waitFor(() => expect(within(footer).getByRole("status").textContent).toBe("无未保存的修改"));
	expect(within(footer).queryByRole("alert")).toBeNull();
});

it("clears an activation failure after closing and reopening the provider", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("feishu", { loginEnabled: true, active: false }));
	vi.mocked(activateEnterpriseProvider).mockRejectedValueOnce(new HTTPClientError(409, "enterprise_connector.identity_rebind_required", "rebind"));
	const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
	render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-a/settings/enterprise-im/feishu"]}><Routes><Route path="/w/:workspaceId/settings" element={<SettingsPage />} /><Route path="/w/:workspaceId/settings/enterprise-im/:enterpriseProvider" element={<SettingsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
	await user.click(await screen.findByRole("button", { name: "设为当前身份源" }));
	await user.click(within(await screen.findByRole("dialog", { name: "将 飞书 设为当前身份源？" })).getByRole("button", { name: "确认切换" }));
	expect((await screen.findByRole("alert")).textContent).toContain("完成 rebind");
	await user.click(screen.getByRole("link", { name: "企业身份" }));
	await user.click(await screen.findByRole("button", { name: "配置 飞书" }));
	await screen.findByLabelText("飞书 App ID");
	const footer = screen.getByRole("button", { name: "保存配置" }).closest("footer")!;
	await waitFor(() => expect(within(footer).getByRole("status").textContent).toBe("无未保存的修改"));
	expect(within(footer).queryByRole("alert")).toBeNull();
});

it("keeps credential input after a rejected save and explains the exact failure", async () => {
	const user = userEvent.setup();
	vi.mocked(saveEnterpriseProviderConfiguration).mockRejectedValueOnce(new HTTPClientError(422, "enterprise_connector.credentials_rejected", "rejected"));
	renderPage("/w/workspace-a/settings/enterprise-im/lark");
	const secret = await screen.findByLabelText("Lark App Secret") as HTMLInputElement;
	await user.click(screen.getByRole("switch", { name: "个人内容授权" }));
	await user.type(secret, "typo-secret");
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	const alert = await screen.findByRole("alert");
	expect(alert.textContent).toContain("App ID 或 App Secret 被开放平台拒绝");
	expect(alert.textContent).toContain("未保存输入已保留");
	expect(secret.value).toBe("typo-secret");
	expect(screen.getByRole("switch", { name: "个人内容授权" }).getAttribute("data-state")).toBe("checked");
	expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledTimes(1);
	expect(document.body.textContent).not.toContain("typo-secret");
});

it("requires a real platform public origin when deployment configuration did not provide one", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("lark", { appId: "", externalTenantId: "", secretConfigured: false, publicBaseUrl: "", loginEnabled: false, revision: 0, active: false, updatedBy: undefined, updatedAt: undefined }));
	renderPage("/w/workspace-a/settings/enterprise-im/lark");
	await user.type(await screen.findByLabelText("Lark App ID"), "cli_new");
	await user.type(screen.getByLabelText("Lark App Secret"), "secret-new");
	const origin = screen.getByLabelText("管理平台公网地址") as HTMLInputElement;
	expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
	expect(origin.value).toBe("");
	expect(origin.readOnly).toBe(true);
	expect(screen.getByText("此地址由平台公网地址统一管理。")).toBeTruthy();
	await user.type(origin, "https://fusion.example.com");
	expect(origin.value).toBe("");
	expect((screen.getByRole("button", { name: "保存配置" }) as HTMLButtonElement).disabled).toBe(true);
});

it.each(["lark", "feishu"] as const)("offers the complete Bot permissions for %s while Bot is disabled", async (provider) => {
	const user = userEvent.setup();
	const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
	const { notify } = renderPage(`/w/workspace-a/settings/enterprise-im/${provider}`);
	const bot = await screen.findByRole("switch", { name: "平台 Bot" });
	expect(bot.getAttribute("data-state")).toBe("unchecked");
	expect(screen.getByText("推荐权限配置")).toBeTruthy();
	expect(screen.queryByRole("region", { name: "推荐权限 JSON" })).toBeNull();
	const copy = screen.getByRole("button", { name: "复制权限 JSON" }) as HTMLButtonElement;
	expect(copy.type).toBe("button");
	expect(copy.disabled).toBe(false);
	await user.click(copy);
	await waitFor(() => expect(writeText).toHaveBeenCalledExactlyOnceWith(LARK_BOT_RECOMMENDED_PERMISSIONS_JSON));
	await waitFor(() => expect(notify.success).toHaveBeenCalledWith("权限 JSON 已复制"));
	const copied = writeText.mock.calls[0][0];
	const parsed = JSON.parse(copied) as { scopes: { tenant: string[]; user: string[] } };
	expect(Object.keys(parsed)).toEqual(["scopes"]);
	expect(Object.keys(parsed.scopes)).toEqual(["tenant", "user"]);
	expect(parsed.scopes.tenant).toHaveLength(231);
	expect(parsed.scopes.tenant[0]).toBe("application:app_slash_command:read");
	expect(parsed.scopes.tenant.at(-1)).toBe("wiki:wiki:readonly");
	expect(parsed.scopes.user).toHaveLength(193);
	expect(parsed.scopes.user[0]).toBe("base:agent:execute");
	expect(parsed.scopes.user.at(-1)).toBe("wiki:wiki:readonly");
	expect(parsed.scopes.tenant).toContain("im:message:send_as_bot");
	expect(parsed.scopes.user).toContain("offline_access");
	const disclosure = screen.getByRole("button", { name: "查看 JSON" });
	disclosure.focus();
	await user.keyboard("{Enter}");
	const preview = screen.getByRole("region", { name: "推荐权限 JSON" });
	expect(preview.textContent).toBe(copied);
	preview.focus();
	expect(document.activeElement).toBe(preview);
	screen.getByRole("button", { name: "收起 JSON" }).focus();
	await user.keyboard(" ");
	expect(screen.queryByRole("region", { name: "推荐权限 JSON" })).toBeNull();
	expect(saveEnterpriseProviderConfiguration).not.toHaveBeenCalled();
	expect(saveKnowledgeSyncCapability).not.toHaveBeenCalled();
	expect(activateEnterpriseProvider).not.toHaveBeenCalled();
	writeText.mockRestore();
});

it("copies Bot permissions locally while the browser is offline", async () => {
	const user = userEvent.setup();
	const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
	const { notify } = renderPage("/w/workspace-a/settings/enterprise-im/lark");
	const copy = await screen.findByRole("button", { name: "复制权限 JSON" });
	const wasOnline = onlineManager.isOnline();
	onlineManager.setOnline(false);
	try {
		await user.click(copy);
		await waitFor(() => expect(writeText).toHaveBeenCalledExactlyOnceWith(LARK_BOT_RECOMMENDED_PERMISSIONS_JSON));
		await waitFor(() => expect(notify.success).toHaveBeenCalledWith("权限 JSON 已复制"));
		expect(saveEnterpriseProviderConfiguration).not.toHaveBeenCalled();
	} finally {
		onlineManager.setOnline(wasOnline);
		writeText.mockRestore();
	}
});

it.each(["rejected", "missing"] as const)("offers manual copy after clipboard is %s, then allows retry", async (failure) => {
	const user = userEvent.setup();
	const clipboard = navigator.clipboard;
	const writeText = vi.spyOn(clipboard, "writeText").mockRejectedValueOnce(new Error("unavailable")).mockResolvedValue();
	const originalClipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
	if (failure === "missing") Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
	try {
		const { notify } = renderPage("/w/workspace-a/settings/enterprise-im/lark");
		await user.click(await screen.findByRole("button", { name: "复制权限 JSON" }));
		await waitFor(() => expect(notify.error).toHaveBeenCalledWith(expect.objectContaining({ description: "复制失败，请在下方 JSON 中手动复制。" })));
		expect(screen.getByRole("region", { name: "推荐权限 JSON" }).textContent).toBe(LARK_BOT_RECOMMENDED_PERMISSIONS_JSON);
		if (failure === "missing") {
			if (originalClipboard) Object.defineProperty(navigator, "clipboard", originalClipboard);
			else Reflect.deleteProperty(navigator, "clipboard");
			writeText.mockReset().mockResolvedValue();
		}
		await user.click(screen.getByRole("button", { name: "复制权限 JSON" }));
		await waitFor(() => expect(notify.success).toHaveBeenCalledWith("权限 JSON 已复制"));
		expect(writeText).toHaveBeenLastCalledWith(LARK_BOT_RECOMMENDED_PERMISSIONS_JSON);
		expect(saveEnterpriseProviderConfiguration).not.toHaveBeenCalled();
	} finally {
		if (originalClipboard) Object.defineProperty(navigator, "clipboard", originalClipboard);
		else Reflect.deleteProperty(navigator, "clipboard");
		writeText.mockRestore();
	}
});

it.each(["slack", "wecom", "dingtalk"] as const)("does not show Lark Bot recommendations for %s", async (provider) => {
	renderPage(`/w/workspace-a/settings/enterprise-im/${provider}`);
	await screen.findByRole("button", { name: "保存配置" });
	expect(screen.queryByText("推荐权限配置")).toBeNull();
	expect(screen.queryByRole("button", { name: "复制权限 JSON" })).toBeNull();
});

it("saves Bot, document, and login settings before separately activating the identity source", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("feishu", { loginEnabled: false, active: false, policyRevision: 4 }));
	// The provider save response does not own the separate identity-policy CAS.
	// A zero policy revision must not erase the revision loaded before the save.
	vi.mocked(saveEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("feishu", { loginEnabled: true, contentEnabled: true, messageEnabled: true, active: false, revision: 4, policyRevision: 0, updatedBy: "admin-user" }));
	renderPage("/w/workspace-a/settings/enterprise-im/feishu");
	await user.click(await screen.findByRole("switch", { name: "平台 Bot" }));
	await user.click(screen.getByRole("switch", { name: "个人内容授权" }));
	await user.click(screen.getByRole("switch", { name: "企业登录" }));
	expect(activateEnterpriseProvider).not.toHaveBeenCalled();
	expect((screen.getByRole("button", { name: "设为当前身份源" }) as HTMLButtonElement).disabled).toBe(true);
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledWith(expect.objectContaining({ provider: "feishu", messageEnabled: true, contentEnabled: true, loginEnabled: true, expectedRevision: 3 })));
	await user.click(screen.getByRole("button", { name: "设为当前身份源" }));
	const dialog = await screen.findByRole("dialog", { name: "将 飞书 设为当前身份源？" });
	expect(dialog.textContent).toContain("rebind");
	await user.click(within(dialog).getByRole("button", { name: "确认切换" }));
	await waitFor(() => expect(activateEnterpriseProvider).toHaveBeenCalledWith("org-1", "feishu", 4));
});

it("blocks a second message channel in the UI while keeping the server-side single-channel CAS", async () => {
	const withFeishuBot: Organization = { ...organization, enterpriseProviders: organization.enterpriseProviders?.map((item) => item.id === "feishu" ? { ...item, enabled: true, messageEnabled: true } : item) };
	renderPage("/w/workspace-a/settings/enterprise-im/lark", withFeishuBot);
	const bot = (await screen.findByRole("switch", { name: "平台 Bot" })) as HTMLButtonElement;
	expect(bot.disabled).toBe(true);
	expect(screen.getByRole("alert").textContent).toContain("平台 Bot 当前由 飞书 占用");
	expect(saveEnterpriseProviderConfiguration).not.toHaveBeenCalled();
});

it("turns an identity rebind conflict into an actionable message and retains the configuration", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("feishu", { loginEnabled: true, active: false, policyRevision: 4 }));
	vi.mocked(activateEnterpriseProvider).mockRejectedValueOnce(new HTTPClientError(409, "enterprise_connector.identity_rebind_required", "rebind required"));
	renderPage("/w/workspace-a/settings/enterprise-im/feishu");
	await user.click(await screen.findByRole("button", { name: "设为当前身份源" }));
	await user.click(within(await screen.findByRole("dialog", { name: "将 飞书 设为当前身份源？" })).getByRole("button", { name: "确认切换" }));
	const alert = await screen.findByRole("alert");
	expect(alert.textContent).toContain("完成 rebind");
	expect(alert.textContent).toContain("平台 Bot 和已保存配置未改变");
	expect((screen.getByLabelText("飞书 App ID") as HTMLInputElement).value).toBe("feishu-app");
});

it.each(["lark", "feishu"] as const)("shows one shared OAuth callback for %s in every enabled combination", async (provider) => {
	const user = userEvent.setup();
	const callback = `https://fusion.example.com/auth/enterprise/${provider}/callback`;
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration(provider, { loginEnabled: false, contentEnabled: false, loginCallbackUrl: callback }));
	renderPage(`/w/workspace-a/settings/enterprise-im/${provider}`);
	const login = await screen.findByRole("switch", { name: "企业登录" });
	const content = screen.getByRole("switch", { name: "个人内容授权" });
	const assertCallback = () => {
		expect(screen.getAllByText(callback)).toHaveLength(1);
		expect(screen.getAllByRole("button", { name: "复制OAuth 重定向地址" })).toHaveLength(1);
		expect(document.body.textContent).not.toContain(`/auth/enterprise/${provider}/content/callback`);
	};
	assertCallback();
	await user.click(login);
	assertCallback();
	await user.click(content);
	assertCallback();
	await user.click(login);
	assertCallback();
	expect(document.body.textContent).toContain("长连接不需要 HTTP 事件回调");
	expect(document.body.textContent).toContain("安全设置 → 重定向 URL");
	expect(document.body.textContent).toContain("登录和成员授权共用");
	expect(document.body.textContent).toContain("发布后生效");
	expect(document.body.textContent).not.toContain("/auth/im-bots/");
	expect(screen.queryByRole("link", { name: /前往连接器个人授权/ })).toBeNull();
	expect(document.body.textContent).toContain("发布应用版本，再保存当前配置后前往个人授权");
	const redirectHeading = screen.getByRole("heading", { name: "登记 OAuth 重定向地址" });
	expect(redirectHeading.compareDocumentPosition(content) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	expect((await screen.findByRole("link", { name: /前往连接器个人授权/ })).getAttribute("href")).toBe("/w/workspace-a/connectors?type=enterprise");
	await user.click(content);
	assertCallback();
});

it("asks before discarding an unsaved write-only secret and clears it after the confirmed close", async () => {
	const user = userEvent.setup();
	renderPage("/w/workspace-a/settings/enterprise-im/lark");
	const secret = await screen.findByLabelText("Lark App Secret") as HTMLInputElement;
	await user.type(secret, "discard-me");
	await user.click(screen.getByRole("link", { name: "企业身份" }));
	const dialog = await screen.findByRole("dialog", { name: "放弃未保存的修改？" });
	await user.click(within(dialog).getByRole("button", { name: "继续编辑" }));
	expect(secret.value).toBe("discard-me");
	await user.click(screen.getByRole("link", { name: "企业身份" }));
	await user.click(within(await screen.findByRole("dialog", { name: "放弃未保存的修改？" })).getByRole("button", { name: "放弃修改" }));
	expect(await screen.findByRole("list", { name: "企业身份提供方" })).toBeTruthy();
	await user.click(screen.getByRole("button", { name: "配置 Lark" }));
	expect((await screen.findByLabelText("Lark App Secret") as HTMLInputElement).value).toBe("");
});

it("renders a centered detail sub-page without a drawer, keeps single h1, and focuses App ID only when unconfigured", async () => {
	const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
	const view = render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/w/workspace-a/settings/enterprise-im/feishu"]}><Routes><Route path="/w/:workspaceId/settings" element={<SettingsPage />} /><Route path="/w/:workspaceId/settings/enterprise-im/:enterpriseProvider" element={<SettingsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
	const appId = await screen.findByLabelText("飞书 App ID");
	expect(document.querySelector('[data-slot="enterprise-provider-detail"]')).toBeTruthy();
	expect(document.querySelector('[data-slot="enterprise-provider-drawer"]')).toBeNull();
	expect(screen.queryByRole("dialog")).toBeNull();
	expect(screen.getAllByRole("heading", { level: 1 }).map((node) => node.textContent)).toEqual(["飞书"]);
	await new Promise((resolve) => setTimeout(resolve, 20));
	expect(document.activeElement).not.toBe(appId);
	view.unmount();

	const retiredClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
	const retiredView = render(<QueryClientProvider client={retiredClient}><MemoryRouter initialEntries={["/w/workspace-a/settings/enterprise-im/apigo"]}><Routes><Route path="/w/:workspaceId/settings" element={<SettingsPage />} /><Route path="/w/:workspaceId/settings/enterprise-im/:enterpriseProvider" element={<SettingsPage />} /></Routes></MemoryRouter></QueryClientProvider>);
	await screen.findByRole("list", { name: "企业身份提供方" });
	expect(document.querySelector('[data-slot="enterprise-provider-detail"]')).toBeNull();
	expect(screen.getAllByRole("heading", { level: 1 }).map((node) => node.textContent)).toEqual(["企业身份"]);
	retiredView.unmount();

	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("lark", { appId: "", secretConfigured: false, revision: 0, active: false }));
	renderPage("/w/workspace-a/settings/enterprise-im/lark");
	const larkAppId = await screen.findByLabelText("Lark App ID");
	await waitFor(() => expect(document.activeElement).toBe(larkAppId));
});

it("manages Allow document sync under Feishu/Lark and preserves provider revision if capability save fails", async () => {
	const user = userEvent.setup();
	const slackView = renderPage("/w/workspace-a/settings/enterprise-im/slack");
	await screen.findByRole("switch", { name: "企业登录" });
	expect(screen.queryByRole("switch", { name: "允许文档同步" })).toBeNull();
	slackView.unmount();

	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("feishu", { contentEnabled: true, revision: 3 }));
	const feishuView = renderPage("/w/workspace-a/settings/enterprise-im/feishu");
	const syncSwitch = await screen.findByRole("switch", { name: "允许文档同步" });
	await waitFor(() => expect(syncSwitch.hasAttribute("disabled")).toBe(false));
	await user.click(syncSwitch);
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveKnowledgeSyncCapability).toHaveBeenCalledExactlyOnceWith({ workspaceId: "workspace-a", connectorId: "enterprise-feishu", documentSyncEnabled: true, expectedRevision: 2 }));
	expect(saveEnterpriseProviderConfiguration).not.toHaveBeenCalled();
	expect(feishuView.notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存");
	feishuView.unmount();

	vi.clearAllMocks();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(configuration("feishu", { contentEnabled: true, revision: 3 }));
	vi.mocked(saveKnowledgeSyncCapability)
		.mockRejectedValueOnce(new HTTPClientError(503, "sync.unavailable", "unavailable"))
		.mockResolvedValueOnce({ sourceType: "feishu", connectorId: "enterprise-feishu", name: "飞书", enabled: true, exposed: true, documentSyncEnabled: true, available: true, revision: 3 });
	const combinedView = renderPage("/w/workspace-a/settings/enterprise-im/feishu");
	const appIdInput = await screen.findByLabelText("飞书 App ID");
	const combinedSync = await screen.findByRole("switch", { name: "允许文档同步" });
	await waitFor(() => expect(combinedSync.hasAttribute("disabled")).toBe(false));
	await user.clear(appIdInput);
	await user.type(appIdInput, "feishu-app-next");
	await user.click(combinedSync);
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await screen.findByRole("alert");
	expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledTimes(1);
	expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledWith(expect.objectContaining({ appId: "feishu-app-next", expectedRevision: 3 }));
	expect(combinedView.notify.success).not.toHaveBeenCalled();
	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(combinedView.notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
	expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledTimes(1);
	expect(saveKnowledgeSyncCapability).toHaveBeenCalledTimes(2);
});

const organizationWithoutActiveProvider: Organization = {
	...organization,
	enterpriseProviders: [
		{ organizationId: "org-1", id: "lark", name: "Lark", enabled: false, active: false },
		{ organizationId: "org-1", id: "feishu", name: "飞书", enabled: false, active: false },
		{ organizationId: "org-1", id: "slack", name: "Slack", enabled: false, active: false },
	],
};

it("keeps Organization Admin permission as the write boundary", async () => {
	vi.mocked(getCurrentIdentity).mockResolvedValueOnce({ userId: "member", displayName: "Member", isAdmin: false, isSystemAdmin: false, organizationMemberships: [{ organizationId: "org-1", role: "organization_member" }] } as never);
	renderPage("/w/workspace-a/settings/enterprise-im/lark");
	expect((await screen.findByText("需要 Organization Admin 权限")).closest('[data-slot="access-denied"]')).toBeTruthy();
	expect(screen.queryByRole("button", { name: "配置 Lark" })).toBeNull();
	expect(screen.queryByText("推荐权限配置")).toBeNull();
});

it("首次配置飞书并开启企业登录时，底部主按钮一步完成保存并设为当前身份源", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(
		configuration("feishu", { appId: "", externalTenantId: "", secretConfigured: false, loginEnabled: false, contentEnabled: false, revision: 0, active: false, policyRevision: 0 }),
	);
	vi.mocked(saveEnterpriseProviderConfiguration).mockResolvedValueOnce(
		configuration("feishu", { appId: "cli_new_feishu", loginEnabled: true, revision: 1, active: false, policyRevision: 0 }),
	);
	vi.mocked(activateEnterpriseProvider).mockResolvedValueOnce({ organizationId: "org-1", activeProvider: "feishu", revision: 1 });
	const { notify } = renderPage("/w/workspace-a/settings/enterprise-im/feishu", organizationWithoutActiveProvider);

	await user.type(await screen.findByLabelText("飞书 App ID"), "cli_new_feishu");
	await user.type(screen.getByLabelText("飞书 App Secret"), "feishu-secret");
	await user.click(screen.getByRole("switch", { name: "企业登录" }));

	expect(document.querySelector('[data-slot="enterprise-activation-banner"]')).toBeNull();
	expect(screen.queryByRole("button", { name: "设为当前身份源" })).toBeNull();
	const primarySave = screen.getByRole("button", { name: "保存并设为当前身份源" });
	await user.click(primarySave);

	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledWith(expect.objectContaining({
		organizationId: "org-1",
		provider: "feishu",
		appId: "cli_new_feishu",
		appSecret: "feishu-secret",
		loginEnabled: true,
		expectedRevision: 0,
	})));
	await waitFor(() => expect(activateEnterpriseProvider).toHaveBeenCalledWith("org-1", "feishu", 0));
	expect(screen.queryByRole("dialog", { name: /将 飞书 设为当前身份源/ })).toBeNull();
	await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存，已将 飞书 设为当前身份源"));
	expect(screen.getByText("当前身份源")).toBeTruthy();
	expect(document.querySelector('[data-slot="enterprise-activation-banner"]')).toBeNull();
});

it("配置保存成功但自动设为当前身份源失败时，保留已保存凭据并在顶部警告引导一键补激活", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(
		configuration("feishu", { appId: "", externalTenantId: "", secretConfigured: false, loginEnabled: false, contentEnabled: false, revision: 0, active: false, policyRevision: 0 }),
	);
	vi.mocked(saveEnterpriseProviderConfiguration).mockResolvedValueOnce(
		configuration("feishu", { appId: "cli_saved_feishu", externalTenantId: "tenant-feishu", secretConfigured: true, loginEnabled: true, revision: 1, active: false, policyRevision: 0 }),
	);
	vi.mocked(activateEnterpriseProvider)
		.mockRejectedValueOnce(new HTTPClientError(503, "enterprise_connector.unavailable", "unavailable"))
		.mockResolvedValueOnce({ organizationId: "org-1", activeProvider: "feishu", revision: 1 });
	const { notify } = renderPage("/w/workspace-a/settings/enterprise-im/feishu", organizationWithoutActiveProvider);

	await user.type(await screen.findByLabelText("飞书 App ID"), "cli_saved_feishu");
	await user.type(screen.getByLabelText("飞书 App Secret"), "feishu-secret");
	await user.click(screen.getByRole("switch", { name: "企业登录" }));
	await user.click(screen.getByRole("button", { name: "保存并设为当前身份源" }));

	const footer = screen.getByRole("button", { name: "保存配置" }).closest("footer")!;
	const alert = await within(footer).findByRole("alert");
	expect(alert.getAttribute("data-variant")).toBe("destructive");
	expect(alert.textContent).toContain("配置已保存，但未能自动设为当前身份源。");
	expect(alert.textContent).not.toContain("保存失败");
	expect(notify.success).not.toHaveBeenCalled();

	const banner = document.querySelector('[data-slot="enterprise-activation-banner"]')!;
	expect(banner).toBeTruthy();
	expect(banner.textContent).toContain("飞书 登录尚未在登录页生效");
	const activateButtons = screen.getAllByRole("button", { name: "设为当前身份源" });
	expect(activateButtons).toHaveLength(1);
	expect(activateButtons[0].hasAttribute("disabled")).toBe(false);

	await user.click(activateButtons[0]);
	await waitFor(() => expect(activateEnterpriseProvider).toHaveBeenCalledTimes(2));
	await waitFor(() => expect(screen.getByText("当前身份源")).toBeTruthy());
	expect(within(footer).queryByRole("alert")).toBeNull();
	expect(document.querySelector('[data-slot="enterprise-activation-banner"]')).toBeNull();
});

it("已保存企业登录但尚未激活时，在真实 SettingsPage 组合下显示未生效横幅并可一键激活且同步列表状态", async () => {
	const user = userEvent.setup();
	const inactiveOrg: Organization = {
		...organization,
		enterpriseProviders: [
			{ organizationId: "org-1", id: "lark", name: "Lark", enabled: false, active: false },
			{ organizationId: "org-1", id: "feishu", name: "飞书", enabled: true, loginEnabled: false, contentGrantEnabled: true, messageEnabled: true, active: false },
			{ organizationId: "org-1", id: "slack", name: "Slack", enabled: false, active: false },
		],
	};
	const activatedOrg: Organization = {
		...organization,
		enterpriseProviders: [
			{ organizationId: "org-1", id: "lark", name: "Lark", enabled: false, active: false },
			{ organizationId: "org-1", id: "feishu", name: "飞书", enabled: true, loginEnabled: true, contentGrantEnabled: true, messageEnabled: true, active: true },
			{ organizationId: "org-1", id: "slack", name: "Slack", enabled: false, active: false },
		],
	};
	vi.mocked(listOrganizations)
		.mockResolvedValueOnce([inactiveOrg])
		.mockResolvedValueOnce([activatedOrg]);
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(
		configuration("feishu", { loginEnabled: true, contentEnabled: true, messageEnabled: true, revision: 1, active: false, policyRevision: 0 }),
	);
	vi.mocked(activateEnterpriseProvider).mockResolvedValueOnce({ organizationId: "org-1", activeProvider: "feishu", revision: 1 });

	const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
	const client = createQueryClient({ notify, translate: () => (key, values) => translate("zh-CN", key, values) });
	client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
	render(
		<QueryClientProvider client={client}>
			<MemoryRouter initialEntries={["/w/workspace-a/settings/enterprise-im/feishu"]}>
				<Routes>
					<Route path="/w/:workspaceId/settings" element={<SettingsPage />} />
					<Route path="/w/:workspaceId/settings/enterprise-im/:enterpriseProvider" element={<SettingsPage />} />
				</Routes>
			</MemoryRouter>
		</QueryClientProvider>,
	);

	await screen.findByText("飞书 登录尚未在登录页生效");
	const activateButtons = screen.getAllByRole("button", { name: "设为当前身份源" });
	expect(activateButtons).toHaveLength(1);
	expect(activateButtons[0].hasAttribute("disabled")).toBe(false);

	await user.click(activateButtons[0]);
	await waitFor(() => expect(activateEnterpriseProvider).toHaveBeenCalledWith("org-1", "feishu", 0));
	expect(screen.queryByRole("dialog", { name: /将 飞书 设为当前身份源/ })).toBeNull();
	await waitFor(() => expect(screen.getByText("当前身份源")).toBeTruthy());
	expect(document.querySelector('[data-slot="enterprise-activation-banner"]')).toBeNull();

	await user.click(screen.getByRole("link", { name: "企业身份" }));
	const list = await screen.findByRole("list", { name: "企业身份提供方" });
	const feishuRow = within(list).getByRole("heading", { name: "飞书", level: 3 }).closest("article")!;
	await waitFor(() => expect(within(feishuRow).getByText("当前组织身份源")).toBeTruthy());
});

it("组织已有其他当前身份源时，不自动切换且展示带确认切换的警告横幅", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(
		configuration("feishu", { loginEnabled: false, contentEnabled: false, revision: 3, active: false, policyRevision: 5 }),
	);
	vi.mocked(saveEnterpriseProviderConfiguration).mockResolvedValueOnce(
		configuration("feishu", { loginEnabled: true, contentEnabled: false, revision: 4, active: false, policyRevision: 0 }),
	);
	renderPage("/w/workspace-a/settings/enterprise-im/feishu");

	await user.click(await screen.findByRole("switch", { name: "企业登录" }));
	expect(screen.getByText("当前组织身份源为 Lark，飞书 登录尚未生效")).toBeTruthy();
	expect(screen.getAllByRole("button", { name: "设为当前身份源" })).toHaveLength(1);
	expect(screen.getByRole("button", { name: "设为当前身份源" }).hasAttribute("disabled")).toBe(true);
	expect(screen.queryByRole("button", { name: "保存并设为当前身份源" })).toBeNull();

	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledTimes(1));
	expect(activateEnterpriseProvider).not.toHaveBeenCalled();

	const activateButton = screen.getByRole("button", { name: "设为当前身份源" });
	expect(activateButton.hasAttribute("disabled")).toBe(false);
	await user.click(activateButton);
	expect(await screen.findByRole("dialog", { name: "将 飞书 设为当前身份源？" })).toBeTruthy();
});

it("组织尚无当前身份源但仅开启个人内容授权时，保存不自动激活且在页头保留设为当前身份源", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(
		configuration("feishu", { appId: "", externalTenantId: "", secretConfigured: false, loginEnabled: false, contentEnabled: false, revision: 0, active: false, policyRevision: 0 }),
	);
	vi.mocked(saveEnterpriseProviderConfiguration).mockResolvedValueOnce(
		configuration("feishu", { appId: "cli_docs_only", secretConfigured: true, loginEnabled: false, contentEnabled: true, revision: 1, active: false, policyRevision: 0 }),
	);
	renderPage("/w/workspace-a/settings/enterprise-im/feishu", organizationWithoutActiveProvider);

	await user.type(await screen.findByLabelText("飞书 App ID"), "cli_docs_only");
	await user.type(screen.getByLabelText("飞书 App Secret"), "docs-secret");
	await user.click(screen.getByRole("switch", { name: "个人内容授权" }));

	expect(document.querySelector('[data-slot="enterprise-activation-banner"]')).toBeNull();
	expect(screen.getAllByRole("button", { name: "设为当前身份源" })).toHaveLength(1);
	expect(screen.queryByRole("button", { name: "保存并设为当前身份源" })).toBeNull();

	await user.click(screen.getByRole("button", { name: "保存配置" }));
	await waitFor(() => expect(saveEnterpriseProviderConfiguration).toHaveBeenCalledTimes(1));
	expect(activateEnterpriseProvider).not.toHaveBeenCalled();
	expect(screen.getByRole("button", { name: "设为当前身份源" }).hasAttribute("disabled")).toBe(false);
});

it("配置保存失败时在底部渲染醒目的 destructive Alert 并保留用户输入", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(
		configuration("feishu", { appId: "", externalTenantId: "", secretConfigured: false, loginEnabled: false, contentEnabled: false, revision: 0, active: false, policyRevision: 0 }),
	);
	vi.mocked(saveEnterpriseProviderConfiguration).mockRejectedValueOnce(new HTTPClientError(500, "internal", "failed"));
	renderPage("/w/workspace-a/settings/enterprise-im/feishu", organizationWithoutActiveProvider);

	await user.type(await screen.findByLabelText("飞书 App ID"), "cli_failed_feishu");
	await user.type(screen.getByLabelText("飞书 App Secret"), "feishu-secret");
	await user.click(screen.getByRole("button", { name: "保存配置" }));

	const footer = screen.getByRole("button", { name: "保存配置" }).closest("footer")!;
	const alert = await within(footer).findByRole("alert");
	expect(alert.getAttribute("data-slot")).toBe("alert");
	expect(alert.getAttribute("data-variant")).toBe("destructive");
	expect(alert.textContent).toContain("保存失败");
	expect((screen.getByLabelText("飞书 App ID") as HTMLInputElement).value).toBe("cli_failed_feishu");
});

it("飞书配置支持保存前一键验证凭据并展示已识别的企业与缺少权限指引", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(
		configuration("feishu", { appId: "", externalTenantId: "", secretConfigured: false, loginEnabled: false, contentEnabled: false, revision: 0, active: false, policyRevision: 0 }),
	);
	vi.mocked(verifyEnterpriseProviderCredentials)
		.mockRejectedValueOnce(new HTTPClientError(422, "enterprise_connector.scope_missing", "missing scope"))
		.mockResolvedValueOnce({ tenantKey: "tenant-acme", tenantName: "示例科技" });
	renderPage("/w/workspace-a/settings/enterprise-im/feishu", organizationWithoutActiveProvider);

	const verifyButton = await screen.findByRole("button", { name: "验证凭据" });
	expect(verifyButton.hasAttribute("disabled")).toBe(true);

	await user.type(screen.getByLabelText("飞书 App ID"), "cli_acme");
	await user.type(screen.getByLabelText("飞书 App Secret"), "secret-acme");
	expect(verifyButton.hasAttribute("disabled")).toBe(false);

	await user.click(verifyButton);
	const errorAlert = await screen.findByRole("alert");
	expect(errorAlert.textContent).toContain("tenant:tenant:readonly");
	expect(verifyEnterpriseProviderCredentials).toHaveBeenCalledWith({
		organizationId: "org-1",
		provider: "feishu",
		region: "feishu",
		appId: "cli_acme",
		appSecret: "secret-acme",
		expectedRevision: 0,
	});

	await user.click(screen.getByRole("button", { name: "重新验证凭据" }));
	const success = await waitFor(() => {
		const el = document.querySelector('[data-slot="enterprise-verification-success"]');
		expect(el).toBeTruthy();
		return el!;
	});
	expect(success.textContent).toContain("示例科技");
	expect(success.textContent).toContain("tenant-acme");
});

it("首次登录策略展示绑定说明并在已保存激活时提供个人设置绑定入口", async () => {
	const user = userEvent.setup();
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(
		configuration("feishu", { loginEnabled: true, active: true, autoProvision: false }),
	);
	renderPage("/w/workspace-a/settings/enterprise-im/feishu");

	expect(await screen.findByText(/在「个人设置 → 登录方式」中自助绑定后才能使用企业登录/)).toBeTruthy();
	const bindingLink = screen.getByRole("link", { name: "前往个人设置绑定登录身份" });
	expect(bindingLink.getAttribute("href")).toBe("/account/profile#login-methods");

	await user.click(screen.getByRole("combobox", { name: "首次登录策略" }));
	await user.click(await screen.findByRole("option", { name: "首次登录创建 Organization Member" }));
	expect(screen.getByText(/系统不会按邮箱自动合并，仍需先用原账号登录后在「个人设置 → 登录方式」中绑定/)).toBeTruthy();
	expect(screen.queryByRole("link", { name: "前往个人设置绑定登录身份" })).toBeNull();
	expect(screen.getByText(/保存企业登录配置并将其设为当前身份源后，可前往「个人设置 → 登录方式」绑定本人账号/)).toBeTruthy();
});

it("企业登录已保存但未设为当前身份源时不提供个人设置绑定直达链接", async () => {
	vi.mocked(getEnterpriseProviderConfiguration).mockResolvedValueOnce(
		configuration("feishu", { loginEnabled: true, active: false, autoProvision: false }),
	);
	renderPage("/w/workspace-a/settings/enterprise-im/feishu");

	expect(await screen.findByText(/保存企业登录配置并将其设为当前身份源后，可前往「个人设置 → 登录方式」绑定本人账号/)).toBeTruthy();
	expect(screen.queryByRole("link", { name: "前往个人设置绑定登录身份" })).toBeNull();
});
