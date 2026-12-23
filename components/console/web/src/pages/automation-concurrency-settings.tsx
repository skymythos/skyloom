import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { PageFormField, PageFormGrid, PageSection, PageState } from "../components/product/page";
import { useSettingsDraftNavigation } from "../components/settings-draft-navigation";
import { AlertDialog } from "../components/ui/alert-dialog";
import { HTTPClientError } from "../lib/http-error";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { useI18n } from "../components/use-i18n";
import type { AutomationConcurrencySettings as Settings } from "../api/generated/models";
import { requestHTTP } from "../lib/http-api";

import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";

export function AutomationConcurrencySettings({ workspaceId = "" }: { workspaceId?: string }) {
  const { t } = useI18n();
  const query = useQuery({ queryKey: ["automation-concurrency", workspaceId], queryFn: () => requestHTTP<Settings>("cowork.concurrency.get", { workspaceId }), staleTime: Infinity });
  if (query.isPending) return <PageState kind="loading" title={t("common.loading")} />;
  if (!query.data || query.isError) return <PageState kind="error" title={t("agents.flows.concurrencyLoadFailed")} action={<Button variant="outline" onClick={() => void query.refetch()}>{t("common.retry")}</Button>} />;
  return <ConcurrencyForm key={workspaceId} initial={query.data} refresh={() => query.refetch({ throwOnError: true })} />;
}

function ConcurrencyForm({ initial, refresh }: { initial: Settings; refresh: () => Promise<unknown> }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [confirmRefresh, setConfirmRefresh] = useState(false);
  const [saved, setSaved] = useState(initial);
  const [draft, setDraft] = useState({ ...initial, workspaceLimit: initial.inherited ? 0 : initial.workspaceLimit });
  const platform = initial.workspaceId === "";
  const maximum = platform ? draft.automationLimit : initial.automationLimit;
  const overLimit = !platform && draft.workspaceLimit > maximum;
  const initialLimit = saved.inherited ? 0 : saved.workspaceLimit;
  const dirty = draft.workspaceLimit !== initialLimit || draft.automationLimit !== saved.automationLimit;
  const valid = Number.isInteger(draft.workspaceLimit) && draft.workspaceLimit >= (platform ? 1 : 0) && draft.workspaceLimit <= maximum && Number.isInteger(draft.automationLimit) && draft.automationLimit >= 1 && draft.automationLimit <= 1000;
  const save = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationFn: () => requestHTTP<Settings>("cowork.concurrency.save", { workspaceId: draft.workspaceId, workspaceLimit: draft.workspaceLimit, automationLimit: draft.automationLimit, revision: draft.revision }), onSuccess: value => { setDraft({ ...value, workspaceLimit: value.inherited ? 0 : value.workspaceLimit }); setSaved(value); client.setQueryData(["automation-concurrency", value.workspaceId], value); void client.invalidateQueries({ queryKey: ["automation-concurrency"] }); } });
  const reload = useMutation({ mutationFn: async () => { await refresh(); return client.getQueryData<Settings>(["automation-concurrency", draft.workspaceId]); }, onSuccess: value => { if (value) { setDraft({ ...value, workspaceLimit: value.inherited ? 0 : value.workspaceLimit }); setSaved(value); save.reset(); } } });
  const conflict = save.error instanceof HTTPClientError && save.error.status === 409;
  useSettingsDraftNavigation(dirty, save.isPending || reload.isPending);
  return <form className="grid max-w-3xl gap-5" onSubmit={event => { event.preventDefault(); if (dirty && valid && !save.isPending && !reload.isPending && !conflict) save.mutate(); }}>
    <PageSection variant="plain"><PageFormGrid columns={platform ? 2 : 1}>
      {(platform ? ["automationLimit", "workspaceLimit"] as const : ["workspaceLimit"] as const).map(field => <PageFormField key={field} label={t(field === "automationLimit" || !platform ? "agents.flows.automationConcurrency" : "agents.flows.workspaceDefaultConcurrency")} htmlFor={`automation-${field}`}>
        <Input id={`automation-${field}`} className="max-w-48" type="number" min={1} max={field === "automationLimit" ? 1000 : maximum} step={1} required={platform}
          aria-describedby={!platform ? "automation-concurrency-limit" : undefined} aria-invalid={!platform ? overLimit : undefined}
          value={!platform && draft[field] === 0 ? "" : Number.isFinite(draft[field]) ? draft[field] : ""}
          placeholder={!platform ? t("agents.flows.inheritPlatformConcurrency", { count: initial.defaultLimit ?? initial.workspaceLimit }) : undefined} disabled={save.isPending || reload.isPending}
          onChange={event => setDraft({ ...draft, [field]: event.target.value === "" ? (platform ? Number.NaN : 0) : Number(event.target.value) })} />
        {!platform && <p id="automation-concurrency-limit" role={overLimit ? "alert" : undefined} className={overLimit ? "text-xs text-destructive" : "text-xs text-muted-foreground"}>{t(overLimit ? "agents.flows.platformConcurrencyExceeded" : "agents.flows.platformConcurrencyMaximum", { count: maximum })}</p>}
      </PageFormField>)}
    </PageFormGrid></PageSection>
    {save.isError && <p role="alert" className="text-xs text-destructive">{t(conflict ? "workspaceSettings.changed" : "workspaceSettings.saveFailed")}</p>}
    {save.isError && <Button type="button" variant="outline" disabled={reload.isPending} className="justify-self-end" onClick={() => setConfirmRefresh(true)}>{t("workspaceSettings.refresh")}</Button>}
    <AlertDialog open={confirmRefresh} title={t("workspaceSettings.refreshConfirmTitle")} description={t("workspaceSettings.refreshConfirmDescription")} cancelLabel={t("common.cancel")} actionLabel={t("workspaceSettings.refresh")} onCancel={() => setConfirmRefresh(false)} onAction={() => { setConfirmRefresh(false); reload.mutate(); }} />
    {reload.isError && <p role="alert" className="text-xs text-destructive">{t("workspaceSettings.refreshFailed")}</p>}
    <div className="flex justify-end"><SaveButton pending={save.isPending} disabled={!dirty || !valid || reload.isPending || conflict} /></div>
  </form>;
}
