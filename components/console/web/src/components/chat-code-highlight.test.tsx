// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ChatCodeHighlight } from "./chat-code-highlight";

afterEach(() => {
  cleanup();
});

describe("ChatCodeHighlight", () => {
  it("流式增量追加代码时保留已有 token <span> DOM 引用，并仅追加尾部文本", async () => {
    const initial = "const a = 1";
    const { container, rerender } = render(<ChatCodeHighlight text={initial} language="typescript" />);

    const constSpan = await waitFor(() => {
      const el = screen.getByText("const");
      expect(el.tagName).toBe("SPAN");
      return el;
    });

    // 追加第二行（即使处于节流等待新 highlight 期间，也不得销毁已挂载 span）
    const appended = "const a = 1\nconst b = 2";
    rerender(<ChatCodeHighlight text={appended} language="typescript" />);

    expect(container.textContent).toBe(appended);
    expect(screen.getByText("const")).toBe(constSpan);

    // 等待第二行也被高亮为独立 token <span> 后，第一行原有的 token DOM 节点仍保持同一个引用
    await waitFor(() => {
      expect(screen.getAllByText("const")).toHaveLength(2);
    });
    expect(screen.getAllByText("const")[0]).toBe(constSpan);
  });

  it("语言切换或非前缀覆盖时回退为纯文本渲染", async () => {
    const { container, rerender } = render(<ChatCodeHighlight text="const x = 1" language="typescript" />);
    await waitFor(() => {
      expect(screen.getByText("const").tagName).toBe("SPAN");
    });

    // 非前缀覆盖
    rerender(<ChatCodeHighlight text="let y = 2" language="typescript" />);
    expect(container.textContent).toBe("let y = 2");
    expect(container.querySelector("span")).toBeNull();

    // 重新高亮后切换语言
    await waitFor(() => {
      expect(screen.getByText("let").tagName).toBe("SPAN");
    });
    rerender(<ChatCodeHighlight text="let y = 2" language="python" />);
    expect(container.textContent).toBe("let y = 2");
    expect(container.querySelector("span")).toBeNull();
  });
});
