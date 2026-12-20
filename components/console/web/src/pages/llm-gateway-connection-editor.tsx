import { useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useSettingsMutation } from "../lib/settings-mutation";
import { SaveButton } from "../components/ui/save-button";
import { getPlatformLLMCredentials, saveLLMGateway, setPlatformLLMCredential } from "../lib/http-api";
import type { LLMGateway } from "../lib/types";
import { createRequestId } from "../lib/request-id";
import { invalidateLLMModelConsumers } from "../lib/llm-gateway-cache";
import { retainsMaaSSettingsDraft } from "../lib/platform-model-settings";
import { useSettingsDraftNavigation } from "../components/settings-draft-navigation";
import { useI18n } from "../components/use-i18n";
import { PageFormField, PageFormGrid } from "../components/product/page";
import { Button } from "../components/ui/button";
import { Drawer, DrawerContent, DrawerDescription, DrawerTitle } from "../components/ui/drawer";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { Switch } from "../components/ui/switch";
import { useLLMGatewayKeySettings } from "./llm-gateway-key-settings";
import { LLMGatewayAddressField } from "./llm-gateway-address-field";
import { GatewaySourcePicker, gatewayCatalogChoice, gatewayCatalogSources, type ExternalGatewaySource } from "./llm-gateway-source-picker";
import { useOnboardingScope } from "./use-onboarding-scope";

const apigoURL = "https://api.apigo.ai";
const defaults: Record<ExternalGatewaySource, string> = { apigo: apigoURL, openrouter: "https://openrouter.ai/api/v1", llmgateway: "https://api.llmgateway.io/v1", "new-api": "https://", "one-api": "https://", custom: "https://" };
const sameURL = (a: string, b: string) => a.trim().replace(/\/+$/, "") === b.trim().replace(/\/+$/, "");
const blank = (): LLMGateway => ({ id: `gateway-${createRequestId()}`, name: "", baseUrl: apigoURL, enabled: true, protocols: [], models: [], revision: 0 });

type Props = { visible?: boolean; gateway?: LLMGateway; ownerId: string; onClose: () => void; onSaved: (value: LLMGateway) => void };

