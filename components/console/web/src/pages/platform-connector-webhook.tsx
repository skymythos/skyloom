import { useState } from "react";
import { useIsMutating, useQuery, useQueryClient } from "@tanstack/react-query";
import { Copy, Eye, EyeOff, Globe, Webhook } from "lucide-react";
import { copyTextOrThrow } from "../lib/clipboard";
import { ApiClientError } from "../api/errors";
import { connectorEventsAdminGet, connectorEventsAdminSave } from "../api/generated/connector-events/connector-events";
import type { ConnectorEventAdmin } from "../api/generated/models";
import { PageFormField, PageFormGrid } from "../components/product/page";
import { Button } from "../components/ui/button";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { SaveButton } from "../components/ui/save-button";
import { Switch } from "../components/ui/switch";
import { useI18n } from "../components/use-i18n";
import { sonnerNotifier } from "../lib/query-feedback";
import { useSettingsMutation } from "../lib/settings-mutation";
import { ConnectorInfoCard, ConnectorStatusBadge } from "./connectors/connector-dialog-chrome";
import { PlatformWebhookService, webhookServiceSaveKey } from "./platform-webhook-service";

const key = (id: string) => ["connector-events", "admin", id] as const;

export function WebhookConfiguration({ id, name, onClose }: { id: string; name: string; onClose: () => void }) {
  const { t } = useI18n();
  const query = useQuery({ queryKey: key(id), queryFn: async () => (await connectorEventsAdminGet({ connectorId: id })).data, retry: false, staleTime: 0, gcTime: 0 });
  const pending = useIsMutating({ mutationKey: ["connector-events", "save", id] }) > 0;
  return (
    <Dialog
      open
      title={`${name} · ${t("connectors.webhook.title")}`}
      description={t("connectors.webhook.description")}
      headerLeading={
        <span className="grid size-10 shrink-0 place-items-center rounded-xl border border-border-card bg-surface-subtle text-muted-foreground">
          <Webhook className="size-5" aria-hidden="true" />
        </span>
      }
      onClose={onClose}
      busy={pending}
      closeDisabled={pending}
      className="w-full max-w-2xl"
    >
      {query.isRefetchError && query.data && <p role="alert" className="text-xs text-destructive">{t("connectors.events.loadFailed")}</p>}
      {query.isPending ? <p role="status">{t("common.loading")}</p> : !query.data ? <div role="alert"><p>{t("connectors.events.loadFailed")}</p><Button variant="outline" onClick={() => void query.refetch()}>{t("common.retry")}</Button></div> : <WebhookForm key={id} data={query.data} stale={query.isRefetchError} refreshing={query.isFetching} name={name} onClose={onClose} reload={async () => { const result = await query.refetch(); return !result.isError; }} />}
    </Dialog>
  );
}

