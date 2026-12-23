import type { ReactNode } from "react";
import { Link, Outlet, useParams, useSearchParams } from "react-router-dom";
import { MarketplacePageFrame as PageFrame, PageHeader, PageState } from "../components/product/page";
import { Button } from "../components/ui/button";
import { useI18n } from "../components/use-i18n";
import { readResourceScope } from "../lib/resource-scope";
import type { MessageKey } from "../lib/i18n";

const catalogs = {
  marketplace: { path: "marketplace", title: "product.marketplace", error: "marketplace.invalidScope" },
  employeeMarket: { path: "my-ai?section=market", title: "employee.catalog.market", error: "marketplace.invalidScope" },
  knowledge: { path: "knowledge", title: "product.knowledge", error: "knowledge.invalidScope" },
} satisfies Record<string, { path: string; title: MessageKey; error: MessageKey }>;

type Catalog = keyof typeof catalogs;

export function ResourceScopeBoundary({ children, catalog = "marketplace" }: { children?: ReactNode; catalog?: Catalog }) {
  const [params] = useSearchParams();
  if (readResourceScope(params) === null) return <InvalidResourceScope catalog={catalog} />;
  return children ?? <Outlet />;
}

export function InvalidResourceScope({ catalog = "marketplace" }: { catalog?: Catalog }) {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const { path, title, error } = catalogs[catalog];
  return <PageFrame>
    <PageHeader title={t(title)} />
    <PageState
      kind="error"
      title={t(error)}
      description={t("resourceScope.invalidDescription")}
      action={<Button variant="outline" asChild><Link to={`/w/${encodeURIComponent(workspaceId)}/${path}`}>{t("resourceScope.openCatalog")}</Link></Button>}
    />
  </PageFrame>;
}
