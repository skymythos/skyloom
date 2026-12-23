import { describe, expect, it } from "vitest";
import type { FlowDefinitionView } from "./http-api";
import { currentWorkNodeDefinition, flowDefinitionYAML, flowDraftYAML, resolveFlowWorkNodeDependencies } from "./flow-registry-definition";
import type { WorkNodeDefinition } from "./types";

it("resolves local nodes before public sources and rejects ambiguous public names", () => {
  const local: WorkNodeDefinition = { name: "review", workspaceId: "local", scope: "workspace_private", releases: [], tags: {}, tagRevision: 0 };
  const publicA: WorkNodeDefinition = { ...local, workspaceId: "a", scope: "public" };
  const publicB: WorkNodeDefinition = { ...publicA, workspaceId: "b" };
  expect(currentWorkNodeDefinition("review", [publicA, publicB, local], "local")).toBe(local);
  expect(currentWorkNodeDefinition("review", [publicA], "local")).toBe(publicA);
  expect(currentWorkNodeDefinition("review", [publicA, publicB], "local")).toBeUndefined();
  expect(currentWorkNodeDefinition("review", [publicA, publicB], "local", "b")).toBe(publicB);
  expect(currentWorkNodeDefinition("review", [publicA, publicB, local], "local", "b")).toBe(publicB);
  expect(currentWorkNodeDefinition("review", [publicA, local], "local", "missing")).toBeUndefined();
  expect(currentWorkNodeDefinition("review", [{ ...local, workspaceId: "foreign" }], "local")).toBeUndefined();
});

const digest = "a".repeat(64);
const definition: FlowDefinitionView = {
  scope: "workspace_private",
  workspaceId: "platform-engineering",
  name: "backend-tdd",
  draft: {
    revision: 1,
    suggestedVersion: "1.0.0",
    updatedAt: "2026-08-16T00:00:00Z",
    spec: {
      title: "后台 TDD",
      worknodes: [{
        id: "implement",
        title: "TDD 实现",
        kind: "template",
        template: { name: "backend-tdd-implementation", version: "1.0.0", digest },
        model: "task-default",
        agentRuntime: "codex",
        outputs: ["patch"],
      }],
    },
  },
  releases: [],
  tags: {},
  tagRevision: 0,
};

describe("Registry Flow definition", () => {
  it("preserves explicit source workspaces and internal digests in authoring YAML", () => {
    const scoped: FlowDefinitionView = { ...definition, draft: { ...definition.draft!, spec: { ...definition.draft!.spec, worknodes: [{ ...definition.draft!.spec.worknodes[0], template: { name: "review", workspaceId: "source-workspace", digest } }] } } };
    for (const yaml of [flowDefinitionYAML(scoped), flowDraftYAML(scoped)]) {
      expect(yaml).toContain("workspaceId: source-workspace");
      expect(yaml).toContain(`digest: ${digest}`);
      expect(yaml).not.toContain("version:");
    }
    expect(resolveFlowWorkNodeDependencies(scoped.draft!.spec.worknodes, [{ name: "review", workspaceId: "different-source", scope: "public", draft: { revision: 1, suggestedVersion: "", updatedAt: "", spec: { title: "Other", agentRuntime: "codex", prompt: "Other", skills: [], mcp: [], subagents: [], allowSubagents: false, model: "task-default", unitGate: "test", timeout: "30 min" } }, releases: [], tags: {}, tagRevision: 0 }], "local").missing).toEqual([{ worknodeId: "implement", name: "review", workspaceId: "source-workspace", digest }]);
  });
  it("serializes the authoritative structured Draft as semantic YAML", () => {
    const yaml = flowDefinitionYAML(definition);
    expect(yaml).toContain("apiVersion: fusion.io/v1alpha1");
    expect(yaml).toContain("kind: Flow");
    expect(yaml).not.toContain("version:");
    expect(yaml).toContain(`digest: ${digest}`);
    expect(yaml).not.toContain("model:");
    expect(yaml).not.toContain("agentRuntime:");
    expect(yaml).not.toContain("undefined");
  });

  it("resolves resources without fixing a user version or digest", () => {
    const resolution = resolveFlowWorkNodeDependencies(definition.draft!.spec.worknodes, [{
      name: "backend-tdd-implementation",
      releases: [{
        version: "1.0.0",
        digest: "b".repeat(64),
        publishedAt: "2026-08-16T00:00:00Z",
        notes: "different immutable release",
        spec: { title: "TDD 实现", model: "task-default", agentRuntime: "codex", skills: [], mcp: [], allowSubagents: false, subagents: [], unitGate: "test", timeout: "45 min", prompt: "Implement." },
      }],
      tags: { latest: "1.0.0" },
      tagRevision: 1,
    }]);

    expect(resolution).toEqual({
      total: 1,
      resolved: 1,
      trackingLatest: 0,
      missing: [],
    });
  });

  it("resolves latest through the WorkNode tag and suggests the next patch when cloning a Release", () => {
    const published: FlowDefinitionView = {
      ...definition,
      draft: undefined,
      releases: [{ version: "1.2.3", digest, publishedAt: "2026-08-16T00:00:00Z", notes: "published", spec: {
        ...definition.draft!.spec,
        worknodes: [{ ...definition.draft!.spec.worknodes[0], template: { name: "backend-tdd-implementation", version: "latest" } }],
      }}],
      tags: { latest: "1.2.3" },
    };
    const yaml = flowDraftYAML(published);
    expect(yaml).not.toContain("version: 1.2.4");
    expect(yaml).not.toContain("version: latest");
    expect(yaml).not.toContain("digest:");
    expect(resolveFlowWorkNodeDependencies(published.releases[0].spec.worknodes, [{
      name: "backend-tdd-implementation",
      releases: [{ version: "2.0.0", digest: "b".repeat(64), publishedAt: "2026-08-16T00:00:00Z", notes: "latest", spec: { title: "TDD", model: "task-default", agentRuntime: "codex", skills: [], mcp: [], allowSubagents: false, subagents: [], unitGate: "test", timeout: "30 min", prompt: "Implement" } }],
      tags: { latest: "2.0.0" },
      tagRevision: 1,
    }])).toEqual({ total: 1, resolved: 1, trackingLatest: 1, missing: [] });
  });

  it("treats an omitted WorkNode version as latest", () => {
    const worknodes = [{
      ...definition.draft!.spec.worknodes[0],
      template: { name: "backend-tdd-implementation" },
    }];
    expect(resolveFlowWorkNodeDependencies(worknodes, [{
      name: "backend-tdd-implementation",
      releases: [{ version: "2.0.0", digest: "b".repeat(64), publishedAt: "2026-08-17T00:00:00Z", notes: "latest", spec: { title: "TDD", model: "task-default", agentRuntime: "codex", skills: [], mcp: [], allowSubagents: false, subagents: [], unitGate: "test", timeout: "30 min", prompt: "Implement" } }],
      tags: { latest: "2.0.0" },
      tagRevision: 1,
    }])).toEqual({ total: 1, resolved: 1, trackingLatest: 1, missing: [] });
  });
});
