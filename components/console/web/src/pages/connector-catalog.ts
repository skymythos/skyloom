import { useMCPEnvironmentReadiness } from "./mcp-environment-requirements";
import { useQueries, useQuery } from "@tanstack/react-query";
import { useI18n } from "../components/use-i18n";
import { officialMCPDescription } from "../lib/builtin-mcp-descriptions";
import { getTrackerCredentials, getTrackerOAuthStatus, listTrackerConnectors } from "../api/tracker-connectors";
import { getCustomConnectorAuthorizations, getUserGitCredentials, getUserLLMCredentials, listAllAvailableModels, listCapabilities, listCustomConnectors, listEnterpriseConnections, listEnterpriseProviders, listGitConnectors, listMarketplaceAssets, listWorkspaceConnectorDefinitions } from "../lib/http-api";
import { getMCPConnectionStatus, isMCPMissingParameters, mcpAssetEnvironmentVariables, mcpAssetVariables } from "../lib/mcp-assets-api";
import { listArtifactEnvironmentValues } from "../lib/environment-config-api";
import { createRequestId } from "../lib/request-id";
import type { AuthIdentity, ModelProfile, MarketplaceAsset } from "../lib/types";
import { deepSeekPersonalModel, personalModelConnectorId, useSkybotPersonalModelKeys } from "../lib/skybot-personal-models";
import { useSkybotCapabilities } from "../lib/skybot-capabilities-api";
import { useSkybotSubscriptions } from "../lib/skybot-subscriptions";
import { connectorKeys, connectorMCPContent, type ConnectorEntry, type ConnectorStatus, type MCPConnector, type OrdinaryConnector } from "./connector-types";

type QueryState = { status: "pending" | "error" | "success" };

export function credentialStatus(query: QueryState, value?: { configured: boolean; needsReauthorization?: boolean }): ConnectorStatus {
  if (query.status !== "success") return query.status === "pending" ? "loading" : "unknown";
  return value?.needsReauthorization ? "reauthorize" : value?.configured ? "connected" : "disconnected";
}

