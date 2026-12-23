import type { Translator } from "../lib/i18n";
import { useI18n } from "./use-i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { adaptivePollInterval } from "../lib/query-feedback";
import { cn } from "../lib/utils";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Code2, ExternalLink, FileCode2, FolderArchive, Maximize, Minimize, MonitorPlay, MoreHorizontal, Plus, RefreshCw, X } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { type FileReference, useSessionEditor } from "./session-editor-state";
import { SessionFilesPanel, type SessionFilesAccess } from "./session-files-panel";
import { useSettingsDraftNavigation } from "./settings-draft-navigation";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "./ui/dropdown-menu";
import { Input } from "./ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "./ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./ui/tabs";
import {
  projectIDEApi,
  type ProjectIDEAPI,
  type ProjectIDEClient,
  type ProjectIDEContext,
  type ProjectIDEPreview,
} from "../lib/project-ide-api";
import { previewFilePath, validatedPortPreviewURL } from "../lib/project-preview-url";
import type { ConversationFileScope } from "../lib/types";
import { BrowserPreviewPanel } from "./browser-preview-panel";
import { browserPreviewScope, type BrowserPreviewAPI, type BrowserPreviewEnvironment, type BrowserPreviewFile } from "../lib/browser-preview-api";

type WorkspaceTab = "code" | "ide" | "preview" | "materials" | "artifacts";
const vscodeBrand = "VS Code";
const codeScopes = new Set(["project", "repositories"]);
const projectDraftNavigationCopy = (t: Translator) => ({
  title: t("catalog.projectIdeWorkspace.makeSureYourCodeIsSavedBeforeLeaving"),
  description:
    t("catalog.projectIdeWorkspace.theEditorHasUnsavedChangesSaveThemBeforeLeaving"),
  leaveLabel: t("catalog.projectIdeWorkspace.leaveAnyway"),
});

