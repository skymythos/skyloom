import { describe, expect, it } from "vitest";
import { contextStatTime } from "./context-usage";

describe("上下文统计时点", () => {
  it("缺失或非法时间明确保持未知，合法时间按浏览器时区和语言显示到秒", () => {
    expect(contextStatTime(undefined, "zh-CN")).toBeUndefined();
    expect(contextStatTime("invalid", "zh-CN")).toBeUndefined();
    const date = "2026-10-10T16:37:20Z";
    expect(contextStatTime(date, "en")).toBe(new Intl.DateTimeFormat("en", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false }).format(new Date(date)));
  });
});
