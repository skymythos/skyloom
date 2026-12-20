import { lazy, Suspense, type RefObject } from "react";
import { CircleX, FileUp, GitBranch, LoaderCircle, RefreshCw, X } from "lucide-react";
import type { RepositoryCloneJob } from "../lib/http-api";
import { formatTranslatedError } from "../lib/i18n-errors";
import type { QueuedUploadItem } from "./composer-files";
import { useSessionEditor } from "./session-editor-state";
import { Button } from "./ui/button";
import { ComboboxControl } from "./ui/combobox";
import { FilePicker } from "./ui/file-upload";
import { useI18n } from "./use-i18n";

const LazySessionFileUploadDialog = lazy(() =>
  import("./session-file-upload").then((module) => ({ default: module.SessionFileUploadDialog })),
);
const LazySessionRepositoryCloneDialog = lazy(() =>
  import("./session-repository-clone-dialog").then((module) => ({ default: module.SessionRepositoryCloneDialog })),
);
const LazySessionRepositoryCloneJobs = lazy(() =>
  import("./session-repository-clone-jobs").then((module) => ({ default: module.SessionRepositoryCloneJobs })),
);

export interface ComposerTarget {
  originScope: string;
  workspaceId: string;
  conversationId: string;
  scope: string;
  files?: File[];
  retryInput?: RepositoryCloneJob["retryInput"];
}

export interface ComposerRepositoryOption {
  path: string;
  branch?: string;
}

const isSpinningUploadStatus = (status: QueuedUploadItem["status"]) =>
  status === "waking" || status === "waiting" || status === "preparing" || status === "uploading";

function queueStatusLabel(status: QueuedUploadItem["status"], t: ReturnType<typeof useI18n>["t"]) {
  switch (status) {
    case "waking":
      return t("chat.composerFiles.wakingEnvironment");
    case "preparing":
      return t("chat.composerFiles.preparingForSession");
    case "uploading":
      return t("chat.sessionFileUpload.uploading_c5624e");
    case "conflict":
      return t("chat.sessionFileUpload.aFileWithTheSameNameAlready");
    case "error":
      return t("chat.sessionFileUpload.uploadFailed");
    default:
      return t("chat.sessionFileUpload.waitingForUpload");
  }
}

export function ComposerRepositoryControl({
  repositoryControlRef,
  canAddRepository,
  selectedRepository,
  availableRepositories,
  repositoriesLoading,
  repositoriesIsError,
  busy,
  preparing,
  onAddRepository,
  onSelectRepository,
}: {
  repositoryControlRef: RefObject<HTMLDivElement | null>;
  canAddRepository: boolean;
  selectedRepository?: string;
  availableRepositories: ComposerRepositoryOption[];
  repositoriesLoading: boolean;
  repositoriesIsError: boolean;
  busy: boolean;
  preparing: boolean;
  onAddRepository: () => void;
  onSelectRepository: (repository?: string) => void;
}) {
  const { t } = useI18n();
  const repositoryIcon = <GitBranch size={13} className="text-muted-foreground" />;
  return (
    <div ref={repositoryControlRef} className="flex min-w-0 flex-wrap items-center gap-2" data-slot="composer-code" aria-label={t("chat.composerFiles.currentTaskCodeRepository")}>
      {!selectedRepository && !availableRepositories.length && canAddRepository ? (
        <Button type="button" variant="outline" size="sm" disabled={busy} onClick={onAddRepository}>
          <GitBranch size={13} />{t("chat.composerFiles.linkCodeRepository")}
        </Button>
      ) : (
        <ComboboxControl
          ariaLabel={t("chat.composerFiles.switchCodeRepository")}
          variant="ghost"
          triggerClassName="w-auto min-w-0 max-w-96 rounded-full border border-border bg-background pl-2.5"
          value={selectedRepository ? `repo:${selectedRepository}` : "all"}
          placeholder={selectedRepository ? t("chat.composerFiles.repositoryIsUnavailable", { value1: selectedRepository }) : t("chat.composerFiles.selectCodeRepository")}
          searchPlaceholder={t("chat.composerFiles.searchForARepositoryNameOrBranch")}
          emptyText={t("chat.composerFiles.noMatchingRepository")}
          disabled={busy || repositoriesLoading}
          options={[
            {
              value: "all",
              label: repositoriesIsError
                ? t("chat.composerFiles.unableToLoadRepositories")
                : repositoriesLoading
                  ? t("chat.composerFiles.loadingRepository")
                  : availableRepositories.length
                    ? t("chat.composerFiles.allRepositories")
                    : t("chat.composerFiles.thereAreNoClonedRepositoriesYet"),
              icon: repositoryIcon,
            },
            ...availableRepositories.map((repository) => ({
              value: `repo:${repository.path}`,
              label: `${repository.path}${repository.branch ? ` · ${repository.branch}` : ""}`,
              icon: repositoryIcon,
            })),
          ]}
          action={canAddRepository ? { label: t("chat.composerFiles.linkAnotherRepository"), onSelect: onAddRepository, disabled: busy } : undefined}
          onChange={(value) => onSelectRepository(value === "all" ? undefined : value.slice(5))}
        />
      )}
      {preparing && <span role="status" className="text-xs text-muted-foreground">{t("chat.composerFiles.preparingForSession")}</span>}
    </div>
  );
}