export function ProjectIDEWorkspace({
  workspaceId,
  conversationId,
  projectId,
  initialScope,
  active,
  onReference,
  revealReference,
  revealChanges,
  onOpenEnvironment,
  api = projectIDEApi,
  filesAccess,
  readOnly = false,
  previewContent,
  editorUnavailableReason,
  embedded = false,
  materialsActions,
  layoutActions,
  onClose,
  browserEnvironment,
  browserApi,
}: {
  workspaceId: string;
  conversationId: string;
  projectId?: string;
  initialScope?: FileReference["scope"];
  active: boolean;
  onReference?: (reference: FileReference) => void;
  revealReference?: FileReference & { nonce: number };
  /** 新 nonce 打开代码变更；代码来源须由 initialScope 固定为 repositories。 */
  revealChanges?: number;
  onOpenEnvironment?: () => void;
  api?: ProjectIDEAPI;
  filesAccess?: SessionFilesAccess;
  readOnly?: boolean;
  previewContent?: ReactNode;
  editorUnavailableReason?: string;
  embedded?: boolean;
  materialsActions?: ReactNode;
  layoutActions?: ReactNode;
  onClose?: () => void;
  browserEnvironment?: BrowserPreviewEnvironment;
  browserApi?: BrowserPreviewAPI;
}) { const { t, formatError } = useI18n();
  const unavailableReason = editorUnavailableReason || (readOnly ? t("chat.sessionFilesPanel.readOnlyPreview") : undefined);
  const editorDisabled = Boolean(unavailableReason);
  const editorDisabledRef = useRef(editorDisabled);
  editorDisabledRef.current = editorDisabled;
  const context = useMemo<ProjectIDEContext>(
    () => ({ workspaceId, conversationId }),
    [conversationId, workspaceId],
  );
  const queryClient = useQueryClient();
  const pageVisible = usePageVisible();
  const draftState = useSessionEditor(workspaceId, conversationId);
  const [tab, setTab] = useState<WorkspaceTab>(() => {
    if (
      revealReference?.workspaceId === workspaceId &&
      revealReference.conversationId === conversationId
    ) {
      if (revealReference.scope === "inputs") return "materials";
      if (revealReference.scope === "artifacts") return "artifacts";
    }
    if (initialScope === "inputs") return "materials";
    if (initialScope === "artifacts") return "artifacts";
    return "code";
  });
  useEffect(() => {
    if (embedded && editorDisabled && tab === "ide") setTab("code");
  }, [embedded, editorDisabled, tab]);
  const [editor, setEditor] = useState<ProjectIDEClient>();
  const [externalEditors, setExternalEditors] = useState<
    Array<{ client: ProjectIDEClient; window: Window }>
  >([]);
  const externalCursors = useRef(new Map<string, number>());
  const lastEventRef = useRef(0);
  const onReferenceRef = useRef(onReference);
  onReferenceRef.current = onReference;
  const seenReference = useRef<number | undefined>(undefined);
  const [commandError, setCommandError] = useState<unknown>("");
  const [infoOpen, setInfoOpen] = useState(false);
  const [openingExternal, setOpeningExternal] = useState(false);
  const externalOpening = useRef(false);
  const [confirmLegacy, setConfirmLegacy] = useState(false);
  const [previewPort, setPreviewPort] = useState("");
  const [filePreview, setFilePreview] = useState<{ path: string; url: string }>();
  const [browserFile, setBrowserFile] = useState<BrowserPreviewFile>();
  const browserFileNonce = useRef(0);
  const remoteBrowser = Boolean(browserEnvironment && !readOnly);
  const [selectedPreviewId, setSelectedPreviewId] = useState("");
  const rootRef = useRef<HTMLElement>(null);
  const workspaceActionsRef = useRef<HTMLButtonElement>(null);
  const [fullscreen, setFullscreen] = useState(false);
  const codeDraftDirty = draftState.documents.some(
    (document) => document.text !== document.base || document.saving,
  );
  const codeReference =
    revealReference?.workspaceId === workspaceId &&
    revealReference.conversationId === conversationId &&
    codeScopes.has(revealReference.scope)
      ? revealReference
      : undefined;
  const codeScope =
    codeReference?.scope ??
    (initialScope === "project" || initialScope === "repositories"
      ? initialScope
      : projectId
        ? "project"
        : "repositories");
  const status = useQuery({
    queryKey: ["project-ide-status", workspaceId, conversationId],
    queryFn: () => api.status(context),
    enabled: active && pageVisible,
    retry: false,
    staleTime: 10_000,
  });
  const previews = useQuery({
    queryKey: ["project-ide-previews", workspaceId, conversationId],
    queryFn: () => api.listPreviews(context),
    enabled: active && pageVisible && tab === "preview" && previewContent === undefined && !remoteBrowser,
    retry: false,
  });
  const events = useQuery({
    queryKey: [
      "project-ide-events",
      workspaceId,
      conversationId,
      editor?.clientId,
    ],
    queryFn: () =>
      api.events(context, editor!.clientId, lastEventRef.current),
    // iframe 隐藏后仍保留编辑缓冲区，保存状态不能随面板切换停止同步。
    enabled: pageVisible && Boolean(editor),
    refetchInterval: adaptivePollInterval({ baseMs: 3_000, maxMs: 30_000, when: () => pageVisible && Boolean(editor) }),
    retry: false,
  });
  // 只保护本次离开会关闭的编辑视图；独立窗口继续存在，不阻止主会话导航。
  // 查询失败时保留最后一次 dirty，尚未上报则不把“已连接编辑器”当作未保存。
  useSettingsDraftNavigation(
    codeDraftDirty || events.data?.dirty === true,
    false,
    projectDraftNavigationCopy(t),
  );
  const openEditor = useMutation({
    mutationFn: () => api.open(context),
    retry: false,
    onSuccess: (next) => {
      setEditor(next);
      void queryClient.invalidateQueries({
        queryKey: ["project-ide-status", workspaceId, conversationId],
      });
    },
  });
  const connectEditor = useCallback(() => {
    if (!editorDisabledRef.current) openEditor.mutate();
  }, [openEditor.mutate]);
  const registerPreview = useMutation({
    mutationFn: (port: number) => api.registerPreview(context, port),
    onSuccess: (preview) => {
      setPreviewPort("");
      setSelectedPreviewId(preview.id);
      void queryClient.invalidateQueries({
        queryKey: ["project-ide-previews", workspaceId, conversationId],
      });
    },
  });
  const revokePreview = useMutation({
    mutationFn: (id: string) => api.revokePreview(context, id),
    onSuccess: (_, id) => {
      if (selectedPreviewId === id) setSelectedPreviewId("");
      void queryClient.invalidateQueries({
        queryKey: ["project-ide-previews", workspaceId, conversationId],
      });
    },
  });
  const startEditor = useCallback(() => {
    if (editorDisabledRef.current) return;
    if (codeDraftDirty) setConfirmLegacy(true);
    else connectEditor();
  }, [codeDraftDirty, connectEditor]);
  const openNewEditor = useCallback(async () => {
    if (editorDisabledRef.current || externalOpening.current) return;
    externalOpening.current = true;
    setOpeningExternal(true);
    setCommandError("");
    const popup = window.open("about:blank", "_blank");
    try {
      if (!popup) throw new LocalizedError("catalog.projectIdeWorkspace.theBrowserBlockedTheNewWindow");
      if (externalEditors.length >= 3)
        throw new LocalizedError("catalog.projectIdeWorkspace.youCanKeepUpToThreeExternalEditorWindows");
      const next = await api.open(context);
      if (editorDisabledRef.current) { popup.close(); return; }
      popup.opener = null;
      popup.location.assign(next.launchPath);
      setExternalEditors((current) => {
        externalCursors.current.set(next.clientId, 0);
        return [...current, { client: next, window: popup }];
      });
    } catch (error) {
      popup?.close();
      setCommandError(
        error,
      );
    } finally {
      externalOpening.current = false;
      setOpeningExternal(false);
    }
  }, [api, context, externalEditors.length]);

  useEffect(() => {
    if (!events.data) return;
    const fresh = events.data.events.filter(
      (event) => event.id > lastEventRef.current && event.type === "selection",
    );
    if (!fresh.length) return;
    for (const event of fresh) {
      lastEventRef.current = Math.max(lastEventRef.current, event.id);
      onReferenceRef.current?.({
        workspaceId,
        conversationId,
        scope: event.scope ?? "project",
        path: event.path,
        startLine: event.startLine,
        endLine: event.endLine,
        content: event.content,
        unsaved: event.unsaved,
      });
    }
  }, [conversationId, events.data, workspaceId]);
  useEffect(() => {
    if (!active || !pageVisible || !externalEditors.length) return;
    let disposed = false;
    const poll = async () => {
      if (disposed || document.hidden) return;
      const live = externalEditors.filter((item) => !item.window.closed);
      if (live.length !== externalEditors.length) setExternalEditors(live);
      const settled = await Promise.allSettled(
        live.map(async ({ client }) => ({
          client,
          result: await api.events(
            context,
            client.clientId,
            externalCursors.current.get(client.clientId) ?? 0,
          ),
        })),
      );
      if (disposed) return;
      for (const item of settled) {
        if (item.status === "rejected") {
          setCommandError(
            item.reason,
          );
          continue;
        }
        const { client, result } = item.value;
        const cursor = externalCursors.current.get(client.clientId) ?? 0;
        for (const event of result.events.filter(
          (event) => event.id > cursor && event.type === "selection",
        ))
          onReferenceRef.current?.({
            workspaceId,
            conversationId,
            scope: event.scope ?? "project",
            path: event.path,
            startLine: event.startLine,
            endLine: event.endLine,
            content: event.content,
            unsaved: event.unsaved,
          });
        externalCursors.current.set(
          client.clientId,
          Math.max(cursor, ...result.events.map((event) => event.id)),
        );
      }
    };
    void poll();
    const timer = window.setInterval(() => void poll(), 3_000);
    return () => {
      disposed = true;
      window.clearInterval(timer);
    };
  }, [active, api, conversationId, externalEditors, pageVisible, workspaceId]);
  useEffect(() => {
    if (
      !revealReference ||
      revealReference.workspaceId !== workspaceId ||
      revealReference.conversationId !== conversationId ||
      seenReference.current === revealReference.nonce
    )
      return;
    seenReference.current = revealReference.nonce;
    if (revealReference.scope === "inputs") {
      setTab("materials");
      return;
    }
    if (revealReference.scope === "artifacts") {
      setTab("artifacts");
      return;
    }
    if (codeScopes.has(revealReference.scope)) setTab("code");
  }, [conversationId, revealReference, workspaceId]);
  useEffect(() => {
    if (revealChanges !== undefined) setTab("code");
  }, [revealChanges]);
  useEffect(() => {
    const update = () =>
      setFullscreen(document.fullscreenElement === rootRef.current);
    document.addEventListener("fullscreenchange", update);
    return () => document.removeEventListener("fullscreenchange", update);
  }, []);
  useEffect(() => {
    if (!selectedPreviewId && previews.data?.[0])
      setSelectedPreviewId(previews.data[0].id);
  }, [previews.data, selectedPreviewId]);
  const projectLabel = useMemo(
    () =>
      status.data?.rootPath?.split("/").filter(Boolean).at(-1) ?? t("catalog.projectIdeWorkspace.projectWorkspace"),
    [status.data?.rootPath, t],
  );
  const selectedPreview = previews.data?.find(
    (preview) => preview.id === selectedPreviewId,
  );
  const previewReady = status.data?.previewAvailable === true;
  const previewFile = (scope: ConversationFileScope, path: string) => {
    if (browserEnvironment && remoteBrowser) {
      setBrowserFile({ environmentScope: browserPreviewScope(browserEnvironment), workspaceId, conversationId, scope, path, nonce: ++browserFileNonce.current });
      setTab("preview");
      return;
    }
    const url = previewFilePath(context, scope, path);
    if (!url) return;
    setFilePreview({ path, url });
    setTab("preview");
  };
  const toggleFullscreen = async () => {
    try {
      if (document.fullscreenElement === rootRef.current)
        await document.exitFullscreen();
      else await rootRef.current?.requestFullscreen();
    } catch {
      /* 保留当前视图。 */
    }
  };
  const openPreviewWindow = async (preview: ProjectIDEPreview) => {
    const popup = window.open("about:blank", "_blank");
    try {
      const ticket = await api.registerPreview(context, preview.port);
      const url = validatedPortPreviewURL(ticket, context, window.location.origin);
      if (!url) throw new LocalizedError("catalog.projectIdeWorkspace.thePreviewUrlDoesNotMatchThisSessionS");
      if (!popup) throw new LocalizedError("catalog.projectIdeWorkspace.theBrowserBlockedTheNewWindow");
      popup.opener = null;
      popup.location.assign(url);
    } catch (error) {
      popup?.close();
      setCommandError(
        error,
      );
    }
  };
  return (
    <section
      ref={rootRef}
      className="flex h-full min-h-0 min-w-0 flex-col bg-background"
      aria-label={t("catalog.projectIdeWorkspace.projectWorkspace")}
    >
      {!embedded && <header className="flex min-h-12 shrink-0 items-center justify-between gap-2 border-b border-border px-3">
        <div className="min-w-0">
          <p className="truncate text-sm font-semibold">{projectLabel}</p>
          <p className="truncate text-2xs text-muted-foreground">
            {status.data?.rootPath ?? t("catalog.projectIdeWorkspace.projectFilesAndResults")}
          </p>
        </div>
        <div className="flex shrink-0 gap-1">
          <Button
            type="button"
            size="icon"
            variant="ghost"
            aria-label={t("catalog.projectIdeWorkspace.refreshProjectStatus")}
            onClick={() => void status.refetch()}
          >
            <RefreshCw size={15} />
          </Button>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            aria-label={fullscreen ? t("catalog.projectIdeWorkspace.exitProjectFullScreen") : t("catalog.projectIdeWorkspace.projectFullScreen")}
            onClick={() => void toggleFullscreen()}
          >
            {fullscreen ? <Minimize size={15} /> : <Maximize size={15} />}
          </Button>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            aria-label={t("catalog.projectIdeWorkspace.openEditorInANewWindow")}
            disabled={editorDisabled}
            title={unavailableReason}
            onClick={() => void openNewEditor()}
          >
            <ExternalLink size={15} />
          </Button>
        </div>
      </header>}
      {!status.isPending && status.isError && (
        <div className="flex shrink-0 items-center justify-between gap-2 border-b border-destructive/30 bg-destructive-soft px-3 py-2">
          <p role="alert" className="text-xs text-destructive">{t("catalog.sentences.project_ide_workspace.unable1", { value0: formatError(status.error) })}</p>
          {onOpenEnvironment && (
            <Button size="sm" variant="ghost" onClick={onOpenEnvironment}>
              {t("catalog.projectIdeWorkspace.openDevelopmentEnvironment")}</Button>
          )}
        </div>
      )}
      {Boolean(commandError) && (
        <p role="alert" className="shrink-0 border-b border-destructive/30 bg-destructive-soft px-3 py-2 text-xs text-destructive">
          {formatError(commandError)}
        </p>
      )}
      {!embedded && unavailableReason && <p role="status" className="shrink-0 border-b border-border px-3 py-2 text-xs text-muted-foreground">{unavailableReason}</p>}
      <Tabs
        className="flex min-h-0 flex-1 flex-col"
        value={tab}
        onValueChange={(value) => setTab(value as WorkspaceTab)}
      >
        <div className={cn("@container/workspace-tabs flex min-w-0 shrink-0 items-center", embedded ? "h-12 gap-0.5 px-2" : "border-b border-border")} data-slot="workspace-content-header">
        <TabsList
          variant={embedded ? "workspace" : "underline"}
          className={cn("min-w-0 flex-1 overflow-x-auto", !embedded && "min-h-10 gap-3 px-3")}
          aria-label={t("catalog.projectIdeWorkspace.projectWorkspaceContent")}
        >
          <TabsTrigger value="code" variant={embedded ? "workspace" : "underline"}>
            {!embedded && <Code2 size={13} />}
            {t("catalog.projectIdeWorkspace.code")}</TabsTrigger>
          {!embedded && <TabsTrigger value="ide" variant="underline" disabled={editorDisabled} title={unavailableReason}>{vscodeBrand}</TabsTrigger>}
          <TabsTrigger value="preview" variant={embedded ? "workspace" : "underline"}>
            {!embedded && <MonitorPlay size={13} />}
            {remoteBrowser ? t("browserPreview.title") : t("catalog.projectIdeWorkspace.preview")}</TabsTrigger>
          <TabsTrigger value="materials" variant={embedded ? "workspace" : "underline"}>
            {!embedded && <FolderArchive size={13} />}
            {t("catalog.projectIdeWorkspace.context")}</TabsTrigger>
          <TabsTrigger value="artifacts" variant={embedded ? "workspace" : "underline"}>
            {!embedded && <FileCode2 size={13} />}
            {t("catalog.projectIdeWorkspace.artifacts")}</TabsTrigger>
        </TabsList>
        {embedded && <div className="ml-auto flex shrink-0 items-center gap-1">
          <span title={unavailableReason ?? t("catalog.projectIdeWorkspace.openWorkspaceInVSCode")}><Button type="button" size="xs" variant="outline" disabled={editorDisabled || openingExternal} aria-label={t("catalog.projectIdeWorkspace.openWorkspaceInVSCode")} onClick={() => void openNewEditor()}><svg aria-hidden="true" focusable="false" viewBox="0 0 24 24" className="size-3.5 shrink-0 fill-current"><path fillRule="evenodd" d="M17.583.125 7.69 9.229 3.62 6.15.333 7.771 4.29 12 .333 16.229l3.287 1.62 4.07-3.078 9.893 9.104L24 20.667V3.333L17.583.125Zm0 5.825v12.1L10.2 12l7.383-6.05Z" /></svg>{vscodeBrand}<ExternalLink aria-hidden="true" className="size-3" /></Button></span>
          {layoutActions}
          <DropdownMenu><DropdownMenuTrigger asChild><Button ref={workspaceActionsRef} type="button" size="xs" variant="ghost" aria-label={t("catalog.projectIdeWorkspace.workspaceActions")} title={t("catalog.projectIdeWorkspace.workspaceActions")}><MoreHorizontal className="size-4" /></Button></DropdownMenuTrigger><DropdownMenuContent align="end">
            <DropdownMenuItem onSelect={() => setInfoOpen(true)}><FolderArchive className="size-3.5" />{t("catalog.projectIdeWorkspace.workspaceInfo")}</DropdownMenuItem>
            <DropdownMenuItem onSelect={() => void status.refetch()}><RefreshCw className="size-3.5" />{t("catalog.projectIdeWorkspace.refreshProjectStatus")}</DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={() => void toggleFullscreen()}>{fullscreen ? <Minimize className="size-3.5" /> : <Maximize className="size-3.5" />}{t(fullscreen ? "catalog.projectIdeWorkspace.exitProjectFullScreen" : "catalog.projectIdeWorkspace.projectFullScreen")}</DropdownMenuItem>
          </DropdownMenuContent></DropdownMenu>
          {onClose && <Button type="button" size="xs" variant="ghost" aria-label={t("chat.workspaceChatPage.closeSessionDetails")} title={t("chat.workspaceChatPage.closeSessionDetails")} onClick={onClose}><X className="size-3.5" /></Button>}
        </div>}
        </div>
        <TabsContent
          forceMount
          hidden={tab !== "code"}
          value="code"
          className="min-h-0 min-w-0 flex-1 overflow-hidden [&[hidden]]:hidden"
        >
          <SessionFilesPanel
            active={active && tab === "code"}
            workspaceId={workspaceId}
            conversationId={conversationId}
            projectId={projectId}
            scope={codeScope}
            fixedScope
            access={filesAccess}
            readOnly={readOnly}
            embedded={embedded}
            onReference={onReference}
            onPreviewFile={previewFile}
            revealReference={codeReference}
            revealChanges={revealChanges}
            onOpenEnvironment={onOpenEnvironment}
          />
        </TabsContent>
        <TabsContent
          forceMount
          hidden={tab !== "ide"}
          value="ide"
          className="flex min-h-0 flex-1 flex-col overflow-hidden p-3 [&[hidden]]:hidden"
        >
          {editor && !editorDisabled ? (
            <div className="flex h-full min-h-112 flex-col gap-2">
              <div className="flex shrink-0 items-center justify-between gap-2 text-xs text-muted-foreground">
                <span>
                  {events.isError
                    ? t("catalog.projectIdeWorkspace.unableToSynchronizeTheEditorSSaveStatusCheck")
                    : !events.data
                      ? t("catalog.projectIdeWorkspace.synchronizingEditorStatus")
                      : events.data.connected === false
                        ? t("catalog.projectIdeWorkspace.theEditorConnectionWasInterrupted")
                        : events.data?.dirty
                          ? t("catalog.projectIdeWorkspace.thereAreUnsavedChanges")
                          : t("catalog.projectIdeWorkspace.theCurrentSelectionCanBeReferenced")}
                </span>
                <div className="flex gap-1">
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={!onReference}
                    onClick={() =>
                      void api
                        .command(context, {
                          clientId: editor.clientId,
                          type: "captureSelection",
                        })
                        .catch((error) =>
                          setCommandError(
                            error,
                          ),
                        )
                    }
                  >
                    {t("catalog.projectIdeWorkspace.referenceSelection")}</Button>
                  {codeDraftDirty && (
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() => setTab("code")}
                    >
                      {t("catalog.projectIdeWorkspace.continuePreviousDraft")}</Button>
                  )}
                </div>
              </div>
              {events.isError && (
                <p role="alert" className="text-xs text-destructive">{t("catalog.sentences.project_ide_workspace.unable2", { value0: formatError(events.error) })}</p>
              )}
              <iframe
                className="min-h-0 flex-1 rounded-xl border border-border bg-background"
                title={t("catalog.projectIdeWorkspace.projectEditor")}
                src={editor.launchPath}
              />
            </div>
          ) : (
            <div className="space-y-3 rounded-xl border border-border bg-surface-subtle p-4">
              <h3 className="text-sm font-semibold">{t("catalog.projectIdeWorkspace.editProjectCode")}</h3>
              {openEditor.isError && (
                <p className="text-xs leading-5 text-muted-foreground">
                  {t("catalog.projectIdeWorkspace.connectionFailedReconnectToContinueEditing")}
                </p>
              )}
              <Button
                type="button"
                onClick={startEditor}
                disabled={editorDisabled || openEditor.isPending}
                title={unavailableReason}
              >
                {openEditor.isPending
                  ? t("catalog.projectIdeWorkspace.connecting")
                  : openEditor.isError
                    ? t("catalog.projectIdeWorkspace.reconnect")
                    : codeDraftDirty
                      ? t("catalog.projectIdeWorkspace.reviewPreviousDraft")
                      : t("catalog.projectIdeWorkspace.connectEditor")}
              </Button>
              {draftState.documents.length > 0 && (
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={() => setTab("code")}
                >
                  {t("catalog.projectIdeWorkspace.continuePreviousCodeDraft")}</Button>
              )}
              {openEditor.error && (
                <p role="alert" className="text-xs text-destructive">
                  {formatError(openEditor.error)}
                </p>
              )}
            </div>
          )}
        </TabsContent>
        <TabsContent
          forceMount
          hidden={tab !== "preview"}
          value="preview"
          className={cn("flex min-h-0 flex-1 flex-col overflow-hidden [&[hidden]]:hidden", !remoteBrowser && "p-3")}
        >
          {remoteBrowser && browserEnvironment ? <BrowserPreviewPanel environment={browserEnvironment} workspaceId={workspaceId} conversationId={conversationId} active={active && tab === "preview"} file={browserFile} api={browserApi} /> : filePreview ? <FilePreviewPanel file={filePreview} onClose={() => setFilePreview(undefined)} /> : previewContent !== undefined ? previewContent : <PreviewPanel
            previews={previews.data ?? []}
            selected={selectedPreview}
            loading={previews.isLoading}
            enabled={previewReady}
            unavailableReason={status.data?.previewUnavailableReason}
            context={context}
            port={previewPort}
            busy={registerPreview.isPending || revokePreview.isPending}
            error={registerPreview.error ?? revokePreview.error ?? previews.error ?? status.error}
            onPortChange={setPreviewPort}
            onRegister={() => registerPreview.mutate(Number(previewPort))}
            onSelect={setSelectedPreviewId}
            onRevoke={(id) => revokePreview.mutate(id)}
            onOpenWindow={openPreviewWindow}
          />}
        </TabsContent>
        <TabsContent
          forceMount
          hidden={tab !== "materials"}
          value="materials"
          className="min-h-0 flex-1 overflow-hidden [&[hidden]]:hidden"
        >
          <SessionFilesPanel
            active={active && tab === "materials"}
            workspaceId={workspaceId}
            conversationId={conversationId}
            projectId={projectId}
            scope="inputs"
            fixedScope
            toolbarActions={materialsActions}
            access={filesAccess}
            readOnly={readOnly}
            embedded={embedded}
            onReference={onReference}
            onPreviewFile={previewFile}
            revealReference={
              revealReference?.scope === "inputs" ? revealReference : undefined
            }
          />
        </TabsContent>
        <TabsContent
          forceMount
          hidden={tab !== "artifacts"}
          value="artifacts"
          className="min-h-0 flex-1 overflow-hidden [&[hidden]]:hidden"
        >
          <SessionFilesPanel
            active={active && tab === "artifacts"}
            workspaceId={workspaceId}
            conversationId={conversationId}
            projectId={projectId}
            scope="artifacts"
            fixedScope
            access={filesAccess}
            readOnly={readOnly}
            embedded={embedded}
            onReference={onReference}
            onPreviewFile={previewFile}
            revealReference={
              revealReference?.scope === "artifacts"
                ? revealReference
                : undefined
            }
          />
        </TabsContent>
      </Tabs>
      {embedded && <Dialog layer="nested" fallbackFocusRef={workspaceActionsRef} open={infoOpen} title={t("catalog.projectIdeWorkspace.workspaceInfo")} onClose={() => setInfoOpen(false)}><dl className="space-y-4 text-xs"><div><dt className="mb-2 text-muted-foreground">{t("catalog.projectIdeWorkspace.projectWorkspace")}</dt><dd className="break-all">{projectLabel}</dd></div><div><dt className="mb-2 text-muted-foreground">{t("catalog.projectIdeWorkspace.workspacePath")}</dt><dd className="break-all font-mono leading-6">{status.data?.rootPath ?? t("catalog.projectIdeWorkspace.projectFilesAndResults")}</dd></div></dl></Dialog>}
      {confirmLegacy && !editorDisabled && (
        <Dialog
          layer={embedded ? "nested" : "default"}
          open
          title={t("catalog.projectIdeWorkspace.reviewThePreviousDraftFirst")}
          onClose={() => setConfirmLegacy(false)}
          footer={
            <>
              <Button variant="ghost" onClick={() => setConfirmLegacy(false)}>
                {t("catalog.projectIdeWorkspace.back")}</Button>
              <Button
                onClick={() => {
                  setConfirmLegacy(false);
                  connectEditor();
                }}
              >
                {t("catalog.projectIdeWorkspace.keepDraftAndOpenEditor")}</Button>
            </>
          }
        >
          <p className="text-sm text-muted-foreground">
            {t("catalog.projectIdeWorkspace.thePreviousDraftWillRemainAvailableUnderContinuePrevious")}
          </p>
        </Dialog>
      )}
    </section>
  );
}

