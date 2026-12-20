import { clearedMCPRows, readMCPParameterRows, writeMCPParameterRows } from "./mcp-source-bindings";
import { previewSource } from "./mcp-create-definition";
import { useRef, useState } from "react";
import { useI18n } from "../components/use-i18n";
import { PageFormField, PageSection } from "../components/product/page";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import type { MCPConnection } from "../lib/mcp-assets-api";
import { MCPOpenAPIDocument } from "./mcp-openapi-document";
import { MCPKeyValueFields, MCPLocalFields, MCPOAuthFields } from "./mcp-source-fields";
import { initialLocalMCP, type MCPKeyValueRow } from "./mcp-create-definition";

export interface MCPSourceEditorProps {
  value: MCPConnection; sourceName?: string; disabled?: boolean; onChange: (value: MCPConnection) => void; onPendingChange?: (pending: boolean) => void;
  headerRows?: MCPKeyValueRow[]; onHeadersChange?: (rows: MCPKeyValueRow[]) => void;
  queryRows?: MCPKeyValueRow[]; onQueryChange?: (rows: MCPKeyValueRow[]) => void;
  environmentRows?: MCPKeyValueRow[]; onEnvironmentChange?: (rows: MCPKeyValueRow[]) => void;
  oauthSecret?: string; onOAuthSecretChange?: (value: string) => void;
}
/** 公共定义与可选的临时个人凭据分开受控，旧模板调用仍可复用。 */
export function MCPSourceEditor({ value, sourceName = "", disabled, onChange, onPendingChange, headerRows, onHeadersChange, queryRows, onQueryChange, environmentRows, onEnvironmentChange, oauthSecret, onOAuthSecretChange }: MCPSourceEditorProps) {
  const { t } = useI18n();
  const [documentMode, setDocumentMode] = useState(value.documentUrl ? "url" : "upload");
  const [envRows, setEnvRows] = useState<MCPKeyValueRow[]>(() => readMCPParameterRows(value, "env"));
  const [queryTemplates, setQueryTemplates] = useState<MCPKeyValueRow[]>(() => readMCPParameterRows(value, "query"));
  const [headerTemplates, setHeaderTemplates] = useState<MCPKeyValueRow[]>(() => readMCPParameterRows(value, "headers"));
  const branchRows = useRef({ header: headerRows ?? headerTemplates, query: queryRows ?? queryTemplates });
  const oauthDraft = useRef(value.auth?.oauth);
  const type = value.type ?? "remote_mcp";
  const authType = value.auth?.type ?? (Object.keys(value.query ?? {}).length || Object.keys(value.parameterBindings?.query ?? {}).length ? "query" : Object.keys(value.headers ?? {}).length || Object.keys(value.parameterBindings?.headers ?? {}).length ? "header" : "none");
  const update = (patch: Partial<MCPConnection>) => onChange({ ...value, ...patch });
  const changeQuery = (rows: MCPKeyValueRow[]) => { setQueryTemplates(rows); if (onQueryChange) onQueryChange(rows); else onChange(writeMCPParameterRows(value, "query", rows)); };
  const changeHeader = (rows: MCPKeyValueRow[]) => { setHeaderTemplates(rows); if (onHeadersChange) onHeadersChange(rows); else onChange(writeMCPParameterRows(value, "headers", rows)); };
  const changeEnv = (rows: MCPKeyValueRow[]) => { setEnvRows(rows); if (onEnvironmentChange) onEnvironmentChange(rows); else onChange(writeMCPParameterRows(value, "env", rows)); };
  const switchSource = (next: string) => {
    const keepAuthentication = next !== "local_mcp" && type !== "local_mcp";
    const headers = keepAuthentication ? clearedMCPRows(headerRows ?? headerTemplates) : [];
    const query = keepAuthentication ? clearedMCPRows(queryRows ?? queryTemplates) : [];
    changeHeader(headers); changeQuery(query); changeEnv([]); branchRows.current = { header: headers, query }; onOAuthSecretChange?.("");
    onChange(next === "local_mcp" ? initialLocalMCP() : previewSource({ type: next as MCPConnection["type"], url: "", auth: keepAuthentication && value.auth ? { ...value.auth, ...(value.auth.oauth ? { oauth: { ...value.auth.oauth, clientSecret: undefined } } : {}) } : { type: "none" } }, headers, [], query));
  };
  const switchAuthentication = (next: string) => {
    if (authType === "header") branchRows.current.header = clearedMCPRows(headerRows ?? headerTemplates);
    if (authType === "query") branchRows.current.query = clearedMCPRows(queryRows ?? queryTemplates);
    if (authType === "oauth") oauthDraft.current = value.auth?.oauth;
    const headers = next === "header" ? clearedMCPRows(branchRows.current.header) : [];
    const query = next === "query" ? clearedMCPRows(branchRows.current.query) : [];
    changeHeader(headers); changeQuery(query); onOAuthSecretChange?.("");
    onChange(previewSource({ ...value, auth: { type: next as "none" | "header" | "query" | "oauth", ...(next === "oauth" ? { oauth: { ...oauthDraft.current, clientSecret: undefined } } : {}) } }, headers, environmentRows ?? envRows, query));
  };
  return <div className="@container grid min-w-0 gap-5"><Tabs value={type} onValueChange={switchSource}><TabsList aria-label={t("mcp.gateway.source")} className="mb-5 grid h-auto w-full grid-cols-1 gap-1 @md:grid-cols-3"><TabsTrigger value="local_mcp" disabled={disabled}>{t("mcp.onboarding.local")}</TabsTrigger><TabsTrigger value="remote_mcp" disabled={disabled}>{t("mcp.gateway.remote")}</TabsTrigger><TabsTrigger value="openapi" disabled={disabled}>{t("mcp.gateway.openapi")}</TabsTrigger></TabsList>
    <TabsContent value="local_mcp"><MCPLocalFields source={value} sourceName={sourceName} rows={environmentRows ?? envRows} disabled={disabled} onChange={update} onRowsChange={changeEnv} /></TabsContent>
    {["remote_mcp", "openapi"].map(kind => <TabsContent value={kind} key={kind} className="grid gap-5"><PageFormField label={t(kind === "openapi" ? "mcp.onboarding.baseURL" : "mcp.mcpCreateDrawer.serviceUrl")}><Input aria-label={t(kind === "openapi" ? "mcp.onboarding.baseURL" : "mcp.mcpCreateDrawer.serviceUrl")} value={value.url ?? ""} disabled={disabled} onChange={event => update({ url: event.target.value })} placeholder="https://api.example.com" /></PageFormField>
      {kind === "remote_mcp" ? <PageFormField label={t("mcp.gateway.transport")}><SelectControl ariaLabel={t("mcp.gateway.transport")} placeholder={t("mcp.gateway.transport")} value={value.transport || "auto"} disabled={disabled} onChange={next => update({ transport: next as MCPConnection["transport"] })} options={[{ value: "auto", label: t("mcp.gateway.transportAuto") }, { value: "streamable-http", label: t("mcp.gateway.transportHTTP") }, { value: "sse", label: t("mcp.gateway.transportSSE") }]} /></PageFormField> : <Tabs value={documentMode} onValueChange={next => { setDocumentMode(next); update(next === "url" ? { document: undefined, documentUrl: "" } : { documentUrl: undefined, document: "" }); }}><TabsList aria-label={t("mcp.gateway.documentMode")} variant="underline" className="mb-4 w-full"><TabsTrigger value="url" variant="underline" disabled={disabled}>{t("mcp.gateway.fromURL")}</TabsTrigger><TabsTrigger value="upload" variant="underline" disabled={disabled}>{t("mcp.gateway.uploadDocument")}</TabsTrigger></TabsList><TabsContent value="upload"><MCPOpenAPIDocument value={value.document ?? ""} disabled={disabled} onPendingChange={onPendingChange} onChange={document => update({ document })} /></TabsContent><TabsContent value="url"><PageFormField label={t("mcp.gateway.documentURL")}><Input aria-label={t("mcp.gateway.documentURL")} value={value.documentUrl ?? ""} disabled={disabled} onChange={event => update({ documentUrl: event.target.value })} /></PageFormField></TabsContent></Tabs>}
    </TabsContent>)}
  </Tabs>{type !== "local_mcp" && <PageSection title={t("mcp.gateway.authentication")} actions={<SelectControl ariaLabel={t("mcp.gateway.authentication")} placeholder={t("mcp.gateway.authentication")} value={authType} disabled={disabled} onChange={switchAuthentication} options={[{ value: "none", label: t("mcp.gateway.none") }, { value: "header", label: t("mcp.gateway.header") }, { value: "query", label: t("mcp.gateway.query") }, { value: "oauth", label: t("mcp.gateway.oauth") }]} />}>{authType === "oauth" ? <MCPOAuthFields value={value.auth?.oauth ?? {}} secretLabel={t("mcp.binding.oauthSecret")} secretHint={t("mcp.binding.oauthSecretHelp")} disabled={disabled} onChange={oauth => update({ auth: { type: "oauth", oauth } })} secret={oauthSecret} onSecretChange={onOAuthSecretChange} /> : authType === "query" ? <MCPKeyValueFields rows={queryRows ?? queryTemplates} sourceName={sourceName} query disabled={disabled} onChange={changeQuery} /> : authType === "header" ? <MCPKeyValueFields rows={headerRows ?? headerTemplates} sourceName={sourceName} disabled={disabled} onChange={changeHeader} /> : <p className="text-xs text-muted-foreground">{t(authType === "none" ? "mcp.gateway.none" : "mcp.mcpCreateDrawer.doNotPastePersonalTokens")}</p>}</PageSection>}</div>;
}
export { mcpSourceIssue } from "./mcp-source-validation";
