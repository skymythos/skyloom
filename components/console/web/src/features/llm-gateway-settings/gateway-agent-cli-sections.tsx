import type { Dispatch, RefObject, SetStateAction } from "react";
import { LoaderCircle } from "lucide-react";
import { ModelIcon } from "../../components/model-icon";
import { PageFormField, PageFormGrid, PageSearch, PageSection } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import { Input } from "../../components/ui/input";
import { SaveButton } from "../../components/ui/save-button";
import { SelectControl, type SelectControlOption } from "../../components/ui/select";
import { useI18n } from "../../components/use-i18n";
import { ApiClientError } from "../../api/errors";
import type { LLMGateway, LLMGatewayDiscoveredModel } from "../../lib/types";
import { ManualGatewayModelInput } from "../../pages/gateway-manual-model-input";
import {
  cliProfileDraftDirty,
  discoveryError,
  modelOptionsWithSelection,
  type CLIProfileDraft,
  type ModelDiscoveryState,
} from "./gateway-model-helpers";
import { Notice } from "./gateway-model-row";

export function GatewayCandidateCatalog({
  discoveryState,
  discoveredModels,
  catalogModels,
  filteredModels,
  visibleCandidates,
  candidateCount,
  selectedCandidates,
  selectedIDs,
  search,
  searchRef,
  savePending,
  onSearchChange,
  onChangeSelectedCandidates,
  onLoadMore,
  onAddSelectedCandidates,
  onAddManualModel,
}: {
  discoveryState: ModelDiscoveryState;
  discoveredModels: LLMGatewayDiscoveredModel[];
  catalogModels: LLMGatewayDiscoveredModel[];
  filteredModels: LLMGatewayDiscoveredModel[];
  visibleCandidates: LLMGatewayDiscoveredModel[];
  candidateCount: number;
  selectedCandidates: string[];
  selectedIDs: string[];
  search: string;
  searchRef: RefObject<HTMLInputElement | null>;
  savePending: boolean;
  onSearchChange: (value: string) => void;
  onChangeSelectedCandidates: Dispatch<SetStateAction<string[]>>;
  onLoadMore: () => void;
  onAddSelectedCandidates: () => void;
  onAddManualModel: (modelId: string) => void;
}) {
  const { t } = useI18n();
  return (
    <div data-slot="gateway-models">
      {discoveryState.status === "loading" ? (
        <p role="status" className="flex items-center gap-2 py-6 text-xs text-muted-foreground">
          <LoaderCircle className="animate-spin" size={14} />{t("settings.modelSettings.discoveringModels")}
        </p>
      ) : (
        <>
          {discoveryState.status === "error" && <p role="alert" className="mb-3 text-xs text-destructive">{discoveryError(t, discoveryState.error)} {t("settings.modelSettings.manualAfterFailure")}</p>}
          {(discoveryState.status === "needs-url" || discoveryState.status === "needs-key") && <p role="status" className="mb-3 text-xs text-muted-foreground">{t(discoveryState.status === "needs-url" ? "settings.modelSettings.discoveryNeedsUrl" : "settings.modelSettings.discoveryNeedsKey")}</p>}
          {discoveryState.status === "success" && discoveredModels.length === 0 && <p role="status" className="mb-3 text-xs text-muted-foreground">{t("settings.modelSettings.noDiscoveredModels")}</p>}
          {discoveryState.status === "success" && discoveredModels.length > 0 && (
            <div className="max-w-5xl">
              <div className="mb-3 flex flex-wrap items-end gap-3">
                <div className="min-w-0 flex-1">
                  <span className="mb-1 block text-xs font-medium">{t("settings.llmGatewaySettingsPage.searchModels")}</span>
                  <PageSearch className="block w-full" ref={searchRef} label={t("settings.llmGatewaySettingsPage.searchModels")} placeholder={t("settings.llmGatewaySettingsPage.searchModelIds")} value={search} onChange={(event) => onSearchChange(event.target.value)} disabled={savePending} />
                </div>
                <span className="py-2 text-xs text-muted-foreground">{search.trim() ? t("settings.modelSettings.matchingCandidates", { count: filteredModels.length, total: candidateCount }) : <>{candidateCount} {t("settings.modelSettings.candidates")}</>}</span>
                <Button size="sm" disabled={!selectedCandidates.length || savePending} onClick={onAddSelectedCandidates}>{t("settings.modelSettings.addSelected", { count: selectedCandidates.length })}</Button>
              </div>
              <fieldset aria-label={t("settings.llmGatewaySettingsPage.gatewayModelCandidates")} disabled={savePending} className="grid grid-cols-2 gap-2">
                {visibleCandidates.map((model) => (
                  <label key={model.modelId} className={`flex min-w-0 cursor-pointer items-center gap-2 rounded-md border px-3 py-2 text-xs ${selectedCandidates.includes(model.modelId) ? "border-primary bg-muted" : "border-border hover:bg-muted/50"}`}>
                    <Checkbox aria-label={t("settings.modelSettings.selectCandidate", { modelId: model.modelId })} checked={selectedCandidates.includes(model.modelId)} onCheckedChange={(checked) => onChangeSelectedCandidates((current) => checked ? [...current, model.modelId] : current.filter((value) => value !== model.modelId))} />
                    <ModelIcon modelId={model.modelId} />
                    <span className="min-w-0 break-all font-mono">{model.modelId}</span>
                  </label>
                ))}
              </fieldset>
              {visibleCandidates.length < filteredModels.length && <Button size="sm" variant="ghost" onClick={onLoadMore}>{t("settings.llmGatewaySettingsPage.loadMore")}</Button>}
              {filteredModels.length === 0 && <p className="py-2 text-xs text-muted-foreground">{catalogModels.length === 0 ? t("settings.llmGatewaySettingsPage.enterAGatewayKeyAndQueryTheCatalogTo") : t("settings.llmGatewaySettingsPage.noMatchingDisabledModels")}</p>}
            </div>
          )}
          <ManualGatewayModelInput selectedIDs={selectedIDs} disabled={savePending} autoFocus={discoveredModels.length === 0} onAdd={onAddManualModel} />
        </>
      )}
    </div>
  );
}

