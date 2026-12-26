import { MoreHorizontal, Trash2, Users } from "lucide-react";
import { Link } from "react-router-dom";
import {
  ResourceCardBadges,
  ResourceCardBody,
  ResourceCardDescription,
  ResourceCardFooter,
  ResourceCardTitleRow,
  ResourceCatalogCard,
} from "./resource-catalog-card";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { SkybotInstallButton } from "./skybot-install-button";
import { useI18n } from "./use-i18n";
import { formatDisplayVersion } from "../lib/format-version";
import { isAutoSavedSnapshotVersion } from "../lib/workflow-resource-display";
import { capabilityOwnerLabel } from "../lib/marketplace-catalog-helpers";
import { marketplacePublisher } from "../lib/marketplace-publisher";
import { readMCPAssetContent, type MCPConnection } from "../lib/mcp-assets-api";
import type { AuthIdentity, Capability, MarketplaceAsset, SkillDraftSummaryView } from "../lib/types";
import { MarketplaceAssetActions } from "../pages/mcp-asset-actions";

type CapabilityEntryItem = Capability & { skillDraft?: SkillDraftSummaryView };

function mcpSourceLabel(t: ReturnType<typeof useI18n>["t"], conn?: MCPConnection, builtin?: boolean): string | null {
  if (builtin) return null;
  if (conn?.type === "local_mcp") return t("mcp.tools.local");
  if (conn?.type === "openapi") return t("mcp.gateway.openapi");
  if (conn?.transport === "sse") return "SSE";
  if (conn?.transport === "streamable-http") return "Streamable HTTP";
  return t("mcp.marketplaceMcpAssetDetail.remoteHttp");
}

function mcpAuthBadge(t: ReturnType<typeof useI18n>["t"], conn?: MCPConnection): string | null {
  if (!conn || conn.type === "local_mcp") return null;
  const auth = conn.auth?.type;
  if (auth === "oauth") return t("mcp.gateway.oauth");
  if (auth === "enterprise_connector") return t("mcp.gateway.enterpriseConnector");
  if (auth === "header") return t("mcp.gateway.header");
  if (auth === "query") return t("mcp.gateway.query");
  return null;
}

function ReferencingAgentsChip({ href, count }: { href: string; count: number }) {
  const { t } = useI18n();
  return (
    <Link
      to={`${href}?tab=agents`}
      className={
        count > 0
          ? "inline-flex min-w-0 items-center gap-1 font-medium text-console-secondary transition-colors hover:text-console-action"
          : "inline-flex min-w-0 items-center gap-1 text-muted-foreground transition-colors hover:text-console-action"
      }
    >
      <Users className="shrink-0" size={11} aria-hidden="true" />
      <span className="truncate">
        {count > 0
          ? t("marketplace.referencingAgentsCount", { count })
          : t("marketplace.noReferencingAgents")}
      </span>
    </Link>
  );
}

/** 展示 MarketplaceAsset（MCP 或 Skill 包）的 4 行 Subgrid 卡片。 */
export function MarketplaceAssetCard({
  asset,
  workspaceId,
  identity,
  description,
  tags,
  referencingAgentCount,
}: {
  asset: MarketplaceAsset;
  workspaceId: string;
  identity?: AuthIdentity;
  description: string;
  tags: string[];
  referencingAgentCount: number;
}) {
  const { locale, t } = useI18n();
  const isMCP = asset.kind === "mcp";
  const href = `/w/${encodeURIComponent(workspaceId)}/marketplace/${isMCP ? "mcps" : "skills"}/${encodeURIComponent(asset.id)}`;
  const release = asset.releases.find((item) => item.version === asset.latestVersion) ?? asset.releases[0];
  const mcpContent = isMCP ? readMCPAssetContent(asset.draft?.content ?? release?.content) : undefined;
  const conn = mcpContent ? Object.values(mcpContent.mcpServers)[0] : undefined;
  const sourceLabel = isMCP ? mcpSourceLabel(t, conn, asset.builtin) : null;
  const authLabel = isMCP ? mcpAuthBadge(t, conn) : null;
  const publisher = marketplacePublisher(t, asset, identity).label;
  const updatedTimestamp = asset.updatedAt ? Date.parse(asset.updatedAt) : Number.NaN;
  const updated = !asset.builtin && Number.isFinite(updatedTimestamp) && updatedTimestamp > 0 ? new Date(updatedTimestamp).toLocaleDateString(locale) : null;
  const endpoint = conn?.url || conn?.command || "";
  const domainLine = endpoint || (asset.name !== asset.displayName ? asset.name : "");

  return (
    <ResourceCatalogCard aria-label={asset.displayName} data-slot="marketplace-capability-card">
      <ResourceCardTitleRow kind={isMCP ? "mcp" : "skill"} title={asset.displayName} href={href} />

      <ResourceCardBadges>
        <Badge tone={asset.scope === "public" ? "info" : "default"}>
          {t(asset.scope === "public" ? "catalog.marketplacePage.public" : "catalog.marketplacePage.workspace")}
        </Badge>
        {sourceLabel && <Badge tone="muted">{sourceLabel}</Badge>}
        {authLabel && <Badge tone="info">{authLabel}</Badge>}
        {tags.slice(0, 2).map((tag) => (
          <Badge key={tag} tone="muted">{tag}</Badge>
        ))}
      </ResourceCardBadges>

      <ResourceCardBody>
        <ResourceCardDescription>{description}</ResourceCardDescription>
        {domainLine && (
          <code className="block min-w-0 truncate font-mono text-2xs text-muted-foreground" title={domainLine}>
            {domainLine}
          </code>
        )}
      </ResourceCardBody>

      <ResourceCardFooter
        meta={
          <>
            <span className="max-w-24 shrink-0 truncate" title={publisher}>{publisher}</span>
            {updated && (
              <>
                <span aria-hidden="true">·</span>
                <span className="shrink-0">{updated}</span>
              </>
            )}
            <span aria-hidden="true">·</span>
            <ReferencingAgentsChip href={href} count={referencingAgentCount} />
          </>
        }
        actions={
          <div className="flex shrink-0 items-center gap-1">
            {(isMCP || Boolean(asset.latestVersion)) && (
              <SkybotInstallButton compact kind={isMCP ? "mcp" : "skill"} id={asset.id} name={asset.displayName} workspaceId={workspaceId} />
            )}
            <MarketplaceAssetActions compact asset={asset} identity={identity} workspaceId={workspaceId} />
          </div>
        }
      />
    </ResourceCatalogCard>
  );
}

