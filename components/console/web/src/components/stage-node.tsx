import { useI18n } from "./use-i18n";
import { translate, type Translator } from "../lib/i18n";
import "@xyflow/react/dist/style.css";
import { Check, Circle, LoaderCircle, RotateCcw, X } from "lucide-react";
import { Handle, Position, type Node, type NodeProps } from "@xyflow/react";
import { cn } from "../lib/utils";
import type { StageStatus } from "../lib/types";

interface StageNodeData extends Record<string, unknown> { title: string; status: StageStatus; selected: boolean; sequence: number; }
export type StageFlowNode = Node<StageNodeData, "stage">;
function statusMeta(t: Translator = (key, values) => translate("zh-CN", key, values)) { return { pending: { label: t("workflow.stageNode.waitingToRun"), icon: Circle }, running: { label: t("workflow.executionDagPresentation.running"), icon: LoaderCircle }, completed: { label: t("environment.agentEnvironmentOnboarding.completed"), icon: Check }, failed: { label: t("workflow.stageNode.executionFailed"), icon: X }, superseded: { label: t("workflow.stageNode.supersededByANewExecution"), icon: RotateCcw } } satisfies Record<StageStatus, { label: string; icon: typeof Circle }>; }

export function StageNode({ data }: NodeProps<StageFlowNode>) {
  const { t } = useI18n();
  const meta = statusMeta(t)[data.status]; const Icon = meta.icon;
  return <div
    data-slot="stage-node"
    data-state={data.selected ? "selected" : data.status}
    className={cn(
      "relative grid h-17 w-39 content-center gap-1 rounded-xl border border-border bg-surface-raised px-3 text-left shadow-sm transition-[border-color,box-shadow,transform] [&_.react-flow__handle]:size-2 [&_.react-flow__handle]:border-2 [&_.react-flow__handle]:border-border [&_.react-flow__handle]:bg-surface-selected",
      data.selected && "-translate-y-px border-border shadow-md",
      data.status === "running" && "border-info ring-2 ring-ring",
      data.status === "failed" && "border-destructive",
    )}
  ><Handle type="target" position={Position.Top} /><div className="flex items-center gap-1.5 text-3xs font-semibold uppercase tracking-wide text-muted-foreground"><span className={cn("grid size-5 place-items-center rounded-full bg-muted text-muted-foreground", data.status === "completed" && "bg-success-soft text-success", data.status === "running" && "bg-info-soft text-info", data.status === "failed" && "bg-destructive-soft text-destructive")}><Icon className={data.status === "running" ? "animate-spin" : ""} size={12} /></span><span>WorkNode {String(data.sequence).padStart(2, "0")}</span>{data.status === "failed" && <RotateCcw className="ml-auto text-destructive" size={11} />}</div><strong className="truncate text-xs font-semibold text-foreground">{data.title}</strong><small className="text-3xs text-muted-foreground">{meta.label}</small><Handle type="source" position={Position.Bottom} /></div>;
}
