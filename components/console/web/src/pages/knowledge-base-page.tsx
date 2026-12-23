import { activeEdition } from "../edition";
import { knowledgeListKeys, listNavigationState } from "../lib/list-navigation";
import { useI18n } from "../components/use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { adaptivePollInterval } from "../lib/query-feedback";
import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, Navigate, useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { Search } from "lucide-react";
import { PageColumn, PageFrame, PageHeader } from "../components/product/page";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { KnowledgeGraphPanel } from "../components/knowledge-graph";
import { knowledgeSyncState } from "../components/knowledge-document-status";
import { DocumentTreeCreateMenu, KnowledgeError, KnowledgeLoading } from "../components/knowledge-workspace-controls";
import * as api from "../lib/http-api";
import type { KnowledgeFolder } from "../lib/types";
import {
  knowledgeBaseHref,
  knowledgeDocumentHref,
  knowledgeFolderPath,
  knowledgeError,
  knowledgeRetrievalHref,
} from "../lib/knowledge-navigation";
import { KnowledgeBaseOpenApiTab } from "./knowledge-base-openapi-tab";
import { KnowledgeOverviewTab } from "../features/knowledge-base/knowledge-overview-tab";
import { KnowledgeDocumentsTab, type KnowledgeFolderAction } from "../features/knowledge-base/knowledge-documents-tab";
import { KnowledgeBaseDialogs, KnowledgeSettingsTab } from "../features/knowledge-base/knowledge-settings-tab";

function bounded(value: string | null, fallback: number, max: number) { const n = Number(value); return Number.isInteger(n) && n > 0 && n <= max ? n : fallback; }
const baseTabs = (t: Translator = fallbackTranslator, includeApi = false) => ([
  { id: "overview", label: t("knowledge.knowledgeBasePage.overview") },
  { id: "documents", label: t("knowledge.knowledgeBasePage.document") },
  { id: "graph", label: t("knowledge.knowledgeBasePage.knowledgeGraph") },
  ...(activeEdition().capabilities.knowledgeGovernance ? [{ id: "quality", label: t("knowledge.knowledgeBasePage.qualityAndUse") }] : []),
  ...(includeApi ? [{ id: "api", label: t("openApiKeys.knowledge.tabLabel") }] : []),
  { id: "settings", label: t("knowledge.knowledgeBasePage.settings") },
]);
function isTransientKnowledgeDetailError(error: unknown) {
  return error instanceof TypeError || (error instanceof api.HTTPClientError && (error.status === 0 || (error.status >= 500 && error.status < 600)));
}

