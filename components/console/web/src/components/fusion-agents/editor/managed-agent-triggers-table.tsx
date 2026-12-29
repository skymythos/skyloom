import { useMemo, useState, type FormEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { Clock, MessageSquare, Play, Plus, Settings2, Zap } from "lucide-react";
import { useNavigate } from "react-router-dom";
import type { AutopilotAgentTrigger, AutopilotIMChannelBinding, AutopilotManagedAgent } from "../../../api/generated/models";
import { ConnectorBrandIcon } from "../../../assets/connectors";
import { activeEdition } from "../../../edition";
import { listEnterpriseProviders, useCurrentIdentity } from "../../../lib/auth-api";
import { useCreateAutopilotSession } from "../../../lib/autopilot/queries";
import { PageState } from "../../product/page";
import { Badge } from "../../ui/badge";
import { Button } from "../../ui/button";
import { Dialog } from "../../ui/dialog";
import { Switch } from "../../ui/switch";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../ui/table";
import { useI18n } from "../../use-i18n";
import { IMChannelForm } from "../deploy/im-channel-form";
import { compatOrigin, isEnterpriseIMEnabled } from "../deploy/im-platform-helpers";
import { IM_PLATFORMS, type IMPlatform } from "../deploy/im-platforms";
import { useAgentsHref } from "../primitives";
import { CRON_PRESETS, ManagedAgentTriggerDialog, type TriggerRuleDialogState } from "./managed-agent-trigger-dialog";

type TriggerFilter = "all" | "im" | "schedule" | "webhook";

type UnifiedTriggerRow =
  | {
      rowId: string;
      category: "im";
      provider: string;
      platform?: IMPlatform;
      binding: AutopilotIMChannelBinding;
      enabled: boolean;
      title: string;
      subtitle: string;
      typeLabel: string;
      conditionText: string;
    }
  | {
      rowId: string;
      category: "schedule" | "webhook";
      trigger: AutopilotAgentTrigger;
      enabled: boolean;
      title: string;
      subtitle: string;
      typeLabel: string;
      conditionText: string;
    };

export function formatCronSummary(cronExpr: string | undefined, t: ReturnType<typeof useI18n>["t"]): string {
  const clean = (cronExpr ?? "").trim();
  const preset = CRON_PRESETS.find((item) => item.cron === clean);
  return preset ? t(preset.labelKey) : clean || "—";
}

function makeTriggerId(): string {
  return `trg_${Math.random().toString(36).slice(2, 10)}`;
}

export function ManagedAgentTriggersTable({
  workspaceId,
  draft,
  busy,
  onSaveTriggers,
  onToggleIM,
  onAgentUpdated,
}: {
  workspaceId: string;
  draft: AutopilotManagedAgent;
  busy: boolean;
  onSaveTriggers: (nextTriggers: AutopilotAgentTrigger[]) => Promise<AutopilotManagedAgent>;
  onToggleIM: (provider: string, enabled: boolean) => Promise<void>;
  onAgentUpdated: (agent: AutopilotManagedAgent) => void;
}) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const href = useAgentsHref();
  const identity = useCurrentIdentity();
  const createSession = useCreateAutopilotSession(workspaceId);
  const organizationId = identity.data?.workspaceMemberships?.find((m) => m.workspaceId === workspaceId)?.organizationId ?? "";
  const enterpriseProviders = useQuery({
    queryKey: ["enterprise-providers", organizationId || "default"],
    queryFn: () => listEnterpriseProviders(organizationId),
    enabled: !identity.isPending,
    retry: false,
    staleTime: 60_000,
  });

  const [filter, setFilter] = useState<TriggerFilter>("all");
  const [imDialogProvider, setImDialogProvider] = useState<string | null>(null);
  const [imBusy, setImBusy] = useState(false);
  const [ruleDialog, setRuleDialog] = useState<TriggerRuleDialogState | null>(null);

  const bindings = useMemo(
    () => new Map<string, AutopilotIMChannelBinding>((draft.channels.imBindings ?? []).map((b) => [b.provider, b])),
    [draft.channels.imBindings],
  );
  const enabledProviderIds = useMemo(
    () => new Set((enterpriseProviders.data ?? []).filter(isEnterpriseIMEnabled).map((p) => p.id)),
    [enterpriseProviders.data],
  );
  const availableImPlatforms = useMemo(
    () => IM_PLATFORMS.filter((p) => enabledProviderIds.has(p.id) || bindings.has(p.id)),
    [bindings, enabledProviderIds],
  );

  const allRows = useMemo<UnifiedTriggerRow[]>(() => {
    const out: UnifiedTriggerRow[] = [];
    for (const binding of draft.channels.imBindings ?? []) {
      const platform = IM_PLATFORMS.find((p) => p.id === binding.provider);
      const providerName = platform ? t(platform.labelKey) : binding.provider;
      out.push({
        rowId: `im:${binding.provider}`,
        category: "im",
        provider: binding.provider,
        platform,
        binding,
        enabled: Boolean(binding.enabled),
        title: binding.botName?.trim() || providerName,
        subtitle: t("autopilot.triggers.imSummaryBound"),
        typeLabel: t("autopilot.triggers.typeIm", { provider: providerName }),
        conditionText: binding.statusText?.trim() || binding.maskedAppId || providerName,
      });
    }
    for (const tr of draft.triggers ?? []) {
      const isSchedule = tr.kind === "schedule";
      const baseCond = isSchedule ? formatCronSummary(tr.cronExpr, t) : (tr.eventTopic?.trim() || "webhook");
      out.push({
        rowId: `trg:${tr.id}`,
        category: isSchedule ? "schedule" : "webhook",
        trigger: tr,
        enabled: Boolean(tr.enabled),
        title: tr.name,
        subtitle: tr.prompt,
        typeLabel: isSchedule ? t("autopilot.triggers.typeSchedule") : t("autopilot.triggers.typeWebhook"),
        conditionText: tr.targetLabel?.trim() ? `${baseCond} -> ${tr.targetLabel.trim()}` : baseCond,
      });
    }
    return out;
  }, [draft.channels.imBindings, draft.triggers, t]);

  const counts = useMemo(() => ({
    all: allRows.length,
    im: allRows.filter((r) => r.category === "im").length,
    schedule: allRows.filter((r) => r.category === "schedule").length,
    webhook: allRows.filter((r) => r.category === "webhook").length,
  }), [allRows]);

  const visibleRows = filter === "all" ? allRows : allRows.filter((r) => r.category === filter);

  const openAddTrigger = () => {
    const unboundIm = availableImPlatforms.find((p) => !bindings.has(p.id));
    setRuleDialog({
      mode: "add",
      selectedKind: unboundIm ? `im:${unboundIm.id}` : "schedule",
      name: "",
      preset: "daily9",
      cronExpr: "0 9 * * *",
      timezone: "Asia/Shanghai",
      eventTopic: "",
      targetLabel: "",
      prompt: "",
      error: "",
    });
  };

  const openEditRule = (tr: AutopilotAgentTrigger) => {
    const matchedPreset = CRON_PRESETS.find((item) => item.cron === (tr.cronExpr ?? "").trim());
    setRuleDialog({
      mode: "edit",
      selectedKind: tr.kind,
      editingId: tr.id,
      name: tr.name,
      preset: matchedPreset ? matchedPreset.id : "custom",
      cronExpr: tr.cronExpr ?? "0 9 * * *",
      timezone: tr.timezone || "Asia/Shanghai",
      eventTopic: tr.eventTopic ?? "",
      targetLabel: tr.targetLabel ?? "",
      prompt: tr.prompt,
      error: "",
    });
  };

  const submitRule = async (event: FormEvent) => {
    event.preventDefault();
    if (!ruleDialog || ruleDialog.selectedKind.startsWith("im:")) return;
    const kind = ruleDialog.selectedKind === "webhook" ? "webhook" : "schedule";
    const name = ruleDialog.name.trim();
    const prompt = ruleDialog.prompt.trim();
    const cronExpr = ruleDialog.cronExpr.trim();
    const eventTopic = ruleDialog.eventTopic.trim();
    if (!name || !prompt || (kind === "schedule" && !cronExpr) || (kind === "webhook" && !eventTopic)) {
      setRuleDialog((prev) => (prev ? { ...prev, error: t("autopilot.triggers.validationMissing") } : null));
      return;
    }
    const current = draft.triggers ?? [];
    const nextItem: AutopilotAgentTrigger = {
      id: ruleDialog.editingId ?? makeTriggerId(),
      name,
      kind,
      enabled: ruleDialog.editingId ? (current.find((item) => item.id === ruleDialog.editingId)?.enabled ?? true) : true,
      ...(kind === "schedule" ? { cronExpr, timezone: ruleDialog.timezone || "Asia/Shanghai" } : { eventTopic }),
      ...(ruleDialog.targetLabel.trim() ? { targetLabel: ruleDialog.targetLabel.trim() } : {}),
      prompt,
    };
    const nextList = ruleDialog.editingId
      ? current.map((item) => (item.id === ruleDialog.editingId ? { ...item, ...nextItem } : item))
      : [...current, nextItem];
    try {
      await onSaveTriggers(nextList);
      setRuleDialog(null);
    } catch {
      return;
    }
  };

  const removeRule = async (triggerId: string) => {
    const nextList = (draft.triggers ?? []).filter((item) => item.id !== triggerId);
    await onSaveTriggers(nextList);
    setRuleDialog(null);
  };

  const toggleRule = async (triggerId: string, enabled: boolean) => {
    const nextList = (draft.triggers ?? []).map((item) => (item.id === triggerId ? { ...item, enabled } : item));
    await onSaveTriggers(nextList);
  };

  const fireTrigger = (row: UnifiedTriggerRow) => {
    const slug = draft.slug || draft.id;
    if (!slug) return;
    if (row.category === "im") {
      createSession.mutate(
        { slug, channel: `im:${row.provider}`, initialMessage: draft.responsibility?.trim() || draft.name },
        { onSuccess: (sess) => navigate(href(`sessions/${sess.id}`)) },
      );
      return;
    }
    createSession.mutate(
      {
        slug,
        triggerId: row.trigger.id,
        ...(row.category === "webhook" ? { eventPayload: { topic: row.trigger.eventTopic || "manual.test", simulated: true } } : {}),
      },
      { onSuccess: (sess) => navigate(href(`sessions/${sess.id}`)) },
    );
  };

  const activeImPlatform = useMemo(() => {
    if (imDialogProvider) return IM_PLATFORMS.find((p) => p.id === imDialogProvider);
    if (ruleDialog?.selectedKind.startsWith("im:")) {
      const id = ruleDialog.selectedKind.slice(3);
      return IM_PLATFORMS.find((p) => p.id === id);
    }
    return undefined;
  }, [imDialogProvider, ruleDialog?.selectedKind]);

  const webhookInboundUrl = `${compatOrigin()}/api/v1/autopilot/agents/${encodeURIComponent(draft.slug || draft.id)}/sessions`;
  const orgLoading = identity.isPending || enterpriseProviders.isPending || enterpriseProviders.isFetching;
  const orgError = Boolean(identity.isError || enterpriseProviders.isError);

  const filterOptions: { id: TriggerFilter; label: string; count: number }[] = [
    { id: "all", label: t("autopilot.triggers.filterAll"), count: counts.all },
    { id: "im", label: t("autopilot.triggers.filterIm"), count: counts.im },
    { id: "schedule", label: t("autopilot.triggers.filterSchedule"), count: counts.schedule },
    { id: "webhook", label: t("autopilot.triggers.filterWebhook"), count: counts.webhook },
  ];

  const kindChoices = [
    ...availableImPlatforms.map((p) => ({
      value: `im:${p.id}`,
      label: t(p.labelKey),
      icon: (
        <ConnectorBrandIcon
          provider={p.id}
          className="size-4 shrink-0"
          fallback={<MessageSquare className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />}
        />
      ),
    })),
    {
      value: "schedule",
      label: t("autopilot.triggers.typeSchedule"),
      icon: <Clock className="size-4 shrink-0 text-info" aria-hidden="true" />,
    },
    {
      value: "webhook",
      label: t("autopilot.triggers.typeWebhook"),
      icon: <Zap className="size-4 shrink-0 text-warning" aria-hidden="true" />,
    },
  ];

  return (
    <div className="grid gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label={t("managedDetail.triggers")}>
          {filterOptions.map((item) => {
            const active = filter === item.id;
            return (
              <Button
                key={item.id}
                type="button"
                size="sm"
                variant={active ? "secondary" : "ghost"}
                aria-pressed={active}
                onClick={() => setFilter(item.id)}
              >
                <span>{item.label}</span>
                <span className="text-muted-foreground tabular-nums">{item.count}</span>
              </Button>
            );
          })}
        </div>
        <Button type="button" size="sm" disabled={busy} onClick={openAddTrigger}>
          <Plus className="size-4" aria-hidden="true" />
          {t("autopilot.triggers.add")}
        </Button>
      </div>

      {visibleRows.length === 0 ? (
        <PageState
          kind="empty"
          title={t("autopilot.triggers.emptyTitle")}
          description={t("autopilot.triggers.emptyDesc")}
          action={
            <Button type="button" size="sm" variant="outline" disabled={busy} onClick={openAddTrigger}>
              <Plus className="size-4" aria-hidden="true" />
              {t("autopilot.triggers.add")}
            </Button>
          }
        />
      ) : (
        <Table className="min-w-180 text-xs">
          <TableHeader>
            <TableRow>
              <TableHead>{t("autopilot.triggers.colTrigger")}</TableHead>
              <TableHead>{t("autopilot.triggers.colType")}</TableHead>
              <TableHead>{t("autopilot.triggers.colCondition")}</TableHead>
              <TableHead className="w-24">{t("autopilot.triggers.colEnabled")}</TableHead>
              <TableHead className="w-44 text-right">{t("autopilot.triggers.colActions")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {visibleRows.map((row) => (
              <TableRow key={row.rowId}>
                <TableCell className="min-w-56 max-w-96 whitespace-normal">
                  <div className="flex items-start gap-2.5">
                    <span className="mt-0.5 inline-flex size-5 shrink-0 items-center justify-center">
                      {row.category === "im" ? (
                        <ConnectorBrandIcon
                          provider={row.provider}
                          className="size-4 shrink-0"
                          fallback={<MessageSquare className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />}
                        />
                      ) : row.category === "schedule" ? (
                        <Clock className="size-4 shrink-0 text-info" aria-hidden="true" />
                      ) : (
                        <Zap className="size-4 shrink-0 text-warning" aria-hidden="true" />
                      )}
                    </span>
                    <div className="grid min-w-0 gap-0.5">
                      <span className="font-semibold text-foreground">{row.title}</span>
                      <span className="line-clamp-1 text-muted-foreground" title={row.subtitle}>{row.subtitle}</span>
                    </div>
                  </div>
                </TableCell>
                <TableCell className="whitespace-nowrap text-muted-foreground">{row.typeLabel}</TableCell>
                <TableCell className="whitespace-nowrap">
                  <Badge tone={row.category === "webhook" ? "info" : "muted"}>{row.conditionText}</Badge>
                </TableCell>
                <TableCell>
                  <Switch
                    checked={row.enabled}
                    disabled={busy || createSession.isPending}
                    aria-label={t("autopilot.triggers.toggleAria", { name: row.title })}
                    onCheckedChange={(next) => {
                      if (row.category === "im") void onToggleIM(row.provider, next);
                      else void toggleRule(row.trigger.id, next);
                    }}
                  />
                </TableCell>
                <TableCell className="text-right">
                  <TableActions>
                    <TableActionButton
                      disabled={busy || createSession.isPending}
                      aria-label={`${row.category === "webhook" ? t("autopilot.triggers.actionSimulateEvent") : t("autopilot.triggers.actionTestRun")} ${row.title}`}
                      onClick={() => fireTrigger(row)}
                    >
                      <Play aria-hidden="true" />
                      {row.category === "webhook" ? t("autopilot.triggers.actionSimulateEvent") : t("autopilot.triggers.actionTestRun")}
                    </TableActionButton>
                    <TableActionButton
                      disabled={busy}
                      aria-label={`${row.category === "im" ? t("autopilot.triggers.actionConfigure") : t("autopilot.triggers.actionEdit")} ${row.title}`}
                      onClick={() => {
                        if (row.category === "im") setImDialogProvider(row.provider);
                        else openEditRule(row.trigger);
                      }}
                    >
                      <Settings2 aria-hidden="true" />
                      {row.category === "im" ? t("autopilot.triggers.actionConfigure") : t("autopilot.triggers.actionEdit")}
                    </TableActionButton>
                  </TableActions>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      {imDialogProvider && activeImPlatform && (
        <Dialog
          open
          title={t("managedChannels.dialogTitle", { name: t(activeImPlatform.labelKey) })}
          busy={imBusy}
          closeDisabled={imBusy}
          onClose={() => setImDialogProvider(null)}
          className="w-[min(46rem,calc(100vw-2rem))]"
        >
          <div className="grid gap-6">
            <IMChannelForm
              workspaceId={workspaceId}
              draft={draft}
              platform={activeImPlatform}
              binding={bindings.get(activeImPlatform.id)}
              orgEnabled={enabledProviderIds.has(activeImPlatform.id)}
              orgLoading={orgLoading}
              orgError={orgError}
              detail={{ dirty: false, onBusyChange: setImBusy }}
              onPatchChannels={() => undefined}
              onAgentUpdated={onAgentUpdated}
              onUnavailableUnbound={() => setImDialogProvider(null)}
            />
            {bindings.has(activeImPlatform.id) &&
              activeEdition().renderManagedAgentGroupBindings({ workspaceId, agentId: draft.id })}
          </div>
        </Dialog>
      )}

      {ruleDialog && (
        <ManagedAgentTriggerDialog
          workspaceId={workspaceId}
          draft={draft}
          state={ruleDialog}
          busy={busy}
          imBusy={imBusy}
          kindChoices={kindChoices}
          activeImPlatform={activeImPlatform}
          imBinding={activeImPlatform ? bindings.get(activeImPlatform.id) : undefined}
          orgEnabled={Boolean(activeImPlatform && enabledProviderIds.has(activeImPlatform.id))}
          orgLoading={orgLoading}
          orgError={orgError}
          webhookInboundUrl={webhookInboundUrl}
          onImBusyChange={setImBusy}
          onChange={(updater) => setRuleDialog((prev) => (prev ? updater(prev) : null))}
          onClose={() => setRuleDialog(null)}
          onSubmit={submitRule}
          onRemove={removeRule}
          onAgentUpdated={onAgentUpdated}
        />
      )}
    </div>
  );
}
