import type { StageSnapshot } from "./types";

export const EXECUTION_NODE_WIDTH = 126;
export const EXECUTION_NODE_HEIGHT = 48;
type DagDirection = "horizontal" | "vertical";
type DagPosition = { x: number; y: number };

/** 同一拓扑层的节点居中排布；方向只交换推进轴，不改变节点尺寸和依赖语义。 */
export function executionDagLayout(levels: StageSnapshot[][], direction: DagDirection = "horizontal") {
  const vertical = direction === "vertical";
  const levelSize = vertical ? EXECUTION_NODE_HEIGHT : EXECUTION_NODE_WIDTH;
  const rowSize = vertical ? EXECUTION_NODE_WIDTH : EXECUTION_NODE_HEIGHT;
  const maxRows = Math.max(1, ...levels.map((level) => level.length));
  const crossSize = Math.max(vertical ? 310 : 150, maxRows * rowSize + (maxRows - 1) * 12 + 28);
  const advanceSize = Math.max(vertical ? 150 : 310, 28 + levels.length * levelSize + Math.max(0, levels.length - 1) * 52);
  const positions = new Map<string, DagPosition>();
  levels.forEach((level, column) => {
    const groupSize = level.length * rowSize + Math.max(0, level.length - 1) * 12;
    level.forEach((stage, row) => {
      const advance = 14 + column * (levelSize + 52);
      const cross = (crossSize - groupSize) / 2 + row * (rowSize + 12);
      positions.set(stage.id, vertical ? { x: cross, y: advance } : { x: advance, y: cross });
    });
  });
  return { positions, width: vertical ? crossSize : advanceSize, height: vertical ? advanceSize : crossSize };
}

/** 连线始终从上游出口到下游入口；纵向沿用横向的三次贝塞尔弯曲规则。 */
export function executionDependencyPath(source: DagPosition, target: DagPosition, direction: DagDirection, bypassX?: number) {
  if (direction === "vertical") {
    const x1 = source.x + EXECUTION_NODE_WIDTH / 2;
    const y1 = source.y + EXECUTION_NODE_HEIGHT;
    const x2 = target.x + EXECUTION_NODE_WIDTH / 2;
    const y2 = target.y;
    // 跨层边从画布外侧绕过中间节点，避免遮挡后被误读为新增依赖。
    if (bypassX !== undefined) {
      return `M ${x1} ${y1} C ${x1} ${y1 + 26}, ${bypassX} ${y1 + 13}, ${bypassX} ${y1 + 26} L ${bypassX} ${y2 - 26} C ${bypassX} ${y2 - 13}, ${x2} ${y2 - 26}, ${x2} ${y2}`;
    }
    const bend = Math.max(18, (y2 - y1) / 2);
    return `M ${x1} ${y1} C ${x1} ${y1 + bend}, ${x2} ${y2 - bend}, ${x2} ${y2}`;
  }
  const x1 = source.x + EXECUTION_NODE_WIDTH;
  const y1 = source.y + EXECUTION_NODE_HEIGHT / 2;
  const x2 = target.x;
  const y2 = target.y + EXECUTION_NODE_HEIGHT / 2;
  const bend = Math.max(18, (x2 - x1) / 2);
  return `M ${x1} ${y1} C ${x1 + bend} ${y1}, ${x2 - bend} ${y2}, ${x2} ${y2}`;
}

export interface StageDisplayEdge {
  source: string;
  target: string;
}

const compareID = (left: string, right: string) => left < right ? -1 : left > right ? 1 : 0;

export function stageDisplayOrder(worknodes: StageSnapshot[]): StageSnapshot[] {
  const byID = new Map(worknodes.map((stage) => [stage.id, stage]));
  const incoming = new Map(worknodes.map((stage) => [stage.id, 0]));
  const outgoing = new Map(worknodes.map((stage) => [stage.id, new Set<string>()]));

  for (const stage of worknodes) {
    for (const dependency of new Set(stage.dependsOn ?? [])) {
      if (!byID.has(dependency) || outgoing.get(dependency)!.has(stage.id)) continue;
      outgoing.get(dependency)!.add(stage.id);
      incoming.set(stage.id, (incoming.get(stage.id) ?? 0) + 1);
    }
  }

  const ready = worknodes.filter((stage) => incoming.get(stage.id) === 0).map((stage) => stage.id).sort(compareID);
  const ordered: StageSnapshot[] = [];
  while (ready.length > 0) {
    const id = ready.shift()!;
    ordered.push(byID.get(id)!);
    for (const target of [...outgoing.get(id)!].sort(compareID)) {
      const next = (incoming.get(target) ?? 0) - 1;
      incoming.set(target, next);
      if (next === 0) {
        ready.push(target);
        ready.sort(compareID);
      }
    }
  }

  if (ordered.length === worknodes.length) return ordered;
  const emitted = new Set(ordered.map((stage) => stage.id));
  return [...ordered, ...worknodes.filter((stage) => !emitted.has(stage.id)).sort((left, right) => compareID(left.id, right.id))];
}

export function stageDisplayEdges(worknodes: StageSnapshot[]): StageDisplayEdge[] {
  const known = new Set(worknodes.map((stage) => stage.id));
  const adjacency = new Map(worknodes.map((stage) => [stage.id, new Set<string>()]));
  for (const stage of worknodes) {
    for (const dependency of new Set(stage.dependsOn ?? [])) {
      if (known.has(dependency)) adjacency.get(dependency)!.add(stage.id);
    }
  }

  const order = stageDisplayOrder(worknodes);
  const rank = new Map(order.map((stage, index) => [stage.id, index]));
  const edges: StageDisplayEdge[] = [];
  for (const stage of order) {
    const dependencies = [...new Set(stage.dependsOn ?? [])]
      .filter((dependency) => known.has(dependency))
      .sort((left, right) => (rank.get(left) ?? 0) - (rank.get(right) ?? 0));
    for (const dependency of dependencies) {
      if (!hasAlternatePath(adjacency, dependency, stage.id)) edges.push({ source: dependency, target: stage.id });
    }
  }
  return edges;
}

function hasAlternatePath(adjacency: Map<string, Set<string>>, source: string, target: string): boolean {
  const visited = new Set<string>([source]);
  const pending = [...(adjacency.get(source) ?? [])].filter((next) => next !== target);
  while (pending.length > 0) {
    const current = pending.pop()!;
    if (current === target) return true;
    if (visited.has(current)) continue;
    visited.add(current);
    pending.push(...(adjacency.get(current) ?? []));
  }
  return false;
}

export function stageTopologyLevels(worknodes: StageSnapshot[]) {
  const byID = new Map(worknodes.map((stage) => [stage.id, stage]));
  const memo = new Map<string, number>();
  const visiting = new Set<string>();
  const levelFor = (stage: StageSnapshot): number => {
    const cached = memo.get(stage.id);
    if (cached !== undefined) return cached;
    if (visiting.has(stage.id)) return 0;
    visiting.add(stage.id);
    const dependencies = (stage.dependsOn ?? [])
      .map((id) => byID.get(id))
      .filter((value): value is StageSnapshot => Boolean(value));
    const level = dependencies.length
      ? Math.max(...dependencies.map(levelFor)) + 1
      : 0;
    visiting.delete(stage.id);
    memo.set(stage.id, level);
    return level;
  };
  const levels: StageSnapshot[][] = [];
  for (const stage of stageDisplayOrder(worknodes))
    (levels[levelFor(stage)] ??= []).push(stage);
  return levels;
}
