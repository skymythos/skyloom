import { FolderGit2, MessageCircle, RotateCcw, Settings, Trash2 } from "lucide-react";
import type { ChatProject } from "../api/chat-projects";
import type { ChatConversation } from "../lib/types";
import { cn } from "../lib/utils";
import { PageSearch, PageState } from "./product/page";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Dialog } from "./ui/dialog";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";
import { useI18n } from "./use-i18n";

export type ArchiveTab = "all" | "quick" | "projects";
export type ProjectWithPurgeState = ChatProject & { purgeState?: "purging" | "failed"; purgeError?: string };
export type PendingArchiveDelete =
  | { mode: "single"; item: ArchiveItem }
  | { mode: "batch"; items: ArchiveItem[] };

export function buildArchiveItems(
  archivedConversations: ChatConversation[],
  archivedProjects: ProjectWithPurgeState[],
  noPreviewText: string,
): ArchiveItem[] {
  const quickItems: ArchiveItem[] = archivedConversations.map((conversation) => {
    const preview = conversation.lastMessagePreview?.trim() ?? "";
    return {
      kind: "quick",
      key: `quick:${conversation.id}`,
      id: conversation.id,
      title: conversation.title,
      subtitle: preview || noPreviewText,
      hasPreview: preview.length > 0,
      updatedAt: conversation.updatedAt,
      conversation,
      restorable: true,
    };
  });
  const projectItems: ArchiveItem[] = archivedProjects.map((project) => ({
    kind: "project",
    key: `project:${project.id}`,
    id: project.id,
    title: project.name,
    subtitle: project.rootPath || "",
    updatedAt: project.updatedAt,
    project,
    purgeState: project.purgeState,
    restorable: project.purgeState !== "purging" && project.purgeState !== "failed",
  }));
  return [...quickItems, ...projectItems].sort((a, b) => {
    const diff = Date.parse(b.updatedAt || "0") - Date.parse(a.updatedAt || "0");
    return diff !== 0 ? diff : a.id.localeCompare(b.id);
  });
}

