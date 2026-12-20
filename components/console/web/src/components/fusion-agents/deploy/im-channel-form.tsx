import { useEffect, useRef, useState } from "react";
import type { AutopilotChannelConfig, AutopilotIMChannelBinding, AutopilotManagedAgent } from "../../../api/generated/models";
import { useBindManagedAgentIM, useSetManagedAgentIMState, useUnbindManagedAgentIM } from "../../../lib/autopilot/queries";
import { describeError } from "../../../lib/query-feedback";
import { PageFormField, PageFormGrid } from "../../product/page";
import { AlertDialog } from "../../ui/alert-dialog";
import { Badge } from "../../ui/badge";
import { Button } from "../../ui/button";
import { Input } from "../../ui/input";
import { SelectControl } from "../../ui/select";
import { Switch } from "../../ui/switch";
import { useI18n } from "../../use-i18n";
import { EndpointCopyRow } from "./endpoint-copy-row";
import { isPrimaryIMIdField, persistedIMFieldValue } from "./im-platform-helpers";
import type { IMPlatform } from "./im-platforms";

export type ChannelDetail = { dirty: boolean; onBusyChange: (busy: boolean) => void; onSaveDraft?: () => void; savePending?: boolean };

function validVersion(value: number | undefined): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value > 0;
}

function imHealthTone(binding?: AutopilotIMChannelBinding): "success" | "destructive" | "info" | "muted" {
  if (!binding || !binding.enabled || binding.health === "disabled") return "muted";
  if (binding.health === "ready") return "success";
  if (binding.health === "degraded") return "destructive";
  return "info";
}

