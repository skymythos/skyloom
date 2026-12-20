import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { X } from "lucide-react";
import { createCompanionFilesAccess } from "../lib/companion-files-access";
import {
  getLocalConnectorStatus,
  localConnectorJobsQueryKey,
  localConnectorQueryKey,
  openLocalConnectorBrowserURL,
  openLocalConnectorIDE,
} from "../lib/local-connector-api";
import { cn } from "../lib/utils";
import { CompanionLocalJobs } from "./companion-local-jobs";
import {
  CompanionInstallDialog,
  CompanionOfflineNotice,
  CompanionPreviewDialog,
  CompanionWorkspaceToolbar,
  DEFAULT_FALLBACK_DIR,
} from "./companion-workspace-toolbar";
import type { FileReference } from "./session-editor-state";
import { SessionFilesPanel } from "./session-files-panel";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";

export interface CompanionLocalWorkspaceProps {
  workspaceId: string;
  conversationId: string;
  active: boolean;
  fullscreen?: boolean;
  turnRunning?: boolean;
  readOnly?: boolean;
  revealReference?: FileReference & { nonce: number };
  revealChanges?: number;
  onReference?: (reference: FileReference) => void;
  onClose?: () => void;
  layoutActions?: ReactNode;
}

export function buildLocalWorkbenchURL(workspaceId: string, conversationId: string): string {
  const params = new URLSearchParams({
    mode: "agent",
    conversation: conversationId,
    localWorkbench: "1",
  });
  if (typeof window !== "undefined") {
    const env = new URLSearchParams(window.location.search).get("environment");
    if (env) params.set("environment", env);
  }
  return `/w/${encodeURIComponent(workspaceId)}/chat?${params.toString()}`;
}

function useTurnCompletionRefresh(
  turnRunning: boolean,
  queryClient: QueryClient,
  workspaceId: string,
  conversationId: string,
) {
  const prevTurnRunning = useRef(turnRunning);
  useEffect(() => {
    const wasRunning = prevTurnRunning.current;
    prevTurnRunning.current = turnRunning;
    if (!wasRunning || turnRunning) return;
    void queryClient.invalidateQueries({ queryKey: ["chat-session-files", workspaceId, conversationId] });
    void queryClient.invalidateQueries({ queryKey: ["chat-session-git", workspaceId, conversationId] });
  }, [turnRunning, queryClient, workspaceId, conversationId]);
}

function useCompanionIdeActions(options: {
  workspaceId: string;
  conversationId: string;
  directoryParam: string;
  desktopVSCodeAvailable: boolean;
  vscodeWebAvailable: boolean;
  queryClient: QueryClient;
}) {
  const { workspaceId, conversationId, directoryParam, desktopVSCodeAvailable, vscodeWebAvailable, queryClient } = options;
  const { t, formatError } = useI18n();
  const [installPromptOpen, setInstallPromptOpen] = useState(false);
  const [installingIDE, setInstallingIDE] = useState(false);
  const [browserDialogOpen, setBrowserDialogOpen] = useState(false);
  const [previewURL, setPreviewURL] = useState("http://127.0.0.1:3000");
  const [openingPreview, setOpeningPreview] = useState(false);
  const [actionError, setActionError] = useState("");

  const openBuiltinWorkbench = () => {
    if (typeof window === "undefined") return;
    window.open(buildLocalWorkbenchURL(workspaceId, conversationId), "_blank", "noopener,noreferrer");
  };

  const openDesktopVSCode = async () => {
    setActionError("");
    try {
      const result = await openLocalConnectorIDE(directoryParam || undefined, false, "desktop");
      if (result.supported) {
        void queryClient.invalidateQueries({ queryKey: localConnectorQueryKey });
        return;
      }
      setActionError(t("skybot.localConnector.operationFailed"));
    } catch (error) {
      setActionError(formatError(error, "skybot.localConnector.operationFailed"));
    }
  };

  const openVSCodeWeb = async (installIfMissing: boolean) => {
    setActionError("");
    const pendingWindow = typeof window !== "undefined" ? window.open("about:blank", "_blank") : null;
    try {
      const result = await openLocalConnectorIDE(directoryParam || undefined, installIfMissing, "web");
      if (result.supported && result.url) {
        if (pendingWindow) pendingWindow.location.href = result.url;
        else if (typeof window !== "undefined") window.open(result.url, "_blank", "noopener,noreferrer");
        setInstallPromptOpen(false);
        void queryClient.invalidateQueries({ queryKey: localConnectorQueryKey });
        return;
      }
      pendingWindow?.close();
      if (!installIfMissing) setInstallPromptOpen(true);
    } catch (error) {
      pendingWindow?.close();
      setActionError(formatError(error, "skybot.localConnector.operationFailed"));
    }
  };

  const installAndOpenVSCodeWeb = async () => {
    setInstallingIDE(true);
    try {
      await openVSCodeWeb(true);
    } finally {
      setInstallingIDE(false);
    }
  };

  const openPreview = async () => {
    const trimmed = previewURL.trim();
    if (!trimmed) return;
    setOpeningPreview(true);
    setActionError("");
    try {
      await openLocalConnectorBrowserURL(trimmed);
      setBrowserDialogOpen(false);
    } catch (error) {
      setActionError(formatError(error, "skybot.localConnector.operationFailed"));
    } finally {
      setOpeningPreview(false);
    }
  };

  const openPrimary = () => {
    if (desktopVSCodeAvailable) {
      void openDesktopVSCode();
      return;
    }
    if (vscodeWebAvailable) void openVSCodeWeb(false);
    else openBuiltinWorkbench();
  };

  const requestVSCodeWeb = () => {
    if (vscodeWebAvailable) void openVSCodeWeb(false);
    else setInstallPromptOpen(true);
  };

  return {
    actionError,
    clearError: () => setActionError(""),
    installPromptOpen,
    setInstallPromptOpen,
    installingIDE,
    browserDialogOpen,
    setBrowserDialogOpen,
    previewURL,
    setPreviewURL,
    openingPreview,
    openBuiltinWorkbench,
    installAndOpenVSCodeWeb,
    openPreview,
    openPrimary,
    requestVSCodeWeb,
    openDesktopVSCode: () => void openDesktopVSCode(),
  };
}