export function ComposerFilesPanel({
  scope,
  pickerRef,
  folderRef,
  onSelectedFiles,
  busy,
  environmentReady,
  repositoriesIsError,
  repositoriesIsPending,
  repositoriesTruncated,
  onRefetchRepositories,
  selectedRepository,
  hasSelectedRepository,
  queued,
  onOverwriteQueued,
  onRemoveQueued,
  onRetryQueued,
  uploadedPaths,
  onRemoveUploadedPath,
  error,
  conversationId,
  workspaceId,
  canSessionClone,
  activeTarget,
  ready,
  onCloseTarget,
  onAddPathForDialog,
  onStartedClone,
  onRetryClone,
}: {
  scope: string;
  pickerRef: RefObject<HTMLInputElement | null>;
  folderRef: RefObject<HTMLInputElement | null>;
  onSelectedFiles: (files: File[]) => void;
  busy: boolean;
  environmentReady: boolean;
  repositoriesIsError: boolean;
  repositoriesIsPending: boolean;
  repositoriesTruncated: boolean;
  onRefetchRepositories: () => void;
  selectedRepository?: string;
  hasSelectedRepository: boolean;
  queued: QueuedUploadItem[];
  onOverwriteQueued: (id: string) => void;
  onRemoveQueued: (id: string) => void;
  onRetryQueued: (id: string) => void;
  uploadedPaths: string[];
  onRemoveUploadedPath: (path: string) => void;
  error?: { scope: string; message: string };
  conversationId: string;
  workspaceId: string;
  canSessionClone: boolean;
  activeTarget?: ComposerTarget;
  ready: boolean;
  onCloseTarget: () => void;
  onAddPathForDialog: (targetScope: string, path: string) => Promise<unknown>;
  onStartedClone: () => void;
  onRetryClone: (input?: RepositoryCloneJob["retryInput"]) => void;
}) {
  const { t } = useI18n();
  return <>
    <FilePicker inputRef={pickerRef} showTrigger={false} disabled={busy} onFiles={onSelectedFiles} />
    <FilePicker inputRef={folderRef} showTrigger={false} directory disabled={busy} onFiles={onSelectedFiles} />
    {environmentReady && repositoriesIsError && <div className="mb-2 flex flex-wrap items-center gap-2"><span role="alert" className="text-xs text-destructive">{t("chat.composerFiles.unableToReadRepository")}</span><Button type="button" variant="ghost" size="sm" onClick={onRefetchRepositories}><RefreshCw size={12} />{t("chat.composerFiles.retryLoadingRepositories")}</Button></div>}
    {environmentReady && selectedRepository && !hasSelectedRepository && !repositoriesIsPending && <p role="alert" className="mb-2 text-xs text-destructive">{t("chat.composerFiles.theSelectedRepositoryIsTemporarilyUnavailablePlease")}</p>}
    {queued.length > 0 && (
      <div className="mb-2 flex max-h-32 flex-wrap gap-1.5 overflow-auto" aria-label={t("chat.composerFiles.pendingUploadFiles")}>
        {queued.map((item) => (
          <div
            key={item.id}
            className={`flex min-w-0 max-w-full flex-wrap items-center gap-1.5 rounded-md border px-2 py-1 text-xs ${
              item.status === "error"
                ? "border-destructive/40 bg-destructive-soft"
                : item.status === "conflict"
                  ? "border-border bg-warning-soft"
                  : "border-border bg-surface-subtle"
            }`}
          >
            {isSpinningUploadStatus(item.status) && (
              <LoaderCircle className="size-3 shrink-0 animate-spin text-muted-foreground motion-reduce:animate-none" aria-hidden="true" />
            )}
            {item.status === "error" && (
              <CircleX className="size-3 shrink-0 text-destructive" aria-hidden="true" />
            )}
            <span className="min-w-0 max-w-48 truncate font-medium text-foreground" title={`inputs/${item.path}`}>{item.path}</span>
            {item.status === "error" ? (
              <span role="alert" className="min-w-0 break-words text-destructive">
                {item.error || queueStatusLabel(item.status, t)}
              </span>
            ) : (
              <span className="text-muted-foreground">{queueStatusLabel(item.status, t)}</span>
            )}
            {item.status === "conflict" && (
              <>
                <Button type="button" variant="outline" size="xs" onClick={() => onOverwriteQueued(item.id)}>
                  {t("chat.sessionFileUpload.overwrite")}
                </Button>
                <Button type="button" variant="ghost" size="xs" onClick={() => onRemoveQueued(item.id)}>
                  {t("chat.sessionFileUpload.skip")}
                </Button>
              </>
            )}
            {item.status === "error" && item.retryable && (
              <Button type="button" variant="outline" size="xs" onClick={() => onRetryQueued(item.id)}>
                {t("chat.sessionFileUpload.retry")}
              </Button>
            )}
            {item.status !== "conflict" && (
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="size-5 min-h-5 shrink-0"
                aria-label={t("chat.composerFiles.removePendingFile", { value1: item.path })}
                onClick={() => onRemoveQueued(item.id)}
              >
                <X size={11} />
              </Button>
            )}
          </div>
        ))}
      </div>
    )}
    {uploadedPaths.length > 0 && <div className="mb-2 flex max-h-24 flex-wrap gap-1 overflow-auto" aria-label={t("chat.composerFiles.uploadedTaskData")}>{uploadedPaths.map((path) => <span key={path} className="flex min-w-0 max-w-full items-center gap-1 rounded-md bg-surface-subtle px-2 py-1 text-xs"><FileUp size={12} className="shrink-0" /><span className="truncate" title={`inputs/${path}`}>{path}</span><Button type="button" variant="ghost" size="icon" className="size-5 min-h-5 shrink-0" aria-label={t("chat.composerFiles.removeTaskData", { value1: path })} onClick={() => onRemoveUploadedPath(path)}><X size={11} /></Button></span>)}</div>}
    {error?.scope === scope && <p role="alert" className="mb-2 text-xs text-destructive">{formatTranslatedError(t, error)}</p>}
    {environmentReady && repositoriesTruncated && <p className="mb-2 text-xs text-muted-foreground">{t("chat.composerFiles.thereAreManyRepositorysSoOnlySome")}</p>}
    {environmentReady && conversationId && canSessionClone && <Suspense fallback={null}><LazySessionRepositoryCloneJobs workspaceId={workspaceId} conversationId={conversationId} onRetryClone={onRetryClone} /></Suspense>}
    {activeTarget?.files && <Suspense fallback={null}><ComposerUpload key={scope} target={activeTarget} enabled={ready} onClose={onCloseTarget} onUploaded={(path) => onAddPathForDialog(scope, path)} /></Suspense>}
    {environmentReady && activeTarget && !activeTarget.files && canSessionClone && <Suspense fallback={null}><LazySessionRepositoryCloneDialog workspaceId={workspaceId} conversationId={conversationId} repositoryScope="conversation" retryInput={activeTarget.retryInput} onClose={onCloseTarget} onStarted={onStartedClone} /></Suspense>}
  </>;
}

function ComposerUpload({ target, enabled, onClose, onUploaded }: { target: ComposerTarget; enabled: boolean; onClose: () => void; onUploaded: (path: string) => Promise<unknown> }) {
  const editor = useSessionEditor(target.workspaceId, target.conversationId);
  return <LazySessionFileUploadDialog enabled={enabled} workspaceId={target.workspaceId} conversationId={target.conversationId} files={target.files!} onClose={onClose} onUploaded={onUploaded} hasDraft={(path) => editor.documents.some((document) => document.scope === "inputs" && document.file.path === path && (document.text !== document.base || Boolean(document.saving)))} />;
}
