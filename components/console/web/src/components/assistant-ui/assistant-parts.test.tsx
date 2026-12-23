// @vitest-environment jsdom
import type { ThreadMessageLike } from "@assistant-ui/react";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, expect, it } from "vitest";
import { AssistantMessage, AssistantMessages, AssistantThread } from "./assistant-thread";
import { DEFAULT_TOOL_CARD_REGISTRY } from "./tool-cards";
import type { GenerativeUiDiagnostic } from "./generative-ui";
import { generativeRendererLoader } from "./generative-ui/renderer-loader";
import { assistantPartsLoader } from "./assistant-parts-loader";

// 本组验证原生 Part 编排；首次模块加载和失败恢复由冷模块回归覆盖。
beforeAll(async () => { await Promise.all([assistantPartsLoader.load(), generativeRendererLoader.load()]); });

afterEach(cleanup);

type Item = { id: string; content: ThreadMessageLike["content"] };

const getMessage = (item: Item): ThreadMessageLike => ({ id: item.id, role: "assistant", content: item.content });

// 只替换网络边界：线程、Runtime、消息投影与 Part 渲染全部使用真实实现。
const source = { scopeKey: "workspace:ws:chat", workspaceId: "ws" };

it("在真实 AssistantThread/AssistantMessages 下渲染 text、tool-call、data、generative-ui 四类原生 Part", () => {
  const items: Item[] = [{
    id: "m1",
    content: [
      { type: "text", text: "这是正文" },
      {
        type: "tool-call",
        toolCallId: "call-1",
        toolName: "assistant_page_resource__v1",
        args: { kind: "task", id: "task-a" },
        result: { title: "任务 A", kind: "task", id: "task-a", reason: "权限不足" },
      },
      { type: "data", name: "fusion-progress", data: { value: 42 } },
      { type: "generative-ui", spec: { root: [{ component: "Summary", key: "summary", props: { title: "执行摘要", text: "已完成 3 步" } }] } },
    ],
  }];
  render(
    <AssistantThread scope="g0-all" items={items} getMessage={getMessage} getMessageId={item => item.id}>
      <AssistantMessages<Item>
        parts={{
          hostCovers: [],
          tools: DEFAULT_TOOL_CARD_REGISTRY,
          data: { byName: { "fusion-progress": (part) => <span data-testid="data-part">{String((part.data as { value: number }).value)}</span> } },
          generativeUI: { source },
        }}
      >
        {() => null}
      </AssistantMessages>
    </AssistantThread>,
  );

  expect(screen.getByText("这是正文")).toBeTruthy();
  expect(screen.getByTestId("tool-card").getAttribute("data-tool-call-id")).toBe("call-1");
  expect(screen.getByTestId("data-part").textContent).toBe("42");
  expect(screen.getByTestId("generative-ui-artifact")).toBeTruthy();
  expect(screen.getByText("执行摘要")).toBeTruthy();
});

it("宿主 renderer 声明的 Part 类型不再由原生 Part 重复渲染", () => {
  const items: Item[] = [{
    id: "m1",
    content: [
      { type: "text", text: "宿主正文" },
      { type: "tool-call", toolCallId: "call-1", toolName: "assistant_page_resource__v1", args: {}, result: { title: "任务 A" } },
      { type: "data", name: "fusion-progress", data: { value: 7 } },
    ],
  }];
  render(
    <AssistantThread scope="g0-coverage" items={items} getMessage={getMessage}>
      <AssistantMessages<Item>
        parts={{ hostCovers: ["text", "data"], tools: DEFAULT_TOOL_CARD_REGISTRY }}
      >
        {(item) => <span data-testid="host-renderer">{`宿主:${item.id}`}</span>}
      </AssistantMessages>
    </AssistantThread>,
  );

  expect(screen.getAllByTestId("host-renderer")).toHaveLength(1);
  expect(screen.queryByText("宿主正文")).toBeNull();
  expect(screen.queryByTestId("data-part")).toBeNull();
  // 工具结果只出现一次，且来自原生 tool-call Part。
  expect(screen.getAllByTestId("tool-card")).toHaveLength(1);
});

it("未知组件与无效 spec 只降级本 artifact，Thread 其他内容仍可读", () => {
  const diagnostics: GenerativeUiDiagnostic[] = [];
  const items: Item[] = [{
    id: "m1",
    content: [
      { type: "text", text: "正文仍在" },
      { type: "generative-ui", spec: { root: [{ component: "NotInCatalog", key: "x" }] } },
      { type: "generative-ui", spec: { root: [{ component: "Summary", key: "ok", props: { title: "合法卡", text: "可见" } }] } },
      { type: "generative-ui", spec: { root: [{ component: "Summary", key: "broken" }] } },
    ],
  }];
  expect(() => render(
    <AssistantThread scope="g0-degrade" items={items} getMessage={getMessage}>
      <AssistantMessages<Item>
        parts={{ hostCovers: [], generativeUI: { source, onDiagnostic: (diagnostic) => diagnostics.push(diagnostic) } }}
      >
        {() => null}
      </AssistantMessages>
    </AssistantThread>,
  )).not.toThrow();

  expect(screen.getByText("正文仍在")).toBeTruthy();
  expect(screen.getByText("合法卡")).toBeTruthy();
  expect(screen.getAllByTestId("generative-ui-fallback")).toHaveLength(2);
  expect(diagnostics.map((diagnostic) => diagnostic.code)).toContain("unknown_component");
});

it("同一 toolCallId 重复到达只挂载一张卡；宿主已渲染时原生不再渲染", () => {
  const items: Item[] = [{
    id: "m1",
    content: [
      { type: "tool-call", toolCallId: "call-dup", toolName: "assistant_page_resource__v1", args: {}, result: { title: "重复" } },
      { type: "tool-call", toolCallId: "call-dup", toolName: "assistant_page_resource__v1", args: {}, result: { title: "重复" } },
    ],
  }];
  render(
    <AssistantThread scope="g0-dedupe" items={items} getMessage={getMessage}>
      <AssistantMessages<Item> parts={{ hostCovers: [] }}>{() => null}</AssistantMessages>
    </AssistantThread>,
  );
  expect(screen.getAllByTestId("tool-card")).toHaveLength(1);
  expect(screen.getByText(/重复/)).toBeTruthy();
});

it("未传 parts 时保持五个既有调用点的行为：只渲染宿主 renderer", () => {
  const items: Item[] = [{ id: "m1", content: [{ type: "data", name: "fusion-progress", data: { value: 1 } }] }];
  render(
    <AssistantThread scope="legacy" items={items} getMessage={getMessage}>
      <AssistantMessages<Item>>{(item) => <span data-testid="legacy">{item.id}</span>}</AssistantMessages>
    </AssistantThread>,
  );
  expect(screen.getByTestId("legacy")).toBeTruthy();
  expect(screen.queryByTestId("data-part")).toBeNull();
});

it("虚拟单条 AssistantMessage 同样可以挂载原生 Part", () => {
  const items: Item[] = [{ id: "vm", content: [{ type: "generative-ui", spec: { root: [{ component: "Summary", key: "s", props: { title: "虚拟", text: "p" } }] } }] }];
  render(
    <AssistantThread scope="virtual-parts" items={items} getMessage={getMessage}>
      <AssistantMessage id="vm" parts={{ hostCovers: [], generativeUI: { source } }}>{null}</AssistantMessage>
    </AssistantThread>,
  );
  expect(screen.getByText("虚拟")).toBeTruthy();
});
