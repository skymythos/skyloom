import { useEffect, useId, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Plug } from "lucide-react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { CapabilityReferencingAgentsPanel } from "../components/capability-referencing-agents-panel";
import { PageBackLink, MarketplacePageFrame as PageFrame, PageHeader, PageSearch, PageState } from "../components/product/page";
import { ResourceAudit } from "../components/resource-audit";
import { SkybotInstallButton } from "../components/skybot-install-button";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Disclosure } from "../components/ui/disclosure";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import { officialMCPDescription } from "../lib/builtin-mcp-descriptions";
import { useCapabilityAgentReferences } from "../lib/capability-agent-references";
import { getMarketplaceAsset } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { hasPlatformPermission } from "../lib/permissions";
import type { Translator } from "../lib/i18n";
import { marketplacePublisher } from "../lib/marketplace-publisher";
import { discoverMCPTools, isMCPMissingParameters, MCPAssetError, mcpAssetErrorMessage, readMCPAssetContent } from "../lib/mcp-assets-api";
import { createRequestId } from "../lib/request-id";
import { useWorkspaceActorResolver } from "../lib/workflow-resource-display";
import { MCPAccessGuide } from "./mcp-access-guide";
import { canManageBuiltinMCPs } from "./builtin-mcp-policy-manager";
import {
  fromPolicySelectValue,
  LocalMCPAssetPolicySection,
  MCPAssetPolicyToolbar,
  policyBadgeInfo,
  policySelectOptions,
  toPolicySelectValue,
  useMCPAssetPolicyState,
} from "../components/mcp-governance/mcp-asset-policy-panel";
import { MarketplaceAssetActions, canMaintainMCPAsset } from "./mcp-asset-actions";
import { MCPDefinitionWorkbench } from "./mcp-definition-workbench";
import { MCPToolDefinitionView as ToolDefinition } from "./mcp-tool-definition";
import { SelectControl } from "../components/ui/select";
import type { MCPToolDefinition } from "../lib/mcp-assets-api";

const scopes = (t: Translator) => ({
  workspace: t("mcp.marketplaceMcpAssetDetail.workspace"),
  public: t("mcp.marketplaceMcpAssetDetail.public"),
});

type DetailTab = "tools" | "connection" | "agents";

function resolveInitialTab(params: URLSearchParams, builtin?: boolean, canMaintain?: boolean): DetailTab {
  if (params.get("tab") === "agents") return "agents";
  if ((params.get("edit") === "1" || params.get("tab") === "connection") && !builtin && canMaintain) return "connection";
  if (params.get("tab") === "connection" && !builtin) return "connection";
  return "tools";
}

