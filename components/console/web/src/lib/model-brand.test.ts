import { describe, expect, it } from "vitest";
import { modelBrand, resolveModelIconBrand } from "./model-brand";

describe("模型品牌展示匹配", () => {
  it.each([
    ["openai/gpt-6-sol", "openai"], ["apigo/o3-mini", "openai"], ["gpt-4.1", "openai"],
    ["anthropic/claude-sonnet-4-5", "claude"], ["anthropic.claude-3-5-sonnet", "claude"],
    ["google/gemini-2.5-pro", "gemini"],
    ["DeepSeek-V3.2", "deepseek"], ["Qwen/Qwen3-Coder", "qwen"], ["qwq-32b", "qwen"],
    ["moonshotai/kimi-k2", "kimi"], ["moonshot-v1-128k", "kimi"],
    ["z-ai/glm-4.6", "zai"], ["chatglm3-6b", "zai"],
    ["mistralai/mistral-large-latest", "mistral"], ["codestral-latest", "mistral"],
    ["x-ai/grok-4", "grok"], [" MiniMax-M2 ", "minimax"],
  ])("%s 使用 %s 图标", (id, brand) => expect(modelBrand(id)).toBe(brand));

  it.each([undefined, "", "coding", "platform", "openai", "anthropic", "my-gpt-6", "geminiature", "not-deepseek", "custom/new-model", "gemma-3-27b"])("未知 ID %s 不猜品牌", id => {
    expect(modelBrand(id)).toBeUndefined();
  });

  it("显式品牌覆盖模型 ID，generic 保持通用，清空后恢复自动", () => {
    expect(resolveModelIconBrand("private-model", "claude")).toBe("claude");
    expect(resolveModelIconBrand("gpt-6-sol", "qwen")).toBe("qwen");
    expect(resolveModelIconBrand("gpt-6-sol", "generic")).toBeUndefined();
    expect(resolveModelIconBrand("gpt-6-sol", undefined)).toBe("openai");
    expect(resolveModelIconBrand("gpt-6-sol", "future-brand")).toBe("openai");
  });
});
