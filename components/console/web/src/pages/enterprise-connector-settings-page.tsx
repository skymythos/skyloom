import { formatTranslatedError, LocalizedError } from "../lib/i18n-errors";
import { copyTextOrThrow } from "../lib/clipboard";
import type { Translator } from "../lib/i18n";
import { useI18n } from "../components/use-i18n";
import { useSettingsDraftNavigation } from "../components/settings-draft-navigation";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, ArrowLeft, Check, ChevronRight, CircleAlert, CircleHelp, Copy, ExternalLink, FileText, Globe2, Hash, KeyRound, MessageCircle, ShieldAlert } from "lucide-react";
import { Link, useLocation, useNavigate, useParams } from "react-router-dom";
import { PageFormField, PageFormGrid, PageHeader, PageSection, PageState } from "../components/product/page";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "../components/ui/alert";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { Switch } from "../components/ui/switch";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "../components/ui/tooltip";
import { activateEnterpriseProvider, getEnterpriseProviderConfiguration, HTTPClientError, saveEnterpriseProviderConfiguration, verifyEnterpriseProviderCredentials } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { getKnowledgeSyncCatalog, knowledgeSyncKeys, saveKnowledgeSyncCapability, type KnowledgeSyncCatalog, type KnowledgeSyncCapability } from "../lib/knowledge-sync-api";
import type { EnterpriseProvider, EnterpriseProviderCapabilities, EnterpriseProviderConfiguration, Organization } from "../lib/types";
import { EnterpriseMessageChannelSettings } from "./enterprise-message-channel-settings";
import { ConnectorBrandIcon } from "../assets/connectors";

type SupportedProvider = EnterpriseProvider;

class AutoActivationError extends Error {
	override readonly cause: unknown;
	constructor(cause: unknown) {
		super("enterprise-provider-auto-activation-failed");
		this.cause = cause;
	}
}

const providers: SupportedProvider[] = ["lark", "feishu", "slack", "wecom", "dingtalk"];

export function isSupportedEnterpriseProvider(value: string): value is SupportedProvider {
	return providers.includes(value as SupportedProvider);
}
const imOnly = (provider: SupportedProvider) => provider === "wecom" || provider === "dingtalk";
const providerName = (t: Translator, provider: SupportedProvider) => provider === "lark" ? "Lark" : provider === "feishu" ? t("settings.enterpriseConnectorSettingsPage.lark") : provider === "wecom" ? t("settings.enterpriseConnectorSettingsPage.wecom") : provider === "dingtalk" ? t("settings.enterpriseConnectorSettingsPage.dingtalk") : "Slack";
const supportsPlatformBot = (provider: SupportedProvider): provider is "lark" | "feishu" => provider === "lark" || provider === "feishu";
const providerRegion = (provider: SupportedProvider): EnterpriseProviderConfiguration["region"] => provider === "lark" ? "lark" : provider === "feishu" ? "feishu" : imOnly(provider) ? "china" : "global";
const providerDescription = (t: Translator, provider: SupportedProvider) => imOnly(provider) ? t("settings.enterpriseConnectorSettingsPage.imOnlyDescription") : supportsPlatformBot(provider) ? t("settings.enterpriseConnectorSettingsPage.platformBotDocumentAuthorizationAndEnterpriseLogin") : t("settings.enterpriseConnectorSettingsPage.enterpriseLoginAndPersonalAuthorization");
const providerIcon = (provider: SupportedProvider) => provider === "lark" ? Globe2 : provider === "feishu" ? MessageCircle : Hash;
const providerGuide = (provider: SupportedProvider) => provider === "lark" ? {
	consoleURL: "https://open.larksuite.com/app",
	credentialURL: "https://open.larksuite.com/document/server-docs/authentication-management/access-token/tenant_access_token_internal",
	redirectURL: "https://open.larksuite.com/document/common-capabilities/sso/web-application-sso/web-app-overview",
} : provider === "feishu" ? {
	consoleURL: "https://open.feishu.cn/app",
	credentialURL: "https://open.feishu.cn/document/server-docs/authentication-management/access-token/tenant_access_token_internal",
	redirectURL: "https://www.feishu.cn/content/7317091221654224898",
} : {
	consoleURL: "https://api.slack.com/apps",
	credentialURL: "https://api.slack.com/authentication/oauth-v2",
	redirectURL: "https://api.slack.com/authentication/oauth-v2#asking",
};

const blankConfiguration = (t: Translator, organizationId: string, provider: SupportedProvider): EnterpriseProviderConfiguration => ({
	organizationId,
	id: provider,
	name: providerName(t, provider),
	region: providerRegion(provider),
	appId: "",
  capabilities: capabilitiesForProvider(provider),
	externalTenantId: "",
	secretConfigured: false,
	publicBaseUrl: "",
	loginEnabled: false,
	contentEnabled: false,
	...(supportsPlatformBot(provider) ? { larkCLIEnabled: false } : {}),
	messageEnabled: false,
	autoProvision: false,
	revision: 0,
	active: false,
	policyRevision: 0,
});

function capabilitiesForProvider(provider: SupportedProvider): EnterpriseProviderCapabilities {
  if (imOnly(provider)) return { accountLogin: false, documents: false, imChatBot: false, organizationIM: true, autoProvision: false };
  return { accountLogin: true, documents: true, imChatBot: supportsPlatformBot(provider), organizationIM: true, autoProvision: true };
}

function ProviderFormField({ htmlFor, label, help, children }: { htmlFor: string; label: string; help: string; children: ReactNode }) {
  const { t } = useI18n();
  return <PageFormField htmlFor={htmlFor} label={label} aside={<Tooltip><TooltipTrigger asChild><Button type="button" variant="ghost" size="icon" className="size-6 min-h-6 text-muted-foreground" aria-label={t("settings.enterpriseConnectorSettingsPage.help", { value0: label })}><CircleHelp size={14} /></Button></TooltipTrigger><TooltipContent className="max-w-72 text-xs leading-5">{help}</TooltipContent></Tooltip>}>
    {children}
  </PageFormField>;
}

function OfficialLink({ href, children, nowrap = false }: { href: string; children: ReactNode; nowrap?: boolean }) {
	return <a className={`inline-flex items-center gap-1 text-xs font-medium text-foreground underline underline-offset-4 hover:text-muted-foreground focus-visible:rounded-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-foreground${nowrap ? " shrink-0 whitespace-nowrap" : ""}`} href={href} target="_blank" rel="noreferrer">{children}<ExternalLink size={12} aria-hidden="true" /></a>;
}

function StatusBadge({ ready, children }: { ready?: boolean; children: ReactNode }) {
	return <span className={ready ? "inline-flex items-center gap-1 text-xs font-medium text-foreground" : "inline-flex items-center gap-1 text-xs text-muted-foreground"}>{ready && <Check size={12} aria-hidden="true" />}{children}</span>;
}

