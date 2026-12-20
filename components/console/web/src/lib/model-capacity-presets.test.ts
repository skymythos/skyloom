import { describe, expect, it } from "vitest";
import { inferModelCapacitySuggestion } from "./model-capacity-presets";

describe("inferModelCapacitySuggestion", () => {
  it("infers recommended context and output limits for common model families", () => {
    expect(inferModelCapacitySuggestion("claude-sonnet-4-5")).toEqual({
      label: "200K / 32K",
      contextWindowTokens: 200_000,
      maxOutputTokens: 32_768,
    });
    expect(inferModelCapacitySuggestion("openai/gpt-5.6-sol")).toEqual({
      label: "200K / 64K",
      contextWindowTokens: 200_000,
      maxOutputTokens: 65_536,
    });
    expect(inferModelCapacitySuggestion("gpt-4.1-mini")).toEqual({
      label: "1M / 32K",
      contextWindowTokens: 1_000_000,
      maxOutputTokens: 32_768,
    });
    expect(inferModelCapacitySuggestion("gemini-2.5-pro")).toEqual({
      label: "1M / 64K",
      contextWindowTokens: 1_000_000,
      maxOutputTokens: 65_536,
    });
    expect(inferModelCapacitySuggestion("deepseek-reasoner")).toEqual({
      label: "128K / 32K",
      contextWindowTokens: 128_000,
      maxOutputTokens: 32_768,
    });
    expect(inferModelCapacitySuggestion("qwen-max")).toEqual({
      label: "128K / 16K",
      contextWindowTokens: 128_000,
      maxOutputTokens: 16_384,
    });
  });

  it("returns null for unrecognized custom model IDs", () => {
    expect(inferModelCapacitySuggestion("")).toBeNull();
    expect(inferModelCapacitySuggestion("team-preset-model")).toBeNull();
  });
});
