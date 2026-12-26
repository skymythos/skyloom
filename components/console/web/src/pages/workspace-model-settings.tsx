import { SlidersHorizontal } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { PageFormField, PageFormGrid, PageSection, PageState } from "../components/product/page";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";
import { Input } from "../components/ui/input";
import { Dialog } from "../components/ui/dialog";
import { SelectControl } from "../components/ui/select";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { useI18n } from "../components/use-i18n";
import { useSettingsDraftGuard } from "../components/settings-draft-guard";
import { getWorkspaceModelDefault, selectWorkspaceModelDefault, type WorkspaceDefault } from "../lib/workspace-settings-api";
import { listAvailableModels, listWorkspaceModelPolicies, saveWorkspaceModelPolicy } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { hasPlatformPermission } from "../lib/permissions";
import type { ModelProfile, WorkspaceModelPolicy } from "../lib/types";
import { HTTPClientError } from "../lib/http-error";

export function WorkspaceModelSettings({ workspaceId }: { workspaceId: string }) {
  const { t } = useI18n();
  const models = useQuery({ queryKey: ["workspace-model-catalog", workspaceId], queryFn: () => listAvailableModels(workspaceId), retry: false });
  const policies = useQuery({ queryKey: ["workspace-model-policies", workspaceId], queryFn: () => listWorkspaceModelPolicies(workspaceId), retry: false });
  const defaults = useQuery({ queryKey: ["workspace-model-default", workspaceId], queryFn: () => getWorkspaceModelDefault(workspaceId), retry: false });
  if (models.isLoading || policies.isLoading || defaults.isLoading) return <PageState kind="loading" title={t("common.loading")} />;
  if (!models.data || !policies.data || !defaults.data) return <PageState kind="error" title={t("workspaceSettings.saveFailed")} action={<Button variant="outline" onClick={() => { void models.refetch(); void policies.refetch(); void defaults.refetch(); }}>{t("common.retry")}</Button>} />;
  return <WorkspaceModelsForm workspaceId={workspaceId} models={models.data ?? []} policies={policies.data ?? []} defaults={defaults.data} />;
}

