import { CircleCheck, ExternalLink, Eye, EyeOff, Info, RefreshCw } from "lucide-react";
import { useEffect } from "react";
import { Alert, AlertDescription, AlertTitle } from "../components/ui/alert";
import { AlertDialog } from "../components/ui/alert-dialog";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { EditableCombobox } from "../components/ui/editable-combobox";
import { Input } from "../components/ui/input";
import { RadioGroup, RadioGroupChoice } from "../components/ui/radio-group";
import { SaveButton } from "../components/ui/save-button";
import { SelectControl } from "../components/ui/select";
import { PageColumn, PageFormField, PageFormGrid, PageFrame, PageHeader, PageSection, PageState } from "../components/product/page";
import { useI18n } from "../components/use-i18n";
import { useCurrentIdentity } from "../lib/auth-api";
import { retainsMaaSSettingsDraft } from "../lib/platform-model-settings";
import type { OnboardingSaveAction } from "./onboarding-save-action";
import { ValidationAbortError } from "./use-embedding-operations";
import { isMaaSGateway, useEmbeddingSettings } from "./use-embedding-settings";

type EmbeddingSettings = ReturnType<typeof useEmbeddingSettings>;
type EmbeddingPageProps = {
  embedded?: boolean;
  retainServiceDrafts?: boolean;
  mode?: "settings" | "onboarding";
  visible?: boolean;
  formAriaLabel?: string;
  onOnboardingActionChange?: (action: OnboardingSaveAction | null) => void;
};

export function EmbeddingGatewaySettingsPage({
  embedded = false,
  retainServiceDrafts = false,
  mode = "settings",
  visible = true,
  formAriaLabel,
  onOnboardingActionChange,
}: EmbeddingPageProps = {}) {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  if (identity.isPending) return <PageState kind="loading" title={t("common.loading")} />;
  const canManage = identity.data?.platformRole === "admin"
    || identity.data?.platformRole === "operations"
    || (!identity.data?.platformRole && (identity.data?.isAdmin || identity.data?.isSystemAdmin));
  if (!canManage || !identity.data) {
    return <PageState kind="error" title={t("settings.embeddingGatewaySettingsPage.platformOperationsPermissionRequired")} />;
  }
  const content = (
    <EmbeddingConfiguration
      key={`${identity.data.userId}:${mode}`}
      ownerId={identity.data.userId}
      mode={mode}
      embedded={embedded}
      visible={visible}
      retainServiceDrafts={retainServiceDrafts}
      formAriaLabel={formAriaLabel}
      onOnboardingActionChange={onOnboardingActionChange}
    />
  );
  return embedded ? content : <PageFrame variant="workbench"><PageHeader title={t("catalog.final.embeddingGateway")} />{content}</PageFrame>;
}

