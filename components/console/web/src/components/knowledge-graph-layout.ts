import type { KnowledgeGraph, KnowledgeGraphEdge, KnowledgeGraphNode } from "../lib/types";

export const KNOWLEDGE_GRAPH_NODE_WIDTH = 156;
// 碰撞盒包含居中圆点下方的两行外置文字，布局同时避免文字与圆点重叠。
export const KNOWLEDGE_GRAPH_NODE_HEIGHT = 112;

type PositionedNode = KnowledgeGraphNode & { x: number; y: number };

export type KnowledgeGraphLayout = {
  nodes: PositionedNode[];
  edges: KnowledgeGraphEdge[];
  width: number;
  height: number;
};

type Point = { x: number; y: number; vx: number; vy: number };
type Component = { ids: string[]; nodes: KnowledgeGraphNode[]; edges: KnowledgeGraphEdge[] };

const HORIZONTAL_GAP = 28;
const VERTICAL_GAP = 32;
const PADDING = 24;
const MIN_WIDTH = 680;
const MIN_HEIGHT = 420;

/**
 * A bounded, deterministic force layout for relationship networks. It treats
 * every relation as undirected for placement, while retaining its direction in
 * the returned edges for rendering.
 */
export function layoutKnowledgeGraph(graph: KnowledgeGraph): KnowledgeGraphLayout {
  const nodesById = new Map<string, KnowledgeGraphNode>();
  for (const node of graph.nodes) {
    if (!nodesById.has(node.id)) nodesById.set(node.id, node);
  }
  const nodes = [...nodesById.values()].sort(compareNode);
  const edges = graph.edges
    .filter((edge) => nodesById.has(edge.source) && nodesById.has(edge.target))
    .slice()
    .sort(compareEdge);

  if (!nodes.length) return { nodes: [], edges, width: MIN_WIDTH, height: MIN_HEIGHT };

  const components = connectedComponents(nodes, edges);
  const laidOut = components.map((component) => layoutComponent(component));
  const placements = packComponents(laidOut);
  const positioned = new Map<string, PositionedNode>();
  for (const placement of placements) {
    for (const node of placement.component.nodes) {
      positioned.set(node.id, { ...node, x: node.x + placement.x, y: node.y + placement.y });
    }
  }
  const width = Math.max(MIN_WIDTH, Math.ceil(Math.max(...placements.map((placement) => placement.x + placement.component.width)) + PADDING));
  const height = Math.max(MIN_HEIGHT, Math.ceil(Math.max(...placements.map((placement) => placement.y + placement.component.height)) + PADDING));

  return { nodes: nodes.map((node) => positioned.get(node.id)!), edges, width, height };
}

function connectedComponents(nodes: KnowledgeGraphNode[], edges: KnowledgeGraphEdge[]): Component[] {
  const nodesById = new Map(nodes.map((node) => [node.id, node]));
  const adjacent = new Map(nodes.map((node) => [node.id, new Set<string>()]));
  for (const edge of edges) {
    adjacent.get(edge.source)!.add(edge.target);
    adjacent.get(edge.target)!.add(edge.source);
  }
  const visited = new Set<string>();
  const components: Component[] = [];
  for (const node of nodes) {
    if (visited.has(node.id)) continue;
    const ids: string[] = [];
    const queue = [node.id];
    visited.add(node.id);
    while (queue.length) {
      const current = queue.shift()!;
      ids.push(current);
      for (const neighbor of [...adjacent.get(current)!].sort()) {
        if (!visited.has(neighbor)) { visited.add(neighbor); queue.push(neighbor); }
      }
    }
    const idSet = new Set(ids);
    const orderedIDs = ids.sort();
    components.push({ ids: orderedIDs, nodes: orderedIDs.map((id) => nodesById.get(id)!), edges: edges.filter((edge) => idSet.has(edge.source) && idSet.has(edge.target)) });
  }
  return components.sort((left, right) => right.ids.length - left.ids.length || left.ids[0].localeCompare(right.ids[0]));
}

