import { useI18n } from "./use-i18n";
import { useId, useRef } from "react";
import {
  FilePlus2,
  FolderOpen,
  FolderPlus,
  LoaderCircle,
  MoreHorizontal,
  Pencil,
  Plus,
  Trash2,
  Upload,
  Users,
} from "lucide-react";
import { FilePicker } from "./ui/file-upload";
import { PageFormField, PageState } from "./product/page";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { Textarea } from "./ui/textarea";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "./ui/dropdown-menu";
import type { KnowledgeFolder, KnowledgeGrant } from "../lib/types";
import { knowledgeError } from "../lib/knowledge-navigation";

export function DocumentTreeCreateMenu({
  targetPath,
  onCreateFolder,
  onCreateDocument,
  onUpload,
}: {
  targetPath: string;
  onCreateFolder: (path: string) => void;
  onCreateDocument: (path: string) => void;
  onUpload: (path: string, file: File) => void;
}) {
  const { t } = useI18n();
  const uploadInput = useRef<HTMLInputElement>(null);
  const targetLabel = targetPath ? t("knowledge.knowledgeWorkspaceControls.directory", { value1: targetPath }) : t("knowledge.knowledgeWorkspaceControls.rootDirectory");
  const triggerLabel = targetPath
    ? t("knowledge.knowledgeWorkspaceControls.createNewContentInDirectory", { value1: targetPath })
    : t("knowledge.knowledgeWorkspaceControls.createNewContentInTheRootDirectory");
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          className="size-7"
          aria-label={triggerLabel}
        >
          <Plus size={14} />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        className="w-44"
        aria-label={t("knowledge.knowledgeWorkspaceControls.creationMenu", { value1: targetLabel })}
        aria-labelledby={undefined}
        align="end"
        sideOffset={4}
      >
        <DropdownMenuItem onSelect={() => onCreateFolder(targetPath)}>
          <FolderPlus size={14} />
          {t("knowledge.knowledgeWorkspaceControls.createNewDirectory")}</DropdownMenuItem>
        <DropdownMenuItem onSelect={() => onCreateDocument(targetPath)}>
          <FilePlus2 size={14} />
          {t("knowledge.knowledgeWorkspaceControls.createNewDocument")}</DropdownMenuItem>
        <DropdownMenuItem onSelect={() => uploadInput.current?.click()}>
          <Upload size={14} />
          {t("knowledge.knowledgeWorkspaceControls.uploadFiles")}</DropdownMenuItem>
      </DropdownMenuContent>
      <FilePicker
        inputRef={uploadInput}
        showTrigger={false}
        multiple={false}
        ariaLabel={
          targetPath ? t("knowledge.knowledgeWorkspaceControls.uploadKnowledgeBaseFilesTo", { value1: targetPath }) : t("knowledge.knowledgeWorkspaceControls.uploadKnowledgeBaseFiles")
        }
        accept=".md,.markdown,.txt,.pdf,.png,.jpg,.jpeg,.webp,.svg"
        onFiles={(files) => {
          if (files[0]) onUpload(targetPath, files[0]);
        }}
      />
    </DropdownMenu>
  );
}

