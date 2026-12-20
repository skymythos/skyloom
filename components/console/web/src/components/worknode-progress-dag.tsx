import { useI18n } from "./use-i18n";
import { useMemo } from "react";
import {
  executionDagLayout, executionDependencyPath, EXECUTION_NODE_HEIGHT, EXECUTION_NODE_WIDTH,
  stageDisplayEdges, stageDisplayOrder, stageTopologyLevels,
} from "../lib/stage-dag";
import type { StageSnapshot } from "../lib/types";
import { cn } from "../lib/utils";
import { executionDagCanvasClassName, executionNodeVariants, ExecutionNodeContent } from "./execution-dag-presentation";

/** 使用 Workflow 的节点与连线，纵向投影真实依赖；节点只读，坐标以 SVG 几何属性表达。 */
export function WorkNodeProgressDAG({ worknodes, waiting, awaiting }: {
  worknodes: StageSnapshot[];
  waiting: Set<string>;
  awaiting: Map<string, string>;
}) {
  const { t } = useI18n();
  const { layout, ordered, edges } = useMemo(() => ({
    layout: executionDagLayout(stageTopologyLevels(worknodes), "vertical"),
    ordered: stageDisplayOrder(worknodes),
    edges: stageDisplayEdges(worknodes),
  }), [worknodes]);

  if (!ordered.length) return <p className="text-xs text-muted-foreground">{t("workflow.worknodeProgressDag.noWorknodesGeneratedYet")}</p>;

  return <div role="region" aria-label={t("workflow.worknodeProgressDag.worknodeDependencyGraph")} tabIndex={0} className={cn(executionDagCanvasClassName, "max-h-140 min-w-0 overflow-auto overscroll-contain focus-visible:outline-2 focus-visible:outline-ring focus-visible:outline-offset-2")}>
    <svg viewBox={`0 0 ${layout.width} ${layout.height}`} width={layout.width} height={layout.height} className="block min-w-full" role="group" aria-label={t("workflow.worknodeProgressDag.worknodesExecuteTopToBottomInDependency")}>
      <g aria-hidden="true" className="[&_path]:fill-none [&_path]:stroke-border-strong [&_path]:[stroke-width:1.3]">
        {edges.map((edge) => {
          const source = layout.positions.get(edge.source);
          const target = layout.positions.get(edge.target);
          if (!source || !target) return null;
          const bypassX = target.y - source.y > EXECUTION_NODE_HEIGHT + 52
            ? source.x <= target.x ? 6 : layout.width - 6
            : undefined;
          return <path key={`${edge.source}-${edge.target}`} data-source={edge.source} data-target={edge.target} d={executionDependencyPath(source, target, "vertical", bypassX)} />;
        })}
      </g>
      {ordered.map((node, index) => {
        const position = layout.positions.get(node.id)!;
        const attentionLabel = waiting.has(node.id) ? t("workflow.worknodeProgressDag.awaitingResponse") : awaiting.get(node.id);
        const current = node.status === "running" && !attentionLabel;
        return <foreignObject key={node.id} data-worknode-id={node.id} x={position.x} y={position.y} width={EXECUTION_NODE_WIDTH} height={EXECUTION_NODE_HEIGHT} className="overflow-visible">
          <div data-slot="execution-node" data-state={current ? "current" : node.status} className={cn(executionNodeVariants({ status: node.status, current, attention: Boolean(attentionLabel) }))}>
            <ExecutionNodeContent stage={node} sequence={index + 1} current={current} attentionLabel={attentionLabel} />
          </div>
        </foreignObject>;
      })}
    </svg>
  </div>;
}
