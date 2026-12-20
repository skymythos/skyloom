// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { ToggleGroup, ToggleGroupItem } from "./toggle-group";

afterEach(cleanup);

function Days() {
  const [days, setDays] = useState(["1"]);
  return <ToggleGroup type="multiple" variant="outline" aria-label="星期" value={days} onValueChange={setDays}>
    <ToggleGroupItem value="1">周一</ToggleGroupItem>
    <ToggleGroupItem value="2">周二</ToggleGroupItem>
    <ToggleGroupItem value="3" disabled>周三</ToggleGroupItem>
    <ToggleGroupItem value="4">周四</ToggleGroupItem>
  </ToggleGroup>;
}

function Period() {
  const [value, setValue] = useState("am");
  return <ToggleGroup type="single" aria-label="上午或下午" value={value} onValueChange={(next) => { if (next) setValue(next); }}>
    <ToggleGroupItem value="am">AM</ToggleGroupItem>
    <ToggleGroupItem value="pm">PM</ToggleGroupItem>
  </ToggleGroup>;
}

describe("ToggleGroup", () => {
  it("presses several items and exposes the shadcn slots and variant", async () => {
    const user = userEvent.setup();
    render(<Days />);
    const group = screen.getByRole("toolbar", { name: "星期" });
    expect(group.getAttribute("data-slot")).toBe("toggle-group");
    expect(group.getAttribute("data-variant")).toBe("outline");
    const monday = screen.getByRole("button", { name: "周一" });
    const tuesday = screen.getByRole("button", { name: "周二" });
    expect(monday.getAttribute("data-slot")).toBe("toggle-group-item");
    expect(monday.className).toContain("data-[state=on]:border-console-action");
    expect(monday.className).toContain("data-[state=on]:bg-accent-soft");
    expect(monday.className).toContain("data-[state=on]:text-console-action");
    expect(monday.className).toContain("border-border");
    expect(monday.getAttribute("aria-pressed")).toBe("true");
    await user.click(tuesday);
    expect(tuesday.getAttribute("aria-pressed")).toBe("true");
    expect(monday.getAttribute("aria-pressed")).toBe("true");
  });

  it("moves focus with the arrow keys, skips disabled items and toggles with Space", async () => {
    const user = userEvent.setup();
    render(<Days />);
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "周一" }));
    await user.keyboard("{ArrowRight}{ArrowRight}");
    const thursday = screen.getByRole("button", { name: "周四" });
    expect(document.activeElement).toBe(thursday);
    await user.keyboard(" ");
    expect(thursday.getAttribute("aria-pressed")).toBe("true");
  });

  it("selects one item in single mode with the segmented style", async () => {
    const user = userEvent.setup();
    render(<Period />);
    expect(screen.getByRole("radiogroup", { name: "上午或下午" }).getAttribute("data-variant")).toBe("segmented");
    const pm = screen.getByRole("radio", { name: "PM" });
    expect(pm.className).toContain("rounded-sm");
    expect(pm.className).toContain("data-[state=on]:text-console-action");
    await user.click(pm);
    expect(pm.getAttribute("aria-checked")).toBe("true");
    expect(screen.getByRole("radio", { name: "AM" }).getAttribute("aria-checked")).toBe("false");
    // 再次点击已选的项不会清空选择。
    await user.click(pm);
    expect(pm.getAttribute("aria-checked")).toBe("true");
  });
});