export function EnterpriseConnectorSettingsPage({ organization, onChangeOrganization, embedded = false }: { organization: Organization; onChangeOrganization: () => void; embedded?: boolean }) { const { t, formatError } = useI18n();
	const navigate = useNavigate();
	const location = useLocation();
	const { workspaceId = "", enterpriseProvider = "" } = useParams();
	const queryClient = useQueryClient();
	const organizationId = organization.id;
	const routeProvider = providers.includes(enterpriseProvider as SupportedProvider) ? enterpriseProvider as SupportedProvider : null;
	const [provider, setProvider] = useState<SupportedProvider>(() => routeProvider ?? organization.enterpriseProviders?.find((item) => item.active)?.id ?? "lark");
	const [draft, setDraft] = useState<EnterpriseProviderConfiguration>(() => blankConfiguration(t, organizationId, provider));
	const [persisted, setPersisted] = useState<EnterpriseProviderConfiguration | null>(null);
	const loadedSession = useRef("");
	const [appSecret, setAppSecret] = useState("");
	const [copied, setCopied] = useState("");
	const [notice, setNotice] = useState<unknown>("");
	const [confirmClose, setConfirmClose] = useState(false);
	const [confirmActivation, setConfirmActivation] = useState(false);
	const [syncDraft, setSyncDraft] = useState<boolean | null>(null);
	const identity = useCurrentIdentity();
	const configuration = useQuery({ queryKey: ["admin", "enterprise-connector", organizationId, provider], queryFn: () => getEnterpriseProviderConfiguration(provider, organizationId), enabled: Boolean(organizationId), retry: false });
	const syncProvider = provider === "feishu" || provider === "lark";
	const userId = identity.data?.userId ?? "";
	const syncCatalog = useQuery({
		queryKey: knowledgeSyncKeys.catalog(workspaceId, userId),
		queryFn: () => getKnowledgeSyncCatalog(workspaceId),
		enabled: Boolean(workspaceId && userId) && syncProvider && Boolean(routeProvider),
		retry: false,
	});
	const syncCapability = syncCatalog.data?.sources.find((item) => item.connectorId === `enterprise-${provider}`);
	const providerStatus = organization.enterpriseProviders?.find((item) => item.id === provider);
	const canManage = Boolean(identity.data?.isSystemAdmin || identity.data?.organizationMemberships?.some((membership) => membership.organizationId === organizationId && membership.role === "organization_admin"));

	useEffect(() => {
		if (!routeProvider || routeProvider === provider) return;
		setProvider(routeProvider);
		setDraft(blankConfiguration(t, organizationId, routeProvider));
		setPersisted(null);
		setAppSecret("");
		setSyncDraft(null);
		setCopied("");
		setNotice("");
	}, [organizationId, provider, routeProvider]);
	const acceptConfiguration = useCallback((value?: EnterpriseProviderConfiguration) => {
		const snapshot = value
			? { ...value, active: value.active ?? providerStatus?.active ?? false, policyRevision: value.policyRevision ?? 0 }
			: blankConfiguration(t, organizationId, provider);
		setPersisted(snapshot);
		setDraft(snapshot);
		setSyncDraft(null);
	}, [organizationId, provider, providerStatus?.active, t]);
	const sessionKey = `${organizationId}:${provider}:${routeProvider ?? "list"}`;
	useEffect(() => {
		if (routeProvider && routeProvider !== provider) return;
		if (loadedSession.current === sessionKey || configuration.isLoading || configuration.isError) return;
		loadedSession.current = sessionKey;
		acceptConfiguration(configuration.data);
		if (routeProvider && !(configuration.data && (imOnly(routeProvider) || configuration.data.secretConfigured))) {
			requestAnimationFrame(() => document.querySelector<HTMLInputElement>("#enterprise-app-id")?.focus({ preventScroll: true }));
		}
	}, [acceptConfiguration, configuration.data, configuration.isError, configuration.isLoading, provider, routeProvider, sessionKey]);

	const capabilities = draft.capabilities ?? capabilitiesForProvider(provider);
	const credentialsDirty = Boolean(appSecret) || !persisted || draft.appId !== persisted.appId || provider === "slack" && draft.externalTenantId !== persisted.externalTenantId;
	const capabilitiesDirty = !persisted || draft.loginEnabled !== persisted.loginEnabled || draft.contentEnabled !== persisted.contentEnabled || supportsPlatformBot(provider) && Boolean(draft.larkCLIEnabled) !== Boolean(persisted.larkCLIEnabled) || Boolean(draft.messageEnabled) !== Boolean(persisted.messageEnabled) || draft.autoProvision !== persisted.autoProvision;
	const syncEffective = syncDraft ?? Boolean(syncCapability?.documentSyncEnabled);
	const syncDirty = syncProvider && syncDraft !== null && Boolean(syncCapability) && syncDraft !== Boolean(syncCapability?.documentSyncEnabled);
	const dirty = credentialsDirty || capabilitiesDirty || syncDirty;
	const canSave = dirty || imOnly(provider) && draft.revision === 0;
	const credentialsComplete = imOnly(provider) ? !draft.publicBaseUrl || validPublicBaseURL(draft.publicBaseUrl) : Boolean(draft.appId.trim() && (draft.secretConfigured || appSecret.trim()) && validPublicBaseURL(draft.publicBaseUrl) && (provider !== "slack" || draft.externalTenantId.trim()));
	const callbackUrl = draft.loginCallbackUrl ?? "";
	const conflictingMessageProvider = organization.enterpriseProviders?.find((item) => item.id !== provider && item.messageEnabled);
	const guide = providerGuide(provider);
	const activeProviderInOrg = organization.enterpriseProviders?.find((item) => item.active);
	const otherActiveProvider = activeProviderInOrg && activeProviderInOrg.id !== provider ? activeProviderInOrg : null;
	const policyRevision = persisted?.policyRevision ?? draft.policyRevision ?? 0;
	const hasOtherActiveProvider = Boolean(otherActiveProvider) || (!draft.active && policyRevision > 0);
	const hasNoActiveProvider = !draft.active && !hasOtherActiveProvider;
	const autoActivateOnSave = !imOnly(provider) && capabilities.organizationIM && hasNoActiveProvider && draft.loginEnabled;
	const showActivationBanner = !imOnly(provider) && capabilities.organizationIM && !draft.active && draft.loginEnabled && !(autoActivateOnSave && dirty);
	const showHeaderActivateButton = !imOnly(provider) && capabilities.organizationIM && !draft.active && !draft.loginEnabled && draft.contentEnabled;
	const activationBlockedByDraft = dirty || draft.revision === 0;

	const save = useSettingsMutation({
		meta: {
			feedback: {
				error: "inline",
				success: (result: { activatedProviderLabel?: string }) =>
					result.activatedProviderLabel
						? t("settings.enterpriseConnectorSettingsPage.savedAndActivated", { value0: result.activatedProviderLabel })
						: t("feedback.settingsSaved"),
			},
		},
		onMutate: () => {
			activate.reset();
		},
		mutationFn: async () => {
			const baseline = persisted ?? blankConfiguration(t, organizationId, provider);
			const submittedDraft = { ...draft };
			const submittedSecret = appSecret;
			const needsProviderSave = credentialsDirty || capabilitiesDirty || (imOnly(provider) && baseline.revision === 0);
			const shouldAutoActivate = !imOnly(provider) && capabilities.organizationIM && hasNoActiveProvider && submittedDraft.loginEnabled;
			let savedProvider: EnterpriseProviderConfiguration | null = null;
			if (needsProviderSave) {
				const value = await saveEnterpriseProviderConfiguration({
					organizationId,
					provider,
					region: submittedDraft.region,
					appId: submittedDraft.appId.trim(),
					externalTenantId: submittedDraft.externalTenantId.trim(),
					...(submittedSecret.trim() ? { appSecret: submittedSecret.trim() } : {}),
					publicBaseUrl: submittedDraft.publicBaseUrl.trim(),
					loginEnabled: imOnly(provider) ? false : submittedDraft.loginEnabled,
					contentEnabled: !imOnly(provider) && (submittedDraft.capabilities ?? capabilitiesForProvider(provider)).documents && submittedDraft.contentEnabled,
					...(supportsPlatformBot(provider) ? { larkCLIEnabled: Boolean(submittedDraft.larkCLIEnabled) } : {}),
					...(imOnly(provider) ? { messageEnabled: false } : supportsPlatformBot(provider) ? { messageEnabled: Boolean(submittedDraft.messageEnabled) } : {}),
					autoProvision: !imOnly(provider) && (submittedDraft.capabilities ?? capabilitiesForProvider(provider)).autoProvision && submittedDraft.autoProvision,
					expectedRevision: baseline.revision,
				});
				// 凭据/能力保存成功后立即推进本地基线与缓存，防止后续知识同步保存失败时重试沿用旧 revision 触发 409。
				savedProvider = { ...value, active: baseline.active, policyRevision: baseline.policyRevision };
				setPersisted(savedProvider);
				setAppSecret((current) => current === submittedSecret ? "" : current);
				setDraft((current) => reconcileSavedDraft(current, savedProvider!, submittedDraft));
				queryClient.setQueryData(["admin", "enterprise-connector", organizationId, provider], savedProvider);
				void queryClient.invalidateQueries({ queryKey: ["enterprise-connectors"] });
				void queryClient.invalidateQueries({ queryKey: ["organizations"] });
				void queryClient.invalidateQueries({ queryKey: ["admin", "enterprise-connector", "message-status"] });
			}
			let savedSync: KnowledgeSyncCapability | null = null;
			if (syncDirty && syncCapability) {
				try {
					savedSync = await saveKnowledgeSyncCapability({
						workspaceId,
						connectorId: syncCapability.connectorId,
						documentSyncEnabled: Boolean(syncDraft),
						expectedRevision: syncCapability.revision,
					});
					queryClient.setQueryData<KnowledgeSyncCatalog>(knowledgeSyncKeys.catalog(workspaceId, userId), (current) => current && ({
						...current,
						sources: current.sources.map((item) => item.connectorId === savedSync!.connectorId ? { ...item, ...savedSync, authorization: savedSync!.authorization ?? item.authorization } : item),
					}));
					setSyncDraft(null);
					void queryClient.invalidateQueries({ queryKey: knowledgeSyncKeys.all });
				} catch (error) {
					void syncCatalog.refetch();
					throw error;
				}
			}
			let activatedProviderLabel: string | undefined;
			if (shouldAutoActivate) {
				try {
					const policy = await activateEnterpriseProvider(organizationId, provider, baseline.policyRevision ?? 0);
					const activated = { active: true, policyRevision: policy.revision };
					setPersisted((current) => {
						const next = { ...(current ?? savedProvider ?? submittedDraft), ...activated };
						queryClient.setQueryData(["admin", "enterprise-connector", organizationId, provider], next);
						return next;
					});
					setDraft((current) => ({ ...current, ...activated }));
					void queryClient.invalidateQueries({ queryKey: ["enterprise-connectors"] });
					void queryClient.invalidateQueries({ queryKey: ["organizations"] });
					activatedProviderLabel = providerName(t, provider);
				} catch (error) {
					void queryClient.invalidateQueries({ queryKey: ["organizations"] });
					throw new AutoActivationError(error);
				}
			}
			return { savedProvider, savedSync, activatedProviderLabel };
		},
		onSuccess: ({ savedProvider, savedSync, activatedProviderLabel }) => {
			if (savedProvider || savedSync || activatedProviderLabel) setNotice("");
		},
	});
	const activate = useMutation({
		onMutate: () => {
			save.reset();
		},
		mutationFn: () => activateEnterpriseProvider(organizationId, provider, persisted?.policyRevision ?? draft.policyRevision ?? 0),
		onSuccess: (value) => {
			const policy = { active: true, policyRevision: value.revision };
			setPersisted((current) => {
				const next = { ...(current ?? draft), ...policy };
				queryClient.setQueryData(["admin", "enterprise-connector", organizationId, provider], next);
				return next;
			});
			setDraft((current) => ({ ...current, ...policy }));
			setNotice(imOnly(provider) ? new LocalizedError("settings.enterpriseConnectorSettingsPage.imActivated") : new LocalizedError("settings.enterpriseConnectorSettingsPage.isNowTheActiveIdentityProviderMembersStillAuthorize", { value0: providerName(t, provider) }));
			void queryClient.invalidateQueries({ queryKey: ["enterprise-connectors"] });
			void queryClient.invalidateQueries({ queryKey: ["organizations"] });
		},
	});
	const verify = useMutation({
		mutationFn: () => verifyEnterpriseProviderCredentials({
			organizationId,
			provider: provider as "lark" | "feishu",
			region: draft.region as "lark" | "feishu",
			appId: draft.appId.trim(),
			...(appSecret.trim() ? { appSecret: appSecret.trim() } : {}),
			expectedRevision: persisted?.revision ?? draft.revision,
		}),
	});
	const editorBusy = save.isPending || activate.isPending || verify.isPending;
	const canVerifyCredentials = supportsPlatformBot(provider) && Boolean(draft.appId.trim() && (appSecret.trim() || (draft.secretConfigured && draft.appId.trim() === (persisted?.appId ?? ""))));
	const mutationSession = useRef(sessionKey);
	useEffect(() => {
		if (mutationSession.current === sessionKey || editorBusy) return;
		mutationSession.current = sessionKey;
		save.reset();
		activate.reset();
		verify.reset();
	}, [sessionKey, editorBusy, save.reset, activate.reset, verify.reset]);
	const { allowNavigation } = useSettingsDraftNavigation(Boolean(routeProvider) && dirty, editorBusy);

	useEffect(() => {
		if (!routeProvider || !dirty) return;
		const preventUnload = (event: BeforeUnloadEvent) => event.preventDefault();
		window.addEventListener("beforeunload", preventUnload);
		return () => window.removeEventListener("beforeunload", preventUnload);
	}, [dirty, routeProvider]);
	useEffect(() => {
		const target = (location.state as { focusEnterpriseProvider?: string } | null)?.focusEnterpriseProvider;
		if (routeProvider || !target || !canManage) return;
		document.querySelector<HTMLElement>(`[data-enterprise-provider-action="${target}"]`)?.focus();
	}, [canManage, location.state, routeProvider]);

	const openEditor = (value: SupportedProvider) => navigate(`/w/${encodeURIComponent(workspaceId)}/settings/enterprise-im/${value}`);
	const closeEditor = useCallback(() => {
		setAppSecret("");
		setSyncDraft(null);
		setCopied("");
		setNotice("");
		setConfirmClose(false);
		allowNavigation(() => navigate(`/w/${encodeURIComponent(workspaceId)}/settings?section=platform-im`, { state: { focusEnterpriseProvider: provider } }));
	}, [allowNavigation, navigate, provider, workspaceId]);
	const requestClose = () => {
		if (editorBusy) return;
		if (dirty) setConfirmClose(true);
		else closeEditor();
	};
	const copy = async (label: string, value: string) => {
		if (!value) return;
		try {
			await copyTextOrThrow(value);
			setCopied(label);
			window.setTimeout(() => setCopied(""), 1200);
		} catch {
			setNotice(new LocalizedError("settings.enterpriseConnectorSettingsPage.copyingDidNotFinishSelectAndCopyTheUrl"));
		}
	};
	const updateDraft = (patch: Partial<EnterpriseProviderConfiguration>) => {
		setDraft((current) => ({ ...current, ...patch }));
		if ("appId" in patch || "region" in patch) verify.reset();
		setNotice("");
	};
	const reloadConfiguration = async () => {
		const result = await configuration.refetch();
		if (result.data) acceptConfiguration(result.data);
	};
	const channelView = (value: SupportedProvider) => {
		const status = organization.enterpriseProviders?.find((item) => item.id === value);
		const selected = value === provider && !configuration.isLoading;
		const configured = selected && draft.revision > 0 && (imOnly(value) || draft.secretConfigured);
		return {
			configured: configured || Boolean(status?.enabled),
			configurationLabel: configured ? t("settings.enterpriseConnectorSettingsPage.configured") : status?.enabled ? t("settings.enterpriseConnectorSettingsPage.enabled") : t("settings.enterpriseConnectorSettingsPage.disabled"),
			messageEnabled: selected ? Boolean(draft.messageEnabled) : Boolean(status?.messageEnabled),
			active: selected ? Boolean(draft.active) : Boolean(status?.active),
		};
	};
	const selectedView = channelView(provider);
	const triggerActivation = () => {
		if (hasNoActiveProvider) activate.mutate();
		else setConfirmActivation(true);
	};
	const autoActivationError = save.isError && save.error instanceof AutoActivationError ? save.error : null;
	const autoActivationFailed = Boolean(autoActivationError);
	const actionError = save.isError
		? autoActivationError
			? activationErrorCopy(t, autoActivationError.cause)
			: imOnly(provider) && !(save.error instanceof HTTPClientError && ["enterprise_connector.revision_conflict", "enterprise_connector.im_app_already_bound"].includes(save.error.code))
				? t("settings.enterpriseConnectorSettingsPage.imSaveFailed")
				: saveErrorCopy(t, save.error)
		: activate.isError
			? imOnly(provider) && !(activate.error instanceof HTTPClientError && ["enterprise_connector.identity_rebind_required", "enterprise_connector.revision_conflict"].includes(activate.error.code))
				? t("settings.enterpriseConnectorSettingsPage.imActivationFailed")
				: activationErrorCopy(t, activate.error)
			: "";

	return <TooltipProvider delayDuration={250}><div className="min-w-0" data-slot="enterprise-connector-settings"><section className="space-y-4">
		{!embedded && <header className="flex gap-3 flex-row items-end justify-between"><div><span className="text-2xs font-semibold tracking-wider text-muted-foreground">{organization.name} · {organization.slug}</span><h2 className="mt-1 text-lg font-semibold text-foreground">{t("settings.enterpriseConnectorSettingsPage.enterpriseIm")}</h2><p className="mt-1 text-xs leading-5 text-muted-foreground">{t("settings.enterpriseConnectorSettingsPage.eachChannelUsesOneCustomEnterpriseApplicationEnableThe")}</p></div><Button variant="outline" onClick={onChangeOrganization}><ArrowLeft size={14} />{t("settings.enterpriseConnectorSettingsPage.changeOrganization")}</Button></header>}
		{!canManage ? <div className="flex gap-3 border-y border-border py-4 text-sm text-foreground" data-slot="access-denied"><ShieldAlert size={19} /><div><strong className="block font-semibold">{t("settings.enterpriseConnectorSettingsPage.organizationAdminPermissionRequired")}</strong><span className="mt-1 block text-xs">{t("settings.enterpriseConnectorSettingsPage.workspaceAdminCannotChangeOrganizationEnterpriseImConfiguration")}</span></div></div> : <>
			{!routeProvider && <div className="divide-y divide-border border-y border-border" role="list" aria-label={t("settings.enterpriseConnectorSettingsPage.enterpriseImChannels")}>{providers.map((value) => { const view = channelView(value); const Icon = providerIcon(value); return <article className="flex min-w-0 gap-3 py-4 flex-row items-center" key={value} role="listitem"><span className="grid size-7 shrink-0 place-items-center text-muted-foreground" aria-hidden="true"><ConnectorBrandIcon provider={value} className="size-5" fallback={<Icon size={20} />} /></span><div className="min-w-0 flex-1"><h3 className="text-sm font-semibold text-foreground">{providerName(t, value)}</h3><p className="mt-1 text-xs leading-5 text-muted-foreground">{providerDescription(t, value)}</p>{view.active && <p className="mt-1 text-xs text-muted-foreground">{t(imOnly(value) ? "settings.enterpriseConnectorSettingsPage.activeIm" : "settings.enterpriseConnectorSettingsPage.currentOrganizationIdentityProvider")}</p>}</div><div className="flex flex-wrap items-center gap-2">{view.messageEnabled && <StatusBadge ready>{t("settings.enterpriseConnectorSettingsPage.platformBotEnabled")}</StatusBadge>}<StatusBadge ready={view.configured}>{view.configurationLabel}</StatusBadge><Button type="button" variant="outline" size="sm" id={`enterprise-channel-${value}`} data-enterprise-provider-action={value} aria-label={t("settings.enterpriseConnectorSettingsPage.configure", { value0: providerName(t, value) })} onClick={() => openEditor(value)}>{t("settings.enterpriseConnectorSettingsPage.configureText")}<ChevronRight size={14} /></Button></div></article>; })}</div>}
			{routeProvider && <div data-slot="enterprise-provider-detail">
				<PageHeader
					back={{
						label: t("settings.enterpriseConnectorSettingsPage.enterpriseIm"),
						to: `/w/${encodeURIComponent(workspaceId)}/settings?section=platform-im`,
						onClick: (event) => {
							if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
							event.preventDefault();
							requestClose();
						},
					}}
					title={(() => {
						const Icon = providerIcon(provider);
						return <><ConnectorBrandIcon provider={provider} className="size-5 shrink-0" fallback={<Icon size={20} aria-hidden="true" />} /><span>{providerName(t, provider)}</span></>;
					})()}
					description={embedded ? `${organization.name} · ${providerDescription(t, provider)}` : providerDescription(t, provider)}
					actions={<>
						{showHeaderActivateButton && <Button type="button" variant="outline" size="sm" disabled={activationBlockedByDraft || editorBusy} onClick={triggerActivation}>{activate.isPending ? t("settings.enterpriseConnectorSettingsPage.setting") : t("settings.enterpriseConnectorSettingsPage.setAsActiveIdentityProvider")}</Button>}
						{selectedView.active && <StatusBadge ready>{t(imOnly(provider) ? "settings.enterpriseConnectorSettingsPage.activeIm" : "settings.enterpriseConnectorSettingsPage.activeIdentityProvider")}</StatusBadge>}
						<StatusBadge ready={selectedView.configured}>{selectedView.configured ? t("settings.enterpriseConnectorSettingsPage.configured") : t("settings.enterpriseConnectorSettingsPage.notConnected")}</StatusBadge>
					</>}
				/>
				{configuration.isLoading ? <PageState kind="loading" title={t("catalog.sentences.enterprise_connector_settings_page.loading29", { value0: providerName(t, provider) })} /> : configuration.isError ? <PageState kind="error" title={t("settings.enterpriseConnectorSettingsPage.unableToLoadEnterpriseImConfigurationTryAgain")} action={<Button type="button" variant="outline" onClick={() => void reloadConfiguration()}>{t("settings.enterpriseConnectorSettingsPage.retryLoading")}</Button>} /> : <div className="space-y-6">
					{showActivationBanner && (
						<Alert variant="warning" data-slot="enterprise-activation-banner">
							<AlertTriangle aria-hidden="true" />
							<AlertTitle>
								{hasOtherActiveProvider
									? otherActiveProvider
										? t("settings.enterpriseConnectorSettingsPage.loginInactiveOtherActiveTitle", { value0: providerName(t, otherActiveProvider.id), value1: providerName(t, provider) })
										: t("settings.enterpriseConnectorSettingsPage.loginInactiveOtherActiveUnknownTitle", { value0: providerName(t, provider) })
									: t("settings.enterpriseConnectorSettingsPage.loginInactiveTitle", { value0: providerName(t, provider) })}
							</AlertTitle>
							<AlertDescription className="text-xs leading-5">
								{hasOtherActiveProvider
									? t(activationBlockedByDraft ? "settings.enterpriseConnectorSettingsPage.loginInactiveOtherActiveSaveFirstDescription" : "settings.enterpriseConnectorSettingsPage.loginInactiveOtherActiveReadyDescription", { value0: providerName(t, provider) })
									: t("settings.enterpriseConnectorSettingsPage.loginInactiveDescription", { value0: providerName(t, provider) })}
							</AlertDescription>
							<AlertAction>
								<Button
									type="button"
									size="sm"
									className="shrink-0 whitespace-nowrap"
									variant={activationBlockedByDraft ? "outline" : "default"}
									disabled={activationBlockedByDraft || editorBusy}
									onClick={triggerActivation}
								>
									{activate.isPending ? t("settings.enterpriseConnectorSettingsPage.setting") : t("settings.enterpriseConnectorSettingsPage.setAsActiveIdentityProvider")}
								</Button>
							</AlertAction>
						</Alert>
					)}
					{imOnly(provider) ? <form id="enterprise-provider-configuration" onSubmit={(event) => { event.preventDefault(); if (canSave && credentialsComplete && !editorBusy) save.mutate(); }}>
						<PageSection variant="separated">
							<p className="mb-4 text-xs leading-5 text-muted-foreground">{t("settings.enterpriseConnectorSettingsPage.imOnlyIntro")}</p>
							<Button type="button" disabled={dirty || draft.active || draft.revision === 0 || activate.isPending} onClick={() => setConfirmActivation(true)}>{draft.active ? t("settings.enterpriseConnectorSettingsPage.activeIm") : t("settings.enterpriseConnectorSettingsPage.activateIm")}</Button>
						</PageSection>
					</form> : <>
						<form id="enterprise-provider-configuration" aria-label={t("settings.enterpriseConnectorSettingsPage.applicationCredentials", { value0: providerName(t, provider) })} onSubmit={(event) => { event.preventDefault(); if (dirty && credentialsComplete && !editorBusy) save.mutate(); }}>
							<PageSection variant="separated" title={t("settings.enterpriseConnectorSettingsPage.connectACustomEnterpriseApplication")} description={t("settings.enterpriseConnectorSettingsPage.oneApplicationProvidesThisChannelSCapabilitiesTheServer")} actions={guide.consoleURL && <OfficialLink nowrap href={guide.consoleURL}>{t("settings.enterpriseConnectorSettingsPage.openDeveloperConsole")}</OfficialLink>}>
								<PageFormGrid columns={2}>
									<div className="grid gap-1.5" data-slot="app-id-field"><ProviderFormField htmlFor="enterprise-app-id" label={provider === "slack" ? t("catalog.final.clientId") : t("catalog.final.appId")} help={t("settings.enterpriseConnectorSettingsPage.copyFromTheCredentialsPageOfTheCustomApplication", { value0: providerName(t, provider) })}><Input id="enterprise-app-id" aria-label={`${providerName(t, provider)} ${"App ID"}`} autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false} value={draft.appId} onChange={(event) => updateDraft({ appId: event.target.value })} placeholder={provider === "slack" ? "123456.789012" : "cli_xxx"} /></ProviderFormField></div>
									<div className="grid gap-1.5" data-slot="secret-field"><ProviderFormField htmlFor="enterprise-app-secret" label={provider === "slack" ? t("catalog.final.clientSecret") : t("catalog.final.appSecret")} help={t("settings.enterpriseConnectorSettingsPage.secretsAreWriteOnlyAfterSavingOnlyConfigurationStatus")}><Input id="enterprise-app-secret" aria-label={`${providerName(t, provider)} ${"App Secret"}`} type="password" autoComplete="new-password" value={appSecret} onChange={(event) => { setAppSecret(event.target.value); verify.reset(); setNotice(""); }} placeholder={draft.secretConfigured ? t("settings.enterpriseConnectorSettingsPage.configuredEnterANewSecretToRotate") : t("settings.enterpriseConnectorSettingsPage.enterAppSecret")} /></ProviderFormField></div>
									{provider === "slack" ? <div className="grid gap-1.5" data-slot="tenant-field"><ProviderFormField htmlFor="enterprise-tenant-id" label={t("catalog.final.slackWorkspaceId")} help={t("settings.enterpriseConnectorSettingsPage.mustExactlyMatchTheWorkspaceIdReturnedByOauth")}><Input id="enterprise-tenant-id" aria-label={t("catalog.final.imTenantId")} autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false} value={draft.externalTenantId} onChange={(event) => updateDraft({ externalTenantId: event.target.value })} placeholder="T01234567" /></ProviderFormField></div> : <div className="grid gap-1.5" data-slot="tenant-field"><PageFormField htmlFor="enterprise-tenant-id" label={t("settings.enterpriseConnectorSettingsPage.enterpriseTenant")}><output id="enterprise-tenant-id" aria-label={t("catalog.final.imTenantId")} className="flex min-h-9 w-full items-center truncate rounded-md bg-surface-subtle px-3 py-2 font-mono text-xs text-foreground" title={draft.externalTenantId || undefined}>{draft.externalTenantId || t("settings.enterpriseConnectorSettingsPage.identifiedAutomaticallyAfterSavingAndVerification")}</output></PageFormField></div>}
									<div className="grid gap-1.5" data-slot="public-url-field"><PageFormField htmlFor="enterprise-public-url" label={t("connectors.webhook.consolePublicBase")} hint={t("connectors.webhook.consoleManagedHint")}><Input id="enterprise-public-url" className="bg-surface-subtle font-mono text-xs" value={draft.publicBaseUrl} readOnly /></PageFormField></div>
								</PageFormGrid>
								{supportsPlatformBot(provider) && <div className="mt-4 space-y-3" data-slot="enterprise-credential-verification">
									<div className="flex flex-wrap items-center justify-between gap-3">
										<p className="min-w-0 flex-1 text-xs leading-5 text-muted-foreground">{t("catalog.enterpriseTenantVerification.enterAppIdAndAppSecretToVerifyThe")} {providerName(t, provider)} {t("catalog.enterpriseTenantVerification.andIdentifiesTheOrganizationAutomaticallyWithoutAManualTenant")}</p>
										<Button type="button" variant="outline" size="sm" disabled={!canVerifyCredentials || editorBusy} onClick={() => verify.mutate()}>
											{verify.isPending ? t("catalog.enterpriseTenantVerification.verifying") : verify.isSuccess || verify.isError ? t("catalog.enterpriseTenantVerification.verifyCredentialsAgain") : t("catalog.enterpriseTenantVerification.verifyCredentialsText")}
										</Button>
									</div>
									{verify.isSuccess && <div role="status" data-slot="enterprise-verification-success" className="flex flex-wrap items-center gap-x-4 gap-y-1 rounded-lg border border-border bg-surface-subtle px-3 py-2 text-xs text-foreground">
										<span className="inline-flex items-center gap-1.5 font-medium"><Check className="size-3.5 text-success" aria-hidden="true" />{t("catalog.enterpriseTenantVerification.identifiedOrganization")}</span>
										<span className="text-muted-foreground">{t("catalog.enterpriseTenantVerification.tenantName")}: <strong className="font-medium text-foreground">{verify.data.tenantName || t("catalog.enterpriseTenantVerification.providerDidNotReturnAName")}</strong></span>
										<span className="text-muted-foreground">{t("catalog.enterpriseTenantVerification.identifiedTenantKey")}: <code className="font-mono text-foreground">{verify.data.tenantKey}</code></span>
									</div>}
									{verify.isError && <Alert variant="destructive" data-slot="enterprise-verification-error"><CircleAlert aria-hidden="true" /><AlertDescription className="text-destructive">{verifyErrorCopy(t, verify.error)}</AlertDescription></Alert>}
								</div>}
							</PageSection>
						</form>
						<PageSection variant="separated" title={t("settings.enterpriseConnectorSettingsPage.registerOauthRedirectUrls")} actions={guide.redirectURL && <OfficialLink nowrap href={guide.redirectURL}>{t("settings.enterpriseConnectorSettingsPage.viewOauthConfigurationHelp")}</OfficialLink>}>
							<p className="mb-3 text-xs leading-5 text-muted-foreground">{supportsPlatformBot(provider) ? t("settings.enterpriseConnectorSettingsPage.sharedLarkRedirectHelp") : t("settings.enterpriseConnectorSettingsPage.sharedRedirectHelp")}</p>
							<CallbackRow compact label={t("settings.enterpriseConnectorSettingsPage.oauthRedirectUrl")} value={callbackUrl} copied={copied} onCopy={copy} />
						</PageSection>
						<PageSection variant="separated" title={t("settings.enterpriseConnectorSettingsPage.capabilities")}>
							<div className="divide-y divide-border" data-slot="enterprise-capabilities">
								{capabilities.imChatBot && supportsPlatformBot(provider) && <EnterpriseMessageChannelSettings organizationId={organizationId} provider={provider} providerLabel={providerName(t, provider)} enabled={Boolean(draft.messageEnabled)} savedEnabled={Boolean(persisted?.messageEnabled)} revision={draft.revision} disabled={editorBusy || Boolean(conflictingMessageProvider && !draft.messageEnabled)} onChange={(value) => updateDraft({ messageEnabled: value })} conflict={conflictingMessageProvider?.name} />}
								<div>
									<CapabilityRow icon={KeyRound} id="enterprise-login-enabled" title={t("settings.enterpriseConnectorSettingsPage.enterpriseLogin")} description={t("settings.enterpriseConnectorSettingsPage.signInToFusionWithAnEnterpriseIdentity")} checked={draft.loginEnabled} disabled={editorBusy} onChange={(value) => updateDraft({ loginEnabled: value })} />
									{capabilities.autoProvision && draft.loginEnabled && <div className="pb-4"><div className="ml-2 grid gap-1.5 border-l border-border pl-5"><span className="text-xs font-medium text-muted-foreground">{t("settings.enterpriseConnectorSettingsPage.firstLoginPolicy")}</span><SelectControl ariaLabel={t("settings.enterpriseConnectorSettingsPage.firstLoginPolicy")} value={draft.autoProvision ? "auto" : "bound"} placeholder={t("settings.enterpriseConnectorSettingsPage.selectPolicy")} triggerClassName="w-80 max-w-full" options={[{ value: "bound", label: t("settings.enterpriseConnectorSettingsPage.allowBoundIdentitiesOnlyDefault") }, { value: "auto", label: t("settings.enterpriseConnectorSettingsPage.createOrganizationMemberOnFirstLogin") }]} onChange={(value) => updateDraft({ autoProvision: value === "auto" })} /><p className="text-xs leading-5 text-muted-foreground">{t(draft.autoProvision ? "settings.enterpriseConnectorSettingsPage.firstLoginPolicyAutoHint" : "settings.enterpriseConnectorSettingsPage.firstLoginPolicyBoundHint", { value0: providerName(t, provider) })}</p>{!dirty && persisted?.loginEnabled && persisted?.active ? <Link className="inline-flex w-fit items-center gap-1 text-xs font-medium text-foreground underline underline-offset-4 hover:text-muted-foreground focus-visible:rounded-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-foreground" to="/account/profile#login-methods">{t("settings.enterpriseConnectorSettingsPage.openPersonalLoginBinding")}<ExternalLink size={12} aria-hidden="true" /></Link> : <p className="text-xs leading-5 text-muted-foreground">{t("settings.enterpriseConnectorSettingsPage.saveAndActivateBeforeLoginBinding")}</p>}</div></div>}
								</div>
								{capabilities.documents && <div data-slot="personal-content-capability">
									<CapabilityRow
										icon={FileText}
										id="enterprise-content-enabled"
										title={t("settings.enterpriseConnectorSettingsPage.personalDocumentAuthorization")}
										description={t("settings.enterpriseConnectorSettingsPage.membersStartOauthThroughTheExistingConnectorEntryAnd", { value0: providerName(t, provider) })}
										extra={
											draft.contentEnabled
												? (!dirty && persisted?.contentEnabled
													? <Link className="inline-flex items-center gap-1 text-xs font-medium text-foreground underline underline-offset-4 hover:text-muted-foreground focus-visible:rounded-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-foreground" to={`/w/${encodeURIComponent(workspaceId)}/connectors?type=enterprise`}>{t("settings.enterpriseConnectorSettingsPage.openPersonalConnectorAuthorization")}<ExternalLink size={12} aria-hidden="true" /></Link>
													: <p role="status" className="text-xs leading-5 text-muted-foreground">{t("settings.enterpriseConnectorSettingsPage.saveBeforePersonalAuth")}</p>)
												: undefined
										}
										checked={draft.contentEnabled}
										disabled={editorBusy}
										onChange={(value) => updateDraft({ contentEnabled: value })}
									/>
									{(syncProvider || supportsPlatformBot(provider)) && <div className="pb-4"><div className="ml-2 space-y-3 border-l border-border pl-5" data-slot="content-sub-capabilities">
										{!draft.contentEnabled && <p id="enterprise-content-prerequisite" className="text-xs leading-5 text-muted-foreground">{t("knowledgeSync.capabilityUnavailable")}</p>}
										{syncProvider && <div className="flex items-start gap-3"><div className="min-w-0 flex-1"><label className="cursor-pointer text-sm font-medium text-foreground" htmlFor="enterprise-document-sync-enabled">{t("knowledgeSync.capability")}</label><p id="enterprise-document-sync-help" className="mt-1 text-xs leading-5 text-muted-foreground">{t("knowledgeSync.capabilityHelp")}</p></div><Switch id="enterprise-document-sync-enabled" aria-label={t("knowledgeSync.capability")} aria-describedby={!draft.contentEnabled ? "enterprise-content-prerequisite enterprise-document-sync-help" : "enterprise-document-sync-help"} checked={syncEffective} disabled={editorBusy || !draft.contentEnabled || !syncCapability || !syncCatalog.data?.canManageCapabilities} onCheckedChange={(value) => { setSyncDraft(value); setNotice(""); }} /></div>}
										{supportsPlatformBot(provider) && <div className="flex items-start gap-3"><div className="min-w-0 flex-1"><label className="cursor-pointer text-sm font-medium text-foreground" htmlFor="enterprise-lark-cli-enabled">{t("settings.enterpriseConnectorSettingsPage.cliEnabled")}</label><p id="enterprise-lark-cli-help" className="mt-1 text-xs leading-5 text-muted-foreground">{t("settings.enterpriseConnectorSettingsPage.cliEnabledDescription")}</p></div><Switch id="enterprise-lark-cli-enabled" aria-label={t("settings.enterpriseConnectorSettingsPage.cliEnabled")} aria-describedby={!draft.contentEnabled ? "enterprise-content-prerequisite enterprise-lark-cli-help" : "enterprise-lark-cli-help"} checked={Boolean(draft.larkCLIEnabled)} disabled={editorBusy || !draft.contentEnabled} onCheckedChange={(value) => updateDraft({ larkCLIEnabled: value })} /></div>}
									</div></div>}
								</div>}
							</div>
						</PageSection>
					</>}
					{Boolean(notice) && <p role="status" className="rounded-lg bg-surface-subtle p-3 text-xs leading-5 text-muted-foreground">{formatError(notice)}</p>}
					<footer data-slot="enterprise-provider-footer" className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-5">
						{!editorBusy && Boolean(actionError) && <Alert variant="destructive" className="w-full"><CircleAlert aria-hidden="true" /><AlertDescription className="text-destructive">{autoActivationFailed ? <>{t("settings.enterpriseConnectorSettingsPage.savedButActivationFailed")} {actionError}</> : <>{t(save.isError ? "settings.enterpriseConnectorSettingsPage.saveFailed" : "settings.enterpriseConnectorSettingsPage.operationDidNotComplete")} {actionError} {t("settings.enterpriseConnectorSettingsPage.unsavedInputOnThisPageIsPreserved")}</>}</AlertDescription></Alert>}
						<span role="status" className="min-w-0 text-xs leading-5 text-muted-foreground">{editorBusy ? t("settings.enterpriseConnectorSettingsPage.saving") : actionError ? null : dirty ? t("settings.enterpriseConnectorSettingsPage.unsavedChanges") : imOnly(provider) && draft.revision === 0 ? t("settings.enterpriseConnectorSettingsPage.notConnected") : t("settings.modelSettings.noChanges")}</span>
						<SaveButton form="enterprise-provider-configuration" pending={save.isPending} disabled={!canSave || !credentialsComplete || activate.isPending || configuration.isLoading || configuration.isError}>{t(autoActivateOnSave && dirty ? "settings.enterpriseConnectorSettingsPage.saveAndActivateIdentityProvider" : "settings.enterpriseConnectorSettingsPage.saveConfiguration")}</SaveButton>
					</footer>
				</div>}
				{confirmClose && <Dialog open title={t("settings.enterpriseConnectorSettingsPage.discardUnsavedChanges")} onClose={() => setConfirmClose(false)} footer={<><Button variant="outline" onClick={() => setConfirmClose(false)}>{t("settings.enterpriseConnectorSettingsPage.continueEditing")}</Button><Button variant="destructive" onClick={closeEditor}>{t("settings.enterpriseConnectorSettingsPage.discardChanges")}</Button></>}><p className="text-sm leading-7">{t(save.isError && !autoActivationFailed ? "settings.enterpriseConnectorSettingsPage.discardAfterSaveFailure" : "settings.enterpriseConnectorSettingsPage.savedConfigurationRemainsTheCurrentAppSecretAndOther")}</p></Dialog>}
				{capabilities.organizationIM && confirmActivation && <Dialog open title={imOnly(provider) ? t("settings.enterpriseConnectorSettingsPage.activateIm") : t("settings.enterpriseConnectorSettingsPage.setAsTheActiveIdentityProvider", { value0: providerName(t, provider) })} busy={activate.isPending} closeDisabled={activate.isPending} onClose={() => setConfirmActivation(false)} footer={<><Button variant="outline" disabled={activate.isPending} onClick={() => setConfirmActivation(false)}>{t("settings.enterpriseConnectorSettingsPage.cancel")}</Button><Button disabled={activate.isPending} onClick={() => { setConfirmActivation(false); activate.mutate(); }}>{t("settings.enterpriseConnectorSettingsPage.confirmSwitch")}</Button></>}><p className="text-sm leading-7">{t(imOnly(provider) ? "settings.enterpriseConnectorSettingsPage.activateImConfirm" : "settings.enterpriseConnectorSettingsPage.loginAndPersonalDocumentAuthorizationShareTheOrganizationIdentity")}</p></Dialog>}
			</div>}
		</>}
	</section></div></TooltipProvider>;
}

