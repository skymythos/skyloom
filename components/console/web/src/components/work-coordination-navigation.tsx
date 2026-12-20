import { Link, useSearchParams } from "react-router-dom";
import { sidebarItemVariants } from "./ui/sidebar-item";
import { useI18n } from "./use-i18n";
import { visibleInboxKinds } from "../api/coordination";

/** InBox 的视图只在侧栏出现；正文不再渲染同一组 Tabs 或筛选器。 */
export function WorkCoordinationNavigation({ workspaceId, inbox }: { workspaceId: string; inbox: boolean }) {
  const { t } = useI18n();
  const [params] = useSearchParams();
  const views = ["all", ...visibleInboxKinds(), "following"] as const;
  const requested = params.get("view") || "all";
  const view = views.some(value => value === requested) ? requested : "all";
  return <nav className="min-h-0 flex-1 overflow-y-auto px-2 py-3" aria-label={t(inbox ? "workOverview.inbox" : "workOverview.title")}>
    <h2 className="mb-3 px-2 text-sm font-semibold">{t(inbox ? "workOverview.inbox" : "workOverview.title")}</h2>
    {inbox ? <div className="grid gap-1">{views.map(value => <Link key={value} className={sidebarItemVariants()} data-active={view === value} aria-current={view === value ? "page" : undefined} to={`/w/${workspaceId}/inbox${value === "all" ? "" : `?view=${value}`}`}>{t(`coordination.${value}`)}</Link>)}</div> :
      <Link className={sidebarItemVariants()} data-active="true" aria-current="page" to={`/w/${workspaceId}/overview`}>{t("workOverview.total")}</Link>}
  </nav>;
}
