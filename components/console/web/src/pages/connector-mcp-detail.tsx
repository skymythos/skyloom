import { MCPEnvironmentRequirements, useMCPEnvironmentReadiness } from "./mcp-environment-requirements";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { PageSection, PageState } from "../components/product/page";
import { Button } from "../components/ui/button";
import { useI18n } from "../components/use-i18n";
import { listArtifactEnvironmentValues } from "../lib/environment-config-api";
import { getMarketplaceAsset } from "../lib/http-api";
import { getMCPConnectionStatus, mcpAssetEnvironmentVariables, mcpAssetVariables, type MCPBindingInput } from "../lib/mcp-assets-api";
import { createRequestId } from "../lib/request-id";
import { personalMCPRequirement } from "../lib/personal-environment-requirements";
import { connectorKeys, connectorMCPContent } from "./connector-types";
import { connectorDraftKey } from "./connector-drafts";
import { MCPConnectorParameters } from "./connector-mcp-parameters";
import { MCPConnectorTools } from "./connector-mcp-tools";
import { useConnectorLabels } from "./connector-presentation";
import { mcpPersonalParameterLabels } from "./mcp-personal-parameter-labels";
import type { MCPConnector } from "./connector-types";

export interface MCPConnectorDetailProps {
  entry: MCPConnector;
  workspaceId: string;
  userId: string;
  workspaceName: string;
}

/** 个人连接始终使用当前保存定义；registry 仍由运行时承接。 */
export function MCPConnectorDetail({ entry, workspaceId, userId, workspaceName }: MCPConnectorDetailProps) {
  const { t, formatError } = useI18n();
  const labels = useConnectorLabels();
  const sourceId = entry.kind === "mcp" ? entry.asset.id : entry.capability.id;
  const asset = useQuery({ queryKey: ["marketplace-asset", sourceId, userId], queryFn: () => getMarketplaceAsset(sourceId), enabled: entry.kind === "mcp", retry: false });
  const item = entry.kind === "mcp" ? asset.data : undefined;
  const content = item ? connectorMCPContent(item) : undefined;
  const connection = content && Object.values(content.mcpServers)[0];
  const binding: MCPBindingInput = { assetId: sourceId, workspaceId, version: "current", environmentId: "default" };
  const draftKey = connectorDraftKey(entry.kind, entry.id, "current", "default");
  const keys = content ? mcpAssetVariables(content) : [];
  const environmentKeys = content ? mcpAssetEnvironmentVariables(content) : [];
  const environment = useMCPEnvironmentReadiness(environmentKeys, userId);
  const requirement = item && personalMCPRequirement(item);
  const values = useQuery({ queryKey: ["connector-mcp-values", workspaceId, sourceId, "current", "default", userId], queryFn: () => listArtifactEnvironmentValues({ artifactKind: "mcp", artifactId: sourceId, artifactVersion: "current", workspaceId, environmentId: "default" }), enabled: entry.kind === "mcp" && Boolean(content) && keys.length > 0, retry: false });
  const oauthStatus = useQuery({ queryKey: connectorKeys.mcpStatus(workspaceId, sourceId, "current", "default", userId), queryFn: () => getMCPConnectionStatus(t, binding, createRequestId()), enabled: entry.kind === "mcp" && Boolean(content && connection?.auth?.type === "oauth") && environment.ready, retry: false });
  const parametersReady = (keys.length === 0 || values.isSuccess && keys.every(key => values.data.find(value => value.key === key)?.configured)) && environment.ready;
  const oauthReady = connection?.auth?.type !== "oauth" || oauthStatus.isSuccess && (oauthStatus.data.authStatus === "authorized" || oauthStatus.data.authStatus === "connected");
  const registryDefinition = entry.kind === "registry" ? entry.capability.draft?.manifest.raw ?? entry.capability.releases.find(value => value.version === entry.capability.tags.latest)?.manifest.raw ?? entry.capability.releases.find(value => !value.yankedAt)?.manifest.raw : undefined;
  return <div className="grid min-w-0 gap-6">
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border-card bg-surface-subtle px-4 py-3">
      <div className="flex flex-wrap items-center gap-x-6 gap-y-2 text-xs">
        <div className="flex items-center gap-1.5">
          <span className="text-muted-foreground">{t("connectors.personal.workspace")}:</span>
          <span className="font-medium text-foreground">{workspaceName}</span>
        </div>
        <div className="flex items-center gap-1.5">
          <span className="text-muted-foreground">{t("connectors.personal.authMethod")}:</span>
          <span className="font-medium text-foreground">{labels.method(entry)}</span>
        </div>
      </div>
      {entry.kind === "mcp" && <Button asChild variant="outline" size="sm"><Link to={`/w/${encodeURIComponent(workspaceId)}/marketplace/mcps/${encodeURIComponent(sourceId)}`}>{t("connectors.mcp.openMarketplace")}</Link></Button>}
    </div>
    {entry.kind === "mcp" && asset.isPending && <PageState kind="loading" title={t("common.loading")} />}
    {entry.kind === "mcp" && asset.isError && <PageState kind="error" title={formatError(asset.error, "connectors.mcp.assetFailed")} />}
    {entry.kind === "mcp" && asset.isSuccess && (item?.kind !== "mcp" || item.status !== "active" || !content) && <PageState kind="error" title={t("connectors.lifecycle.definitionMissing")} />}
    {entry.kind === "registry" && !registryDefinition && <PageState kind="error" title={t("connectors.lifecycle.definitionMissing")} />}
    {entry.kind === "registry" && registryDefinition && <RegistryMCPReadOnly workspaceId={workspaceId} capabilityId={sourceId} definition={registryDefinition} />}
    {entry.kind === "mcp" && asset.isSuccess && item?.kind === "mcp" && item.status === "active" && content && <>
      {requirement && <MCPEnvironmentRequirements mcp={requirement} workspaceId={workspaceId} userId={userId} state={environment} />}
      <MCPConnectorParameters environmentReady={environment.ready} binding={binding} draftKey={draftKey} userId={userId} workspaceName={workspaceName} connectorEntryId={entry.id} labels={mcpPersonalParameterLabels(content)} keys={keys} authType={connection?.auth?.type ?? "none"} />
      {connection?.type === "local_mcp" ? <PageSection title={t("connectors.mcp.tools")}><p className="text-xs text-muted-foreground">{t("connectors.mcp.runtimeTools")}</p></PageSection> : <MCPConnectorTools binding={binding} draftKey={draftKey} userId={userId} ready={parametersReady && oauthReady} />}
    </>}
  </div>;
}

function RegistryMCPReadOnly({ workspaceId, capabilityId, definition }: { workspaceId: string; capabilityId: string; definition: string }) {
  const { t } = useI18n();
  return <>
    <PageSection title={t("connectors.lifecycle.currentDefinition")} description={t("connectors.lifecycle.registryReadOnly")} actions={<Button asChild variant="outline"><Link to={`/w/${encodeURIComponent(workspaceId)}/marketplace/mcps/${encodeURIComponent(capabilityId)}`}>{t("connectors.mcp.openMarketplace")}</Link></Button>}>
      <pre className="max-h-80 overflow-auto bg-muted/40 p-4 font-mono text-xs leading-6">{definition}</pre>
    </PageSection>
    <PageSection title={t("connectors.mcp.tools")}><p className="text-xs text-muted-foreground">{t("connectors.mcp.runtimeTools")}</p></PageSection>
  </>;
}
