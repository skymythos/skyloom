import type { FormEvent, ReactNode } from "react";
import { Trash2 } from "lucide-react";
import type { AutopilotIMChannelBinding, AutopilotManagedAgent } from "../../../api/generated/models";
import { PageFormField, PageFormGrid } from "../../product/page";
import { Button } from "../../ui/button";
import { Dialog } from "../../ui/dialog";
import { Input } from "../../ui/input";
import { SaveButton } from "../../ui/save-button";
import { SelectControl } from "../../ui/select";
import { Textarea } from "../../ui/textarea";
import { useI18n } from "../../use-i18n";
import { EndpointCopyRow } from "../deploy/endpoint-copy-row";
import { IMChannelForm } from "../deploy/im-channel-form";
import type { IMPlatform } from "../deploy/im-platforms";

export const CRON_PRESETS = [
  { id: "daily9", cron: "0 9 * * *", labelKey: "autopilot.triggers.presetDaily9" },
  { id: "weeklyMon9", cron: "0 9 * * 1", labelKey: "autopilot.triggers.presetWeeklyMon9" },
  { id: "monthly1", cron: "30 9 1 * *", labelKey: "autopilot.triggers.presetMonthly1" },
] as const;

export interface TriggerRuleDialogState {
  mode: "add" | "edit";
  selectedKind: string;
  editingId?: string;
  name: string;
  preset: string;
  cronExpr: string;
  timezone: string;
  eventTopic: string;
  targetLabel: string;
  prompt: string;
  error: string;
}

