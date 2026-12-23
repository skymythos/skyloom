import { describe, expect, it } from "vitest";
import type { AutopilotManagedAgent } from "../../api/generated/models";
import {
  applyManagedAgentCandidate,
  parseManagedAgentProposalSource,
  serializeManagedAgentDraftSource,
} from "./managed-agent-draft";

function baseAgent(overrides: Partial<AutopilotManagedAgent> = {}): AutopilotManagedAgent {
  return {
    id: "",
    workspaceId: "ws-1",
    slug: "",
    name: "",
    responsibility: "",
    sourceMode: "direct",
    employeeRefId: "",
    model: "",
    instructions: "",
    environmentId: "env-existing",
    revision: 0,
    hasDraftChanges: true,
    skills: [],
    mcpBindings: [],
    memory: { keepPerUserHistory: true, extractSharedInsights: false },
    channels: {
      openApiEnabled: true,
      imEnabled: true,
      imVersionMode: "follow_latest",
      imBindings: [
        {
          connectionId: "aim-1",
          provider: "feishu",
          enabled: true,
          botName: "@值守",
          maskedAppId: "cli_***123",
          health: "ready",
          statusText: "已连接",
          updatedAt: "2026-12-05T10:00:00Z",
        },
      ],
    },
    createdAt: "2026-12-05T10:00:00Z",
    updatedAt: "2026-12-05T10:00:00Z",
    ...overrides,
  };
}

describe("managed-agent-draft", () => {
  it("parses valid YAML, strips IM credentials/bindings, and supports capabilityRefs fallback", () => {
    const patch = parseManagedAgentProposalSource(`
name: 线上值守运维助手
responsibility: 7x24 分析告警与日志
sourceMode: direct
model:
  gatewayId: gw-1
  model: gpt-5.1-terra
instructions: |
  1. 先查日志再给结论。
  2. 写入动作前请人工审批。
capabilityRefs:
  - kind: skill
    assetId: skill-1
    version: 1.2.0
  - kind: mcp
    assetId: mcp-ops
    version: 1.0.0
channels:
  openApiEnabled: false
  imVersionMode: pinned
  imPinnedVersion: 2
  imBindings:
    - provider: feishu
      appId: cli_secret
      appSecret: super-secret
  appSecret: should-be-ignored
memory:
  keepPerUserHistory: false
  extractSharedInsights: true
`);
    expect(patch).toEqual({
      name: "线上值守运维助手",
      responsibility: "7x24 分析告警与日志",
      model: "gw-1::gpt-5.1-terra",
      instructions: "1. 先查日志再给结论。\n2. 写入动作前请人工审批。",
      skills: ["skill/skill-1@1.2.0"],
      mcpBindings: [{ mcpId: "mcp/mcp-ops@1.0.0", credentialMode: "workspace", toolPolicies: {} }],
      channels: { openApiEnabled: false, imVersionMode: "pinned", imPinnedVersion: 2 },
      memory: { keepPerUserHistory: false, extractSharedInsights: true },
    });
  });

  it("returns undefined for invalid YAML or empty/scalar input", () => {
    expect(parseManagedAgentProposalSource("invalid: [")).toBeUndefined();
    expect(parseManagedAgentProposalSource("just a string")).toBeUndefined();
    expect(parseManagedAgentProposalSource("{}")).toBeUndefined();
  });

  it("merges candidate fields without overwriting environmentId or existing imBindings, and serializes non-secret YAML", () => {
    const merged = applyManagedAgentCandidate(baseAgent(), {
      name: "值守机器人",
      responsibility: "分析告警",
      instructions: "严格只读",
      channels: { openApiEnabled: false, imVersionMode: "follow_latest" },
      memory: { extractSharedInsights: true },
    });

    expect(merged.name).toBe("值守机器人");
    expect(merged.environmentId).toBe("env-existing");
    expect(merged.channels.imBindings).toHaveLength(1);
    expect(merged.channels.openApiEnabled).toBe(false);
    expect(merged.memory.keepPerUserHistory).toBe(true);
    expect(merged.memory.extractSharedInsights).toBe(true);

    const serialized = serializeManagedAgentDraftSource(merged);
    expect(serialized).toContain("name: 值守机器人");
    expect(serialized).not.toContain("imBindings");
    expect(serialized).not.toContain("cli_***123");
  });
});
