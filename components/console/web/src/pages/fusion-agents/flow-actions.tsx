import { useState } from "react";
import { Activity, Copy, MoreHorizontal, Pause, Pencil, Play, Trash2 } from "lucide-react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { usePermissions } from "../../lib/permissions";
import { useAgentsHref } from "../../components/fusion-agents/primitives";
import { TableMoreButton } from "../../components/ui/table";
import { useI18n } from "../../components/use-i18n";
import { Button } from "../../components/ui/button";
import { Dialog } from "../../components/ui/dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "../../components/ui/dropdown-menu";
import type { FlowDefinition } from "../../lib/fusion-agents/contract";
import { useDeleteFlow, useDuplicateFlow, useFlowCommand } from "../../lib/fusion-agents/mutations";
import { allowedCommands, canRun, type FlowFacts } from "../../lib/fusion-agents/flow-state";

type Target = FlowFacts & Pick<FlowDefinition, "id" | "name" | "createdBy">;

/**
 * 编排的常规操作：列表行与编辑页共用。菜单项由状态机决定。结果由 mutation 统一提示；失败后按钮恢复。
 * current 是编辑页正在编辑的编排：暂停和恢复运行时显式传给 useTransitionFlow，不使用缓存中的乐观草稿。
 */
export function FlowActions({ flow, current, inEditor = false }: { flow: Target; current?: FlowDefinition; inEditor?: boolean }) {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const { canDelete } = usePermissions(workspaceId);
  const allowDelete = canDelete("automation.schedule:delete_any", "automation.schedule:delete_own", flow.createdBy);
  const navigate = useNavigate();
  const href = useAgentsHref();
  const pause = useFlowCommand("pause");
  const resume = useFlowCommand("resume");
  const duplicateFlow = useDuplicateFlow();
  const deleteFlow = useDeleteFlow();
  const [confirm, setConfirm] = useState<"delete" | null>(null);
  const busy = deleteFlow.isPending;
  const name = flow.name || t("agents.flows.untitled");
  const commands = allowedCommands(flow);
  const duplicate = () => duplicateFlow.mutate(flow.id, { onSuccess: (copy) => navigate(href(`flows/${copy.id}`)) });
  const remove = () => deleteFlow.mutate(flow.id, {
    onSuccess: () => {
      setConfirm(null);
      if (inEditor) navigate(href("flows"));
    },
  });
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>{inEditor
          ? <Button variant="outline" size="icon" aria-label={t("agents.flows.moreActions", { name })}><MoreHorizontal className="size-4" aria-hidden="true" /></Button>
          : <TableMoreButton aria-label={t("agents.flows.moreActions", { name })} />}</DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-max min-w-0" onClick={(e) => e.stopPropagation()}>
          <DropdownMenuItem asChild><Link to={href(`runs?flow=${encodeURIComponent(flow.id)}`)} aria-label={t("agents.flows.viewTraces", { name })}><Activity className="size-4" aria-hidden="true" />{t("agents.term.runs")}</Link></DropdownMenuItem>
          {!inEditor && canRun(flow) && <DropdownMenuItem onSelect={() => navigate(href(`flows/${flow.id}`))}><Pencil className="size-4" aria-hidden="true" />{t("agents.action.edit")}</DropdownMenuItem>}
          {commands.includes("pause") && <DropdownMenuItem disabled={pause.isPending} onSelect={() => pause.mutate({ id: flow.id, current })}><Pause className="size-4" aria-hidden="true" />{t("agents.action.pause")}</DropdownMenuItem>}
          {!inEditor && commands.includes("resume") && <DropdownMenuItem disabled={resume.isPending} onSelect={() => resume.mutate({ id: flow.id, current })}><Play className="size-4" aria-hidden="true" />{t("agents.action.resume")}</DropdownMenuItem>}
          <DropdownMenuItem disabled={duplicateFlow.isPending} onSelect={duplicate}><Copy className="size-4" aria-hidden="true" />{t("agents.flows.duplicate")}</DropdownMenuItem>
          {allowDelete.allowed && <><DropdownMenuSeparator />
          <DropdownMenuItem variant="destructive" onSelect={() => setConfirm("delete")}><Trash2 className="size-4" aria-hidden="true" />{t("agents.action.delete")}</DropdownMenuItem></>}
        </DropdownMenuContent>
      </DropdownMenu>
      <Dialog open={confirm === "delete"} title={t("agents.flows.deleteTitle", { name })} onClose={() => setConfirm(null)} busy={busy}
        footer={<div className="flex justify-end gap-2"><Button variant="ghost" onClick={() => setConfirm(null)}>{t("agents.action.cancel")}</Button><Button variant="destructive" disabled={busy} onClick={remove}>{t("agents.action.delete")}</Button></div>}>
        <p className="text-sm">{t("template.lifecycle.deleteBody")}</p>
      </Dialog>
    </>
  );
}
