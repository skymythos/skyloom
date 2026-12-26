import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Pencil, ShieldCheck } from "lucide-react";
import type { AuthIdentity } from "../lib/types";
import { hasPlatformPermission } from "../lib/permissions";
import { listBuiltinMCPPolicies, saveBuiltinMCPPolicy, type BuiltinMCPPolicy } from "../lib/builtin-mcp-policy-api";
import { useI18n } from "../components/use-i18n";
import { officialMCPDescription } from "../lib/builtin-mcp-descriptions";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";
import { Checkbox } from "../components/ui/checkbox";
import { Dialog } from "../components/ui/dialog";
import { MultiSelect } from "../components/ui/multi-select";
import { Switch } from "../components/ui/switch";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { ConnectorStatusBadge } from "./connectors/connector-dialog-chrome";

const policyKey = ["admin", "builtin-mcp-policies"] as const;
export function canManageBuiltinMCPs(identity: AuthIdentity | undefined) {
  return hasPlatformPermission(identity, "platform.capabilities:manage");
}
export function BuiltinMCPPolicyManager({ identity }: { identity: AuthIdentity | undefined }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  if (!canManageBuiltinMCPs(identity)) return null;
  return <><Button variant="outline" onClick={() => setOpen(true)}><ShieldCheck size={14} />{t("mcp.policy.manage")}</Button>
    {open && <PolicyDialog onClose={() => setOpen(false)} />}</>;
}
function PolicyDialog({ onClose }: { onClose: () => void }) {
  const { t, formatError } = useI18n();
  const [selected, setSelected] = useState<BuiltinMCPPolicy | null>(null);
  const [busy, setBusy] = useState(false);
  const query = useQuery({ queryKey: policyKey, queryFn: listBuiltinMCPPolicies, retry: false });
  return <Dialog open title={t("mcp.policy.manage")} description={t("mcp.policy.description")} headerLeading={<span className="grid size-10 shrink-0 place-items-center rounded-xl border border-border-card bg-surface-subtle text-muted-foreground"><ShieldCheck className="size-5" aria-hidden="true" /></span>} onClose={onClose} closeDisabled={busy} busy={busy} className="w-full max-w-3xl" footer={!selected ? <Button variant="outline" disabled={busy} onClick={onClose}>{t("common.close")}</Button> : undefined}>
    {selected ? <PolicyEditor key={selected.assetId} policy={selected} onBack={() => setSelected(null)} onBusy={setBusy} /> : <>
      {query.isPending && <p role="status" className="text-xs">{t("mcp.policy.loading")}</p>}
      {query.isError && <div role="alert" className="mb-3 text-xs text-destructive"><p>{t("mcp.policy.failed")}: {formatError(query.error)}</p><Button variant="outline" onClick={() => void query.refetch()}>{t("mcp.policy.refresh")}</Button></div>}
      {query.isSuccess && query.data.length === 0 && <p className="text-xs text-muted-foreground">{t("mcp.policy.empty")}</p>}
      {Boolean(query.data?.length) && !query.isError && <div className="mb-3 flex justify-end"><Button variant="outline" disabled={query.isFetching} onClick={() => void query.refetch()}>{t("mcp.policy.refresh")}</Button></div>}
      {Boolean(query.data?.length) && <Table><TableHeader><TableRow><TableHead>MCP</TableHead><TableHead>{t("mcp.policy.status")}</TableHead><TableHead className="w-28 text-right">{t("mcp.policy.action")}</TableHead></TableRow></TableHeader><TableBody>
        {query.data?.map(item => <TableRow key={item.assetId}><TableCell className="whitespace-normal"><span className="break-words font-medium">{item.displayName}</span><p className="mt-1 break-words text-xs text-muted-foreground">{officialMCPDescription(t, item.name, item.description, { builtin: true })}</p></TableCell><TableCell className="whitespace-nowrap"><ConnectorStatusBadge tone={item.enabled ? "success" : "muted"} label={t(item.enabled ? "mcp.policy.enabled" : "mcp.policy.disabled")} /></TableCell><TableCell className="text-right"><TableActions><TableActionButton onClick={() => setSelected(item)} aria-label={`${t("mcp.policy.edit")} ${item.displayName}`}><Pencil aria-hidden="true" />{t("mcp.policy.edit")}</TableActionButton></TableActions></TableCell></TableRow>)}
      </TableBody></Table>}
    </>}
  </Dialog>;
}
function PolicyEditor({ policy, onBack, onBusy }: { policy: BuiltinMCPPolicy; onBack: () => void; onBusy: (busy: boolean) => void }) {
  const { t, formatError } = useI18n();
  const client = useQueryClient();
  const [enabled, setEnabled] = useState(policy.enabled);
  const [allowedTools, setAllowedTools] = useState<string[] | null>(policy.allowedTools);
  const save = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationFn: () => saveBuiltinMCPPolicy({ assetId: policy.assetId, enabled, allowedTools, expectedRevision: policy.revision }),
    onMutate: () => onBusy(true),
    onSuccess: (saved) => {
      client.setQueryData<BuiltinMCPPolicy[]>(policyKey, current => current?.map(item => item.assetId === saved.assetId ? saved : item));
      for (const queryKey of [["marketplace-assets"], ["marketplace-asset"], ["capabilities"], ["marketplace-mcp-tools"], ["mcp-tools"]]) void client.invalidateQueries({ queryKey });
      onBack();
    }, onSettled: () => onBusy(false),
  });
  return <form className="space-y-5" onSubmit={event => { event.preventDefault(); if (!save.isPending) save.mutate(); }}>
    <h3 className="break-words text-sm font-semibold">{policy.displayName}</h3>
    <label className="flex items-center justify-between gap-4 text-xs"><span>{t("mcp.policy.enable")}</span><Switch checked={enabled} onCheckedChange={setEnabled} disabled={save.isPending} /></label>
    <fieldset disabled={!enabled || save.isPending} className="space-y-3 disabled:opacity-60">
      <label className="flex items-center gap-2 text-xs"><Checkbox disabled={policy.tools.length === 0 && allowedTools === null} checked={allowedTools === null} onCheckedChange={checked => setAllowedTools(checked === true ? null : [...policy.tools])} /><span>{t("mcp.policy.all")}</span></label>
      {allowedTools !== null && <MultiSelect label={t("mcp.policy.tools")} placeholder={t("mcp.policy.selectTools")} options={policy.tools.map(name => ({ value: name, label: name }))} value={allowedTools} onValueChange={setAllowedTools} searchable disabled={!enabled || save.isPending} />}
      {policy.tools.length === 0 && <p className="text-xs text-muted-foreground">{t("mcp.policy.noTools")}</p>}
      {allowedTools?.length === 0 && <p role="status" className="text-xs text-muted-foreground">{t("mcp.policy.none")}</p>}
    </fieldset>
    {save.isError && <p role="alert" className="break-words text-xs text-destructive">{formatError(save.error)}</p>}
    <div className="flex justify-end gap-2"><Button variant="outline" type="button" onClick={onBack} disabled={save.isPending}>{t("mcp.policy.back")}</Button><SaveButton pending={save.isPending}>{t("mcp.policy.save")}</SaveButton></div>
  </form>;
}