export function PlatformAgentModelView({
  showAgent,
  embedded,
  mode,
  onOnboardingActionChange,
  gatewaysError,
  runtimeSettingsError,
  runtimeSettingsLoading,
  selectedAgentModelKey,
  agentModelOptions,
  selectedSmartApprovalModelKey,
  smartApprovalModelOptions,
  compatibleAgentCount,
  savePending,
  saveError,
  turnTimeoutDefault,
  turnTimeoutMin,
  turnTimeoutMax,
  turnTimeoutValue,
  turnTimeoutDirty,
  turnTimeoutValid,
  chatAgentDirty,
  chatAgentCanSave,
  onSelectModel,
  onSelectSmartApprovalModel,
  onChangeTurnTimeout,
  onSave,
}: {
  showAgent: boolean;
  embedded: boolean;
  mode: "settings" | "onboarding";
  onOnboardingActionChange?: boolean;
  gatewaysError: boolean;
  runtimeSettingsError: boolean;
  runtimeSettingsLoading: boolean;
  selectedAgentModelKey: string;
  agentModelOptions: SelectControlOption[];
  selectedSmartApprovalModelKey: string;
  smartApprovalModelOptions: SelectControlOption[];
  compatibleAgentCount: number;
  savePending: boolean;
  saveError: unknown;
  turnTimeoutDefault: number;
  turnTimeoutMin: number;
  turnTimeoutMax: number;
  turnTimeoutValue: string;
  turnTimeoutDirty: boolean;
  turnTimeoutValid: boolean;
  chatAgentDirty: boolean;
  chatAgentCanSave: boolean;
  onSelectModel: (value: string) => void;
  onSelectSmartApprovalModel: (value: string) => void;
  onChangeTurnTimeout: (value: string) => void;
  onSave: () => void;
}) {
  const { t, formatError } = useI18n();
  const chatAgentSaveError = saveError instanceof ApiClientError && saveError.code === "assistant_runtime_settings.revision_conflict"
    ? t("settings.modelSettings.turnTimeoutConflict")
    : formatError(saveError, "settings.llmGatewaySettingsPage.configurePlatformCredentialsForTheSelectedGatewayFirstOr");
  const form = (
    <>
      {gatewaysError && <Notice>{t("settings.llmGatewaySettingsPage.unableToLoadLlmGatewayConfigurationTryAgainLater")}</Notice>}
      {mode === "settings" && runtimeSettingsError && <Notice>{t("settings.modelSettings.turnTimeoutLoadFailed")}</Notice>}
      <PageFormGrid columns={1} className="max-w-3xl">
        <PageFormField label={t("settings.modelSettings.defaultModel")}>
          <SelectControl ariaLabel={t("settings.modelSettings.chatAgentDefaultModel")} value={selectedAgentModelKey} placeholder={compatibleAgentCount ? t("settings.llmGatewaySettingsPage.selectAPlatformModelSupportingAnIntegratedProtocol") : t("settings.llmGatewaySettingsPage.noCompatibleModels")} options={agentModelOptions} disabled={!compatibleAgentCount || savePending} onChange={onSelectModel} />
        </PageFormField>
        {mode === "settings" && (
          <>
            <PageFormField label={t("settings.modelSettings.smartApprovalModelLabel")} hint={t("settings.modelSettings.smartApprovalModelHint")}>
              <SelectControl ariaLabel={t("settings.modelSettings.smartApprovalModelAriaLabel")} value={selectedSmartApprovalModelKey} placeholder={t("settings.modelSettings.smartApprovalModelFollowSession")} options={smartApprovalModelOptions} disabled={runtimeSettingsLoading || runtimeSettingsError || savePending} onChange={onSelectSmartApprovalModel} />
            </PageFormField>
            <PageFormField label={t("settings.modelSettings.turnTimeoutLabel")} htmlFor="assistant-turn-timeout-minutes" hint={t("settings.modelSettings.turnTimeoutHint", { defaultMinutes: turnTimeoutDefault, minMinutes: turnTimeoutMin, maxMinutes: turnTimeoutMax })}>
              <Input id="assistant-turn-timeout-minutes" type="number" inputMode="numeric" min={turnTimeoutMin} max={turnTimeoutMax} step={1} className="max-w-40" value={turnTimeoutValue} aria-invalid={turnTimeoutDirty && !turnTimeoutValid} disabled={runtimeSettingsLoading || runtimeSettingsError || savePending} onChange={(event) => onChangeTurnTimeout(event.target.value)} />
              {turnTimeoutDirty && !turnTimeoutValid && <p role="alert" className="text-xs text-destructive">{t("settings.modelSettings.turnTimeoutInvalid", { minMinutes: turnTimeoutMin, maxMinutes: turnTimeoutMax })}</p>}
            </PageFormField>
          </>
        )}
      </PageFormGrid>
    </>
  );

  return (
    <div className={showAgent ? "flex min-h-0 flex-1 flex-col" : "hidden"} data-slot="chat-agent-view">
      <div className="min-h-0 flex-1 overflow-y-auto pb-8">
        {embedded ? form : <PageSection title={t("settings.llmGatewaySettingsPage.platformChatAgentModel")} description={t("settings.llmGatewaySettingsPage.chooseAGatewayModelThatExplicitlySupportsAnIntegrated")}>{form}</PageSection>}
      </div>
      {showAgent && !onOnboardingActionChange && (
        <footer className="shrink-0 border-t border-border bg-background py-3 pr-12" data-slot="chat-agent-save-footer">
          {Boolean(saveError) && <p role="alert" className="mb-2 text-xs text-destructive">{chatAgentSaveError}</p>}
          <div className="flex items-center justify-between gap-3">
            <span role="status" className="text-xs text-muted-foreground">{chatAgentDirty ? t("settings.modelSettings.unsaved") : t("settings.modelSettings.noChanges")}</span>
            <SaveButton size="sm" pending={savePending} disabled={!chatAgentCanSave} onClick={onSave}>{mode === "onboarding" ? t("settings.modelSettings.saveDefaultModel") : t("settings.llmGatewaySettingsPage.saveConfiguration")}</SaveButton>
          </div>
        </footer>
      )}
    </div>
  );
}