function WebhookForm({ data, stale, refreshing, name, onClose, reload }: { data: ConnectorEventAdmin; stale: boolean; refreshing: boolean; name: string; onClose: () => void; reload: () => Promise<boolean> }) {
  const { t, formatDateTime } = useI18n();
  const client = useQueryClient();
  const [enabled, setEnabled] = useState(data.enabled);
  const [showSecret, setShowSecret] = useState(false);
  const save = useSettingsMutation({ mutationKey: ["connector-events", "save", data.connectorId], meta: { feedback: { error: "inline" } }, mutationFn: async () => (await connectorEventsAdminSave({ connectorId: data.connectorId, enabled, expectedRevision: data.revision })).data, onSuccess: result => { client.setQueryData(key(data.connectorId), result); void client.invalidateQueries({ queryKey: ["connector-events", "connectors"] }); } });
  const status = data.ready ? "connectors.webhook.verified" : !data.connectorEnabled ? "connectors.webhook.connectorDisabled" : !data.enabled ? "connectors.webhook.disabled" : "connectors.webhook.waiting";
  const statusTone = data.ready ? "success" : !data.connectorEnabled || !data.enabled ? "warning" : "muted";
  if (!data.supported) return <p role="status" className="py-5 text-sm text-muted-foreground">{t("connectors.webhook.unsupported")}</p>;
  return <div className="space-y-4">
    <div className="space-y-3 rounded-xl border border-border-card bg-surface-subtle p-4">
      <div className="flex items-center justify-between gap-4">
        <span className="text-xs font-semibold text-foreground">{t("connectors.webhook.receive")}</span>
        <Switch aria-label={t("connectors.webhook.enable", { name })} checked={enabled} disabled={save.isPending} onCheckedChange={setEnabled} />
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          {!stale && <ConnectorStatusBadge tone={statusTone} label={t(status)} />}
          {!stale && data.verifiedAt && (
            <span className="text-xs text-muted-foreground">{t("connectors.webhook.verifiedAt")}: {formatDateTime(data.verifiedAt)}</span>
          )}
        </div>
        <Button type="button" variant="outline" size="sm" disabled={save.isPending || refreshing} onClick={async () => { if (await reload()) void client.invalidateQueries({ queryKey: ["connector-events", "connectors"] }); }}>{t("connectors.webhook.refresh")}</Button>
      </div>
    </div>
    <PageFormGrid>
      <PageFormField htmlFor="webhook-url" label={t("connectors.events.webhookUrl")} aside={<CopyValue value={data.webhookUrl} label={t("connectors.events.copyUrl")} />}><Input id="webhook-url" readOnly value={data.webhookUrl} className="font-mono text-xs" /></PageFormField>
      <PageFormField htmlFor="webhook-secret" label={t("connectors.events.secret")} hint={t("connectors.webhook.secretHint")} aside={data.secret && <><Button type="button" variant="ghost" size="xs" aria-label={t(showSecret ? "connectors.events.hideSecret" : "connectors.events.showSecret")} onClick={() => setShowSecret(!showSecret)}>{showSecret ? <EyeOff size={14} /> : <Eye size={14} />}</Button><CopyValue value={data.secret} label={t("connectors.events.copySecret")} /></>}>
        {data.secret ? <Input id="webhook-secret" readOnly type={showSecret ? "text" : "password"} autoComplete="off" value={data.secret} className="font-mono text-xs" /> : <p role="status" className="text-xs text-warning">{t("connectors.events.secretUnavailable")}</p>}
      </PageFormField>
    </PageFormGrid>
    <ConnectorInfoCard items={[{ text: t("connectors.webhook.setup") }]} />
    {save.isError && <div role="alert" className="flex items-center gap-2 text-xs text-destructive">{t(save.error instanceof ApiClientError && save.error.status === 409 ? "connectors.webhook.conflict" : "connectors.webhook.saveFailed")} <Button variant="outline" size="sm" onClick={async () => { if (await reload()) save.reset(); }}>{t("common.retry")}</Button></div>}
    <div className="flex justify-end gap-2 pt-2"><Button variant="outline" disabled={save.isPending} onClick={onClose}>{t("common.close")}</Button><SaveButton pending={save.isPending} disabled={enabled === data.enabled || save.isError} onClick={() => save.mutate()}>{t("common.save")}</SaveButton></div>
  </div>;
}

function CopyValue({ value, label }: { value: string; label: string }) {
  const { t } = useI18n();
  return <Button type="button" variant="ghost" size="xs" aria-label={label} disabled={!value} onClick={async () => { try { await copyTextOrThrow(value); sonnerNotifier.success(t("connectors.events.copied")); } catch { sonnerNotifier.error({ title: t("connectors.events.copyFailed") }); } }}><Copy size={14} /></Button>;
}

export function WebhookServiceDialog({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const pending = useIsMutating({ mutationKey: webhookServiceSaveKey }) > 0;
  return (
    <Dialog
      open
      title={t("connectors.webhook.service")}
      headerLeading={
        <span className="grid size-10 shrink-0 place-items-center rounded-xl border border-border-card bg-surface-subtle text-muted-foreground">
          <Globe className="size-5" aria-hidden="true" />
        </span>
      }
      onClose={onClose}
      busy={pending}
      closeDisabled={pending}
    >
      <PlatformWebhookService />
    </Dialog>
  );
}
