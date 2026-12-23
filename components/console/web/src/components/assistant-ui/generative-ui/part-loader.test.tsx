// @vitest-environment jsdom
import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { createAssistantPartsLoader } from "../assistant-parts-loader";
import { MessageContentRenderer } from "../message-content-renderer";
import { createGenerativePartLoader, generativePartLoader } from "./part-loader";

const source = { workspaceId: "ws", scopeKey: "scope-a", conversationId: "chat", messageId: "m-1" };
let realIndexModule: Awaited<typeof import("./index")>;

beforeAll(async () => {
  realIndexModule = await import("./index");
}, 15_000);

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

it("纯文本消息不触发 generative-ui Part 模块加载", () => {
  const ready = vi.spyOn(generativePartLoader, "ready").mockReturnValue(undefined);
  const load = vi.spyOn(generativePartLoader, "load");
  render(
    <MessageContentRenderer
      text="普通文本回退"
      content={[{ type: "text", text: "第一段纯文本" }]}
      source={source}
      renderText={text => <p>{text}</p>}
    />,
  );
  expect(screen.getByText("第一段纯文本")).toBeTruthy();
  expect(load).not.toHaveBeenCalled();
  expect(ready).not.toHaveBeenCalled();
});

it("createGenerativePartLoader 与 createAssistantPartsLoader 并发去重且失败后可重试", async () => {
  const FakeArtifact = () => <div data-testid="fake-artifact" />;
  const FakeFallback = () => <div data-testid="fake-fallback" />;
  const partImporter = vi.fn()
    .mockRejectedValueOnce(new Error("chunk load failed"))
    .mockResolvedValueOnce({ GenerativeUiArtifact: FakeArtifact, GenerativeUiFallback: FakeFallback });
  const partLoader = createGenerativePartLoader(partImporter);

  await expect(partLoader.load()).rejects.toThrow("chunk load failed");
  expect(partLoader.ready()).toBeUndefined();

  const [first, second] = await Promise.all([partLoader.load(), partLoader.load()]);
  expect(partImporter).toHaveBeenCalledTimes(2);
  expect(first.GenerativeUiArtifact).toBe(FakeArtifact);
  expect(second.GenerativeUiFallback).toBe(FakeFallback);
  expect(partLoader.ready()).toEqual({ GenerativeUiArtifact: FakeArtifact, GenerativeUiFallback: FakeFallback });

  const FakeParts = () => null;
  const partsImporter = vi.fn()
    .mockRejectedValueOnce(new Error("parts failed"))
    .mockResolvedValueOnce({ AssistantParts: FakeParts });
  const partsLoader = createAssistantPartsLoader(partsImporter);

  await expect(partsLoader.load()).rejects.toThrow("parts failed");
  expect(partsLoader.ready()).toBeUndefined();
  const [p1, p2] = await Promise.all([partsLoader.load(), partsLoader.load()]);
  expect(partsImporter).toHaveBeenCalledTimes(2);
  expect(p1).toBe(FakeParts);
  expect(p2).toBe(FakeParts);
});

it("冷加载 UI Part 时不兼容格式先渲染轻量降级，模块到达后切换为真实组件", async () => {
  let resolveLoad!: (value: {
    GenerativeUiArtifact: typeof realIndexModule.GenerativeUiArtifact;
    GenerativeUiFallback: typeof realIndexModule.GenerativeUiFallback;
  }) => void;
  const pending = new Promise<{
    GenerativeUiArtifact: typeof realIndexModule.GenerativeUiArtifact;
    GenerativeUiFallback: typeof realIndexModule.GenerativeUiFallback;
  }>((resolve) => { resolveLoad = resolve; });
  vi.spyOn(generativePartLoader, "ready").mockReturnValue(undefined);
  const load = vi.spyOn(generativePartLoader, "load").mockReturnValue(pending);

  const candidate = {
    schemaVersion: "fusion.ui/1",
    catalogVersion: "fusion.console/1",
    summary: "实时卡片摘要",
    spec: { root: [{ component: "Summary", key: "s", props: { title: "结果", text: "正文" } }] },
  };
  const { container } = render(
    <MessageContentRenderer
      text=""
      content={[
        { type: "ui", id: "unknown-part", format: "future/1", candidate: {} },
        { type: "ui", id: "valid-part", format: "fusion.ui/1", candidate },
      ]}
      source={source}
      renderText={text => <p>{text}</p>}
    />,
  );

  // 冷加载期间：不支持 schema 的 part 立即可见轻量降级，避免空白阻塞。
  expect(screen.getByTestId("generative-ui-fallback").getAttribute("data-diagnostic-code")).toBe("unsupported_schema");
  expect(container.querySelector('[data-slot="generative-ui-artifact"]')).toBeNull();
  expect(load).toHaveBeenCalledTimes(2);

  await act(async () => {
    resolveLoad({
      GenerativeUiArtifact: realIndexModule.GenerativeUiArtifact,
      GenerativeUiFallback: realIndexModule.GenerativeUiFallback,
    });
  });

  expect(container.querySelector('[data-slot="generative-ui-artifact"]')).toBeTruthy();
  expect(screen.getByText("实时卡片摘要")).toBeTruthy();
  expect(await screen.findByTestId("generative-ui-artifact")).toBeTruthy();
  expect(screen.getByTestId("generative-ui-fallback").getAttribute("data-diagnostic-code")).toBe("unsupported_schema");
});