export function IMChannelForm({ workspaceId, draft, platform, binding, orgEnabled, orgLoading, orgError, detail, onPatchChannels, onEnsureDraftSaved, onAgentUpdated, onUnavailableUnbound }: {
  workspaceId: string;
  draft: AutopilotManagedAgent;
  platform?: IMPlatform;
  binding?: AutopilotIMChannelBinding;
  orgEnabled: boolean;
  orgLoading: boolean;
  orgError: boolean;
  detail?: ChannelDetail;
  onPatchChannels: (patch: Partial<AutopilotChannelConfig>) => void;
  onEnsureDraftSaved?: () => Promise<AutopilotManagedAgent | null>;
  onAgentUpdated: (agent: AutopilotManagedAgent) => void;
  onUnavailableUnbound: () => void;
}) {
  const { t } = useI18n();
  const [botNames, setBotNames] = useState<Record<string, string>>({});
  const [credentials, setCredentials] = useState<Record<string, Record<string, string>>>({});
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [confirmUnbind, setConfirmUnbind] = useState(false);
  const [busy, setBusy] = useState(false);
  const busyRef = useRef(false);
  const mountedRef = useRef(false);
  const busyCallbackRef = useRef(detail?.onBusyChange);
  const orgEnabledRef = useRef(orgEnabled);
  const canEnableRef = useRef(false);
  busyCallbackRef.current = detail?.onBusyChange;
  orgEnabledRef.current = orgEnabled;
  const canEnable = orgEnabled && !orgLoading && !orgError;
  canEnableRef.current = canEnable;
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (busyRef.current) {
        busyRef.current = false;
        busyCallbackRef.current?.(false);
      }
    };
  }, []);
  const bindMutation = useBindManagedAgentIM(workspaceId);
  const setStateMutation = useSetManagedAgentIMState(workspaceId);
  const unbindMutation = useUnbindManagedAgentIM(workspaceId);
  if (!platform) return null;

  const provider = platform.id;
  const botName = botNames[provider] ?? binding?.botName ?? "";
  const platformCredentials = credentials[provider];
  const fieldValue = (key: string) => platformCredentials && Object.prototype.hasOwnProperty.call(platformCredentials, key)
    ? platformCredentials[key] ?? ""
    : persistedIMFieldValue(provider, key, binding);
  const clearInputs = () => {
    setCredentials((previous) => {
      const next = { ...previous };
      delete next[provider];
      return next;
    });
    setBotNames((previous) => {
      const next = { ...previous };
      delete next[provider];
      return next;
    });
  };
  const begin = () => {
    if (!draft.id || detail?.dirty || busyRef.current) return false;
    busyRef.current = true;
    setBusy(true);
    setErrors((previous) => ({ ...previous, [provider]: "" }));
    detail?.onBusyChange(true);
    return true;
  };
  const finish = () => {
    if (!mountedRef.current) return;
    busyRef.current = false;
    setBusy(false);
    busyCallbackRef.current?.(false);
  };
  const onError = (err: unknown) => {
    if (mountedRef.current) setErrors((previous) => ({ ...previous, [provider]: describeError(err, { t }).message }));
  };
  const bind = async () => {
    if (!canEnableRef.current || busyRef.current) return;
    if ((!draft.id || detail?.dirty) && !onEnsureDraftSaved) return;
    busyRef.current = true;
    setBusy(true);
    setErrors((previous) => ({ ...previous, [provider]: "" }));
    detail?.onBusyChange(true);
    const values: Record<string, string> = {};
    for (const field of platform.fields) {
      const value = fieldValue(field.key);
      if (value) values[field.key] = value;
    }
    try {
      const savedAgent = (!draft.id || detail?.dirty) && onEnsureDraftSaved ? await onEnsureDraftSaved() : draft;
      if (!savedAgent?.id) return;
      const updated = await bindMutation.mutateAsync({ agentId: savedAgent.id, input: { provider, botName: botName.trim() || undefined, credentials: values } });
      if (mountedRef.current) { onAgentUpdated(updated); clearInputs(); }
    } catch (err) { onError(err); } finally { finish(); }
  };
  const toggle = async (enabled: boolean) => {
    if ((enabled && !canEnableRef.current) || !begin()) return;
    try {
      const updated = await setStateMutation.mutateAsync({ agentId: draft.id, provider, enabled });
      if (mountedRef.current) onAgentUpdated(updated);
    } catch (err) { onError(err); } finally { finish(); }
  };
  const unbind = async () => {
    if (!begin()) return;
    try {
      const updated = await unbindMutation.mutateAsync({ agentId: draft.id, provider });
      if (mountedRef.current) {
        onAgentUpdated(updated);
        clearInputs();
        setConfirmUnbind(false);
        if (detail && !orgEnabledRef.current) onUnavailableUnbound();
      }
    } catch (err) { onError(err); } finally { finish(); }
  };
  const writeDisabled = busy || Boolean(detail?.dirty);
  const hasOboMcp = (draft.mcpBindings ?? []).some((item) => item.credentialMode === "obo");
  const error = errors[provider];
  const pinnedVersion = validVersion(draft.channels.imPinnedVersion) ? draft.channels.imPinnedVersion
    : validVersion(draft.publishedVersion) ? draft.publishedVersion : 1;

  return (
    <div className="grid gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="grid gap-0.5">
          <span className="text-sm font-medium text-foreground">{t(platform.labelKey)}</span>
          <span className="text-xs text-muted-foreground">{t("autopilot.editor.imProviderDesc", { provider: t(platform.labelKey) })}</span>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {binding?.statusText && <Badge tone={imHealthTone(binding)}>{binding.statusText}</Badge>}
          {binding?.maskedAppId && <Badge tone="muted">{t("autopilot.editor.imMaskedAppId", { id: binding.maskedAppId })}</Badge>}
        </div>
      </div>
      {detail && <p className="text-xs text-muted-foreground">{t("managedChannels.imImmediate")}</p>}
      {detail?.dirty && (
        <div role="status" className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
          <span>{t("managedChannels.dirtyImmediate")}</span>
          {detail.onSaveDraft && (
            <Button type="button" variant="outline" size="xs" disabled={busy || detail.savePending} onClick={() => detail.onSaveDraft?.()}>
              {t("autopilot.editor.saveDraft")}
            </Button>
          )}
        </div>
      )}
      {hasOboMcp && provider !== "feishu" && provider !== "lark" && (
        <p role="status" className="text-xs text-warning">{t("managedChannels.imNonLarkOboHint")}</p>
      )}
      {!canEnable && <p role="status" className="text-xs text-muted-foreground">{t("managedChannels.orgUnavailable")}</p>}
      {binding && !orgEnabled && !orgLoading && !orgError && (
        <p role="status" className="text-xs text-muted-foreground">{t("autopilot.editor.imOrgDisabledHint")}</p>
      )}
      {binding && draft.id && (
        <div className="grid gap-3 rounded-md border border-border bg-background p-3">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2">
              <Switch checked={binding.enabled} disabled={writeDisabled || (!binding.enabled && !canEnable)} aria-label={t("autopilot.editor.imEnableToggle")} onCheckedChange={(enabled) => void toggle(enabled)} />
              <span className="text-xs font-medium text-foreground">{t("autopilot.editor.imEnableToggle")}</span>
            </div>
            <Button type="button" variant="outline" size="sm" disabled={writeDisabled}
              onClick={() => detail ? setConfirmUnbind(true) : void unbind()}>{t("autopilot.editor.imUnbindSubmit")}</Button>
          </div>
          {binding.webhookUrl && <EndpointCopyRow label={t("autopilot.editor.imWebhookUrl")} url={binding.webhookUrl} />}
        </div>
      )}
      <PageFormGrid>
        <PageFormField label={t("autopilot.editor.imBotName")} htmlFor={`im-bot-name-${provider}`}>
          <Input id={`im-bot-name-${provider}`} placeholder={draft.name ? `@${draft.name}` : t("autopilot.editor.imBotNamePlaceholder")}
            value={botName} disabled={busy} onChange={(e) => setBotNames((previous) => ({ ...previous, [provider]: e.target.value }))} />
        </PageFormField>
        <PageFormField label={t("autopilot.editor.imVersionMode")}>
          <SelectControl ariaLabel={t("autopilot.editor.imVersionMode")} placeholder={t("autopilot.editor.imVersionMode")}
            value={draft.channels.imVersionMode ?? "follow_latest"} disabled={busy}
            options={[
              { value: "follow_latest", label: t("autopilot.editor.imVersionFollow") },
              { value: "pinned", label: t("autopilot.editor.imVersionPinned") },
            ]}
            onChange={(value) => onPatchChannels(value === "pinned"
              ? { imVersionMode: "pinned", imPinnedVersion: pinnedVersion }
              : { imVersionMode: "follow_latest" })} />
        </PageFormField>
      </PageFormGrid>
      {draft.channels.imVersionMode === "pinned" && (
        <PageFormField label={t("autopilot.editor.imPinnedVersion")} htmlFor="ma-im-pinned">
          <Input id="ma-im-pinned" type="number" min={1} step={1} value={pinnedVersion} disabled={busy}
            onChange={(event) => {
              const value = Number(event.target.value);
              if (validVersion(value)) onPatchChannels({ imPinnedVersion: value });
            }} />
        </PageFormField>
      )}
      <PageFormGrid>
        {platform.fields.map((field) => (
          <PageFormField key={field.key} label={t(field.labelKey)} htmlFor={`im-${provider}-${field.key}`}>
            <Input id={`im-${provider}-${field.key}`} type={field.secret ? "password" : "text"} disabled={busy}
              placeholder={field.placeholder ?? (field.secret ? "••••••••" : isPrimaryIMIdField(provider, field.key) ? binding?.maskedAppId : undefined)}
              value={fieldValue(field.key)} onChange={(e) => setCredentials((previous) => ({
                ...previous, [provider]: { ...(previous[provider] ?? {}), [field.key]: e.target.value },
              }))} />
          </PageFormField>
        ))}
      </PageFormGrid>
      {!draft.id && !onEnsureDraftSaved ? <p role="status" className="text-xs text-muted-foreground">{t("autopilot.editor.imBindSaveFirst")}</p> : (
        <div className="flex flex-wrap items-center justify-between gap-2">
          {error && !confirmUnbind && <p role="alert" className="text-xs text-destructive">{error}</p>}
          <Button type="button" variant="outline" size="sm" disabled={(busy || (Boolean(detail?.dirty) && !onEnsureDraftSaved)) || !canEnable} onClick={() => void bind()}>{t("autopilot.editor.imBindSubmit")}</Button>
        </div>
      )}
      {detail && <AlertDialog open={confirmUnbind} title={t("managedChannels.unbindTitle", { name: t(platform.labelKey) })}
        description={t("managedChannels.unbindDescription", { name: t(platform.labelKey) })} cancelLabel={t("common.cancel")}
        actionLabel={t("managedChannels.unbindConfirm")} busy={busy} actionDisabled={Boolean(detail.dirty)}
        onCancel={() => setConfirmUnbind(false)} onAction={() => void unbind()}>
        {error && <p role="alert" className="text-xs text-destructive">{error}</p>}
      </AlertDialog>}
    </div>
  );
}
