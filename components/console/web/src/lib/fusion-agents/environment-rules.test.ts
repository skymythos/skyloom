import { describe, expect, it } from "vitest";
import type { EnvironmentInput } from "./contract";
import { affectedFlows, capabilityName, environmentIssues } from "./environment-rules";
import { SEED_CAPABILITIES, SEED_ENVIRONMENTS } from "./test/mock-seed";

const [dev, , prod] = SEED_ENVIRONMENTS;
const input: EnvironmentInput = { name: "预发", description: "", values: [{ key: "TOKEN", value: "x" }], assetValues: [{ capabilityId: "mcp/monitor@2.3.0", key: "URL", value: "https://m.example/mcp" }] };

describe("environment rules", () => {
  it("accepts a valid environment", () => {
    expect(environmentIssues(input, null, SEED_ENVIRONMENTS, SEED_CAPABILITIES)).toEqual([]);
  });
  it("reports name, key and missing values", () => {
    const bad: EnvironmentInput = {
      name: "开发", description: "",
      values: [{ key: "token" }, { key: "NEW" }, { key: "NEW", value: "y" }],
      assetValues: [{ capabilityId: "mcp/monitor@2.3.0", key: "TOKEN" }],
    };
    expect(environmentIssues(bad, null, SEED_ENVIRONMENTS, SEED_CAPABILITIES)).toEqual([
      { key: "agents.environments.issue.nameTaken" },
      { key: "agents.environments.issue.keyFormat", values: { key: "token" } },
      { key: "agents.environments.issue.valueRequired", values: { key: "NEW" } },
      { key: "agents.environments.issue.keyDuplicate", values: { key: "NEW" } },
      { key: "agents.environments.issue.toolValueRequired", values: { name: "监控 MCP", key: "TOKEN" } },
    ]);
    expect(environmentIssues({ ...input, name: " " }, null, [], SEED_CAPABILITIES)).toEqual([{ key: "agents.environments.issue.nameRequired" }]);
    expect(environmentIssues({ ...input, values: [{ key: "", value: "x" }] }, null, [], SEED_CAPABILITIES)).toEqual([{ key: "agents.environments.issue.keyRequired" }]);
  });
  it("keeps saved values without asking for them again", () => {
    const keep: EnvironmentInput = { name: "开发", description: "", values: [{ key: "GITHUB_TOKEN" }, { key: "TOKEN" }], assetValues: [{ capabilityId: "mcp/monitor@2.3.0", key: "URL" }] };
    expect(environmentIssues(keep, dev, [], SEED_CAPABILITIES)).toEqual([{ key: "agents.environments.issue.valueRequired", values: { key: "TOKEN" } }]);
  });
  it("finds flows that lose an environment variable or an asset value", () => {
    const env = { ...prod, usedBy: [{ flowId: "a", flowName: "巡检", valueKeys: ["KUBECONFIG"], capabilities: ["mcp/monitor@2.3.0", "cli/kubectl@1.31.2"] }, { flowId: "b", flowName: "周报", valueKeys: [], capabilities: ["skill/summarize@0.3.0"] }] };
    const after: EnvironmentInput = { name: "生产", description: "", values: [], assetValues: [{ capabilityId: "mcp/monitor@2.3.0", key: "URL" }] };
    expect(affectedFlows(env, after, SEED_CAPABILITIES)).toEqual([{ name: "巡检", lost: ["KUBECONFIG", "监控 MCP.TOKEN"] }]);
    expect(capabilityName("mcp:none", SEED_CAPABILITIES)).toBe("mcp:none");
  });
});
