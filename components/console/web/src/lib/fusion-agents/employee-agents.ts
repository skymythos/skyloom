import { colleagueApi } from "../colleague-api";
import { getCurrentIdentity } from "../http-api";
import type { Employee } from "../../store/colleague-store";
import type { AgentReference, HubAgent } from "./contract";

/** 编排只引用本人已雇佣员工的明确修订；模型和环境授权在服务端逐次检查。 */
export function employeeAgent(value: Employee): HubAgent | null {
  const config = value.configuration;
  if (
    value.kind !== "specialist" ||
    value.lifecycle !== "active" ||
    !config?.instructions.trim() ||
    !config.defaultModel ||
    value.revision < 1
  )
    return null;
  if (config.capabilities.some((ref) => !ref.assetId || !ref.version || !ref.digest)) return null;
  return {
    agentRef: { employeeId: value.id, employeeRevision: value.revision },
    name: value.name,
    description: value.responsibility,
    instructions: config.instructions,
    model: `${config.defaultModel.gatewayId}::${config.defaultModel.model}`,
    capabilities: config.capabilities.map((ref) => `${ref.kind}/${ref.assetId}@${ref.version}`),
  };
}

export async function listEmployeeAgents(workspaceId: string, signal: AbortSignal = new AbortController().signal): Promise<HubAgent[]> {
  const identity = await getCurrentIdentity();
  const rows: HubAgent[] = [];
  for (let page = 1; ; page++) {
    const result = await colleagueApi.list({ ownerId: identity.userId, workspaceId, page, size: 100, kind: "professional" }, signal);
    rows.push(
      ...result.items
        .filter((value) => value.ownerUserId === identity.userId)
        .flatMap((value) => {
          const agent = employeeAgent(value);
          return agent ? [agent] : [];
        }),
    );
    if (!result.items.length || page * 100 >= result.total) return rows;
  }
}

export async function getEmployeeAgent(workspaceId: string, ref: AgentReference, signal: AbortSignal = new AbortController().signal): Promise<HubAgent | null> {
  if (!ref.employeeId || !ref.employeeRevision) return null;
  const identity = await getCurrentIdentity();
  const value = await colleagueApi.get({ ownerId: identity.userId, workspaceId, employeeId: ref.employeeId }, signal);
  return value.ownerUserId === identity.userId && value.revision === ref.employeeRevision ? employeeAgent(value) : null;
}