function useGatewayConnectionEditor({ gateway, ownerId, onSaved }: Props) {
  const client = useQueryClient();
  const bindScope = useOnboardingScope(ownerId);
  const [baseline, setBaseline] = useState<LLMGateway>(gateway ?? blank);
  const [draft, setDraft] = useState(baseline);
  const [source, setSource] = useState<ExternalGatewaySource>(gatewayCatalogChoice(baseline.catalogType) ?? (sameURL(baseline.baseUrl, apigoURL) ? "apigo" : "custom"));
  const keySettings = useLLMGatewayKeySettings({ gatewayId: draft.id, catalogType: source, existing: baseline.revision > 0, ownerId });
  const [customURL, setCustomURL] = useState(source === "custom" ? baseline.baseUrl : "https://");
  const [apiKey, setAPIKey] = useState("");
  const [keyRevision, setKeyRevision] = useState<number>();
  const [requiresNewKey, setRequiresNewKey] = useState(false);
  const credentials = useQuery({ queryKey: ["admin", "llm-credentials", baseline.id], queryFn: () => getPlatformLLMCredentials(baseline.id), enabled: baseline.revision > 0, retry: false });
  const credential = credentials.data?.find(value => value.gatewayId === baseline.id);
  const changedAddress = !sameURL(draft.baseUrl, baseline.baseUrl);
  const reusable = !requiresNewKey && !changedAddress && credential?.configured && !credential.needsReauthorization;
  const gatewayDirty = draft.name !== baseline.name || !sameURL(draft.baseUrl, baseline.baseUrl) || draft.enabled !== baseline.enabled || (draft.catalogType ?? source) !== (baseline.catalogType ?? (sameURL(baseline.baseUrl, apigoURL) ? "apigo" : "custom"));
  const dirty = requiresNewKey || gatewayDirty || Boolean(apiKey) || keySettings.dirty;
  const invalidModels = changedAddress && draft.models.some(model => !Number.isSafeInteger(model.contextWindowTokens) || !Number.isSafeInteger(model.maxOutputTokens) || (model.contextWindowTokens ?? 0) <= 0 || (model.maxOutputTokens ?? 0) <= 0 || model.maxOutputTokens! > model.contextWindowTokens!);
  const metadataOnlyDisable = baseline.revision > 0 && draft.enabled === false && !changedAddress && !requiresNewKey && !apiKey.trim();
  const valid = !invalidModels && keySettings.valid && Boolean(draft.name.trim()) && /^https?:\/\/[^\s]+$/.test(draft.baseUrl.trim()) && (metadataOnlyDisable || Boolean(apiKey.trim() || reusable) && (!baseline.revision || credentials.isSuccess));
  const save = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationFn: async () => {
    const scopeGuard = bindScope();
    const guard = () => {
      scopeGuard();
      if (client.getQueryData<{ userId: string }>(["auth", "me"])?.userId !== ownerId) throw new Error("onboarding_scope_changed");
    };
    guard();
    if (keySettings.dirty && keySettings.enabled) await keySettings.verify();
    guard();
    const value = baseline.revision > 0 && !gatewayDirty ? baseline : await saveLLMGateway({ gateway: { id: draft.id, name: draft.name.trim(), baseUrl: draft.baseUrl.trim(), catalogType: draft.catalogType ?? source, enabled: draft.enabled, protocols: draft.protocols, models: draft.models }, expectedRevision: baseline.revision });
    guard();
    if (changedAddress || !baseline.revision) setRequiresNewKey(true);
    setBaseline(value);
    setDraft(value);
    client.setQueryData<LLMGateway[]>(["admin", "llm-gateways"], values => [...(values ?? []).filter(item => item.id !== value.id), value]);
    invalidateLLMModelConsumers(client);
    try {
      if (apiKey.trim()) {
        const savedCredential = await setPlatformLLMCredential({ gatewayId: value.id, apiKey: apiKey.trim(), expectedRevision: keyRevision ?? credential?.revision ?? 0 });
        client.setQueryData(["admin", "llm-credentials", value.id], [savedCredential]);
        guard();
        setAPIKey(""); setKeyRevision(undefined); setRequiresNewKey(false);
      }
      await keySettings.save(value.id);
      guard();
      return value;
    } finally {
      guard();
      await client.invalidateQueries({ queryKey: ["admin", "llm-credentials", value.id] });
      guard();
    }
  }, onSuccess: value => {
    invalidateLLMModelConsumers(client);
    onSaved(value);
  } });
  useSettingsDraftNavigation(dirty, save.isPending, undefined, retainsMaaSSettingsDraft);
  return { baseline, draft, setDraft, source, setSource, customURL, setCustomURL, apiKey, setAPIKey, setKeyRevision, credentials, credential, changedAddress, requiresNewKey, reusable, dirty, valid, save, keySettings, invalidModels };
}

