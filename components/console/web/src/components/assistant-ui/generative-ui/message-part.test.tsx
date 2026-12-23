// @vitest-environment jsdom
import { GENERATIVE_UI_COMPONENTS } from "./registry";
import type { ThreadMessageLike } from "@assistant-ui/react";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { AssistantMessages, AssistantThread } from "../assistant-thread";
import {
  FUSION_UI_CATALOG_VERSION,
  FUSION_UI_SCHEMA_VERSION,
  GenerativeUiArtifact,
  GenerativeUiErrorBoundary,
  GenerativeUiFallback,
} from "./index";
import type { GenerativeUiDiagnostic, UiArtifactBinding } from "./index";
import { generativeRendererLoader } from "./renderer-loader";
import { assistantPartsLoader } from "../assistant-parts-loader";

// 本组验证真实目录与修订归约；冷加载/网络失败另由 renderer-loading.test.tsx 覆盖。
beforeAll(async () => { await Promise.all([assistantPartsLoader.load(), generativeRendererLoader.load()]); });

afterEach(cleanup);
afterEach(() => vi.restoreAllMocks());

const binding: UiArtifactBinding = {
  artifactId: "artifact-1",
  source: { scopeKey: "workspace:ws:chat", workspaceId: "ws", messageId: "m1" },
  contentRevision: 1,
};

function envelope(spec: unknown, summary = "执行摘要", catalogVersion: string = FUSION_UI_CATALOG_VERSION) {
  return { schemaVersion: FUSION_UI_SCHEMA_VERSION, catalogVersion, summary, spec };
}

function summarySpec(text: string) {
  return { root: [{ component: "Summary", key: "summary", props: { title: "执行摘要", text } }] };
}

it("合法 artifact 用 TDesign 目录组件挂载", () => {
  const view = render(
    <GenerativeUiArtifact
      mode="envelope"
      candidate={envelope({
        root: [
          { component: "Summary", key: "summary", props: { title: "执行摘要", text: "三步已完成" } },
          { component: "Status", key: "status", props: { label: "已完成", tone: "success" } },
          { component: "KeyValue", key: "kv", props: { items: [{ key: "revision", label: "版本", value: "12" }] } },
        ],
      })}
      binding={binding}
    />,
  );
  expect(screen.getByTestId("generative-ui-artifact").getAttribute("data-content-revision")).toBe("1");
  expect(screen.getByText("三步已完成")).toBeTruthy();
  expect(screen.getByText("已完成")).toBeTruthy();
  expect(screen.getByText(/版本/)).toBeTruthy();
  expect(view.container.querySelector(".t-card")).toBeTruthy();
  expect(view.container.querySelector(".t-tag")).toBeTruthy();
});

it("相同 revision 重复到达不重挂载", () => {
  const candidate = envelope(summarySpec("同一快照"));
  const view = render(<GenerativeUiArtifact mode="envelope" candidate={candidate} binding={binding} />);
  const first = screen.getByTestId("generative-ui-artifact");
  view.rerender(<GenerativeUiArtifact mode="envelope" candidate={envelope(summarySpec("同一快照"))} binding={binding} />);
  expect(screen.getByTestId("generative-ui-artifact")).toBe(first);
});

it("相同 revision 但内容冲突时保留最后合法版本并上报协议错误", () => {
  const diagnostics: GenerativeUiDiagnostic[] = [];
  const view = render(<GenerativeUiArtifact mode="envelope" candidate={envelope(summarySpec("最后合法"))} binding={binding} onDiagnostic={(diagnostic) => diagnostics.push(diagnostic)} />);
  view.rerender(<GenerativeUiArtifact mode="envelope" candidate={envelope(summarySpec("冲突内容"))} binding={binding} onDiagnostic={(diagnostic) => diagnostics.push(diagnostic)} />);
  expect(screen.getByText("最后合法")).toBeTruthy();
  expect(screen.queryByText("冲突内容")).toBeNull();
  expect(diagnostics.map((diagnostic) => diagnostic.code)).toContain("revision_conflict");
});