/** 目录负责可见资源和服务端状态；草稿与写请求由各资源详情拥有。 */
export function useConnectorCatalog(identity: AuthIdentity, workspaceId: string, requestedConnector = "") {
  const userId = identity.userId;
  const { t } = useI18n();
  const personalKeys = useSkybotPersonalModelKeys(userId);
  const subscriptions = useSkybotSubscriptions(workspaceId, userId);
  const skybotCapabilities = useSkybotCapabilities(workspaceId, { enabled: Boolean(userId && workspaceId) });
  const organizationId = identity.workspaceMemberships?.find(item => item.workspaceId === workspaceId)?.organizationId ?? "";
  const git = useQuery({ queryKey: ["git-connectors", "available"], queryFn: listGitConnectors });
  const gitCredentials = useQuery({ queryKey: connectorKeys.git(userId), queryFn: () => getUserGitCredentials() });
  const tracker = useQuery({ queryKey: connectorKeys.trackerSites(), queryFn: listTrackerConnectors });
  const trackerCredentials = useQuery({ queryKey: connectorKeys.tracker(userId), queryFn: () => getTrackerCredentials() });
  // Jira 用按用户+工作区归属的 OAuth 授权，Linear 用个人 API Key；状态查询必须按 connector 分开。
  const jiraSites = (tracker.data ?? []).filter(item => item.enabled && item.provider === "jira");
  const jiraGrants = useQueries({ queries: jiraSites.map(site => ({
    queryKey: connectorKeys.trackerOAuth(workspaceId, site.id),
    queryFn: () => getTrackerOAuthStatus(site.id, workspaceId),
    enabled: Boolean(workspaceId),
    retry: false,
  })) });
  const models = useQuery({ queryKey: ["models", "available", "credentials", workspaceId, userId], queryFn: () => listAllAvailableModels(workspaceId) });
  const modelCredentials = useQuery({ queryKey: connectorKeys.model(userId, workspaceId), queryFn: () => getUserLLMCredentials(undefined, workspaceId) });
  const providers = useQuery({ queryKey: ["enterprise-connectors", "available", organizationId], queryFn: () => listEnterpriseProviders(organizationId), enabled: Boolean(organizationId) });
  const connections = useQuery({ queryKey: connectorKeys.enterprise(workspaceId, userId), queryFn: () => listEnterpriseConnections(workspaceId) });
  const governance = useQuery({ queryKey: ["governance", workspaceId, "connectors"], queryFn: () => listWorkspaceConnectorDefinitions(workspaceId) });
  const custom = useQuery({ queryKey: ["custom-connectors", workspaceId], queryFn: () => listCustomConnectors(workspaceId) });
  const customAuth = useQuery({ queryKey: connectorKeys.custom(workspaceId, userId), queryFn: () => getCustomConnectorAuthorizations(workspaceId) });
  const mcps = useMCPCatalog(workspaceId, userId);
  const exposed = (id: string) => governance.isSuccess && governance.data.find(item => item.id === id)?.exposed !== false;
  const gitEntries: OrdinaryConnector[] = (git.data ?? []).filter(item => item.enabled && exposed(`git-${item.id}`)).map(site => {
    const credential = gitCredentials.data?.find(item => item.connectorId === site.id);
    return { id: `git:${site.id}`, kind: "git", name: site.name, description: site.baseUrl, site, credential, status: credentialStatus(git.isError ? { status: "error" } : gitCredentials, credential) };
  });
  const modelEntries: OrdinaryConnector[] = groupModels(models.data ?? []).filter(item => exposed(`llm-${item.gatewayId}`)).map(item => {
    const credential = modelCredentials.data?.find(value => value.gatewayId === item.gatewayId);
    return { ...item, id: `model:${item.gatewayId}`, kind: "model", credential, status: credentialStatus(models.isError ? { status: "error" } : modelCredentials, credential) };
  });
  const officialReady = personalKeys.isSuccess && personalKeys.data.some(key => key.gatewayId === deepSeekPersonalModel.keys[0] && key.configured && !key.needsReauthorization);
  const subscriptionReady = subscriptions.some(query => query.isSuccess && query.data === "connected");
  const personalStatusPending = personalKeys.isPending || subscriptions.some(query => query.isPending);
  const personalStatusFailed = personalKeys.isError || subscriptions.some(query => query.isError);
  modelEntries.push({
    id: personalModelConnectorId, kind: "model", gatewayId: "chatgpt-subscription",
    name: t("connectors.skybot.name"), description: t("connectors.skybot.description"), models: [],
    status: officialReady || subscriptionReady ? "ready" : personalStatusPending ? "loading" : personalStatusFailed ? "unknown" : "disconnected",
  });
  const enterpriseEntries: OrdinaryConnector[] = (providers.data ?? []).filter(item => (item.contentGrantEnabled ?? (item.active && item.enabled)) && (item.capabilities?.documents ?? true)).map(provider => {
    const owned = (connections.data ?? []).filter(item => item.ownerUserId === userId && item.workspaceId === workspaceId && item.provider === provider.id).sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt));
    const connection = owned.find(item => item.status === "active") ?? owned[0];
    const renewable = provider.id === "lark" || provider.id === "feishu";
    const expired = connection?.status === "expired" || !renewable && Boolean(connection?.expiresAt && Date.parse(connection.expiresAt) <= Date.now());
    return { id: `enterprise:${provider.id}`, kind: "enterprise", name: provider.name, description: provider.id, provider, connection, status: connections.isSuccess && expired ? "reauthorize" : credentialStatus(connections, { configured: connection?.status === "active" }) };
  });
  const trackerEntries: OrdinaryConnector[] = (tracker.data ?? []).filter(item => item.enabled && exposed(`tracker-${item.id}`)).map(site => {
    const base = { id: `tracker:${site.id}`, kind: "tracker" as const, name: site.name, description: site.baseUrl, site };
    if (site.provider === "jira") {
      const grant = jiraGrants[jiraSites.findIndex(item => item.id === site.id)];
      const oauth = grant?.data;
      const status: ConnectorStatus = !grant || grant.isPending ? "loading" : grant.isError ? "unknown"
        : !oauth?.authorized ? "disconnected"
          : oauth.expiresAt && Date.parse(oauth.expiresAt) <= Date.now() ? "reauthorize" : "connected";
      return { ...base, oauth, status };
    }
    const credential = trackerCredentials.data?.find(item => item.connectorId === site.id);
    return { ...base, credential, status: credentialStatus(tracker.isError ? { status: "error" } : trackerCredentials, credential) };
  });
  const customEntries: OrdinaryConnector[] = (custom.data ?? []).filter(item => item.exposed && exposed(item.id)).map(definition => {
    const authorization = customAuth.data?.find(item => item.connectorId === definition.id);
    const expired = authorization?.configured && Boolean(authorization.expiresAt && Date.parse(authorization.expiresAt) <= Date.now());
    return { id: `custom:${definition.id}`, kind: "custom", name: definition.name, description: definition.description, definition, authorization, status: customAuth.isSuccess && expired ? "reauthorize" : credentialStatus(customAuth, authorization) };
  });
  const allMcpEntries = useMCPStatuses(mcps.data ?? [], workspaceId, userId);
  const installedMcpIds = new Set(
    (skybotCapabilities.data?.items ?? []).filter(item => item.kind === "mcp").map(item => item.id),
  );
  const mcpEntries = allMcpEntries.filter(entry => {
    const rawId = entry.kind === "mcp" ? entry.asset.id : entry.capability.id;
    const isFocused = Boolean(
      requestedConnector &&
        (entry.id === requestedConnector ||
          rawId === requestedConnector ||
          entry.id === `mcp:${requestedConnector}` ||
          entry.id === `registry:${requestedConnector}`),
    );
    return installedMcpIds.has(rawId) || entry.status === "connected" || isFocused;
  });
  const entries: ConnectorEntry[] = [...gitEntries, ...modelEntries, ...enterpriseEntries, ...trackerEntries, ...customEntries, ...mcpEntries];
  const queries = [git, gitCredentials, tracker, trackerCredentials, models, modelCredentials, connections, governance, custom, customAuth, mcps, skybotCapabilities, ...jiraGrants, ...(organizationId ? [providers] : [])];
  return { entries, organizationId, loading: queries.some(item => item.isPending), error: queries.some(item => item.isError), retry: () => Promise.all([...queries.map(item => item.refetch()), personalKeys.refetch(), ...subscriptions.map(item => item.refetch())]) };
}

