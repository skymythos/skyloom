import { useRef, useState } from "react";
import { Plus } from "lucide-react";
import type { AutomationRepository } from "../../api/generated/models";
import { useI18n } from "../../components/use-i18n";
import { Button } from "../../components/ui/button";
import type { FlowDefinition } from "../../lib/fusion-agents/contract";
import { FlowWorkMaterialDialog } from "./flow-work-material-dialog";
import { FlowWorkMaterialList, useWorkMaterialCatalog, type WorkMaterialEditing } from "./flow-work-material-list";

type Props = { flow: FlowDefinition; update: (patch: Partial<FlowDefinition>) => void };
const MAX_MATERIALS = 32;

/** 工作资料只更新流程草稿；每个仓库的既有 write 标记随列表原样保存。 */
export function FlowRepositories({ flow, update }: Props) {
  const { t } = useI18n();
  const [editing, setEditing] = useState<WorkMaterialEditing | null>(null);
  const addButton = useRef<HTMLButtonElement>(null);
  const catalog = useWorkMaterialCatalog();
  const repositories = flow.repositories ?? [];
  const atLimit = repositories.length >= MAX_MATERIALS;
  const change = (next: AutomationRepository[]) => update({ repositories: next });
  const save = (repository: AutomationRepository) => {
    if (!editing || (editing.index < 0 && atLimit)) return;
    change(editing.index < 0 ? [...repositories, repository] : repositories.map((item, index) => index === editing.index ? repository : item));
    setEditing(null);
  };
  return (
    <section aria-label={t("agents.flows.workMaterials.title")} className="grid min-w-0 gap-3 pt-5">
      <div className="flex items-start justify-between gap-4">
        <div className="grid gap-1.5">
          <h3 className="text-xs font-medium">{t("agents.flows.workMaterials.title")}<span className="ml-1 font-normal text-muted-foreground">{t("agents.flows.workMaterials.optional")}</span></h3>
          <p className="text-xs leading-5 text-muted-foreground">{t("agents.flows.workMaterials.description")}</p>
        </div>
        <Button ref={addButton} type="button" size="sm" variant="outline" disabled={catalog.loading || catalog.failed || !catalog.available.length || atLimit} onClick={() => setEditing({ index: -1, repository: { url: "" } })}>
          <Plus className="size-3.5" />{t("agents.flows.workMaterials.add")}
        </Button>
      </div>
      {catalog.loading && <p role="status" className="text-xs text-muted-foreground">{t("gitRepositories.catalogLoading")}</p>}
      {catalog.failed && <div role="alert" className="flex items-center gap-2 text-xs text-destructive">{t("agents.flows.workMaterials.connectionsFailed")}<Button type="button" size="sm" variant="link" onClick={catalog.retry}>{t("common.retry")}</Button></div>}
      {!catalog.loading && !catalog.failed && !catalog.available.length && <p className="text-xs text-muted-foreground">{t("agents.flows.workMaterials.setupRequired")}</p>}
      {atLimit && <p className="text-xs text-muted-foreground">{t("agents.flows.workMaterials.limit", { count: MAX_MATERIALS })}</p>}
      <FlowWorkMaterialList repositories={repositories} catalog={catalog.catalog.repositories} ready={catalog.ready} onEdit={setEditing} onRemove={(index) => change(repositories.filter((_, current) => current !== index))} />
      {editing && <FlowWorkMaterialDialog editing={editing} repositories={repositories} fallbackFocusRef={addButton} onSave={save} onClose={() => setEditing(null)} {...catalog} />}
    </section>
  );
}