function FilePreviewPanel({ file, onClose }: { file: { path: string; url: string }; onClose: () => void }) {
  const { t } = useI18n();
  const [reloadKey, setReloadKey] = useState(0);
  return <article className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl border border-border">
    <div className="flex shrink-0 items-center gap-2 p-3">
      <p className="min-w-0 flex-1 truncate text-sm font-semibold" title={file.path}>{file.path}</p>
      <Button type="button" size="icon" variant="ghost" aria-label={t("catalog.projectIdeWorkspace.refreshPreview")} onClick={() => setReloadKey((value) => value + 1)}><RefreshCw size={15} /></Button>
      <Button type="button" size="icon" variant="ghost" aria-label={t("catalog.projectIdeWorkspace.openPreviewInANewWindow")} onClick={() => window.open(file.url, "_blank", "noopener,noreferrer")}><ExternalLink size={15} /></Button>
      <Button type="button" size="icon" variant="ghost" aria-label={t("catalog.projectIdeWorkspace.closeFilePreview")} onClick={onClose}><X size={15} /></Button>
    </div>
    <iframe key={`${file.url}:${reloadKey}`} className="min-h-0 w-full flex-1 border-t border-border bg-background" title={t("catalog.projectIdeWorkspace.htmlFilePreview")} src={file.url} sandbox="allow-scripts allow-forms allow-same-origin allow-downloads" referrerPolicy="no-referrer" />
  </article>;
}

