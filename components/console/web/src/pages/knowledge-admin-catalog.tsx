import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { BookOpen, Eye } from "lucide-react";
import { listManagedWorkspaces } from "../lib/http-api";
import { formatWorkspaceName } from "../lib/workspace-name";
import {
  getPlatformKnowledgeOverview,
  listPlatformKnowledgeBases,
} from "../lib/platform-knowledge-api";
import { useSearchDraft } from "../lib/use-search-draft";
import { useI18n } from "../components/use-i18n";
import {
  PageCount,
  PageSearch,
  PageSection,
  PageState,
  PageToolbar,
} from "../components/product/page";
import {
  Table,
  TableActionButton,
  TableActions,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "../components/ui/table";
import { Button } from "../components/ui/button";
import { SelectControl } from "../components/ui/select";
import { CatalogPagination } from "../components/catalog-pagination";
import {
  formatKnowledgeBytes,
  positive,
  useKnowledgeNavigation,
  KnowledgeDate,
  SortControl,
  LoadError,
} from "./knowledge-admin-common";

export function KnowledgeCatalog({ ownerId }: { ownerId: string }) {
  const { t, locale } = useI18n();
  const { params, href, change } = useKnowledgeNavigation();
  const sort = ["updated", "bytes", "articles", "name"].includes(
    params.get("sort") ?? "",
  )
    ? params.get("sort")!
    : "updated";
  const scope = ["self", "workspace", "public"].includes(
    params.get("scope") ?? "",
  )
    ? params.get("scope")!
    : "";
  const size = [5, 10, 20, 50].includes(Number(params.get("size")))
    ? Number(params.get("size"))
    : 5;
  const input = {
    q: params.get("q") ?? "",
    workspaceId: params.get("workspaceId") ?? "",
    scope,
    sort,
    page: positive(params.get("page"), 1),
    size,
  };
  const update = (patch: Record<string, string | number | null>) =>
    change({ ...patch, page: 1 });
  const [search, setSearch] = useSearchDraft(
    input.q,
    (q) => update({ q }),
    `${ownerId}:knowledge-catalog`,
  );
  const overview = useQuery({
    queryKey: ["platform-knowledge", ownerId, "overview"],
    queryFn: ({ signal }) => getPlatformKnowledgeOverview(signal),
    retry: false,
  });
  const workspaces = useQuery({
    queryKey: ["admin", "workspaces"],
    queryFn: listManagedWorkspaces,
    retry: false,
  });
  const bases = useQuery({
    queryKey: ["platform-knowledge", ownerId, "bases", input],
    queryFn: ({ signal }) => listPlatformKnowledgeBases(input, signal),
    retry: false,
  });
  const workspacesById = new Map(workspaces.data?.map((item) => [item.id, item]));
  const stats = overview.data;
  return (
    <div className="grid min-w-0 gap-6" data-knowledge-view="overview">
      {overview.isPending ? (
        <PageState kind="loading" title={t("common.loading")} />
      ) : overview.isError ? (
        <LoadError retry={() => void overview.refetch()} />
      ) : (
        stats && (
          <div>
            <dl
              aria-label={t("knowledgeAdmin.stats")}
              className="grid grid-cols-3 gap-6 border-b border-border pb-5"
            >
              {[
                {
                  key: "bytes" as const,
                  value: formatKnowledgeBytes(stats.articleBytes, locale),
                  raw: stats.articleBytes,
                },
                {
                  key: "articles" as const,
                  value: stats.articleCount.toLocaleString(locale),
                  raw: stats.articleCount,
                },
                {
                  key: "bases" as const,
                  value: stats.knowledgeBaseCount.toLocaleString(locale),
                  raw: stats.knowledgeBaseCount,
                },
              ].map((metric) => (
                <div
                  key={metric.key}
                  data-stat-value={metric.raw}
                  className="min-w-0"
                >
                  <dt className="text-xs text-muted-foreground">
                    {t(`knowledgeAdmin.${metric.key}`)}
                  </dt>
                  <dd className="mt-2 break-words text-2xl font-semibold tabular-nums">
                    {metric.value}
                  </dd>
                </div>
              ))}
            </dl>
            <p className="mt-3 text-xs text-muted-foreground">
              {t("knowledgeAdmin.statsHelp")}
            </p>
          </div>
        )
      )}
      <PageSection variant="plain" title={t("knowledgeAdmin.allBases")}>
        <PageToolbar>
          <PageSearch
            type="search"
            label={t("knowledgeAdmin.baseSearch")}
            placeholder={t("knowledgeAdmin.basePlaceholder")}
            value={search}
            onChange={(event) => setSearch(event.target.value)}
          />
          <SelectControl
            width="auto"
            allowTruncate
            triggerClassName="min-w-36 max-w-64"
            ariaLabel={t("knowledgeAdmin.workspaceFilter")}
            placeholder={t("knowledgeAdmin.allWorkspaces")}
            value={input.workspaceId || "all"}
            options={[
              { value: "all", label: t("knowledgeAdmin.allWorkspaces") },
              ...(workspaces.data ?? []).map((item) => ({
                value: item.id,
                label: formatWorkspaceName(t, item.name, item.public),
              })),
            ]}
            onChange={(value) =>
              update({ workspaceId: value === "all" ? null : value })
            }
          />
          <SelectControl
            width="auto"
            ariaLabel={t("knowledgeAdmin.scopeFilter")}
            placeholder={t("knowledgeAdmin.allScopes")}
            value={scope || "all"}
            options={[
              { value: "all", label: t("knowledgeAdmin.allScopes") },
              ...(["workspace", "public", "self"] as const).map((value) => ({
                value,
                label: t(`knowledgeAdmin.${value}`),
              })),
            ]}
            onChange={(value) =>
              update({ scope: value === "all" ? null : value })
            }
          />
          <div className="ml-auto w-36">
            <SortControl
              value={sort}
              onChange={(value) => update({ sort: value })}
            />
          </div>
        </PageToolbar>
        {workspaces.isError && (
          <LoadError retry={() => void workspaces.refetch()} />
        )}
        {bases.isPending ? (
          <PageState kind="loading" title={t("common.loading")} />
        ) : bases.isError ? (
          <LoadError retry={() => void bases.refetch()} />
        ) : (
          <>
            <PageCount>
              {t("knowledgeAdmin.baseCount", { count: bases.data.total })}
            </PageCount>
            {bases.data.data.length ? (
              <Table
                aria-label={t("knowledgeAdmin.baseTable")}
                className="min-w-160 text-xs"
                tabIndex={0}
                stickyActions
              >
                <TableHeader>
                  <TableRow>
                    {(
                      [
                        "baseName",
                        "ownerWorkspace",
                        "scope",
                        "articles",
                        "articleBytes",
                        "updatedAt",
                        "actions",
                      ] as const
                    ).map((key) => (
                      <TableHead key={key} scope="col" className={key === "actions" ? "text-right" : undefined}>
                        {t(`knowledgeAdmin.${key}`)}
                      </TableHead>
                    ))}
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {bases.data.data.map((row) => {
                    const base = row.knowledgeBase;
                    const ownerWorkspace = workspacesById.get(base.ownerWorkspaceId);
                    const to = href({
                      knowledgeBase: base.id,
                      document: null,
                      articleQ: null,
                      articleSort: null,
                      articlePage: null,
                      articleSize: null,
                    });
                    return (
                      <TableRow key={base.id}>
                        <TableCell className="max-w-64 whitespace-normal">
                          <Button
                            asChild
                            variant="link"
                            size="inline"
                            className="max-w-full justify-start text-left text-xs font-medium"
                          >
                            <Link to={to}>
                              <BookOpen size={14} />
                              <span className="truncate">{base.name}</span>
                            </Link>
                          </Button>
                          <p className="mt-1 truncate text-muted-foreground">
                            {base.description}
                          </p>
                        </TableCell>
                        <TableCell>
                          {formatWorkspaceName(
                            t,
                            row.workspaceName || ownerWorkspace?.name,
                            ownerWorkspace?.public,
                          ) || base.ownerWorkspaceId}
                        </TableCell>
                        <TableCell>
                          {t(`knowledgeAdmin.${base.scope}`)}
                        </TableCell>
                        <TableCell className="tabular-nums">
                          {row.articleCount.toLocaleString(locale)}
                        </TableCell>
                        <TableCell className="tabular-nums">
                          {formatKnowledgeBytes(row.articleBytes, locale)}
                        </TableCell>
                        <TableCell>
                          <KnowledgeDate value={row.updatedAt} />
                        </TableCell>
                        <TableCell className="text-right">
                          <TableActions>
                            <TableActionButton asChild>
                              <Link
                                to={to}
                                aria-label={t("knowledgeAdmin.viewBase", {
                                  name: base.name,
                                })}
                              >
                                <Eye aria-hidden="true" />
                                {t("knowledgeAdmin.view")}
                              </Link>
                            </TableActionButton>
                          </TableActions>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            ) : (
              <PageState
                kind="empty"
                title={t("knowledgeAdmin.emptyBases")}
                description={t("knowledgeAdmin.emptyHelp")}
                action={
                  <Button
                    variant="outline"
                    onClick={() =>
                      update({ q: null, workspaceId: null, scope: null })
                    }
                  >
                    {t("knowledgeAdmin.clear")}
                  </Button>
                }
              />
            )}
            <CatalogPagination
              total={bases.data.total}
              page={input.page}
              pageSize={size}
              onPageChange={(page) => change({ page })}
              onPageSizeChange={(size) => update({ size })}
            />
          </>
        )}
      </PageSection>
    </div>
  );
}
