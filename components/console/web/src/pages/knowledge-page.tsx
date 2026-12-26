import { ActionGuard } from "../components/permission-guard";
import { hasWorkspacePermission } from "../lib/permissions";
import { formatTranslatedError } from "../lib/i18n-errors";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { useEffect, useMemo, useState, useRef } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Globe2,
  LockKeyhole,
  Eye,
  BookOpen,
  FilePlus2,
  Heart,
  Search,
} from "lucide-react";
import {
  Link,
  Navigate,
  useNavigate,
  useParams,
  useSearchParams,
} from "react-router-dom";
import { KnowledgeCatalogFilters, KnowledgeWorkspaceGroups } from "../components/knowledge-catalog-filters";
import { KnowledgeBaseCreateDialog, type KnowledgeBaseCreateScope } from "../components/knowledge-base-create-dialog";
import { knowledgeCatalogParams, readKnowledgeCatalog, selectKnowledgeCatalog, type KnowledgeCatalogLocation } from "../lib/knowledge-catalog";
import { readResourceScope } from "../lib/resource-scope";
import { InvalidResourceScope } from "./resource-scope-boundary";
import { useSearchDraft } from "../lib/use-search-draft";
import { PageCount, PageFrame, PageHeader, PageState } from "../components/product/page";
import { Button } from "../components/ui/button";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { useI18n } from "../components/use-i18n";
import {
  ResourceActionButton,
  ResourceActionLink,
} from "../components/resource-actions";
import {
  createManagedKnowledgeBase,
  listAccessibleKnowledgeBases,
  listWorkspaceResourceStates,
  listWorkspaceKnowledgeBases,
  saveWorkspaceResourceState,
} from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import type { ManagedKnowledgeBase } from "../lib/types";
import { knowledgeRetrievalHref } from "../lib/knowledge-navigation";
export { KnowledgeBasePage } from "./knowledge-base-page";

export function KnowledgeHomePage() {
  const [params] = useSearchParams();
  const scope = readResourceScope(params);
  if (scope === null) return <InvalidResourceScope catalog="knowledge" />;
  return <KnowledgeCatalogPage initialCreateScope={scope} />;
}

