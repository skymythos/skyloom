import { configureDeveloperAgentCLIProfile, discoverLLMGatewayModels } from "../../lib/http-api";
import { LocalizedError, formatTranslatedError } from "../../lib/i18n-errors";
import type { Translator } from "../../lib/i18n";
import { modelSupportedProtocols } from "../../lib/model-runtimes";
import type {
  DeveloperAgentCLIProfile,
  GatewayModel,
  LLMLongContextPrices,
  LLMGateway,
  LLMGatewayDiscoveredModel,
  LLMTokenPrices,
  ModelInputModality,
  ModelProtocol,
  PlatformAgentModelSelection,
} from "../../lib/types";
import type { SelectControlOption } from "../../components/ui/select";
import { gatewayCatalogChoice, gatewayCatalogSources, type ExternalGatewaySource, type GatewaySource } from "../../pages/llm-gateway-source-picker";
import { longContextSummary, sameLongContext } from "../../pages/llm-gateway-long-context";

export const priceFields = (t: Translator) => ([
  { key: "inputUsdPerMillion", label: t("settings.llmGatewaySettingsPage.input") },
  { key: "outputUsdPerMillion", label: t("settings.llmGatewaySettingsPage.output") },
  { key: "reasoningUsdPerMillion", label: t("settings.llmGatewaySettingsPage.reasoning") },
  { key: "cacheReadUsdPerMillion", label: t("settings.llmGatewaySettingsPage.cacheReads") },
  { key: "cacheWriteUsdPerMillion", label: t("settings.llmGatewaySettingsPage.cacheWrites") },
] as const);

export type PriceKey = Exclude<keyof LLMTokenPrices, "longContext">;
export type GatewayModelDraft = GatewayModel & {
  clientKey: string;
  priceInputs: Record<PriceKey, string>;
  editedPrices: Partial<Record<PriceKey, boolean>>;
  longContext?: LLMLongContextPrices;
  reimported?: boolean;
};

export type GatewayDraft = Pick<LLMGateway, "id" | "name" | "baseUrl" | "revision" | "enabled" | "catalogType"> & { models: GatewayModelDraft[] };
export type ModelDiscoveryState = { status: "idle" | "loading" | "success" | "needs-url" | "needs-key" } | { status: "error"; error: unknown };
export type ModelDiscoveryRequest = { input: Parameters<typeof discoverLLMGatewayModels>[0]; isCurrent: () => boolean };
export type GatewayConnectionKind = ExternalGatewaySource;
export type OnboardingConnectionKind = GatewaySource;
export type DiscoveryField = "supportedProtocols" | "inputModalities" | "contextWindowTokens" | "maxOutputTokens" | "longContext" | PriceKey;
export type DiscoveryChange = { field: DiscoveryField; label: string; current: string; suggested: string };
export type CLIProfileDraft = { profile: DeveloperAgentCLIProfile; modelKey: string; enabled: boolean };
export type CLIProfileSaveInput = Parameters<typeof configureDeveloperAgentCLIProfile>[0];
export type CLIProfileSaveBatch = { inputs: CLIProfileSaveInput[]; guard: () => void };

export const modelProtocolOptions: { value: ModelProtocol; label: string }[] = [
  { value: "openai-responses", label: "OpenAI Responses" },
  { value: "openai-chat-completions", label: "OpenAI Chat Completions" },
  { value: "anthropic-messages", label: "Anthropic Messages" },
];

export const shortProtocolLabel: Record<ModelProtocol, string> = {
  "anthropic-messages": "Messages",
  "openai-responses": "Responses",
  "openai-chat-completions": "Chat Completions",
};

export const APIGO_BASE_URL = "https://api.apigo.ai";
export const connectionDefaults: Record<GatewayConnectionKind, string> = {
  apigo: APIGO_BASE_URL,
  openrouter: "https://openrouter.ai/api/v1",
  llmgateway: "https://api.llmgateway.io/v1",
  "new-api": "https://",
  "one-api": "https://",
  custom: "https://",
};
export const connectionKindsWithBuiltin: GatewaySource[] = ["builtin", ...gatewayCatalogSources];

let nextModelClientKey = 0;

