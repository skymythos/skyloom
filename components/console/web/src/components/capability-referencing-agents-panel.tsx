import { Users } from "lucide-react";
import { Link } from "react-router-dom";
import { CATALOG_CARD_GRID_CLASS } from "./flow-catalog-card";
import { PageState } from "./product/page";
import { Badge } from "./ui/badge";
import { useI18n } from "./use-i18n";
import { builtinAgentRoleLabel } from "../lib/agent-roles";
import { useEmployeeMarketHires } from "../lib/employee-market-hires";
import type { AuthIdentity, MarketplaceAsset } from "../lib/types";
import type { Employee } from "../store/colleague-store";
import { EmployeeDefinitionAvatar } from "../pages/employee-definition-avatar";
import { managedAgentAssetContent } from "../pages/fusion-managed-role";

function ReferencingAgentCard({
  asset,
  workspaceId,
  employee,
}: {
  asset: MarketplaceAsset;
  workspaceId: string;
  employee?: Employee;
}) {
  const { t } = useI18n();
  const role = managedAgentAssetContent(asset);
  const name = role?.displayName || asset.displayName || asset.name;
  const href = `/w/${encodeURIComponent(workspaceId)}/my-ai/agents/${encodeURIComponent(asset.id)}?from=market`;
  const roleBadges = (role?.roles ?? [])
    .map((id) => ({ id, label: builtinAgentRoleLabel(t, id) ?? id }))
    .slice(0, 3);

  return (
    <article
      aria-label={name}
      data-slot="referencing-agent-card"
      className="row-span-3 grid grid-rows-subgrid gap-3 rounded-xl border border-border bg-surface-raised p-4 transition-colors hover:border-border-strong"
    >
      <div className="flex items-start gap-3">
        <EmployeeDefinitionAvatar assetId={asset.id} preset={role?.avatarPreset} employee={employee} />
        <div className="min-w-0 flex-1">
          <h3 className="break-words text-sm font-semibold">
            <Link
              className="underline-offset-4 outline-none hover:text-console-action hover:underline focus-visible:ring-3 focus-visible:ring-focus-soft"
              to={href}
            >
              {name}
            </Link>
          </h3>
          <div className="mt-1 flex flex-wrap items-center gap-1.5">
            <Badge>{t(`employee.catalog.scope.${asset.scope === "public" ? "public" : "workspace"}`)}</Badge>
            {employee && <Badge tone="success">{t("employee.catalog.alreadyHired")}</Badge>}
          </div>
        </div>
      </div>

      <p className="line-clamp-2 text-xs leading-5 text-muted-foreground">
        {role?.description || t("agent.marketplaceAgentDetailPage.thisRoleHasNoDescription")}
      </p>

      <div className="flex items-center justify-between gap-2 border-t border-border pt-2.5 text-2xs">
        <div className="flex min-w-0 flex-wrap gap-1">
          {roleBadges.length > 0 ? (
            roleBadges.map((item) => <Badge key={item.id}>{item.label}</Badge>)
          ) : (
            <span className="text-muted-foreground">{t("employee.catalog.uncategorized")}</span>
          )}
        </div>
        <Link className="shrink-0 font-medium text-console-action hover:underline" to={href}>
          {t("marketplace.viewEmployee")}
        </Link>
      </div>
    </article>
  );
}

/** 展示引用指定 MCP / Skill 的托管数字员工网格，按 3 行 Subgrid 对齐。 */
export function CapabilityReferencingAgentsPanel({
  agents,
  workspaceId,
  identity,
  isLoading = false,
}: {
  agents: MarketplaceAsset[];
  workspaceId: string;
  identity?: AuthIdentity;
  isLoading?: boolean;
}) {
  const { t } = useI18n();
  const hires = useEmployeeMarketHires({ ownerId: identity?.userId ?? "", workspaceId });

  if (isLoading && !agents.length) {
    return <PageState kind="loading" title={t("common.loading")} />;
  }

  if (!agents.length) {
    return (
      <PageState
        kind="empty"
        title={t("marketplace.referencingAgentsEmptyTitle")}
        description={t("marketplace.referencingAgentsEmptyDescription")}
      />
    );
  }

  return (
    <section className="grid min-w-0 gap-4 py-4" aria-label={t("marketplace.referencingAgents")}>
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <Users size={14} aria-hidden="true" />
        <span>{t("marketplace.referencingAgentsCount", { count: agents.length })}</span>
      </div>
      <div className={CATALOG_CARD_GRID_CLASS}>
        {agents.map((agent) => (
          <ReferencingAgentCard
            key={agent.id}
            asset={agent}
            workspaceId={workspaceId}
            employee={hires.data?.find((item) => item.templateId === agent.id || item.shareAssetId === agent.id)}
          />
        ))}
      </div>
    </section>
  );
}