export function MarketplaceMCPAssetDetail() {
  const { t } = useI18n();
  const { workspaceId = "", capabilityId = "" } = useParams();
  const [params, setParams] = useSearchParams();
  const asset = useQuery({ queryKey: ["marketplace-asset", capabilityId], queryFn: () => getMarketplaceAsset(capabilityId), retry: false });
  const identity = useCurrentIdentity();
  const resolveActor = useWorkspaceActorResolver(workspaceId, identity.data);
  const agentRefs = useCapabilityAgentReferences(workspaceId);
  const item = asset.data;
  const release = item?.releases.find((value) => value.version === item.latestVersion) ?? item?.releases.at(-1);
  const content = readMCPAssetContent(item?.draft?.content ?? release?.content);
  const connection = content && Object.values(content.mcpServers)[0];
  const connectionHref = `/w/${workspaceId}/connectors/mcp/${encodeURIComponent(capabilityId)}`;
  const back = `/w/${workspaceId}/marketplace?type=mcp&scope=${item?.scope === "public" ? "public" : "workspace"}`;
  const backLabel = t("mcp.marketplaceMcpAssetDetail.backToMcp");

  const canMaintain = Boolean(item && canMaintainMCPAsset(item, identity.data));
  const canEditPolicy = Boolean(item && (item.builtin ? canManageBuiltinMCPs(identity.data) : canMaintain || hasPlatformPermission(identity.data, "platform.capabilities:manage")));
  const [tab, setTab] = useState<DetailTab>(() => resolveInitialTab(params, item?.builtin, canMaintain));
  const urlTabOverride = params.get("tab") || params.get("edit");
  useEffect(() => {
    if (!item) return;
    setTab(resolveInitialTab(params, item.builtin, canMaintain));
  }, [item?.id, item?.builtin, canMaintain, urlTabOverride]); // eslint-disable-line react-hooks/exhaustive-deps

  if (asset.isPending || asset.isError || !item || item.kind !== "mcp" || !content) {
    return (
      <PageFrame className="overflow-auto">
        <div className="mb-2"><PageBackLink to={back}>{backLabel}</PageBackLink></div>
        {asset.isPending ? <PageState kind="loading" title={t("mcp.marketplaceMcpAssetDetail.loadingMcp")} /> : <PageState kind="error" title={t("mcp.marketplaceMcpAssetDetail.unableToLoadMcpItMayNotExistOr")} />}
      </PageFrame>
    );
  }

  const sourceLabel = connection?.type === "local_mcp" ? t("mcp.tools.local") : connection?.type === "openapi" ? t("mcp.gateway.openapi") : t("mcp.marketplaceMcpAssetDetail.remoteHttp");
  const metadata = [marketplacePublisher(t, item, identity.data).label, scopes(t)[item.scope], sourceLabel].filter(Boolean).join(" · ");
  const referencingAgents = agentRefs.forCapability({ kind: "mcp", ids: [item.id], names: [item.name, item.displayName] });

  const handleTabChange = (next: string) => {
    setTab(next as DetailTab);
    if (params.has("edit") || params.has("tab")) setParams({}, { replace: true });
  };

  return (
    <PageFrame variant="workbench" className="overflow-auto">
      <PageHeader
        back={{ label: backLabel, to: back }}
        title={<><Plug size={20} aria-hidden="true" /><span className="min-w-0 break-words">{item.displayName}</span></>}
        description={officialMCPDescription(t, item.name, content.description, { builtin: item.builtin })}
        meta={<span>{metadata}</span>}
        actions={
          <>
            <SkybotInstallButton kind="mcp" id={item.id} name={item.displayName} workspaceId={workspaceId} />
            <Button asChild variant="outline" size="sm"><Link to={connectionHref}>{t("mcp.marketplaceMcpAssetDetail.configureConnection")}</Link></Button>
            <MarketplaceAssetActions hideEditLink asset={item} identity={identity.data} workspaceId={workspaceId} />
          </>
        }
      />
      <ResourceAudit hideCreator createdAt={item.createdAt} updatedBy={item.updatedByDisplayName || resolveActor(item.updatedBy)} updatedAt={item.updatedAt} />
      <Tabs value={tab} onValueChange={handleTabChange} className="flex min-h-0 min-w-0 flex-1 flex-col">
        <TabsList variant="underline" className="justify-start" aria-label={t("mcp.marketplaceMcpAssetDetail.mcpDetails")}>
          <TabsTrigger variant="underline" value="tools">{t("mcp.marketplaceMcpAssetDetail.tools")}</TabsTrigger>
          <TabsTrigger variant="underline" value="connection">{t("mcp.marketplaceMcpAssetDetail.connectionAndAuthDefinition")}</TabsTrigger>
          <TabsTrigger variant="underline" value="agents" className="gap-1.5">
            <span>{t("marketplace.referencingAgents")}</span>
            {referencingAgents.length > 0 && <Badge tone="muted">{referencingAgents.length}</Badge>}
          </TabsTrigger>
        </TabsList>
        <TabsContent value="tools" className="min-h-0 min-w-0 flex-1 py-4 data-[state=active]:flex data-[state=active]:flex-col">
          {connection?.type === "local_mcp"
            ? (
              <div className="grid gap-4">
                <p className="text-xs text-muted-foreground">{t("mcp.tools.runtime")}</p>
                <LocalMCPAssetPolicySection assetId={item.id} builtin={Boolean(item.builtin)} canEdit={canEditPolicy} />
              </div>
            )
            : <MCPTools key={`${workspaceId}:${item.id}:${item.revision}`} assetId={item.id} workspaceId={workspaceId} definitionRevision={item.revision} version="current" connectionHref={connectionHref} isOpenAPI={connection?.type === "openapi"} builtin={Boolean(item.builtin)} canEditPolicy={canEditPolicy} />}
        </TabsContent>
        <TabsContent value="connection" className="min-h-0 min-w-0 flex-1 overflow-auto py-4">
          {!item.builtin && canMaintain ? (
            <MCPDefinitionWorkbench key={`${item.id}:${item.revision}`} asset={item} workspaceId={workspaceId} onDiscard={() => setParams({}, { replace: true })} />
          ) : (
            <div className="grid gap-4">
              <MCPAccessGuide content={content} source={connection} workspaceId={workspaceId} />
              {item.builtin
                ? <p className="text-xs text-muted-foreground">{t("catalog.marketplacePublisher.builtin")}</p>
                : <Disclosure title={t("mcp.marketplaceMcpAssetDetail.viewOriginalDefinition")} className="rounded-none border-0"><pre className="max-h-96 overflow-auto bg-muted p-4 text-xs leading-6">{JSON.stringify(content, null, 2)}</pre></Disclosure>}
            </div>
          )}
        </TabsContent>
        <TabsContent value="agents" className="min-h-0 min-w-0 flex-1 overflow-auto">
          <CapabilityReferencingAgentsPanel agents={referencingAgents} workspaceId={workspaceId} identity={identity.data} isLoading={agentRefs.isLoading} />
        </TabsContent>
      </Tabs>
    </PageFrame>
  );
}