function EmbeddingConfiguration({
  ownerId,
  mode,
  embedded,
  visible,
  retainServiceDrafts,
  formAriaLabel,
  onOnboardingActionChange,
}: {
  ownerId: string;
  mode: "settings" | "onboarding";
  embedded: boolean;
  visible: boolean;
  retainServiceDrafts: boolean;
  formAriaLabel?: string;
  onOnboardingActionChange?: EmbeddingPageProps["onOnboardingActionChange"];
}) {
  const { t, formatError } = useI18n();
  const setup = useEmbeddingSettings(
    true,
    ownerId,
    mode,
    visible,
    retainServiceDrafts ? retainsMaaSSettingsDraft : undefined,
    !onOnboardingActionChange,
  );
  const unifiedSave = mode === "onboarding" && Boolean(onOnboardingActionChange);
  const { mutateAsync: saveAsync } = setup.save;

  useEffect(() => {
    if (!unifiedSave || !onOnboardingActionChange) return;
    const onboardingDisabled = setup.busy
      || !setup.loaded
      || setup.gateways.isError
      || setup.options.isError
      || setup.knowledge.isError
      || (setup.customRevision > 0 && setup.credentials.isError)
      || (setup.tier === "builtin" && !setup.options.data?.builtin.available)
      || (setup.tier === "llm_gateway" && (!setup.selectedLLMGateway || !setup.llmModelId.trim()))
      || (setup.tier === "standalone" && !setup.canSubmitValidly);
    onOnboardingActionChange({
      section: "embedding",
      disabled: onboardingDisabled,
      submit: async () => { if (setup.dirty) await saveAsync(false); },
    });
    return () => onOnboardingActionChange(null);
  }, [
    unifiedSave,
    onOnboardingActionChange,
    setup.busy,
    setup.loaded,
    setup.gateways.isError,
    setup.options.isError,
    setup.knowledge.isError,
    setup.customRevision,
    setup.credentials.isError,
    setup.tier,
    setup.options.data?.builtin.available,
    setup.selectedLLMGateway,
    setup.llmModelId,
    setup.canSubmitValidly,
    setup.dirty,
    saveAsync,
  ]);

  if (setup.gateways.isError || setup.knowledge.isError || setup.options.isError) {
    return (
      <PageState
        kind="error"
        title={t("settings.embeddingGatewaySettingsPage.unableToLoadEmbeddingGatewayConfiguration")}
        action={
          <Button variant="outline" onClick={() => void Promise.all([setup.gateways.refetch(), setup.knowledge.refetch(), setup.options.refetch()])}>
            {t("common.retry")}
          </Button>
        }
      />
    );
  }
  if (!setup.loaded) {
    return <PageState kind="loading" title={t("settings.embeddingGatewaySettingsPage.loadingEmbeddingGateway")} />;
  }

  const builtin = setup.options.data?.builtin;
  const builtinAvailable = Boolean(builtin?.available);
  const defaultOverrideTier = setup.availableLLMGateways.length > 0 ? "llm_gateway" : "standalone";
  const saveErrorVisible = setup.save.isError && !(setup.save.error instanceof ValidationAbortError) && !setup.fieldError && !setup.pendingConfirmation;

  return (
    <div className="flex h-full min-h-0 min-w-0 flex-col" data-slot="embedding-gateway-settings">
      <div className={mode === "onboarding" ? "min-w-0" : "min-h-0 flex-1 overflow-y-auto pb-6"}>
        <PageColumn className={embedded ? "max-w-none" : undefined}>
          <form
            id="embedding-configuration"
            aria-label={formAriaLabel ?? t("knowledgeAdmin.embedding")}
            noValidate
            className="grid gap-6"
            onSubmit={event => {
              event.preventDefault();
              if (!unifiedSave && setup.dirty && !setup.busy) setup.save.mutate(false);
            }}
          >
            {setup.tier === "builtin" ? (
              <BuiltinActivePanel
                setup={setup}
                onOverride={() => setup.changeTier(defaultOverrideTier)}
              />
            ) : (
              <>
                {!builtinAvailable && builtin?.unavailableReason === "credential_unavailable" && (
                  <Alert id="embedding-builtin-unavailable" variant="warning">
                    <Info aria-hidden="true" />
                    <AlertTitle>{t("settings.embedding.builtinUnavailableTitle")}</AlertTitle>
                    <AlertDescription>{t("settings.embedding.builtinCredentialUnavailable")}</AlertDescription>
                  </Alert>
                )}
                <PageSection
                  variant="plain"
                  title={t("settings.embedding.tierSourceLabel")}
                  description={mode === "settings" ? t("knowledgeAdmin.embeddingDescription") : undefined}
                  actions={builtinAvailable ? (
                    <Button type="button" variant="outline" size="sm" disabled={setup.busy} onClick={() => setup.changeTier("builtin")}>
                      {t("settings.embedding.builtinRestore")}
                    </Button>
                  ) : undefined}
                >
                  <TierSelector setup={setup} />
                </PageSection>
                {setup.tier === "llm_gateway" ? (
                  <LLMGatewayReuseSection setup={setup} />
                ) : (
                  <StandaloneServiceSection setup={setup} />
                )}
              </>
            )}

            {setup.fieldError && (
              <p id="embedding-field-error" role="alert" className="text-xs text-destructive">
                {t(setup.fieldError.key, setup.fieldError.params)}
              </p>
            )}
            {!unifiedSave && saveErrorVisible && (
              <p role="alert" className="text-xs text-destructive">
                {formatError(setup.save.error, "settings.embedding.saveFailed")}
              </p>
            )}
          </form>
        </PageColumn>
      </div>

      {!unifiedSave && (setup.tier !== "builtin" || setup.dirty) && (
        <footer className="shrink-0 border-t border-border bg-background py-4" data-slot="embedding-save-footer">
          <PageColumn className={`flex flex-row items-center justify-between gap-4${embedded ? " max-w-none" : ""}`}>
            <span role="status" className="text-xs text-muted-foreground">
              {t(setup.dirty ? "settings.modelSettings.unsaved" : "settings.modelSettings.noChanges")}
              {mode === "settings" && setup.tier !== "builtin" && (
                <span className="ml-3 font-mono">{t("catalog.metadata.revision", { revision: String(setup.customRevision) })}</span>
              )}
            </span>
            <div className="flex items-center gap-2">
              <Button type="button" variant="outline" disabled={!setup.dirty || setup.busy} onClick={setup.cancel}>
                {t("common.cancel")}
              </Button>
              <SaveButton pending={setup.save.isPending} form="embedding-configuration" disabled={!setup.dirty || setup.busy}>
                {t("settings.embedding.saveAll")}
              </SaveButton>
            </div>
          </PageColumn>
        </footer>
      )}

      <AlertDialog
        open={Boolean(setup.pendingConfirmation)}
        title={t("settings.embedding.dimensionChangeTitle")}
        description={setup.pendingConfirmation ? t("settings.embedding.dimensionChangeDescription", {
          articles: setup.pendingConfirmation.articles,
          from: setup.pendingConfirmation.from,
          to: setup.pendingConfirmation.to,
        }) : ""}
        cancelLabel={t("common.cancel")}
        actionLabel={t("settings.embedding.dimensionChangeConfirm")}
        actionVariant="default"
        busy={setup.save.isPending}
        onCancel={() => setup.setPendingConfirmation(null)}
        onAction={() => setup.save.mutate(true)}
      />
    </div>
  );
}

