// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import type { KnowledgeGraph, KnowledgeGraphSource } from "../lib/types";
import { ConsolePreferencesProvider } from "./console-preferences";
import { KnowledgeGraphPanel } from "./knowledge-graph";
import { getKnowledgeGraph } from "../lib/http-api";

vi.mock("../lib/http-api", () => ({ getKnowledgeGraph: vi.fn() }));
vi.mock("./knowledge-graph-canvas", () => ({
  KnowledgeGraphCanvas: ({ onSelect }: { onSelect: (selection: { type: "node"; id: string }) => void }) =>
    <button onClick={() => onSelect({ type: "node", id: "alpha" })}>选择 Alpha</button>,
}));

afterEach(() => { cleanup(); vi.resetAllMocks(); });

const source: KnowledgeGraphSource = {
  documentId: "doc-1", versionId: "revision-1", documentRevisionId: "revision-1",
  chunkId: "chunk-1", title: "来源文档", content: "真实引用片段",
};
const graph: KnowledgeGraph = {
  nodes: [
    { id: "alpha", label: "Alpha", entityType: "concept", description: "已加载概念", sources: [source] },
    { id: "beta", label: "Beta", entityType: "service", description: "", sources: [] },
  ],
  edges: [{ id: "alpha-beta", source: "alpha", target: "beta", label: "关联", description: "证据关系", weight: 1, sources: [source] }],
  isTruncated: true,
};

it("正式图谱仅用 API 数据展示范围、关系列表和来源证据", async () => {
  vi.mocked(getKnowledgeGraph).mockResolvedValue(graph);
  const onOpenSource = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}>
    <KnowledgeGraphPanel knowledgeBaseId="base-1" controls={{ query: "", maxDepth: 2, maxNodes: 50, onQuery: vi.fn(), onMaxDepth: vi.fn(), onMaxNodes: vi.fn() }} onOpenSource={onOpenSource} />
  </QueryClientProvider></ConsolePreferencesProvider>);

  expect(await screen.findByText("结果已截断")).toBeTruthy();
  expect(screen.getByText("显示 2 节点 · 1 关系")).toBeTruthy();
  expect(screen.getByText("仅在已加载范围内探索")).toBeTruthy();
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "关系列表" }));
  fireEvent.click(screen.getByRole("button", { name: /Alpha.*关联.*Beta/ }));
  expect(screen.getByRole("heading", { name: "Alpha → Beta" })).toBeTruthy();
  await user.click(screen.getByRole("tab", { name: "来源文档" }));
  fireEvent.click(screen.getByRole("button", { name: /来源文档/ }));
  expect(onOpenSource).toHaveBeenCalledWith(source);
  expect(getKnowledgeGraph).toHaveBeenCalledTimes(1);
});

it("保留受控查询和服务未启用的只读错误状态", async () => {
  vi.mocked(getKnowledgeGraph).mockRejectedValue(Object.assign(new Error("unsupported"), { status: 501, code: "knowledge.graph_unsupported" }));
  const onQuery = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}>
    <KnowledgeGraphPanel knowledgeBaseId="base-1" controls={{ query: "alpha", maxDepth: 2, maxNodes: 50, onQuery, onMaxDepth: vi.fn(), onMaxNodes: vi.fn() }} onOpenSource={vi.fn()} />
  </QueryClientProvider></ConsolePreferencesProvider>);

  expect(await screen.findByText("图谱服务尚未启用")).toBeTruthy();
  expect((screen.getByRole("textbox", { name: "搜索图谱实体" }) as HTMLInputElement).value).toBe("alpha");
  fireEvent.change(screen.getByRole("textbox", { name: "搜索图谱实体" }), { target: { value: " beta " } });
  fireEvent.click(screen.getByRole("button", { name: "搜索" }));
  expect(onQuery).toHaveBeenCalledWith("beta");
  expect(getKnowledgeGraph).toHaveBeenCalledWith({ knowledgeBaseId: "base-1", query: "alpha", maxDepth: 2, maxNodes: 50 });
});

