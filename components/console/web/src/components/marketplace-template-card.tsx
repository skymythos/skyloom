import type { ReactNode } from "react";
import { ArrowRight, GitBranch } from "lucide-react";
import {
  ResourceCardBadges,
  ResourceCardBody,
  ResourceCardDescription,
  ResourceCardFooter,
  ResourceCardTitleRow,
  ResourceCatalogCard,
} from "./resource-catalog-card";
import { Badge } from "./ui/badge";
import { useI18n } from "./use-i18n";
import type { FlowWorkNodeDefinition } from "../lib/http-api";
import { marketplacePublisher } from "../lib/marketplace-publisher";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";

export interface TemplateAssetSpec {
  metadata?: { name?: string; version?: string };
  spec?: {
    title?: string;
    description?: string;
    prompt?: string;
    model?: string;
    agentRuntime?: string;
    skills?: string[];
    mcp?: string[];
    timeout?: string;
    worknodes?: FlowWorkNodeDefinition[];
    inputs?: Record<string, unknown>;
  };
}

export function readTemplateSpec(asset: MarketplaceAsset): TemplateAssetSpec | undefined {
  const release = asset.releases.find((item) => item.version === asset.latestVersion) ?? asset.releases[0];
  return (asset.draft?.content ?? release?.content) as TemplateAssetSpec | undefined;
}

function FlowTopologySummary({ worknodes }: { worknodes?: FlowWorkNodeDefinition[] }) {
  const { t } = useI18n();
  const nodes = worknodes ?? [];
  if (!nodes.length) {
    return (
      <span className="inline-flex items-center gap-1.5 text-2xs text-muted-foreground">
        <GitBranch className="size-3" aria-hidden="true" />
        {t("marketplace.stagesCount", { count: 0 })}
      </span>
    );
  }
  const visible = nodes.slice(0, 3);
  const remaining = Math.max(0, nodes.length - visible.length);
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1">
      {visible.map((node, index) => (
        <span key={node.id} className="inline-flex min-w-0 items-center gap-1">
          {index > 0 && <ArrowRight className="size-3 shrink-0 text-muted-foreground" aria-hidden="true" />}
          <span className="inline-flex max-w-28 items-center rounded-sm border border-border bg-surface-subtle px-1.5 py-0.5 text-2xs text-console-secondary">
            <span className="truncate">{node.title || node.id}</span>
          </span>
        </span>
      ))}
      {remaining > 0 && (
        <span className="rounded-sm bg-muted px-1.5 py-0.5 text-2xs text-muted-foreground">
          {t("resourceLifecycle.moreStagesCount", { count: remaining })}
        </span>
      )}
    </div>
  );
}

function WorkNodeMetaSummary({ spec, fallbackId }: { spec?: TemplateAssetSpec["spec"]; fallbackId: string }) {
  const runtime = spec?.agentRuntime;
  const model = spec?.model;
  const timeout = spec?.timeout;
  const items = [runtime, model, timeout].filter(Boolean) as string[];
  if (!items.length) {
    return (
      <code className="block min-w-0 truncate font-mono text-2xs text-muted-foreground" title={fallbackId}>
        {fallbackId}
      </code>
    );
  }
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-2xs text-muted-foreground">
      {items.map((value, index) => (
        <span key={`${value}-${index}`} className="inline-flex items-center gap-1.5">
          {index > 0 && <span aria-hidden="true">·</span>}
          <span className="truncate">{value}</span>
        </span>
      ))}
    </div>
  );
}

/** 展示 Marketplace Task Flow 或 Task Node 资产的 4 行 Subgrid 卡片。 */
export function MarketplaceTemplateCard({
  asset,
  workspaceId: _workspaceId,
  identity,
  href,
  actions,
}: {
  asset: MarketplaceAsset;
  workspaceId: string;
  identity?: AuthIdentity;
  href: string;
  actions: ReactNode;
}) {
  const { locale, t } = useI18n();
  const data = readTemplateSpec(asset);
  const spec = data?.spec;
  const isFlow = asset.kind === "flow";
  const publisher = marketplacePublisher(t, asset, identity).label;
  const updated = asset.updatedAt ? new Date(asset.updatedAt).toLocaleDateString(locale) : "—";
  const version = asset.latestVersion || data?.metadata?.version;
  const bindingsCount = (spec?.skills?.length ?? 0) + (spec?.mcp?.length ?? 0);

  return (
    <ResourceCatalogCard aria-label={asset.displayName} data-slot="marketplace-template-card">
      <ResourceCardTitleRow
        kind={isFlow ? "flow" : "worknode"}
        title={asset.displayName}
        href={href}
        linkAriaLabel={t("catalog.marketplacePage.view", { value0: asset.displayName })}
      />

      <ResourceCardBadges>
        <Badge tone={asset.scope === "public" ? "info" : "default"}>
          {t(asset.scope === "public" ? "catalog.marketplaceTemplateCatalog.public" : "catalog.marketplaceTemplateCatalog.workspace")}
        </Badge>
        {version && <Badge tone="muted">{t("marketplace.versionTag", { version })}</Badge>}
        {isFlow && <Badge tone="muted">{t("marketplace.stagesCount", { count: spec?.worknodes?.length ?? 0 })}</Badge>}
        {!isFlow && bindingsCount > 0 && <Badge tone="muted">{bindingsCount}</Badge>}
      </ResourceCardBadges>

      <ResourceCardBody>
        <ResourceCardDescription>{spec?.description || t("template.lifecycle.description")}</ResourceCardDescription>
        {isFlow
          ? <FlowTopologySummary worknodes={spec?.worknodes} />
          : <WorkNodeMetaSummary spec={spec} fallbackId={asset.name} />}
      </ResourceCardBody>

      <ResourceCardFooter
        meta={
          <>
            <span className="truncate">{publisher}</span>
            <span aria-hidden="true">·</span>
            <span className="shrink-0">{updated}</span>
          </>
        }
        actions={actions}
      />
    </ResourceCatalogCard>
  );
}
