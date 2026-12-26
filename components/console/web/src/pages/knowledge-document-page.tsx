import { ResourceAudit } from "../components/resource-audit";
import { renderChatFeedback, type ChatFeedback } from "../lib/i18n/chat-feedback";
import { knowledgeListKeys, useListReturn } from "../lib/list-navigation";
import { useI18n } from "../components/use-i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { adaptivePollInterval } from "../lib/query-feedback";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ChevronRight, Clock3, Eye, Pencil, RotateCcw } from "lucide-react";
import { PageBackLink, PageColumn, PageFormField, PageFrame, PageHeader } from "../components/product/page";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { Dialog } from "../components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { SelectControl } from "../components/ui/select";
import { Table, TableHeader, TableHead, TableRow, TableBody, TableCell, TableActions, TableActionButton } from "../components/ui/table";
import { KnowledgeDocumentSyncStatus } from "../components/knowledge-document-status";
import { KnowledgeError, KnowledgeLoading } from "../components/knowledge-workspace-controls";
import { knowledgeBaseHref, knowledgeDate, knowledgeError, knowledgeFolderPath, knowledgeRetrievalHref, knowledgeSourceLabel } from "../lib/knowledge-navigation";
import { useCurrentIdentity } from "../lib/auth-api";
import { useWorkspaceActorResolver } from "../lib/workflow-resource-display";
import type { KnowledgeDocumentDetail } from "../lib/types";
import * as api from "../lib/http-api";

const MarkdownEditor = lazy(() =>
  import("../components/knowledge-markdown-editor").then((module) => ({
    default: module.KnowledgeMarkdownEditor,
  })),
);
const Markdown = lazy(() =>
  import("../components/knowledge-rich-markdown").then((module) => ({
    default: module.KnowledgeRichMarkdown,
  })),
);
const Source = lazy(() =>
  import("../components/knowledge-monaco-preview").then((module) => ({
    default: module.KnowledgeMonacoPreview,
  })),
);
type Draft = Pick<
  KnowledgeDocumentDetail,
  "title" | "content" | "contentType" | "revision"
>;

export function KnowledgeDocumentPage() {
  const {
    workspaceId = "",
    knowledgeBaseId = "",
    documentId = "",
  } = useParams();
  // 路由身份改变即重置查看状态，未保存正文按文档缓存，避免跨文档串写。
  return (
    <DocumentWorkspace
      key={`${workspaceId}:${knowledgeBaseId}:${documentId}`}
      workspaceId={workspaceId}
      knowledgeBaseId={knowledgeBaseId}
      documentId={documentId}
    />
  );
}

