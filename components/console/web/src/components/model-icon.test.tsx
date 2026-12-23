// @vitest-environment jsdom
import { cleanup, render } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ModelIcon } from "./model-icon";

afterEach(cleanup);
describe("模型图标", () => {
  it.each(["gpt-6-sol", "claude-sonnet-4-5", "gemini-2.5-pro", "deepseek-v3", "qwen3-coder", "kimi-k2", "glm-4.6", "mistral-large", "grok-4", "minimax-m2", "private-model"])("%s 图标保持装饰语义和主题色", modelId => {
    const { container } = render(<ModelIcon modelId={modelId} />);
    const icon = container.querySelector("svg")!;
    expect(icon.getAttribute("aria-hidden")).toBe("true");
    expect(icon.getAttribute("focusable")).toBe("false");
    expect(icon.classList.contains("shrink-0")).toBe(true);
    expect(icon.querySelector("path")).not.toBeNull();
    expect(container.querySelector("[style], title, img")).toBeNull();
  });
  it("未知模型与未选模型都使用通用图标", () => {
    const { container, rerender } = render(<ModelIcon modelId="private-model" />);
    expect(container.firstElementChild?.getAttribute("data-brand")).toBe("generic");
    rerender(<ModelIcon />);
    expect(container.firstElementChild?.getAttribute("data-brand")).toBe("generic");
  });
  it("品牌覆盖、显式通用与恢复自动在同一图标上生效", () => {
    const { container, rerender } = render(<ModelIcon modelId="gpt-6-sol" iconBrand="claude" />);
    expect(container.firstElementChild?.getAttribute("data-brand")).toBe("claude");
    rerender(<ModelIcon modelId="gpt-6-sol" iconBrand="generic" />);
    expect(container.firstElementChild?.getAttribute("data-brand")).toBe("generic");
    rerender(<ModelIcon modelId="gpt-6-sol" />);
    expect(container.firstElementChild?.getAttribute("data-brand")).toBe("openai");
  });
});
