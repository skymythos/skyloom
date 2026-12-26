import { ChevronUp, CircleHelp, Pencil, RefreshCw, ServerCog, ShieldAlert, Trash2 } from "lucide-react";
import { ModelIcon } from "../../components/model-icon";
import { ModelIconSelect } from "../../components/model-icon-select";
import { PageFormField } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../../components/ui/disclosure";
import { Input } from "../../components/ui/input";
import { SelectControl, type SelectControlOption } from "../../components/ui/select";
import { TableActionButton, TableActions, TableBody, TableCell, TableRow } from "../../components/ui/table";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "../../components/ui/tooltip";
import { useI18n } from "../../components/use-i18n";
import { inferModelCapacitySuggestion } from "../../lib/model-capacity-presets";
import { compatibleModelRuntimes, modelSupportedProtocols } from "../../lib/model-runtimes";
import type { DeveloperAgentCLIProfile, LLMGateway, LLMGatewayDiscoveredModel, ModelIconBrand, ModelProtocol, PlatformAgentModelSelection } from "../../lib/types";
import { LongContextPricing } from "../../pages/llm-gateway-long-context";
import {
  discoveredChanges,
  modelProtocolOptions,
  modelSupportsImageInput,
  positiveCapacity,
  priceFields,
  shortProtocolLabel,
  validPrice,
  type DiscoveryField,
  type GatewayModelDraft,
  type PriceKey,
} from "./gateway-model-helpers";

export function ModelUsageList({ gateway, platformAgentModel, cliProfiles }: { gateway?: LLMGateway; platformAgentModel?: PlatformAgentModelSelection | null; cliProfiles: DeveloperAgentCLIProfile[] }) {
  const { t } = useI18n();
  return (
    <div className="divide-y divide-border border-y border-border" aria-label={t("settings.llmGatewaySettingsPage.modelUsageList")}>
      <article className="py-4"><strong className="text-sm font-semibold">{t("settings.llmGatewaySettingsPage.platformChatAgent")}</strong><p className="mt-1 text-xs text-muted-foreground">{platformAgentModel ? `${platformAgentModel.model} · ${platformAgentModel.gatewayId}` : t("settings.llmGatewaySettingsPage.notConfiguredText")}</p></article>
      {cliProfiles.map((profile) => <article key={profile.cliId} className="py-4"><strong className="text-sm font-semibold">{profile.displayName}</strong><p className="mt-1 text-xs text-muted-foreground">{profile.enabled ? `${profile.model ?? t("settings.model.unselected")} · ${profile.status}` : t("settings.llmGatewaySettingsPage.disabled")}</p></article>)}
      {!gateway && <p className="py-5 text-sm text-muted-foreground">{t("settings.llmGatewaySettingsPage.saveAndEnableAtLeastOneModelBeforeConfiguring")}</p>}
    </div>
  );
}

