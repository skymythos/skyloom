import { useQuery } from "@tanstack/react-query";
import { FileCode2, FolderGit2, Pencil, X } from "lucide-react";
import type { AutomationRepository } from "../../api/generated/models";
import { useI18n } from "../../components/use-i18n";
import { Button } from "../../components/ui/button";
import { getUserGitCredentials, listGitConnectors } from "../../lib/http-api";
import type { GitConnector, GitRemoteRepository } from "../../lib/types";
import { useGitRepositories } from "../../lib/use-git-repositories";

export type WorkMaterialEditing = { index: number; repository: AutomationRepository };

/** 仓库地址归一化：忽略结尾斜杠、.git 后缀和大小写。 */
export const materialKey = (value: string) => value.replace(/\/$/, "").replace(/\.git$/, "").toLowerCase();

/** 连接站点必须是官方 GitHub；baseUrl 不能复用仓库地址归一化，否则会误放行 github.com.git。 */
const githubHost = (value: string) => value.replace(/\/$/, "").toLowerCase() === "https://github.com";

/** 列表展示用仓库名；不是 GitHub 地址时保留原值。 */
const materialName = (value: string) => value.replace(/^https:\/\/github\.com\//, "").replace(/\.git$/, "");

/** 已绑定的仓库是否仍在当前可用目录中。 */
export function materialSelected(repository: AutomationRepository, catalog: GitRemoteRepository[]) {
  return catalog.find((item) => materialKey(item.cloneUrl) === materialKey(repository.url) && (!repository.connectorId || item.connectorId === repository.connectorId));
}

/** 工作资料使用的代码连接与仓库目录；失败、加载和重试由调用方统一展示。 */
export function useWorkMaterialCatalog() {
  const connectors = useQuery({ queryKey: ["git-connectors", "available"], queryFn: listGitConnectors, retry: false });
  const credentials = useQuery({ queryKey: ["user", "git-credentials"], queryFn: () => getUserGitCredentials(), retry: false });
  const available = (connectors.data ?? []).filter((connector) => connector.enabled && connector.provider === "github" && githubHost(connector.baseUrl) && credentials.data?.some((credential) => credential.connectorId === connector.id && credential.configured));
  const catalog = useGitRepositories(available);
  const loading = connectors.isPending || credentials.isPending;
  const failed = connectors.isError || credentials.isError;
  const ready = !loading && !failed && !catalog.isLoading && !catalog.isError;
  const retry = () => { void connectors.refetch(); void credentials.refetch(); void catalog.refetch(); };
  return { available, catalog, loading, failed, ready, retry };
}

export function FlowWorkMaterialList({ repositories, catalog, ready, onEdit, onRemove }: {
  repositories: AutomationRepository[];
  catalog: GitRemoteRepository[];
  ready: boolean;
  onEdit: (editing: WorkMaterialEditing) => void;
  onRemove: (index: number) => void;
}) {
  if (!repositories.length) return <WorkMaterialEmpty />;
  return (
    <ul className="divide-y divide-border border-y border-border">
      {repositories.map((repository, index) => (
        <FlowWorkMaterialRow key={`${repository.url}:${index}`} repository={repository} unavailable={ready && !materialSelected(repository, catalog)}
          onEdit={() => onEdit({ index, repository: { ...repository } })} onRemove={() => onRemove(index)} />
      ))}
    </ul>
  );
}

function FlowWorkMaterialRow({ repository, unavailable, onEdit, onRemove }: {
  repository: AutomationRepository;
  unavailable: boolean;
  onEdit: () => void;
  onRemove: () => void;
}) {
  const { t } = useI18n();
  const name = materialName(repository.url);
  const branch = repository.baseBranch || t("agents.flows.workMaterials.defaultBranch");
  return (
    <li className="flex min-w-0 items-center gap-3 py-3">
      <FileCode2 className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      <div className="grid min-w-0 flex-1 gap-1">
        <p className="truncate text-sm font-medium" title={repository.url}>{name}</p>
        <p className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
          <span>{t("agents.flows.workMaterials.kind")}</span>
          <span>{t("agents.flows.workMaterials.branch", { branch })}</span>
          {unavailable && <span className="text-destructive">{t("agents.flows.workMaterials.unavailable")}</span>}
        </p>
      </div>
      <Button type="button" size="sm" variant="ghost" aria-label={t("agents.flows.workMaterials.editNamed", { name })} onClick={onEdit}>
        <Pencil className="size-3.5" />{t("agents.flows.workMaterials.edit")}
      </Button>
      <Button type="button" size="icon" variant="ghost" aria-label={t("agents.flows.workMaterials.removeNamed", { name })} onClick={onRemove}>
        <X className="size-4" />
      </Button>
    </li>
  );
}

function WorkMaterialEmpty() {
  const { t } = useI18n();
  return (
    <div className="flex items-center gap-3 border-l-2 border-border py-3 pl-3 text-xs text-muted-foreground">
      <FolderGit2 className="size-4 shrink-0" aria-hidden="true" />
      <p>{t("agents.flows.workMaterials.empty")}</p>
    </div>
  );
}

/** 目录与连接状态：页面只负责加载、失败和重试，保存仍只写仓库地址、分支和既有写入标记。 */
export type WorkMaterialCatalog = {
  available: GitConnector[];
  catalog: { repositories: GitRemoteRepository[]; isLoading: boolean; isFetching: boolean; isError: boolean; refetch: () => unknown };
  loading: boolean;
  failed: boolean;
  ready: boolean;
  retry: () => void;
};
