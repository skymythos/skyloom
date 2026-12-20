import { describe, expect, it } from "vitest";
import { totalTokens, totalIndexedRunTokens, tokenComposition } from "./observability-tokens";

describe("observability token accounting", () => {
  it("counts exclusive cache buckets once and keeps reasoning within output", () => {
    const tokens = { input: 200, output: 100, reasoning: 40, cacheRead: 700, cacheWrite: 100, unclassified: 5 };
    expect(totalTokens(tokens)).toBe(1105);
    expect(Object.values(tokenComposition(tokens)).reduce((sum, count) => sum + count, 0)).toBe(1105);
    expect(totalIndexedRunTokens({ inputTokens: 200, outputTokens: 100, reasoningTokens: 40, cacheReadTokens: 700, cacheWriteTokens: 100, unclassifiedTokens: 5 })).toBe(1105);
  });
});