function KnowledgeCatalogPage({ initialCreateScope }: { initialCreateScope: KnowledgeBaseCreateScope }) {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const [searchParams, setSearchParams] = useSearchParams();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const catalog = readKnowledgeCatalog(searchParams);
  const updateCatalog = (change: Partial<KnowledgeCatalogLocation>, replace = false) => {
    setSearchParams(knowledgeCatalogParams(searchParams, { ...catalog, ...change }), { replace });
  };
  const [query, setQuery] = useSearchDraft(catalog.query, (value) => updateCatalog({ query: value }, true), `${workspaceId}:${catalog.view}:${catalog.group}`);
  useEffect(() => {
    const next = knowledgeCatalogParams(searchParams, catalog);
    if (next.toString() !== searchParams.toString()) setSearchParams(next, { replace: true });
  }, [searchParams, setSearchParams]);
  const [creating, setCreating] = useState(searchParams.get("create") === "1");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [scope, setScope] = useState<KnowledgeBaseCreateScope>(initialCreateScope);
  useEffect(() => {
    if (searchParams.get("create") !== "1") return;
    setScope(initialCreateScope);
    setCreating(true);
    const next = new URLSearchParams(searchParams);
    next.delete("create");
    next.delete("scope");
    setSearchParams(next, { replace: true });
  }, [initialCreateScope, searchParams, setSearchParams]);
  const identity = useCurrentIdentity();
  const owned = useQuery({
    queryKey: ["knowledge-bases", "workspace", workspaceId],
    queryFn: () => listWorkspaceKnowledgeBases(workspaceId),
    enabled: Boolean(workspaceId),
    retry: false,
  });
  const accessible = useQuery({
    queryKey: ["knowledge-bases", "accessible", workspaceId],
    queryFn: () => listAccessibleKnowledgeBases(workspaceId),
    enabled: Boolean(workspaceId),
    retry: false,
  });
  const activity = useQuery({
    queryKey: ["workspace-experience", workspaceId, "knowledge"],
    queryFn: () => listWorkspaceResourceStates(workspaceId, "knowledge"),
    enabled: Boolean(workspaceId),
    retry: false,
  });
  const canManage = hasWorkspacePermission(identity.data, workspaceId, "knowledge.base:write");
  const canCreate = canManage;
  const states = useMemo(
    () => new Map((activity.data ?? []).map((item) => [item.resourceId, item])),
    [activity.data],
  );
  const pendingIds = useRef(new Set<string>());
  const [pendingResources, setPendingResources] = useState<Set<string>>(new Set());
  const saveState = useMutation({
    meta: { feedback: { error: "toast" } },
    onMutate: ({ baseId }) => { pendingIds.current.add(baseId); setPendingResources(new Set(pendingIds.current)); },
    onSettled: (_data, _error, { baseId }) => { pendingIds.current.delete(baseId); setPendingResources(new Set(pendingIds.current)); },
    mutationFn: ({
      baseId,
      favorite,
      installed,
      opened,
    }: {
      baseId: string;
      favorite: boolean;
      installed: boolean;
      opened: boolean;
    }) => {
      const current = states.get(baseId);
      return saveWorkspaceResourceState({
        workspaceId,
        kind: "knowledge",
        resourceId: baseId,
        favorite,
        installed,
        markOpened: opened,
        expectedRevision: current?.revision ?? 0,
      });
    },
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: ["workspace-experience", workspaceId, "knowledge"],
      }),
  });
  const create = useMutation({
    mutationFn: () =>
      createManagedKnowledgeBase({
        ownerWorkspaceId: workspaceId,
        scope,
        name: name.trim(),
        description: description.trim(),
      }),
    onSuccess: async (base) => {
      await queryClient.invalidateQueries({ queryKey: ["knowledge-bases"] });
      navigate(baseHref(workspaceId, base.id));
    },
  });
  const view = catalog.view;
  const currentScope = t(view === "workspace" ? "knowledge.navigationWorkspace" : view === "public" ? "knowledge.navigationPublic" : "knowledge.navigationAll");
  const emptyByScope: Record<string, string> = {
    workspace: t(catalog.group === "shared" ? "knowledge.sharedEmpty" : "knowledge.workspaceEmpty"),
    public: t("knowledge.publicEmpty"),
  };
  const bases = selectKnowledgeCatalog({ ...catalog, query }, owned.data ?? [], accessible.data ?? [], workspaceId, identity.data?.userId, states);
  const filtered = Boolean(query.trim() || catalog.category !== "all" || catalog.activity !== "all");
  const loading = owned.isLoading || accessible.isLoading || activity.isLoading;
  const failed = owned.isError || accessible.isError || activity.isError;
  const openCreate = () => {
    setScope("workspace");
    setCreating(true);
  };
  return (
    <PageFrame className="grid grid-cols-1 content-start">
      <PageHeader
        breadcrumb={currentScope}
        title={t("product.knowledge")}
        description={t("product.knowledge.description")}
        actions={<>
          <Button variant="outline" onClick={() => navigate(knowledgeRetrievalHref(workspaceId))}>
            <Search size={14} />
            {t("knowledge.contentSearch")}
          </Button>
          <ActionGuard mode="hide" allowed={canCreate}>
            <Button onClick={openCreate}>
              <FilePlus2 size={14} />{t("knowledge.create")}
            </Button>
          </ActionGuard>
        </>}
      />
      <section className="w-full min-w-0" aria-label={t("knowledge.listLabel")}>
        <KnowledgeWorkspaceGroups location={catalog} onChange={updateCatalog}>
        <KnowledgeCatalogFilters location={catalog} query={query} onQuery={setQuery} onChange={updateCatalog} />
        {loading ? <PageState kind="loading" title={t("knowledge.loadingBases")} />
          : failed ? <PageState
            kind="error"
            title={t("knowledge.loadWorkspaceFailed")}
            description={errorMessage(owned.error ?? accessible.error ?? activity.error, t)}
            action={<Button variant="outline" onClick={() => {
              void owned.refetch(); void accessible.refetch(); void activity.refetch();
            }}>{t("knowledge.knowledgePage.retry")}</Button>}
          /> : <>
            <PageCount>{t("knowledge.count", { count: bases.length })}</PageCount>
            {bases.length ? <KnowledgeDirectory
              bases={bases}
              workspaceId={workspaceId}
              states={states}
              pendingResources={pendingResources}
              onFavorite={(baseId, favorite) => { if (pendingIds.current.has(baseId)) return; saveState.mutate({
                baseId, favorite, installed: states.get(baseId)?.installed ?? false, opened: false,
              }); }}
              onOpen={(baseId) => saveState.mutate({
                baseId, favorite: states.get(baseId)?.favorite ?? false,
                installed: states.get(baseId)?.installed ?? false, opened: true,
              })}
            /> : <PageState
              kind="empty"
              title={filtered
                ? t("knowledge.knowledgePage.thereIsNoMatchingKnowledgeBaseAdjust")
                : view === "all" ? t("knowledge.knowledgePage.createYourFirstKnowledgeBase")
                : emptyByScope[view] ?? t("knowledge.emptyNamed", { name: currentScope })}
              description={view === "all" ? t((owned.data?.length ?? 0) + (accessible.data?.length ?? 0)
                ? "knowledge.knowledgePage.adjustTheSearchCriteriaOrClearThe"
                : "knowledge.knowledgePage.centralizeDocumentationToProvideTraceableKnowledgeFor") : undefined}
              action={!filtered && canCreate && (view === "all" || view === "workspace" && catalog.group === "owned")
                ? <Button onClick={openCreate}>{t("knowledge.create")}</Button> : undefined}
            />}
          </>}
        </KnowledgeWorkspaceGroups>
      </section>
      <KnowledgeBaseCreateDialog
        open={creating && canCreate}
        scope={scope}
        name={name}
        description={description}
        pending={create.isPending}
        error={create.error}
        onScope={setScope}
        onName={setName}
        onDescription={setDescription}
        onSubmit={() => { if (canCreate) create.mutate(); }}
        onClose={() => setCreating(false)}
      />
    </PageFrame>
  );
}

