import { describe, expect, it } from "vitest";
import { resourceDate } from "./resource-date";

describe("resourceDate", () => {
  it.each([undefined, "", "—", "invalid", "0001-01-01T00:00:00Z"])("shows a missing marker for %s", value => {
    expect(resourceDate(value, "zh-CN")).toBe("—");
  });
  it("uses the selected locale for a valid timestamp", () => {
    expect(resourceDate("2026-11-13T08:00:00Z", "en-US")).toBe(new Date("2026-11-13T08:00:00Z").toLocaleDateString("en-US"));
  });
});
