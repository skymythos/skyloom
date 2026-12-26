import { lazy, Suspense } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { BookOpen, FileText } from "lucide-react";
import {
  getPlatformKnowledgeArticle,
  getPlatformKnowledgeBase,
  listPlatformKnowledgeArticles,
  platformKnowledgeArticleContentURL,
} from "../lib/platform-knowledge-api";
import { listManagedWorkspaces } from "../lib/http-api";
import { formatWorkspaceName } from "../lib/workspace-name";
import { useSearchDraft } from "../lib/use-search-draft";
import { useI18n } from "../components/use-i18n";
import {
  PageBackLink,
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
import { CatalogPagination } from "../components/catalog-pagination";
import {
  formatKnowledgeBytes,
  positive,
  useKnowledgeNavigation,
  KnowledgeDate,
  IndexStatus,
  SortControl,
  LoadError,
  KnowledgeSource,
} from "./knowledge-admin-common";

const RichMarkdown = lazy(() =>
  import("../components/knowledge-rich-markdown").then((module) => ({
    default: module.KnowledgeRichMarkdown,
  })),
);
export function KnowledgeBaseDetails({
  ownerId,
  baseId,
}: {
  ownerId: string;
  baseId: string;
}) {
  const { t, locale } = useI18n();
  const { params, href, change } = useKnowledgeNavigation();
  const documentId = params.get("document") ?? "";
  const sort = ["updated", "bytes", "name"].includes(
    params.get("articleSort") ?? "",
  )
    ? params.get("articleSort")!
    : "updated";
  const size = [5, 10, 20, 50].includes(Number(params.get("articleSize")))
    ? Number(params.get("articleSize"))
    : 10;
  const input = {
    knowledgeBaseId: baseId,
    q: params.get("articleQ") ?? "",
    sort,
    page: positive(params.get("articlePage"), 1),
    size,
  };
  const update = (patch: Record<string, string | number | null>) =>
    change({ ...patch, articlePage: 1 });
  const [search, setSearch] = useSearchDraft(
    input.q,
    (articleQ) => update({ articleQ }),
    `${ownerId}:${baseId}:articles`,
  );
  const base = useQuery({
    queryKey: ["platform-knowledge", ownerId, "base", baseId],
    queryFn: ({ signal }) => getPlatformKnowledgeBase(baseId, signal),
    retry: false,
  });
  const workspaces = useQuery({
    queryKey: ["admin", "workspaces"],
    queryFn: listManagedWorkspaces,
    retry: false,
  });
  const ownerWorkspace = workspaces.data?.find(
    (item) => item.id === base.data?.knowledgeBase.ownerWorkspaceId,
  );
  const articles = useQuery({
    queryKey: ["platform-knowledge", ownerId, "articles", input],
    queryFn: ({ signal }) => listPlatformKnowledgeArticles(input, signal),
    enabled: !documentId,
    retry: false,
  });
  if (documentId)
    return (
      <KnowledgeArticleReader
        ownerId={ownerId}
        baseId={baseId}
        documentId={documentId}
      />
    );
  return (
    <div data-knowledge-view="base">
      <div className="mb-5">
        <PageBackLink
          to={href({
            knowledgeBase: null,
            document: null,
            articleQ: null,
            articleSort: null,
            articlePage: null,
            articleSize: null,
          })}
        >
          {t("knowledgeAdmin.backBases")}
        </PageBackLink>
      </div>
      <PageSection
        variant="plain"
        title={base.data?.knowledgeBase.name ?? t("knowledgeAdmin.baseName")}
        description={base.data?.knowledgeBase.description}
      >
        {base.isPending ? (
          <PageState kind="loading" title={t("common.loading")} />
        ) : base.isError ? (
          <LoadError retry={() => void base.refetch()} />
        ) : (
          <>
            <div className="flex flex-wrap gap-x-5 gap-y-2 text-xs text-muted-foreground">
              <span>
                {t("knowledgeAdmin.ownerWorkspace")}：
                {formatWorkspaceName(
                  t,
                  base.data.workspaceName || ownerWorkspace?.name,
                  ownerWorkspace?.public,
                ) || base.data.knowledgeBase.ownerWorkspaceId}
              </span>
              <span>
                {t("knowledgeAdmin.scope")}：
                {t(`knowledgeAdmin.${base.data.knowledgeBase.scope}`)}
              </span>
              <span>
                {t("knowledgeAdmin.articles")}：
                {base.data.articleCount.toLocaleString(locale)}
              </span>
              <span>
                {t("knowledgeAdmin.articleBytes")}：
                {formatKnowledgeBytes(base.data.articleBytes, locale)}
              </span>
            </div>
            <PageToolbar>
              <PageSearch
                type="search"
                label={t("knowledgeAdmin.articleSearch")}
                placeholder={t("knowledgeAdmin.articlePlaceholder")}
                value={search}
                onChange={(event) => setSearch(event.target.value)}
              />
              <div className="ml-auto w-36">
                <SortControl
                  article
                  value={sort}
                  onChange={(articleSort) => update({ articleSort })}
                />
              </div>
            </PageToolbar>
            {articles.isPending ? (
              <PageState kind="loading" title={t("common.loading")} />
            ) : articles.isError ? (
              <LoadError retry={() => void articles.refetch()} />
            ) : (
              <>
                <PageCount>
                  {t("knowledgeAdmin.articleCount", {
                    count: articles.data.total,
                  })}
                </PageCount>
                {articles.data.data.length ? (
                  <Table
                    aria-label={t("knowledgeAdmin.articleTable")}
                    className="min-w-128 text-xs"
                    tabIndex={0}
                    stickyActions
                  >
                    <TableHeader>
                      <TableRow>
                        {(
                          [
                            "articleTitle",
                            "source",
                            "indexStatus",
                            "bytes",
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
                      {articles.data.data.map((article) => (
                        <TableRow key={article.id}>
                          <TableCell className="max-w-64">
                            <Button
                              asChild
                              variant="link"
                              size="inline"
                              className="max-w-full justify-start text-xs"
                            >
                              <Link to={href({ document: article.id })}>
                                <FileText size={14} />
                                <span className="truncate">
                                  {article.title}
                                </span>
                              </Link>
                            </Button>
                          </TableCell>
                          <TableCell>
                            <KnowledgeSource value={article.sourceKind} />
                          </TableCell>
                          <TableCell>
                            <IndexStatus value={article.indexStatus} />
                          </TableCell>
                          <TableCell>
                            {formatKnowledgeBytes(article.bytes, locale)}
                          </TableCell>
                          <TableCell>
                            <KnowledgeDate value={article.updatedAt} />
                          </TableCell>
                          <TableCell className="text-right">
                            <TableActions>
                              <TableActionButton asChild>
                                <Link
                                  to={href({ document: article.id })}
                                  aria-label={t("knowledgeAdmin.readArticle", {
                                    name: article.title,
                                  })}
                                >
                                  <BookOpen aria-hidden="true" />
                                  {t("knowledgeAdmin.read")}
                                </Link>
                              </TableActionButton>
                            </TableActions>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                ) : (
                  <PageState
                    kind="empty"
                    title={t("knowledgeAdmin.emptyArticles")}
                    description={t("knowledgeAdmin.emptyHelp")}
                    action={
                      <Button
                        variant="outline"
                        onClick={() => update({ articleQ: null })}
                      >
                        {t("knowledgeAdmin.clear")}
                      </Button>
                    }
                  />
                )}
                <CatalogPagination
                  total={articles.data.total}
                  page={input.page}
                  pageSize={size}
                  onPageChange={(articlePage) => change({ articlePage })}
                  onPageSizeChange={(articleSize) => update({ articleSize })}
                />
              </>
            )}
          </>
        )}
      </PageSection>
    </div>
  );
}
function KnowledgeArticleReader({
  ownerId,
  baseId,
  documentId,
}: {
  ownerId: string;
  baseId: string;
  documentId: string;
}) {
  const { t, locale } = useI18n();
  const { href } = useKnowledgeNavigation();
  const article = useQuery({
    queryKey: ["platform-knowledge", ownerId, "article", baseId, documentId],
    queryFn: ({ signal }) =>
      getPlatformKnowledgeArticle(baseId, documentId, signal),
    retry: false,
  });
  return (
    <div data-knowledge-view="article">
      <div className="mb-5">
        <PageBackLink to={href({ document: null })}>
          {t("knowledgeAdmin.backArticles")}
        </PageBackLink>
      </div>
      <PageSection
        variant="plain"
        title={article.data?.title ?? t("knowledgeAdmin.articleTitle")}
      >
        {article.isPending ? (
          <PageState kind="loading" title={t("common.loading")} />
        ) : article.isError ? (
          <LoadError retry={() => void article.refetch()} />
        ) : (
          <article
            aria-label={article.data.title}
            className="mx-auto min-w-0 max-w-4xl"
          >
            <div className="mb-5 flex flex-wrap items-center gap-4 border-b border-border pb-4 text-xs text-muted-foreground">
              <span>
                <KnowledgeSource value={article.data.sourceKind} />
              </span>
              <KnowledgeDate value={article.data.updatedAt} />
              <span>{formatKnowledgeBytes(article.data.bytes, locale)}</span>
              <IndexStatus value={article.data.indexStatus} />
            </div>
            <Suspense
              fallback={
                <PageState kind="loading" title={t("common.loading")} />
              }
            >
              {article.data.previewAvailable === false ? (
                <PageState
                  kind="empty"
                  title={t("knowledgeAdmin.previewUnavailable")}
                  action={
                    <Button asChild variant="outline">
                      <a
                        href={platformKnowledgeArticleContentURL(
                          baseId,
                          documentId,
                        )}
                        target="_blank"
                        rel="noreferrer"
                      >
                        {t("knowledgeAdmin.viewOriginal")}
                      </a>
                    </Button>
                  }
                />
              ) : (
                <RichMarkdown content={article.data.content} />
              )}
            </Suspense>
          </article>
        )}
      </PageSection>
    </div>
  );
}
