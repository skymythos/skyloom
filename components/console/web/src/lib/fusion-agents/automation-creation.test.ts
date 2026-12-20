import { describe, expect, it } from "vitest";
import { automationCreationPatch, parseAutomationCreationSource, type PublishedAgentVersionSummary } from "./automation-creation";

const version: PublishedAgentVersionSummary = {
  agentId: "agent-review",
  name: "Reviewer",
  version: 3,
  executionDigest: "digest",
  compatibility: "available",
};
const step = (patch = {}) => ({
  id: "review",
  name: "Review",
  task: "Review {{repository}}",
  managedAgentRef: { agentId: version.agentId, version: version.version },
  dependsOn: [],
  ...patch,
});
const source = (steps: unknown[], mode = "single") => JSON.stringify({ authoringVersion: 2, name: "Review PRs", mode, steps });

describe("Automation creation authoring contract", () => {
  it("pins an authorized catalog version and derives task inputs", () => {
    const patch = automationCreationPatch(parseAutomationCreationSource(source([step()])), [version]);
    expect(patch.authoringVersion).toBe(2);
    expect(patch.steps[0]).toMatchObject({
      managedAgentRef: { agentId: version.agentId, version: 3 },
      agentName: version.name,
      inputs: [{ name: "repository", type: "string", source: "task:repository" }],
      model: "",
      capabilities: [],
    });
  });

  it("requires a matching available version and permits an unbound task draft", () => {
    const plan = parseAutomationCreationSource(source([step()]));
    expect(() => automationCreationPatch(plan, [{ ...version, version: 4 }])).toThrow();
    expect(() => automationCreationPatch(plan, [{ ...version, compatibility: "unavailable" }])).toThrow();
    const unbound = parseAutomationCreationSource(source([step({ managedAgentRef: undefined })]));
    expect(automationCreationPatch(unbound, []).steps[0].managedAgentRef).toBeUndefined();
  });

  it.each([
    { agentRef: { employeeId: "employee-a", employeeRevision: 1 } },
    { model: "gateway::model" },
    { capabilities: ["skill/example@1.0.0"] },
    { managedAgentRef: { agentId: "agent-review", version: 0 } },
    { managedAgentRef: { agentId: "agent-review", version: "3" } },
    { managedAgentRef: { agentId: "agent-review", version: 3, executionDigest: "override" } },
  ])("rejects legacy and invalid authoring input %j", (patch) => {
    expect(() => parseAutomationCreationSource(source([step(patch)]))).toThrow();
  });

  it("rejects cyclic or unknown step dependencies", () => {
    expect(() => parseAutomationCreationSource(source([step({ dependsOn: ["missing"] })]))).toThrow();
    expect(() => parseAutomationCreationSource(source([
      step({ dependsOn: ["summarize"] }),
      step({ id: "summarize", name: "Summarize", dependsOn: ["review"] }),
    ], "multi"))).toThrow();
  });
});
