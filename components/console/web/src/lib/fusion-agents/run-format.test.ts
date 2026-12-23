import { describe, expect, it } from "vitest";
import { translate } from "../i18n";
import { formatDurationMillis, formatRunCost, formatRunCostWithBudget, formatStepModelLabel, formatTokenCount } from "./run-format";

describe("run-format", () => {
  it("uses two decimals and a threshold for small known costs in nodes and totals", () => {
    for (const [costMicros, label] of [[0, "$0.00"], [1, "< $0.01"], [4479, "< $0.01"], [9999, "< $0.01"], [10000, "$0.01"], [13748, "$0.01"], [125000, "$0.13"]] as const) {
      expect(formatRunCost({ inputTokens: 0, outputTokens: 0, costMicros, costKnown: true }, "en")).toBe(label);
    }
    expect(formatRunCost({ inputTokens: 0, outputTokens: 0, costMicros: 4479, costKnown: true }, "zh-CN")).toBe("< US$0.01");
    expect(formatRunCostWithBudget({ inputTokens: 0, outputTokens: 0, costMicros: 4479, costKnown: true }, 5, "en")).toBe("< $0.01 / $5.00");
  });
  it("preserves missing costs and the exact lower bound for incomplete costs", () => {
    expect(formatRunCost(null, "en")).toBe("—");
    expect(formatRunCost({ inputTokens: 0, outputTokens: 0, costMicros: 0, costKnown: false }, "en")).toBe("—");
    expect(formatRunCost({ inputTokens: 0, outputTokens: 0, costMicros: 4479, costKnown: false }, "en")).toBe("≥ $0.004479");
  });
  it("formats duration and usage", () => {
    expect(formatDurationMillis(450)).toBe("450ms");
    expect(formatDurationMillis(9_500)).toBe("9.5s");
    expect(formatDurationMillis(12_500)).toBe("13s");
    expect(formatDurationMillis(125_000)).toBe("2m 5s");
    expect(formatTokenCount({ inputTokens: 1000, outputTokens: 500, costMicros: 0, costKnown: true })).toBe("1,500");
    expect(formatRunCost({ inputTokens: 0, outputTokens: 0, costMicros: 2_500_000, costKnown: true }, "en")).toBe("$2.50");
    expect(formatRunCost({ inputTokens: 0, outputTokens: 0, costMicros: 100, costKnown: false }, "en")).toMatch(/^≥/);
    expect(formatRunCostWithBudget(null, 5, "en")).toBe("—");
    expect(formatRunCostWithBudget({ inputTokens: 0, outputTokens: 0, costMicros: 1_000_000, costKnown: true }, 5, "en")).toContain("/");
    expect(formatRunCostWithBudget({ inputTokens: 0, outputTokens: 0, costMicros: 1_000_000, costKnown: true }, 0, "en")).not.toContain("/");
    const t = (key: "agents.runs.detail.modelFallback" | "agents.runs.detail.noModel", values?: Record<string, string>) => translate("zh-CN", key, values);
    expect(formatStepModelLabel("cfg", "cfg", t)).toBe("cfg");
    expect(formatStepModelLabel("cfg", "used", t)).toBe("cfg（实际 used）");
  });
});