export function DeveloperCLIProfilesView({
  visible,
  gatewaysError,
  profilesError,
  profilesLoading,
  gatewaysLoading,
  gatewaysData,
  cliDrafts,
  cliErrors,
  cliSavedProfiles,
  cliProfilesDraftDirty,
  savePending,
  getModelOptions,
  onEditProfile,
  onSave,
}: {
  visible: boolean;
  gatewaysError: boolean;
  profilesError: boolean;
  profilesLoading: boolean;
  gatewaysLoading: boolean;
  gatewaysData: LLMGateway[];
  cliDrafts: Record<string, CLIProfileDraft>;
  cliErrors: Record<string, unknown>;
  cliSavedProfiles: Record<string, boolean>;
  cliProfilesDraftDirty: boolean;
  savePending: boolean;
  getModelOptions: (profile: CLIProfileDraft["profile"]) => SelectControlOption[];
  onEditProfile: (cliId: string, patch: { modelKey?: string; enabled?: boolean }) => void;
  onSave: () => void;
}) {
  const { t, formatError } = useI18n();
  return (
    <div className={visible ? "flex min-h-0 flex-1 flex-col" : "hidden"} data-slot="agent-cli-view">
      <div className="min-h-0 flex-1 overflow-y-auto pb-8">
        <PageSection title={t("settings.llmGatewaySettingsPage.developmentMachineAgentCliProfiles")} description={t("onboarding.gateway.cliManagementDescription")}>
          {gatewaysError && <Notice>{t("settings.llmGatewaySettingsPage.unableToLoadLlmGatewayConfigurationTryAgainLater")}</Notice>}
          {profilesError && <p role="alert" className="text-xs text-destructive">{t("settings.llmGatewaySettingsPage.unableToLoadDevelopmentMachineAgentCliProfilesTry")}</p>}
          <div className="divide-y divide-border">
            {Object.values(cliDrafts).map((cliDraft) => {
              const { profile, modelKey: selected, enabled } = cliDraft;
              const availableOptions = getModelOptions(profile);
              const options = modelOptionsWithSelection(t, availableOptions, selected, gatewaysData);
              const dirty = cliProfileDraftDirty(cliDraft);
              return (
                <article key={profile.cliId} aria-label={profile.displayName} className="py-4" data-slot="developer-agent-cli-profile">
                  <div className="flex items-center justify-between gap-3"><strong className="text-sm">{profile.displayName}</strong><span className="text-xs text-muted-foreground">{profile.status}</span></div>
                  <p className="mt-1 text-xs text-muted-foreground">{profile.supportedProtocols.join(" · ")}</p>
                  <PageFormGrid columns={1} className="mt-3 max-w-3xl">
                    <PageFormField label={t("settings.llmGatewaySettingsPage.model")}>
                      <SelectControl ariaLabel={t("settings.llmGatewaySettingsPage.modelText", { value0: profile.displayName })} value={selected} placeholder={options.length ? t("settings.llmGatewaySettingsPage.selectCompatibleModel") : t("settings.llmGatewaySettingsPage.noCompatibleModels")} options={options} disabled={savePending || !availableOptions.length} onChange={(modelKey) => onEditProfile(profile.cliId, { modelKey })} />
                    </PageFormField>
                  </PageFormGrid>
                  <div className="mt-3 flex items-center justify-between gap-3">
                    <label className="flex items-center gap-2 text-xs"><Checkbox checked={enabled} disabled={savePending} onCheckedChange={(checked) => onEditProfile(profile.cliId, { enabled: checked === true })} />{t("settings.modelSettings.enabled")}</label>
                    <span role="status" className="text-xs text-muted-foreground">{dirty ? t("settings.modelSettings.unsaved") : cliSavedProfiles[profile.cliId] ? t("settings.modelSettings.saved") : t("settings.modelSettings.noChanges")}</span>
                  </div>
                  {cliErrors[profile.cliId] !== undefined && <p role="alert" className="mt-2 text-xs text-destructive">{formatError(cliErrors[profile.cliId], "settings.llmGatewaySettingsPage.unableToSaveTheDevelopmentMachineAgentCliProfile")}</p>}
                </article>
              );
            })}
          </div>
        </PageSection>
      </div>
      {visible && (
        <footer className="shrink-0 border-t border-border bg-background py-3 pr-12" data-slot="agent-cli-save-footer">
          <div className="flex items-center justify-between gap-3">
            <span role="status" className="text-xs text-muted-foreground">{cliProfilesDraftDirty ? t("settings.modelSettings.unsaved") : t("settings.modelSettings.noChanges")}</span>
            <SaveButton size="sm" pending={savePending} disabled={!cliProfilesDraftDirty || profilesLoading || gatewaysLoading} onClick={onSave}>{t("settings.llmGatewaySettingsPage.saveConfiguration")}</SaveButton>
          </div>
        </footer>
      )}
    </div>
  );
}
