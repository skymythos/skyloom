// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { DegradedHint, isDegraded } from "./degraded-hint";

afterEach(cleanup);

describe("DegradedHint", () => {
  it("keeps the status element mounted and only changes its content", () => {
    const { rerender } = render(<DegradedHint active={false} message="没能读取模型列表" />);
    const region = screen.getByRole("status");
    expect(region.textContent).toBe("");
    expect(region.className).toContain("sr-only");
    rerender(<DegradedHint active message="没能读取模型列表" />);
    expect(screen.getByRole("status")).toBe(region);
    expect(region.textContent).toContain("没能读取模型列表");
    expect(region.className).not.toContain("sr-only");
    expect(region.getAttribute("data-active")).toBe("true");
  });

  it("offers a retry as an inline link button", async () => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    render(<DegradedHint active message="没能读取模型列表" onRetry={onRetry} />);
    const retry = screen.getByRole("button", { name: "重试" });
    expect(retry.getAttribute("data-size")).toBe("inline");
    await user.click(retry);
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("is degraded only when the read failed and no earlier data exists", () => {
    expect(isDegraded({ isError: true, data: undefined })).toBe(true);
    expect(isDegraded({ isError: true, data: [] })).toBe(false);
    expect(isDegraded({ isError: false, data: undefined })).toBe(false);
  });
});