export function GatewayModelRow({ model, capacityRequired, saved, suggestion, open, disabled, fieldsOnly = false, checkboxRef, onOpenChange, onToggle, onSupportedProtocolToggle, onIconBrandChange, onPreferredRuntimeChange, onContextChange, onMaxOutputChange, onImageInputToggle, onPriceChange, onLongContextClear, onAdoptSuggestion, runtimeProfiles, runtimeLoading, runtimeFailed }: {
  model: GatewayModelDraft;
  capacityRequired: boolean;
  fieldsOnly?: boolean;
  saved: boolean;
  suggestion?: LLMGatewayDiscoveredModel;
  open: boolean;
  disabled: boolean;
  runtimeProfiles: DeveloperAgentCLIProfile[];
  runtimeLoading: boolean;
  runtimeFailed: boolean;
  checkboxRef: (element: HTMLButtonElement | null) => void;
  onOpenChange: (open: boolean) => void;
  onToggle: () => void;
  onSupportedProtocolToggle: (protocol: ModelProtocol) => void;
  onIconBrandChange: (value: ModelIconBrand | undefined) => void;
  onPreferredRuntimeChange: (value: string) => void;
  onContextChange: (value: number | undefined) => void;
  onMaxOutputChange: (value: number | undefined) => void;
  onImageInputToggle: (enabled: boolean) => void;
  onPriceChange: (key: PriceKey, value: string) => void;
  onLongContextClear: () => void;
  onAdoptSuggestion: (field: DiscoveryField) => void;
}) {
  const { locale, t } = useI18n();
  const capabilities = modelSupportedProtocols(model);
  const outputExceedsContext = positiveCapacity(model.contextWindowTokens) && positiveCapacity(model.maxOutputTokens) && model.maxOutputTokens! > model.contextWindowTokens!;
  const suggestionChanges = discoveredChanges(locale, t, model, suggestion);
  const compatibleRuntimes = compatibleModelRuntimes(model, runtimeProfiles);
  const runtimeLabels = compatibleRuntimes.map(profile => profile.displayName);
  const preferredRuntimeUnavailable = Boolean(model.preferredRuntimeId) && !compatibleRuntimes.some((profile) => profile.cliId === model.preferredRuntimeId);
  const preferredRuntimeInvalid = preferredRuntimeUnavailable && !runtimeLoading && !runtimeFailed;
  const preferredRuntimeOptions: SelectControlOption[] = [
    { value: "auto", label: t("modelRuntime.preferredRuntimeAuto") },
    ...compatibleRuntimes.map((profile) => ({ value: profile.cliId, label: profile.displayName })),
    ...(preferredRuntimeUnavailable && model.preferredRuntimeId ? [{ value: model.preferredRuntimeId, label: `${model.preferredRuntimeId} · ${t("modelRuntime.preferredRuntimeIncompatible")}`, disabled: preferredRuntimeInvalid }] : []),
  ];
  const preferredRuntimeField = (
    <PageFormField className="w-44" label={t("modelRuntime.preferredRuntime")} hint={t("modelRuntime.preferredRuntimeHelp")}>
      <SelectControl ariaLabel={t("modelRuntime.preferredRuntimeForModel", { value0: model.modelId })} value={model.preferredRuntimeId || "auto"} placeholder={t("modelRuntime.preferredRuntimeAuto")} options={preferredRuntimeOptions} disabled={disabled || runtimeLoading || runtimeFailed} onChange={(value) => onPreferredRuntimeChange(value === "auto" ? "" : value)} />
      {preferredRuntimeInvalid && <p role="alert" className="text-xs text-destructive">{t("modelRuntime.preferredRuntimeIncompatible")}</p>}
    </PageFormField>
  );
  const suggestedCapacity = inferModelCapacitySuggestion(model.modelId);
  const fields = (
    <DisclosureContent className="py-3" data-slot="gateway-model-fields">
      {suggestionChanges.length > 0 && (
        <DisclosureRoot>
          <div className="mb-3 rounded-xl border border-border bg-surface-subtle px-3 py-2">
            <DisclosureTrigger asChild>
              <Button type="button" variant="ghost" size="sm" className="w-full justify-between">
                <span><RefreshCw size={13} />{t("settings.llmGatewaySettingsPage.catalogSuggestionsText")}{suggestionChanges.length} {t("settings.llmGatewaySettingsPage.differences")}</span>
                <ChevronUp size={14} />
              </Button>
            </DisclosureTrigger>
            <DisclosureContent className="pt-2">
              <div className="divide-y divide-border">
                {suggestionChanges.map((change) => (
                  <div key={change.field} className="flex flex-row items-center justify-between gap-2 py-2 text-xs">
                    <div>
                      <strong className="font-medium">{change.label}</strong>
                      <span className="ml-2 text-muted-foreground">{t("catalog.sentences.llm_gateway_settings_page.current43", { value0: change.current, value1: change.suggested })}</span>
                    </div>
                    <Button type="button" size="sm" variant="outline" onClick={() => onAdoptSuggestion(change.field)}>{t("settings.llmGatewaySettingsPage.acceptSuggestion")}</Button>
                  </div>
                ))}
              </div>
            </DisclosureContent>
          </div>
        </DisclosureRoot>
      )}
      <div className="grid min-w-0 max-w-5xl gap-4">
        <PageFormField className="w-36" label={t("settings.modelSettings.modelIcon")}>
          <ModelIconSelect modelId={model.modelId} value={model.iconBrand} disabled={disabled} onChange={onIconBrandChange} />
        </PageFormField>
        {preferredRuntimeField}
        <PageFormField label={t("settings.llmGatewaySettingsPage.inputModalities")} hint={t("settings.llmGatewaySettingsPage.supportsImageInputHint")}>
          <label className="flex w-fit items-center gap-2 text-xs text-foreground">
            <Checkbox aria-label={t("settings.llmGatewaySettingsPage.modelSupportsImageInput", { value0: model.modelId })} checked={modelSupportsImageInput(model)} disabled={disabled} onCheckedChange={(checked) => onImageInputToggle(checked === true)} />
            <span>{t("settings.llmGatewaySettingsPage.supportsImageInput")}</span>
          </label>
        </PageFormField>
        <div className="grid gap-2">
          <div className="flex flex-wrap items-start gap-3">
            <label className="grid w-36 gap-1 text-xs">
              <span>{t("settings.llmGatewaySettingsPage.contextTokens")}</span>
              <Input type="number" min={1} step={1} aria-label={t("settings.llmGatewaySettingsPage.modelContextCapacity", { value0: model.modelId })} aria-invalid={capacityRequired && !positiveCapacity(model.contextWindowTokens)} aria-describedby={capacityRequired && !positiveCapacity(model.contextWindowTokens) ? `${model.clientKey}-context-error` : undefined} value={model.contextWindowTokens ?? ""} disabled={disabled} onChange={(event) => onContextChange(event.target.value === "" ? undefined : Number(event.target.value))} />
              {capacityRequired && !positiveCapacity(model.contextWindowTokens) && <span id={`${model.clientKey}-context-error`} className="text-destructive">{t("settings.llmGatewaySettingsPage.contextTokens")} · {t("modelRuntime.capacityRequired")}</span>}
            </label>
            <label className="grid w-36 gap-1 text-xs">
              <span>{t("settings.llmGatewaySettingsPage.maximumOutputTokens")}</span>
              <Input type="number" min={1} step={1} aria-label={t("settings.llmGatewaySettingsPage.modelMaximumOutputCapacity", { value0: model.modelId })} aria-invalid={outputExceedsContext || (capacityRequired && !positiveCapacity(model.maxOutputTokens))} aria-describedby={outputExceedsContext || (capacityRequired && !positiveCapacity(model.maxOutputTokens)) ? `${model.clientKey}-output-error` : undefined} value={model.maxOutputTokens ?? ""} disabled={disabled} onChange={(event) => onMaxOutputChange(event.target.value === "" ? undefined : Number(event.target.value))} />
              {(outputExceedsContext || (capacityRequired && !positiveCapacity(model.maxOutputTokens))) && <span id={`${model.clientKey}-output-error`} className="text-destructive">{outputExceedsContext ? t("modelRuntime.outputExceedsContext") : t("modelRuntime.capacityRequired")}</span>}
            </label>
          </div>
          <div className="flex flex-wrap items-center gap-1.5 text-2xs text-muted-foreground">
            <span>{t("settings.llmGatewaySettingsPage.capacityPresetsLabel")}</span>
            {suggestedCapacity && (
              <Button key="recommended" type="button" size="xs" variant="secondary" disabled={disabled} onClick={() => { onContextChange(suggestedCapacity.contextWindowTokens); onMaxOutputChange(suggestedCapacity.maxOutputTokens); }}>
                {t("settings.llmGatewaySettingsPage.recommendedCapacityPreset", { value0: suggestedCapacity.label })}
              </Button>
            )}
            {([["64K / 8K", 65536, 8192], ["128K / 16K", 128000, 16384], ["200K / 32K", 200000, 32768]] as const).map(([label, ctxTokens, outTokens]) => (
              <Button key={label} type="button" size="xs" variant="outline" disabled={disabled} onClick={() => { onContextChange(ctxTokens); onMaxOutputChange(outTokens); }}>{label}</Button>
            ))}
          </div>
          {(model.contextWindowTokens === undefined || model.maxOutputTokens === undefined) && (
            <p className="text-xs text-muted-foreground">{t("settings.llmGatewaySettingsPage.capacityMissingGatewayMetaHint")}</p>
          )}
        </div>
        <fieldset className="min-w-0 max-w-full" aria-label={t("settings.llmGatewaySettingsPage.modelTokenPricing", { value0: model.modelId })} disabled={disabled}>
          <legend className="mb-2 text-xs font-medium text-foreground">{t("settings.llmGatewaySettingsPage.tokenPricingOptionalLegend")}</legend>
          <div className="flex min-w-0 flex-wrap items-start gap-3">
            {priceFields(t).map(({ key, label }) => (
              <label key={key} className="grid w-24 min-w-0 gap-1 text-xs">
                <span>{label}</span>
                <Input inputMode="decimal" aria-label={t("settings.llmGatewaySettingsPage.modelPrice", { value0: model.modelId, value1: label })} aria-describedby={`${model.clientKey}-price-help${validPrice(model.priceInputs[key]) ? "" : ` ${model.clientKey}-${key}-error`}`} aria-invalid={!validPrice(model.priceInputs[key])} placeholder={t("settings.llmGatewaySettingsPage.notPriced")} value={model.priceInputs[key]} disabled={disabled} onChange={(event) => onPriceChange(key, event.target.value)} />
                {!validPrice(model.priceInputs[key]) && <span id={`${model.clientKey}-${key}-error`} role="alert" className="text-destructive">{t("settings.llmGatewaySettingsPage.enterAValidPriceFrom0To1000")}</span>}
              </label>
            ))}
          </div>
          <p id={`${model.clientKey}-price-help`} className="mt-2 flex max-w-lg flex-wrap items-center gap-x-2 gap-y-1 text-xs leading-5 text-muted-foreground"><span>{t("settings.llmGatewaySettingsPage.tokenPricingUsdMillionTokens")}</span><span>{t("settings.llmGatewaySettingsPage.usedForCostEstimatesBlankOr0MeansNot")}</span><InlineHelp label={t("settings.llmGatewaySettingsPage.pricingConfigurationHelp")} help={t("settings.llmGatewaySettingsPage.catalogPricingRules")} /></p>
          <LongContextPricing locale={locale} t={t} modelId={model.modelId} prices={model.longContext} disabled={disabled} onClear={onLongContextClear} />
        </fieldset>
      </div>
    </DisclosureContent>
  );
  if (fieldsOnly) {
    return (
      <DisclosureRoot open={open}>
        <fieldset disabled={disabled} className="mb-3 flex flex-wrap gap-3" aria-label={t("settings.llmGatewaySettingsPage.modelSupportedProtocols", { value0: model.modelId })}>
          <legend className="mb-2 text-xs font-medium">{t("settings.llmGatewaySettingsPage.supportedProtocols")}</legend>
          {modelProtocolOptions.map(option => <label key={option.value} className="flex items-center gap-2 text-xs"><Checkbox aria-label={t("settings.llmGatewaySettingsPage.modelSupports", { value0: model.modelId, value1: option.label })} checked={capabilities.includes(option.value)} onCheckedChange={() => onSupportedProtocolToggle(option.value)} />{option.label}</label>)}
        </fieldset>
        {capabilities.length === 0 && <p role="alert" className="text-xs text-destructive">{t("modelRuntime.protocolsRequired")}</p>}
        <p className="text-xs text-muted-foreground">{t("modelRuntime.availableCLIs")}: {runtimeLoading ? t("modelRuntime.loading") : runtimeFailed ? t("modelRuntime.failed") : runtimeLabels.join("、") || t("modelRuntime.noneAvailable")}</p>
        {fields}
        {(model.contextWindowTokens === undefined || model.maxOutputTokens === undefined) && <p className="text-xs text-muted-foreground">{t("onboarding.gateway.unknownCapacity")}</p>}
      </DisclosureRoot>
    );
  }
  return (
    <DisclosureRoot open={open} onOpenChange={onOpenChange} disabled={disabled} asChild>
      <TableBody data-slot="gateway-model-row">
        <TableRow aria-label={t("settings.llmGatewaySettingsPage.modelConfigurationText", { value0: model.modelId })}>
          <TableCell className="max-w-72 break-all whitespace-normal text-xs"><span className="flex min-w-0 items-center gap-2"><ModelIcon modelId={model.modelId} iconBrand={model.iconBrand} /><span><span className="font-mono font-medium">{model.modelId}</span>{!saved && <span className="ml-2 whitespace-nowrap text-muted-foreground">{t("settings.llmGatewaySettingsPage.unsaved")}</span>}</span></span></TableCell>
          <TableCell className="whitespace-normal">
            <fieldset className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2" aria-label={t("settings.llmGatewaySettingsPage.modelSupportedProtocols", { value0: model.modelId })} disabled={disabled}>
              <legend className="sr-only">{t("settings.llmGatewaySettingsPage.supportedProtocols")}</legend>
              {modelProtocolOptions.map((option) => (
                <label className="flex items-center gap-1.5 whitespace-nowrap text-xs" key={option.value}>
                  <Checkbox aria-label={t("settings.llmGatewaySettingsPage.modelSupports", { value0: model.modelId, value1: option.label })} checked={capabilities.includes(option.value)} disabled={disabled} onCheckedChange={() => onSupportedProtocolToggle(option.value)} />
                  <span>{shortProtocolLabel[option.value]}</span>
                </label>
              ))}
            </fieldset>
            {capabilities.length === 0 && <p role="alert" className="mt-2 text-xs text-destructive">{t("modelRuntime.protocolsRequired")}</p>}
          </TableCell>
          <TableCell className="text-xs"><TooltipProvider delayDuration={250}><Tooltip><TooltipTrigger asChild><span tabIndex={0} className="inline-flex cursor-help rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring">{runtimeLoading ? t("modelRuntime.loading") : runtimeFailed ? t("modelRuntime.failed") : runtimeLabels.join("、") || t("modelRuntime.noneAvailable")}</span></TooltipTrigger><TooltipContent className="max-w-80 text-xs leading-5"><p>{t("modelRuntime.matchingRules")}</p>{(!positiveCapacity(model.contextWindowTokens) || !positiveCapacity(model.maxOutputTokens)) && runtimeProfiles.some((profile) => profile.cliId === "pi") && <p className="mt-2">{t("modelRuntime.piCapacity")}</p>}</TooltipContent></Tooltip></TooltipProvider></TableCell>
          <TableCell className="text-right"><TableActions><DisclosureTrigger asChild><TableActionButton ref={checkboxRef} aria-label={t("settings.llmGatewaySettingsPage.editModel", { value0: model.modelId })} disabled={disabled}>{open ? <ChevronUp aria-hidden="true" /> : <Pencil aria-hidden="true" />}{t("settings.modelSettings.configure")}{!open && capacityRequired && (!positiveCapacity(model.contextWindowTokens) || !positiveCapacity(model.maxOutputTokens)) && <span className="ml-1 text-destructive">· {t("settings.llmGatewaySettingsPage.capacityMissingInline")}</span>}</TableActionButton></DisclosureTrigger><TableActionButton variant="destructive-ghost" aria-label={t("settings.llmGatewaySettingsPage.removeModel", { value0: model.modelId })} disabled={disabled} onClick={onToggle}><Trash2 aria-hidden="true" />{t("workflow.detail.delete")}</TableActionButton></TableActions></TableCell>
        </TableRow>
        <TableRow hidden={!open}><TableCell colSpan={4} className="min-w-0 whitespace-normal">{fields}</TableCell></TableRow>
      </TableBody>
    </DisclosureRoot>
  );
}