function DocumentWorkspace({
  workspaceId,
  knowledgeBaseId,
  documentId,
}: {
  workspaceId: string;
  knowledgeBaseId: string;
  documentId: string;
}) {
  const { t } = useI18n();
  const [params, setParams] = useSearchParams();
  const identity = useCurrentIdentity();
  const resolveActor = useWorkspaceActorResolver(workspaceId, identity.data);
  const location = useLocation();
  const navigate = useNavigate();
  const client = useQueryClient();
  const baseURL = knowledgeBaseHref(workspaceId, knowledgeBaseId);
  const localKey = [
    "knowledge-unsaved-draft",
    workspaceId,
    knowledgeBaseId,
    documentId,
  ];
  const [workingDraft, setWorkingDraft] = useState<Draft | null>(
    () => client.getQueryData<Draft>(localKey) ?? null,
  );
  const [editing, setEditing] = useState(params.get("edit") === "1");
  const [tab, setTab] = useState("content");
  const [sourceMode, setSourceMode] = useState(false);
  const [confirmation, setConfirmation] = useState<
    "archive" | "discard" | "restore" | "move" | null
  >(null);
  const [restoreID, setRestoreID] = useState("");
  const [destination, setDestination] = useState("root");
  const [notice, setNotice] = useState<ChatFeedback>("");
  const title = useRef<HTMLSpanElement>(null);
  const doc = useQuery({
    queryKey: ["knowledge-document", knowledgeBaseId, documentId],
    queryFn: () => api.getKnowledgeDocument(knowledgeBaseId, documentId),
    retry: false,
    refetchInterval: adaptivePollInterval({ baseMs: 5_000, maxMs: 30_000, when: (query) => ["pending", "processing"].includes(query.state.data?.indexing?.status ?? "") }),
  });
  const base = useQuery({
    queryKey: ["knowledge-base", knowledgeBaseId],
    queryFn: () => api.getManagedKnowledgeBase(knowledgeBaseId),
    retry: false,
  });
  const current = doc.data;
  const hasLocalChanges = !!workingDraft && (!current || !sameDraft(workingDraft, current));
  const needsInitialSave = !!current && !current.currentRevisionId && !current.publishedRevisionId;
  const external = ["feishu", "lark", "slack", "github_wiki", "api"].includes(current?.sourceKind ?? "");
  const canManage = !!(
    current?.canManage &&
    base.data?.canManage &&
    base.data.knowledgeBase.status === "active"
  );
  const canDelete = current?.canDelete === true && base.data?.canDelete === true && base.data.knowledgeBase.status === "active";
  const canEdit =
    canManage &&
    !external &&
    (current?.contentType ?? "text/markdown").startsWith("text/");
  const revisionID =
    params.get("revisionId") || current?.currentRevisionId || current?.publishedRevisionId || "";
  const revision = useQuery({
    queryKey: [
      "knowledge-document-revision",
      knowledgeBaseId,
      documentId,
      revisionID,
    ],
    queryFn: () =>
      api.getKnowledgeDocumentRevision(knowledgeBaseId, documentId, revisionID),
    enabled: !!revisionID,
    retry: false,
  });
  const history = useQuery({
    queryKey: ["knowledge-document-history", knowledgeBaseId, documentId],
    queryFn: () =>
      api.listKnowledgeDocumentHistory(knowledgeBaseId, documentId),
    enabled: tab === "versions",
    retry: false,
  });
  const folders = useQuery({
    queryKey: ["knowledge-folders", knowledgeBaseId],
    queryFn: () => api.listKnowledgeFolders(knowledgeBaseId),
    enabled: confirmation === "move",
    retry: false,
  });
  const historical = !!(params.get("revisionId") && params.get("revisionId") !== (current?.currentRevisionId || current?.publishedRevisionId));
  const published = historical ? revision.data : undefined;
  const content = historical ? published?.content : current?.content;
  const shownTitle = historical ? published?.title : current?.title;
  const shownContentType = historical ? published?.contentType : current?.contentType;
  const shownDate = historical ? published?.createdAt : current?.updatedAt;
  const shownPath = historical ? published : current;
  useEffect(() => {
    title.current?.focus();
  }, [documentId, editing]);
  useEffect(() => {
    if (params.get("edit") !== "1" || !current || !canEdit) return;
    setWorkingDraft((value) => value ?? pickDraft(current));
    setEditing(true);
    const next = new URLSearchParams(params);
    next.delete("edit");
    setParams(next, { replace: true, state: location.state });
  }, [current, canEdit, params, setParams]);
  useEffect(() => {
    if (hasLocalChanges) client.setQueryData(localKey, workingDraft);
    else client.removeQueries({ queryKey: localKey, exact: true });
  }, [workingDraft, hasLocalChanges, client, workspaceId, knowledgeBaseId, documentId]);
  useEffect(() => {
    if (!hasLocalChanges) return;
    const prevent = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = "";
    };
    window.addEventListener("beforeunload", prevent);
    return () => window.removeEventListener("beforeunload", prevent);
  }, [hasLocalChanges]);
  const invalidate = () =>
    Promise.all([
      client.invalidateQueries({
        queryKey: ["knowledge-document", knowledgeBaseId, documentId],
      }),
      client.invalidateQueries({
        queryKey: ["knowledge-documents", knowledgeBaseId],
      }),
      client.invalidateQueries({
        queryKey: ["knowledge-document-history", knowledgeBaseId, documentId],
      }),
      client.invalidateQueries({
        queryKey: ["knowledge-document-revision", knowledgeBaseId, documentId],
      }),
      client.invalidateQueries({
        queryKey: ["knowledge-graph", knowledgeBaseId],
      }),
    ]);
  const save = useMutation({
    mutationFn: () => {
      if (!workingDraft || (!hasLocalChanges && !needsInitialSave) || !canEdit || !workingDraft.title.trim())
        throw new LocalizedError("knowledge.knowledgeDocumentPage.unableToSaveThisDocumentDraft");
      return api.saveKnowledgeDocument({
        knowledgeBaseId,
        documentId,
        title: workingDraft.title.trim(),
        content: workingDraft.content,
        contentType: workingDraft.contentType,
        expectedRevision: workingDraft.revision,
      });
    },
    onSuccess: async () => {
      setWorkingDraft(null);
      setEditing(false);
      setNotice({ render: (currentT) => currentT("knowledge.documentSavedIndexing") });
      await invalidate();
    },
    onError: (error) => {
      if (error instanceof api.HTTPClientError && error.status === 409) void doc.refetch();
    },
  });
  const retry = useMutation({
    mutationFn: () =>
      api.retryKnowledgeDocumentIndex({
        knowledgeBaseId,
        documentId,
        expectedRevisionId: current!.indexing!.revisionId,
      }),
    onSuccess: invalidate,
    onError: () => {
      void doc.refetch();
    },
  });
  const restore = useMutation({
    mutationFn: () =>
      api.restoreKnowledgeDocumentRevision({
        knowledgeBaseId,
        documentId,
        revisionId: restoreID,
        expectedRevision: current!.revision,
      }),
    onSuccess: async (saved) => {
      setConfirmation(null);
      client.setQueryData(["knowledge-document", knowledgeBaseId, documentId], saved);
      setWorkingDraft(null);
      setEditing(false);
      setTab("content");
      const next = new URLSearchParams(params);
      next.delete("revisionId");
      setParams(next, { replace: true, state: location.state });
      setNotice({ render: (currentT) => currentT("knowledge.documentRestoredIndexing") });
      await invalidate();
    },
  });
  const archive = useMutation({
    mutationFn: () =>
      api.archiveKnowledgeDocument({
        knowledgeBaseId,
        documentId,
        expectedRevision: current!.revision,
      }),
    onSuccess: async () => {
      setWorkingDraft(null);
      await invalidate();
      navigate(`${baseURL}?tab=documents`);
    },
  });
  const move = useMutation({
    mutationFn: () =>
      api.moveKnowledgeDocument({
        knowledgeBaseId,
        documentId,
        destinationFolderId: destination === "root" ? undefined : destination,
        expectedRevision: current!.revision,
      }),
    onSuccess: async () => {
      setConfirmation(null);
      await invalidate();
    },
  });
  const openFolder = (path: string) =>
    `${baseURL}?${new URLSearchParams({ tab: "documents", ...(path ? { folder: path } : {}) })}`;
  // 仅接收同库的页面返回地址，外部 URL 和其他资源均回到文档目录。
  const requestedReturn = params.get("returnTo");
  const legacyReturn = requestedReturn === baseURL || requestedReturn?.startsWith(`${baseURL}?`) ? requestedReturn.slice(baseURL.length) : "";
  const returnNavigation = useListReturn(baseURL, knowledgeListKeys, legacyReturn || openFolder(shownPath ? knowledgeFolderPath(shownPath) : "").slice(baseURL.length), "returnTo");
  const returnURL = returnNavigation.href;
  const returnTab = new URLSearchParams(returnURL.split("?")[1]).get("tab");
  const returnLabel = returnTab === "graph" ? t("knowledge.knowledgeDocumentPage.returnToKnowledgeGraph") : returnTab === "search" ? t("knowledge.knowledgeDocumentPage.returnToRetrievalTest") : returnTab === "documents" ? t("knowledge.knowledgeDocumentPage.returnToDocumentList") : t("knowledge.knowledgeDocumentPage.returnToKnowledgeBase");
  const pending =
    save.isPending ||
    archive.isPending ||
    restore.isPending ||
    move.isPending;
  const actionError =
    save.error ??
    retry.error ??
    restore.error ??
    archive.error ??
    move.error;
  if (doc.isPending || base.isPending)
    return <PageFrame><PageColumn variant="settings"><KnowledgeLoading label={t("knowledge.knowledgeDocumentPage.loadingDocument")} /></PageColumn></PageFrame>;
  if (!current || !base.data || accessWasRevoked(doc.error) || accessWasRevoked(base.error))
    return (
      <PageFrame>
        <PageColumn variant="settings">
        <KnowledgeError
          title={t("knowledge.knowledgeDocumentPage.unableToReadDocument")}
          detail={knowledgeError(doc.error ?? base.error, t)}
        />
        </PageColumn>
      </PageFrame>
    );
  const path = (shownPath ? knowledgeFolderPath(shownPath) : "").split("/").filter(Boolean);
  const editVisible = editing && canEdit;
  return (
    <PageFrame
      variant={editVisible ? "workbench" : "catalog"}
      className={editVisible ? "overflow-hidden" : "flex min-h-full flex-col"}
    >
      <PageColumn variant="settings" className="flex min-h-0 flex-1 flex-col">
      <PageHeader
        breadcrumb={
          <div className="flex min-w-0 items-center gap-3">
            <PageBackLink to={returnURL}>{returnLabel}</PageBackLink>
            <nav
              aria-label={t("knowledge.knowledgeDocumentPage.documentPath")}
              tabIndex={0}
              className="min-w-0 flex-1 overflow-x-auto border-l border-border pl-3"
            >
              <ol className="flex w-max items-center gap-1 whitespace-nowrap">
                <li>
                  <Link className="hover:underline" to={`/w/${workspaceId}/knowledge`}>
                    {t("knowledge.knowledgeDocumentPage.knowledge")}</Link>
                </li>
                <li className="flex items-center gap-1">
                  <ChevronRight size={12} />
                  <Link className="hover:underline" to={baseURL}>{base.data.knowledgeBase.name}</Link>
                </li>
                <li className="flex items-center gap-1">
                  <ChevronRight size={12} />
                  <Link className="hover:underline" to={openFolder("")}>{t("knowledge.knowledgeDocumentPage.rootDirectory")}</Link>
                </li>
                {path.map((part, i) => (
                  <li className="flex items-center gap-1" key={i}>
                    <ChevronRight size={12} />
                    <Link className="hover:underline" to={openFolder(path.slice(0, i + 1).join("/"))}>
                      {part}
                    </Link>
                  </li>
                ))}
              </ol>
            </nav>
          </div>
        }
        title={
          <span ref={title} tabIndex={-1} className="min-w-0 break-words outline-none">
            {editVisible
              ? t("knowledge.knowledgeDocumentPage.editDocument")
              : shownTitle ?? (revision.isError ? t("knowledge.knowledgeDocumentPage.releaseVersionIsNotReadable") : t("knowledge.knowledgeDocumentPage.loadingReleaseVersion"))}
          </span>
        }
        meta={
          <>
            <span>{knowledgeSourceLabel(current, t)}</span>
            <span>
              {shownContentType === "text/markdown"
                ? "Markdown"
                : shownContentType || t("knowledge.knowledgeDocumentPage.document")}
            </span>
            {shownDate && (
              <span className="inline-flex items-center gap-1">
                <Clock3 size={12} />
                {knowledgeDate(shownDate, t)}
              </span>
            )}
            <span>
              {historical ? t("knowledge.knowledgeDocumentPage.historicalVersion") : needsInitialSave ? t("knowledge.syncUnpublished") : t("knowledge.currentVersion")}
            </span>
          </>
        }
        actions={!editVisible && canManage && (
          <>
            {canEdit && (
              <Button
                onClick={() => {
                  setWorkingDraft((value) => value ?? pickDraft(current));
                  setEditing(true);
                  save.reset();
                  setNotice("");
                }}
              >
                <Pencil size={14} />
                {hasLocalChanges ? t("knowledge.continueUnsavedEdit") : t("knowledge.knowledgeDocumentPage.editDocument")}
              </Button>
            )}
          </>
        )}
      />
      {notice && (
        <p role="status" className="mt-3 shrink-0 text-xs">
          {renderChatFeedback(t, notice)}
        </p>
      )}
      {actionError && (
        <p
          role="alert"
          className="mt-3 shrink-0 break-words text-xs text-destructive"
        >
          {actionError instanceof api.HTTPClientError && actionError.status === 409 ? t("knowledge.documentConflict") : t("knowledge.knowledgeDocumentPage.modificationsAreReservedPleaseConfirmTheLatest", { value1: knowledgeError(actionError, t) })}</p>
      )}
      {editVisible && workingDraft ? (
        <section
          aria-label={t("knowledge.documentEditor")}
          className="mt-5 flex min-h-0 flex-1 flex-col border-t border-border pt-3"
        >
          <div className="mb-3 flex shrink-0 flex-wrap items-center justify-between gap-3">
            <p className="text-xs leading-6 text-muted-foreground">
              {hasLocalChanges ? t("knowledge.unsavedEdit") : t("knowledge.savedContent")}</p>
            <div className="flex gap-2">
              <Button
                variant="ghost"
                disabled={pending}
                onClick={() => setEditing(false)}
              >
                {t("knowledge.knowledgeDocumentPage.returnToLoading")}</Button>
              <Button
                disabled={pending || (!hasLocalChanges && !needsInitialSave) || !workingDraft.title.trim()}
                onClick={() => save.mutate()}
              >
                {save.isPending ? t("knowledge.knowledgeDocumentPage.saving") : t("knowledge.saveDocument")}
              </Button>
            </div>
          </div>
          <label className="grid shrink-0 items-center text-xs font-medium grid-cols-[auto_minmax(0,1fr)] gap-4">
            {t("knowledge.knowledgeDocumentPage.documentTitle")}<Input
              aria-label={t("knowledge.knowledgeDocumentPage.documentTitle")}
              value={workingDraft.title}
              disabled={pending}
              onChange={(e) => setWorkingDraft({ ...workingDraft, title: e.target.value })}
            />
          </label>
          <Suspense
            fallback={<KnowledgeLoading label={t("knowledge.knowledgeDocumentPage.loadingMarkdownEditor")} />}
          >
            <MarkdownEditor
              value={workingDraft.content}
              disabled={pending}
              onChange={(content) => setWorkingDraft({ ...workingDraft, content })}
              onSave={() => {
                if (workingDraft.title.trim() && (hasLocalChanges || needsInitialSave) && !pending) save.mutate();
              }}
            />
          </Suspense>
        </section>
      ) : (
        <>
          {hasLocalChanges && canEdit && (
            <div className="mt-4 flex flex-wrap items-center justify-between gap-2 border-y border-border py-3 text-xs">
              <span>{t("knowledge.knowledgeDocumentPage.thereAreUnsavedModificationsAndTheCurrent")}</span>
              <Button
                variant="ghost"
                size="sm"
                onClick={() => setConfirmation("discard")}
              >
                {t("knowledge.knowledgeDocumentPage.discardLocalModifications")}</Button>
            </div>
          )}
          {historical && (
            <div className="mt-4 flex flex-wrap items-center gap-2 bg-muted px-3 py-2 text-xs">
              <span>{t("knowledge.knowledgeDocumentPage.loadingReferenceVersion", { value1: String(revisionID) })}</span>
              <Button
                variant="link"
                size="sm"
                onClick={() => {
                  const next = new URLSearchParams(params);
                  next.delete("revisionId");
                  setParams(next, { replace: true, state: location.state });
                }}
              >
                {t("knowledge.knowledgeDocumentPage.viewCurrentReleases")}</Button>
            </div>
          )}
          <div className="mt-5">
            <KnowledgeDocumentSyncStatus
              document={{ ...current, canManage: canManage && !external }}
              refreshing={doc.isFetching}
              unavailable={doc.isRefetchError}
              retrying={retry.isPending}
              onRefresh={() => {
                void doc.refetch();
              }}
              onRetryIndex={() => retry.mutate()}
            />
          </div>
          <Tabs value={tab} onValueChange={setTab} className="mt-4 min-w-0">
            <div className="overflow-x-auto border-b border-border">
              <TabsList
                variant="underline"
                aria-label={t("knowledge.knowledgeDocumentPage.documentDetails")}
                className="min-w-max"
              >
                <TabsTrigger variant="underline" value="content">
                  {t("knowledge.knowledgeDocumentPage.text")}</TabsTrigger>
                <TabsTrigger variant="underline" value="chunks">
                  {t("knowledge.knowledgeDocumentPage.retrieveFragments")}</TabsTrigger>
                <TabsTrigger variant="underline" value="versions">
                  {t("knowledge.knowledgeDocumentPage.versionRecord")}</TabsTrigger>
                <TabsTrigger variant="underline" value="source">
                  {t("knowledge.knowledgeDocumentPage.sourcesAndProperties")}</TabsTrigger>
              </TabsList>
            </div>
            <TabsContent value="content">
                <div className="flex justify-end py-3">
                  {(shownContentType ?? "text/markdown").startsWith(
                    "text/",
                  ) && (
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => setSourceMode((value) => !value)}
                    >
                      {sourceMode ? t("knowledge.knowledgeDocumentPage.readTheDocumentation") : t("knowledge.knowledgeDocumentPage.viewMarkdownSourceCode")}
                    </Button>
                  )}
                </div>
                {historical && revision.isPending ? (
                  <KnowledgeLoading label={t("knowledge.knowledgeDocumentPage.loadingReleaseVersion")} />
                ) : historical && revision.isError ? (
                  <KnowledgeError
                    title={t("knowledge.knowledgeDocumentPage.unableToReadReferenceVersion")}
                    detail={knowledgeError(revision.error, t)}
                  />
                ) : (
                  <Suspense
                    fallback={<KnowledgeLoading label={t("knowledge.knowledgeDocumentPage.loadingText")} />}
                  >
                    {!(shownContentType ?? "text/markdown").startsWith(
                      "text/",
                    ) ? (
                      <DocumentAttachment
                        knowledgeBaseId={knowledgeBaseId}
                        documentId={documentId}
                        revisionId={revisionID}
                        title={shownTitle ?? t("knowledge.knowledgeDocumentPage.document")}
                        contentType={shownContentType}
                        canDownload={current.canDownloadRawFile === true}
                      />
                    ) : sourceMode ? (
                      <div className="h-[65dvh] min-h-80">
                        <Source
                          path={`${documentId}:${revisionID}`}
                          value={content ?? ""}
                        />
                      </div>
                    ) : (
                      <div className="max-w-4xl pb-4">
                        <Markdown content={content ?? ""} />
                      </div>
                    )}
                  </Suspense>
                )}
              </TabsContent>
            <TabsContent value="chunks">
              <p className="py-6 text-sm leading-7 text-muted-foreground">
                {t("knowledge.knowledgeDocumentPage.enterAQuestionAndViewTheOriginal")}</p>
              <Button variant="outline" asChild>
                <Link to={knowledgeRetrievalHref(workspaceId, { knowledgeBaseId })}>{t("knowledge.knowledgeDocumentPage.enterRetrievalTest")}</Link>
              </Button>
            </TabsContent>
            <TabsContent value="versions">
              {history.isPending ? (
                <KnowledgeLoading label={t("knowledge.knowledgeDocumentPage.loadingVersionRecords")} />
              ) : history.isError ? (
                <KnowledgeError
                  title={t("knowledge.knowledgeDocumentPage.unableToReadVersionRecord")}
                  detail={knowledgeError(history.error, t)}
                />
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("knowledge.knowledgeDocumentPage.version")}</TableHead>
                      <TableHead>{t("knowledge.knowledgeDocumentPage.releaseStatus")}</TableHead>
                      <TableHead className="table-cell">
                        {t("knowledge.knowledgeDocumentPage.time")}</TableHead>
                      <TableHead className="text-right">{t("knowledge.knowledgeDocumentPage.operation")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {history.data?.map((item) => (
                      <TableRow key={item.id}>
                        <TableCell>
                          v{item.revisionNumber}
                          {item.id === (current.currentRevisionId || current.publishedRevisionId)
                            ? t("knowledge.knowledgeDocumentPage.currentReleases")
                            : ""}
                        </TableCell>
                        <TableCell className="text-xs">{item.status}</TableCell>
                        <TableCell className="text-xs table-cell">
                          {knowledgeDate(item.createdAt, t)}
                        </TableCell>
                        <TableCell className="text-right">
                          <TableActions>
                            <TableActionButton
                              onClick={() => {
                                const next = new URLSearchParams(params);
                                next.set("revisionId", item.id);
                                setParams(next, { state: location.state });
                                setTab("content");
                              }}
                            >
                              <Eye aria-hidden="true" />
                              {t("knowledge.knowledgeDocumentPage.readV", { value1: String(item.revisionNumber) })}
                            </TableActionButton>
                            {canEdit && (
                              <TableActionButton
                                disabled={pending || hasLocalChanges}
                                onClick={() => {
                                  setRestoreID(item.id);
                                  restore.reset();
                                  setConfirmation("restore");
                                }}
                              >
                                <RotateCcw aria-hidden="true" />
                                {t("knowledge.restoreVersion")}
                              </TableActionButton>
                            )}
                          </TableActions>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
              {history.isSuccess && !history.data.length && (
                <p className="py-8 text-xs text-muted-foreground">
                  {t("knowledge.knowledgeDocumentPage.thereIsNoReleasedVersionYet")}</p>
              )}
            </TabsContent>
            <TabsContent value="source">
              <section className="py-6">
                <h2 className="text-sm font-semibold">{t("knowledge.knowledgeDocumentPage.sourceAndMaintenance")}</h2>
                <dl className="mt-5 grid max-w-4xl grid-cols-[6rem_minmax(0,1fr)] gap-4 text-xs">
                  <dt>{t("knowledge.knowledgeDocumentPage.source")}</dt>
                  <dd>{knowledgeSourceLabel(current, t)}</dd>
                  <dt>{t("knowledge.knowledgeDocumentPage.documentID")}</dt>
                  <dd className="break-all">{current.id}</dd>
                  <dt>{t("knowledge.knowledgeDocumentPage.directory")}</dt>
                  <dd className="break-words">
                    {knowledgeFolderPath(current) || t("knowledge.knowledgeDocumentPage.rootDirectory")}
                  </dd>
                  <dt>{t("knowledge.knowledgeDocumentPage.releaseVersion")}</dt>
                  <dd className="break-all">
                    {current.currentRevisionId || current.publishedRevisionId || t("knowledge.noVersion")}
                  </dd>
                  <dt>{t("knowledge.knowledgeDocumentPage.maintenanceMethod")}</dt>
                  <dd className="leading-6">
                    {external
                      ? t("knowledge.knowledgeDocumentPage.theContentIsMaintainedByTheSource")
                      : current.sourceKind === "upload" && !canEdit
                        ? t("knowledge.knowledgeDocumentPage.thisFileIsMaintainedViaUploadNew")
                        : canEdit
                          ? t("knowledge.editAndSavePublishes")
                          : t("knowledge.knowledgeDocumentPage.currentAccessCanOnlyReadAuthorizedContent")}
                  </dd>
                </dl>
                <ResourceAudit hideUpdatedAt createdBy={resolveActor(current.createdBy)} createdAt={current.createdAt} updatedBy={resolveActor(current.updatedBy)} />
                {current.sourceKind === undefined ||
                current.sourceKind === "unknown" ? (
                  <p className="mt-5 text-xs text-muted-foreground">
                    {t("knowledge.knowledgeDocumentPage.theSourceOfHistoricalDocumentsIsNot")}</p>
                ) : null}
                {canManage && !external && (
                  <div className="mt-6 flex gap-2">
                    <Button
                      variant="outline"
                      disabled={pending || hasLocalChanges}
                      onClick={() => {
                        setDestination("root");
                        move.reset();
                        setConfirmation("move");
                      }}
                    >
                      {t("knowledge.knowledgeDocumentPage.moveDocuments")}</Button>
                    {canDelete && <Button
                      variant="outline"
                      disabled={pending}
                      onClick={() => {
                        archive.reset();
                        setConfirmation("archive");
                      }}
                    >
                      {t("knowledge.knowledgeDocumentPage.archiveDocuments")}</Button>}
                  </div>
                )}
              </section>
            </TabsContent>
          </Tabs>
        </>
      )}
      <Dialog
        open={confirmation !== null}
        tone={confirmation === "archive" || confirmation === "discard" ? "danger" : "default"}
        title={
          confirmation === "archive"
              ? t("knowledge.knowledgeDocumentPage.archiveDocuments")
              : confirmation === "restore"
                ? t("knowledge.restoreVersion")
                : confirmation === "move"
                  ? t("knowledge.knowledgeDocumentPage.moveDocuments")
                  : t("knowledge.knowledgeDocumentPage.discardLocalModifications")
        }
        busy={pending}
        closeDisabled={pending}
        onClose={() => setConfirmation(null)}
        footer={
          <>
            <Button
              variant="outline"
              data-dialog-cancel={confirmation === "archive" || confirmation === "discard" ? "" : undefined}
              disabled={pending}
              onClick={() => setConfirmation(null)}
            >
              {t("knowledge.knowledgeDocumentPage.cancel")}
            </Button>
            <Button
              variant={confirmation === "archive" || confirmation === "discard" ? "destructive" : "default"}
              disabled={
                pending ||
                (confirmation === "move" &&
                  (folders.isPending || folders.isError))
              }
              onClick={() => {
                if (confirmation === "archive") archive.mutate();
                else if (confirmation === "restore") restore.mutate();
                else if (confirmation === "move") move.mutate();
                else {
                  setWorkingDraft(null);
                  setEditing(false);
                  setConfirmation(null);
                }
              }}
            >
              {t("knowledge.knowledgeDocumentPage.confirm")}
            </Button>
          </>
        }
      >
        {confirmation === "move" ? (
          <PageFormField label={t("knowledge.knowledgeDocumentPage.targetDirectory")}>
            <SelectControl
              ariaLabel={t("knowledge.knowledgeDocumentPage.targetDirectory")}
              placeholder={t("knowledge.knowledgeDocumentPage.selectDirectory")}
              value={destination}
              onChange={setDestination}
              options={[
                { value: "root", label: t("knowledge.knowledgeDocumentPage.rootDirectory") },
                ...(folders.data ?? []).map((folder) => ({
                  value: folder.id,
                  label: folder.path,
                })),
              ]}
            />
            {folders.isError && (
              <p role="alert" className="text-xs text-destructive">{knowledgeError(folders.error, t)}</p>
            )}
          </PageFormField>
        ) : (
          <p className="text-sm leading-6 text-muted-foreground">
            {confirmation === "restore"
                ? t("knowledge.restoreVersionExplanation")
                : confirmation === "archive"
                  ? t("knowledge.knowledgeDocumentPage.afterArchivingTheDocumentWillNoLonger", { value1: current.title })
                  : t("knowledge.knowledgeDocumentPage.onlyUnsavedLocalModificationsAreDiscardedAnd")}
          </p>
        )}
        {actionError && (
          <p role="alert" className="mt-3 text-xs text-destructive">
            {knowledgeError(actionError, t)}
          </p>
        )}
      </Dialog>
      </PageColumn>
    </PageFrame>
  );
}

function pickDraft(doc: KnowledgeDocumentDetail): Draft {
  return {
    title: doc.title,
    content: doc.content,
    contentType: doc.contentType,
    revision: doc.revision,
  };
}
function sameDraft(draft: Draft, document: KnowledgeDocumentDetail) {
  return draft.title === document.title &&
    draft.content === document.content &&
    draft.contentType === document.contentType &&
    draft.revision === document.revision;
}
function DocumentAttachment({
  knowledgeBaseId,
  documentId,
  revisionId,
  title,
  contentType,
  canDownload,
}: {
  knowledgeBaseId: string;
  documentId: string;
  revisionId: string;
  title: string;
  contentType?: string;
  canDownload: boolean;
}) {
  const { t } = useI18n();
  if (!canDownload)
    return (
      <p className="py-4 text-xs text-muted-foreground">
        {t("knowledge.knowledgeDocumentPage.theCurrentPermissionsOnlyAllowLoadingThe")}</p>
    );
  const query = new URLSearchParams({
    knowledgeBaseId,
    documentId,
    ...(revisionId ? { revisionId } : {}),
  });
  const url = `/api/v1/knowledge-document/content?${query}`;
  return (
    <section className="py-4">
      <Button variant="outline" asChild>
        <a href={url} download>
          {t("knowledge.knowledgeDocumentPage.downloadOriginalFile")}</a>
      </Button>
      {contentType === "application/pdf" ? (
        <iframe
          className="mt-4 h-[65dvh] w-full border border-border"
          title={title}
          src={url}
        />
      ) : contentType && /^image\/(png|webp|jpeg)$/i.test(contentType) ? (
        <img
          className="mt-4 max-h-[65dvh] max-w-full object-contain"
          alt={title}
          src={url}
        />
      ) : (
        <p className="mt-4 text-xs text-muted-foreground">
          {t("knowledge.knowledgeDocumentPage.thisFileDoesNotSupportOnlinePreview")}</p>
      )}
    </section>
  );
}

// 网络刷新失败可保留已读取内容；权限变化或资源删除必须清屏。
function accessWasRevoked(error: unknown) {
  return error instanceof api.HTTPClientError && [401, 403, 404, 410].includes(error.status);
}
