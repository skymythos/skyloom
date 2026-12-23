import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { connectorEventsService, connectorEventsServiceSave } from "../api/generated/connector-events/connector-events";
import { ApiClientError } from "../api/errors";
import { PageField, PageFormField } from "../components/product/page";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { SaveButton } from "../components/ui/save-button";
import { useI18n } from "../components/use-i18n";
import { useSettingsMutation } from "../lib/settings-mutation";
import type { OnboardingSaveAction } from "./onboarding-save-action";

export const webhookServiceSaveKey = ["connector-events", "service-save"] as const;
const serviceKey = ["connector-events", "service"] as const;

export function PlatformWebhookService({ onActionChange }: { onActionChange?: (action: OnboardingSaveAction | null) => void }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const query = useQuery({ queryKey: serviceKey, queryFn: async () => (await connectorEventsService()).data, retry: false });
  const [draft, setDraft] = useState<{ publicBaseUrl: string; consolePublicBaseUrl: string; revision: number } | null>(null);
  const invalidateAddresses = () => {
    void client.invalidateQueries({ queryKey: ["connector-events"], predicate: item => item.queryKey[1] !== "service" });
    void client.invalidateQueries({ predicate: item => item.queryKey[0] === "fusion-agents" && ["trigger", "event-connectors"].includes(String(item.queryKey[2])) });
  };
  const save = useSettingsMutation({
    mutationKey: webhookServiceSaveKey,
    meta: { feedback: { error: "inline", ...(onActionChange ? { success: false as const } : {}) } },
    mutationFn: async () => {
      if (!query.data || query.isError || query.isFetching) throw new Error("webhook_service_unavailable");
      return (await connectorEventsServiceSave({ publicBaseUrl: draft?.publicBaseUrl ?? query.data.publicBaseUrl, consolePublicBaseUrl: draft?.consolePublicBaseUrl ?? query.data.consolePublicBaseUrl, expectedRevision: draft?.revision ?? query.data.revision })).data;
    },
    onSuccess: data => {
      client.setQueryData(serviceKey, data);
      setDraft(null);
      invalidateAddresses();
    },
  });
  const disabled = !query.data || query.isError || query.isFetching || save.isPending || save.isError;
  const { mutateAsync } = save;
  useEffect(() => {
    onActionChange?.({ section: "webhook", disabled, submit: async () => { await mutateAsync(); } });
    return () => onActionChange?.(null);
  }, [onActionChange, disabled, mutateAsync]);
  const reload = async () => { const result = await query.refetch(); if (!result.isError && result.data) { setDraft(current => current ? { ...current, revision: result.data.revision } : null); save.reset(); invalidateAddresses(); } };
  if (query.isPending) return <p role="status">{t("common.loading")}</p>;
  if (!query.data) return <div role="alert">{t("connectors.events.loadFailed")} <Button variant="outline" onClick={() => void reload()}>{t("common.retry")}</Button></div>;
  return <div className="space-y-4">
    <PageField label={t("connectors.webhook.listen")}><code>{query.data.listenAddress || "—"}</code></PageField>
    <PageFormField htmlFor="console-public-base" label={t("connectors.webhook.consolePublicBase")} hint={t("connectors.webhook.consoleHint")}><Input id="console-public-base" value={draft?.consolePublicBaseUrl ?? query.data.consolePublicBaseUrl} onChange={event => setDraft(current => ({ publicBaseUrl: current?.publicBaseUrl ?? query.data.publicBaseUrl, consolePublicBaseUrl: event.target.value, revision: current?.revision ?? query.data.revision }))} disabled={save.isPending} /></PageFormField>
    <PageFormField htmlFor="webhook-public-base" label={t("connectors.webhook.publicBase")} hint={t("connectors.webhook.serviceHint")}><Input id="webhook-public-base" value={draft?.publicBaseUrl ?? query.data.publicBaseUrl} onChange={event => setDraft(current => ({ publicBaseUrl: event.target.value, consolePublicBaseUrl: current?.consolePublicBaseUrl ?? query.data.consolePublicBaseUrl, revision: current?.revision ?? query.data.revision }))} disabled={save.isPending} /></PageFormField>
    {(query.isError || save.isError) && <div role="alert" className="flex items-center gap-2 text-xs text-destructive">{t(query.isError ? "connectors.events.loadFailed" : save.error instanceof ApiClientError && save.error.status === 409 ? "connectors.webhook.conflict" : "connectors.webhook.saveFailed")} <Button variant="outline" size="sm" disabled={query.isFetching} onClick={() => void reload()}>{t("common.retry")}</Button></div>}
    {!onActionChange && <div className="flex justify-end border-t border-border pt-4"><SaveButton pending={save.isPending} disabled={disabled || draft === null || (draft.publicBaseUrl === query.data.publicBaseUrl && draft.consolePublicBaseUrl === query.data.consolePublicBaseUrl)} onClick={() => save.mutate()}>{t("common.save")}</SaveButton></div>}
  </div>;
}
