import { useState, type FormEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  useConsolePreferences,
  type ChatDetailMode,
  type ConsoleLanguage,
  type ConsoleTheme,
} from "../components/console-preferences";
import { PageColumn, PageFormField, PageFormGrid, PageFrame, PageHeader, PageSection, PageState } from "../components/product/page";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { SaveButton } from "../components/ui/save-button";
import { Switch } from "../components/ui/switch";
import { ToggleGroup, ToggleGroupItem } from "../components/ui/toggle-group";
import { useI18n } from "../components/use-i18n";
import {
  AccountExecutionPreferencesSettings,
  useAccountExecutionPreferencesDraft,
  type ExecutionPreferenceOverrides,
} from "../components/account-execution-preferences-settings";
import { updateChatExecutionPreferences } from "../api/chat-execution-preferences";
import { getAccountProfile, saveAccountProfile } from "../lib/http-api";
import { prepareLocale } from "../lib/i18n";
import { useSettingsMutation } from "../lib/settings-mutation";
import type { AccountProfile } from "../lib/types";

export function AccountPreferencesPage() {
  const { t } = useI18n();
  const profile = useQuery({ queryKey: ["account", "profile"], queryFn: getAccountProfile, retry: false });
  return <PageFrame><PageColumn className="gap-6">
    <PageHeader breadcrumb={t("catalog.paired.productShell.personalAccount")} title={t("account.personalPreferences")} description={t("account.personalPreferencesDescription")} />
    {profile.isError && !profile.data ? (
      <PageState kind="error" title={t("account.loadFailed")} action={<Button variant="outline" onClick={() => { void profile.refetch(); }}>{t("common.retry")}</Button>} />
    ) : profile.data ? (
      <PreferencesForm key={profile.data.userId} value={profile.data} />
    ) : (
      <PageState kind="loading" title={t("account.loading")} />
    )}
  </PageColumn></PageFrame>;
}

type PreferenceOverrides = {
  language?: ConsoleLanguage;
  theme?: ConsoleTheme;
  chatDetailMode?: ChatDetailMode;
  composerPredictionsEnabled?: boolean;
  gitCloneTimeoutMinutes?: string;
  execution: ExecutionPreferenceOverrides;
};

const EMPTY_OVERRIDES: PreferenceOverrides = { execution: {} };

function timeoutTextFromProfile(profile: AccountProfile): string {
  return profile.gitCloneTimeoutMinutes == null || profile.gitCloneTimeoutMinutes === 0
    ? ""
    : String(profile.gitCloneTimeoutMinutes);
}

function normalizeTimeoutText(raw: string): string {
  const timeout = raw.trim();
  const minutes = Number(timeout);
  return timeout !== "" && Number.isInteger(minutes) && minutes >= 1 && minutes <= 1440 ? String(minutes) : timeout;
}

function isValidGitCloneTimeout(value: string): boolean {
  if (value.trim() === "") return true;
  if (!/^\d+$/.test(value.trim())) return false;
  const minutes = Number(value);
  return Number.isInteger(minutes) && minutes >= 1 && minutes <= 1440;
}

function hasAnyDraft(overrides: PreferenceOverrides, executionDirty: boolean): boolean {
  return executionDirty
    || overrides.language !== undefined
    || overrides.theme !== undefined
    || overrides.chatDetailMode !== undefined
    || overrides.composerPredictionsEnabled !== undefined
    || overrides.gitCloneTimeoutMinutes !== undefined;
}

function computeProfileDirtyFields(
  value: AccountProfile,
  savedLanguage: ConsoleLanguage,
  savedChatDetailMode: ChatDetailMode,
  overrides: PreferenceOverrides,
) {
  const nextLanguage = overrides.language ?? savedLanguage;
  const nextChatDetailMode = overrides.chatDetailMode ?? savedChatDetailMode;
  const baselineTimeout = timeoutTextFromProfile(value);
  const rawTimeout = overrides.gitCloneTimeoutMinutes ?? baselineTimeout;
  const normalizedTimeout = normalizeTimeoutText(rawTimeout);
  const languageChanged = nextLanguage !== savedLanguage;
  const chatDetailChanged = nextChatDetailMode !== savedChatDetailMode;
  const timeoutChanged = normalizedTimeout !== baselineTimeout;
  return {
    nextLanguage,
    nextChatDetailMode,
    rawTimeout,
    normalizedTimeout,
    languageChanged,
    chatDetailChanged,
    timeoutChanged,
    profileDirty: languageChanged || chatDetailChanged || timeoutChanged,
  };
}