export function SettingsLoading() { const { t } = useI18n(); return <div className="flex items-center gap-2 py-8 text-sm text-muted-foreground" data-slot="loading"><ServerCog size={19} /><span>{t("settings.llmGatewaySettingsPage.verifyingAdministratorIdentity")}</span></div>; }
export function Notice({ children }: { children: string }) { return <div className="flex items-center gap-2 rounded-xl border border-border bg-muted p-3 text-sm text-foreground" data-slot="notice"><ShieldAlert size={16} /><span>{children}</span></div>; }
export function AccessDenied() { const { t } = useI18n(); return <div className="flex gap-3 rounded-xl border border-border bg-muted p-4 text-sm text-foreground" data-slot="access-denied"><ShieldAlert size={19} /><div><strong className="block font-semibold">{t("settings.llmGatewaySettingsPage.administratorPermissionRequired")}</strong><span className="mt-1 block text-xs text-foreground">{t("settings.llmGatewaySettingsPage.onlyPlatformAdministratorsCanViewOrEditLlmGateway")}</span></div></div>; }
export function InlineHelp({ label, help }: { label: string; help: string }) { return <TooltipProvider delayDuration={250}><Tooltip><TooltipTrigger asChild><Button type="button" variant="ghost" size="icon" className="size-6 min-h-6 shrink-0 text-muted-foreground" aria-label={label}><CircleHelp size={13} /></Button></TooltipTrigger><TooltipContent className="max-w-72 text-xs leading-5">{help}</TooltipContent></Tooltip></TooltipProvider>; }
