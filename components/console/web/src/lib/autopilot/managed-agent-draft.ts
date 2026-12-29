import { parseDocument, stringify } from "yaml";
import type {
  AutopilotChannelConfig,
  AutopilotMCPBinding,
  AutopilotManagedAgent,
  AutopilotMemoryPolicy,
} from "../../api/generated/models";

export interface ManagedAgentProposalPatch {
  name?: string;
  responsibility?: string;
  employeeRefId?: string;
  instructions?: string;
  model?: string;
  skills?: string[];
  mcpBindings?: AutopilotMCPBinding[];
  channels?: Pick<AutopilotChannelConfig, "openApiEnabled" | "imVersionMode" | "imPinnedVersion">;
  memory?: Partial<AutopilotMemoryPolicy>;
}

const isRecord = (v: unknown): v is Record<string, unknown> =>
  Boolean(v) && typeof v === "object" && !Array.isArray(v);

const textOf = (v: unknown): string | undefined =>
  typeof v === "string" ? v.trim() : undefined;

function parseModel(raw: unknown): string | undefined {
  if (typeof raw === "string") return raw.trim();
  if (isRecord(raw) && textOf(raw.gatewayId) && textOf(raw.model)) return `${textOf(raw.gatewayId)}::${textOf(raw.model)}`;
  return undefined;
}

function serializeRef(raw: Record<string, unknown>, kind: "skill" | "mcp"): string | undefined {
  const assetId = textOf(raw.assetId);
  const version = textOf(raw.version);
  if (assetId && version) return `${kind}/${assetId}@${version}`;
  const name = textOf(raw.name);
  return name || undefined;
}

function parseCapabilityRefs(raw: unknown): { skills?: string[]; mcpBindings?: AutopilotMCPBinding[] } {
  if (!Array.isArray(raw)) return {};
  const skills: string[] = [];
  const mcpBindings: AutopilotMCPBinding[] = [];
  for (const item of raw) {
    if (!isRecord(item)) continue;
    if (item.kind === "skill") {
      const ref = serializeRef(item, "skill");
      if (ref) skills.push(ref);
    } else if (item.kind === "mcp") {
      const mcpId = serializeRef(item, "mcp");
      if (mcpId) mcpBindings.push({ mcpId, credentialMode: "workspace", toolPolicies: {} });
    }
  }
  return {
    ...(skills.length ? { skills } : {}),
    ...(mcpBindings.length ? { mcpBindings } : {}),
  };
}

function parseToolPolicies(raw: unknown): Record<string, "allow" | "ask" | "deny"> {
  if (!isRecord(raw)) return {};
  const out: Record<string, "allow" | "ask" | "deny"> = {};
  for (const [tool, decision] of Object.entries(raw)) {
    const cleanTool = tool.trim();
    if (!cleanTool) continue;
    if (decision === "allow" || decision === "ask" || decision === "deny") {
      out[cleanTool] = decision;
    }
  }
  return out;
}

function parseMcpBindings(raw: unknown): AutopilotMCPBinding[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const out: AutopilotMCPBinding[] = [];
  for (const item of raw) {
    if (!isRecord(item)) continue;
    const mcpId = textOf(item.mcpId);
    if (!mcpId) continue;
    out.push({
      mcpId,
      credentialMode: item.credentialMode === "bot" ? "bot" : item.credentialMode === "obo" ? "obo" : "workspace",
      toolPolicies: parseToolPolicies(item.toolPolicies),
    });
  }
  return out;
}

function parseChannels(
  raw: unknown,
): ManagedAgentProposalPatch["channels"] | undefined {
  if (!isRecord(raw)) return undefined;
  const channels: NonNullable<ManagedAgentProposalPatch["channels"]> = {};
  if (typeof raw.openApiEnabled === "boolean") {
    channels.openApiEnabled = raw.openApiEnabled;
  }
  if (raw.imVersionMode === "follow_latest" || raw.imVersionMode === "pinned") {
    channels.imVersionMode = raw.imVersionMode;
  }
  if (typeof raw.imPinnedVersion === "number" && Number.isInteger(raw.imPinnedVersion) && raw.imPinnedVersion > 0) {
    channels.imPinnedVersion = raw.imPinnedVersion;
  }
  return Object.keys(channels).length > 0 ? channels : undefined;
}

function parseMemory(raw: unknown): ManagedAgentProposalPatch["memory"] | undefined {
  if (!isRecord(raw)) return undefined;
  const memory: NonNullable<ManagedAgentProposalPatch["memory"]> = {};
  if (typeof raw.keepPerUserHistory === "boolean") {
    memory.keepPerUserHistory = raw.keepPerUserHistory;
  }
  if (typeof raw.extractSharedInsights === "boolean") {
    memory.extractSharedInsights = raw.extractSharedInsights;
  }
  return Object.keys(memory).length > 0 ? memory : undefined;
}

