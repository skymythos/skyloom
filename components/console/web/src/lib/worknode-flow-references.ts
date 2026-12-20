import { currentWorkNodeDefinition } from "./flow-registry-definition";
import type { FlowDefinitionSpec, FlowDefinitionView } from "./http-api";
import type { WorkNodeDefinition } from "./types";

export interface WorkNodeReferenceTarget {
  /** 当前查看 WorkNode 的工作区，也是 Flow 目录的可见性边界。 */
  workspaceId: string;
  /** 被引用的 WorkNode 名称。 */
  name: string;
  /** 被引用 WorkNode 的定义来源工作区；为空时回退到当前工作区。 */
  sourceWorkspaceId: string;
}

interface FlowReferenceOccurrence {
  kind: "draft" | "release";
  /** 草稿 revision；发布版本为 undefined。 */
  revision?: number;
  /** 发布版本号；草稿为 undefined。 */
  version?: string;
  /** 该草稿或版本中命中的 WorkNode 实例 ID。 */
  nodeIds: string[];
}

export interface FlowReferenceMatch {
  definition: FlowDefinitionView;
  title: string;
  occurrences: FlowReferenceOccurrence[];
}

/**
 * 在“当前工作区可见的 Flow 目录”中找出引用指定 WorkNode 的 Flow。
 *
 * - 显式 `template.workspaceId` 精确指向来源工作区；
 * - 隐式引用在当前工作区按“本地定义优先、唯一公开定义兜底”解析；
 * - 外部 Flow 的隐式引用仅在来源工作区相同的情况下计入，避免用不完整的可见目录推定来源。
 *
 * 同一个 Flow 的草稿、多个发布版本和多个命中节点会合并成一个结果。
 */
export function findWorkNodeFlowReferences(
  flows: FlowDefinitionView[],
  target: WorkNodeReferenceTarget,
  definitions: WorkNodeDefinition[],
): FlowReferenceMatch[] {
  const workspaceId = target.workspaceId;
  const sourceWorkspaceId = target.sourceWorkspaceId.trim() || workspaceId;
  // 服务端会把缺省 workspaceId 的定义视为当前工作区定义，这里先归一化再交给解析函数。
  const visibleDefinitions = definitions.map((definition) => ({
    ...definition,
    workspaceId: definition.workspaceId || workspaceId,
  }));

  const matchesReference = (name: string, templateWorkspaceId: string | undefined, flowWorkspaceId: string): boolean => {
    if (name !== target.name) return false;
    if (templateWorkspaceId) return templateWorkspaceId === sourceWorkspaceId;
    if (flowWorkspaceId === workspaceId) {
      const resolved = currentWorkNodeDefinition(target.name, visibleDefinitions, workspaceId);
      return Boolean(resolved) && (resolved?.workspaceId || workspaceId) === sourceWorkspaceId;
    }
    // 外部 Flow 的隐式引用仅在来源工作区相同的情况下计入，
    // 避免用不完整的可见目录推定来源。
    return flowWorkspaceId === sourceWorkspaceId;
  };

  const matchingNodeIds = (spec: FlowDefinitionSpec | undefined, flowWorkspaceId: string): string[] => {
    if (!spec) return [];
    const nodeIds = spec.worknodes
      .filter((worknode) => worknode.template && matchesReference(worknode.template.name, worknode.template.workspaceId, flowWorkspaceId))
      .map((worknode) => worknode.id);
    return [...new Set(nodeIds)];
  };

  return flows.flatMap((definition) => {
    const flowWorkspaceId = definition.workspaceId || workspaceId;
    const occurrences: FlowReferenceOccurrence[] = [];
    const draftNodeIds = matchingNodeIds(definition.draft?.spec, flowWorkspaceId);
    if (definition.draft && draftNodeIds.length) {
      occurrences.push({ kind: "draft", revision: definition.draft.revision, nodeIds: draftNodeIds });
    }
    for (const release of definition.releases) {
      const nodeIds = matchingNodeIds(release.spec, flowWorkspaceId);
      if (nodeIds.length) occurrences.push({ kind: "release", version: release.version, nodeIds });
    }
    if (!occurrences.length) return [];
    const latest = definition.releases.find((release) => release.version === definition.tags.latest) ?? definition.releases[0];
    return [{
      definition,
      title: definition.draft?.spec.title || latest?.spec.title || definition.name,
      occurrences,
    }];
  });
}