function CapabilityRow({ icon: Icon, id, title, description, extra, checked, disabled, onChange }: { icon: typeof FileText; id: string; title: string; description: string; extra?: ReactNode; checked: boolean; disabled: boolean; onChange: (value: boolean) => void }) {
	const descId = `${id}-description`;
	return <div className="flex items-start gap-3 py-4"><Icon className="mt-0.5 shrink-0 text-muted-foreground" size={17} aria-hidden="true" /><div className="min-w-0 flex-1"><label className="cursor-pointer text-sm font-medium text-foreground" htmlFor={id}>{title}</label><p id={descId} className="mt-1 text-xs leading-5 text-muted-foreground">{description}</p>{extra && <div className="mt-1.5">{extra}</div>}</div><Switch id={id} aria-label={title} aria-describedby={descId} checked={checked} disabled={disabled} onCheckedChange={onChange} /></div>;
}

function CallbackRow({ label, value, copied, onCopy, compact = false }: { label: string; value: string; copied: string; onCopy: (label: string, value: string) => Promise<void>; compact?: boolean }) { const { t } = useI18n();
	return <div className="min-w-0">{!compact && <p className="mb-2 text-xs font-medium text-foreground">{label}</p>}<div className={compact ? "flex min-w-0 items-center gap-2 rounded-lg border border-border bg-surface-subtle px-3 py-2" : "flex min-w-0 items-start gap-2 rounded-lg border border-border bg-surface-subtle p-3"}><code className="min-w-0 flex-1 break-all font-mono text-xs leading-5 text-foreground">{value || t("connectors.webhook.consoleCallbackUnavailable")}</code><Button type="button" variant="ghost" size="icon" aria-label={t("settings.enterpriseConnectorSettingsPage.copy", { value0: label })} disabled={!value} onClick={() => void onCopy(label, value)}>{copied === label ? <Check size={14} /> : <Copy size={14} />}</Button></div></div>;
}