function WorkspaceModelsForm({ workspaceId, models, policies, defaults }: { workspaceId: string; models: ModelProfile[]; policies: WorkspaceModelPolicy[]; defaults: WorkspaceDefault }) {
  const { t, formatError } = useI18n();
  const client = useQueryClient();
  const identity = useCurrentIdentity();
  const canOperatePlatform = hasPlatformPermission(identity.data, "platform.ai_gateway:manage");
  const platformGatewayAction = canOperatePlatform ? <Button asChild variant="outline" size="sm"><Link to={`/w/${encodeURIComponent(workspaceId)}/settings?section=platform-ai-gateway`}>{t("workspaceSettings.configurePlatformGateway")}</Link></Button> : undefined;
  const [selected, setSelected] = useState(defaults.modelKey || "inherit");
  const [revision, setRevision] = useState(defaults.revision);
  const [editing, setEditing] = useState<WorkspaceModelPolicy | null>(null);
  const save = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationFn: () => selectWorkspaceModelDefault({ workspaceId, modelKey: selected === "inherit" ? "" : selected, expectedRevision: revision }), onSuccess: value => { setRevision(value.revision); client.setQueryData(["workspace-model-default", workspaceId], value); } });
  const refresh = useMutation({ mutationFn: () => getWorkspaceModelDefault(workspaceId), onSuccess: value => { client.setQueryData(["workspace-model-default", workspaceId], value); setSelected(value.modelKey || "inherit"); setRevision(value.revision); save.reset(); } });
  const conflict = save.error instanceof HTTPClientError && save.error.status === 409;
  const dirty = selected !== (defaults.modelKey || "inherit");
  const guard = useSettingsDraftGuard(dirty, save.isPending || refresh.isPending, () => setSelected(defaults.modelKey || "inherit"));
  const enabledModels = models.filter(model => policies.find(policy => policy.modelKey === modelKey(model))?.enabled !== false);
  return <div className="grid gap-6">
    <PageSection title={t("workspaceSettings.defaultModel")} description={t("workspaceSettings.newTasks")} actions={platformGatewayAction}>
      <div className="flex max-w-2xl items-end gap-3"><PageFormField className="min-w-0 flex-1" label={t("workspaceSettings.model")}><SelectControl ariaLabel={t("workspaceSettings.defaultModel")} value={selected} placeholder={t("workspaceSettings.inherit")} disabled={save.isPending || refresh.isPending} options={[{ value: "inherit", label: t("workspaceSettings.inherit") }, ...enabledModels.map(model => ({ value: modelKey(model), label: `${model.gatewayName} / ${model.logicalName}` }))]} onChange={value => { setSelected(value); if (save.isError && !conflict) save.reset(); }} /></PageFormField><SaveButton type="button" pending={save.isPending} disabled={!dirty || refresh.isPending || conflict} onClick={() => save.mutate()} /></div>
      {save.isError && <div role="alert" className="mt-3 flex items-center gap-3 text-xs text-destructive"><span>{conflict ? t("workspaceSettings.changed") : formatError(save.error, "workspaceSettings.saveFailed")}</span>{conflict && <Button variant="outline" size="sm" disabled={refresh.isPending} onClick={() => refresh.mutate()}>{t("workspaceSettings.refresh")}</Button>}</div>}
      {refresh.isError && <p role="alert" className="mt-3 text-xs text-destructive">{t("workspaceSettings.refreshFailed")}</p>}
    </PageSection>
    <PageSection title={t("workspaceSettings.modelLimits")} description={t("workspaceSettings.platformLimits")}>
      {!models.length ? <PageState size="compact" kind="empty" title={t("workspaceSettings.emptyCatalog")} action={platformGatewayAction} /> : <Table aria-label={t("workspaceSettings.modelLimits")} className="table-fixed text-xs"><TableHeader><TableRow><TableHead>{t("workspaceSettings.model")}</TableHead><TableHead className="w-48">{t("workspaceSettings.accessPolicy")}</TableHead><TableHead className="w-60 text-right">{t("workspaceSettings.quota")}</TableHead></TableRow></TableHeader><TableBody>{models.map(model => { const policy = policies.find(item => item.modelKey === modelKey(model)); return <TableRow key={modelKey(model)}><TableCell className="py-3"><span className="font-medium text-foreground">{model.gatewayName} / {model.logicalName}</span><span className="mt-1 block text-2xs text-muted-foreground">{model.modelId}</span></TableCell><TableCell className="py-3">{policy?.enabled === false ? t("workspaceSettings.disabled") : t("workspaceSettings.enabled")}</TableCell><TableCell className="py-3 text-right"><TableActions><TableActionButton onClick={() => setEditing(policy ?? { workspaceId, modelKey: modelKey(model), enabled: true, monthlyTokenLimit: 0, monthlyCostLimitUsd: 0, revision: 0, updatedAt: "", updatedBy: "" })}><SlidersHorizontal aria-hidden="true" />{t("workspaceSettings.quota")}</TableActionButton></TableActions></TableCell></TableRow>; })}</TableBody></Table>}
    </PageSection>
    {editing && <ModelPolicyEditor key={editing.modelKey} policy={editing} onClose={() => setEditing(null)} />}{guard.confirmation}
  </div>;
}

