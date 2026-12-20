// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { FlowDefinitionSpec, FlowDefinitionView, FlowWorkNodeDefinition } from "../lib/http-api";
import { listFlowDefinitions } from "../lib/http-api";
import type { WorkNodeDefinition } from "../lib/types";
import { findWorkNodeFlowReferences } from "../lib/worknode-flow-references";
import { WorkNodeFlowReferences } from "./worknode-flow-references";

vi.mock("../lib/http-api", () => ({ listFlowDefinitions: vi.fn() }));
vi.mock("../lib/worknode-flow-references", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/worknode-flow-references")>();
  return { ...actual, findWorkNodeFlowReferences: vi.fn(actual.findWorkNodeFlowReferences) };
});

vi.mock("./use-i18n", () => {
  const messages: Record<string, string> = {
    "workflow.worknodesPage.referencingFlows": "关联 Task Flow",
    "workflow.worknodesPage.visibleReferencesHint": "仅列出当前工作区可见的 Flow，包含本工作区 Flow 与其他工作区公开的 Flow。",
    "workflow.worknodesPage.noVisibleReferences": "当前工作区可见的 Flow 中，没有引用此 WorkNode。",
    "workflow.worknodesPage.matchedNodeIds": "命中 Node",
    "workflow.worknodesPage.draftRevision": "草稿 r{{value1}}",
    "workflow.flowsPage.draft": "草稿",
    "workflow.flowsPage.version": "版本",
    "workflow.flowsPage.details": "详情",
    "workflow.flowsPage.viewValueDetails": "查看 {{value1}} 详情",
    "common.closeNamed": "关闭 {{name}}",
    "common.retry": "重试",
    "feedback.loading": "正在加载…",
    "feedback.loadFailed.title": "加载失败",
  };
  return {
    useI18n: () => ({
      t: (key: string, values: Record<string, string | number> = {}) =>
        (messages[key] ?? key).replace(/\{\{(\w+)\}\}/g, (_match, name: string) => String(values[name] ?? `{{${name}}}`)),
    }),
  };
});

const localWorkNode: WorkNodeDefinition = {
  name: "shared-node",
  workspaceId: "workspace-a",
  scope: "workspace_private",
  releases: [],
  tags: {},
  tagRevision: 0,
};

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

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

