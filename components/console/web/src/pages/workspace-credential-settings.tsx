import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Bot, GitBranch, RotateCcw, SlidersHorizontal, Trash2 } from "lucide-react";
import { useSearchParams } from "react-router-dom";
import { ConnectorBrandIcon } from "../assets/connectors";
import { PageFormField, PageSection, PageState } from "../components/product/page";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import { useSettingsDraftGuard } from "../components/settings-draft-guard";
import { WorkspaceSyncAuthorization } from "../components/skill-source-authorization";
import { listAvailableModels, listGitConnectors } from "../lib/http-api";
import { getWorkspaceCredentials, setWorkspaceCredential, deleteWorkspaceCredential, type CredentialKind, type WorkspaceCredential } from "../lib/workspace-settings-api";

const kinds: CredentialKind[] = ["llm", "git"];
type Service = { id: string; name: string; provider?: string; subtitle?: string; available: boolean };
type Selection = { service: Service; credential?: WorkspaceCredential; revoke: boolean };

export function WorkspaceCredentialSettings({ workspaceId }: { workspaceId: string }) {
  const { t } = useI18n();
  const [params, setParams] = useSearchParams();
  const kind: CredentialKind = params.get("tab") === "git" ? "git" : "llm";
  const changeKind = (value: string) => {
    const nextKind: CredentialKind = value === "git" ? "git" : "llm";
    setParams(current => {
      const next = new URLSearchParams(current);
      if (nextKind === "llm") next.delete("tab");
      else next.set("tab", nextKind);
      return next;
    }, { replace: true });
  };
  return <Tabs value={kind} onValueChange={changeKind}>
    <TabsList variant="underline" className="w-full justify-start" aria-label={t("workspaceSettings.credentials")}>{kinds.map(item => <TabsTrigger key={item} value={item} variant="underline">{t(`workspaceSettings.${item}`)}</TabsTrigger>)}</TabsList>
    {kinds.map(item => <TabsContent key={item} value={item} className="grid gap-8 pt-5"><WorkspaceCredentialList workspaceId={workspaceId} kind={item} />{item === "git" && <WorkspaceSyncAuthorization workspaceId={workspaceId} />}</TabsContent>)}
  </Tabs>;
}

async function listServices(kind: CredentialKind, workspaceId: string): Promise<Service[]> {
  if (kind === "git") return (await listGitConnectors()).map(item => ({ id: item.id, name: item.name, provider: item.provider, subtitle: item.baseUrl || (item.id !== item.name ? item.id : undefined), available: item.enabled }));
  const models = await listAvailableModels(workspaceId);
  return Array.from(new Map(models.map(model => [model.gatewayId, { id: model.gatewayId, name: model.gatewayName, subtitle: model.gatewayId !== model.gatewayName ? model.gatewayId : undefined, available: true }])).values());
}

function WorkspaceCredentialList({ workspaceId, kind }: { workspaceId: string; kind: CredentialKind }) {
  const { t } = useI18n();
  const [selection, setSelection] = useState<Selection | null>(null);
  const catalog = useQuery({ queryKey: ["workspace-credential-catalog", workspaceId, kind], queryFn: () => listServices(kind, workspaceId), retry: false });
  const credentials = useQuery({ queryKey: ["workspace-credentials", workspaceId, kind], queryFn: () => getWorkspaceCredentials(kind, workspaceId), retry: false });
  const services = [...catalog.data ?? []];
  for (const credential of credentials.data ?? []) {
    const id = credential.gatewayId ?? credential.connectorId ?? "";
    if (id && !services.some(service => service.id === id)) services.push({ id, name: id, available: false });
  }
  return <PageSection variant="plain">
    <p className="mb-3 max-w-3xl text-xs leading-5 text-muted-foreground">{t(`workspaceSettings.${kind}Hint`)}</p>
    {catalog.isLoading || credentials.isLoading ? <PageState size="compact" kind="loading" title={t("common.loading")} /> : catalog.isError || credentials.isError ? <PageState size="compact" kind="error" title={t("workspaceSettings.saveFailed")} action={<Button variant="outline" onClick={() => { void catalog.refetch(); void credentials.refetch(); }}>{t("common.retry")}</Button>} /> : !services.length ? <PageState size="compact" kind="empty" title={t("workspaceSettings.emptyCatalog")} /> : <Table aria-label={t(`workspaceSettings.${kind}`)} className="table-fixed text-xs">
      <TableHeader><TableRow><TableHead>{t("workspaceSettings.service")}</TableHead><TableHead className="w-48">{t("workspaceSettings.status")}</TableHead><TableHead className="w-60 text-right">{t("workspaceSettings.actions")}</TableHead></TableRow></TableHeader>
      <TableBody>{services.map(service => {
        const credential = credentials.data?.find(item => (item.gatewayId ?? item.connectorId) === service.id);
        const status = credential?.needsReauthorization ? "reauthorize" : credential?.configured ? "configured" : "unconfigured";
        const statusTone = status === "configured" ? "success" : status === "reauthorize" ? "warning" : "muted";
        return <TableRow key={service.id}>
          <TableCell className="py-3 whitespace-normal">
            <div className="flex min-w-0 items-center gap-3">
              <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-muted/40 text-muted-foreground">
                <ConnectorBrandIcon provider={service.provider} className="size-4.5" fallback={kind === "git" ? <GitBranch className="size-4" aria-hidden="true" /> : <Bot className="size-4" aria-hidden="true" />} />
              </span>
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="truncate font-medium text-foreground">{service.name}</span>
                  {!service.available && <Badge tone="muted">{t("workspaceSettings.serviceUnavailable")}</Badge>}
                </div>
                {service.subtitle && <span className="mt-0.5 block truncate text-2xs text-muted-foreground">{service.subtitle}</span>}
              </div>
            </div>
          </TableCell>
          <TableCell className="py-3"><Badge tone={statusTone}>{t(`workspaceSettings.${status}`)}</Badge></TableCell>
          <TableCell className="py-3 text-right"><TableActions><TableActionButton disabled={!service.available} onClick={() => setSelection({ service, credential, revoke: false })}>{credential?.configured || credential?.needsReauthorization ? <RotateCcw aria-hidden="true" /> : <SlidersHorizontal aria-hidden="true" />}{t(credential?.configured || credential?.needsReauthorization ? "workspaceSettings.rotate" : "workspaceSettings.configure")}</TableActionButton>{Boolean(credential?.configured || credential?.needsReauthorization) && <TableActionButton variant="destructive-ghost" onClick={() => setSelection({ service, credential, revoke: true })}><Trash2 aria-hidden="true" />{t("workspaceSettings.revoke")}</TableActionButton>}</TableActions></TableCell>
        </TableRow>;
      })}</TableBody>
    </Table>}
    {selection && <CredentialEditor key={`${kind}:${selection.service.id}`} workspaceId={workspaceId} kind={kind} selection={selection} onClose={() => setSelection(null)} />}
  </PageSection>;
}

