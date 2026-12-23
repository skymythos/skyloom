import { Link } from "react-router-dom";
import { Badge } from "../components/ui/badge";
import { useI18n } from "../components/use-i18n";
import { builtinAgentRoleLabel } from "../lib/agent-roles";
import type { ListNavigationState } from "../lib/list-navigation";
import type { ComponentProps } from "react";
import { EmployeeDefinitionAvatar } from "./employee-definition-avatar";
import { EmployeeCatalogActions } from "./employee-catalog-actions";
import { managedAgentAssetContent } from "./fusion-managed-role";

type Props = ComponentProps<typeof EmployeeCatalogActions> & {
  returnState: ListNavigationState;
  roleLabels?: ReadonlyMap<string, string>;
  /** 服务端真实统计；缺失时如实显示暂无数据。完成率为 0–100，质量为 0–5。 */
  metrics?: { hires?: number; completionRate?: number; quality?: number };
};

export function EmployeeCatalogCard({ returnState, roleLabels, metrics, ...props }: Props) {
  const { t } = useI18n();
  const { asset, workspaceId, identity, employee } = props;
  const role = managedAgentAssetContent(asset)!;
  const name = role.displayName || asset.displayName || asset.name;
  const roles = (role.roles ?? [])
    .map((id) => ({
      id,
      label: roleLabels ? roleLabels.get(id) : builtinAgentRoleLabel(t, id) ?? id,
    }))
    .filter((item): item is { id: string; label: string } => Boolean(item.label));
  const author = asset.authorDisplayName || (identity?.userId === asset.authorUserId ? identity.displayName : undefined) || t("catalog.marketplacePublisher.unknownUser");
  const metricRows = [
    { key: "hires", label: t("employee.platform.card.hires"), value: metrics?.hires === undefined ? t("employee.platform.card.unknown") : String(metrics.hires) },
    { key: "completion", label: t("employee.platform.card.completion"), value: metrics?.completionRate === undefined ? t("employee.platform.card.unknown") : `${metrics.completionRate}%` },
    { key: "quality", label: t("employee.platform.card.quality"), value: metrics?.quality === undefined ? t("employee.platform.card.unknown") : t("employee.platform.card.qualityValue", { value: metrics.quality.toFixed(1) }) },
  ];
  return <article aria-label={name} data-slot="employee-catalog-card" className="flex min-w-0 flex-col gap-3 rounded-xl border border-border bg-background p-5">
    <div className="flex items-start gap-3"><EmployeeDefinitionAvatar assetId={asset.id} preset={role.avatarPreset} employee={employee} /><div className="min-w-0 flex-1"><h2 className="break-words text-sm font-semibold"><Link className="underline-offset-4 outline-none hover:text-console-action hover:underline focus-visible:ring-3 focus-visible:ring-focus-soft" to={`/w/${encodeURIComponent(workspaceId)}/my-ai/agents/${encodeURIComponent(asset.id)}?from=market`} state={returnState}>{name}</Link></h2><p className="mt-1 text-2xs text-muted-foreground">{t(`employee.catalog.scope.${asset.scope === "public" ? "public" : "workspace"}`)}</p></div>{employee && <Badge className="shrink-0">{t("employee.catalog.alreadyHired")}</Badge>}</div>
    <p className="line-clamp-3 text-sm leading-6 text-muted-foreground">{role.description || t("agent.marketplaceAgentDetailPage.thisRoleHasNoDescription")}</p>
    <div className="flex flex-wrap gap-1.5">{roles.length ? roles.map(item => <Badge key={item.id}>{item.label}</Badge>) : <Badge>{t("employee.catalog.uncategorized")}</Badge>}{role.capabilityRefs.slice(0, 3).map(item => <Badge key={`${item.kind}:${item.assetId ?? item.name}`}>{item.name}</Badge>)}</div>
    <dl className="grid grid-cols-3 gap-2">
      {metricRows.map(item => <div key={item.key} className="min-w-0"><dt className="text-2xs text-muted-foreground">{item.label}</dt><dd className="mt-1 break-words text-sm font-medium">{item.value}</dd></div>)}
    </dl>
    <div className="mt-auto flex flex-wrap items-center justify-between gap-2 pt-1">
      <p className="min-w-0 truncate text-2xs text-muted-foreground" title={author}>{t("employee.catalog.author")} · {author}</p>
      <EmployeeCatalogActions {...props} />
    </div>
  </article>;
}