function PreviewPanel({
  previews,
  selected,
  loading,
  enabled,
  unavailableReason,
  context,
  port,
  busy,
  error,
  onPortChange,
  onRegister,
  onSelect,
  onRevoke,
  onOpenWindow,
}: {
  previews: ProjectIDEPreview[];
  selected?: ProjectIDEPreview;
  loading: boolean;
  enabled: boolean;
  unavailableReason?: string;
  context: ProjectIDEContext;
  port: string;
  busy: boolean;
  error?: Error | null;
  onPortChange: (value: string) => void;
  onRegister: () => void;
  onSelect: (id: string) => void;
  onRevoke: (id: string) => void;
  onOpenWindow: (preview: ProjectIDEPreview) => void;
}) { const { t, formatError } = useI18n();
  const [now, setNow] = useState(() => Date.now());
  const [reloadKey, setReloadKey] = useState(0);
  const [documentLoaded, setDocumentLoaded] = useState(false);
  useEffect(() => {
    if (!selected?.expiresAt) return;
    const expiresAtMs = Date.parse(selected.expiresAt);
    if (!Number.isFinite(expiresAtMs)) return;
    const remaining = expiresAtMs - Date.now();
    if (remaining <= 0) {
      if (expiresAtMs > now) setNow(Date.now());
      return;
    }
    const timer = window.setTimeout(() => setNow(Date.now()), Math.min(remaining + 50, 2_147_483_647));
    return () => window.clearTimeout(timer);
  }, [selected?.expiresAt, now]);
  useEffect(() => setDocumentLoaded(false), [selected?.id, reloadKey]);
  const validPort =
    /^\d{4,5}$/.test(port) && Number(port) >= 1024 && Number(port) <= 65535 &&
    ![8081, 8082, 9090, 17681].includes(Number(port));
  const expired = selected ? !Number.isFinite(Date.parse(selected.expiresAt)) || Date.parse(selected.expiresAt) <= now : false;
  const previewURL = selected && !expired ? validatedPortPreviewURL(selected, context, window.location.origin) : undefined;
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="shrink-0 rounded-xl border border-border bg-surface-subtle p-3">
        <h3 className="text-sm font-semibold">{t("catalog.projectIdeWorkspace.previewPort")}</h3>
        <p className="mt-1 text-xs leading-5 text-muted-foreground">
          {enabled
            ? t("catalog.projectIdeWorkspace.registerAPortThenConfigureAndStartTheProject")
            : (unavailableReason || t("catalog.projectIdeWorkspace.previewRegistrationIsUnavailableInThisEnvironment"))}
        </p>
        <div className="mt-3 flex gap-2">
          <Input
            aria-label={t("catalog.projectIdeWorkspace.previewPort")}
            inputMode="numeric"
            placeholder={t("catalog.projectIdeWorkspace.forExample5173")}
            value={port}
            onChange={(event) => onPortChange(event.target.value)}
          />
          <Button
            type="button"
            disabled={!enabled || busy || !validPort}
            onClick={onRegister}
          >
            <Plus size={14} />
            {t("catalog.projectIdeWorkspace.register")}</Button>
        </div>
        {error && (
          <p role="alert" className="mt-2 text-xs text-destructive">
            {formatError(error)}
          </p>
        )}
      </div>
      {loading ? (
        <p className="text-xs text-muted-foreground">{t("catalog.projectIdeWorkspace.loadingPreviews")}</p>
      ) : (
        previews.length > 0 && <Select value={selected?.id ?? ""} onValueChange={onSelect}>
          <SelectTrigger className="w-56 shrink-0" aria-label={t("catalog.projectIdeWorkspace.selectPreviewPort")}><SelectValue placeholder={t("catalog.projectIdeWorkspace.selectPort")} /></SelectTrigger>
          <SelectContent>{previews.map((preview) => <SelectItem key={preview.id} value={preview.id}>{t("catalog.sentences.project_ide_workspace.port3", { value0: String(preview.port) })}</SelectItem>)}</SelectContent>
        </Select>
      )}
      {selected && (
        <article className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl border border-border">
          <div className="flex shrink-0 items-center justify-between gap-2 p-3">
            <p className="text-sm font-semibold">{t("catalog.sentences.project_ide_workspace.port4", { value0: String(selected.port) })}</p>
            <div className="flex gap-1">
              <Button type="button" size="icon" variant="ghost" aria-label={t("catalog.projectIdeWorkspace.refreshPreview")}
                disabled={!previewURL} onClick={() => setReloadKey((value) => value + 1)}>
                <RefreshCw size={15} />
              </Button>
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t("catalog.projectIdeWorkspace.openPreviewInANewWindow")}
                disabled={!previewURL}
                onClick={() => void onOpenWindow(selected)}
              >
                <ExternalLink size={15} />
              </Button>
              <Button
                type="button"
                size="icon"
                variant="ghost"
                aria-label={t("catalog.projectIdeWorkspace.revokeCurrentPreview")}
                disabled={busy}
                onClick={() => onRevoke(selected.id)}
              >
                <X size={15} />
              </Button>
            </div>
          </div>
          {expired ? (
            <p role="alert" className="border-t border-border p-3 text-xs text-destructive">{t("catalog.projectIdeWorkspace.previewAuthorizationExpiredRegisterThePortAgain")}</p>
          ) : previewURL ? (
            <>
            <p role="status" className="shrink-0 border-t border-border px-3 py-1 text-xs text-muted-foreground">
              {documentLoaded ? t("catalog.projectIdeWorkspace.theDocumentLoadedThisDoesNotConfirmTheProject") : t("catalog.projectIdeWorkspace.connectingToPreview")}
            </p>
            <iframe
              key={`${selected.id}:${reloadKey}`}
              className="min-h-0 w-full flex-1 border-t border-border bg-background"
              title={t("catalog.projectIdeWorkspace.projectPreview")}
              src={previewURL}
              sandbox="allow-scripts allow-forms allow-same-origin allow-downloads"
              referrerPolicy="no-referrer"
              onLoad={() => setDocumentLoaded(true)}
            />
            </>
          ) : (
            <p
              role="alert"
              className="border-t border-destructive/30 p-3 text-xs text-destructive"
            >
              {t("catalog.projectIdeWorkspace.thePreviewUrlDoesNotMatchThisSessionS")}</p>
          )}
        </article>
      )}
    </div>
  );
}

function usePageVisible() {
  const [visible, setVisible] = useState(
    () => typeof document === "undefined" || !document.hidden,
  );
  useEffect(() => {
    const update = () => setVisible(!document.hidden);
    document.addEventListener("visibilitychange", update);
    return () => document.removeEventListener("visibilitychange", update);
  }, []);
  return visible;
}
