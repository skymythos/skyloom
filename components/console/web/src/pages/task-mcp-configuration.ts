import { useQuery } from "@tanstack/react-query";
import { getEmployeeWorkNodeDefinition, listWorkNodeDefinitions, type ArtifactConfiguration, type FlowDefinitionSpec, listCapabilities, resolveCapabilities, type ResolvedCapabilityReference, getCustomConnectorAuthorizations } from "../lib/http-api";
import { parseDocument } from "yaml";
import type { Capability, WorkNodeDefinition } from "../lib/types";

const marketplaceReference = /^([\da-f]{8}-[\da-f]{4}-[\da-f]{4}-[\da-f]{4}-[\da-f]{12})@([^@]+)$/i;

/** 与服务端冻结顺序一致：先展开发布模板，再读取其绑定员工的能力。 */
async function taskMCPReferences(workspaceId: string, flow: FlowDefinitionSpec): Promise<string[]> {
  const definitions = flow.worknodes.some(node => node.template) ? await listWorkNodeDefinitions(workspaceId) : [];
  const employees = new Map<string, ReturnType<typeof getEmployeeWorkNodeDefinition>>();
  const references = await Promise.all(flow.worknodes.map(async node => {
    const spec = node.template ? templateSpec(definitions, node.template) : node;
    if (!spec.employee) return spec.mcp ?? [];
    const id = spec.employee.id;
    if (!employees.has(id)) employees.set(id, getEmployeeWorkNodeDefinition(workspaceId, id));
    return (await employees.get(id)!).spec.mcp ?? [];
  }));
  return references.flat();
}

function marketplaceMCPConfiguration(references: string[]): ArtifactConfiguration {
  const artifacts = new Map<string, ArtifactConfiguration["artifacts"][number]>();
  for (const reference of references) {
    const match = marketplaceReference.exec(reference.trim());
    if (!match) continue;
    const [, id, version] = match;
    const previous = artifacts.get(id);
    if (version === "latest" || previous && previous.version !== version) throw new Error("Flow MCP versions must be exact and unique");
    artifacts.set(id, { kind: "mcp", id, version, templateVersion: version });
  }
  if (artifacts.size > 32) throw new Error("Flow selects too many MCP assets");
  return { environmentId: "default", artifacts: [...artifacts.values()] };
}

function templateSpec(definitions: WorkNodeDefinition[], template: NonNullable<FlowDefinitionSpec["worknodes"][number]["template"]>) {
  const definition = definitions.find(item => item.name === template.name);
  const alias = !template.version || template.version === "latest";
  const version = alias ? definition?.tags.latest : template.version;
  const release = definition?.releases.find(item => item.version === version && (alias || item.digest === template.digest));
  if (!release) throw new Error("Flow WorkNode release is unavailable");
  return release.spec;
}

export function useTaskMCPConfiguration(workspaceId: string, flow?: FlowDefinitionSpec) {
  return useQuery({ queryKey: ["task-flow-mcp-configuration", workspaceId, flow], queryFn: () => taskFlowMCPConfiguration(workspaceId, flow!), enabled: Boolean(workspaceId && flow), retry: false });
}

export interface TaskConnectorRequirement {
  capabilityId: string;
  name: string;
  slot: string;
  environments?: string[];
}

export async function taskFlowMCPConfiguration(workspaceId: string, flow: FlowDefinitionSpec) {
  const references = await taskMCPReferences(workspaceId, flow);
  const artifactConfiguration = marketplaceMCPConfiguration(references);
  const registryReferences = [...new Set(references.map(ref => ref.trim()).filter(ref => !marketplaceReference.test(ref)))];
  const [capabilities, resolved] = registryReferences.length ? await Promise.all([
    listCapabilities({ workspaceId, kind: "mcp" }),
    resolveCapabilities({ workspaceId, references: registryReferences.map(ref => { const [name, version = "latest"] = ref.split("@"); return { kind: "mcp", name, version, required: true }; }) }),
  ]) : [[], { locks: [] }];
  const requirements = [...new Map(resolved.locks.flatMap(lock => connectorRequirements(capabilities, lock)).map(requirement => [`${requirement.capabilityId}/${requirement.slot}`, requirement])).values()];
  const connections = requirements.length ? await getCustomConnectorAuthorizations(workspaceId) : [];
  return { artifactConfiguration, requirements, connections: connections.filter(connection => connection.configured) };
}

function connectorRequirements(capabilities: Capability[], lock: ResolvedCapabilityReference): TaskConnectorRequirement[] {
  const capability = capabilities.find(item => item.kind === lock.kind && item.name === lock.name && item.scope === lock.scope && item.workspaceId === lock.workspaceId);
  const release = capability?.releases.find(item => item.version === lock.version);
  if (!capability || !release) throw new Error("Flow MCP release is unavailable");
  const document = parseDocument(release.manifest.raw);
  if (document.errors.length) throw new Error("Flow MCP manifest is invalid");
  const spec = document.toJS()?.spec as { type?: string; connectorSlots?: unknown; credentialHeaders?: Record<string, string> } | undefined;
  const slots = spec?.connectorSlots ?? [];
  if (!Array.isArray(slots) || !slots.every(slot => typeof slot === "string")) throw new Error("Flow MCP Connector slots are invalid");
  const capabilityId = capability.scope === "workspace_private" ? `workspace/${lock.workspaceId}/${lock.name}` : `public/${lock.name}`;
  return slots.map(slot => ({ capabilityId, name: capability.displayName || lock.name, slot: slot.trim().toLowerCase(), environments: spec?.type === "local" ? undefined : Object.values(spec?.credentialHeaders ?? {}) }));
}
