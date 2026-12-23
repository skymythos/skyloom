import { RefreshCw } from "lucide-react";
import type {
  GitConnector,
  GitRemoteRepository,
  GitRemoteBranch,
} from "../lib/types";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { ComboboxControl } from "./ui/combobox";

type CatalogState = {
  isLoading: boolean;
  isFetching: boolean;
  isError: boolean;
  refetch: () => unknown;
};
type Props = {
  authorizedGitConnectors: GitConnector[];
  repositoriesQuery: CatalogState & { repositories: GitRemoteRepository[] };
  selectedRepository?: GitRemoteRepository;
  branchesQuery: CatalogState & { data?: GitRemoteBranch[] };
  branch: string;
  onRepositoryChange: (repository: GitRemoteRepository) => void;
  onBranchChange: (branch: string) => void;
};

/** Task 与 Automation 共用仓库、分支的搜索选择和刷新入口。 */
export function RepositoryBranchFields({
  authorizedGitConnectors,
  repositoriesQuery,
  selectedRepository,
  branchesQuery,
  branch,
  onRepositoryChange,
  onBranchChange,
}: Props) {
  const { t } = useI18n();
  const repositories = repositoriesQuery.repositories;
  const branches = branchesQuery.data ?? [];
  const fieldClass = "grid min-w-0 gap-1.5 text-xs font-medium text-foreground";
  return (
    <div className="grid gap-2.5 grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
      <div data-task-field="repository" className={fieldClass}>
        <span>{t("workflow.interface.repository")}</span>
        <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_2.25rem] gap-2">
          <ComboboxControl
            ariaLabel={t("workflow.interface.repository")}
            value={
              selectedRepository
                ? `${selectedRepository.connectorId}:${selectedRepository.cloneUrl}`
                : ""
            }
            placeholder={
              repositoriesQuery.isLoading
                ? t("task.createTaskPage.loadingRepositories")
                : t("task.createTaskPage.selectRepository")
            }
            searchPlaceholder={t("task.createTaskPage.searchRepositories")}
            emptyText={t("task.createTaskPage.noMatchingRepository")}
            options={repositories.map((item) => ({
              value: `${item.connectorId}:${item.cloneUrl}`,
              label: `${authorizedGitConnectors.length > 1 ? `${authorizedGitConnectors.find((connector) => connector.id === item.connectorId)?.name} · ` : ""}${item.fullName}${item.private ? t("task.createTaskPage.privateSuffix") : ""}`,
            }))}
            disabled={
              authorizedGitConnectors.length === 0 ||
              (repositories.length === 0 && repositoriesQuery.isLoading)
            }
            onChange={(value) => {
              const item = repositories.find(
                (entry) => `${entry.connectorId}:${entry.cloneUrl}` === value,
              );
              if (item) {
                onRepositoryChange(item);
              }
            }}
          />
          <Button
            variant="outline"
            size="icon"
            type="button"
            aria-label={t("task.createTaskPage.refreshRepositories")}
            disabled={
              authorizedGitConnectors.length === 0 ||
              repositoriesQuery.isFetching
            }
            onClick={() => void repositoriesQuery.refetch()}
          >
            <RefreshCw
              size={15}
              className={repositoriesQuery.isFetching ? "animate-spin" : ""}
            />
          </Button>
        </div>
      </div>
      <div data-task-field="base-branch" className={fieldClass}>
        <span>{t("workflow.interface.baseBranch")}</span>
        <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_2.25rem] gap-2">
          <ComboboxControl
            ariaLabel={t("workflow.interface.baseBranch")}
            value={branch}
            placeholder={
              branchesQuery.isLoading
                ? t("task.createTaskPage.loadingBranches2")
                : t("task.createTaskPage.selectBaseBranch")
            }
            searchPlaceholder={t("task.createTaskPage.searchBranches")}
            emptyText={t("task.createTaskPage.noMatchingBranch")}
            options={branches.map((item) => ({
              value: item.name,
              label: `${item.name}${item.protected ? t("task.createTaskPage.protectedSuffix") : ""}`,
            }))}
            disabled={
              !selectedRepository ||
              branchesQuery.isLoading ||
              branchesQuery.isError
            }
            onChange={onBranchChange}
          />
          <Button
            variant="outline"
            size="icon"
            type="button"
            aria-label={t("task.createTaskPage.refreshBranches")}
            disabled={!selectedRepository || branchesQuery.isFetching}
            onClick={() => void branchesQuery.refetch()}
          >
            <RefreshCw
              size={15}
              className={branchesQuery.isFetching ? "animate-spin" : ""}
            />
          </Button>
        </div>
      </div>
    </div>
  );
}
