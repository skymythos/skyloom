import { MCPValueField } from "./mcp-value-field";
import { createRequestId } from "../lib/request-id";
import { useEffect, useRef, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { useI18n } from "../components/use-i18n";
import { PageFormField, PageFormGrid } from "../components/product/page";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { Textarea } from "../components/ui/textarea";
import type { MCPConnection, MCPOAuthConfig } from "../lib/mcp-assets-api";
import { argumentLines, type MCPKeyValueRow } from "./mcp-create-definition";

export function MCPKeyValueFields({ rows, environment = false, query = false, disabled, sourceName = "", onChange }: { rows: MCPKeyValueRow[]; environment?: boolean; query?: boolean; disabled?: boolean; sourceName?: string; onChange: (rows: MCPKeyValueRow[]) => void }) {
  const { t } = useI18n();
  const label = t(environment ? "mcp.onboarding.environment" : query ? "mcp.onboarding.query" : "mcp.onboarding.headers");
  const update = (id: string, patch: Partial<MCPKeyValueRow>) => onChange(rows.map(row => row.id === id ? { ...row, ...patch } : row));
  return <div className="grid min-w-0 gap-3" role="group" aria-label={label}>
    <div><h3 className="text-xs font-medium">{label}</h3><p className="mt-1 text-xs leading-5 text-muted-foreground">{t("mcp.binding.help")}</p></div>
    {rows.map((row, index) => <div key={row.id} className="grid min-w-0 grid-cols-[minmax(0,0.8fr)_auto_minmax(0,1.4fr)_auto] items-end gap-2">
      <PageFormField label={t("mcp.onboarding.key")} className="min-w-0"><Input aria-label={t("mcp.onboarding.rowKey", { label, index: index + 1 })} value={row.name} disabled={disabled} autoComplete="off" onChange={event => update(row.id, { name: event.target.value })} /></PageFormField>
      <MCPValueField row={row} sourceName={sourceName} label={label} index={index + 1} disabled={disabled} onChange={patch => update(row.id, patch)} />
      <Button type="button" variant="ghost" size="icon" disabled={disabled} aria-label={t("mcp.onboarding.deleteRow", { label, index: index + 1 })} onClick={() => onChange(rows.filter(item => item.id !== row.id))}><Trash2 className="size-3.5" /></Button>
    </div>)}
    <Button type="button" variant="outline" size="sm" className="justify-self-start" disabled={disabled} onClick={() => onChange([...rows, { id: createRequestId(), name: "", value: "", binding: { kind: "literal", value: "" } }])}><Plus className="size-3.5" />{t("mcp.onboarding.addRow", { label })}</Button>
  </div>;
}
export function MCPLocalFields({ source, rows, disabled, sourceName, onChange, onRowsChange }: { source: MCPConnection; rows: MCPKeyValueRow[]; disabled?: boolean; sourceName?: string; onChange: (value: Partial<MCPConnection>) => void; onRowsChange: (rows: MCPKeyValueRow[]) => void }) {
  const { t } = useI18n();
  const [argumentsText, setArgumentsText] = useState((source.args ?? []).join("\n"));
  const observedArguments = useRef(JSON.stringify(source.args ?? []));
  const argumentsSnapshot = JSON.stringify(source.args ?? []);
  useEffect(() => {
    if (observedArguments.current === argumentsSnapshot) return;
    observedArguments.current = argumentsSnapshot;
    setArgumentsText((source.args ?? []).join("\n"));
  }, [argumentsSnapshot]);
  return <div className="grid gap-5"><PageFormField label={t("mcp.onboarding.command")} hint={t("mcp.onboarding.commandHelp")}><Input aria-label={t("mcp.onboarding.command")} value={source.command ?? ""} disabled={disabled} onChange={event => onChange({ command: event.target.value })} /></PageFormField><PageFormField label={t("mcp.onboarding.arguments")}><Textarea aria-label={t("mcp.onboarding.arguments")} value={argumentsText} placeholder={t("mcp.onboarding.argumentsPlaceholder")} rows={3} disabled={disabled} onChange={event => { setArgumentsText(event.target.value); const args = argumentLines(event.target.value); observedArguments.current = JSON.stringify(args); onChange({ args }); }} /></PageFormField><MCPKeyValueFields rows={rows} environment sourceName={sourceName} disabled={disabled} onChange={onRowsChange} /><p className="text-xs leading-5 text-muted-foreground">{t("mcp.onboarding.localHelp")}</p></div>;
}
export function MCPOAuthFields({ value, disabled, onChange, secret, onSecretChange, secretLabel, secretHint }: { value: MCPOAuthConfig; disabled?: boolean; onChange: (value: MCPOAuthConfig) => void; secret?: string; onSecretChange?: (value: string) => void; secretLabel?: string; secretHint?: string }) {
  const { t } = useI18n();
  const [scopes, setScopes] = useState((value.scopes ?? []).join(" "));
  const update = (patch: Partial<MCPOAuthConfig>) => onChange({ ...value, ...patch });
  const configured = value.clientSecretConfigured === true;
  const clearing = value.clientSecretAction === "clear";
  const changeSecret = (next: string) => onSecretChange ? onSecretChange(next) : update({ clientSecret: next || undefined, clientSecretAction: next ? "replace" : configured && !clearing ? "keep" : clearing ? "clear" : undefined });
  return <div className="grid gap-5"><p className="text-xs leading-5 text-muted-foreground">{t("mcp.onboarding.oauthHelp")}</p><PageFormGrid columns={2}><PageFormField label={t("mcp.gateway.clientID")} hint={t("mcp.onboarding.clientIDHelp")}><Input aria-label={t("mcp.gateway.clientID")} value={value.clientId ?? ""} disabled={disabled} onChange={event => update({ clientId: event.target.value })} /></PageFormField><PageFormField label={secretLabel ?? t(onSecretChange ? "mcp.onboarding.clientSecret" : "mcp.gateway.clientSecret")} hint={configured ? t(clearing ? "mcp.binding.oauthSecretClearing" : "mcp.binding.oauthSecretConfigured") : secretHint ?? t("mcp.onboarding.secretHelp")}><Input aria-label={secretLabel ?? t(onSecretChange ? "mcp.onboarding.clientSecret" : "mcp.gateway.clientSecret")} type="password" autoComplete="off" value={onSecretChange ? secret ?? "" : value.clientSecret ?? ""} disabled={disabled} onChange={event => changeSecret(event.target.value)} />{configured && !onSecretChange && <Button type="button" variant="link" size="sm" className="justify-self-start px-0" disabled={disabled} onClick={() => update({ clientSecret: undefined, clientSecretAction: clearing ? "keep" : "clear" })}>{t(clearing ? "mcp.binding.oauthSecretKeep" : "mcp.binding.oauthSecretClear")}</Button>}</PageFormField></PageFormGrid><PageFormField label={t("mcp.gateway.scopes")}><Input aria-label={t("mcp.gateway.scopes")} value={scopes} disabled={disabled} onChange={event => { setScopes(event.target.value); update({ scopes: event.target.value.split(/\s+/).filter(Boolean) }); }} /></PageFormField></div>;
}