function PreferencesForm({ value }: { value: AccountProfile }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const {
    language,
    theme,
    setTheme,
    setLanguage,
    chatDetailMode,
    setChatDetailMode,
    composerPredictionsEnabled,
    setComposerPredictionsEnabled,
  } = useConsolePreferences();

  const [overrides, setOverrides] = useState<PreferenceOverrides>(EMPTY_OVERRIDES);
  const executionModel = useAccountExecutionPreferencesDraft(overrides.execution);

  const profileChanges = computeProfileDirtyFields(value, language, chatDetailMode, overrides);
  const nextTheme = overrides.theme ?? theme;
  const nextPredictions = overrides.composerPredictionsEnabled ?? composerPredictionsEnabled;
  const themeChanged = nextTheme !== theme;
  const predictionsChanged = nextPredictions !== composerPredictionsEnabled;
  const timeoutInvalid = !isValidGitCloneTimeout(profileChanges.rawTimeout);

  const hasDraft = hasAnyDraft(overrides, executionModel.dirty);
  const dirty = profileChanges.profileDirty || themeChanged || predictionsChanged || executionModel.dirty;

  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    scope: { id: "account-preferences" },
    mutationFn: async () => {
      if (profileChanges.languageChanged) {
        await prepareLocale(profileChanges.nextLanguage);
      }
      let nextSavedProfile: AccountProfile | undefined;
      if (profileChanges.profileDirty) {
        const latest = client.getQueryData<AccountProfile>(["account", "profile"]);
        const base = latest?.userId === value.userId ? latest : value;
        const timeout = profileChanges.normalizedTimeout;
        nextSavedProfile = await saveAccountProfile({
          profile: {
            ...base,
            ...(profileChanges.languageChanged ? { language: profileChanges.nextLanguage } : {}),
            ...(profileChanges.chatDetailChanged ? { chatDetailMode: profileChanges.nextChatDetailMode } : {}),
            ...(profileChanges.timeoutChanged ? { gitCloneTimeoutMinutes: timeout === "" ? 0 : Number(timeout) } : {}),
          },
          expectedRevision: base.revision,
          expectedUserRevision: base.userRevision,
        });
        client.setQueryData(["account", "profile"], nextSavedProfile);
        void client.invalidateQueries({ queryKey: ["auth", "me"] });
      }

      if (executionModel.pendingRequests.length > 0) {
        for (const request of executionModel.pendingRequests) {
          const savedExecution = await updateChatExecutionPreferences(request);
          executionModel.applySaved(savedExecution);
        }
      }

      if (themeChanged) setTheme(nextTheme);
      if (profileChanges.languageChanged) setLanguage(profileChanges.nextLanguage);
      if (profileChanges.chatDetailChanged) setChatDetailMode(profileChanges.nextChatDetailMode);
      if (predictionsChanged) setComposerPredictionsEnabled(nextPredictions);
      return nextSavedProfile;
    },
    onError: () => {
      void client.invalidateQueries({ queryKey: ["account", "profile"] });
    },
    onSuccess: () => {
      setOverrides(EMPTY_OVERRIDES);
    },
  });

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (dirty && !timeoutInvalid && !save.isPending) save.mutate();
  };

  return (
    <form id="account-preferences-form" className="grid min-w-0 gap-6" onSubmit={submit} aria-label={t("account.preferencesForm")}>
      <PageSection title={t("account.interfaceAndAppearance")} description={t("account.preferencesDescription")}>
        <PageFormGrid columns={2}>
          <PageFormField label={t("account.languageLabel")}>
            <ToggleGroup
              type="single"
              aria-label={t("account.languageLabel")}
              value={profileChanges.nextLanguage}
              disabled={save.isPending}
              onValueChange={(next) => {
                if (!next) return;
                save.reset();
                setOverrides(current => ({ ...current, language: next === language ? undefined : (next as ConsoleLanguage) }));
              }}
            >
              <ToggleGroupItem value="zh-CN">{t("language.zhCN")}</ToggleGroupItem>
              <ToggleGroupItem value="en">{t("language.en")}</ToggleGroupItem>
            </ToggleGroup>
          </PageFormField>
          <PageFormField label={t("account.themeLabel")}>
            <ToggleGroup
              type="single"
              aria-label={t("account.themeLabel")}
              value={nextTheme}
              disabled={save.isPending}
              onValueChange={(next) => {
                if (!next) return;
                save.reset();
                setOverrides(current => ({ ...current, theme: next === theme ? undefined : (next as ConsoleTheme) }));
              }}
            >
              {(["light", "dark", "system"] as const).map(item => <ToggleGroupItem key={item} value={item}>{t(`theme.${item}`)}</ToggleGroupItem>)}
            </ToggleGroup>
          </PageFormField>
        </PageFormGrid>
      </PageSection>

      <PageSection title={t("account.chatAndInteraction")} description={t("account.chatAndInteractionDescription")}>
        <PageFormGrid columns={2}>
          <PageFormField label={t("account.chatDetailModeLabel")} hint={t("account.chatDetailModeHint")}>
            <ToggleGroup
              type="single"
              aria-label={t("account.chatDetailModeLabel")}
              value={profileChanges.nextChatDetailMode}
              disabled={save.isPending}
              onValueChange={(next) => {
                if (!next) return;
                save.reset();
                setOverrides(current => ({ ...current, chatDetailMode: next === chatDetailMode ? undefined : (next as ChatDetailMode) }));
              }}
            >
              <ToggleGroupItem value="verbose">{t("account.chatDetailMode.verbose")}</ToggleGroupItem>
              <ToggleGroupItem value="default">{t("account.chatDetailMode.default")}</ToggleGroupItem>
            </ToggleGroup>
          </PageFormField>
          <PageFormField label={t("chat.composer.predictionSetting")} hint={t("chat.composer.predictionSettingHint")}>
            <Switch
              aria-label={t("chat.composer.predictionSetting")}
              checked={nextPredictions}
              disabled={save.isPending}
              onCheckedChange={(checked) => {
                save.reset();
                setOverrides(current => ({
                  ...current,
                  composerPredictionsEnabled: checked === composerPredictionsEnabled ? undefined : checked,
                }));
              }}
            />
          </PageFormField>
        </PageFormGrid>
      </PageSection>

      <AccountExecutionPreferencesSettings
        model={executionModel}
        overrides={overrides.execution}
        disabled={save.isPending}
        onChange={(execution) => {
          save.reset();
          setOverrides(current => ({ ...current, execution }));
        }}
      />

      <PageSection title={t("account.gitCloneTimeoutSection")}>
        <PageFormGrid columns={2}>
          <PageFormField label={t("account.gitCloneTimeoutLabel")} htmlFor="preferences-git-clone-timeout" hint={t("account.gitCloneTimeoutHint")}>
            <Input
              id="preferences-git-clone-timeout"
              type="number"
              min={1}
              max={1440}
              step={1}
              placeholder={t("account.gitCloneTimeoutDefault")}
              value={profileChanges.rawTimeout}
              disabled={save.isPending}
              aria-invalid={timeoutInvalid}
              aria-describedby={timeoutInvalid ? "preferences-git-clone-timeout-error" : undefined}
              onChange={(event) => {
                save.reset();
                const next = event.target.value;
                setOverrides(current => ({
                  ...current,
                  gitCloneTimeoutMinutes: next === timeoutTextFromProfile(value) ? undefined : next,
                }));
              }}
            />
            {timeoutInvalid && <p id="preferences-git-clone-timeout-error" className="text-xs text-destructive">{t("account.gitCloneTimeoutInvalid")}</p>}
          </PageFormField>
        </PageFormGrid>
      </PageSection>

      <div className="flex flex-wrap items-center justify-end gap-3">
        {save.isError && <p role="alert" className="mr-auto text-xs text-destructive">{t("account.preferencesSaveFailed")}</p>}
        <Button
          type="button"
          variant="outline"
          disabled={!hasDraft || save.isPending}
          onClick={() => { setOverrides(EMPTY_OVERRIDES); save.reset(); }}
        >
          {t("account.resetChanges")}
        </Button>
        <SaveButton type="submit" pending={save.isPending} disabled={!dirty || timeoutInvalid}>
          {t("account.savePreferences")}
        </SaveButton>
      </div>
    </form>
  );
}