function CredentialEditor({ workspaceId, kind, selection, onClose }: { workspaceId: string; kind: CredentialKind; selection: Selection; onClose: () => void }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [secret, setSecret] = useState("");
  const [revision, setRevision] = useState(selection.credential?.revision ?? 0);
  const [refreshed, setRefreshed] = useState(false);
  const key = ["workspace-credentials", workspaceId, kind];
  const save = useSettingsMutation({ meta: { feedback: { success: selection.revoke ? false : "feedback.settingsSaved", error: "inline" } }, mutationFn: () => selection.revoke ? deleteWorkspaceCredential(kind, workspaceId, selection.service.id, revision) : setWorkspaceCredential(kind, workspaceId, selection.service.id, secret, revision), onSuccess: () => { setSecret(""); void client.invalidateQueries({ queryKey: key }); if (kind === "llm") { void client.invalidateQueries({ queryKey: ["user"] }); void client.invalidateQueries({ queryKey: ["onboarding", "readiness"] }); } onClose(); } });
  const refresh = useMutation({ mutationFn: () => getWorkspaceCredentials(kind, workspaceId), onSuccess: values => { client.setQueryData(key, values); const current = values.find(item => (item.gatewayId ?? item.connectorId) === selection.service.id); setRevision(current?.revision ?? 0); setRefreshed(true); save.reset(); } });
  const close = () => { setSecret(""); onClose(); };
  const guard = useSettingsDraftGuard(Boolean(secret), save.isPending || refresh.isPending, close);
  const valid = selection.revoke ? revision > 0 : Boolean(secret && secret.trim() === secret);
  return <><Dialog open tone={selection.revoke ? "warning" : "default"} title={t(selection.revoke ? "workspaceSettings.confirmRevoke" : "workspaceSettings.configure")} eyebrow={selection.service.name} description={selection.service.subtitle || undefined} onClose={guard.requestClose} footer={<><Button variant="outline" disabled={save.isPending || refresh.isPending} onClick={guard.requestClose}>{t("workspaceSettings.cancel")}</Button>{selection.revoke ? <Button variant="destructive" disabled={!valid || save.isPending || refresh.isPending || save.isError} onClick={() => save.mutate()}>{save.isPending ? t("common.saving") : t("workspaceSettings.revoke")}</Button> : <SaveButton type="button" pending={save.isPending} disabled={!valid || refresh.isPending || save.isError} onClick={() => save.mutate()} />}</>}>
    {selection.revoke ? <p className="text-xs leading-6 text-muted-foreground">{t("workspaceSettings.revokeHint")}</p> : <PageFormField label={t("workspaceSettings.secret")} htmlFor="workspace-secret" hint={t("workspaceSettings.secretHint")}><Input id="workspace-secret" type="password" autoComplete="new-password" maxLength={16384} value={secret} disabled={save.isPending || refresh.isPending} onChange={event => { setSecret(event.target.value); setRefreshed(false); }} /></PageFormField>}
    {save.isError && <div role="alert" className="mt-4 grid gap-3"><p className="text-xs text-destructive">{t("workspaceSettings.saveFailed")}</p><Button variant="outline" size="sm" className="justify-self-start" disabled={refresh.isPending} onClick={() => refresh.mutate()}>{t("workspaceSettings.refresh")}</Button></div>}
    {refresh.isError && <p role="alert" className="mt-3 text-xs text-destructive">{t("workspaceSettings.saveFailed")}</p>}
    {refreshed && <p role="status" className="mt-3 text-xs text-muted-foreground">{t("workspaceSettings.secretHint")}</p>}
  </Dialog>{guard.confirmation}</>;
}