it("更高 revision 替换内容，更低 revision 被忽略", () => {
  const view = render(<GenerativeUiArtifact mode="envelope" candidate={envelope(summarySpec("第一版"))} binding={binding} />);
  view.rerender(<GenerativeUiArtifact mode="envelope" candidate={envelope(summarySpec("第二版"))} binding={{ ...binding, contentRevision: 2 }} />);
  expect(screen.getByText("第二版")).toBeTruthy();
  expect(screen.queryByText("第一版")).toBeNull();

  view.rerender(<GenerativeUiArtifact mode="envelope" candidate={envelope(summarySpec("旧版本"))} binding={binding} />);
  expect(screen.getByText("第二版")).toBeTruthy();
  expect(screen.queryByText("旧版本")).toBeNull();
});

it("原生 Part 通道没有宿主 revision 时按最新合法投影渲染", () => {
  const nativeBinding: UiArtifactBinding = { artifactId: "native-1", source: binding.source };
  const view = render(<GenerativeUiArtifact mode="native" candidate={{ spec: summarySpec("投影一") }} binding={nativeBinding} />);
  view.rerender(<GenerativeUiArtifact mode="native" candidate={{ spec: summarySpec("投影二") }} binding={nativeBinding} />);
  expect(screen.getByText("投影二")).toBeTruthy();
});

it("未知组件与旧目录版本降级为摘要与诊断编号，不抛整条 Thread", () => {
  const unknown = render(
    <GenerativeUiFallback code="unknown_component" summary="此卡片暂不支持" artifactId="artifact-1" detail="spec.root[0]" />,
  );
  expect(screen.getByText("此卡片暂不支持")).toBeTruthy();
  expect(screen.getByTestId("generative-ui-diagnostic-code").textContent).toBe("unknown_component");
  unknown.unmount();

  render(<GenerativeUiArtifact mode="envelope" candidate={envelope(summarySpec("不渲染"), "历史摘要", "fusion.console/0")} binding={binding} />);
  expect(screen.getByText("历史摘要")).toBeTruthy();
  expect(screen.getByTestId("generative-ui-diagnostic-code").textContent).toBe("unsupported_catalog");
});

it("artifact 级 ErrorBoundary 只替换自身内容，并在 revision 变化时恢复渲染", () => {
  const consoleError = vi.spyOn(console, "error").mockImplementation(() => undefined);
  const onError = vi.fn();
  function Boom(): never {
    throw new Error("boom");
  }
  const boundary = (resetKey: string) => (
    <GenerativeUiErrorBoundary resetKey={resetKey} fallback={() => <span data-testid="boundary-fallback">degraded</span>} onError={onError}>
      {resetKey === "broken" ? <Boom /> : <span data-testid="boundary-content">ok</span>}
    </GenerativeUiErrorBoundary>
  );
  const view = render(boundary("broken"));
  expect(screen.getByTestId("boundary-fallback")).toBeTruthy();
  expect(onError).toHaveBeenCalledTimes(1);

  view.rerender(boundary("recovered"));
  expect(screen.getByTestId("boundary-content")).toBeTruthy();
  consoleError.mockRestore();
});

it("文本 props 按纯文本渲染，不执行 HTML、事件代码或外部资源", () => {
  const payload = `<img src=x onerror="window.__pwned = 1"><script>window.__pwned = 2</script>`;
  const view = render(
    <GenerativeUiArtifact
      mode="envelope"
      candidate={envelope({ root: [{ component: "Summary", key: "s", props: { title: "标题", text: payload } }] })}
      binding={binding}
    />,
  );
  expect(screen.getByText(payload)).toBeTruthy();
  expect(view.container.querySelector("img")).toBeNull();
  expect(view.container.querySelector("script")).toBeNull();
  expect((window as unknown as { __pwned?: number }).__pwned).toBeUndefined();
});

type Item = { id: string; content: ThreadMessageLike["content"] };