export function LLMGatewayConnectionEditor({ gateway, ownerId, onClose, onSaved, visible = true }: Props) {
  const { t, formatError } = useI18n();
  const [confirmClose, setConfirmClose] = useState(false);
  const returnFocus = useRef<HTMLElement>(null);
  const { baseline, draft, setDraft, source, setSource, customURL, setCustomURL, apiKey, setAPIKey, setKeyRevision, credentials, credential, changedAddress, requiresNewKey, reusable, dirty, valid, save, keySettings, invalidModels } = useGatewayConnectionEditor({ gateway, ownerId, onClose, onSaved });
  const changeSource = (kind: ExternalGatewaySource) => {
    if (source === "custom") setCustomURL(draft.baseUrl);
    setSource(kind);
    setDraft(current => ({ ...current, catalogType: kind, baseUrl: kind === "custom" ? customURL : defaults[kind] }));
    // 清除明文，但重试继续使用首次输入时的凭据版本。
    setAPIKey(""); save.reset();
  };
  const requestClose = () => {
    if (save.isPending) return;
    if (dirty) setConfirmClose(true);
    else onClose();
  };
  const handleEscape = (event: KeyboardEvent) => {
    // 子浮层尚未完成注册时，父抽屉也只关闭放弃确认。
    if (confirmClose) { event.preventDefault(); setConfirmClose(false); }
    else if (save.isPending || dirty) { event.preventDefault(); requestClose(); }
  };
  return <><Drawer open={visible} onOpenChange={open => { if (!open) requestClose(); }}>
    <DrawerContent className="flex flex-col" onFocusCapture={event => { if (event.target instanceof HTMLElement && event.currentTarget.contains(event.target)) returnFocus.current = event.target; }} onEscapeKeyDown={handleEscape} onPointerDownOutside={event => { if (save.isPending || dirty) { event.preventDefault(); requestClose(); } }}>
      <header className="shrink-0 border-b border-border px-5 py-4"><DrawerTitle className="text-base font-semibold">{t(gateway ? "settings.maas.editGateway" : "settings.maas.addGateway")}</DrawerTitle><DrawerDescription className="mt-1 text-xs text-muted-foreground">{t("settings.maas.gatewayConnectionHelp")}</DrawerDescription></header>
      <form className="flex min-h-0 flex-1 flex-col" onSubmit={event => { event.preventDefault(); if (valid && dirty && !save.isPending) save.mutate(); }}>
        <div className="min-h-0 flex-1 space-y-5 overflow-y-auto p-5"><PageFormGrid columns={1}>
          <PageFormField htmlFor="gateway-name" label={t("settings.maas.gatewayName")}><Input id="gateway-name" value={draft.name} disabled={save.isPending} onChange={event => setDraft(current => ({ ...current, name: event.target.value }))} /></PageFormField>
          <PageFormField label={t("settings.maas.gatewaySource")}>
            <GatewaySourcePicker
              label={t("settings.maas.gatewaySource")}
              sources={gatewayCatalogSources}
              customLabel={t("settings.embedding.custom")}
              value={source}
              disabled={save.isPending}
              onValueChange={changeSource}
            />
          </PageFormField>
          <LLMGatewayAddressField
            id="gateway-url"
            type="url"
            value={draft.baseUrl}
            disabled={save.isPending}
            onValueChange={(baseUrl) => setDraft(current => ({ ...current, baseUrl }))}
          />
          <PageFormField htmlFor="gateway-key" label={t("settings.modelSettings.apiKey")} hint={requiresNewKey ? t("settings.maas.connectionKeyRequired") : changedAddress ? t("settings.modelSettings.connectionNeedsNewKey") : t("settings.llmGatewaySettingsPage.configuredKeyHidden")}><Input id="gateway-key" type="password" autoComplete="new-password" value={apiKey} placeholder={reusable ? t("settings.llmGatewaySettingsPage.configuredLeaveBlankToKeepTheCurrentKey") : t("settings.llmGatewaySettingsPage.enterGatewayKey")} disabled={save.isPending || baseline.revision > 0 && !credentials.isSuccess} onChange={event => { setAPIKey(event.target.value); if (event.target.value) setKeyRevision(current => current ?? credential?.revision ?? 0); }} /></PageFormField>
          <PageFormField htmlFor="gateway-enabled" label={t("settings.maas.enableGateway")}><Switch id="gateway-enabled" checked={draft.enabled !== false} disabled={save.isPending} onCheckedChange={enabled => setDraft(current => ({ ...current, enabled }))} /></PageFormField>
        </PageFormGrid>
        {invalidModels && <p role="alert" className="text-xs text-destructive">{t("modelRuntime.gatewayAddressRequiresCapacity")}</p>}
        {keySettings.view}
        {credentials.isError && <div className="flex items-center gap-3"><p role="alert" className="text-xs text-destructive">{t("settings.llmGatewaySettingsPage.unableToLoadKeyConfigurationStatusRefreshAndTry")}</p><Button type="button" variant="outline" size="sm" disabled={credentials.isFetching} onClick={() => void credentials.refetch()}>{t("common.retry")}</Button></div>}
        {save.isError && <p role="alert" className="text-xs text-destructive">{formatError(save.error, "settings.maas.connectionSaveFailed")}</p>}
        </div>
        <footer className="flex shrink-0 items-center justify-end gap-2 border-t border-border px-5 py-4"><Button type="button" variant="outline" disabled={save.isPending} onClick={onClose}>{t("common.cancel")}</Button><SaveButton pending={save.isPending} disabled={!dirty || !valid}>{t("settings.embedding.saveAll")}</SaveButton></footer>
      </form>
    </DrawerContent>
  </Drawer>
  {confirmClose && <Dialog open={visible} layer="nested" fallbackFocusRef={returnFocus} title={t("settings.settingsDraftNavigation.discardUnsavedSettings")} onClose={() => setConfirmClose(false)} footer={<><Button variant="outline" onClick={() => setConfirmClose(false)}>{t("settings.settingsDraftNavigation.continueEditing")}</Button><Button variant="destructive" onClick={onClose}>{t("settings.settingsDraftNavigation.discardChangesAndLeave")}</Button></>}><p className="text-sm leading-6 text-muted-foreground">{t("settings.settingsDraftNavigation.leavingWillClearUnsavedInputSavedConfigurationWillRemain")}</p></Dialog>}
  </>;
}