function layoutComponent(component: Component): { nodes: PositionedNode[]; width: number; height: number } {
  const count = component.ids.length;
  const points = new Map<string, Point>();
  const radius = Math.max(78, Math.sqrt(count) * 54);
  component.ids.forEach((id, index) => {
    const angle = index * 2.399963229728653;
    const distance = Math.sqrt(index + 0.5) / Math.sqrt(Math.max(1, count)) * radius;
    points.set(id, { x: Math.cos(angle) * distance, y: Math.sin(angle) * distance, vx: 0, vy: 0 });
  });

  const iterations = count <= 40 ? 150 : count <= 100 ? 120 : 90;
  for (let iteration = 0; iteration < iterations; iteration += 1) {
    const cooling = 1 - iteration / (iterations + 18);
    for (let leftIndex = 0; leftIndex < count; leftIndex += 1) {
      const leftID = component.ids[leftIndex];
      const left = points.get(leftID)!;
      for (let rightIndex = leftIndex + 1; rightIndex < count; rightIndex += 1) {
        const rightID = component.ids[rightIndex];
        const right = points.get(rightID)!;
        let dx = right.x - left.x;
        let dy = right.y - left.y;
        let distance = Math.hypot(dx, dy);
        if (distance < 0.01) {
          const angle = seededAngle(leftID, rightID);
          dx = Math.cos(angle); dy = Math.sin(angle); distance = 1;
        }
        const push = Math.min(16, 5200 / (distance * distance + 140)) * cooling;
        const x = dx / distance * push;
        const y = dy / distance * push;
        left.vx -= x; left.vy -= y;
        right.vx += x; right.vy += y;
      }
    }
    for (const edge of component.edges) {
      if (edge.source === edge.target) continue;
      const source = points.get(edge.source)!;
      const target = points.get(edge.target)!;
      const dx = target.x - source.x;
      const dy = target.y - source.y;
      const distance = Math.max(1, Math.hypot(dx, dy));
      const preferred = 142 + Math.min(36, Math.max(0, edge.weight || 0) * 4);
      const pull = (distance - preferred) * 0.026 * cooling;
      const x = dx / distance * pull;
      const y = dy / distance * pull;
      source.vx += x; source.vy += y;
      target.vx -= x; target.vy -= y;
    }
    for (const point of points.values()) {
      point.vx += -point.x * 0.003 * cooling;
      point.vy += -point.y * 0.018 * cooling;
      point.vx *= 0.76; point.vy *= 0.76;
      point.x += Math.max(-18, Math.min(18, point.vx));
      point.y += Math.max(-18, Math.min(18, point.vy));
    }
    separateOverlaps(component.ids, points);
  }
  // A final deterministic relaxation makes the rectangle collision guarantee
  // independent of the previous force steps, including dense 200-node input.
  separateOverlaps(component.ids, points, 120);
  settleRemainingOverlaps(component.ids, points);

  const values = component.ids.map((id) => points.get(id)!);
  const minX = Math.min(...values.map((point) => point.x)) - KNOWLEDGE_GRAPH_NODE_WIDTH / 2;
  const maxX = Math.max(...values.map((point) => point.x)) + KNOWLEDGE_GRAPH_NODE_WIDTH / 2;
  const minY = Math.min(...values.map((point) => point.y)) - KNOWLEDGE_GRAPH_NODE_HEIGHT / 2;
  const maxY = Math.max(...values.map((point) => point.y)) + KNOWLEDGE_GRAPH_NODE_HEIGHT / 2;
  return {
    nodes: component.nodes.map((node) => {
      const id = node.id;
      const point = points.get(id)!;
      return { ...node, x: point.x - minX + PADDING, y: point.y - minY + PADDING };
    }),
    width: maxX - minX + PADDING * 2,
    height: maxY - minY + PADDING * 2,
  };
}