function thread(items: Item[], parts: Parameters<typeof AssistantMessages<Item>>[0]["parts"]) {
  return (
    <AssistantThread scope="genui-envelope" items={items} getMessage={(item) => ({ id: item.id, role: "assistant", content: item.content })}>
      <AssistantMessages<Item> parts={parts}>{() => null}</AssistantMessages>
    </AssistantThread>
  );
}

it("AssistantParts 通过 data Part 接收宿主绑定 Envelope，并忽略模型自报 revision", () => {
  const candidate = { ...envelope(summarySpec("Envelope 渲染")), contentRevision: 99, artifactId: "evil" };
  const items: Item[] = [{ id: "m1", content: [{ type: "data", name: "fusion.ui", data: candidate }] }];
  render(thread(items, { hostCovers: [], generativeUI: { source: { scopeKey: "s", workspaceId: "ws" }, contentRevision: () => 4 } }));
  expect(screen.getByText("Envelope 渲染")).toBeTruthy();
  expect(screen.getByTestId("generative-ui-artifact").getAttribute("data-artifact-id")).toBe("m1:ui:0");
  expect(screen.getByTestId("generative-ui-artifact").getAttribute("data-content-revision")).toBe("4");
});

it("宿主未绑定 revision 时 Envelope 通道拒绝挂载并显示诊断编号", () => {
  const items: Item[] = [{ id: "m1", content: [{ type: "data", name: "fusion.ui", data: envelope(summarySpec("不应挂载")) }] }];
  render(thread(items, { hostCovers: [], generativeUI: { source: { scopeKey: "s", workspaceId: "ws" } } }));
  expect(screen.queryByText("不应挂载")).toBeNull();
  expect(screen.getByTestId("generative-ui-diagnostic-code").textContent).toBe("unbound_content_revision");
});

it("原生生成式 Part 按 part id 去重，缺 id 时按位置派生稳定身份", () => {
  const spec = summarySpec("去重一次");
  const items: Item[] = [{
    id: "m1",
    content: [
      { type: "generative-ui", id: "g1", spec },
      { type: "generative-ui", id: "g1", spec },
    ],
  }];
  render(thread(items, { hostCovers: [], generativeUI: { source: { scopeKey: "s", workspaceId: "ws" } } }));
  expect(screen.getAllByTestId("generative-ui-artifact")).toHaveLength(1);
  expect(screen.getByTestId("generative-ui-artifact").getAttribute("data-artifact-id")).toBe("g1");
});

it("目录 V1 组件全部可渲染：Stack/Row、Summary、Metric、Status、KeyValue、ResourceList、Comparison、Evidence、Timeline、Progress", () => {
  const spec = {
    root: [{
      component: "Stack",
      key: "root-stack",
      props: { direction: "column", gap: "small" },
      children: [
        { component: "Summary", key: "summary", props: { title: "执行摘要", text: "全部完成" } },
        {
          component: "Row",
          key: "metric-row",
          props: { gap: "small" },
          children: [
            { component: "Metric", key: "metric", props: { label: "耗时", value: 12, unit: "s", tone: "positive" } },
            { component: "Status", key: "status", props: { label: "已完成", tone: "success" } },
          ],
        },
        { component: "KeyValue", key: "kv", props: { items: [{ key: "revision", label: "版本", value: "12" }] } },
        {
          component: "ResourceList",
          key: "resources",
          props: { items: [{ id: "task-a", type: "task", label: "任务 A", description: "只读" }] },
        },
        {
          component: "Comparison",
          key: "comparison",
          props: {
            title: "资源比较",
            columns: [{ id: "a", title: "A" }, { id: "b", title: "B" }],
            rows: [{ id: "row-1", cells: ["1", "2"] }],
          },
        },
        { component: "Evidence", key: "evidence", props: { items: [{ id: "trace-1", label: "Trace 1" }] } },
        {
          component: "Timeline",
          key: "timeline",
          props: { title: "步骤", steps: [{ id: "step-1", label: "准备", status: "done" }, { id: "step-2", label: "执行", status: "unknown" }] },
        },
        { component: "Progress", key: "progress", props: { label: "进度", value: 60, status: "running" } },
      ],
    }],
  };
  const view = render(<GenerativeUiArtifact mode="envelope" candidate={envelope(spec)} binding={binding} />);
  expect(screen.getByText("全部完成")).toBeTruthy();
  expect(screen.getByText("耗时")).toBeTruthy();
  expect(screen.getByText("任务 A")).toBeTruthy();
  expect(screen.getByText("资源比较")).toBeTruthy();
  expect(screen.getByText("Trace 1")).toBeTruthy();
  expect(screen.getByText("准备")).toBeTruthy();
  expect(screen.getByText("进度")).toBeTruthy();
  expect(view.container.querySelector(".t-steps")).toBeTruthy();
  expect(screen.getByTestId("generative-progress")).toBeTruthy();
  expect(view.container.querySelector("table")).toBeTruthy();
});