export function DocumentTreeFolderMenu({
  folder,
  canDelete,
  onMove,
  onArchive,
}: {
  folder: KnowledgeFolder;
  canDelete: boolean;
  onMove: (folder: KnowledgeFolder) => void;
  onArchive: (folder: KnowledgeFolder) => void;
}) {
  const { t } = useI18n();
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          className="size-7"
          aria-label={t("knowledge.knowledgeWorkspaceControls.directoryMoreOperations", { value1: folder.path })}
        >
          <MoreHorizontal size={14} />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        className="w-36"
        aria-label={t("knowledge.knowledgeWorkspaceControls.directoryOperation", { value1: folder.path })}
        aria-labelledby={undefined}
        align="end"
        sideOffset={4}
      >
        <DropdownMenuItem onSelect={() => onMove(folder)}>
          <Pencil size={14} />
          {t("knowledge.knowledgeWorkspaceControls.renameOrMove")}</DropdownMenuItem>
        {canDelete && <DropdownMenuItem
          variant="destructive"
          onSelect={() => onArchive(folder)}
        >
          <Trash2 size={14} />
          {t("knowledge.knowledgeWorkspaceControls.archiveDirectory")}</DropdownMenuItem>}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function DocumentCreateDialog({
  open,
  targetPath,
  name,
  content,
  onContent,
  pending,
  error,
  onName,
  onSubmit,
  onClose,
}: {
  open: boolean;
  targetPath: string;
  name: string;
  content: string;
  onContent: (content: string) => void;
  pending: boolean;
  error: unknown;
  onName: (name: string) => void;
  onSubmit: () => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const valid = Boolean(name.trim());
  const formId = useId();
  const titleId = useId();
  const contentId = useId();
  return (
    <Dialog
      open={open}
      title={t("knowledge.knowledgeWorkspaceControls.createNewDocument")}
      className="w-[min(33.75rem,calc(100vw-2rem))]"
      busy={pending}
      closeDisabled={pending}
      initialFocusSelector='[data-knowledge-document-title]'
      onClose={onClose}
      footer={
        <>
          <Button
            variant="outline"
            type="button"
            disabled={pending}
            onClick={onClose}
          >
            {t("knowledge.knowledgeWorkspaceControls.cancel")}
          </Button>
          <Button
            form={formId}
            type="submit"
            disabled={!valid || pending}
          >
            {pending ? (
              <>
                <LoaderCircle className="animate-spin" size={14} />
                {t("knowledge.knowledgeWorkspaceControls.creating")}
              </>
            ) : (
              <>
                <FilePlus2 size={14} />
                {t("knowledge.knowledgeWorkspaceControls.createDocument")}
              </>
            )}
          </Button>
        </>
      }
    >
      <form
        id={formId}
        className="grid gap-4"
        onSubmit={(event) => {
          event.preventDefault();
          if (valid && !pending) onSubmit();
        }}
      >
        <div className="flex min-w-0 items-center gap-2 rounded-md bg-surface-subtle px-3 py-2 text-xs text-muted-foreground">
          <FolderOpen size={14} className="shrink-0" aria-hidden="true" />
          <span className="shrink-0">{t("knowledge.knowledgeWorkspaceControls.createLocation")}</span>
          <output
            className="min-w-0 truncate font-mono font-medium text-foreground"
            aria-label={t("knowledge.knowledgeWorkspaceControls.createLocation")}
          >
            {targetPath || t("knowledge.knowledgeWorkspaceControls.knowledgeBaseRootDirectory")}
          </output>
        </div>
        <PageFormField htmlFor={titleId} label={t("knowledge.knowledgeWorkspaceControls.documentTitle")}>
          <Input
            id={titleId}
            data-knowledge-document-title
            aria-label={t("knowledge.knowledgeWorkspaceControls.documentTitle")}
            value={name}
            disabled={pending}
            onChange={(event) => onName(event.target.value)}
            placeholder={t("knowledge.knowledgeWorkspaceControls.forExamplePlatformArchitecture")}
            autoComplete="off"
          />
        </PageFormField>
        <PageFormField htmlFor={contentId} label={t("knowledge.documentContent")}>
          <Textarea
            id={contentId}
            value={content}
            disabled={pending}
            onChange={(event) => onContent(event.target.value)}
            rows={8}
          />
        </PageFormField>
        {Boolean(error) && (
          <p
            className="m-0 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2.5 text-xs text-destructive"
            role="alert"
          >
            {t("knowledge.knowledgeWorkspaceControls.creationFailed", { value1: knowledgeError(error, t) })}</p>
        )}
      </form>
    </Dialog>
  );
}

export function GrantList({
  grants,
  onRevoke,
  canManage,
}: {
  grants: KnowledgeGrant[];
  onRevoke: (id: string) => void;
  canManage: boolean;
}) {
  const { t } = useI18n();
  const active = grants.filter((grant) => !grant.revokedAt);
  if (!active.length)
    return (
      <p className="m-0 py-4 text-xs text-muted-foreground">
        {t("knowledge.knowledgeWorkspaceControls.visibleOnlyToOwnerWorkspace")}</p>
    );
  return (
    <div className="mt-2 grid">
      {active.map((grant) => (
        <article
          className="grid min-h-11 grid-cols-[1.5rem_minmax(0,1fr)_auto] items-center gap-2 border-t border-border py-2"
          key={grant.id}
        >
          <span className="text-muted-foreground">
            <Users size={14} />
          </span>
          <div className="grid min-w-0 gap-0.5">
            <strong className="truncate text-2xs font-semibold">
              {grant.workspaceId}
            </strong>
            <small className="text-3xs text-muted-foreground">
              {grant.rawFileDownload ? t("knowledge.knowledgeWorkspaceControls.textOriginalDocument") : t("knowledge.knowledgeWorkspaceControls.textOnly")}
            </small>
          </div>
          {canManage && (
            <Button
              variant="ghost"
              size="xs"
              className="h-auto px-1.5 py-1 text-3xs text-destructive hover:bg-destructive/10 hover:text-destructive"
              type="button"
              aria-label={t("knowledge.knowledgeWorkspaceControls.undo_a78bcf", { value1: (grant.workspaceId) ?? ""})}
              onClick={() => onRevoke(grant.id)}
            >
              <Trash2 size={13} />
              {t("knowledge.knowledgeWorkspaceControls.undo")}</Button>
          )}
        </article>
      ))}
    </div>
  );
}

/** 知识库各级视图的加载与错误状态，样式与页面框架的 PageState 一致。 */
export function KnowledgeLoading({ label }: { label: string }) {
  return <PageState kind="loading" title={label} />;
}

export function KnowledgeError({
  title,
  detail,
}: {
  title: string;
  detail: string;
}) {
  return <PageState kind="error" title={title} description={detail} />;
}