function BuiltinActivePanel({ setup, onOverride }: { setup: EmbeddingSettings; onOverride: () => void }) {
  const { t } = useI18n();
  const model = setup.options.data?.builtin.models[0];
  return (
    <div className="flex flex-wrap items-center justify-between gap-4 rounded-xl border border-border bg-surface-subtle px-5 py-4" data-slot="embedding-builtin-status">
      <div className="grid gap-1">
        <p role="status" className="flex items-center gap-2 text-sm font-medium">
          <CircleCheck className="size-4 text-success" aria-hidden="true" />
          {t("knowledgeAdmin.builtinEnabled")}
        </p>
        {model && (
          <p className="font-mono text-xs text-muted-foreground">
            {t("settings.embedding.builtinDimensionSummary", { modelId: model.modelId, dimension: model.embeddingDimension })}
          </p>
        )}
      </div>
      <Button type="button" variant="outline" size="sm" disabled={setup.busy} onClick={onOverride}>
        {t("settings.embedding.builtinSwitchToOther")}
      </Button>
    </div>
  );
}

function TierSelector({ setup }: { setup: EmbeddingSettings }) {
  const { t } = useI18n();
  const hasLLMGateways = setup.availableLLMGateways.length > 0;
  return (
    <RadioGroup
      aria-label={t("settings.embedding.tierSourceLabel")}
      value={setup.tier}
      disabled={setup.busy}
      onValueChange={value => setup.changeTier(value as "llm_gateway" | "standalone")}
      className="grid grid-cols-2 gap-3"
    >
      <RadioGroupChoice
        value="llm_gateway"
        disabled={!hasLLMGateways || setup.busy}
        className="h-auto items-start rounded-xl border border-border bg-background p-4"
      >
        <div className="grid gap-1 text-left whitespace-normal">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-sm font-medium text-foreground">{t("settings.embedding.tierLLMGateway")}</span>
            <Badge tone="info">{t("settings.embedding.tierLLMGatewayRecommended")}</Badge>
          </div>
          <span className="text-xs leading-5 text-muted-foreground">
            {t(hasLLMGateways ? "settings.embedding.tierLLMGatewayHelp" : "settings.embedding.noLLMGatewayHelp")}
          </span>
        </div>
      </RadioGroupChoice>
      <RadioGroupChoice
        value="standalone"
        disabled={setup.busy}
        className="h-auto items-start rounded-xl border border-border bg-background p-4"
      >
        <div className="grid gap-1 text-left whitespace-normal">
          <span className="text-sm font-medium text-foreground">{t("settings.embedding.tierStandalone")}</span>
          <span className="text-xs leading-5 text-muted-foreground">{t("settings.embedding.tierStandaloneHelp")}</span>
        </div>
      </RadioGroupChoice>
    </RadioGroup>
  );
}

