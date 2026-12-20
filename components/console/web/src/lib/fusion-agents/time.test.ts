import { describe, expect, it } from "vitest";
import { displayTime } from "./time";

describe("displayTime", () => {
  const now = new Date(2026, 9, 7, 12, 0);
  it("shows local month, day and minute for this year", () => {
    expect(displayTime(new Date(2026, 9, 7, 4, 9, 3).toISOString(), now)).toBe("10-07 04:09");
  });
  it("adds the year for other years", () => {
    expect(displayTime(new Date(2025, 0, 2, 3, 4).toISOString(), now)).toBe("2025-01-02 03:04");
  });
  it("shows nothing for empty, invalid or zero times", () => {
    expect([undefined, "", "not a time", "0001-01-01T00:00:00Z"].map((value) => displayTime(value, now))).toEqual(["", "", "", ""]);
  });
});