export function CompanionLocalWorkspace({
  workspaceId,
  conversationId,
  active,
  fullscreen = false,
  turnRunning = false,
  readOnly = false,
  revealReference,
  revealChanges,
  onReference,
  onClose,
  layoutActions,
}: CompanionLocalWorkspaceProps) {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const statusQuery = useQuery({
    queryKey: localConnectorQueryKey,
    queryFn: getLocalConnectorStatus,
    enabled: active || fullscreen,
    retry: false,
    staleTime: 15_000,
  });

  const status = statusQuery.data;
  const directories = status?.dispatchedDirectories ?? [];
  const [chosenDirId, setChosenDirId] = useState("");
  const activeDirId = directories.some((item) => item.id === chosenDirId)
    ? chosenDirId
    : (directories[0]?.id ?? DEFAULT_FALLBACK_DIR);
  const activeDir = directories.find((item) => item.id === activeDirId);
  const directoryParam = activeDirId === DEFAULT_FALLBACK_DIR ? "" : activeDirId;
  const directoryLabel = activeDir?.label || t("skybot.localConnector.defaultFallbackWorkspaceLabel");

  useTurnCompletionRefresh(turnRunning, queryClient, workspaceId, conversationId);

  const [workspaceView, setWorkspaceView] = useState<"files" | "commands">("files");
  const seenRevealChangesRef = useRef<number | undefined>(revealChanges);
  useEffect(() => {
    if (revealChanges === undefined || seenRevealChangesRef.current === revealChanges) return;
    seenRevealChangesRef.current = revealChanges;
    setWorkspaceView("files");
  }, [revealChanges]);
  const seenRevealRefNonce = useRef<number | undefined>(revealReference?.nonce);
  useEffect(() => {
    if (!revealReference || seenRevealRefNonce.current === revealReference.nonce) return;
    seenRevealRefNonce.current = revealReference.nonce;
    setWorkspaceView("files");
  }, [revealReference]);

  const access = useMemo(
    () =>
      createCompanionFilesAccess({
        workspaceId,
        conversationId,
        directoryId: directoryParam,
        directoryLabel,
        onMutated: () => {
          void queryClient.invalidateQueries({ queryKey: ["chat-session-git", workspaceId, conversationId] });
        },
      }),
    [workspaceId, conversationId, directoryParam, directoryLabel, queryClient],
  );

  const online = Boolean(status?.online);
  const desktopVSCodeAvailable = Boolean(status?.desktopVSCodeAvailable);
  const vscodeWebAvailable = Boolean(status?.vscodeWebAvailable);
  const vscodeWebSource = status?.vscodeWebSource ?? "none";
  const ideActions = useCompanionIdeActions({
    workspaceId,
    conversationId,
    directoryParam,
    desktopVSCodeAvailable,
    vscodeWebAvailable,
    queryClient,
  });

  const handleRefresh = () => {
    ideActions.clearError();
    void statusQuery.refetch();
    void queryClient.invalidateQueries({ queryKey: ["chat-session-files", workspaceId, conversationId] });
    void queryClient.invalidateQueries({ queryKey: ["chat-session-git", workspaceId, conversationId] });
    void queryClient.invalidateQueries({ queryKey: localConnectorJobsQueryKey });
  };

  return (
    <section
      aria-label={t("skybot.localConnector.localWorkspaceTitle")}
      data-slot="companion-local-workspace"
      className={cn(
        "flex min-h-0 min-w-0 flex-col bg-surface-raised",
        fullscreen ? "h-dvh w-screen" : "h-full w-full",
      )}
    >
      <CompanionWorkspaceToolbar
        online={online}
        fullscreen={fullscreen}
        desktopVSCodeAvailable={desktopVSCodeAvailable}
        vscodeWebAvailable={vscodeWebAvailable}
        vscodeWebSource={vscodeWebSource}
        directories={directories}
        activeDirId={activeDirId}
        onSelectDir={setChosenDirId}
        onRefresh={handleRefresh}
        onPrimaryOpen={ideActions.openPrimary}
        onOpenVSCodeWeb={ideActions.requestVSCodeWeb}
        onOpenBuiltinWorkbench={ideActions.openBuiltinWorkbench}
        onOpenBrowserPreview={() => ideActions.setBrowserDialogOpen(true)}
        onOpenDesktopVSCode={ideActions.openDesktopVSCode}
        layoutActions={layoutActions}
        onClose={onClose}
      />

      {ideActions.actionError && (
        <div role="alert" className="flex shrink-0 items-center justify-between gap-2 border-b border-border bg-warning-soft px-3 py-2 text-xs text-warning">
          <span className="min-w-0 flex-1 truncate">{ideActions.actionError}</span>
          <Button type="button" size="xs" variant="ghost" aria-label={t("skybot.localConnector.close")} onClick={ideActions.clearError}>
            <X className="size-3.5" aria-hidden="true" />
          </Button>
        </div>
      )}

      <Tabs
        value={workspaceView}
        onValueChange={(value) => setWorkspaceView(value === "commands" ? "commands" : "files")}
        className="min-w-0 shrink-0"
      >
        <TabsList variant="underline" className="w-full justify-start gap-4 px-3" aria-label={t("skybot.localConnector.workspaceViewLabel")}>
          <TabsTrigger variant="underline" value="files">{t("skybot.localConnector.viewCode")}</TabsTrigger>
          <TabsTrigger variant="underline" value="commands">{t("skybot.localConnector.viewCommands")}</TabsTrigger>
        </TabsList>
      </Tabs>

      {workspaceView === "commands" ? (
        <div className="min-h-0 flex-1">
          <CompanionLocalJobs
            directoryId={directoryParam || undefined}
            active={(active || fullscreen) && workspaceView === "commands"}
            turnRunning={turnRunning}
          />
        </div>
      ) : statusQuery.isPending ? (
        <div role="status" className="flex flex-1 items-center justify-center p-6 text-xs text-muted-foreground">
          {t("skybot.localConnector.loadingStatus")}
        </div>
      ) : !online ? (
        <CompanionOfflineNotice onRefresh={handleRefresh} />
      ) : (
        <div className="min-h-0 flex-1">
          <SessionFilesPanel
            key={`${workspaceId}/${conversationId}/companion/${directoryParam}`}
            workspaceId={workspaceId}
            conversationId={conversationId}
            scope="repositories"
            fixedScope
            embedded
            pollInterval={false}
            disableCloneJobs
            readOnly={readOnly}
            active={(active || fullscreen) && workspaceView === "files"}
            access={access}
            revealReference={revealReference}
            revealChanges={revealChanges}
            onReference={onReference}
            toolbarActions={
              <span className="truncate text-xs text-muted-foreground" title={t("skybot.localConnector.manualRefreshHint")}>
                {t("skybot.localConnector.localWorkspaceSubtitle")}
              </span>
            }
          />
        </div>
      )}

      <CompanionInstallDialog
        open={ideActions.installPromptOpen}
        busy={ideActions.installingIDE}
        onClose={() => ideActions.setInstallPromptOpen(false)}
        onUseBuiltin={() => {
          ideActions.setInstallPromptOpen(false);
          ideActions.openBuiltinWorkbench();
        }}
        onInstallAndOpen={() => void ideActions.installAndOpenVSCodeWeb()}
      />

      <CompanionPreviewDialog
        open={ideActions.browserDialogOpen}
        busy={ideActions.openingPreview}
        url={ideActions.previewURL}
        onUrlChange={ideActions.setPreviewURL}
        onClose={() => ideActions.setBrowserDialogOpen(false)}
        onSubmit={() => void ideActions.openPreview()}
      />
    </section>
  );
}