export function ManagedAgentTriggerDialog({
  workspaceId,
  draft,
  state,
  busy,
  imBusy,
  kindChoices,
  activeImPlatform,
  imBinding,
  orgEnabled,
  orgLoading,
  orgError,
  webhookInboundUrl,
  onImBusyChange,
  onChange,
  onClose,
  onSubmit,
  onRemove,
  onAgentUpdated,
}: {
  workspaceId: string;
  draft: AutopilotManagedAgent;
  state: TriggerRuleDialogState;
  busy: boolean;
  imBusy: boolean;
  kindChoices: { value: string; label: string; icon: ReactNode }[];
  activeImPlatform?: IMPlatform;
  imBinding?: AutopilotIMChannelBinding;
  orgEnabled: boolean;
  orgLoading: boolean;
  orgError: boolean;
  webhookInboundUrl: string;
  onImBusyChange: (busy: boolean) => void;
  onChange: (updater: (prev: TriggerRuleDialogState) => TriggerRuleDialogState) => void;
  onClose: () => void;
  onSubmit: (event: FormEvent) => Promise<void>;
  onRemove: (triggerId: string) => Promise<void>;
  onAgentUpdated: (agent: AutopilotManagedAgent) => void;
}) {
  const { t } = useI18n();

  return (
    <Dialog
      open
      title={
        state.mode === "add"
          ? t("autopilot.triggers.dialogAddTitle")
          : state.selectedKind === "webhook"
            ? t("autopilot.triggers.dialogEditWebhookTitle")
            : t("autopilot.triggers.dialogEditScheduleTitle")
      }
      busy={busy || imBusy}
      closeDisabled={busy || imBusy}
      onClose={onClose}
      className="w-[min(46rem,calc(100vw-2rem))]"
      footer={
        state.selectedKind.startsWith("im:") ? undefined : (
          <div className="flex w-full flex-wrap items-center justify-between gap-2">
            <div>
              {state.mode === "edit" && state.editingId && (
                <Button
                  type="button"
                  variant="destructive-ghost"
                  size="sm"
                  disabled={busy}
                  onClick={() => void onRemove(state.editingId!)}
                >
                  <Trash2 className="size-4" aria-hidden="true" />
                  {t("autopilot.triggers.actionRemove")}
                </Button>
              )}
            </div>
            <div className="flex items-center gap-2">
              <Button type="button" variant="ghost" disabled={busy} onClick={onClose}>
                {t("common.cancel")}
              </Button>
              <SaveButton form="managed-agent-trigger-form" pending={busy} disabled={busy}>
                {t("autopilot.triggers.save")}
              </SaveButton>
            </div>
          </div>
        )
      }
    >
      <div className="grid gap-5">
        {state.mode === "add" && (
          <div className="grid gap-2">
            <span className="text-xs font-medium text-foreground">{t("autopilot.triggers.chooseKindLabel")}</span>
            <div className="flex flex-wrap items-center gap-2" role="group" aria-label={t("autopilot.triggers.chooseKindLabel")}>
              {kindChoices.map((choice) => {
                const selected = state.selectedKind === choice.value;
                return (
                  <Button
                    key={choice.value}
                    type="button"
                    size="sm"
                    variant={selected ? "secondary" : "outline"}
                    aria-pressed={selected}
                    onClick={() => onChange((prev) => ({ ...prev, selectedKind: choice.value, error: "" }))}
                  >
                    {choice.icon}
                    <span>{choice.label}</span>
                  </Button>
                );
              })}
            </div>
          </div>
        )}

        {state.selectedKind.startsWith("im:") && activeImPlatform ? (
          <IMChannelForm
            workspaceId={workspaceId}
            draft={draft}
            platform={activeImPlatform}
            binding={imBinding}
            orgEnabled={orgEnabled}
            orgLoading={orgLoading}
            orgError={orgError}
            detail={{ dirty: false, onBusyChange: onImBusyChange }}
            onPatchChannels={() => undefined}
            onAgentUpdated={(updated) => {
              onAgentUpdated(updated);
              onClose();
            }}
            onUnavailableUnbound={onClose}
          />
        ) : (
          <form id="managed-agent-trigger-form" onSubmit={(e) => void onSubmit(e)} className="grid gap-4">
            <PageFormGrid>
              <PageFormField label={t("autopilot.triggers.fieldName")} htmlFor="trigger-rule-name">
                <Input
                  id="trigger-rule-name"
                  value={state.name}
                  placeholder={
                    state.selectedKind === "webhook"
                      ? t("autopilot.triggers.fieldNameWebhookPlaceholder")
                      : t("autopilot.triggers.fieldNameSchedulePlaceholder")
                  }
                  onChange={(e) => onChange((prev) => ({ ...prev, name: e.target.value, error: "" }))}
                />
              </PageFormField>
              <PageFormField label={t("autopilot.triggers.fieldTarget")} htmlFor="trigger-rule-target">
                <Input
                  id="trigger-rule-target"
                  value={state.targetLabel}
                  placeholder={t("autopilot.triggers.fieldTargetPlaceholder")}
                  onChange={(e) => onChange((prev) => ({ ...prev, targetLabel: e.target.value }))}
                />
              </PageFormField>
            </PageFormGrid>

            {state.selectedKind === "schedule" ? (
              <PageFormGrid>
                <PageFormField label={t("autopilot.triggers.fieldPreset")}>
                  <SelectControl
                    ariaLabel={t("autopilot.triggers.fieldPreset")}
                    placeholder={t("autopilot.triggers.fieldPreset")}
                    value={state.preset}
                    options={[
                      ...CRON_PRESETS.map((p) => ({ value: p.id, label: t(p.labelKey) })),
                      { value: "custom", label: t("autopilot.triggers.presetCustom") },
                    ]}
                    onChange={(preset) => {
                      const matched = CRON_PRESETS.find((p) => p.id === preset);
                      onChange((prev) => ({ ...prev, preset, ...(matched ? { cronExpr: matched.cron } : {}) }));
                    }}
                  />
                </PageFormField>
                <PageFormField label={t("autopilot.triggers.fieldTimezone")}>
                  <SelectControl
                    ariaLabel={t("autopilot.triggers.fieldTimezone")}
                    placeholder={t("autopilot.triggers.fieldTimezone")}
                    value={state.timezone}
                    options={[
                      { value: "Asia/Shanghai", label: t("autopilot.triggers.tzShanghai") },
                      { value: "UTC", label: t("autopilot.triggers.tzUtc") },
                    ]}
                    onChange={(timezone) => onChange((prev) => ({ ...prev, timezone }))}
                  />
                </PageFormField>
                {state.preset === "custom" && (
                  <PageFormField label={t("autopilot.triggers.fieldCron")} htmlFor="trigger-rule-cron">
                    <Input
                      id="trigger-rule-cron"
                      value={state.cronExpr}
                      placeholder="0 9 * * *"
                      onChange={(e) => onChange((prev) => ({ ...prev, cronExpr: e.target.value, error: "" }))}
                    />
                  </PageFormField>
                )}
              </PageFormGrid>
            ) : (
              <div className="grid gap-3">
                <PageFormField label={t("autopilot.triggers.fieldTopic")} htmlFor="trigger-rule-topic">
                  <Input
                    id="trigger-rule-topic"
                    value={state.eventTopic}
                    placeholder={t("autopilot.triggers.fieldTopicPlaceholder")}
                    onChange={(e) => onChange((prev) => ({ ...prev, eventTopic: e.target.value, error: "" }))}
                  />
                </PageFormField>
                {draft.id && <EndpointCopyRow label={t("autopilot.triggers.webhookEndpointLabel")} url={webhookInboundUrl} />}
              </div>
            )}

            <PageFormField label={t("autopilot.triggers.fieldPrompt")} htmlFor="trigger-rule-prompt">
              <Textarea
                id="trigger-rule-prompt"
                rows={3}
                value={state.prompt}
                placeholder={t("autopilot.triggers.fieldPromptPlaceholder")}
                onChange={(e) => onChange((prev) => ({ ...prev, prompt: e.target.value, error: "" }))}
              />
            </PageFormField>

            {state.error && <p role="alert" className="text-xs text-destructive">{state.error}</p>}
          </form>
        )}
      </div>
    </Dialog>
  );
}
