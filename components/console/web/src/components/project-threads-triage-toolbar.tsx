import { Plus } from "lucide-react";
import type { TriageCounts, TriageFilterChip, TriageLayout } from "../lib/project-thread-triage";
import { cn } from "../lib/utils";
import { PageSearch } from "./product/page";
import { Button } from "./ui/button";
import { SelectControl } from "./ui/select";
import { ToggleGroup, ToggleGroupItem } from "./ui/toggle-group";
import { useI18n } from "./use-i18n";

const chipItems: Array<{ id: TriageFilterChip; labelKey: `chat.threadHub.triage.chip${string}` }> = [
  { id: "all", labelKey: "chat.threadHub.triage.chipAll" },
  { id: "action", labelKey: "chat.threadHub.triage.chipAction" },
  { id: "running", labelKey: "chat.threadHub.triage.chipRunning" },
  { id: "review", labelKey: "chat.threadHub.triage.chipReview" },
  { id: "blocked", labelKey: "chat.threadHub.triage.chipBlocked" },
  { id: "discussion", labelKey: "chat.threadHub.triage.chipDiscussion" },
  { id: "archived", labelKey: "chat.threadHub.triage.chipArchived" },
];

type RepoOption = { path: string; name: string };

type Props = {
  chip: TriageFilterChip;
  counts: TriageCounts;
  layout: TriageLayout;
  search: string;
  repository: string;
  repositories: RepoOption[];
  batchMode: boolean;
  selectedBatchCount: number;
  batchBusy?: boolean;
  onChipChange: (chip: TriageFilterChip) => void;
  onLayoutChange: (layout: TriageLayout) => void;
  onSearchChange: (value: string) => void;
  onRepositoryChange: (value: string) => void;
  onResetFilters: () => void;
  onToggleBatchMode: () => void;
  onBatchArchive: () => void;
  onBatchCleanup: () => void;
  onClearBatch: () => void;
  onNewDiscussion?: () => void;
};

export function ProjectThreadsTriageToolbar({
  chip,
  counts,
  layout,
  search,
  repository,
  repositories,
  batchMode,
  selectedBatchCount,
  batchBusy = false,
  onChipChange,
  onLayoutChange,
  onSearchChange,
  onRepositoryChange,
  onResetFilters,
  onToggleBatchMode,
  onBatchArchive,
  onBatchCleanup,
  onClearBatch,
  onNewDiscussion,
}: Props) {
  const { t } = useI18n();
  const hasFilters = Boolean(search.trim() || repository !== "all" || chip !== "all");
  const repoOptions = [
    { value: "all", label: t("chat.threads.filter.allRepositories") },
    ...repositories.map((repo) => ({ value: repo.path, label: repo.name })),
  ];

  return (
    <div data-slot="triage-toolbar" className="shrink-0 space-y-2 border-b border-border bg-background px-5 py-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div role="group" aria-label={t("chat.threads.filters")} className="flex flex-wrap items-center gap-1" data-slot="triage-filter-chips">
          {chipItems.map((item) => {
            const active = chip === item.id;
            const count = counts[item.id];
            return (
              <Button
                key={item.id}
                type="button"
                size="xs"
                variant="ghost"
                aria-pressed={active}
                className={cn(
                  "h-7 gap-1.5 px-2.5 text-xs font-normal text-console-secondary",
                  active && "bg-surface-selected font-semibold text-console-action hover:bg-surface-selected",
                )}
                onClick={() => onChipChange(item.id)}
              >
                <span>{t(item.labelKey as "chat.threadHub.triage.chipAll")}</span>
                <span className="tabular-nums opacity-70">{count}</span>
              </Button>
            );
          })}
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <ToggleGroup
            type="single"
            variant="segmented"
            aria-label={t("chat.threadHub.triage.layoutLabel")}
            value={layout}
            onValueChange={(next) => {
              if (next === "list" || next === "kanban" || next === "pr") onLayoutChange(next);
            }}
            className="h-8 p-0.5"
          >
            <ToggleGroupItem value="list" className="h-7 px-2.5 text-xs">{t("chat.threadHub.triage.layoutList")}</ToggleGroupItem>
            <ToggleGroupItem value="kanban" className="h-7 px-2.5 text-xs">{t("chat.threadHub.triage.layoutKanban")}</ToggleGroupItem>
            <ToggleGroupItem value="pr" className="h-7 px-2.5 text-xs">{t("chat.threadHub.triage.layoutPr")}</ToggleGroupItem>
          </ToggleGroup>

          <Button
            type="button"
            size="sm"
            variant={batchMode ? "secondary" : "outline"}
            aria-pressed={batchMode}
            className={cn(batchMode && "border-console-action bg-surface-selected text-console-action")}
            onClick={onToggleBatchMode}
          >
            {t(batchMode ? "chat.threadHub.triage.batchExit" : "chat.threadHub.triage.batchEnter")}
          </Button>

          {onNewDiscussion && (
            <Button type="button" size="sm" variant="default" onClick={onNewDiscussion}>
              <Plus className="size-3.5" aria-hidden="true" />
              <span>{t("chat.threadHub.triage.newDiscussion")}</span>
            </Button>
          )}
        </div>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
          <PageSearch
            label={t("chat.threads.search")}
            placeholder={t("chat.threadHub.triage.searchPlaceholder")}
            value={search}
            onChange={(event) => onSearchChange(event.target.value)}
            className="w-64"
          />
          <div className="w-44 shrink-0">
            <SelectControl
              ariaLabel={t("chat.threads.filter.repository")}
              value={repository}
              placeholder={t("chat.threads.filter.allRepositories")}
              options={repoOptions}
              onChange={onRepositoryChange}
              triggerClassName="text-xs"
            />
          </div>
          {hasFilters && (
            <Button type="button" size="xs" variant="ghost" onClick={onResetFilters}>
              {t("chat.threads.clearFilters")}
            </Button>
          )}
        </div>
        <span className="text-2xs text-muted-foreground">{t("chat.threadHub.triage.keyboardHint")}</span>
      </div>

      {batchMode && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border bg-surface-subtle px-3 py-1.5 text-xs" data-slot="triage-batch-bar">
          <span className="font-medium text-foreground">{t("chat.threadHub.triage.batchSelected", { count: selectedBatchCount })}</span>
          <div className="flex flex-wrap items-center gap-1.5">
            <Button type="button" size="xs" variant="outline" disabled={!selectedBatchCount || batchBusy} onClick={onBatchArchive}>
              {t("chat.threadHub.triage.batchArchive")}
            </Button>
            <Button type="button" size="xs" variant="outline" disabled={!selectedBatchCount || batchBusy} onClick={onBatchCleanup}>
              {t("chat.threadHub.triage.batchCleanup")}
            </Button>
            <Button type="button" size="xs" variant="ghost" disabled={batchBusy} onClick={onClearBatch}>
              {t("chat.threadHub.triage.batchClear")}
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}