function renderReferences(overrides: Partial<{ workspaceId: string; name: string; sourceWorkspaceId: string; definitions: WorkNodeDefinition[] }> = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <WorkNodeFlowReferences
          workspaceId={overrides.workspaceId ?? "workspace-a"}
          name={overrides.name ?? "shared-node"}
          sourceWorkspaceId={overrides.sourceWorkspaceId ?? "workspace-a"}
          definitions={overrides.definitions ?? [localWorkNode]}
        />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

async function openReferences() {
  fireEvent.click(screen.getByRole("button", { name: "关联 Task Flow" }));
  return screen.findByRole("dialog", { name: "关联 Task Flow" });
}

describe("WorkNodeFlowReferences", () => {
  it("loads the visible flow catalog on demand and groups draft and release matches per flow", async () => {
    vi.mocked(listFlowDefinitions).mockResolvedValue([flow({
      workspaceId: "workspace-a",
      name: "delivery-flow",
      tags: { latest: "2.0.0" },
      draft: { revision: 2, spec: spec("交付流程", [flowNode("build", "shared-node"), flowNode("review", "shared-node")]) },
      releases: [
        release("1.0.0", spec("旧交付流程", [flowNode("verify", "shared-node")])),
        release("2.0.0", spec("交付流程", [flowNode("publish", "shared-node")])),
      ],
    })]);
    renderReferences();

    expect(listFlowDefinitions).not.toHaveBeenCalled();
    expect(findWorkNodeFlowReferences).not.toHaveBeenCalled();
    const dialog = await openReferences();

    expect(listFlowDefinitions).toHaveBeenCalledWith("workspace-a");
    expect(findWorkNodeFlowReferences).toHaveBeenCalled();
    expect(within(dialog).getByText("仅列出当前工作区可见的 Flow，包含本工作区 Flow 与其他工作区公开的 Flow。")).toBeTruthy();
    expect(await within(dialog).findByText("交付流程")).toBeTruthy();
    expect(within(dialog).getByText("草稿 r2")).toBeTruthy();
    expect(within(dialog).getAllByText("版本")).toHaveLength(2);
    expect(within(dialog).getAllByText("1.0.0").length).toBeGreaterThan(0);
    expect(within(dialog).getAllByText("2.0.0").length).toBeGreaterThan(0);
    expect(within(dialog).getAllByText("命中 Node")).toHaveLength(3);
    for (const nodeId of ["build", "review", "verify", "publish"]) {
      expect(within(dialog).getByText(nodeId)).toBeTruthy();
    }

    const links = within(dialog).getAllByRole("link", { name: "查看 交付流程 详情" });
    expect(links).toHaveLength(1);
    expect(links[0].getAttribute("href")).toBe("/w/workspace-a/flows/delivery-flow");
  });

  it("shows only explicit cross-workspace references and never guesses another workspace's implicit source", async () => {
    vi.mocked(listFlowDefinitions).mockResolvedValue([
      flow({ workspaceId: "workspace-a", name: "local-implicit", releases: [release("1.0.0", spec("本地隐式引用", [flowNode("build", "shared-node")]))] }),
      flow({ workspaceId: "workspace-b", name: "external-implicit", scope: "public", releases: [release("1.0.0", spec("外区隐式引用", [flowNode("build", "shared-node")]))] }),
      flow({ workspaceId: "workspace-c", name: "cross-workspace-flow", scope: "public", releases: [release("1.0.0", spec("跨区显式 Flow", [flowNode("build", "shared-node", "workspace-c")]))] }),
    ]);
    renderReferences({
      sourceWorkspaceId: "workspace-c",
      definitions: [
        localWorkNode,
        { ...localWorkNode, workspaceId: "workspace-b", scope: "public" },
        { ...localWorkNode, workspaceId: "workspace-c", scope: "public" },
      ],
    });
    const dialog = await openReferences();

    expect(await within(dialog).findByText("跨区显式 Flow")).toBeTruthy();
    expect(within(dialog).queryByText("本地隐式引用")).toBeNull();
    expect(within(dialog).queryByText("外区隐式引用")).toBeNull();
    expect(within(dialog).getByText("workspace-c")).toBeTruthy();
    const link = within(dialog).getByRole("link", { name: "查看 跨区显式 Flow 详情" });
    expect(link.getAttribute("href")).toBe("/w/workspace-a/flows/cross-workspace-flow?sourceWorkspaceId=workspace-c");
  });

  it("shows an empty state when the visible catalog has no reference", async () => {
    vi.mocked(listFlowDefinitions).mockResolvedValue([
      flow({ workspaceId: "workspace-a", name: "unrelated", releases: [release("1.0.0", spec("无关 Flow", [flowNode("build", "other-node")]))] }),
    ]);
    renderReferences();
    const dialog = await openReferences();

    expect(await within(dialog).findByText("当前工作区可见的 Flow 中，没有引用此 WorkNode。")).toBeTruthy();
    expect(within(dialog).queryByRole("link")).toBeNull();
  });

  it("recovers from a failed catalog load through the shared retry action", async () => {
    vi.mocked(listFlowDefinitions)
      .mockRejectedValueOnce(new Error("catalog unavailable"))
      .mockResolvedValueOnce([flow({ workspaceId: "workspace-a", name: "delivery-flow", releases: [release("1.0.0", spec("恢复后的 Flow", [flowNode("build", "shared-node")]))] })]);
    renderReferences();
    const dialog = await openReferences();

    expect(await within(dialog).findByText("加载失败")).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "重试" }));

    expect(await within(dialog).findByText("恢复后的 Flow")).toBeTruthy();
    expect(listFlowDefinitions).toHaveBeenCalledTimes(2);
  });
});
