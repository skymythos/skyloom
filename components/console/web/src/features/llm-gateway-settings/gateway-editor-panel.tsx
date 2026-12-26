import type { Dispatch, RefObject, SetStateAction } from "react";
import { LoaderCircle, Plus, RefreshCw } from "lucide-react";
import { PageFormField, PageFormGrid, PageSection } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { SaveButton } from "../../components/ui/save-button";
import { Table, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { useI18n } from "../../components/use-i18n";
import { modelSupportedProtocols } from "../../lib/model-runtimes";
import type { DeveloperAgentCLIProfile, LLMGateway, LLMGatewayDiscoveredModel, ModelProtocol, PlatformAgentModelSelection } from "../../lib/types";
import { BuiltinMaaSPlatformSection } from "../../pages/maas-integration-section";
import { ManualGatewayModelInput } from "../../pages/gateway-manual-model-input";
import { OnboardingGatewayCatalog } from "../../pages/onboarding-gateway-catalog";
import { LLMGatewayAddressField } from "../../pages/llm-gateway-address-field";
import { GatewaySourcePicker, gatewayCatalogSources } from "../../pages/llm-gateway-source-picker";
import {
  APIGO_BASE_URL,
  connectionKindsWithBuiltin,
  discoveryError,
  gatewaySaveError,
  positiveCapacity,
  type DiscoveryField,
  type GatewayConnectionKind,
  type GatewayDraft,
  type GatewayModelDraft,
  type ModelDiscoveryState,
  type OnboardingConnectionKind,
  type PriceKey,
} from "./gateway-model-helpers";
import { GatewayModelRow, ModelUsageList, Notice, SettingsLoading } from "./gateway-model-row";
import { GatewayCandidateCatalog } from "./gateway-agent-cli-sections";

interface GatewayEditorPanelProps {
  showGateway: boolean;
  mode: "settings" | "onboarding";
  gatewayTabs: boolean;
  gatewayTab: string;
  requestedGatewayView?: "connections" | "models";
  gatewayId?: string;
  userId: string;
  canManageMemory: boolean;
  onOnboardingActionChange?: boolean;
  gatewaysIsError: boolean;
  hasGatewaysData: boolean;
  gatewaysIsLoading: boolean;
  loadedVersion: string | null;
  onRefetchGateways: () => void;
  displayedKind: OnboardingConnectionKind;
  builtinAvailable: boolean;
  managedGateway: boolean;
  builtinConnection: boolean;
  builtinPending: boolean;
  maasErrorWithoutData: boolean;
  connectionKind: GatewayConnectionKind;
  draft: GatewayDraft;
  savedGateway?: LLMGateway;
  savedModelIDs: Set<string>;
  apiKey: string;
  canReuseCredential: boolean;
  connectionAddressChanged: boolean;
  needsConnectionKey: boolean;
  credentialsIsError: boolean;
  keySettingsView: React.ReactNode;
  keySettingsValid: boolean;
  discoveryState: ModelDiscoveryState;
  discoveredModels: LLMGatewayDiscoveredModel[];
  catalogModels: LLMGatewayDiscoveredModel[];
  filteredModels: LLMGatewayDiscoveredModel[];
  visibleCandidates: LLMGatewayDiscoveredModel[];
  candidateCount: number;
  selectedCandidates: string[];
  selectedIDs: string[];
  catalogView: "selected" | "candidates" | "usages";
  blockedModel: string | null;
  usageImpactKnown: boolean;
  editingModel: string | null;
  search: string;
  searchRef: RefObject<HTMLInputElement | null>;
  gatewayDraftDirty: boolean;
  valid: boolean;
  savePending: boolean;
  saveError: unknown;
  cliProfiles: DeveloperAgentCLIProfile[];
  cliProfilesLoading: boolean;
  cliProfilesError: boolean;
  platformAgentModel?: PlatformAgentModelSelection | null;
  requiresCapacity: (model: GatewayModelDraft) => boolean;
  setGatewayTab: (value: string) => void;
  onChangeOnboardingConnection: (kind: OnboardingConnectionKind) => void;
  onChangeConnectionKind: (kind: GatewayConnectionKind) => void;
  onChangeBaseUrl: (baseUrl: string) => void;
  onChangeAPIKey: (apiKey: string) => void;
  onStartModelAddition: () => void;
  onBackToSelectedModels: () => void;
  onSetEditingModel: (modelId: string | null) => void;
  onToggleModel: (modelId: string) => void;
  onToggleProtocol: (modelId: string, protocol: ModelProtocol) => void;
  onUpdateModel: (clientKey: string, patch: Partial<GatewayModelDraft>) => void;
  onAdoptSuggestion: (clientKey: string, field: DiscoveryField) => void;
  onSetModelActionRef: (modelId: string, el: HTMLButtonElement | null) => void;
  onSearchChange: (value: string) => void;
  onChangeSelectedCandidates: Dispatch<SetStateAction<string[]>>;
  onLoadMoreCandidates: () => void;
  onAddSelectedCandidates: () => void;
  onAddManualModel: (modelId: string) => void;
  onCancelDraft: () => void;
  onSave: () => void;
}

export function GatewayEditorPanel(props: GatewayEditorPanelProps) {
  const { t } = useI18n();
  const {
    showGateway, mode, gatewayTabs, gatewayTab, requestedGatewayView, gatewayId, userId, canManageMemory,
    onOnboardingActionChange, gatewaysIsError, hasGatewaysData, gatewaysIsLoading, loadedVersion, onRefetchGateways,
    displayedKind, builtinAvailable, managedGateway, builtinConnection, builtinPending, maasErrorWithoutData,
    connectionKind, draft, savedGateway, savedModelIDs, apiKey, canReuseCredential, connectionAddressChanged,
    needsConnectionKey, credentialsIsError, keySettingsView, keySettingsValid, discoveryState, discoveredModels,
    catalogModels, filteredModels, visibleCandidates, candidateCount, selectedCandidates, selectedIDs, catalogView,
    blockedModel, usageImpactKnown, editingModel, search, searchRef, gatewayDraftDirty, valid, savePending, saveError,
    cliProfiles, cliProfilesLoading, cliProfilesError, platformAgentModel, requiresCapacity, setGatewayTab,
    onChangeOnboardingConnection, onChangeConnectionKind, onChangeBaseUrl, onChangeAPIKey, onStartModelAddition,
    onBackToSelectedModels, onSetEditingModel, onToggleModel, onToggleProtocol, onUpdateModel, onAdoptSuggestion,
    onSetModelActionRef, onSearchChange, onChangeSelectedCandidates, onLoadMoreCandidates, onAddSelectedCandidates,
    onAddManualModel, onCancelDraft, onSave,
  } = props;

  const builtinActions = managedGateway && mode === "onboarding" ? (
    <Button type="button" size="sm" disabled={savePending || discoveryState.status === "loading" || needsConnectionKey} onClick={onStartModelAddition}>
      {discoveryState.status === "loading" ? <LoaderCircle className="size-3.5 motion-safe:animate-spin" /> : <RefreshCw className="size-3.5" />}
      {t(discoveryState.status === "loading" ? "settings.modelSettings.discoveringModels" : "onboarding.gateway.readModels")}
    </Button>
  ) : undefined;

  const renderModel = (model: GatewayModelDraft) => (
    <GatewayModelRow
      key={model.clientKey}
      model={model}
      capacityRequired={requiresCapacity(model)}
      saved={savedModelIDs.has(model.modelId)}
      suggestion={discoveredModels.find((item) => item.modelId === model.modelId)}
      fieldsOnly={mode === "onboarding"}
      open={mode === "onboarding" || editingModel === model.modelId}
      disabled={savePending}
      checkboxRef={(element) => onSetModelActionRef(model.modelId, element)}
      runtimeProfiles={cliProfiles}
      runtimeLoading={cliProfilesLoading}
      runtimeFailed={cliProfilesError}
      onOpenChange={(open) => onSetEditingModel(open ? model.modelId : null)}
      onToggle={() => onToggleModel(model.modelId)}
      onSupportedProtocolToggle={(protocol) => onToggleProtocol(model.modelId, protocol)}
      onIconBrandChange={(iconBrand) => onUpdateModel(model.clientKey, { iconBrand })}
      onPreferredRuntimeChange={(preferredRuntimeId) => onUpdateModel(model.clientKey, { preferredRuntimeId: preferredRuntimeId || undefined })}
      onContextChange={(contextWindowTokens) => onUpdateModel(model.clientKey, { contextWindowTokens })}
      onPriceChange={(key: PriceKey, value) => onUpdateModel(model.clientKey, { priceInputs: { ...model.priceInputs, [key]: value }, editedPrices: { ...model.editedPrices, [key]: true } })}
      onLongContextClear={() => onUpdateModel(model.clientKey, { longContext: undefined })}
      onMaxOutputChange={(maxOutputTokens) => onUpdateModel(model.clientKey, { maxOutputTokens })}
      onImageInputToggle={(enabled) => onUpdateModel(model.clientKey, { inputModalities: enabled ? ["text", "image"] : ["text"] })}
      onAdoptSuggestion={(field) => onAdoptSuggestion(model.clientKey, field)}
    />
  );

  return (
    <div className={showGateway ? "flex min-h-0 flex-1 flex-col" : "hidden"} data-slot="gateway-view">
      {gatewaysIsError && !hasGatewaysData ? (
        <div><Notice>{t("settings.llmGatewaySettingsPage.unableToLoadLlmGatewayConfigurationTryAgainLater")}</Notice><Button size="sm" variant="outline" className="mt-4" onClick={onRefetchGateways}>{t("settings.llmGatewaySettingsPage.retryLoading")}</Button></div>
      ) : gatewaysIsLoading || loadedVersion === null ? (
        <SettingsLoading />
      ) : (
        <>
          <div className="min-h-0 min-w-0 flex-1 overflow-y-auto pb-8" data-slot="gateway-editor">
            {mode === "onboarding" && (
              <PageSection variant="plain" title={t("settings.modelSettings.connectionTitle")}>
                <GatewaySourcePicker label={t("settings.modelSettings.connectionKind")} sources={builtinAvailable ? connectionKindsWithBuiltin : gatewayCatalogSources} customLabel={t("settings.modelSettings.customGateway")} apigoLabel={t("settings.modelSettings.apigo")} className="mb-5" value={displayedKind} disabled={savePending} onValueChange={onChangeOnboardingConnection} />
                <div hidden={!builtinConnection && !maasErrorWithoutData}><BuiltinMaaSPlatformSection embedded actions={builtinActions} userId={userId} enabled={canManageMemory} draftDirty={gatewayDraftDirty} /></div>
              </PageSection>
            )}
            {mode === "onboarding" && hasGatewaysData && <p className="mt-3 text-xs text-muted-foreground">{t("maas.connections.independent")}</p>}
            <Tabs value={requestedGatewayView ?? gatewayTab} onValueChange={setGatewayTab}>
              {gatewayTabs && <TabsList className="mb-4" aria-label={t("settings.maas.llmViews")}><TabsTrigger value="connections">{t("settings.maas.connections")}</TabsTrigger><TabsTrigger value="models">{t("settings.maas.models")}</TabsTrigger></TabsList>}
              <TabsContent value="connections" forceMount tabIndex={gatewayTabs ? 0 : -1} hidden={requestedGatewayView ? requestedGatewayView !== "connections" : gatewayTabs && gatewayTab !== "connections"}>
                {requestedGatewayView !== "models" && !managedGateway && !builtinConnection && (
                  <PageSection variant={mode === "onboarding" ? "plain" : undefined} title={mode === "onboarding" ? undefined : t("settings.modelSettings.connectionTitle")} description={connectionKind === "apigo" ? <>{t("settings.modelSettings.apigoConnectionDescription")} <span className="font-mono">{APIGO_BASE_URL}</span></> : t("settings.modelSettings.connectionDescription")}>
                    {mode !== "onboarding" && <GatewaySourcePicker label={t("settings.modelSettings.connectionKind")} sources={gatewayCatalogSources} customLabel={t("settings.modelSettings.customGateway")} apigoLabel={t("settings.modelSettings.apigo")} className="mb-4" value={connectionKind} disabled={savePending} onValueChange={onChangeConnectionKind} />}
                    <PageFormGrid columns={mode === "onboarding" ? 1 : 2} className="max-w-5xl">
                      <LLMGatewayAddressField id="llm-gateway-base-url" ariaLabel={t("settings.llmGatewaySettingsPage.llmGatewayUrl")} value={draft.baseUrl} disabled={savePending} onValueChange={onChangeBaseUrl} />
                      <PageFormField label={t("settings.modelSettings.apiKey")} htmlFor="llm-gateway-api-key"><div className="flex items-center gap-3"><Input id="llm-gateway-api-key" type="password" autoComplete="new-password" aria-label={t("catalog.final.llmGatewayKey")} placeholder={canReuseCredential ? t("settings.llmGatewaySettingsPage.configuredLeaveBlankToKeepTheCurrentKey") : t("settings.llmGatewaySettingsPage.enterGatewayKey")} value={apiKey} disabled={savePending} onChange={(event) => onChangeAPIKey(event.target.value)} />{mode === "onboarding" && <Button type="button" variant="outline" disabled={savePending || discoveryState.status === "loading"} onClick={onStartModelAddition}>{discoveryState.status === "loading" && <LoaderCircle className="size-3.5 motion-safe:animate-spin" />}{t(discoveryState.status === "loading" ? "settings.modelSettings.discoveringModels" : "onboarding.gateway.readModels")}</Button>}</div></PageFormField>
                    </PageFormGrid>
                    <p className="mt-3 text-xs text-muted-foreground">{connectionAddressChanged && needsConnectionKey ? t("settings.modelSettings.connectionNeedsNewKey") : canReuseCredential ? t("settings.llmGatewaySettingsPage.configuredKeyHidden") : t("settings.modelSettings.credentialUnconfigured")}</p>
                    {keySettingsView}
                    {credentialsIsError && <p role="alert" className="mt-2 text-xs text-destructive">{t("settings.llmGatewaySettingsPage.unableToLoadKeyConfigurationStatusRefreshAndTry")}</p>}
                  </PageSection>
                )}
              </TabsContent>
              <TabsContent value="models" forceMount tabIndex={gatewayTabs ? 0 : -1} hidden={builtinPending || (requestedGatewayView ? requestedGatewayView !== "models" : gatewayTabs && gatewayTab !== "models")}>
                {mode === "onboarding" ? (
                  <PageSection className="mt-6" title={t("onboarding.gateway.models")} description={t("onboarding.gateway.modelsHelp")} actions={draft.models.length > 0 ? <span role="status" className="text-xs text-muted-foreground">{t("onboarding.gateway.selectedCount", { count: draft.models.length })}</span> : undefined}>
                    {discoveryState.status === "error" && <p role="alert" className="mb-3 text-xs text-destructive">{discoveryError(t, discoveryState.error)}</p>}
                    {(discoveryState.status === "needs-url" || discoveryState.status === "needs-key") && <p role="status" className="mb-3 text-xs text-muted-foreground">{t(discoveryState.status === "needs-url" ? "settings.modelSettings.discoveryNeedsUrl" : "settings.modelSettings.discoveryNeedsKey")}</p>}
                    {blockedModel && <p role="alert" className="mb-3 text-xs text-destructive">{blockedModel} {t(usageImpactKnown ? "settings.llmGatewaySettingsPage.isStillReferencedByTheseUsesSwitchOrDisable" : "settings.llmGatewaySettingsPage.unableToConfirmAllUsesOf")}</p>}
                    <OnboardingGatewayCatalog items={catalogModels.map(item => { const selected = draft.models.find(model => model.modelId === item.modelId); return { modelId: item.modelId, selected: !!selected, protocols: selected ? modelSupportedProtocols(selected) : item.supportedProtocols ?? [] }; })} search={search} onSearch={onSearchChange} disabled={savePending} loading={discoveryState.status === "loading"} discovered={discoveryState.status === "success"} openModel={editingModel} onOpenModel={onSetEditingModel} onToggle={onToggleModel} renderFields={id => { const model = draft.models.find(value => value.modelId === id); return model ? renderModel(model) : null; }} manual={<ManualGatewayModelInput selectedIDs={selectedIDs} disabled={savePending} autoFocus={false} onAdd={onAddManualModel} />} />
                  </PageSection>
                ) : (
                  <PageSection className="mt-6" title={catalogView === "selected" ? t(requestedGatewayView === "models" ? "settings.maas.models" : "settings.modelSettings.selectedModels") : catalogView === "candidates" ? t("settings.modelSettings.addModels") : t("settings.llmGatewaySettingsPage.usage")} description={catalogView === "selected" ? t("settings.modelSettings.selectedModelsDescription") : undefined} actions={catalogView !== "selected" ? <Button size="sm" variant="outline" onClick={onBackToSelectedModels}>{t("settings.modelSettings.backToSelected")}</Button> : undefined}>
                    {catalogView === "selected" && (
                      <div role="group" aria-label={t("settings.llmGatewaySettingsPage.enabledModelsText2")} data-slot="gateway-enabled-models" className="min-w-0">
                        {blockedModel && <p role="alert" className="mb-3 border border-border bg-muted px-3 py-2 text-xs">{blockedModel} {usageImpactKnown ? t("settings.llmGatewaySettingsPage.isStillReferencedByTheseUsesSwitchOrDisable") : <>{t("settings.llmGatewaySettingsPage.unableToConfirmAllUsesOf")}{t("settings.llmGatewaySettingsPage.waitForUsageDataToBecomeAvailableBeforeRemoving")}</>}</p>}
                        <Table className="min-w-2xl"><TableHeader><TableRow><TableHead>{t("settings.modelSettings.modelId")}</TableHead><TableHead>{t("settings.llmGatewaySettingsPage.supportedProtocols")}</TableHead><TableHead>{t("modelRuntime.availableCLIs")}</TableHead><TableHead className="text-right">{t("settings.llmGatewaySettingsPage.actions")}</TableHead></TableRow></TableHeader>{draft.models.map(renderModel)}</Table>
                        {draft.models.length === 0 && <p className="mt-3 text-sm text-muted-foreground">{t("settings.modelSettings.noSelectedModels")}</p>}
                        <div className="mt-3 flex justify-start"><Button size="sm" variant="outline" disabled={savePending} onClick={onStartModelAddition}><Plus size={14} />{t("settings.modelSettings.addModels")}</Button></div>
                      </div>
                    )}
                    {catalogView === "candidates" && (
                      <GatewayCandidateCatalog discoveryState={discoveryState} discoveredModels={discoveredModels} catalogModels={catalogModels} filteredModels={filteredModels} visibleCandidates={visibleCandidates} candidateCount={candidateCount} selectedCandidates={selectedCandidates} selectedIDs={selectedIDs} search={search} searchRef={searchRef} savePending={savePending} onSearchChange={onSearchChange} onChangeSelectedCandidates={onChangeSelectedCandidates} onLoadMore={onLoadMoreCandidates} onAddSelectedCandidates={onAddSelectedCandidates} onAddManualModel={onAddManualModel} />
                    )}
                    {catalogView === "usages" && <div data-slot="model-usages">{blockedModel && <p role="alert" className="mb-3 border border-border bg-muted px-3 py-2 text-xs">{blockedModel} {usageImpactKnown ? t("settings.llmGatewaySettingsPage.isStillReferencedByTheseUsesSwitchOrDisable") : <>{t("settings.llmGatewaySettingsPage.unableToConfirmAllUsesOf")}{t("settings.llmGatewaySettingsPage.waitForUsageDataToBecomeAvailableBeforeRemoving")}</>}</p>}<ModelUsageList gateway={savedGateway} platformAgentModel={platformAgentModel} cliProfiles={cliProfiles} /></div>}
                  </PageSection>
                )}
              </TabsContent>
            </Tabs>
          </div>
          {showGateway && !onOnboardingActionChange && (
            <footer className="shrink-0 border-t border-border bg-background py-3" data-slot="gateway-save-footer">
              {Boolean(saveError) && <p role="alert" data-slot="save-error" className="mb-2 text-xs text-destructive">{gatewaySaveError(t, saveError)}</p>}
              {!valid && draft.models.length > 0 && (() => {
                const incompleteCount = draft.models.filter((model) =>
                  modelSupportedProtocols(model).length === 0 || (requiresCapacity(model) && (!positiveCapacity(model.contextWindowTokens) || !positiveCapacity(model.maxOutputTokens))),
                ).length;
                return incompleteCount > 0 ? <p role="status" className="mb-2 text-xs text-warning">{t("settings.llmGatewaySettingsPage.incompleteModelsFooter", { count: incompleteCount })}</p> : null;
              })()}
              <div className="flex items-center justify-between gap-3"><span className="text-xs text-muted-foreground">{gatewayDraftDirty ? t("settings.modelSettings.unsaved") : t("settings.modelSettings.noChanges")} · {t("settings.llmGatewaySettingsPage.enabledModelsText3", { value0: draft.models.length })}</span><div className="flex items-center gap-2"><Button size="sm" variant="outline" disabled={!gatewayDraftDirty || savePending || discoveryState.status === "loading"} onClick={onCancelDraft}>{t("common.cancel")}</Button><SaveButton size="sm" pending={savePending} aria-label={t("settings.llmGatewaySettingsPage.saveConfiguration")} disabled={builtinPending || ((gatewayTabs || Boolean(gatewayId)) && !gatewayDraftDirty) || !valid || !keySettingsValid || needsConnectionKey || savePending || discoveryState.status === "loading"} onClick={onSave}>{t("settings.llmGatewaySettingsPage.saveAndEnable")}</SaveButton></div></div>
            </footer>
          )}
        </>
      )}
    </div>
  );
}