it("同一 artifact 的新快照不合法时保留最后合法版本，不重挂载", () => {
  const view = render(<GenerativeUiArtifact mode="envelope" candidate={envelope(summarySpec("最后合法"))} binding={binding} />);
  const artifact = screen.getByTestId("generative-ui-artifact");
  view.rerender(
    <GenerativeUiArtifact
      mode="envelope"
      candidate={{ schemaVersion: FUSION_UI_SCHEMA_VERSION, catalogVersion: FUSION_UI_CATALOG_VERSION, summary: "坏快照", spec: { root: [{ component: "NotInCatalog", key: "x" }] } }}
      binding={{ ...binding, contentRevision: 2 }}
    />,
  );
  expect(screen.getByTestId("generative-ui-artifact")).toBe(artifact);
  expect(screen.getByText("最后合法")).toBeTruthy();
  expect(screen.queryByText("坏快照")).toBeNull();
});


it("同名 artifact 切换作用域后不保留旧消息快照", () => {
  const view = render(<GenerativeUiArtifact mode="envelope" candidate={envelope(summarySpec("旧作用域内容"))} binding={binding} />);
  const otherBinding = { ...binding, source: { ...binding.source, scopeKey: "workspace:other:chat", workspaceId: "other" } };
  view.rerender(<GenerativeUiArtifact mode="envelope" candidate={"{"} binding={otherBinding} />);
  expect(screen.queryByText("旧作用域内容")).toBeNull();
  expect(screen.getByTestId("generative-ui-diagnostic-code").textContent).toBe("invalid_json");
  view.rerender(<GenerativeUiArtifact mode="envelope" candidate={envelope(summarySpec("新作用域内容"))} binding={otherBinding} />);
  expect(screen.getByText("新作用域内容")).toBeTruthy();
});


it("渲染异常后同名同revision的不同作用域可以恢复", () => {
  vi.spyOn(console, "error").mockImplementation(() => undefined);
  const original = GENERATIVE_UI_COMPONENTS.Summary;
  const summary = vi.spyOn(GENERATIVE_UI_COMPONENTS as Record<string, (...args: any[]) => any>, "Summary").mockImplementation(() => { throw new Error("broken scope"); });
  const candidate = envelope(summarySpec("新作用域正常渲染"));
  const view = render(<GenerativeUiArtifact mode="envelope" candidate={candidate} binding={binding} />);
  expect(screen.getByTestId("generative-ui-diagnostic-code").textContent).toBe("render_error");
  summary.mockImplementation(original as (...args: any[]) => any);
  view.rerender(<GenerativeUiArtifact mode="envelope" candidate={candidate} binding={{ ...binding, source: { ...binding.source, scopeKey: "workspace:other:chat", workspaceId: "other" } }} />);
  expect(screen.getByText("新作用域正常渲染")).toBeTruthy();
  expect(screen.queryByTestId("generative-ui-fallback")).toBeNull();
});
