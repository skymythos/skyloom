import { stringify } from "yaml";
import type { FlowDefinitionView, FlowWorkNodeDefinition } from "./http-api";
import type { WorkNodeDefinition } from "./types";

export function flowDefinitionYAML(definition: FlowDefinitionView): string {
  const release = selectedFlowRelease(definition);
  const spec = flowAuthoringSpec(definition.draft?.spec ?? release?.spec);
  return stringify({
    apiVersion: "fusion.io/v1alpha1",
    kind: "Flow",
    metadata: { name: definition.name },
    spec,
  }, { lineWidth: 0 });
}

export function flowDraftYAML(definition: FlowDefinitionView): string {
  const release = selectedFlowRelease(definition);
  const spec = flowAuthoringSpec(definition.draft?.spec ?? release?.spec);
  return stringify({
    apiVersion: "fusion.io/v1alpha1",
    kind: "Flow",
    metadata: { name: definition.name },
    spec,
  }, { lineWidth: 0 });
}

const templateExecutionFields: Array<keyof FlowWorkNodeDefinition> = [
  "prompt", "model", "agentRuntime", "skills", "mcp", "hooks", "subagents",
  "attemptBudget", "interaction", "environment", "caches",
];

function flowAuthoringSpec(spec: FlowDefinitionView["releases"][number]["spec"] | undefined) {
  if (!spec) return spec;
  return {
    ...spec,
    worknodes: spec.worknodes.map((worknode) => {
      if (worknode.kind !== "template" && !worknode.template) return worknode;
      const invocation = { ...worknode };
      for (const field of templateExecutionFields) delete invocation[field];
      if (invocation.template) {
        invocation.template = { ...invocation.template };
        delete invocation.template.version;
      }
      return invocation;
    }),
  };
}

export function selectedFlowRelease(definition: FlowDefinitionView) {
  const latest = definition.tags.latest;
  return definition.releases.find((release) => release.version === latest) ?? definition.releases[0];
}

export interface FlowWorkNodeDependencyResolution {
  total: number;
  resolved: number;
  trackingLatest: number;
  missing: Array<{ worknodeId: string; name: string; workspaceId?: string; version?: string; digest?: string }>;
}

/** 与服务端名称解析一致：本地定义优先，否则只接受唯一的公开来源。 */
export function currentWorkNodeDefinition(name: string, definitions: WorkNodeDefinition[], workspaceId?: string, sourceWorkspaceId?: string): WorkNodeDefinition | undefined {
  const candidates = definitions.filter(definition => definition.name === name && (!definition.workspaceId || definition.workspaceId === workspaceId || definition.scope === "public"));
  if (sourceWorkspaceId) return candidates.find(definition => (definition.workspaceId || workspaceId) === sourceWorkspaceId);
  const local = candidates.find(definition => !definition.workspaceId || definition.workspaceId === workspaceId);
  if (local) return local;
  const shared = candidates.filter(definition => definition.scope === "public");
  return shared.length === 1 ? shared[0] : undefined;
}

export function resolveFlowWorkNodeDependencies(
  worknodes: FlowWorkNodeDefinition[],
  definitions: WorkNodeDefinition[],
  workspaceId?: string,
): FlowWorkNodeDependencyResolution {
  const dependencies = worknodes.flatMap((worknode) => worknode.template ? [{ worknodeId: worknode.id, ...worknode.template }] : []);
  const missing = dependencies.filter((dependency) => {
    const definition = currentWorkNodeDefinition(dependency.name, definitions, workspaceId, dependency.workspaceId);
    return !definition?.draft && !definition?.releases.length;
  });
  return { total: dependencies.length, resolved: dependencies.length - missing.length, trackingLatest: dependencies.filter((dependency) => !dependency.version || dependency.version === "latest").length, missing };
}