function reconcileSavedDraft(current: EnterpriseProviderConfiguration, saved: EnterpriseProviderConfiguration, submitted: EnterpriseProviderConfiguration) {
	// 服务器返回验证后的字段；仅覆盖提交之后仍未再次编辑的草稿字段。
	const fields = ["region", "appId", "externalTenantId", "loginEnabled", "contentEnabled", "larkCLIEnabled", "messageEnabled", "autoProvision"] as const;
	const changes = Object.fromEntries(fields.filter((field) => current[field] !== submitted[field]).map((field) => [field, current[field]]));
	return { ...saved, ...changes };
}

function validPublicBaseURL(value: string) {
	try {
		const parsed = new URL(value.trim());
		return (parsed.protocol === "https:" || parsed.protocol === "http:") && Boolean(parsed.host) && !parsed.username && !parsed.password && parsed.pathname === "/" && !parsed.search && !parsed.hash;
	} catch {
		return false;
	}
}

function saveErrorCopy(t: Translator, error: unknown) {
	if (!(error instanceof HTTPClientError)) return t("settings.enterpriseConnectorSettingsPage.theServiceIsTemporarilyUnavailableTryAgainLater");
	switch (error.code) {
		case "enterprise_connector.im_app_already_bound": return formatTranslatedError(t, error);
		case "enterprise_connector.revision_conflict": return t("settings.enterpriseConnectorSettingsPage.anotherAdministratorChangedTheConfigurationReloadAndMergeYour");
		case "enterprise_connector.credentials_rejected": return t("settings.enterpriseConnectorSettingsPage.theProviderRejectedTheAppIdOrAppSecret");
		case "enterprise_connector.scope_missing": return t("settings.enterpriseConnectorSettingsPage.credentialsAreValidButTenantTenantReadonlyPermissionIs");
		case "enterprise_connector.provider_unavailable": return t("settings.enterpriseConnectorSettingsPage.theControlPlaneCannotReachTheProviderCredentialsHave");
		case "enterprise_connector.secret_unavailable": return t("settings.enterpriseConnectorSettingsPage.noAppSecretIsAvailableEnterItAndSave");
		default: return error.status === 409 ? t("settings.enterpriseConnectorSettingsPage.anotherAdministratorChangedTheConfigurationReloadAndMergeYour") : t("settings.enterpriseConnectorSettingsPage.checkApplicationCredentialsAndThePublicUrlThenTry");
	}
}