function MCPTools({ assetId, workspaceId, version, connectionHref, definitionRevision, isOpenAPI = false, builtin = false, canEditPolicy = false }: {
  assetId: string; workspaceId: string; version: string; connectionHref: string; definitionRevision: number; isOpenAPI?: boolean; builtin?: boolean; canEditPolicy?: boolean;
}) {
  const { t, formatError } = useI18n();
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState("");
  const policyState = useMCPAssetPolicyState(assetId, canEditPolicy);
  const discover = useQuery({
    queryKey: ["mcp-tools", workspaceId, assetId, definitionRevision, "default"],
    queryFn: () => discoverMCPTools(t, { assetId, workspaceId, version, environmentId: "default" }, createRequestId()),
    retry: false,
    refetchOnWindowFocus: false,
  });
  const snapshot = discover.data;
  const errorMessage = discover.error instanceof MCPAssetError ? mcpAssetErrorMessage(t, discover.error.code, discover.error.details) : formatError(discover.error, "mcp.marketplaceMcpAssetDetail.discoveryFailed");
  const detailId = useId();
  const detailRef = useRef<HTMLDivElement>(null);

  const discoveredTools = snapshot?.tools ?? [];
  const discoveredNames = new Set(discoveredTools.map((tool) => tool.name));
  const extraPolicyTools: MCPToolDefinition[] = Object.keys(policyState.draft.toolPolicies)
    .filter((name) => !discoveredNames.has(name))
    .sort()
    .map((name) => ({ name, description: t("mcp.assetPolicy.overriddenHidden"), inputSchema: {} }));
  const mergedTools = [...discoveredTools, ...extraPolicyTools];
  const tools = mergedTools.filter((item) => `${item.name} ${item.description ?? ""}`.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase()));
  const current = tools.find((item) => item.name === selected) ?? tools[0];
  useEffect(() => { if (detailRef.current) detailRef.current.scrollTop = 0; }, [current?.name]);

  const currentPolicy = current ? policyState.draft.toolPolicies[current.name] : undefined;
  const currentBadge = policyBadgeInfo(t, currentPolicy);

  return (
    <section aria-busy={discover.isFetching} className="flex min-h-0 min-w-0 flex-1 flex-col gap-4">
      <MCPAssetPolicyToolbar builtin={builtin} canEdit={canEditPolicy} state={policyState} />
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-3">
        <p className="text-xs text-muted-foreground">{snapshot ? t(isOpenAPI ? "mcp.tools.openapiCatalogSummary" : "mcp.tools.catalogSummary", { count: snapshot.tools.length }) : t(isOpenAPI ? "mcp.tools.openapiDescription" : "mcp.marketplaceMcpAssetDetail.readTheServiceSToolNamesParametersAndOutput")}</p>
        <Button variant="outline" size="sm" disabled={discover.isFetching} onClick={() => void discover.refetch()}>{discover.isFetching ? t(isOpenAPI ? "mcp.tools.reading" : "mcp.tools.loading") : snapshot ? t("connectors.mcp.refreshTools") : t(isOpenAPI ? "mcp.tools.read" : "mcp.tools.load")}</Button>
      </div>
      {discover.isError && (snapshot ? <p role="alert" className="text-xs text-destructive">{errorMessage} {t("mcp.tools.staleCatalog")} <Link className="underline" to={connectionHref}>{t("mcp.marketplaceMcpAssetDetail.configureConnection")}</Link></p> : <PageState kind="error" title={t(isMCPMissingParameters(discover.error) ? "mcp.tools.awaitingConfiguration" : discover.error instanceof MCPAssetError && discover.error.code === "marketplace.mcp.authorization_required" ? "mcp.tools.authorizationRequired" : "mcp.marketplaceMcpAssetDetail.discoveryFailed")} description={errorMessage} action={<Button asChild variant="outline" size="sm"><Link to={connectionHref}>{t("mcp.marketplaceMcpAssetDetail.configureConnection")}</Link></Button>} />)}
      {!snapshot && !discover.isError && <PageState kind={discover.isPending ? "loading" : "empty"} title={t(discover.isPending ? (isOpenAPI ? "mcp.tools.reading" : "mcp.tools.loading") : "mcp.marketplaceMcpAssetDetail.toolDefinitionsHaveNotBeenLoadedDiscoveryReadsDeclarations")} />}
      {snapshot && (!mergedTools.length ? <PageState kind="empty" title={t(isOpenAPI ? "mcp.tools.openapiEmpty" : "mcp.marketplaceMcpAssetDetail.connectedButTheServiceDeclaresNoTools")} /> : (
        <div data-slot="mcp-tool-browser" className="grid min-h-48 min-w-0 flex-1 grid-cols-[minmax(10rem,14rem)_minmax(0,1fr)] border-t border-border">
          <aside className="flex min-h-0 min-w-0 flex-col border-r border-border pr-3 pt-3">
            <PageSearch label={t("connectors.mcp.searchTools")} placeholder={t("mcp.marketplaceMcpAssetDetail.searchToolsText")} className="block w-full shrink-0" value={query} onChange={(event) => setQuery(event.target.value)} />
            <ul aria-label={t("connectors.mcp.toolList")} className="mt-3 min-h-0 flex-1 space-y-1 overflow-y-auto pb-3">
              {tools.map((item) => {
                const badge = policyBadgeInfo(t, policyState.draft.toolPolicies[item.name]);
                return (
                  <li key={item.name} className="flex items-center gap-1.5">
                    <Button variant="file" aria-pressed={current?.name === item.name} aria-controls={detailId} className="h-auto min-h-9 min-w-0 flex-1 justify-start break-all rounded-lg px-3 py-2 text-left font-mono text-xs whitespace-normal aria-pressed:bg-muted aria-pressed:font-semibold" onClick={() => setSelected(item.name)}>{item.name}</Button>
                    {badge && <Badge tone={badge.tone} className="shrink-0">{badge.label}</Badge>}
                  </li>
                );
              })}
            </ul>
          </aside>
          <div ref={detailRef} id={detailId} role="region" aria-label={t("mcp.marketplaceMcpAssetDetail.toolDefinition")} tabIndex={0} className="min-h-0 min-w-0 overflow-auto overscroll-contain p-5 outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring">
            {current ? (
              <div className="grid gap-4">
                {(canEditPolicy && policyState.loaded) ? (
                  <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border pb-3">
                    <span className="font-mono text-xs font-medium text-foreground">{current.name}</span>
                    <div className="w-48">
                      <SelectControl
                        ariaLabel={t("mcp.assetPolicy.toolPolicy", { name: current.name })}
                        placeholder={t("mcp.assetPolicy.inherit")}
                        value={toPolicySelectValue(currentPolicy)}
                        options={policySelectOptions(t)}
                        disabled={!policyState.editable}
                        onChange={(value) => policyState.setToolPolicy(current.name, fromPolicySelectValue(value))}
                      />
                    </div>
                  </div>
                ) : currentBadge ? (
                  <div className="flex items-center gap-2 border-b border-border pb-3">
                    <Badge tone={currentBadge.tone}>{currentBadge.label}</Badge>
                  </div>
                ) : null}
                <ToolDefinition key={current.name} tool={current} layout="workbench" inputView="parameters" scrollMode="parent" />
              </div>
            ) : <p role="status" className="text-xs text-muted-foreground">{t("mcp.marketplaceMcpAssetDetail.noMatchingTools")}</p>}
          </div>
        </div>
      ))}
    </section>
  );
}
