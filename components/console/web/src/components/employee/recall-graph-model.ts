/** 展示层只接受历史选中项；调用方提供唯一 key，不从资源 ID 推断身份。 */
export type GraphSelection = {
  key: string;
  kind: "memory" | "experience";
  title: string;
  revision?: number;
  verification?: "validated" | "pending" | "not_recorded" | "instruction" | "counterexample";
  unavailable?: boolean;
};
export type RecallGraphEvent = { id: string; query: string; selected: GraphSelection[] };
export type RecallStage = 0 | 1 | 2;
export type RecallLayout = "horizontal" | "vertical";
export type RecallGraphItem = {
  id: string;
  kind: "query" | "memory" | "experience" | "snapshot";
  stage: RecallStage;
  position: { x: number; y: number };
  selection?: GraphSelection;
};

const pageSize = 2;

/** 首屏同时呈现两种资源；仅重排展示副本，保留其余项的原始顺序。 */
export function orderRecallSelections(selected: readonly GraphSelection[]) {
  const memory = selected.findIndex(item => item.kind === "memory");
  const experience = selected.findIndex(item => item.kind === "experience");
  if (memory < 0 || experience < 0) return [...selected];
  return [selected[memory], selected[experience], ...selected.filter((_, index) => index !== memory && index !== experience)];
}

/** 图每页最多两项；计数始终覆盖整个事件，不把本页当成全量。 */
export function recallGraphPage(event: RecallGraphEvent, requestedPage: number) {
  const ordered = orderRecallSelections(event.selected);
  const pageCount = Math.max(1, Math.ceil(ordered.length / pageSize));
  const page = Math.max(0, Math.min(Math.trunc(requestedPage) || 0, pageCount - 1));
  const start = page * pageSize;
  return {
    page, pageCount, total: ordered.length,
    start: ordered.length ? start + 1 : 0,
    end: Math.min(start + pageSize, ordered.length),
    selected: ordered.slice(start, start + pageSize),
    counts: {
      memory: event.selected.filter(item => item.kind === "memory").length,
      experience: event.selected.filter(item => item.kind === "experience").length,
    },
  };
}

/** 连线只表达事件中的选中关系，不补造候选或实际采用结果。 */
export function buildRecallGraph(event: RecallGraphEvent, layout: RecallLayout, page = 0) {
  const visible = recallGraphPage(event, page);
  const vertical = layout === "vertical";
  const count = visible.selected.length;
  const center = Math.max(0, count - 1) * (vertical ? 118 : 86);
  const selectedNodes: RecallGraphItem[] = visible.selected.map((selection, index) => ({
    id: `selection:${selection.key}`, kind: selection.kind, stage: 1,
    position: vertical ? { x: index * 236, y: 190 } : { x: 316, y: index * 172 },
    selection,
  }));
  const nodes: RecallGraphItem[] = [
    { id: "query", kind: "query", stage: 0, position: vertical ? { x: center, y: 0 } : { x: 0, y: center } },
    ...selectedNodes,
    { id: "snapshot", kind: "snapshot", stage: 2, position: vertical ? { x: center, y: count ? 390 : 210 } : { x: count ? 632 : 316, y: center } },
  ];
  const edges = selectedNodes.length ? selectedNodes.flatMap(node => [
    { id: `query->${node.id}`, source: "query", target: node.id, stage: 1 as RecallStage },
    { id: `${node.id}->snapshot`, source: node.id, target: "snapshot", stage: 2 as RecallStage },
  ]) : [{ id: "query->snapshot", source: "query", target: "snapshot", stage: 2 as RecallStage }];
  return { nodes, edges, ...visible };
}
