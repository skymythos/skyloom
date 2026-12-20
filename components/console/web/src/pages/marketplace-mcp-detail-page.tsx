import { Link, Navigate, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { parseDocument } from "yaml";
import { CapabilityReferencingAgentsPanel } from "../components/capability-referencing-agents-panel";
import { PageBackLink, MarketplacePageFrame as PageFrame, PageHeader, PageState } from "../components/product/page";
import { SkybotInstallButton } from "../components/skybot-install-button";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import { canDeleteCapability } from "../lib/access";
import { useCapabilityAgentReferences } from "../lib/capability-agent-references";
import { deleteCapability, listCapabilities } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { capabilityOwnerLabel } from "../lib/marketplace-catalog-helpers";
import { useWorkspaceActorResolver } from "../lib/workflow-resource-display";
import { CapabilityDeleteActions, capabilityDeletePayload } from "./capability-delete-actions";
import { MarketplaceMCPAssetDetail } from "./marketplace-mcp-asset-detail";

export function MarketplaceMCPDetailPage() {
  const { capabilityId = "" } = useParams();
  return capabilityId.includes(":") ? <RegistryMCPDetail /> : <MarketplaceMCPAssetDetail />;
}

export function MarketplaceMCPConnectionPage() {
  const { workspaceId = "", capabilityId = "" } = useParams();
  const [params] = useSearchParams();
  const next = new URLSearchParams(params);
  next.delete("version");
  next.delete("environment");
  next.delete("environmentId");
  next.set("connector", `${capabilityId.includes(":") ? "registry" : "mcp"}:${capabilityId}`);
  return <Navigate replace to={`/w/${workspaceId}/connectors?${next}`} />;
}

function RegistryMCPDetail() {
  const { t } = useI18n();
  const { workspaceId = "", capabilityId = "" } = useParams();
  const [params] = useSearchParams();
  const navigate = useNavigate();
  const client = useQueryClient();
  const identity = useCurrentIdentity();
  const resolveActor = useWorkspaceActorResolver(workspaceId, identity.data);
  const catalog = useQuery({
    queryKey: ["capabilities", workspaceId, "mcp", "with-deprecated"],
    queryFn: () => listCapabilities({ workspaceId, kind: "mcp", includeDeprecated: true }),
    retry: false,
  });
  const agentRefs = useCapabilityAgentReferences(workspaceId);
  const item = catalog.data?.find((candidate) => candidate.id === capabilityId);
  const release = item?.releases.find((candidate) => candidate.version === item.tags.latest) ?? item?.releases.find((candidate) => !candidate.yankedAt);
  const definition = item?.draft?.manifest.raw ?? release?.manifest.raw;
  let connection: { type?: string; url?: string; image?: string } | undefined;
  try {
    connection = definition ? parseDocument(definition).toJS()?.spec : undefined;
  } catch {
    /* 原始内容仍可在下方查看。 */
  }
  const back = `/w/${encodeURIComponent(workspaceId)}/marketplace?type=mcp&scope=${item?.scope === "public" ? "public" : "workspace"}`;
  const backLabel = t("mcp.marketplaceMcpDetailPage.backToMcp");

  if (catalog.isLoading || catalog.isError || !item) {
    return (
      <PageFrame className="overflow-auto">
        <div className="mb-2"><PageBackLink to={back}>{backLabel}</PageBackLink></div>
        {catalog.isLoading ? <PageState kind="loading" title={t("mcp.marketplaceMcpDetailPage.loadingMcp")} /> : <PageState kind="error" title={t("mcp.marketplaceMcpDetailPage.unableToLoadMcpCheckAccessPermissionsAndTry")} />}
      </PageFrame>
    );
  }

  const referencingAgents = agentRefs.forCapability({ kind: "mcp", ids: [item.id], names: [item.name, item.displayName] });
  const initialTab = params.get("tab") === "agents" ? "agents" : "access";
  const canDelete = canDeleteCapability(identity.data, item);
  const mcpName = item.displayName || item.name;

  return (
    <PageFrame className="overflow-auto">
      <PageHeader
        back={{ label: backLabel, to: back }}
        title={<span className="min-w-0 break-words">{mcpName}</span>}
        meta={<span>{item.scope === "public" ? t("mcp.marketplaceMcpDetailPage.public") : t("mcp.marketplaceMcpDetailPage.workspace")} · {capabilityOwnerLabel(item, resolveActor, t)}</span>}
        actions={
          <>
            <SkybotInstallButton kind="mcp" id={item.id} name={mcpName} workspaceId={workspaceId} />
            {definition && <Button asChild variant="outline" size="sm"><Link to={`/w/${workspaceId}/connectors/mcp/${encodeURIComponent(item.id)}`}>{t("mcp.marketplaceMcpDetailPage.configureConnection")}</Link></Button>}
            {canDelete && (
              <CapabilityDeleteActions
                resourceName={mcpName}
                resourceId={item.id}
                onConfirmDelete={() => deleteCapability(capabilityDeletePayload(item))}
                onDeleted={() => {
                  void client.invalidateQueries({ queryKey: ["capabilities", workspaceId, "mcp"] });
                  navigate(back);
                }}
              />
            )}
          </>
        }
      />
      <Tabs defaultValue={initialTab} className="min-w-0">
        <TabsList variant="underline">
          <TabsTrigger variant="underline" value="access">{t("mcp.marketplaceMcpDetailPage.integrationGuide")}</TabsTrigger>
          <TabsTrigger variant="underline" value="agents" className="gap-1.5">
            <span>{t("marketplace.referencingAgents")}</span>
            {referencingAgents.length > 0 && <Badge tone="muted">{referencingAgents.length}</Badge>}
          </TabsTrigger>
        </TabsList>
        <TabsContent value="access" className="min-w-0 py-4">
          <dl className="grid max-w-4xl gap-4 text-sm">
            <div><dt className="text-xs text-muted-foreground">{t("mcp.marketplaceMcpDetailPage.connectionType")}</dt><dd className="mt-1">{connection?.type || t("mcp.marketplaceMcpDetailPage.notDeclared")}</dd></div>
            <div><dt className="text-xs text-muted-foreground">{t("mcp.marketplaceMcpDetailPage.serviceUrlImage")}</dt><dd className="mt-1 break-all font-mono text-xs">{connection?.url || connection?.image || t("mcp.marketplaceMcpDetailPage.notDeclared")}</dd></div>
          </dl>
          <p className="my-4 text-xs leading-6 text-muted-foreground">{t("catalogLifecycle.mcpDefinitionHelp")}</p>
          <h2 className="my-3 text-sm font-semibold">{t("mcp.marketplaceMcpDetailPage.originalDefinition")}</h2>
          <pre className="max-h-96 overflow-auto bg-muted/40 p-4 text-xs leading-6">{definition || t("catalogLifecycle.noDefinition")}</pre>
        </TabsContent>
        <TabsContent value="agents" className="min-w-0 py-4">
          <CapabilityReferencingAgentsPanel agents={referencingAgents} workspaceId={workspaceId} identity={identity.data} isLoading={agentRefs.isLoading} />
        </TabsContent>
      </Tabs>
    </PageFrame>
  );
}
