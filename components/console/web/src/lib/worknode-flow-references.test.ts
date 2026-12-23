import { describe, expect, it } from "vitest";
import type { FlowDefinitionSpec, FlowDefinitionView, FlowWorkNodeDefinition } from "./http-api";
import type { WorkNodeDefinition } from "./types";
import { findWorkNodeFlowReferences } from "./worknode-flow-references";

function flowNode(id: string, name: string, workspaceId?: string): FlowWorkNodeDefinition {
  return { id, title: id, kind: "template", template: { name, ...(workspaceId ? { workspaceId } : {}) } };
}

function spec(title: string, worknodes: FlowWorkNodeDefinition[]): FlowDefinitionSpec {
  return { title, worknodes };
}

function release(version: string, value: FlowDefinitionSpec) {
  return { version, digest: "a".repeat(64), publishedAt: "2026-01-01T00:00:00Z", notes: "", spec: value };
}

function flow(input: { workspaceId: string; name: string; scope?: "workspace_private" | "public"; draft?: { revision: number; spec: FlowDefinitionSpec }; releases?: FlowDefinitionView["releases"]; tags?: Record<string, string> }): FlowDefinitionView {
  return {
    scope: input.scope ?? "workspace_private",
    workspaceId: input.workspaceId,
    name: input.name,
    draft: input.draft ? { revision: input.draft.revision, updatedAt: "2026-01-02T00:00:00Z", spec: input.draft.spec } : undefined,
    releases: input.releases ?? [],
    tags: input.tags ?? {},
    tagRevision: 0,
  };
}

function worknode(name: string, workspaceId: string, scope: "workspace_private" | "public" = "workspace_private"): WorkNodeDefinition {
  return { name, workspaceId, scope, releases: [], tags: {}, tagRevision: 0 };
}

const target = { workspaceId: "workspace-a", name: "shared-node", sourceWorkspaceId: "workspace-b" };

describe("findWorkNodeFlowReferences", () => {
  it("matches an explicit template workspace only against the exact source workspace", () => {
    const definitions = [worknode("shared-node", "workspace-b")];
    const exact = flow({ workspaceId: "workspace-a", name: "exact", draft: { revision: 3, spec: spec("精确引用", [flowNode("build", "shared-node", "workspace-b")]) } });
    const other = flow({ workspaceId: "workspace-a", name: "other", draft: { revision: 1, spec: spec("其他来源", [flowNode("build", "shared-node", "workspace-c")]) } });

    expect(findWorkNodeFlowReferences([exact, other], target, definitions)).toEqual([
      expect.objectContaining({
        title: "精确引用",
        occurrences: [{ kind: "draft", revision: 3, nodeIds: ["build"] }],
      }),
    ]);
  });

  it("prefers the current workspace's local definition for an implicit reference", () => {
    const definitions = [
      worknode("shared-node", "workspace-a"),
      worknode("shared-node", "workspace-c", "public"),
    ];
    const flows = [flow({ workspaceId: "workspace-a", name: "local", releases: [release("1.0.0", spec("本地优先", [flowNode("build", "shared-node")]))] })];

    expect(findWorkNodeFlowReferences(flows, { ...target, sourceWorkspaceId: "workspace-a" }, definitions)).toHaveLength(1);
    expect(findWorkNodeFlowReferences(flows, { ...target, sourceWorkspaceId: "workspace-c" }, definitions)).toEqual([]);
  });

  it("falls back to a unique public definition but refuses an ambiguous public match", () => {
    const flows = [flow({ workspaceId: "workspace-a", name: "shared", releases: [release("1.0.0", spec("公开兜底", [flowNode("build", "shared-node")]))] })];
    const unique = [worknode("shared-node", "workspace-c", "public")];
    const ambiguous = [worknode("shared-node", "workspace-c", "public"), worknode("shared-node", "workspace-d", "public")];

    expect(findWorkNodeFlowReferences(flows, { ...target, sourceWorkspaceId: "workspace-c" }, unique)).toHaveLength(1);
    expect(findWorkNodeFlowReferences(flows, { ...target, sourceWorkspaceId: "workspace-c" }, ambiguous)).toEqual([]);
  });

  it("only binds an external public flow's implicit reference to its own workspace", () => {
    const definitions = [
      worknode("shared-node", "workspace-b", "public"),
      worknode("shared-node", "workspace-c", "public"),
    ];
    const flows = [flow({ workspaceId: "workspace-b", name: "external", scope: "public", releases: [release("2.0.0", spec("跨工作区公开 Flow", [flowNode("build", "shared-node")]))] })];

    expect(findWorkNodeFlowReferences(flows, { ...target, sourceWorkspaceId: "workspace-b" }, definitions)).toHaveLength(1);
    expect(findWorkNodeFlowReferences(flows, { ...target, sourceWorkspaceId: "workspace-c" }, definitions)).toEqual([]);
  });

  it("groups the draft and every matching release into one flow with unique node IDs", () => {
    const definitions = [worknode("shared-node", "workspace-a")];
    const flows = [flow({
      workspaceId: "workspace-a",
      name: "delivery",
      tags: { latest: "2.0.0" },
      draft: { revision: 4, spec: spec("草稿标题", [flowNode("build", "shared-node"), flowNode("build", "shared-node"), flowNode("review", "shared-node")]) },
      releases: [
        release("1.0.0", spec("旧标题", [flowNode("verify", "shared-node")])),
        release("2.0.0", spec("新标题", [flowNode("publish", "other-node")])),
        release("3.0.0", spec("后续版本", [flowNode("release", "shared-node")])),
      ],
    })];

    expect(findWorkNodeFlowReferences(flows, { ...target, sourceWorkspaceId: "workspace-a" }, definitions)).toEqual([
      expect.objectContaining({
        title: "草稿标题",
        occurrences: [
          { kind: "draft", revision: 4, nodeIds: ["build", "review"] },
          { kind: "release", version: "1.0.0", nodeIds: ["verify"] },
          { kind: "release", version: "3.0.0", nodeIds: ["release"] },
        ],
      }),
    ]);
  });
});
