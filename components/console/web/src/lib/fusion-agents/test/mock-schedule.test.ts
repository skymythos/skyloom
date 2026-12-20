import { describe, expect, it } from "vitest";
import { mockScheduleRuns } from "./mock-schedule";

const now = new Date("2026-10-09T02:00:30Z");

describe("mock schedule preview", () => {
  it("walks minutes in the timezone", () => {
    expect(mockScheduleRuns("0 9 * * 1-5", "Asia/Shanghai", now, 2)).toEqual(["2026-10-12T01:00:00.000Z", "2026-10-13T01:00:00.000Z"]);
    expect(mockScheduleRuns("*/15 * * * *", "", now, 3)).toEqual(["2026-10-09T02:15:00.000Z", "2026-10-09T02:30:00.000Z", "2026-10-09T02:45:00.000Z"]);
  });

  it("matches either restricted day field, like the server", () => {
    expect(mockScheduleRuns("0 9 13 * 5", "UTC", now, 2)).toEqual(["2026-10-09T09:00:00.000Z", "2026-10-13T09:00:00.000Z"]);
  });

  it("returns nothing for an invalid cron or one that does not fire within eight days", () => {
    expect(mockScheduleRuns("0 9 * * MON", "UTC", now)).toEqual([]);
    expect(mockScheduleRuns("0 0 1 1 *", "UTC", now)).toEqual([]);
  });
});