export const validPrice = (value: string) =>
  value.trim() === "" || (/^(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$/i.test(value.trim()) && Number.isFinite(Number(value)) && Number(value) >= 0 && Number(value) <= 1_000_000);

export const pricesFromDraft = (t: Translator, model: GatewayModelDraft): LLMTokenPrices => {
  const pricing: LLMTokenPrices = { ...model.pricing, ...(model.longContext ? { longContext: model.longContext } : {}) };
  if (!model.longContext) delete pricing.longContext;
  for (const { key } of priceFields(t)) {
    if (!model.editedPrices[key]) continue;
    const value = model.priceInputs[key].trim();
    if (value === "") delete pricing[key];
    else pricing[key] = Number(value);
  }
  return pricing;
};

export const modelDraft = (t: Translator, model: GatewayModel): GatewayModelDraft => ({
  ...model,
  supportedProtocols: modelSupportedProtocols(model),
  clientKey: `gateway-model-${++nextModelClientKey}`,
  editedPrices: {},
  longContext: model.pricing?.longContext,
  priceInputs: Object.fromEntries(priceFields(t).map(({ key }) => [key, model.pricing?.[key]?.toString() ?? ""])) as Record<PriceKey, string>,
});

export const newModelDraft = (t: Translator, discovered: LLMGatewayDiscoveredModel): GatewayModelDraft => {
  const supportedProtocols = normalizeDiscoveredProtocols(discovered.supportedProtocols);
  const inputModalities = normalizeInputModalities(discovered.inputModalities);
  return {
    ...modelDraft(t, {
      logicalName: "",
      providerId: "openai",
      modelId: discovered.modelId,
      supportedProtocols,
      contextWindowTokens: discovered.contextWindowTokens,
      maxOutputTokens: discovered.maxOutputTokens,
      ...(inputModalities ? { inputModalities } : {}),
      pricing: discovered.pricing ?? {},
    }),
  };
};

export const sameGatewayURL = (left: string, right: string) => left.trim().replace(/\/+$/, "") === right.trim().replace(/\/+$/, "");
export const connectionKindForURL = (url: string): GatewayConnectionKind => sameGatewayURL(url, APIGO_BASE_URL) ? "apigo" : "custom";
export const connectionKindForGateway = (gateway: Pick<LLMGateway, "baseUrl" | "catalogType">): GatewayConnectionKind =>
  gatewayCatalogChoice(gateway.catalogType) ?? connectionKindForURL(gateway.baseUrl);
export const gatewayForConnection = (values: LLMGateway[] | undefined, kind: OnboardingConnectionKind, managedId?: string, preferred?: LLMGateway) => {
  const matches = (value: LLMGateway) => kind === "builtin" ? value.id === managedId : value.id !== managedId && connectionKindForGateway(value) === kind;
  return preferred && matches(preferred) ? preferred : values?.find(matches);
};
export const blankGateway = (): GatewayDraft => ({ id: "platform", name: "LLM Gateway", baseUrl: APIGO_BASE_URL, models: [], revision: 0 });

export function modelOptionsWithSelection(t: Translator, options: SelectControlOption[], selected: string, gateways: LLMGateway[]): SelectControlOption[] {
  if (!selected || options.some(value => value.value === selected)) return options;
  const gateway = gateways.find(value => value.models.some(model => `${value.id}:${model.logicalName}` === selected));
  const model = gateway?.models.find(value => `${gateway.id}:${value.logicalName}` === selected);
  const name = gateway && model ? `${model.logicalName} · ${gateway.name}` : selected;
  return [{ value: selected, label: t("settings.maas.unavailableModel", { name }), disabled: true }, ...options];
}

export function discoveredChanges(locale: string, t: Translator, model: GatewayModelDraft, suggestion: LLMGatewayDiscoveredModel | undefined): DiscoveryChange[] {
  if (!suggestion || model.baseUrl) return [];
  const changes: DiscoveryChange[] = [];
  const protocols = normalizeDiscoveredProtocols(suggestion.supportedProtocols);
  if (protocols && protocolSummary(t, protocols) !== protocolSummary(t, modelSupportedProtocols(model))) {
    changes.push({ field: "supportedProtocols", label: t("settings.llmGatewaySettingsPage.supportedProtocols"), current: protocolSummary(t, modelSupportedProtocols(model)), suggested: protocolSummary(t, protocols) });
  }
  if (suggestion.inputModalities !== undefined && Boolean(suggestion.inputModalities.includes("image")) !== modelSupportsImageInput(model)) {
    changes.push({ field: "inputModalities", label: t("settings.llmGatewaySettingsPage.inputModalities"), current: displayInputModalities(t, model.inputModalities), suggested: displayInputModalities(t, suggestion.inputModalities) });
  }
  if (suggestion.contextWindowTokens !== undefined && suggestion.contextWindowTokens !== model.contextWindowTokens) {
    changes.push({ field: "contextWindowTokens", label: t("settings.llmGatewaySettingsPage.context"), current: displayCapacity(locale, t, model.contextWindowTokens), suggested: displayCapacity(locale, t, suggestion.contextWindowTokens) });
  }
  if (suggestion.maxOutputTokens !== undefined && suggestion.maxOutputTokens !== model.maxOutputTokens) {
    changes.push({ field: "maxOutputTokens", label: t("settings.llmGatewaySettingsPage.maximumOutput"), current: displayCapacity(locale, t, model.maxOutputTokens), suggested: displayCapacity(locale, t, suggestion.maxOutputTokens) });
  }
  for (const { key, label } of priceFields(t)) {
    const value = suggestion.pricing?.[key];
    if (value === undefined || !validPrice(String(value)) || model.priceInputs[key] === String(value)) continue;
    changes.push({ field: key, label: t("settings.llmGatewaySettingsPage.price", { value0: label }), current: model.priceInputs[key] || t("settings.llmGatewaySettingsPage.notPriced"), suggested: String(value) });
  }
  const longContext = suggestion.pricing?.longContext;
  if (longContext && !sameLongContext(longContext, model.longContext)) {
    changes.push({ field: "longContext", label: t("settings.llmGatewaySettingsPage.longContextPricing"), current: longContextSummary(locale, t, model.longContext), suggested: longContextSummary(locale, t, longContext) });
  }
  return changes;
}

export function adoptDiscoveredField(model: GatewayModelDraft, suggestion: LLMGatewayDiscoveredModel | undefined, field: DiscoveryField): GatewayModelDraft {
  if (!suggestion || model.baseUrl) return model;
  const protocols = normalizeDiscoveredProtocols(suggestion.supportedProtocols);
  if (field === "supportedProtocols") return protocols === undefined ? model : { ...model, supportedProtocols: protocols };
  if (field === "inputModalities") return suggestion.inputModalities === undefined ? model : { ...model, inputModalities: normalizeInputModalities(suggestion.inputModalities) ?? ["text"] };
  if (field === "contextWindowTokens" || field === "maxOutputTokens") return suggestion[field] === undefined ? model : { ...model, [field]: suggestion[field] };
  if (field === "longContext") return suggestion.pricing?.longContext ? { ...model, longContext: suggestion.pricing.longContext } : model;
  const price = suggestion.pricing?.[field];
  return price === undefined || !validPrice(String(price)) ? model : { ...model, priceInputs: { ...model.priceInputs, [field]: String(price) }, editedPrices: { ...model.editedPrices, [field]: true } };
}

export function protocolSummary(t: Translator, protocols: ModelProtocol[]): string {
  return protocols.length ? protocols.map((protocol) => shortProtocolLabel[protocol]).join("、") : t("settings.llmGatewaySettingsPage.notConfigured");
}
export function displayCapacity(locale: string, t: Translator, value: number | undefined): string {
  return value === undefined ? t("settings.llmGatewaySettingsPage.unknown") : value.toLocaleString(locale);
}
export function cliProfileModelKey(profile: DeveloperAgentCLIProfile | undefined): string {
  return profile?.gatewayId && profile.model ? `${profile.gatewayId}:${profile.model}` : "";
}
export function cliProfileDraft(profile: DeveloperAgentCLIProfile): CLIProfileDraft {
  return { profile, modelKey: cliProfileModelKey(profile), enabled: profile.enabled };
}
export function cliProfileDraftDirty(draft: CLIProfileDraft): boolean {
  return draft.modelKey !== cliProfileModelKey(draft.profile) || draft.enabled !== draft.profile.enabled;
}
export function refreshCLIProfileDrafts(current: Record<string, CLIProfileDraft>, profiles: DeveloperAgentCLIProfile[]): Record<string, CLIProfileDraft> {
  const next = Object.fromEntries(profiles.map((profile) => {
    const existing = current[profile.cliId];
    const keep = existing && (cliProfileDraftDirty(existing) || existing.profile.revision > profile.revision);
    return [profile.cliId, keep ? existing : cliProfileDraft(profile)];
  }));
  for (const [cliId, draft] of Object.entries(current)) if (cliProfileDraftDirty(draft)) next[cliId] = draft;
  return next;
}
export function prepareCLIProfileSave(drafts: Record<string, CLIProfileDraft>, gateways: LLMGateway[]): { inputs: CLIProfileSaveInput[]; errors: Record<string, unknown> } {
  const inputs: CLIProfileSaveInput[] = [];
  const errors: Record<string, unknown> = {};
  for (const { profile, modelKey, enabled } of Object.values(drafts).filter(cliProfileDraftDirty)) {
    const input: CLIProfileSaveInput = { cliId: profile.cliId, enabled, expectedRevision: profile.revision };
    if (enabled) {
      const gateway = gateways.find((value) => value.enabled !== false && value.models.some((model) => `${value.id}:${model.logicalName}` === modelKey && modelSupportedProtocols(model).some((protocol) => profile.supportedProtocols.includes(protocol))));
      const model = gateway?.models.find((value) => `${gateway.id}:${value.logicalName}` === modelKey);
      if (!gateway || !model) {
        errors[profile.cliId] = new LocalizedError("settings.llmGatewaySettingsPage.selectAModelCompatibleWithTheAdapter");
        continue;
      }
      input.gatewayId = gateway.id;
      input.model = model.logicalName;
    }
    inputs.push(input);
  }
  return { inputs, errors };
}
export function sameGatewayDraft(left: GatewayDraft, right: GatewayDraft): boolean {
  const comparable = (value: GatewayDraft) => ({
    id: value.id, name: value.name, baseUrl: value.baseUrl, catalogType: value.catalogType, revision: value.revision,
    models: value.models.map((model) => ({ logicalName: model.logicalName, providerId: model.providerId, modelId: model.modelId, iconBrand: model.iconBrand ?? "", preferredRuntimeId: model.preferredRuntimeId ?? "", supportedProtocols: model.supportedProtocols ?? [], inputModalities: normalizeInputModalities(model.inputModalities) ?? [], baseUrl: model.baseUrl, embeddingDimension: model.embeddingDimension, contextWindowTokens: model.contextWindowTokens, maxOutputTokens: model.maxOutputTokens, prices: model.priceInputs, longContext: model.longContext ?? null })),
  });
  return JSON.stringify(comparable(left)) === JSON.stringify(comparable(right));
}
export function modelUsageLabels(t: Translator, gateway: LLMGateway | undefined, model: Pick<GatewayModelDraft, "logicalName">, platformAgentModel: PlatformAgentModelSelection | null | undefined, profiles: DeveloperAgentCLIProfile[]): string[] {
  if (!gateway || !model.logicalName) return [];
  const usages: string[] = [];
  if (platformAgentModel?.gatewayId === gateway.id && platformAgentModel.model === model.logicalName) usages.push(t("settings.llmGatewaySettingsPage.platformChatAgent"));
  for (const profile of profiles) if (profile.revision > 0 && profile.enabled && profile.gatewayId === gateway.id && profile.model === model.logicalName) usages.push(profile.displayName);
  return usages;
}
export function toDraft(t: Translator, gateway: LLMGateway): GatewayDraft {
  return { id: gateway.id, name: gateway.name, baseUrl: gateway.baseUrl, catalogType: gateway.catalogType, enabled: gateway.enabled, models: gateway.models.map(modelDraft.bind(null, t)), revision: gateway.revision };
}
export function compatibilityModels(t: Translator, models: GatewayModelDraft[]): GatewayModel[] {
  const used = new Set<string>();
  return models.map((model) => {
    if (!modelSupportedProtocols(model).length) throw new LocalizedError("modelRuntime.protocolsRequired");
    const logicalName = model.logicalName || uniqueLogicalName(model.modelId, used);
    used.add(logicalName);
    return {
      metadata: model.metadata, logicalName, providerId: model.providerId, modelId: model.modelId.trim(), iconBrand: model.iconBrand,
      preferredRuntimeId: model.preferredRuntimeId || undefined, supportedProtocols: modelSupportedProtocols(model),
      ...(normalizeInputModalities(model.inputModalities) ? { inputModalities: normalizeInputModalities(model.inputModalities) } : {}),
      baseUrl: model.baseUrl, embeddingDimension: model.embeddingDimension, contextWindowTokens: model.contextWindowTokens, maxOutputTokens: model.maxOutputTokens, pricing: pricesFromDraft(t, model),
    };
  });
}
export function normalizeInputModalities(modalities?: ModelInputModality[]): ModelInputModality[] | undefined {
  return modalities?.length ? (modalities.includes("image") ? ["text", "image"] : ["text"]) : undefined;
}
export function modelSupportsImageInput(model: Pick<GatewayModel, "inputModalities">): boolean { return Boolean(model.inputModalities?.includes("image")); }
export function displayInputModalities(t: Translator, modalities?: ModelInputModality[]): string {
  return modalities?.includes("image") ? t("settings.llmGatewaySettingsPage.inputModalityTextAndImage") : t("settings.llmGatewaySettingsPage.inputModalityTextOnly");
}
export function normalizeDiscoveredProtocols(protocols: ModelProtocol[] | undefined): ModelProtocol[] | undefined {
  return protocols === undefined ? undefined : [...new Set(protocols.filter((protocol): protocol is ModelProtocol => modelProtocolOptions.some((option) => option.value === protocol)))];
}
export function uniqueDiscoveredModels(models: LLMGatewayDiscoveredModel[]): LLMGatewayDiscoveredModel[] {
  const discovered = new Map<string, LLMGatewayDiscoveredModel>();
  for (const model of models) if (model.modelId.trim()) discovered.set(model.modelId, model);
  return [...discovered.values()];
}
export function modelAgentSupportedProtocols(model: Pick<GatewayModel, "protocol" | "supportedProtocols">): ModelProtocol[] {
  return modelSupportedProtocols(model).filter((protocol) => modelProtocolOptions.some((option) => option.value === protocol));
}
export function protocolsForModels(models: GatewayModel[]): ModelProtocol[] { return [...new Set(models.flatMap(modelSupportedProtocols))]; }
export function uniqueLogicalName(modelID: string, used: Set<string>) {
  let base = modelID.trim().toLowerCase().replace(/[^a-z0-9._-]+/g, "-").replace(/^[^a-z]+/, "").slice(0, 63).replace(/[-_.]+$/, "");
  if (!base) base = "model";
  let value = base;
  for (let suffix = 2; used.has(value); suffix++) value = `${base.slice(0, 63 - String(suffix).length - 1)}-${suffix}`;
  return value;
}
export function positiveCapacity(value: number | undefined) { return value !== undefined && Number.isSafeInteger(value) && value > 0; }
export function validTokenCapacity(value: number | undefined) { return value === undefined || (Number.isSafeInteger(value) && value > 0); }
export function isHTTPURL(value: string) { try { const url = new URL(value); return (url.protocol === "http:" || url.protocol === "https:") && !url.username && !url.password && !url.search && !url.hash; } catch { return false; } }
export function discoveryError(t: Translator, error: unknown) { return formatTranslatedError(t, error, "settings.llmGatewaySettingsPage.queryFailedUnableToLoadTheGatewayModelCatalog"); }
export class GatewayCredentialSaveError extends LocalizedError { constructor(cause: unknown) { super("settings.llmGatewaySettingsPage.gatewayUrlAndModelsWereSavedButSavingThe", {}, { cause }); } }
export function gatewaySaveError(t: Translator, error: unknown) { return formatTranslatedError(t, error, "settings.llmGatewaySettingsPage.savingFailedTryAgainLater"); }

export function modelRequiresCapacity(model: GatewayModelDraft, loadedGateway: GatewayDraft | null, connectionAddressChanged: boolean): boolean {
  const saved = loadedGateway?.models.find(item => item.modelId === model.modelId);
  if (!saved || model.reimported || connectionAddressChanged) return true;
  return JSON.stringify([model.providerId, model.modelId, model.baseUrl, model.preferredRuntimeId, model.supportedProtocols, model.contextWindowTokens, model.maxOutputTokens]) !== JSON.stringify([saved.providerId, saved.modelId, saved.baseUrl, saved.preferredRuntimeId, saved.supportedProtocols, saved.contextWindowTokens, saved.maxOutputTokens]);
}

export function isGatewayDraftValid(t: Translator, draft: GatewayDraft, selectedIDs: string[], allowEmptyModels: boolean, validModelID: (id: string) => boolean, invalidPreferredRuntime: (model: GatewayModelDraft) => boolean, requiresCapacity: (model: GatewayModelDraft) => boolean): boolean {
  return isHTTPURL(draft.baseUrl.trim())
    && (allowEmptyModels || selectedIDs.length > 0)
    && selectedIDs.every(validModelID)
    && draft.models.every((model) =>
      modelSupportedProtocols(model).length > 0
      && modelSupportedProtocols(model).every(protocol => modelProtocolOptions.some(option => option.value === protocol))
      && !invalidPreferredRuntime(model)
      && validTokenCapacity(model.contextWindowTokens)
      && validTokenCapacity(model.maxOutputTokens)
      && (!positiveCapacity(model.contextWindowTokens) || !positiveCapacity(model.maxOutputTokens) || model.maxOutputTokens! <= model.contextWindowTokens!)
      && (!requiresCapacity(model) || (model.contextWindowTokens !== undefined && model.maxOutputTokens !== undefined))
      && priceFields(t).every(({ key }) => validPrice(model.priceInputs[key])))
    && new Set(selectedIDs).size === selectedIDs.length;
}
