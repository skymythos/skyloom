import { useQuery } from "@tanstack/react-query";
import { Sparkles } from "lucide-react";
import { useParams, useSearchParams } from "react-router-dom";
import { CapabilityReferencingAgentsPanel } from "../components/capability-referencing-agents-panel";
import { PageBackLink, MarketplacePageFrame as PageFrame, PageField, PageHeader, PageSection, PageState } from "../components/product/page";
import { ResourceAudit } from "../components/resource-audit";
import { SkybotInstallButton } from "../components/skybot-install-button";
import { Badge } from "../components/ui/badge";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import { useCapabilityAgentReferences } from "../lib/capability-agent-references";
import { getMarketplaceAsset } from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { marketplacePublisher } from "../lib/marketplace-publisher";
import { useWorkspaceActorResolver } from "../lib/workflow-resource-display";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";
import { MarketplaceAssetActions } from "./mcp-asset-actions";

export function MarketplaceSkillAssetDetail() {
  const { t } = useI18n();
  const { workspaceId = "", capabilityId = "" } = useParams();
  const asset = useQuery({ queryKey: ["marketplace-asset", capabilityId], queryFn: () => getMarketplaceAsset(capabilityId), retry: false });
  const identity = useCurrentIdentity();
  const item = asset.data;
  const back = `/w/${encodeURIComponent(workspaceId)}/marketplace?type=skill&scope=${item?.scope === "public" ? "public" : "workspace"}`;
  const backLink = { to: back, label: t("skill.marketplaceSkillDetailPage.backToSkill") };
  const unavailable = asset.isPending || asset.isError || !item || item.kind !== "skill";
  return (
    <PageFrame>
      {unavailable ? (
        <>
          <PageBackLink to={back}>{backLink.label}</PageBackLink>
          <PageState kind={asset.isPending ? "loading" : "error"} title={t(asset.isPending ? "skill.marketplaceSkillDetailPage.loadingSkill" : "skill.marketplaceSkillDetailPage.unableToLoadTheSkillItMayNotExist")} />
        </>
      ) : (
        <SkillPackageDetail item={item} identity={identity.data} workspaceId={workspaceId} back={backLink} />
      )}
    </PageFrame>
  );
}

function SkillPackageDetail({ item, identity, workspaceId, back }: { item: MarketplaceAsset; identity?: AuthIdentity; workspaceId: string; back: { to: string; label: string } }) {
  const { t } = useI18n();
  const [params] = useSearchParams();
  const resolveActor = useWorkspaceActorResolver(workspaceId, identity);
  const agentRefs = useCapabilityAgentReferences(workspaceId);
  const release = item.releases.find((value) => value.version === item.latestVersion);
  const raw = item.draft?.content ?? release?.content;
  const content = raw && typeof raw === "object" && !Array.isArray(raw) ? (raw as Record<string, unknown>) : {};
  const referencingAgents = agentRefs.forCapability({ kind: "skill", ids: [item.id], names: [item.name, item.displayName] });
  const initialTab = params.get("tab") === "agents" ? "agents" : "package";

  return (
    <>
      <PageHeader
        back={back}
        title={<><Sparkles size={20} aria-hidden="true" /><span className="min-w-0 break-words">{item.displayName}</span></>}
        description={typeof content.description === "string" ? content.description : t("skill.lifecycle.noDescription")}
        meta={<span>{t(item.scope === "public" ? "skill.lifecycle.public" : "skill.lifecycle.workspace")} · {marketplacePublisher(t, item, identity).label}</span>}
        actions={
          <>
            {Boolean(item.latestVersion) && <SkybotInstallButton kind="skill" id={item.id} name={item.displayName} workspaceId={workspaceId} />}
            <MarketplaceAssetActions asset={item} identity={identity} workspaceId={workspaceId} />
          </>
        }
      />
      <ResourceAudit hideCreator createdAt={item.createdAt} updatedBy={item.updatedByDisplayName || resolveActor(item.updatedBy)} updatedAt={item.updatedAt} />
      <Tabs defaultValue={initialTab} className="min-w-0">
        <TabsList variant="underline">
          <TabsTrigger variant="underline" value="package">{t("skill.package.title")}</TabsTrigger>
          <TabsTrigger variant="underline" value="agents" className="gap-1.5">
            <span>{t("marketplace.referencingAgents")}</span>
            {referencingAgents.length > 0 && <Badge tone="muted">{referencingAgents.length}</Badge>}
          </TabsTrigger>
        </TabsList>
        <TabsContent value="package" className="pt-4">
          <PageSection title={t("skill.package.title")}>
            <SkillPackageFields content={content} version={item.draft ? content.version : release?.version} />
          </PageSection>
        </TabsContent>
        <TabsContent value="agents">
          <CapabilityReferencingAgentsPanel agents={referencingAgents} workspaceId={workspaceId} identity={identity} isLoading={agentRefs.isLoading} />
        </TabsContent>
      </Tabs>
    </>
  );
}

function SkillPackageFields({ content, version }: { content: Record<string, unknown>; version: unknown }) {
  const { t } = useI18n();
  if (typeof content.digest !== "string" || !content.digest) return <p className="text-xs text-muted-foreground">{t("skill.package.empty")}</p>;
  return (
    <>
      <PageField label={t("catalog.marketplacePage.version")}>{typeof version === "string" ? version : "—"}</PageField>
      <PageField label={t("skill.package.size")}>{typeof content.size === "number" ? t("skill.package.bytes", { size: content.size }) : "—"}</PageField>
      <PageField label={t("skill.package.fileCount")}>{typeof content.fileCount === "number" ? content.fileCount : "—"}</PageField>
      <PageField label={t("skill.package.digest")}><code className="break-all text-xs">{content.digest}</code></PageField>
    </>
  );
}
