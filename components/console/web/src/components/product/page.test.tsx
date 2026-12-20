// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it } from "vitest";
import { MarketplacePageFrame, MyAiPageFrame, PageColumn, PageField, PageFrame, PageHeader, PageSearch, PageSection, PageState } from "./page";

describe("page frame primitives", () => {
  afterEach(cleanup);

  it("renders the catalog frame with the Marketplace gutter", () => {
    render(<PageFrame>body</PageFrame>);
    const frame = screen.getByText("body");
    expect(frame.dataset.slot).toBe("page-frame");
    expect(frame.className).toContain("px-7");
    expect(frame.className).toContain("xl:px-10");
    expect(frame.className).toContain("pb-14");
  });

  it("fills the height in the workbench variant", () => {
    render(<PageFrame variant="workbench">body</PageFrame>);
    expect(screen.getByText("body").className).toContain("h-full");
    expect(screen.getByText("body").className).not.toContain("pb-14");
  });

  it("centers the form column inside the full-width frame", () => {
    render(<PageFrame><PageColumn>form</PageColumn></PageFrame>);
    const column = screen.getByText("form");
    expect(column.className).toContain("mx-auto");
    expect(column.className).toContain("max-w-4xl");
    expect(column.parentElement?.className).not.toContain("mx-auto");
  });

  it("centers settings directories while retaining the narrower form column", () => {
    render(<PageFrame><PageColumn variant="settings"><PageColumn>settings form</PageColumn></PageColumn></PageFrame>);
    const form = screen.getByText("settings form");
    expect(form.className).toContain("max-w-4xl");
    expect(form.parentElement?.dataset.variant).toBe("settings");
    expect(form.parentElement?.className).toContain("max-w-360");
    expect(form.parentElement?.className).toContain("mx-auto");
  });

  it("keeps Marketplace headings and content in the Settings centered column", () => {
    const { container } = render(<MarketplacePageFrame><PageHeader title="Skill" /><section aria-label="资源目录">catalog</section></MarketplacePageFrame>);
    const title = screen.getByRole("heading", { name: "Skill" });
    const column = title.closest('[data-slot="page-column"]');
    expect(column?.getAttribute("data-variant")).toBe("settings");
    expect(column?.className).toContain("mx-auto");
    expect(column?.className).toContain("max-w-360");
    expect(column?.contains(screen.getByRole("region", { name: "资源目录" }))).toBe(true);
    expect(container.querySelectorAll('[data-slot="page-frame"]')).toHaveLength(1);
    expect(container.querySelectorAll('[data-slot="page-column"]')).toHaveLength(1);
  });

  it("retains workbench height inside the centered Marketplace column", () => {
    render(<MarketplacePageFrame variant="workbench"><div>canvas</div></MarketplacePageFrame>);
    const column = screen.getByText("canvas").parentElement!;
    expect(column.dataset.variant).toBe("settings");
    expect(column.className).toContain("max-w-360");
    expect(column.className).toContain("flex-col");
    expect(column.className).toContain("min-h-0");
    expect(column.className).toContain("h-full");
    expect(column.parentElement?.dataset.variant).toBe("workbench");
  });

  it.each([
    [undefined, "max-w-6xl"],
    ["catalog", "max-w-400"],
  ] as const)("centers MyAI headings and content with width %s", (width, expected) => {
    const { container } = render(<MyAiPageFrame width={width}><PageHeader title="MyAI" /><section aria-label="employee content">content</section></MyAiPageFrame>);
    const frame = screen.getByRole("heading", { name: "MyAI" }).closest('[data-slot="page-frame"]');
    expect(frame?.className).toContain("mx-auto");
    expect(frame?.className).toContain(expected);
    expect(frame?.className).toContain("px-7");
    expect(frame?.contains(screen.getByRole("region", { name: "employee content" }))).toBe(true);
    expect(container.querySelectorAll('[data-slot="page-frame"]')).toHaveLength(1);
    expect(container.querySelector('[data-slot="page-column"]')).toBeNull();
  });

  it("retains MyAI workbench height, refs and the narrower form column", () => {
    let frame: HTMLDivElement | null = null;
    render(<MyAiPageFrame variant="workbench" ref={node => { frame = node; }} className="gap-5"><PageColumn>employee form</PageColumn></MyAiPageFrame>);
    expect(frame).toBe(screen.getByText("employee form").parentElement);
    expect(frame!.className).toContain("h-full");
    expect(frame!.className).toContain("min-h-0");
    expect(frame!.className).toContain("gap-5");
    expect(screen.getByText("employee form").className).toContain("max-w-4xl");
  });

  it("centers the navigation and form together without capping the page frame", () => {
    render(<PageFrame><PageColumn variant="with-navigation"><aside>steps</aside><PageColumn>setup form</PageColumn></PageColumn></PageFrame>);
    const form = screen.getByText("setup form");
    const layout = form.parentElement!;
    expect(layout.dataset.variant).toBe("with-navigation");
    expect(layout.className).toContain("mx-auto");
    expect(layout.className).toContain("max-w-6xl");
    expect(layout.className).toContain("grid-cols-[15rem_minmax(0,1fr)]");
    expect(form.className).toContain("max-w-4xl");
    expect(layout.parentElement?.className).not.toMatch(/mx-auto|max-w-/);
  });

  it("renders a level-one heading with breadcrumb, description and actions", () => {
    render(<PageHeader breadcrumb="Marketplace / " title="Agent Hub" description="desc" actions={<button type="button">New</button>} />);
    expect(screen.getByRole("heading", { level: 1, name: "Agent Hub" })).toBeTruthy();
    expect(screen.getByText("Marketplace /").dataset.slot).toBe("page-breadcrumb");
    expect(screen.getByText("desc").className).toContain("text-xs");
    expect(screen.getByRole("button", { name: "New" }).parentElement?.dataset.slot).toBe("page-actions");
  });

  it("places long descriptions below the title and actions without narrowing the text", () => {
    render(<PageHeader layout="description-below" title="Weather employee" description="Long responsibilities" meta="Ready reason" actions={<button>Collaborate</button>} />);
    const description = screen.getByText("Long responsibilities");
    expect(description.className).toContain("order-3");
    expect(description.className).toContain("w-full");
    expect(description.className).not.toContain("max-w-3xl");
    expect(screen.getByRole("button", { name: "Collaborate" }).parentElement?.className).toContain("order-2");
    expect(screen.getByText("Ready reason").className).toContain("order-4");
  });

  it("shows a back link instead of the breadcrumb", () => {
    render(<MemoryRouter><PageHeader breadcrumb="hidden" back={{ label: "Flows", to: "/flows" }} title="Edit" /></MemoryRouter>);
    expect(screen.getByRole("link", { name: "Flows" }).getAttribute("href")).toBe("/flows");
    expect(screen.queryByText("hidden")).toBeNull();
  });

  it("accepts actions as children for older callers", () => {
    render(<PageHeader title="Settings"><button type="button">Save</button></PageHeader>);
    expect(screen.getByRole("button", { name: "Save" }).parentElement?.dataset.slot).toBe("page-actions");
  });

  it("labels the search input", () => {
    render(<PageSearch label="Search flows" placeholder="Name" />);
    const input = screen.getByRole("textbox", { name: "Search flows" });
    expect(input).toBeTruthy();
    expect(input.className).toContain("pl-9");
    const wrapper = input.closest('[data-slot="page-search"]');
    expect(wrapper?.className).toContain("w-72");
    const icon = wrapper?.querySelector("svg");
    expect(icon?.classList.contains("z-10")).toBe(true);
    expect(icon?.getAttribute("aria-hidden")).toBe("true");
  });

  it("announces loading and empty states as status and errors as alert", () => {
    render(<><PageState kind="loading" title="Loading" /><PageState kind="empty" title="Nothing" description="Create one" /><PageState kind="error" title="Failed" /></>);
    expect(screen.getAllByRole("status").map((node) => node.textContent)).toEqual(["Loading", "NothingCreate one"]);
    expect(screen.getByRole("alert").textContent).toBe("Failed");
  });

  it("renders flat sections with a level-two title and labelled fields", () => {
    render(<PageSection title="Run" actions={<button type="button">Add</button>}><PageField label="Trigger" htmlFor="trigger"><input id="trigger" /></PageField></PageSection>);
    expect(screen.getByRole("heading", { level: 2, name: "Run" })).toBeTruthy();
    expect(screen.getByLabelText("Trigger").id).toBe("trigger");
    expect(screen.getByRole("heading", { level: 2 }).closest("section")?.className).not.toMatch(/rounded/);
  });

  it("gives plain and structured field values the shared body typography", () => {
    render(<>
      <PageField label="Name">Release checker</PageField>
      <PageField label="Instructions" alignTop><p>Check the rollback path.</p></PageField>
    </>);
    const plain = screen.getByText("Release checker");
    const structured = screen.getByText("Check the rollback path.").parentElement;
    for (const value of [plain, structured]) {
      expect(value?.dataset.slot).toBe("page-field-value");
      expect(value?.className).toContain("text-sm");
    }
  });
  it("uses spacing for plain readouts while keeping default separators", () => {
    render(<>
      <PageSection title="Plain" variant="plain"><PageField label="Responsibility" variant="plain">Coordinate employees</PageField></PageSection>
      <PageSection title="Separated"><PageField label="Version">1.0.0</PageField></PageSection>
    </>);
    const plainSection = screen.getByRole("heading", { name: "Plain" }).closest("section");
    const plainField = screen.getByText("Coordinate employees").closest('[data-slot="page-field"]');
    expect(plainSection?.className).not.toMatch(/border-t|pt-5/);
    expect(plainField?.className).not.toMatch(/border-b/);
    expect(plainField?.className).toContain("py-3");
    expect(screen.getByRole("heading", { name: "Separated" }).closest("section")?.className).toContain("border-t");
    expect(screen.getByText("1.0.0").closest('[data-slot="page-field"]')?.className).toContain("border-b");
  });

});


it("居中内容列使用可收缩单轨道，表格内在宽度不能撑破实际列", () => {
  const { container } = render(<PageColumn variant="settings"><div>wide content</div></PageColumn>);
  expect(container.querySelector('[data-slot="page-column"]')?.classList.contains("grid-cols-1")).toBe(true);
});