/** 解析助手起草的 Managed Agent YAML/JSON 候选，剥离任何 IM 凭据与不可控字段。 */
export function parseManagedAgentProposalSource(source: string): ManagedAgentProposalPatch | undefined {
  try {
    const doc = parseDocument(source);
    if (doc.errors.length > 0) return undefined;
    const raw = doc.toJS({ maxAliasCount: 0 });
    if (!isRecord(raw)) return undefined;

    const patch: ManagedAgentProposalPatch = {};
    const name = textOf(raw.name) ?? textOf(raw.displayName);
    if (name !== undefined) patch.name = name;
    const responsibility = textOf(raw.responsibility) ?? textOf(raw.description);
    if (responsibility !== undefined) patch.responsibility = responsibility;
    const employeeRefId = textOf(raw.employeeRefId) ?? textOf(raw.employeeId);
    if (employeeRefId !== undefined) patch.employeeRefId = employeeRefId;
    if (typeof raw.instructions === "string") patch.instructions = raw.instructions.trim();
    const model = parseModel(raw.model);
    if (model !== undefined) patch.model = model;

    const fromRefs = parseCapabilityRefs(raw.capabilityRefs);
    if (Array.isArray(raw.skills)) {
      patch.skills = raw.skills.filter((s): s is string => typeof s === "string" && s.trim().length > 0).map((s) => s.trim());
    } else if (fromRefs.skills) {
      patch.skills = fromRefs.skills;
    }
    const bindings = parseMcpBindings(raw.mcpBindings);
    if (bindings !== undefined) {
      patch.mcpBindings = bindings;
    } else if (fromRefs.mcpBindings) {
      patch.mcpBindings = fromRefs.mcpBindings;
    }
    const channels = parseChannels(raw.channels);
    if (channels) patch.channels = channels;
    const memory = parseMemory(raw.memory);
    if (memory) patch.memory = memory;

    return Object.keys(patch).length > 0 ? patch : undefined;
  } catch {
    return undefined;
  }
}

/** 将候选安全字段合并到当前 Managed Agent 草稿，保留服务端标识、环境绑定与已绑定的 IM 通道。 */
export function applyManagedAgentCandidate(
  current: AutopilotManagedAgent,
  candidate: ManagedAgentProposalPatch,
): AutopilotManagedAgent {
  return {
    ...current,
    ...(candidate.name !== undefined ? { name: candidate.name } : {}),
    ...(candidate.responsibility !== undefined ? { responsibility: candidate.responsibility } : {}),
    ...(candidate.employeeRefId !== undefined
      ? { employeeRefId: candidate.employeeRefId, sourceMode: candidate.employeeRefId ? "employee" : current.sourceMode }
      : {}),
    ...(candidate.instructions !== undefined ? { instructions: candidate.instructions } : {}),
    ...(candidate.model !== undefined ? { model: candidate.model } : {}),
    ...(candidate.skills !== undefined ? { skills: candidate.skills } : {}),
    ...(candidate.mcpBindings !== undefined ? { mcpBindings: candidate.mcpBindings } : {}),
    channels: candidate.channels ? { ...current.channels, ...candidate.channels } : current.channels,
    memory: candidate.memory ? { ...current.memory, ...candidate.memory } : current.memory,
  };
}

/** 将当前 Managed Agent 草稿序列化为非密 YAML，供差异对比与助手上下文使用。 */
export function serializeManagedAgentDraftSource(draft: AutopilotManagedAgent): string {
  return stringify(
    {
      name: draft.name,
      responsibility: draft.responsibility ?? "",
      model: draft.model ?? "",
      instructions: draft.instructions ?? "",
      skills: draft.skills ?? [],
      mcpBindings: (draft.mcpBindings ?? []).map((b) => ({
        mcpId: b.mcpId,
        credentialMode: b.credentialMode ?? "workspace",
        ...(b.toolPolicies && Object.keys(b.toolPolicies).length > 0 ? { toolPolicies: b.toolPolicies } : {}),
      })),
      channels: {
        openApiEnabled: Boolean(draft.channels.openApiEnabled),
        imVersionMode: draft.channels.imVersionMode ?? "follow_latest",
        ...(draft.channels.imVersionMode === "pinned" && draft.channels.imPinnedVersion
          ? { imPinnedVersion: draft.channels.imPinnedVersion }
          : {}),
      },
      memory: {
        keepPerUserHistory: Boolean(draft.memory.keepPerUserHistory),
        extractSharedInsights: Boolean(draft.memory.extractSharedInsights),
      },
    },
    { lineWidth: 0 },
  );
}
