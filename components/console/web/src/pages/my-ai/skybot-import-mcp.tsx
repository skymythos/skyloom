import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Alert, AlertDescription } from "../../components/ui/alert";
import { Button } from "../../components/ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../../components/ui/disclosure";
import { Input } from "../../components/ui/input";
import { SelectControl } from "../../components/ui/select";
import { useI18n } from "../../components/use-i18n";
import { getMarketplaceAsset } from "../../lib/http-api";
import { listArtifactEnvironmentValues } from "../../lib/environment-config-api";
import { mcpAssetEnvironmentVariables, mcpAssetVariables } from "../../lib/mcp-assets-api";
import { mcpEnvironmentKeys } from "../../lib/mcp-value-bindings";
import { importMCPConnection, localAssetName, type MCPImportOptions } from "../../lib/skybot-import";
import { readExistingMCPConnection } from "../../lib/skybot-import-diff";
import { skybotImportConnectorHref } from "../../lib/skybot-import-draft";
import type { LocalImportItem } from "../../lib/skybot-import-package";
import type { MarketplaceAsset } from "../../lib/types";
import { connectorMCPContent } from "../connector-types";
import { useMCPEnvironmentReadiness } from "../mcp-environment-requirements";

export function MCPCredentialStatus({ assetId, workspaceId, ownerId }: { assetId: string; workspaceId: string; ownerId: string }) {
  const { t } = useI18n();
  const asset = useQuery({ queryKey: ["marketplace-asset", assetId, ownerId], queryFn: () => getMarketplaceAsset(assetId), retry: false, refetchOnMount: "always" });
  const content = asset.data && asset.data.kind === "mcp" && asset.data.status === "active" ? connectorMCPContent(asset.data) : undefined;
  const keys = content ? mcpAssetVariables(content) : [];
  const environmentKeys = content ? mcpAssetEnvironmentVariables(content) : [];
  const environment = useMCPEnvironmentReadiness(environmentKeys, ownerId);
  const values = useQuery({ queryKey: ["connector-mcp-values", workspaceId, assetId, "current", "default", ownerId], queryFn: () => listArtifactEnvironmentValues({ artifactKind: "mcp", artifactId: assetId, artifactVersion: "current", workspaceId, environmentId: "default" }), enabled: Boolean(content && keys.length), retry: false, refetchOnMount: "always" });
  if (asset.isPending || content && environmentKeys.length > 0 && (environment.personal.isPending || environment.variables.isPending) || content && keys.length > 0 && values.isPending) return <span className="text-xs text-muted-foreground">{t("common.loading")}</span>;
  if (asset.isError || !content || environment.personal.isError || environment.variables.isError || values.isError) return <span role="status" className="text-xs text-muted-foreground">{t("skybot.import.credentialsUnknown")} <Button variant="link" size="inline" onClick={() => { void asset.refetch(); if (environment.personal.isError) void environment.personal.refetch(); if (environment.variables.isError) void environment.variables.refetch(); if (values.isError) void values.refetch(); }}>{t("common.retry")}</Button></span>;
  if (!keys.length && !environmentKeys.length) return null;
  const ready = environment.ready && keys.every(key => values.data?.find(value => value.key === key)?.configured);
  return <><span role="status" className="text-xs text-muted-foreground">{t(ready ? "skybot.import.credentialsReady" : "skybot.import.credentialsMissing")}</span><Button asChild variant="link" size="inline"><Link to={skybotImportConnectorHref(workspaceId, assetId)}>{t(ready ? "skybot.import.manageCredentials" : "skybot.import.configureCredentials")}</Link></Button></>;
}

export function MCPImportReview({ item, options, existingMCP, conflict = false, busy, onOptions }: {
  item: Extract<LocalImportItem, { kind: "mcp" }>;
  options?: MCPImportOptions;
  existingMCP?: MarketplaceAsset;
  conflict?: boolean;
  busy: boolean;
  onOptions: (options: MCPImportOptions) => void;
}) {
  const { t, formatError } = useI18n();
  const data = item.mcp;
  const existingConn = existingMCP ? readExistingMCPConnection(existingMCP, localAssetName(item)) : undefined;
  let keys: string[] = [];
  let error: unknown;
  try { keys = mcpEnvironmentKeys(importMCPConnection(localAssetName(item), data, options).parameterBindings); }
  catch (cause) { error = cause; }
  const unsupportedStdio = data.transport === "stdio" && error !== undefined;
  return <div className="grid min-w-0 gap-4 text-xs">
    {!unsupportedStdio && <p className="text-muted-foreground">{t(existingMCP && !conflict ? "skybot.import.updatePreservesCredentials" : "skybot.import.connectionReview")}</p>}
    {data.transport !== "stdio" && <label className="grid gap-1">{t("skybot.import.endpoint")}<Input value={options?.endpoint ?? data.url ?? ""} disabled={busy} onChange={event => onOptions({ ...options, endpoint: event.target.value })} /></label>}
    {Boolean(data.headerNames?.length && data.queryNames?.length) && <label className="grid gap-1">{t("skybot.import.authMode")}<SelectControl ariaLabel={t("skybot.import.authMode")} placeholder={t("skybot.import.authMode")} value={options?.auth ?? ""} disabled={busy}
      onChange={value => onOptions({ ...options, auth: value === "header" ? "header" : "query" })}
      options={[{ value: "header", label: t("skybot.import.authHeader") }, { value: "query", label: t("skybot.import.authQuery") }]} /></label>}
    {unsupportedStdio && (
      <Alert variant="warning">
        <AlertDescription className="text-xs">{formatError(error, "skybot.import.stdioReview")}</AlertDescription>
      </Alert>
    )}
    {!unsupportedStdio && error !== undefined && <p role="alert" className="text-destructive">{formatError(error, "skybot.import.failed")}</p>}
    {keys.length > 0 && <p className="break-all text-muted-foreground"><code>{keys.join(" · ")}</code></p>}
    {Boolean(data.bearerHeaderNames?.length) && <p className="text-muted-foreground">{t("skybot.import.envHelp")}</p>}
    {existingConn && (
      <DisclosureRoot className="min-w-0 border-t border-border pt-3">
        <DisclosureTrigger asChild><Button variant="link" size="inline">{t("skybot.import.existingConfig")}</Button></DisclosureTrigger>
        <DisclosureContent><pre className="mt-3 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-muted/40 p-3 font-mono text-xs">{JSON.stringify(existingConn, null, 2)}</pre></DisclosureContent>
      </DisclosureRoot>
    )}
    <DisclosureRoot className="min-w-0 border-t border-border pt-3">
      <DisclosureTrigger asChild><Button variant="link" size="inline">{t("skybot.import.configContents")}</Button></DisclosureTrigger>
      <DisclosureContent><pre className="mt-3 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-muted/40 p-3 font-mono text-xs">{JSON.stringify(data, null, 2)}</pre></DisclosureContent>
    </DisclosureRoot>
  </div>;
}
