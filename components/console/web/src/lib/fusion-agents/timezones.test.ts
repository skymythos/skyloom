import { describe, expect, it } from "vitest";
import { timezoneOption, timezoneOptions } from "./timezones";

const winter = new Date("2026-01-15T00:00:00Z");
const summer = new Date("2026-07-15T00:00:00Z");

describe("timezone options", () => {
  it("labels a timezone with its current offset", () => {
    expect(timezoneOption("Asia/Shanghai", winter)).toEqual({ value: "Asia/Shanghai", label: "(GMT+08:00) Asia/Shanghai", offset: 480 });
    expect(timezoneOption("UTC", winter)).toEqual({ value: "UTC", label: "(GMT+00:00) UTC", offset: 0 });
    expect(timezoneOption("America/New_York", winter).label).toBe("(GMT-05:00) America/New_York");
    expect(timezoneOption("America/New_York", summer)).toMatchObject({ label: "(GMT-04:00) America/New_York", offset: -240 });
    expect(timezoneOption("Asia/Kolkata", winter).offset).toBe(330);
  });

  it("keeps a timezone that the browser does not know, without an offset", () => {
    expect(timezoneOption("Mars/Olympus", winter)).toEqual({ value: "Mars/Olympus", label: "Mars/Olympus", offset: 0 });
  });

  it("lists every supported timezone, UTC and the current one, by offset and name", () => {
    const options = timezoneOptions("Mars/Olympus", winter);
    const values = options.map((o) => o.value);
    expect(values).toContain("UTC");
    expect(values).toContain("Asia/Shanghai");
    expect(values).toContain("Mars/Olympus");
    expect(new Set(values).size).toBe(values.length);
    const offsets = options.map((o) => o.offset);
    expect(offsets).toEqual([...offsets].sort((a, b) => a - b));
    expect(values.indexOf("Asia/Chongqing")).toBeLessThan(values.indexOf("Asia/Shanghai"));
  });
});