export function KnowledgeBasePage() {
  const { t } = useI18n();
  const { workspaceId = "", knowledgeBaseId = "" } = useParams();
  const [params, setParams] = useSearchParams();
  const location = useLocation();
  const navigate = useNavigate();
  const client = useQueryClient();
  const tab = baseTabs(t, true).some((item) => item.id === params.get("tab"))
    ? params.get("tab")!
    : "overview";
  const folder = params.get("folder") ?? "";
  const query = params.get("q") ?? "";
  const state = params.get("state") ?? "all";
  const source = params.get("source") ?? "all";
  const allFolders = params.get("allFolders") === "1";
  const detail = useQuery({
    queryKey: ["knowledge-base", knowledgeBaseId, "metadata"],
    queryFn: () => api.getKnowledgeBaseMetadata(knowledgeBaseId),
    retry: false,
  });
  const metadataAccessClosed = detail.isError && !isTransientKnowledgeDetailError(detail.error);
  const indexDetail = useQuery({
    queryKey: ["knowledge-base", knowledgeBaseId],
    queryFn: () => api.getManagedKnowledgeBase(knowledgeBaseId),
    retry: false,
    enabled: Boolean(detail.data) && !metadataAccessClosed,
    refetchInterval: adaptivePollInterval({
      baseMs: 8_000,
      maxMs: 48_000,
      when: (query) => {
        if (query.state.error && !isTransientKnowledgeDetailError(query.state.error)) return false;
        const indexProgress = query.state.data?.indexProgress;
        return Boolean(indexProgress && indexProgress.pending + indexProgress.processing + indexProgress.unknown > 0);
      },
    }),
  });
  const indexAccessClosed = indexDetail.isError && !isTransientKnowledgeDetailError(indexDetail.error);
  const detailAccessClosed = metadataAccessClosed || indexAccessClosed;
  const isArchived = (indexDetail.data?.knowledgeBase.status ?? detail.data?.knowledgeBase.status) === "archived";
  const documents = useQuery({
    queryKey: ["knowledge-documents", knowledgeBaseId],
    queryFn: () => api.listKnowledgeDocuments(knowledgeBaseId),
    retry: false,
    enabled: Boolean(detail.data) && !isArchived && !detailAccessClosed,
    refetchInterval: adaptivePollInterval({
      baseMs: 8_000,
      maxMs: 48_000,
      when: (query) => Boolean(query.state.data?.some((doc: { indexing?: { status?: string } }) => ["pending", "processing"].includes(doc.indexing?.status ?? ""))),
    }),
  });
  const folders = useQuery({
    queryKey: ["knowledge-folders", knowledgeBaseId],
    queryFn: () => api.listKnowledgeFolders(knowledgeBaseId),
    retry: false,
    enabled: Boolean(detail.data) && !isArchived && !detailAccessClosed,
  });
  const readySnapshot = useRef<{ knowledgeBaseId: string; count: number } | null>(null);
  const readyCount = detailAccessClosed ? undefined : indexDetail.data?.indexProgress?.ready;
  useEffect(() => {
    if (readyCount === undefined) return;
    const previous = readySnapshot.current;
    readySnapshot.current = { knowledgeBaseId, count: readyCount };
    if (previous?.knowledgeBaseId === knowledgeBaseId && previous.count !== readyCount) {
      void client.invalidateQueries({ queryKey: ["knowledge-documents", knowledgeBaseId] });
      void client.invalidateQueries({ queryKey: ["knowledge-folders", knowledgeBaseId] });
    }
  }, [client, knowledgeBaseId, readyCount]);
  // 旧文档检索页签与书签统一进入双模全画布检索工作台。
  useEffect(() => {
    if (params.get("tab") !== "search" || params.has("documentId") || !detail.data || detailAccessClosed) return;
    navigate(knowledgeRetrievalHref(workspaceId, { knowledgeBaseId }), { replace: true });
  }, [detail.data, detailAccessClosed, knowledgeBaseId, navigate, params, workspaceId]);
  const [createTarget, setCreateTarget] = useState<string | null>(null);
  const [name, setName] = useState("");
  const [newContent, setNewContent] = useState("");
  const [folderAction, setFolderAction] = useState<KnowledgeFolderAction | null>(null);
  const [grantWorkspace, setGrantWorkspace] = useState("");
  const [revokeID, setRevokeID] = useState<string | null>(null);
  const [archiveOpen, setArchiveOpen] = useState(false);
  const update = (values: Record<string, string | undefined>) => {
    const next = new URLSearchParams(params);
    Object.entries(values).forEach(([key, value]) =>
      value ? next.set(key, value) : next.delete(key),
    );
    setParams(next, { replace: true });
  };
  const openFolder = (path: string) =>
    update({
      tab: "documents",
      folder: path,
      allFolders: undefined,
      q: undefined,
      state: undefined,
      source: undefined,
    });
  const invalidate = () =>
    Promise.all([
      client.invalidateQueries({
        queryKey: ["knowledge-base", knowledgeBaseId],
      }),
      client.invalidateQueries({ queryKey: ["knowledge-bases"] }),
      client.invalidateQueries({
        queryKey: ["knowledge-documents", knowledgeBaseId],
      }),
      client.invalidateQueries({
        queryKey: ["knowledge-folders", knowledgeBaseId],
      }),
    ]);
  const openDocument = (id: string, revisionId?: string) =>
    navigate(
      knowledgeDocumentHref(workspaceId, knowledgeBaseId, id, { revisionId }),
      { state: listNavigationState(location.pathname, location.search, knowledgeListKeys) },
    );
  const create = useMutation({
    mutationFn: () => {
      const destinationFolderId = folders.data?.find(
        (item) => item.path === createTarget,
      )?.id;
      if (createTarget && !destinationFolderId)
        throw new LocalizedError("knowledge.knowledgeBasePage.theTargetDirectoryDoesNotExistPlease");
      return api.saveKnowledgeDocument({
        knowledgeBaseId,
        destinationFolderId,
        title: name.trim(),
        content: newContent,
        contentType: "text/markdown",
        expectedRevision: 0,
      });
    },
    onSuccess: async (doc) => {
      setCreateTarget(null);
      setName("");
      setNewContent("");
      await invalidate();
      navigate(
        knowledgeDocumentHref(workspaceId, knowledgeBaseId, doc.id),
      );
    },
  });
  const folderMutation = useMutation({
    mutationFn: async () => {
      if (!folderAction) return;
      const { kind, folder: target, path } = folderAction;
      if (kind === "create")
        return api.createKnowledgeFolder({
          knowledgeBaseId,
          path: path.trim(),
        });
      if (!target) throw new LocalizedError("knowledge.knowledgeBasePage.directoryNotAvailable");
      if (kind === "move")
        return api.moveKnowledgeFolder({
          knowledgeBaseId,
          folderId: target.id,
          path: path.trim(),
          expectedRevision: target.revision,
        });
      return api.archiveKnowledgeFolder({
        knowledgeBaseId,
        folderId: target.id,
        expectedRevision: target.revision,
      });
    },
    onSuccess: async () => {
      setFolderAction(null);
      openFolder("");
      await invalidate();
    },
  });
  const upload = useMutation({
    mutationFn: ({ file, path }: { file: File; path: string }) =>
      api.uploadKnowledgeDocument({ knowledgeBaseId, file, path }),
    onSuccess: invalidate,
  });
  const grant = useMutation({
    mutationFn: () =>
      api.saveKnowledgeGrant({
        knowledgeBaseId,
        granteeType: "workspace",
        workspaceId: grantWorkspace.trim(),
        rawFileDownload: false,
      }),
    onSuccess: async () => {
      setGrantWorkspace("");
      await invalidate();
    },
  });
  const revoke = useMutation({
    mutationFn: () => api.revokeKnowledgeGrant(knowledgeBaseId, revokeID!),
    onSuccess: async () => {
      setRevokeID(null);
      await invalidate();
    },
  });
  const archive = useMutation({
    mutationFn: () => api.archiveManagedKnowledgeBase(knowledgeBaseId),
    onSuccess: async () => {
      setArchiveOpen(false);
      await Promise.all([client.invalidateQueries({ queryKey: ["knowledge-base", knowledgeBaseId] }), client.invalidateQueries({ queryKey: ["knowledge-bases"] })]);
    },
  });

  // 旧引用保留发布版本，统一跳转独立详情；不先读取默认文档覆盖引用目标。
  if (params.get("documentId"))
    return (
      <Navigate
        replace
        state={listNavigationState(knowledgeBaseHref(workspaceId, knowledgeBaseId), `tab=${tab}`, knowledgeListKeys)}
        to={knowledgeDocumentHref(
          workspaceId,
          knowledgeBaseId,
          params.get("documentId")!,
          {
            revisionId: params.get("revisionId") ?? undefined,

          },
        )}
      />
    );
  if (detail.isPending) return <PageFrame><PageColumn variant="settings"><KnowledgeLoading label={t("knowledge.knowledgeBasePage.openingKnowledgeBase")} /></PageColumn></PageFrame>;
  if (!detail.data || detailAccessClosed)
    return (
      <PageFrame>
        <PageColumn variant="settings">
        <KnowledgeError
          title={t("knowledge.knowledgeBasePage.unableToOpenKnowledgeBase")}
          detail={knowledgeError(indexAccessClosed ? indexDetail.error : detail.error, t)}
        />
        </PageColumn>
      </PageFrame>
    );
  const currentDetail = indexDetail.data && indexDetail.dataUpdatedAt >= detail.dataUpdatedAt ? indexDetail.data : detail.data;
  const { knowledgeBase: base } = currentDetail;
  const canManage = currentDetail.canManage && base.status === "active";
  const canDelete = currentDetail.canDelete === true && base.status === "active";
  const entries = documents.data ?? [];
  const progress = indexDetail.data?.indexProgress;
  const visibleStates = entries.map((doc) => knowledgeSyncState(doc));
  const metrics = [
    [t("knowledge.knowledgeBasePage.document"), progress?.total ?? entries.length, "all"],
    [t("knowledge.knowledgeBasePage.searchable"), progress?.ready ?? visibleStates.filter((state) => state === "ready").length, "ready"],
    [t("knowledge.knowledgeBasePage.indexProcessing"), progress ? progress.pending + progress.processing : visibleStates.filter((state) => state === "pending" || state === "processing").length, "indexing"],
    [t("knowledge.knowledgeBasePage.indexFailed"), progress?.failed ?? visibleStates.filter((state) => state === "failed").length, "failed"],
  ] as const;
  const pendingEntries = entries.filter((doc) => ["failed", "unknown", "unpublished"].includes(knowledgeSyncState(doc)));
  const hasIndexing = progress ? progress.pending + progress.processing > 0 : visibleStates.some((state) => state === "pending" || state === "processing");
  const hasHiddenIssues = progress && progress.failed + progress.unknown + progress.unpublished > 0;
  const filtering = Boolean(
    allFolders || query.trim() || state !== "all" || source !== "all",
  );
  const visible = entries.filter(
    (doc) =>
      (filtering || knowledgeFolderPath(doc) === folder) &&
      (!query.trim() ||
        `${doc.title} ${knowledgeFolderPath(doc)}`
          .toLocaleLowerCase()
          .includes(query.trim().toLocaleLowerCase())) &&
      (state === "all" || (state === "indexing" ? ["pending", "processing"].includes(knowledgeSyncState(doc)) : knowledgeSyncState(doc) === state)) &&
      (source === "all" || (doc.sourceKind ?? "unknown") === source),
  );
  const childFolders = (folders.data ?? []).filter(
    (item) => item.path.split("/").slice(0, -1).join("/") === folder,
  );
  const error = upload.error ?? archive.error;
  const folderControls = (path: string) =>
    canManage ? (
      <DocumentTreeCreateMenu
        targetPath={path}
        onCreateFolder={(path) => {
          folderMutation.reset();
          setFolderAction({ kind: "create", path: path ? `${path}/` : "" });
        }}
        onCreateDocument={(path) => {
          create.reset();
          setName("");
          setNewContent("");
          setCreateTarget(path);
        }}
        onUpload={(path, file) => upload.mutate({ path, file })}
      />
    ) : null;
  return (
    <PageFrame
      variant={tab === "graph" || tab === "documents" ? "workbench" : "catalog"}
      className={tab === "documents" ? "overflow-hidden pb-5 [@media(max-height:600px)]:pt-3" : tab === "graph" ? "overflow-auto xl:overflow-hidden" : "flex min-h-full flex-col"}
    >
      <PageColumn variant="settings" className="flex min-h-0 flex-1 flex-col">
      <PageHeader
        back={{ label: t("knowledge.knowledgeBasePage.returnToKnowledgeBase"), to: `/w/${workspaceId}/knowledge` }}
        title={<>
          <span className="min-w-0 truncate" title={base.name}>{base.name}</span>
          <Badge className="shrink-0">
            {base.scope === "self"
              ? t("knowledge.knowledgeBasePage.mine")
              : base.scope === "public"
                ? t("knowledge.knowledgeBasePage.organizationDisclosure")
                : t("chat.interface.workspace")}
          </Badge>
          {base.status !== "active" && (
            <Badge tone="muted">{t("knowledge.knowledgeBasePage.archived")}</Badge>
          )}
        </>}
        description={<span className={tab === "documents" ? "line-clamp-2 [@media(max-height:600px)]:hidden" : "line-clamp-2"} title={base.description}>{base.description || t("knowledge.knowledgeBasePage.manageKnowledgeAvailableForChatAndTask")}</span>}
        actions={<>
          {activeEdition().capabilities.knowledgeGovernance && base.ownerWorkspaceId === workspaceId && <Button asChild variant="outline"><Link to={`/w/${encodeURIComponent(workspaceId)}/knowledge/sync?knowledgeBaseId=${encodeURIComponent(knowledgeBaseId)}`}>{t("knowledgeSync.title")}</Link></Button>}
          <Button variant="outline" onClick={() => navigate(knowledgeRetrievalHref(workspaceId, { knowledgeBaseId }))}>
            <Search size={14} />
            {t("knowledge.knowledgeBasePage.testRetrieval")}</Button>
        </>}
      />
      {error && (
        <p role="alert" className="mb-3 text-xs text-destructive">
          {knowledgeError(error, t)}
        </p>
      )}
      <Tabs
        value={tab}
        onValueChange={(nextTab) => {
          upload.reset();
          grant.reset();
          archive.reset();
          update({ tab: nextTab });
        }}
        className="flex min-h-0 min-w-0 flex-1 flex-col"
      >
        <div className="shrink-0 overflow-x-auto">
          <TabsList
            variant="underline"
            aria-label={t("knowledge.knowledgeBasePage.knowledgeBaseFunction")}
            className="min-w-max"
          >
            {baseTabs(t, base.scope !== "self").map((item) => (
              <TabsTrigger key={item.id} variant="underline" value={item.id}>
                {item.label}
              </TabsTrigger>
            ))}
          </TabsList>
        </div>
        <KnowledgeOverviewTab
          progress={progress}
          indexPending={indexDetail.isPending}
          indexError={indexDetail.error}
          indexRefetchError={indexDetail.isRefetchError}
          documentsPending={documents.isPending}
          documentsError={documents.error}
          hasDocumentsData={Boolean(documents.data)}
          entries={entries}
          metrics={metrics}
          pendingEntries={pendingEntries}
          hasIndexing={hasIndexing}
          hasHiddenIssues={Boolean(hasHiddenIssues)}
          onUpdateParams={update}
          onOpenDocument={openDocument}
        />
        <KnowledgeDocumentsTab
          query={query}
          state={state}
          source={source}
          filtering={filtering}
          folder={folder}
          foldersData={folders.data ?? []}
          foldersError={folders.error}
          documentsPending={documents.isPending}
          documentsError={documents.error}
          childFolders={childFolders}
          visible={visible}
          canManage={canManage}
          canDelete={canDelete}
          onUpdateParams={update}
          onOpenFolder={openFolder}
          onOpenDocument={openDocument}
          folderControls={folderControls}
          onResetFolderMutation={() => folderMutation.reset()}
          onSetFolderAction={setFolderAction}
        />
        <TabsContent
          value="graph"
          forceMount
          hidden={tab !== "graph"}
          className="flex min-h-0 flex-1 flex-col data-[state=inactive]:hidden"
        >
          <KnowledgeGraphPanel
            active={tab === "graph"}
            knowledgeBaseId={knowledgeBaseId}
            controls={{
              query: params.get("graph") ?? "",
              maxDepth: bounded(params.get("depth"), 2, 3),
              maxNodes: bounded(params.get("maxNodes"), 100, 200),
              onQuery: (graph) => update({ graph }),
              onMaxDepth: (depth) => update({ depth: String(depth) }),
              onMaxNodes: (maxNodes) => update({ maxNodes: String(maxNodes) }),
            }}
            onOpenSource={(source) =>
              openDocument(
                source.documentId,
                source.documentRevisionId || source.versionId,
              )
            }
          />
        </TabsContent>
        {activeEdition().capabilities.knowledgeGovernance && <TabsContent value="quality" className="py-5">{activeEdition().renderKnowledgeQualityPanel({ workspaceId, knowledgeBaseId })}</TabsContent>}
        {base.scope !== "self" && (
          <TabsContent value="api" className="py-5">
            <KnowledgeBaseOpenApiTab workspaceId={base.ownerWorkspaceId} knowledgeBaseId={base.id} />
          </TabsContent>
        )}
        <KnowledgeSettingsTab
          base={base}
          grants={currentDetail.grants}
          canDelete={canDelete}
          canManage={canManage}
          grantWorkspace={grantWorkspace}
          grantPending={grant.isPending}
          grantError={grant.error}
          onChangeGrantWorkspace={setGrantWorkspace}
          onSubmitGrant={() => grant.mutate()}
          onOpenArchive={() => setArchiveOpen(true)}
          onSelectRevoke={setRevokeID}
        />
      </Tabs>
      <KnowledgeBaseDialogs
        baseName={base.name}
        createTarget={createTarget}
        name={name}
        newContent={newContent}
        createPending={create.isPending}
        createError={create.error}
        onChangeName={setName}
        onChangeContent={setNewContent}
        onSubmitCreate={() => create.mutate()}
        onCloseCreate={() => setCreateTarget(null)}
        folderAction={folderAction}
        folderPending={folderMutation.isPending}
        folderError={folderMutation.error}
        onChangeFolderAction={setFolderAction}
        onSubmitFolderAction={() => folderMutation.mutate()}
        revokeID={revokeID}
        revokePending={revoke.isPending}
        revokeError={revoke.error}
        onCloseRevoke={() => setRevokeID(null)}
        onConfirmRevoke={() => revoke.mutate()}
        archiveOpen={archiveOpen}
        archivePending={archive.isPending}
        archiveError={archive.error}
        onCloseArchive={() => setArchiveOpen(false)}
        onConfirmArchive={() => archive.mutate()}
      />
      </PageColumn>
    </PageFrame>
  );
}