/** 展示 Registry Capability（MCP 或 Skill）的 4 行 Subgrid 卡片。 */
export function RegistryCapabilityCard({
  item,
  workspaceId,
  description,
  tags,
  canManage,
  canDelete,
  onEdit,
  onDelete,
  ownerLabel,
  referencingAgentCount,
}: {
  item: CapabilityEntryItem;
  workspaceId: string;
  description: string;
  tags: string[];
  canManage: boolean;
  canDelete: boolean;
  onEdit: () => void;
  onDelete: () => void;
  ownerLabel?: string;
  referencingAgentCount: number;
}) {
  const { locale, t } = useI18n();
  const isMCP = item.kind === "mcp";
  const href = `/w/${encodeURIComponent(workspaceId)}/marketplace/${isMCP ? "mcps" : "skills"}/${encodeURIComponent(item.id)}`;
  const name = item.displayName || item.name;
  const updatedRaw = item.skillDraft?.updatedAt ?? item.releases[0]?.publishedAt;
  const updated = updatedRaw ? new Date(updatedRaw).toLocaleDateString(locale) : "—";
  const version = item.tags.latest;
  const isSnapshot = Boolean(version && isAutoSavedSnapshotVersion(version));
  const hasPreviewSnapshot = Boolean(item.tags.preview && isAutoSavedSnapshotVersion(item.tags.preview));
  const hasDraftSnapshot = isSnapshot || hasPreviewSnapshot;
  const formalVersion = version && !isSnapshot
    ? version
    : item.releases.find((release) => !release.yankedAt && !isAutoSavedSnapshotVersion(release.version))?.version;
  const resolvedOwner = ownerLabel ?? capabilityOwnerLabel(item, undefined, t);

  return (
    <ResourceCatalogCard aria-label={name} data-slot="marketplace-capability-card">
      <ResourceCardTitleRow
        kind={isMCP ? "mcp" : "skill"}
        title={name}
        href={href}
        linkAriaLabel={t("catalog.marketplacePage.view", { value0: name })}
      />

      <ResourceCardBadges>
        <Badge tone={item.scope === "public" ? "info" : "default"}>
          {t(item.scope === "public" ? "catalog.marketplacePage.public" : "catalog.marketplacePage.workspace")}
        </Badge>
        {formalVersion && !hasDraftSnapshot && <Badge tone="muted" className="max-w-44 truncate" title={formalVersion}>{t("taskQueue.version", { version: formatDisplayVersion(formalVersion) })}</Badge>}
        {formalVersion && hasDraftSnapshot && (
          <>
            <Badge tone="muted" className="max-w-44 truncate" title={formalVersion}>{t("taskQueue.version", { version: formatDisplayVersion(formalVersion) })}</Badge>
            <Badge tone="warning">{t("skill.lifecycle.hasUnpublishedChangesBadge")}</Badge>
          </>
        )}
        {!formalVersion && hasDraftSnapshot && (
          <Badge tone="warning">{t("skill.lifecycle.unpublishedDraftBadge")}</Badge>
        )}
        {tags.slice(0, 2).map((tag) => (
          <Badge key={tag} tone="muted">{tag}</Badge>
        ))}
      </ResourceCardBadges>

      <ResourceCardBody>
        <ResourceCardDescription>{description}</ResourceCardDescription>
        {item.name !== name && (
          <code className="block min-w-0 truncate font-mono text-2xs text-muted-foreground" title={item.name}>
            {item.name}
          </code>
        )}
      </ResourceCardBody>

      <ResourceCardFooter
        meta={
          <>
            <span className="max-w-28 shrink-0 truncate" title={resolvedOwner}>{resolvedOwner}</span>
            <span aria-hidden="true">·</span>
            <span className="shrink-0">{updated}</span>
            <span aria-hidden="true">·</span>
            <ReferencingAgentsChip href={href} count={referencingAgentCount} />
          </>
        }
        actions={
          <>
            {(isMCP || Boolean(version)) && (
              <SkybotInstallButton compact kind={isMCP ? "mcp" : "skill"} id={item.id} name={name} workspaceId={workspaceId} />
            )}
            <Button asChild variant="ghost" size="xs">
              <Link to={href}>{t("catalog.marketplacePage.details")}</Link>
            </Button>
            {canManage && item.kind === "skill" && (
              <Button variant="ghost" size="xs" onClick={onEdit} aria-label={t("catalog.marketplacePage.edit", { value0: name })}>
                {t("catalog.marketplacePage.editText")}
              </Button>
            )}
            {canDelete && (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    className="size-7"
                    aria-label={t("catalog.marketplacePage.moreActionsFor", { value0: name })}
                  >
                    <MoreHorizontal size={15} aria-hidden="true" />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuItem variant="destructive" onSelect={onDelete}>
                    <Trash2 size={14} aria-hidden="true" />
                    {t("catalog.marketplacePage.delete")}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </>
        }
      />
    </ResourceCatalogCard>
  );
}