function groupModels(models: ModelProfile[]) {
  const groups = new Map<string, { gatewayId: string; name: string; description: string; models: string[] }>();
  for (const model of models) {
    const current = groups.get(model.gatewayId) ?? { gatewayId: model.gatewayId, name: model.gatewayName, description: "", models: [] };
    current.models.push(model.logicalName); current.description = current.models.join(" · "); groups.set(model.gatewayId, current);
  }
  return [...groups.values()];
}

export function useMCPCatalog(workspaceId: string, userId: string) {
  const { t } = useI18n();
  return useQuery({
    queryKey: ["connector-mcp-catalog", workspaceId, userId],
    queryFn: () => loadMCPCatalog(workspaceId),
    enabled: Boolean(workspaceId && userId),
    retry: false,
    select: (entries) =>
      entries.map((entry) =>
        entry.kind === "mcp"
          ? { ...entry, description: officialMCPDescription(t, entry.asset.name, entry.description, { builtin: entry.asset.builtin }) }
          : entry,
      ),
  });
}

async function loadMCPCatalog(workspaceId: string): Promise<MCPConnector[]> {
  const [workspace, publicAssets, registry] = await Promise.all([
    listMarketplaceAssets({ kind: "mcp", scope: "workspace", workspaceId }),
    listMarketplaceAssets({ kind: "mcp", scope: "public" }), listCapabilities({ kind: "mcp", workspaceId }),
  ]);
  const assets = [...new Map([...workspace, ...publicAssets].map(asset => [asset.id, asset])).values()];
  return [
    ...assets.filter(asset => (asset.draft || asset.latestVersion) && asset.status === "active").map((asset): MCPConnector => ({ id: `mcp:${asset.id}`, kind: "mcp", asset, name: asset.displayName || asset.name, description: mcpDescription(asset), status: "unknown" })),
    ...registry.filter(item => item.draft || item.releases.some(release => !release.yankedAt)).map((capability): MCPConnector => ({ id: `registry:${capability.id}`, kind: "registry", capability, name: capability.displayName || capability.name, description: capability.owner, status: "runtime" })),
  ];
}

