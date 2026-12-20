import { useQuery } from "@tanstack/react-query";
import { useState, type RefObject } from "react";
import type { AutomationRepository } from "../../api/generated/models";
import { RepositoryBranchFields } from "../../components/repository-branch-fields";
import { useI18n } from "../../components/use-i18n";
import { Button } from "../../components/ui/button";
import { Dialog } from "../../components/ui/dialog";
import { listGitBranches } from "../../lib/http-api";
import type { GitRemoteRepository } from "../../lib/types";
import { materialKey, materialSelected, type WorkMaterialCatalog, type WorkMaterialEditing } from "./flow-work-material-list";

/** 比较重复时使用最终生效的分支：显式分支优先，否则取目录中的仓库默认分支。 */
function resolvedBranch(repository: AutomationRepository, catalog: GitRemoteRepository[]) {
  return repository.baseBranch || materialSelected(repository, catalog)?.defaultBranch || "";
}

type Props = WorkMaterialCatalog & {
  editing: WorkMaterialEditing;
  repositories: AutomationRepository[];
  fallbackFocusRef: RefObject<HTMLButtonElement | null>;
  onSave: (repository: AutomationRepository) => void;
  onClose: () => void;
};

/**
 * 只编辑本地草稿：确认后由调用方更新父流程草稿，取消不更新父草稿。
 * 既有仓库不在当前目录时保留原绑定并显示地址，保存保持禁用，避免静默替换。
 */
export function FlowWorkMaterialDialog({ editing, repositories, fallbackFocusRef, onSave, onClose, ...catalogState }: Props) {
  const { t } = useI18n();
  const [draft, setDraft] = useState<AutomationRepository>(editing.repository);
  const selected = materialSelected(draft, catalogState.catalog.repositories);
  const branches = useQuery({ queryKey: ["git-branches", selected?.connectorId, selected?.fullName], queryFn: () => listGitBranches(selected!.connectorId, selected!.fullName), enabled: Boolean(selected), retry: false });
  const unavailable = catalogState.ready && Boolean(draft.url) && !selected;
  const branch = draft.baseBranch || selected?.defaultBranch || "";
  const duplicate = Boolean(draft.url) && repositories.some((item, index) => index !== editing.index && materialKey(item.url) === materialKey(draft.url) && resolvedBranch(item, catalogState.catalog.repositories) === branch);
  const canSave = catalogState.ready && Boolean(selected && branch) && !branches.isPending && !branches.isError && !duplicate && !unavailable;
  const title = t(editing.index < 0 ? "agents.flows.workMaterials.dialogAddTitle" : "agents.flows.workMaterials.dialogEditTitle");
  return (
    <Dialog open title={title} fallbackFocusRef={fallbackFocusRef} onClose={onClose}
      footer={<>
        <Button type="button" variant="outline" onClick={onClose}>{t("agents.action.cancel")}</Button>
        <Button type="button" disabled={!canSave} onClick={() => onSave(draft)}>{t(editing.index < 0 ? "agents.flows.workMaterials.addConfirm" : "agents.flows.workMaterials.saveConfirm")}</Button>
      </>}>
      <div className="grid gap-5">
        <p className="text-xs leading-5 text-muted-foreground">{t("agents.flows.workMaterials.dialogIntro")}</p>
        <CatalogFailure state={catalogState} />
        <RepositoryBranchFields authorizedGitConnectors={catalogState.available} repositoriesQuery={catalogState.catalog} selectedRepository={selected} branchesQuery={branches}
          branch={branch}
          onRepositoryChange={(item) => setDraft({ ...draft, connectorId: item.connectorId, url: item.cloneUrl, baseBranch: item.defaultBranch })}
          onBranchChange={(baseBranch) => setDraft({ ...draft, baseBranch })} />
        {unavailable && <UnavailableBinding url={draft.url} />}
        {branches.isError && <BranchFailure onRetry={() => void branches.refetch()} />}
        {duplicate && <p role="alert" className="text-xs text-destructive">{t("agents.flows.workMaterials.duplicate")}</p>}
      </div>
    </Dialog>
  );
}

function CatalogFailure({ state }: { state: WorkMaterialCatalog }) {
  const { t } = useI18n();
  if (state.loading) return <p role="status" className="text-xs text-muted-foreground">{t("gitRepositories.catalogLoading")}</p>;
  if (!state.failed && !state.catalog.isError) return null;
  return (
    <div role="alert" className="flex items-center gap-2 text-xs text-destructive">
      {t(state.failed ? "agents.flows.workMaterials.connectionsFailed" : "agents.flows.workMaterials.catalogFailed")}
      <Button type="button" size="sm" variant="link" onClick={state.retry}>{t("agents.flows.workMaterials.retryCatalog")}</Button>
    </div>
  );
}

function UnavailableBinding({ url }: { url: string }) {
  const { t } = useI18n();
  return <div className="grid gap-1"><p className="break-all text-xs text-muted-foreground">{url}</p><p role="alert" className="text-xs text-destructive">{t("agents.flows.workMaterials.unavailableHint")}</p></div>;
}

function BranchFailure({ onRetry }: { onRetry: () => void }) {
  const { t } = useI18n();
  return <div role="alert" className="flex items-center gap-2 text-xs text-destructive">{t("agents.flows.workMaterials.branchFailed")}<Button type="button" size="sm" variant="link" onClick={onRetry}>{t("agents.flows.workMaterials.retryBranches")}</Button></div>;
}