function verifyErrorCopy(t: Translator, error: unknown) {
	if (!(error instanceof HTTPClientError)) return t("catalog.enterpriseTenantVerification.verificationFailedTryAgainLater");
	if (error.code === "enterprise_connector.revision_conflict" || error.status === 409) {
		return t("catalog.enterpriseTenantVerification.anotherAdministratorChangedTheConfigurationRefreshBeforeVerifyingAgain");
	}
	switch (error.code) {
		case "enterprise_connector.credentials_rejected": return t("catalog.enterpriseTenantVerification.credentialsRejectedAppIdOrAppSecretIsIncorrect");
		case "enterprise_connector.scope_missing": return t("catalog.enterpriseTenantVerification.credentialsAreValidButTenantTenantReadonlyPermissionIs");
		case "enterprise_connector.provider_unavailable": return t("catalog.enterpriseTenantVerification.unableToReachTheProviderOrTheProviderReturned");
		case "enterprise_connector.secret_unavailable": return t("catalog.enterpriseTenantVerification.noAppSecretAvailableEnterItBeforeVerifying");
		default: return t("catalog.enterpriseTenantVerification.verificationFailedTryAgainLater");
	}
}

function activationErrorCopy(t: Translator, error: unknown) {
	if (error instanceof HTTPClientError && error.code === "enterprise_connector.identity_rebind_required") return t("settings.enterpriseConnectorSettingsPage.theActiveIdentityProviderStillHasExternalIdentityBindings");
	if (error instanceof HTTPClientError && error.code === "enterprise_connector.revision_conflict") return t("settings.enterpriseConnectorSettingsPage.anotherAdministratorChangedTheOrganizationIdentityPolicyRefreshBefore");
	if (error instanceof HTTPClientError && error.code === "enterprise_connector.provider_unavailable") return t("settings.enterpriseConnectorSettingsPage.saveLoginOrPersonalDocumentAuthorizationConfigurationBeforeSelecting");
	return t("settings.enterpriseConnectorSettingsPage.theIdentityProviderWasNotSwitchedCheckPermissionsAnd");
}