function mcpDescription(asset: MarketplaceAsset) {
  return connectorMCPContent(asset)?.description ?? "";
}

function useMCPStatuses(entries: MCPConnector[], workspaceId: string, userId: string) {
  const { t } = useI18n();
  const assets = entries.filter((entry): entry is MCPConnector & { kind: "mcp" } => entry.kind === "mcp");
  const environment = useMCPEnvironmentReadiness([...new Set(assets.flatMap(entry => { const content = connectorMCPContent(entry.asset); return content ? mcpAssetEnvironmentVariables(content) : []; }))], userId);
  const statuses = useQueries({ queries: assets.map(entry => {
    const version = "current"; const environmentId = "default";
    const content = connectorMCPContent(entry.asset);
    const requiredKeys = content ? mcpAssetEnvironmentVariables(content) : [];
    const environmentReady = requiredKeys.length === 0 || environment.variables.isSuccess && requiredKeys.every(key => environment.variables.data?.find(variable => variable.key === key)?.resolution.status === "resolved");
    return { queryKey: connectorKeys.mcpStatus(workspaceId, entry.asset.id, version, environmentId, userId), queryFn: () => getMCPConnectionStatus(t, { assetId: entry.asset.id, workspaceId, version, environmentId }, createRequestId()), enabled: mcpSource(entry)?.type !== "local_mcp" && environmentReady, retry: false };
  }) });
  const parameters = useQueries({ queries: assets.map(entry => {
    const version = "current"; const environmentId = "default";
    return { queryKey: ["connector-mcp-values", workspaceId, entry.asset.id, version, environmentId, userId], queryFn: () => listArtifactEnvironmentValues({ artifactKind: "mcp", artifactId: entry.asset.id, artifactVersion: version, workspaceId, environmentId }), enabled: Boolean(connectorMCPContent(entry.asset) && mcpAssetVariables(connectorMCPContent(entry.asset)!).length), retry: false };
  }) });
  return entries.map(entry => {
    if (entry.kind !== "mcp") return entry;
    const index = assets.findIndex(item => item.id === entry.id); const status = statuses[index]; const values = parameters[index];
    const content = connectorMCPContent(entry.asset); const keys = content ? mcpAssetVariables(content) : [];
    const environmentKeys = content ? mcpAssetEnvironmentVariables(content) : [];
    const typedReady = environmentKeys.length === 0 || environment.variables.isSuccess && environmentKeys.every(key => environment.variables.data?.find(variable => variable.key === key)?.resolution.status === "resolved");
    const configured = keys.every(key => values.data?.find(value => value.key === key)?.configured) && typedReady;
    const environmentPending = environmentKeys.length > 0 && (environment.personal.isPending || environment.personal.isSuccess && environment.variables.isPending);
    const environmentError = environmentKeys.length > 0 && (environment.personal.isError || environment.variables.isError);
    let state: ConnectorStatus;
    if (environmentPending || keys.length > 0 && values.isPending) state = "loading";
    else if (environmentError || keys.length > 0 && values.isError) state = "unknown";
    else if (!typedReady) state = "disconnected";
    else if (mcpSource(entry)?.type === "local_mcp") state = configured ? "runtime" : "disconnected";
    else if (status.isError) state = isMCPMissingParameters(status.error) ? "disconnected" : "unknown";
    else if (!configured) state = "disconnected";
    else if (status.isPending) state = "loading";
    else state = status.data?.authStatus === "authorized" || status.data?.authStatus === "connected" ? "connected" : status.data?.authStatus === "not_required" ? "ready" : "disconnected";
    return { ...entry, status: state };
  });
}

function mcpSource(entry: MCPConnector & { kind: "mcp" }) {
  const content = connectorMCPContent(entry.asset);
  return content && Object.values(content.mcpServers)[0];
}
