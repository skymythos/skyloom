// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { capabilityMessage } from "./capability-errors";

afterEach(() => {
  vi.restoreAllMocks();
});

it("语言偏好不可访问时，能力错误仍返回可读说明", () => {
  vi.spyOn(window, "localStorage", "get").mockImplementation(() => {
    throw new DOMException("Denied", "SecurityError");
  });
  expect(capabilityMessage("capability.not_in_environment", "检查步骤")).toContain("检查步骤");
});
