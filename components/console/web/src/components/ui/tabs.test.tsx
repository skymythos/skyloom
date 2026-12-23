import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./tabs";

function ControlledTabs() {
  const [value, setValue] = useState("self");
  return <Tabs value={value} onValueChange={setValue}>
    <TabsList aria-label="范围">
      <TabsTrigger value="self">Self</TabsTrigger>
      <TabsTrigger value="workspace">Workspace</TabsTrigger>
      <TabsTrigger value="public">Public</TabsTrigger>
    </TabsList>
  </Tabs>;
}

describe("Tabs", () => {
  afterEach(cleanup);

  it.each(["underline", "workspace"] as const)("%s 页签保留方向键切换、禁用和面板关联", async (variant) => {
    const user = userEvent.setup();
    render(<Tabs defaultValue="overview"><TabsList variant={variant} aria-label="详情"><TabsTrigger variant={variant} value="overview">概览</TabsTrigger><TabsTrigger variant={variant} value="disabled" disabled>不可用</TabsTrigger><TabsTrigger variant={variant} value="storage">存储</TabsTrigger></TabsList><TabsContent value="overview">实例配置</TabsContent><TabsContent value="storage">持久卷</TabsContent></Tabs>);
    const overview = screen.getByRole("tab", { name: "概览" });
    expect(overview.className).toContain("data-[state=active]:border-console-action");
    await user.click(overview);
    await user.keyboard("{ArrowRight}");
    const storage = screen.getByRole("tab", { name: "存储" });
    expect(document.activeElement).toBe(storage);
    expect(storage.getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("tabpanel").id).toBe(storage.getAttribute("aria-controls"));
  });

  it("provides shadcn data slots and controlled selection", async () => {
    const user = userEvent.setup();
    render(<ControlledTabs />);

    const self = screen.getByRole("tab", { name: "Self" });
    const workspace = screen.getByRole("tab", { name: "Workspace" });
    const tablist = screen.getByRole("tablist", { name: "范围" });
    expect(self.getAttribute("data-state")).toBe("active");
    expect(self.getAttribute("data-slot")).toBe("tabs-trigger");
    expect(self.className).toContain("rounded-sm");
    expect(tablist.getAttribute("data-variant")).toBe("segmented");
    expect(tablist.className).toContain("rounded-md");

    await user.click(workspace);
    expect(workspace.getAttribute("data-state")).toBe("active");
    expect(self.getAttribute("data-state")).toBe("inactive");
  });

  it("uses Radix arrow-key navigation", async () => {
    const user = userEvent.setup();
    render(<ControlledTabs />);

    const self = screen.getByRole("tab", { name: "Self" });
    await user.click(self);
    await user.keyboard("{ArrowRight}");

    expect(document.activeElement).toBe(screen.getByRole("tab", { name: "Workspace" }));
  });
});
// @vitest-environment jsdom
