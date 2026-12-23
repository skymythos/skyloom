// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { Badge } from "./badge";

afterEach(cleanup);
describe("Badge semantic tones", () => {
  it.each([
    ["success", "bg-success-soft", "text-success"],
    ["warning", "bg-warning-soft", "text-warning"],
    ["info", "bg-info-soft", "text-info"],
    ["muted", "bg-muted", "text-muted-foreground"],
    ["inverse", "bg-foreground", "text-background"],
  ] as const)("%s preserves status text and semantic colors", (tone, background, foreground) => {
    render(<Badge tone={tone} role="status">状态说明</Badge>);
    const badge = screen.getByRole("status");
    expect(badge.textContent).toBe("状态说明");
    expect(badge.dataset.tone).toBe(tone);
    expect(badge.classList.contains(background)).toBe(true);
    expect(badge.classList.contains(foreground)).toBe(true);
  });
  it("keeps the default tone and caller attributes", () => {
    render(<Badge aria-label="状态" className="px-3">已就绪</Badge>);
    const badge = screen.getByLabelText("状态");
    expect(badge.dataset.tone).toBe("default");
    expect(badge.classList.contains("px-3")).toBe(true);
    expect(badge.classList.contains("px-2")).toBe(false);
  });
});