function ModelPolicyEditor({ policy, onClose }: { policy: WorkspaceModelPolicy; onClose: () => void }) {
  const { t, formatError } = useI18n();
  const client = useQueryClient();
  const [enabled, setEnabled] = useState(policy.enabled);
  const [tokenText, setTokenText] = useState(String(policy.monthlyTokenLimit));
  const [costText, setCostText] = useState(String(policy.monthlyCostLimitUsd));
  const [revision, setRevision] = useState(policy.revision);
  const monthlyTokenLimit = tokenText.trim() === "" ? 0 : Number(tokenText);
  const monthlyCostLimitUsd = costText.trim() === "" ? 0 : Number(costText);
  const draft: WorkspaceModelPolicy = { ...policy, enabled, monthlyTokenLimit, monthlyCostLimitUsd };
  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: () => saveWorkspaceModelPolicy({ ...draft, expectedRevision: revision }),
    onSuccess: (saved) => {
      client.setQueryData<WorkspaceModelPolicy[]>(["workspace-model-policies", policy.workspaceId], (current) => {
        if (!current) return [saved];
        const exists = current.some((item) => item.modelKey === saved.modelKey);
        return exists ? current.map((item) => (item.modelKey === saved.modelKey ? saved : item)) : [...current, saved];
      });
      void client.invalidateQueries({ queryKey: ["workspace-model-policies", policy.workspaceId] });
      onClose();
    },
  });
  const refresh = useMutation({ mutationFn: () => listWorkspaceModelPolicies(policy.workspaceId), onSuccess: values => { client.setQueryData(["workspace-model-policies", policy.workspaceId], values); setRevision(values.find(value => value.modelKey === policy.modelKey)?.revision ?? 0); save.reset(); } });
  const conflict = save.error instanceof HTTPClientError && save.error.status === 409;
  const busy = save.isPending || refresh.isPending;
  const dirty = enabled !== policy.enabled || monthlyTokenLimit !== policy.monthlyTokenLimit || monthlyCostLimitUsd !== policy.monthlyCostLimitUsd;
  const guard = useSettingsDraftGuard(dirty, busy, onClose);
  const valid = Number.isSafeInteger(monthlyTokenLimit) && monthlyTokenLimit >= 0 && Number.isFinite(monthlyCostLimitUsd) && monthlyCostLimitUsd >= 0;
  return <><Dialog open title={t("workspaceSettings.quota")} onClose={guard.requestClose} footer={<><Button variant="outline" disabled={busy} onClick={guard.requestClose}>{t("workspaceSettings.cancel")}</Button><SaveButton type="button" pending={save.isPending} disabled={!valid || refresh.isPending || conflict} onClick={() => save.mutate()} /></>}>
    <PageFormGrid><PageFormField label={t("workspaceSettings.accessPolicy")} hint={t("workspaceSettings.blockUsageHint")}><SelectControl ariaLabel={t("workspaceSettings.accessPolicy")} placeholder={t("workspaceSettings.enabled")} value={enabled ? "enabled" : "disabled"} options={[{ value: "enabled", label: t("workspaceSettings.enabled") }, { value: "disabled", label: t("workspaceSettings.disabled") }]} onChange={value => setEnabled(value === "enabled")} disabled={busy} /></PageFormField>
      <PageFormField label={t("workspaceSettings.tokens")} htmlFor="model-token-limit" hint={t("workspaceSettings.zeroLimit")}><Input id="model-token-limit" type="number" min={0} value={tokenText} disabled={busy || !enabled} onChange={event => { const next = normalizeQuotaInput(event.currentTarget.value); if (event.currentTarget.value !== next) event.currentTarget.value = next; setTokenText(next); }} onBlur={event => setTokenText(normalizeQuotaInput(event.currentTarget.value))} /></PageFormField>
      <PageFormField label={t("workspaceSettings.cost")} htmlFor="model-cost-limit" hint={t("workspaceSettings.zeroLimit")}><Input id="model-cost-limit" type="number" min={0} step="0.01" value={costText} disabled={busy || !enabled} onChange={event => { const next = normalizeQuotaInput(event.currentTarget.value); if (event.currentTarget.value !== next) event.currentTarget.value = next; setCostText(next); }} onBlur={event => setCostText(normalizeQuotaInput(event.currentTarget.value))} /></PageFormField>
    </PageFormGrid>{save.isError && <p role="alert" className="mt-4 text-xs text-destructive">{conflict ? t("workspaceSettings.changed") : formatError(save.error, "workspaceSettings.saveFailed")}</p>}
    {conflict && <Button type="button" variant="outline" className="mt-3" disabled={refresh.isPending} onClick={() => refresh.mutate()}>{t("workspaceSettings.refresh")}</Button>}
    {refresh.isError && <p role="alert" className="mt-3 text-xs text-destructive">{t("workspaceSettings.refreshFailed")}</p>}
  </Dialog>{guard.confirmation}</>;
}

function normalizeQuotaInput(value: string) { return value.replace(/^0+(?=\d)/, ""); }

function modelKey(model: ModelProfile) { return `${model.gatewayId}:${model.logicalName}`; }
