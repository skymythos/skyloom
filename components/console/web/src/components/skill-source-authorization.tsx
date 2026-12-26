import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { GitBranch, RefreshCw } from "lucide-react";
import { PageFormField, PageSection, PageState } from "./product/page";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { SaveButton } from "./ui/save-button";
import { SelectControl } from "./ui/select";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "./ui/table";
import { useI18n } from "./use-i18n";
import { useSettingsDraftGuard } from "./settings-draft-guard";
import { listSkillSources, saveSkillSource } from "../lib/http-api";
import { useSettingsMutation } from "../lib/settings-mutation";
import type { SkillSourceView } from "../lib/types";

export function WorkspaceSyncAuthorization({ workspaceId }: { workspaceId: string }) {
  const { t } = useI18n();
  const sources = useQuery({ queryKey: ["skill-sources", workspaceId], queryFn: () => listSkillSources({ workspaceId }), retry: false });
  const unique = Array.from(new Map((sources.data ?? []).filter(source => source.scope === "workspace_private" && source.workspaceId === workspaceId).map(source => [source.id, source])).values());
  return <PageSection title={t("workspaceSettings.existingSync")} description={t("workspaceSettings.existingSyncHint")}>
    {sources.isLoading ? <PageState size="compact" kind="loading" title={t("common.loading")} /> : sources.isError ? <PageState size="compact" kind="error" title={t("workspaceSettings.loadFailed")} action={<Button variant="outline" onClick={() => void sources.refetch()}>{t("common.retry")}</Button>} /> : !unique.length ? <PageState size="compact" kind="empty" title={t("workspaceSettings.noSync")} /> : <Table aria-label={t("workspaceSettings.existingSync")} className="table-fixed text-xs">
      <TableHeader><TableRow><TableHead>{t("workspaceSettings.source")}</TableHead><TableHead className="w-48">{t("workspaceSettings.status")}</TableHead><TableHead className="w-60 text-right">{t("workspaceSettings.actions")}</TableHead></TableRow></TableHeader>
      <TableBody>{unique.map(source => <TableRow key={source.id}><TableCell className="py-3 whitespace-normal"><div className="flex min-w-0 items-center gap-3"><span className="grid size-8 shrink-0 place-items-center rounded-lg bg-muted/40 text-muted-foreground"><GitBranch className="size-4" aria-hidden="true" /></span><div className="min-w-0"><span className="font-medium break-all text-foreground">{source.repository}</span><span className="mt-0.5 block truncate text-2xs text-muted-foreground">{source.ref} / {source.discoveryRoot}</span></div></div></TableCell><TableCell className="py-3"><Badge tone={syncStatusTone(source)}>{source.statusLabel ?? source.status}</Badge></TableCell><TableCell className="py-3 text-right"><SkillSourceAuthorization workspaceId={workspaceId} source={source} /></TableCell></TableRow>)}</TableBody>
    </Table>}
  </PageSection>;
}

function syncStatusTone(source: SkillSourceView) {
  if (/auth|fail|error|invalid|expired|required/i.test(source.status)) return "warning" as const;
  if (source.paused) return "muted" as const;
  if (/sync|active|ready|ok|healthy/i.test(source.status)) return "success" as const;
  return "muted" as const;
}

export function SkillSourceAuthorization({ workspaceId, source }: { workspaceId: string; source: SkillSourceView }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const complete = Boolean(source.gitServiceId && source.scope && source.pollInterval && source.revision && (source.scope !== "public" || source.workspaceId));
  return <><div className="inline-flex flex-col items-end gap-1"><TableActions><TableActionButton disabled={!complete} onClick={() => setOpen(true)}><RefreshCw aria-hidden="true" />{t("workspaceSettings.reviewSync")}</TableActionButton></TableActions>{!complete && <span className="text-2xs text-muted-foreground">{t("workspaceSettings.syncIncomplete")}</span>}</div>{open && <SyncAuthorizationEditor workspaceId={workspaceId} initial={source} onClose={() => setOpen(false)} />}</>;
}

function SyncAuthorizationEditor({ workspaceId, initial, onClose }: { workspaceId: string; initial: SkillSourceView; onClose: () => void }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [source, setSource] = useState(initial);
  const [credential, setCredential] = useState(initial.credentialSource ?? "anonymous");
  const sourceWorkspaceId = source.workspaceId || (source.scope === "public" ? "" : workspaceId);
  const scope = source.scope!;
  const key = ["skill-sources", sourceWorkspaceId];
  const save = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationFn: () => saveSkillSource({ id: source.id, workspaceId: sourceWorkspaceId, scope, serviceId: source.gitServiceId!, repository: source.repository, ref: source.ref, discoveryRoot: source.discoveryRoot, includePaths: source.includePaths ?? [], excludePatterns: source.excludePatterns ?? [], scheduleMinutes: source.pollInterval! / 60_000_000_000, owner: source.owner ?? "", credentialSource: credential, expectedRevision: source.revision, paused: false }), onSuccess: () => { void client.invalidateQueries({ queryKey: ["skill-sources"] }); onClose(); } });
  const refresh = useMutation({ mutationFn: async () => { const values = await listSkillSources({ workspaceId: sourceWorkspaceId }); const current = values.find(item => item.id === source.id); if (!current?.revision || !current.gitServiceId || !current.scope || !current.pollInterval) throw new Error("Source unavailable"); return { values, current }; }, onSuccess: ({ values, current }) => { client.setQueryData(key, values); setSource(current); save.reset(); } });
  const guard = useSettingsDraftGuard(credential !== (initial.credentialSource ?? "anonymous"), save.isPending || refresh.isPending, onClose);
  const options = [{ value: "anonymous", label: t("workspaceSettings.anonymous") }, ...(scope !== "public" ? [{ value: "user", label: t("workspaceSettings.personal") }] : []), ...(scope === "workspace_private" ? [{ value: "workspace", label: t("workspaceSettings.sharedGit") }] : [])];
  return <><Dialog open title={t("workspaceSettings.reviewSync")} eyebrow={source.repository} onClose={guard.requestClose} footer={<><Button variant="outline" disabled={save.isPending || refresh.isPending} onClick={guard.requestClose}>{t("workspaceSettings.cancel")}</Button><SaveButton type="button" pending={save.isPending} disabled={!sourceWorkspaceId || refresh.isPending || save.isError} onClick={() => save.mutate()}>{t("workspaceSettings.resumeSync")}</SaveButton></>}>
    <PageFormField label={t("workspaceSettings.credentialSource")} hint={t("workspaceSettings.syncScope")}><SelectControl ariaLabel={t("workspaceSettings.credentialSource")} value={credential} placeholder={t("workspaceSettings.credentialSource")} options={options} disabled={save.isPending || refresh.isPending} onChange={value => setCredential(value as typeof credential)} /></PageFormField>
    <p className="mt-4 text-xs text-muted-foreground">{t("workspaceSettings.syncOwnerHint")}</p>
    {save.isError && <div role="alert" className="mt-4 grid gap-3"><p className="text-xs text-destructive">{t("workspaceSettings.saveFailed")}</p><Button variant="outline" size="sm" className="justify-self-start" disabled={refresh.isPending} onClick={() => refresh.mutate()}>{t("workspaceSettings.refresh")}</Button></div>}
    {refresh.isError && <p role="alert" className="mt-3 text-xs text-destructive">{t("workspaceSettings.refreshFailed")}</p>}
  </Dialog>{guard.confirmation}</>;
}