function separateOverlaps(ids: string[], points: Map<string, Point>, passes = 1) {
  for (let pass = 0; pass < passes; pass += 1) {
    for (let leftIndex = 0; leftIndex < ids.length; leftIndex += 1) {
      const left = points.get(ids[leftIndex])!;
      for (let rightIndex = leftIndex + 1; rightIndex < ids.length; rightIndex += 1) {
        const right = points.get(ids[rightIndex])!;
        const dx = right.x - left.x;
        const dy = right.y - left.y;
        const overlapX = KNOWLEDGE_GRAPH_NODE_WIDTH + HORIZONTAL_GAP - Math.abs(dx);
        const overlapY = KNOWLEDGE_GRAPH_NODE_HEIGHT + VERTICAL_GAP - Math.abs(dy);
        if (overlapX <= 0 || overlapY <= 0) continue;
        const moveX = overlapX / (KNOWLEDGE_GRAPH_NODE_WIDTH + HORIZONTAL_GAP) < overlapY / (KNOWLEDGE_GRAPH_NODE_HEIGHT + VERTICAL_GAP);
        const sign = (moveX ? dx : dy) || Math.cos(seededAngle(ids[leftIndex], ids[rightIndex]));
        if (moveX) { const move = overlapX / 2; left.x -= Math.sign(sign) * move; right.x += Math.sign(sign) * move; }
        else { const move = overlapY / 2; left.y -= Math.sign(sign) * move; right.y += Math.sign(sign) * move; }
      }
    }
  }
}

function settleRemainingOverlaps(ids: string[], points: Map<string, Point>) {
  const placed: Point[] = [];
  const stepX = KNOWLEDGE_GRAPH_NODE_WIDTH + HORIZONTAL_GAP;
  const stepY = KNOWLEDGE_GRAPH_NODE_HEIGHT + VERTICAL_GAP;
  for (const id of ids) {
    const point = points.get(id)!;
    const origin = { x: point.x, y: point.y };
    let settled = false;
    for (let ring = 0; ring <= ids.length && !settled; ring += 1) {
      for (let column = -ring; column <= ring && !settled; column += 1) {
        for (const row of ring === 0 ? [0] : [-ring, ring]) {
          if (settled) break;
          point.x = origin.x + column * stepX;
          point.y = origin.y + row * stepY;
          if (placed.every((other) => Math.abs(point.x - other.x) >= stepX - 0.5 || Math.abs(point.y - other.y) >= stepY - 0.5)) settled = true;
        }
      }
      for (let row = -ring + 1; row < ring && !settled; row += 1) {
        for (const column of [-ring, ring]) {
          if (settled) break;
          point.x = origin.x + column * stepX;
          point.y = origin.y + row * stepY;
          if (placed.every((other) => Math.abs(point.x - other.x) >= stepX - 0.5 || Math.abs(point.y - other.y) >= stepY - 0.5)) settled = true;
        }
      }
    }
    if (!settled) {
      point.x = origin.x;
      point.y = Math.max(...placed.map((other) => other.y)) + stepY;
    }
    placed.push(point);
  }
}

function packComponents(components: Array<{ nodes: PositionedNode[]; width: number; height: number }>) {
  // Fill space beside the largest cluster before adding rows. A shelf layout
  // leaves every small disconnected component below a tall primary cluster.
  const targetWidth = Math.max(...components.map(component => component.width), Math.sqrt(components.reduce((sum, component) => sum + component.width * component.height, 0)) * 1.6);
  const placed: Array<{ component: typeof components[number]; x: number; y: number }> = [];
  for (const component of components) {
    const xs = [0, ...placed.map(item => item.x + item.component.width + PADDING)];
    const ys = [0, ...placed.map(item => item.y + item.component.height + PADDING)];
    let best: { x: number; y: number; score: number } | undefined;
    for (const x of xs) for (const y of ys) {
      if (x > 0 && x + component.width > targetWidth) continue;
      if (placed.some(item => x < item.x + item.component.width + PADDING && x + component.width + PADDING > item.x && y < item.y + item.component.height + PADDING && y + component.height + PADDING > item.y)) continue;
      const score = y + component.height + x * 0.08;
      if (!best || score < best.score) best = { x, y, score };
    }
    placed.push({ component, x: best?.x ?? 0, y: best?.y ?? Math.max(0, ...placed.map(item => item.y + item.component.height + PADDING)) });
  }
  return placed;
}

function compareNode(left: KnowledgeGraphNode, right: KnowledgeGraphNode) { return left.id.localeCompare(right.id); }
function compareEdge(left: KnowledgeGraphEdge, right: KnowledgeGraphEdge) { return left.id.localeCompare(right.id) || left.source.localeCompare(right.source) || left.target.localeCompare(right.target); }
function seededAngle(left: string, right: string) {
  let value = 2166136261;
  for (const character of `${left}\u0000${right}`) value = Math.imul(value ^ character.charCodeAt(0), 16777619);
  return (value >>> 0) / 4294967296 * Math.PI * 2;
}