it("来源筛选只展示带有该文档引用的已加载关系", async () => {
  vi.mocked(getKnowledgeGraph).mockResolvedValue({
    ...graph,
    nodes: [...graph.nodes, { id: "gamma", label: "Gamma", entityType: "service", description: "", sources: [] }],
    edges: [...graph.edges, { id: "beta-gamma", source: "beta", target: "gamma", label: "无来源关系", description: "", weight: 1, sources: [] }],
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}>
    <KnowledgeGraphPanel knowledgeBaseId="base-1" controls={{ query: "", maxDepth: 2, maxNodes: 50, onQuery: vi.fn(), onMaxDepth: vi.fn(), onMaxNodes: vi.fn() }} onOpenSource={vi.fn()} />
  </QueryClientProvider></ConsolePreferencesProvider>);

  const user = userEvent.setup();
  await screen.findByText("显示 3 节点 · 2 关系");
  await user.click(screen.getByRole("combobox", { name: "图谱来源文档" }));
  await user.click(screen.getByRole("option", { name: "来源文档" }));
  await user.click(screen.getByRole("tab", { name: "关系列表" }));
  expect(screen.getByText("显示 2 节点 · 1 关系")).toBeTruthy();
  expect(screen.getByRole("button", { name: /Alpha.*关联.*Beta/ })).toBeTruthy();
  expect(screen.queryByRole("button", { name: /Beta.*无来源关系.*Gamma/ })).toBeNull();
});

it("已加载筛选和服务端范围设置收在显示设置内，主栏仅保留实体检索", async () => {
  vi.mocked(getKnowledgeGraph).mockResolvedValue(graph);
  const onQuery = vi.fn();
  const onMaxDepth = vi.fn();
  const onMaxNodes = vi.fn();
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}>
    <KnowledgeGraphPanel knowledgeBaseId="base-1" controls={{ query: "", maxDepth: 2, maxNodes: 50, onQuery, onMaxDepth, onMaxNodes }} onOpenSource={vi.fn()} />
  </QueryClientProvider></ConsolePreferencesProvider>);

  const user = userEvent.setup();
  await screen.findByText("显示 2 节点 · 1 关系");
  expect(screen.getAllByRole("textbox")).toHaveLength(1);
  expect(screen.queryByRole("combobox", { name: "展开深度" })).toBeNull();
  await user.type(screen.getByRole("textbox", { name: "搜索图谱实体" }), "Alpha");
  await user.click(screen.getByRole("button", { name: "搜索" }));
  expect(onQuery).toHaveBeenCalledWith("Alpha");

  await user.click(screen.getByRole("button", { name: "图谱显示设置" }));
  const loadedFilter = screen.getByRole("textbox", { name: "筛选已加载节点" });
  await user.type(loadedFilter, "Beta");
  expect((loadedFilter as HTMLInputElement).value).toBe("Beta");
  expect(screen.getByText("当前已加载范围内找到 1 个节点")).toBeTruthy();
  expect(screen.getByRole("combobox", { name: "展开深度" })).toBeTruthy();
  expect(screen.getByRole("combobox", { name: "节点上限" })).toBeTruthy();
  expect(getKnowledgeGraph).toHaveBeenCalledTimes(1);
});

it("聚焦全屏覆盖层位于顶栏之上，工具栏自适应换行且支持 Escape 退出", async () => {
  vi.mocked(getKnowledgeGraph).mockResolvedValue(graph);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<ConsolePreferencesProvider><QueryClientProvider client={client}>
    <KnowledgeGraphPanel knowledgeBaseId="base-1" controls={{ query: "", maxDepth: 2, maxNodes: 50, onQuery: vi.fn(), onMaxDepth: vi.fn(), onMaxNodes: vi.fn() }} onOpenSource={vi.fn()} />
  </QueryClientProvider></ConsolePreferencesProvider>);

  const user = userEvent.setup();
  await screen.findByText("显示 2 节点 · 1 关系");
  await user.click(screen.getByRole("button", { name: "展开专注视图" }));
  const region = screen.getByLabelText("知识图谱探索");
  expect(region.className).toContain("z-[70]");
  expect(region.className).not.toContain("z-40");
  await user.keyboard("{Escape}");
  expect(screen.getByLabelText("知识图谱探索").className).not.toContain("z-[70]");
});