export function SkybotArchiveDeleteDialog({
  pending,
  busy,
  onCancel,
  onConfirm,
}: {
  pending: PendingArchiveDelete;
  busy: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  const { t } = useI18n();
  const description =
    pending.mode === "single"
      ? t("chat.archive.confirmDeleteSingleDescription", { name: pending.item.title })
      : t("chat.archive.confirmDeleteBatchDescription", { count: pending.items.length });
  return (
    <Dialog
      open
      title={t("chat.archive.confirmDeleteTitle")}
      busy={busy}
      closeDisabled={busy}
      onClose={() => !busy && onCancel()}
      footer={
        <>
          <Button type="button" variant="outline" data-dialog-cancel="" disabled={busy} onClick={onCancel}>
            {t("chat.archive.cancelDeleteAction")}
          </Button>
          <Button type="button" variant="destructive" disabled={busy} onClick={onConfirm}>
            {t("chat.archive.confirmDeleteAction")}
          </Button>
        </>
      }
    >
      <p className="m-0 text-sm leading-6 text-muted-foreground">{description}</p>
    </Dialog>
  );
}

export type ArchiveItem =
  | {
      kind: "quick";
      key: string;
      id: string;
      title: string;
      subtitle: string;
      hasPreview: boolean;
      updatedAt: string;
      conversation: ChatConversation;
      restorable: true;
    }
  | {
      kind: "project";
      key: string;
      id: string;
      title: string;
      subtitle: string;
      updatedAt: string;
      project: ProjectWithPurgeState;
      purgeState?: "purging" | "failed";
      restorable: boolean;
    };

function formatArchiveTimestamp(value: string, en: boolean): string {
  const parsed = Date.parse(value);
  if (!Number.isFinite(parsed)) return "";
  return new Intl.DateTimeFormat(en ? "en-US" : "zh-CN", {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  }).format(parsed);
}

function clearButtonLabel(
  t: ReturnType<typeof useI18n>["t"],
  tab: ArchiveTab,
  hasSearch: boolean,
  count: number,
): string {
  if (hasSearch) return t("chat.archive.deleteFiltered", { count });
  if (tab === "quick") return t("chat.archive.clearQuick", { count });
  if (tab === "projects") return t("chat.archive.clearProjects", { count });
  return t("chat.archive.clearAll", { count });
}

export function SkybotArchiveControls({
  tab,
  onTabChange,
  search,
  onSearchChange,
  counts,
  visibleCount,
  selectedCount,
  restorableSelectedCount,
  allVisibleSelected,
  someVisibleSelected,
  busy,
  onToggleAll,
  onClearSelection,
  onRestoreSelected,
  onDeleteSelected,
  onDeleteAllVisible,
}: {
  tab: ArchiveTab;
  onTabChange: (tab: ArchiveTab) => void;
  search: string;
  onSearchChange: (value: string) => void;
  counts: { all: number; quick: number; projects: number };
  visibleCount: number;
  selectedCount: number;
  restorableSelectedCount: number;
  allVisibleSelected: boolean;
  someVisibleSelected: boolean;
  busy: boolean;
  onToggleAll: () => void;
  onClearSelection: () => void;
  onRestoreSelected: () => void;
  onDeleteSelected: () => void;
  onDeleteAllVisible: () => void;
}) {
  const { t } = useI18n();
  const checkedState: boolean | "indeterminate" = allVisibleSelected
    ? true
    : someVisibleSelected
      ? "indeterminate"
      : false;
  const hasSearch = search.trim().length > 0;

  return (
    <div className="grid gap-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Tabs value={tab} onValueChange={(value) => onTabChange(value as ArchiveTab)}>
          <TabsList variant="segmented">
            <TabsTrigger value="all">{t("chat.archive.tabAll", { count: counts.all })}</TabsTrigger>
            <TabsTrigger value="quick">{t("chat.archive.tabQuick", { count: counts.quick })}</TabsTrigger>
            <TabsTrigger value="projects">{t("chat.archive.tabProjects", { count: counts.projects })}</TabsTrigger>
          </TabsList>
        </Tabs>
        <div className="flex min-w-0 items-center gap-2">
          <PageSearch
            label={t("chat.archive.searchPlaceholder")}
            placeholder={t("chat.archive.searchPlaceholder")}
            value={search}
            onChange={(event) => onSearchChange(event.target.value)}
          />
          {hasSearch && (
            <Button type="button" variant="ghost" size="sm" onClick={() => onSearchChange("")}>
              {t("chat.projectArchive.clearSearch")}
            </Button>
          )}
        </div>
      </div>
      <div
        data-slot="skybot-archive-toolbar"
        className="flex min-h-11 flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-surface-subtle px-3 py-1.5"
      >
        <div className="flex items-center gap-3">
          <Checkbox
            checked={checkedState}
            disabled={visibleCount === 0 || busy}
            aria-label={t("chat.archive.selectAll")}
            onCheckedChange={onToggleAll}
          />
          {selectedCount > 0 ? (
            <>
              <span className="text-xs font-medium text-foreground">
                {t("chat.archive.selectedCount", { count: selectedCount })}
              </span>
              <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={onClearSelection}>
                {t("chat.archive.clearSelection")}
              </Button>
            </>
          ) : (
            <span className="text-xs text-muted-foreground">
              {t("chat.archive.totalCount", { count: visibleCount })}
            </span>
          )}
        </div>
        <div className="flex items-center gap-2">
          {selectedCount > 0 ? (
            <>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={busy || restorableSelectedCount === 0}
                onClick={onRestoreSelected}
              >
                {t("chat.archive.batchRestore", { count: restorableSelectedCount })}
              </Button>
              <Button
                type="button"
                variant="destructive"
                size="sm"
                disabled={busy}
                onClick={onDeleteSelected}
              >
                {t("chat.archive.batchDelete", { count: selectedCount })}
              </Button>
            </>
          ) : (
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="border-destructive/30 text-destructive hover:bg-destructive-soft hover:text-destructive"
              disabled={visibleCount === 0 || busy}
              onClick={onDeleteAllVisible}
            >
              {clearButtonLabel(t, tab, hasSearch, visibleCount)}
            </Button>
          )}
        </div>
      </div>
    </div>
  );
}

export function SkybotArchiveRows({
  items,
  selectedKeys,
  busy,
  pendingRowKey,
  hasSearch,
  onClearSearch,
  onToggleRow,
  onRestoreSingle,
  onDeleteSingle,
  onOpenProjectSettings,
}: {
  items: ArchiveItem[];
  selectedKeys: Set<string>;
  busy: boolean;
  pendingRowKey: string | null;
  hasSearch: boolean;
  onClearSearch: () => void;
  onToggleRow: (key: string, index: number, shiftKey: boolean) => void;
  onRestoreSingle: (item: ArchiveItem) => void;
  onDeleteSingle: (item: ArchiveItem) => void;
  onOpenProjectSettings: (project: ProjectWithPurgeState) => void;
}) {
  const { t, language } = useI18n();
  const en = language === "en";

  if (items.length === 0) {
    return (
      <PageState
        kind="empty"
        title={t(hasSearch ? "chat.archive.noMatchTitle" : "chat.archive.emptyTitle")}
        description={t(hasSearch ? "chat.archive.noMatchDescription" : "chat.archive.emptyDescription")}
        action={
          hasSearch ? (
            <Button type="button" variant="outline" size="sm" onClick={onClearSearch}>
              {t("chat.projectArchive.clearSearch")}
            </Button>
          ) : undefined
        }
      />
    );
  }

  return (
    <div className="grid gap-2" role="region" aria-label={t("chat.archive.title")}>
      {items.map((item, index) => (
        <SkybotArchiveRowCard
          key={item.key}
          item={item}
          index={index}
          en={en}
          selected={selectedKeys.has(item.key)}
          busy={busy || pendingRowKey === item.key}
          onToggle={(shiftKey) => onToggleRow(item.key, index, shiftKey)}
          onRestore={() => onRestoreSingle(item)}
          onDelete={() => onDeleteSingle(item)}
          onSettings={item.kind === "project" ? () => onOpenProjectSettings(item.project) : undefined}
        />
      ))}
    </div>
  );
}

function SkybotArchiveRowCard({
  item,
  en,
  selected,
  busy,
  onToggle,
  onRestore,
  onDelete,
  onSettings,
}: {
  item: ArchiveItem;
  index: number;
  en: boolean;
  selected: boolean;
  busy: boolean;
  onToggle: (shiftKey: boolean) => void;
  onRestore: () => void;
  onDelete: () => void;
  onSettings?: () => void;
}) {
  const { t } = useI18n();
  const Icon = item.kind === "quick" ? MessageCircle : FolderGit2;
  const deleteLabel =
    item.kind === "project" && item.purgeState === "failed"
      ? t("chat.archive.resumePurge")
      : t("chat.archive.deleteNamed", { name: item.title });

  return (
    <div
      data-slot="skybot-archive-row"
      data-selected={selected || undefined}
      onClick={(event) => {
        if (!busy) onToggle(event.shiftKey);
      }}
      className={cn(
        "flex min-w-0 cursor-pointer items-center gap-3 rounded-lg border px-4 py-3 transition-colors",
        selected
          ? "border-border-strong bg-surface-selected"
          : "border-border bg-surface-raised hover:bg-surface-subtle",
      )}
    >
      <div className="flex shrink-0 items-center" onClick={(event) => event.stopPropagation()}>
        <Checkbox
          checked={selected}
          disabled={busy}
          aria-label={t("chat.archive.rowCheckboxLabel", { name: item.title })}
          onClick={(event) => {
            event.stopPropagation();
            if (!busy) onToggle(event.shiftKey);
          }}
        />
      </div>
      <div className="grid size-8 shrink-0 place-items-center rounded-md bg-muted text-muted-foreground">
        <Icon className="size-4" aria-hidden />
      </div>
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          <span className="truncate text-sm font-medium text-foreground">{item.title}</span>
          <Badge tone={item.kind === "quick" ? "muted" : "default"}>
            {t(item.kind === "quick" ? "chat.archive.quickBadge" : "chat.archive.projectBadge")}
          </Badge>
          {item.kind === "project" && item.purgeState === "purging" && (
            <Badge tone="warning">{t("chat.archive.purgingBadge")}</Badge>
          )}
          {item.kind === "project" && item.purgeState === "failed" && (
            <Badge tone="destructive">{t("chat.archive.purgeFailedBadge")}</Badge>
          )}
          {item.updatedAt && (
            <time dateTime={item.updatedAt} className="text-2xs tabular-nums text-muted-foreground">
              {formatArchiveTimestamp(item.updatedAt, en)}
            </time>
          )}
        </div>
        <p
          className={cn(
            "mt-0.5 truncate text-xs",
            item.kind === "quick" && !item.hasPreview ? "text-muted-foreground" : "text-muted-foreground",
          )}
        >
          {item.subtitle || (item.kind === "quick" ? t("chat.archive.noPreview") : "")}
        </p>
      </div>
      <div className="flex shrink-0 items-center gap-1" onClick={(event) => event.stopPropagation()}>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={busy || !item.restorable}
          title={
            item.kind === "project" && !item.restorable
              ? t(item.purgeState === "purging" ? "chat.projectArchive.purgeInProgress" : "chat.projectArchive.purgeFailed")
              : undefined
          }
          aria-label={t("chat.archive.restoreNamed", { name: item.title })}
          onClick={onRestore}
        >
          <RotateCcw className="size-3.5" aria-hidden />
          {t("chat.archive.restore")}
        </Button>
        {onSettings && (
          <Button
            type="button"
            variant="ghost"
            size="icon"
            disabled={busy}
            aria-label={t("chat.archive.settingsNamed", { name: item.title })}
            title={t("chat.archive.settingsNamed", { name: item.title })}
            onClick={onSettings}
          >
            <Settings className="size-4" aria-hidden />
          </Button>
        )}
        <Button
          type="button"
          variant="ghost"
          size="icon"
          className="text-muted-foreground hover:bg-destructive-soft hover:text-destructive"
          disabled={busy}
          aria-label={deleteLabel}
          title={deleteLabel}
          onClick={onDelete}
        >
          <Trash2 className="size-4" aria-hidden />
        </Button>
      </div>
    </div>
  );
}