export function KnowledgeProjectPage() {
  const { workspaceId = "" } = useParams();
  return (
    <Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/knowledge`} />
  );
}

export function KnowledgeDecisionsPage() {
  const { workspaceId = "" } = useParams();
  return (
    <Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/knowledge`} />
  );
}

function KnowledgeDirectory({
  bases,
  workspaceId,
  states,
  onFavorite,
  pendingResources,
  onOpen,
}: {
  bases: ManagedKnowledgeBase[];
  workspaceId: string;
  states: Map<string, import("../lib/types").WorkspaceResourceState>;
  pendingResources: Set<string>;
  onFavorite: (baseId: string, favorite: boolean) => void;
  onOpen: (baseId: string) => void;
}) {
  const { t, formatDateTime } = useI18n();
  return (
    <Table aria-label={t("knowledge.listLabel")} className="min-w-200 table-fixed text-xs">
      <TableHeader>
        <TableRow>
          <TableHead className="w-14">
            <span className="sr-only">{t("knowledge.knowledgePage.collection")}</span>
          </TableHead>
          <TableHead>{t("knowledge.knowledgePage.name")}</TableHead>
          <TableHead className="table-cell">{t("knowledge.knowledgePage.purpose")}</TableHead>
          <TableHead className="w-28">{t("knowledge.knowledgePage.scope")}</TableHead>
          <TableHead className="w-28">{t("knowledge.knowledgePage.updateTime")}</TableHead>
          <TableHead className="w-24 text-right">{t("knowledge.knowledgePage.operation")}</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {bases.map((base) => {
          const favorite = states.get(base.id)?.favorite ?? false;
          const scopeIcon =
            base.scope === "public" ? (
              <Globe2 size={15} />
            ) : base.scope === "self" ? (
              <LockKeyhole size={15} />
            ) : (
              <BookOpen size={15} />
            );
          return (
            <TableRow key={base.id}>
              <TableCell>
                <ResourceActionButton
                  aria-label={t(
                    favorite ? "knowledge.unfavorite" : "knowledge.favorite",
                    { name: base.name },
                  )}
                  disabled={pendingResources.has(base.id)}
                  onClick={() => onFavorite(base.id, !favorite)}
                >
                  <Heart size={14} fill={favorite ? "currentColor" : "none"} />
                </ResourceActionButton>
              </TableCell>
              <TableCell className="min-w-0 whitespace-normal">
                <Link
                  className="inline-flex max-w-full items-center gap-2 font-semibold text-foreground no-underline hover:underline rounded-sm outline-none focus-visible:ring-3 focus-visible:ring-focus-soft [&_svg]:shrink-0"
                  to={baseHref(workspaceId, base.id)}
                  onClick={() => onOpen(base.id)}
                >
                  {scopeIcon}
                  <span className="min-w-0 break-words [overflow-wrap:anywhere] whitespace-normal">
                    {base.name}
                  </span>
                </Link>

              </TableCell>
              <TableCell className="max-w-72 whitespace-normal break-words [overflow-wrap:anywhere] text-xs text-muted-foreground table-cell">
                {base.description || t("knowledge.noDescription")}
              </TableCell>
              <TableCell className="text-xs table-cell">
                {base.scope === "self" ? t("knowledge.scopeLabelSelf") : base.scope === "public" ? t("knowledge.scopeLabelPublic") : t(base.ownerWorkspaceId === workspaceId ? "knowledge.scopeLabelWorkspace" : "knowledge.shared")}
              </TableCell>
              <TableCell className="text-xs text-muted-foreground table-cell">
                <time dateTime={base.updatedAt}>
                  {formatDateTime(base.updatedAt, {
                    month: "short",
                    day: "numeric",
                  })}
                </time>
              </TableCell>
              <TableCell className="text-right">
                <TableActions>
                  <TableActionButton asChild>
                    <Link
                      aria-label={t("knowledge.openNamed", { name: base.name })}
                      to={baseHref(workspaceId, base.id)}
                      onClick={() => onOpen(base.id)}
                    >
                      <Eye aria-hidden="true" />
                      {t("knowledge.open")}
                    </Link>
                  </TableActionButton>
                </TableActions>
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}

function baseHref(workspaceId: string, id: string) {
  return `/w/${encodeURIComponent(workspaceId)}/knowledge/bases/${encodeURIComponent(id)}`;
}

function shortID(value: string, length = 8) {
  return value.length > length ? value.slice(0, length) : value;
}

function errorMessage(error: unknown, t: Translator = fallbackTranslator) {
  return formatTranslatedError(t, error, "knowledge.knowledgePage.unknownError");
}

function dateLabel(value: string, locale: string = "zh-CN") {
  return new Intl.DateTimeFormat(locale, {
    month: "short",
    day: "numeric",
  }).format(new Date(value));
}
