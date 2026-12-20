// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { ResourceFilterTabs } from "./resource-filter-tabs";

function ControlledResourceFilterTabs() {
  const [value, setValue] = useState("all");
  return <ResourceFilterTabs
    ariaLabel="任务状态筛选"
    value={value}
    options={[
      { value: "all", label: "全部 1" },
      { value: "running", label: "运行中 0" },
      { value: "completed", label: "已完成 1" },
    ]}
    onChange={setValue}
  />;
}

describe("ResourceFilterTabs", () => {
  afterEach(cleanup);

  it("uses the shared Radix Tabs selection contract", async () => {
    const user = userEvent.setup();
    render(<ControlledResourceFilterTabs />);

    const all = screen.getByRole("tab", { name: "全部 1" });
    const running = screen.getByRole("tab", { name: "运行中 0" });
    expect(screen.getByRole("tablist", { name: "任务状态筛选" }).getAttribute("data-slot")).toBe("resource-filter-tabs");
    expect(all.getAttribute("data-state")).toBe("active");
    expect(all.getAttribute("data-slot")).toBe("tabs-trigger");

    await user.click(running);
    expect(running.getAttribute("data-state")).toBe("active");
    expect(all.getAttribute("data-state")).toBe("inactive");
  });

  it("supports Radix arrow-key focus movement", async () => {
    const user = userEvent.setup();
    render(<ControlledResourceFilterTabs />);

    await user.click(screen.getByRole("tab", { name: "全部 1" }));
    await user.keyboard("{ArrowRight}");

    expect(document.activeElement).toBe(screen.getByRole("tab", { name: "运行中 0" }));
  });
});