function LLMGatewayReuseSection({ setup }: { setup: EmbeddingSettings }) {
  const { t } = useI18n();
  const gateway = setup.selectedLLMGateway;
  const maas = isMaaSGateway(gateway);
  const consoleUrl = setup.maasStatus.data?.consoleUrl;
  const hasSafeConsoleUrl = Boolean(consoleUrl && /^https?:\/\//i.test(consoleUrl));
  const gatewayOptions = setup.availableLLMGateways.map(item => ({
    value: item.id,
    label: isMaaSGateway(item) ? `${item.name} · ${t("settings.embedding.maasGatewayBadge")}` : item.name,
  }));
  const modelOptions = setup.llmModelChoices.map(item => ({ value: item.modelId, label: item.modelId }));

  return (
    <PageSection variant="plain" title={t("settings.embedding.tierLLMGateway")} description={t("settings.embedding.tierLLMGatewayHelp")}>
      <PageFormGrid columns={2} className="max-w-4xl">
        <PageFormField label={t("settings.embedding.selectLLMGateway")} htmlFor="embedding-llm-gateway">
          <SelectControl
            ariaLabel={t("settings.embedding.selectLLMGateway")}
            value={setup.llmGatewayId}
            placeholder={t("settings.embedding.selectLLMGatewayPlaceholder")}
            options={gatewayOptions}
            disabled={setup.busy}
            onChange={setup.changeLLMGateway}
          />
        </PageFormField>
        {gateway && (
          <PageFormField
            label={t(maas ? "settings.embedding.maasModelLabel" : "settings.embedding.externalModelLabel")}
            htmlFor="embedding-llm-model"
            hint={t(maas ? "settings.embedding.maasModelHelp" : "settings.embedding.externalModelHelp")}
          >
            {maas ? (
              <div className="flex items-center gap-2">
                <div className="min-w-0 flex-1">
                  <SelectControl
                    ariaLabel={t("settings.embedding.maasModelLabel")}
                    value={setup.llmModelId}
                    placeholder={t("knowledge.platformKnowledgeModelSettingsPage.selectTheEmbeddingGatewayModel")}
                    options={modelOptions}
                    disabled={setup.busy || setup.llmCatalog.isPending || modelOptions.length === 0}
                    onChange={setup.setLLMModelId}
                  />
                </div>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={setup.busy || setup.llmCatalog.isFetching}
                  onClick={() => void setup.llmCatalog.refetch()}
                >
                  <RefreshCw className="size-3.5" aria-hidden="true" />
                  {t("settings.embedding.refreshCatalog")}
                </Button>
              </div>
            ) : (
              <div className="flex items-center gap-2" data-field="embedding-llm-model">
                <div className="min-w-0 flex-1">
                  <EditableCombobox
                    ariaLabel={t("settings.embedding.externalModelLabel")}
                    value={setup.llmModelId}
                    placeholder={t("settings.embedding.externalModelPlaceholder")}
                    emptyText={t("settings.embedding.emptyModelCandidates")}
                    options={modelOptions}
                    disabled={setup.busy}
                    invalid={setup.fieldError?.field === "llmModelId"}
                    describedBy={setup.fieldError?.field === "llmModelId" ? "embedding-field-error" : undefined}
                    onChange={setup.setLLMModelId}
                  />
                </div>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={setup.busy || !setup.llmModelId.trim()}
                  onClick={() => setup.probe.mutate(undefined)}
                >
                  {t(setup.probe.isPending ? "settings.embeddingGatewaySettingsPage.detecting" : "settings.embeddingGatewaySettingsPage.detectVectorDimensions")}
                </Button>
              </div>
            )}
          </PageFormField>
        )}
      </PageFormGrid>

      {maas && !setup.llmCatalog.isPending && setup.llmModelChoices.length === 0 && (
        <Alert variant="warning" className="mt-4 max-w-4xl">
          <Info aria-hidden="true" />
          <AlertTitle>{t("settings.embedding.maasNoModelsTitle")}</AlertTitle>
          <AlertDescription className="flex flex-wrap items-center justify-between gap-3">
            <span>{t("settings.embedding.maasNoModelsHelp")}</span>
            <div className="flex items-center gap-2">
              {hasSafeConsoleUrl && (
                <Button asChild type="button" variant="outline" size="sm">
                  <a href={consoleUrl} target="_blank" rel="noreferrer noopener">
                    <ExternalLink className="size-3.5" aria-hidden="true" />
                    {t("settings.embedding.openMaasConsole")}
                  </a>
                </Button>
              )}
              <Button type="button" variant="outline" size="sm" onClick={() => setup.changeTier("standalone")}>
                {t("settings.embedding.switchToStandalone")}
              </Button>
            </div>
          </AlertDescription>
        </Alert>
      )}

      {!maas && setup.llmCatalog.isError && (
        <p role="status" className="mt-3 text-xs text-muted-foreground">
          {t("settings.embedding.llmCatalogUnavailable")}
        </p>
      )}

      {setup.probe.isSuccess && (
        <p role="status" className="mt-3 text-xs text-muted-foreground">
          {t("settings.embedding.detectedSingleDimension", { modelId: setup.probe.data.modelId, dimension: setup.probe.data.dimension })}
        </p>
      )}

      {setup.probe.isError && !maas && (
        <Alert variant="destructive" className="mt-4 max-w-4xl">
          <AlertTitle>{t("settings.embeddingGatewaySettingsPage.vectorDimensionVerificationFailedCheckTheModelKeyUrl")}</AlertTitle>
          <AlertDescription className="flex flex-wrap items-center justify-between gap-3">
            <span>{t("settings.embedding.probeUnsupportedSwitchStandalone")}</span>
            <Button type="button" variant="outline" size="sm" onClick={() => setup.changeTier("standalone")}>
              {t("settings.embedding.switchToStandalone")}
            </Button>
          </AlertDescription>
        </Alert>
      )}

      {setup.activeModelId && setup.activeDimension && !setup.probe.isSuccess && (
        <p className="mt-3 font-mono text-xs text-muted-foreground">
          {t("settings.embedding.builtinDimensionSummary", { modelId: setup.activeModelId, dimension: setup.activeDimension })}
        </p>
      )}
    </PageSection>
  );
}

function StandaloneServiceSection({ setup }: { setup: EmbeddingSettings }) {
  const { t } = useI18n();
  const modelOptions = setup.standaloneCandidates.map(id => ({ value: id, label: id }));
  const fieldProps = (field: "baseUrl" | "headerKey" | "headerValue", id: string) => ({
    id,
    "aria-invalid": setup.fieldError?.field === field || undefined,
    "aria-describedby": setup.fieldError?.field === field ? "embedding-field-error" : undefined,
  });

  return (
    <PageSection variant="plain" title={t("settings.embedding.tierStandalone")} description={t("settings.embedding.tierStandaloneHelp")}>
      <PageFormGrid columns={2} className="max-w-4xl">
        <PageFormField
          className="@xl:col-span-2"
          htmlFor="embedding-standalone-url"
          label={t("knowledgeAdmin.endpoint")}
          hint={t("settings.embeddingGatewaySettingsPage.supportsOpenaiCompatibleV1EmbeddingsItCanUseThe")}
        >
          <Input
            {...fieldProps("baseUrl", "embedding-standalone-url")}
            inputMode="url"
            type="url"
            autoCapitalize="none"
            spellCheck={false}
            disabled={setup.busy}
            value={setup.baseUrl}
            onChange={event => setup.setBaseUrl(event.target.value)}
            placeholder="https://embedding.example.com/v1"
          />
        </PageFormField>

        <PageFormField
          htmlFor="embedding-header-key"
          label={t("settings.embedding.headerKey")}
          hint={t("settings.embedding.headerKeyHelp")}
        >
          <Input
            {...fieldProps("headerKey", "embedding-header-key")}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            disabled={setup.busy || (setup.customRevision > 0 && !setup.credentials.isSuccess)}
            value={setup.headerKey}
            onChange={event => setup.setHeaderKey(event.target.value)}
            placeholder={t("settings.embedding.headerKeyPlaceholder")}
          />
        </PageFormField>

        <PageFormField
          htmlFor="embedding-header-value"
          label={t("settings.embedding.headerValue")}
          hint={t("settings.embedding.headerValueHelp")}
        >
          <div className="flex items-center gap-2">
            <Input
              {...fieldProps("headerValue", "embedding-header-value")}
              type={setup.revealSecret ? "text" : "password"}
              autoComplete="new-password"
              autoCapitalize="none"
              spellCheck={false}
              disabled={setup.busy || (setup.customRevision > 0 && !setup.credentials.isSuccess)}
              value={setup.headerValue}
              onChange={event => setup.setHeaderValue(event.target.value)}
              placeholder={setup.canReuseStandaloneCredential ? t("knowledgeAdmin.configured") : t("knowledgeAdmin.authValue")}
            />
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={t(setup.revealSecret ? "knowledgeAdmin.hideValue" : "knowledgeAdmin.showValue")}
              aria-pressed={setup.revealSecret}
              disabled={setup.busy}
              onClick={() => setup.setRevealSecret(current => !current)}
            >
              {setup.revealSecret ? <EyeOff aria-hidden="true" /> : <Eye aria-hidden="true" />}
            </Button>
          </div>
        </PageFormField>

        <PageFormField
          className="@xl:col-span-2"
          label={t("settings.embedding.externalModelLabel")}
          hint={t("settings.embedding.standaloneModelHelp")}
        >
          <div className="flex items-center gap-2" data-field="embedding-standalone-model">
            <div className="min-w-0 flex-1">
              <EditableCombobox
                ariaLabel={t("settings.embedding.externalModelLabel")}
                value={setup.standaloneModelId}
                placeholder={t("settings.embedding.externalModelPlaceholder")}
                emptyText={t("settings.embedding.emptyModelCandidates")}
                options={modelOptions}
                disabled={setup.busy}
                invalid={setup.fieldError?.field === "modelId"}
                describedBy={setup.fieldError?.field === "modelId" ? "embedding-field-error" : undefined}
                onChange={setup.setStandaloneModelId}
              />
            </div>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={setup.busy}
              onClick={() => setup.discover.mutate()}
            >
              {t(setup.discover.isPending ? "settings.embedding.loadingModels" : "settings.embedding.loadModels")}
            </Button>
          </div>
        </PageFormField>
      </PageFormGrid>

      {setup.credentials.isError && (
        <div className="mt-3 flex items-center gap-3">
          <p role="alert" className="text-xs text-destructive">{t("settings.embeddingGatewaySettingsPage.unableToLoadStatus")}</p>
          <Button type="button" variant="outline" size="sm" onClick={() => void setup.credentials.refetch()}>{t("common.retry")}</Button>
        </div>
      )}

      {setup.discoveryFeedback && (
        <p role="status" className="mt-3 text-xs text-muted-foreground">
          {setup.discoveryFeedback.kind === "single"
            ? t("settings.embedding.loadedSingleModel", { modelId: setup.discoveryFeedback.modelId ?? "" })
            : setup.discoveryFeedback.kind === "multiple"
              ? t("settings.embedding.loadedMultipleModels", { count: setup.discoveryFeedback.count ?? 0 })
              : t("settings.embedding.modelsEndpointUnsupported")}
        </p>
      )}

      {setup.activeModelId && setup.activeDimension && (
        <p className="mt-3 font-mono text-xs text-muted-foreground">
          {t("settings.embedding.builtinDimensionSummary", { modelId: setup.activeModelId, dimension: setup.activeDimension })}
        </p>
      )}
    </PageSection>
  );
}
