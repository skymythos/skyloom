import { useState, type ReactNode } from "react";
import { ChevronRight, Eye, FileText, Folder } from "lucide-react";
import { PageSearch, PageToolbar } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "../../components/ui/disclosure";
import { SelectControl } from "../../components/ui/select";
import { Table, TableActionButton, TableActions, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import { TabsContent } from "../../components/ui/tabs";
import { useI18n } from "../../components/use-i18n";
import { knowledgeSyncState } from "../../components/knowledge-document-status";
import { DocumentTreeFolderMenu, KnowledgeError, KnowledgeLoading } from "../../components/knowledge-workspace-controls";
import { knowledgeDate, knowledgeError, knowledgeFolderPath, knowledgeSourceLabel } from "../../lib/knowledge-navigation";
import type { KnowledgeDocumentSummary, KnowledgeFolder } from "../../lib/types";
import { knowledgeIndexLabels } from "./knowledge-overview-tab";

export type KnowledgeFolderAction = {
  kind: "create" | "move" | "archive";
  folder?: KnowledgeFolder;
  path: string;
};

interface KnowledgeDocumentsTabProps {
  query: string;
  state: string;
  source: string;
  filtering: boolean;
  folder: string;
  foldersData: KnowledgeFolder[];
  foldersError: unknown;
  documentsPending: boolean;
  documentsError: unknown;
  childFolders: KnowledgeFolder[];
  visible: KnowledgeDocumentSummary[];
  canManage: boolean;
  canDelete: boolean;
  onUpdateParams: (values: Record<string, string | undefined>) => void;
  onOpenFolder: (path: string) => void;
  onOpenDocument: (id: string) => void;
  folderControls: (path: string) => ReactNode;
  onResetFolderMutation: () => void;
  onSetFolderAction: (action: KnowledgeFolderAction | null) => void;
}

export function KnowledgeDocumentsTab({
  query,
  state,
  source,
  filtering,
  folder,
  foldersData,
  foldersError,
  documentsPending,
  documentsError,
  childFolders,
  visible,
  canManage,
  canDelete,
  onUpdateParams,
  onOpenFolder,
  onOpenDocument,
  folderControls,
  onResetFolderMutation,
  onSetFolderAction,
}: KnowledgeDocumentsTabProps) {
  const { t } = useI18n();
  const labels = knowledgeIndexLabels(t);

  return (
    <TabsContent value="documents" className="@container flex min-h-0 min-w-0 flex-1 flex-col data-[state=inactive]:hidden">
      <PageToolbar className="grid shrink-0 grid-cols-[minmax(0,1fr)_7rem_7rem] @2xl:grid-cols-[minmax(0,16rem)_9rem_9rem_auto]">
        <PageSearch
          className="w-full"
          label={t("knowledge.knowledgeBasePage.searchDocuments")}
          placeholder={t("knowledge.knowledgeBasePage.searchTitleOrTableOfContents")}
          value={query}
          onChange={(e) => onUpdateParams({ q: e.target.value })}
        />
        <SelectControl
          placeholder={t("knowledge.knowledgeBasePage.allStatus")}
          ariaLabel={t("knowledge.knowledgeBasePage.indexStatus")}
          value={state}
          onChange={(nextState) => onUpdateParams({ state: nextState })}
          options={[
            { value: "all", label: t("knowledge.knowledgeBasePage.allStatus") },
            { value: "indexing", label: t("knowledge.knowledgeBasePage.indexProcessing") },
            ...Object.entries(labels).map(([value, label]) => ({ value, label })),
          ]}
        />
        <SelectControl
          placeholder={t("knowledge.knowledgeBasePage.allSources")}
          ariaLabel={t("knowledge.knowledgeBasePage.documentSource")}
          value={source}
          onChange={(nextSource) => onUpdateParams({ source: nextSource })}
          options={[
            { value: "all", label: t("knowledge.knowledgeBasePage.allSources") },
            { value: "manual", label: t("knowledge.knowledgeBasePage.manualMaintenance") },
            { value: "upload", label: t("knowledge.knowledgeBasePage.fileUpload") },
            { value: "feishu", label: t("knowledgeSync.source.feishu") },
            { value: "lark", label: "Lark" },
            { value: "slack", label: "Slack" },
            { value: "dingtalk", label: t("knowledgeSync.source.dingtalk") },
            { value: "wecom", label: t("knowledgeSync.source.wecom") },
            { value: "github_wiki", label: t("knowledgeSync.source.github_wiki") },
            { value: "api", label: t("knowledgeSync.source.api") },
            { value: "unknown", label: t("knowledge.knowledgeBasePage.sourceNotRecorded") },
          ]}
        />
        {filtering && (
          <Button
            variant="ghost"
            className="col-span-full justify-self-start @2xl:col-span-1"
            onClick={() => onUpdateParams({ q: undefined, state: undefined, source: undefined, allFolders: undefined })}
          >
            {t("knowledge.knowledgeBasePage.clearFilters")}
          </Button>
        )}
      </PageToolbar>
      <div className="grid min-h-0 min-w-0 flex-1 grid-cols-[12rem_minmax(0,1fr)] gap-4 border-t border-border pt-3 @3xl:grid-cols-[15rem_minmax(0,1fr)]">
        <nav
          aria-label={t("knowledge.knowledgeBasePage.knowledgeBaseDirectory")}
          className="relative min-h-0 min-w-0 overflow-auto overscroll-contain border-r border-border pr-3"
        >
          <div className="flex items-center">
            <Button
              variant="ghost"
              className="min-w-0 flex-1 justify-start aria-[current=page]:bg-surface-selected aria-[current=page]:text-console-action"
              aria-current={!folder ? "page" : undefined}
              onClick={() => onOpenFolder("")}
            >
              <Folder size={14} />
              {t("knowledge.knowledgeBasePage.rootDirectory")}
            </Button>
            {folderControls("")}
          </div>
          {foldersData
            .filter((item) => !item.path.includes("/"))
            .map((item) => (
              <FolderBranch
                key={item.id}
                folder={item}
                folders={foldersData}
                selected={folder}
                onSelect={onOpenFolder}
                actions={(path) => folderControls(path)}
              />
            ))}
          {Boolean(foldersError) && (
            <p role="alert" className="text-xs text-destructive">
              {t("knowledge.knowledgeBasePage.directoryLoadingFailed", { value1: knowledgeError(foldersError, t) })}
            </p>
          )}
        </nav>
        <div className="@container/documents flex min-h-0 min-w-0 flex-col">
          <div className="flex min-h-9 shrink-0 items-center justify-between gap-2 border-b border-border pb-3">
            <nav aria-label={t("knowledge.knowledgeBasePage.currentDirectory")} className="min-w-0 overflow-x-auto">
              <div className="flex w-max items-center text-xs">
                <Button variant="ghost" size="sm" onClick={() => onOpenFolder("")}>
                  {t("knowledge.knowledgeBasePage.rootDirectory")}
                </Button>
                {folder
                  .split("/")
                  .filter(Boolean)
                  .map((part, i, parts) => (
                    <span key={i} className="flex items-center">
                      <ChevronRight size={12} />
                      <Button variant="ghost" size="sm" onClick={() => onOpenFolder(parts.slice(0, i + 1).join("/"))}>
                        {part}
                      </Button>
                    </span>
                  ))}
              </div>
            </nav>
            <span className="shrink-0 text-xs text-muted-foreground">
              {t("knowledge.knowledgeBasePage.documents", {
                value1: filtering ? t("knowledge.knowledgeBasePage.fullLibraryScreening") : "",
                value2: visible.length,
                count: visible.length,
              })}
            </span>
          </div>
          <div data-slot="knowledge-document-list" className="relative min-h-0 flex-1 overflow-auto overscroll-contain">
            {documentsPending ? (
              <KnowledgeLoading label={t("knowledge.knowledgeBasePage.loadingDocument")} />
            ) : documentsError ? (
              <KnowledgeError title={t("knowledge.knowledgeBasePage.unableToReadDocument")} detail={knowledgeError(documentsError, t)} />
            ) : (
              <Table containerClassName="overflow-x-auto" className="w-full min-w-200 table-fixed text-xs">
                <TableHeader className="sticky top-0 z-10 bg-surface-subtle">
                  <TableRow>
                    <TableHead>{t("knowledge.knowledgeBasePage.name")}</TableHead>
                    <TableHead className="w-28 table-cell">{t("knowledge.knowledgeBasePage.source")}</TableHead>
                    <TableHead className="w-28 table-cell">{t("knowledge.knowledgeBasePage.indexStatus")}</TableHead>
                    <TableHead className="w-32">{t("knowledge.knowledgeBasePage.updateTime")}</TableHead>
                    <TableHead className="w-24 text-right">
                      {t("knowledge.knowledgeBasePage.operation")}
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {!filtering &&
                    childFolders.map((item) => (
                      <TableRow key={item.id}>
                        <TableCell>
                          <Button variant="ghost" onClick={() => onOpenFolder(item.path)}>
                            <Folder size={14} />
                            {item.path.split("/").at(-1)}
                          </Button>
                        </TableCell>
                        <TableCell className="table-cell" />
                        <TableCell className="table-cell" />
                        <TableCell />
                        <TableCell className="text-right">
                          {canManage && (
                            <div className="flex items-center justify-end">
                              {folderControls(item.path)}
                              <DocumentTreeFolderMenu
                                folder={item}
                                canDelete={canDelete}
                                onMove={(target) => {
                                  onResetFolderMutation();
                                  onSetFolderAction({ kind: "move", folder: target, path: target.path });
                                }}
                                onArchive={(target) => {
                                  onResetFolderMutation();
                                  onSetFolderAction({ kind: "archive", folder: target, path: target.path });
                                }}
                              />
                            </div>
                          )}
                        </TableCell>
                      </TableRow>
                    ))}
                  {visible.map((doc) => (
                    <TableRow key={doc.id}>
                      <TableCell className="min-w-0 whitespace-normal">
                        <Button
                          variant="link"
                          className="h-auto max-w-full justify-start whitespace-normal px-0 text-left text-xs leading-5"
                          title={doc.title}
                          onClick={() => onOpenDocument(doc.id)}
                        >
                          <FileText size={14} className="shrink-0" />
                          <span className="line-clamp-2 min-w-0 break-words">{doc.title}</span>
                        </Button>
                        <p className="mt-1 break-words text-xs text-muted-foreground">
                          {filtering &&
                            t("knowledge.knowledgeBasePage.message", { value1: knowledgeFolderPath(doc) || t("knowledge.knowledgeBasePage.rootDirectory") })}
                          {doc.contentType === "text/markdown"
                            ? "Markdown"
                            : doc.contentType || t("knowledge.knowledgeBasePage.document")}
                        </p>
                      </TableCell>
                      <TableCell className="text-xs table-cell">{knowledgeSourceLabel(doc, t)}</TableCell>
                      <TableCell className="text-xs table-cell">{labels[knowledgeSyncState(doc)]}</TableCell>
                      <TableCell className="text-xs text-muted-foreground">
                        {knowledgeDate(doc.updatedAt, t)}
                      </TableCell>
                      <TableCell className="text-right">
                        <TableActions>
                          <TableActionButton onClick={() => onOpenDocument(doc.id)}>
                            <Eye aria-hidden="true" />
                            {t("knowledge.knowledgeBasePage.view")}
                          </TableActionButton>
                        </TableActions>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
            {!documentsPending &&
              !documentsError &&
              !visible.length &&
              (filtering || !childFolders.length) && (
                <p className="py-12 text-center text-xs text-muted-foreground">
                  {filtering
                    ? t("knowledge.knowledgeBasePage.noMatchingDocumentsPleaseAdjustYourFilter")
                    : t("knowledge.knowledgeBasePage.theDirectoryIsEmptyUseNextTo")}
                </p>
              )}
          </div>
        </div>
      </div>
    </TabsContent>
  );
}

function FolderBranch({
  folder,
  folders,
  selected,
  onSelect,
  actions,
}: {
  folder: KnowledgeFolder;
  folders: KnowledgeFolder[];
  selected: string;
  onSelect: (path: string) => void;
  actions: (path: string) => ReactNode;
}) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(true);
  const children = folders.filter(
    (item) => item.path.split("/").slice(0, -1).join("/") === folder.path,
  );
  return (
    <DisclosureRoot open={expanded} onOpenChange={setExpanded}>
      <div className="flex min-w-0 items-center">
        {children.length > 0 ? (
          <DisclosureTrigger asChild>
            <Button
              variant="ghost"
              size="icon"
              className="size-6"
              aria-label={t("knowledge.knowledgeBasePage.directory", {
                value1: expanded ? t("knowledge.knowledgeBasePage.collapse") : t("knowledge.knowledgeBasePage.expand"),
                value2: folder.path,
              })}
            >
              <ChevronRight size={13} className={expanded ? "rotate-90" : ""} />
            </Button>
          </DisclosureTrigger>
        ) : (
          <span className="w-6 shrink-0" />
        )}
        <Button
          variant="ghost"
          className="min-w-0 flex-1 justify-start text-xs aria-[current=page]:bg-surface-selected aria-[current=page]:text-console-action"
          aria-current={selected === folder.path ? "page" : undefined}
          title={folder.path}
          onClick={() => onSelect(folder.path)}
        >
          <Folder size={13} className="shrink-0" />
          <span className="truncate">{folder.path.split("/").at(-1)}</span>
        </Button>
        {actions(folder.path)}
      </div>
      {children.length > 0 && (
        <DisclosureContent className="ml-3 border-l border-border pl-1">
          {children.map((item) => (
            <FolderBranch
              key={item.id}
              folder={item}
              folders={folders}
              selected={selected}
              onSelect={onSelect}
              actions={actions}
            />
          ))}
        </DisclosureContent>
      )}
    </DisclosureRoot>
  );
}
