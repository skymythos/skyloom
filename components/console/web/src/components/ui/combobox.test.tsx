// @vitest-environment jsdom

import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Dialog } from "./dialog";
import { ComboboxControl } from "./combobox";

afterEach(cleanup);

describe("shadcn ComboboxControl", () => {
  const options = [
    { value: "https://github.com/SkyMythos-ai/fusion-harness.git", label: "SkyMythos-ai/fusion-harness · Private" },
    { value: "https://github.com/TideMind/platform.git", label: "TideMind/platform · Private" },
    { value: "https://github.com/polarismesh/polaris.git", label: "polarismesh/polaris" },
  ];

  it("shows a decorative icon for the selected value and option while searching by label", async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<ComboboxControl ariaLabel="模型" value="claude" placeholder="选择模型" searchPlaceholder="搜索模型" emptyText="无结果" options={[
      { value: "claude", label: "Claude", icon: <span data-testid="claude-icon">C</span> },
      { value: "gpt", label: "GPT", icon: <span data-testid="gpt-icon">G</span> },
    ]} onChange={onChange} />);

    const trigger = screen.getByRole("combobox", { name: "模型" });
    expect(trigger.querySelector('[aria-hidden="true"] [data-testid="claude-icon"]')).toBeTruthy();
    await user.click(trigger);
    expect(screen.getByRole("option", { name: "Claude" }).querySelector('[aria-hidden="true"] [data-testid="claude-icon"]')).toBeTruthy();
    await user.keyboard("gpt");
    expect(screen.queryByRole("option", { name: "Claude" })).toBeNull();
    expect(screen.getByRole("option", { name: "GPT" }).querySelector('[aria-hidden="true"] [data-testid="gpt-icon"]')).toBeTruthy();
    await user.keyboard("{Enter}");
    expect(onChange).toHaveBeenCalledExactlyOnceWith("gpt");
  });

  it("supports controlled opening and keyboard selection", async () => {
    const onChange = vi.fn();
    function Controlled() { const [open, setOpen] = useState(true); const [search, setSearch] = useState("polar"); return <ComboboxControl ariaLabel="Controlled" value="" placeholder="选择" searchPlaceholder="搜索" emptyText="无结果" options={options} open={open} onOpenChange={setOpen} searchValue={search} onSearchChange={setSearch} onChange={onChange} />; }
    const user = userEvent.setup(); render(<Controlled />);
    expect(screen.getByRole("option", { name: "polarismesh/polaris" })).toBeTruthy();
    await user.keyboard("{Enter}");
    expect(onChange).toHaveBeenCalledWith("https://github.com/polarismesh/polaris.git");
    expect(screen.getByRole("combobox", {name:"Controlled"}).getAttribute("aria-expanded")).toBe("false");
  });

  it("keeps the search and filtered options when a controlled close is rejected", async () => {
    const onChange = vi.fn();
    const onOpenChange = vi.fn();
    const onSearchChange = vi.fn();
    function Controlled() {
      const [search, setSearch] = useState("");
      return <ComboboxControl ariaLabel="Repository" value="" placeholder="选择 Repository" searchPlaceholder="搜索 Repository" emptyText="没有匹配" options={options} open onOpenChange={onOpenChange} searchValue={search} onSearchChange={(value) => { setSearch(value); onSearchChange(value); }} onChange={onChange} />;
    }
    const user = userEvent.setup();
    render(<Controlled />);
    await user.keyboard("polar");
    onSearchChange.mockClear();

    await user.keyboard("{Escape}");

    expect(onOpenChange).toHaveBeenCalledExactlyOnceWith(false);
    expect(onSearchChange).not.toHaveBeenCalled();
    expect((screen.getByRole("combobox", { name: "搜索Repository" }) as HTMLInputElement).value).toBe("polar");
    expect(screen.getAllByRole("option")).toHaveLength(1);
    await user.click(screen.getByRole("option", { name: "polarismesh/polaris" }));
    expect(onChange).toHaveBeenCalledExactlyOnceWith(options[2].value);
    expect(onOpenChange).toHaveBeenCalledTimes(2);
    expect(onSearchChange).not.toHaveBeenCalled();
    expect(screen.getAllByRole("option")).toHaveLength(1);
  });

  it("clears search once after an accepted controlled close and restores trigger focus", async () => {
    const onOpenChange = vi.fn();
    const onSearchChange = vi.fn();
    function Controlled() {
      const [open, setOpen] = useState(true);
      const [search, setSearch] = useState("");
      return <ComboboxControl ariaLabel="Repository" value="" placeholder="选择 Repository" searchPlaceholder="搜索 Repository" emptyText="没有匹配" options={options} open={open} onOpenChange={(value) => { setOpen(value); onOpenChange(value); }} searchValue={search} onSearchChange={(value) => { setSearch(value); onSearchChange(value); }} onChange={vi.fn()} />;
    }
    const user = userEvent.setup();
    render(<Controlled />);
    await user.keyboard("polar");
    onSearchChange.mockClear();
    const trigger = screen.getByRole("combobox", { name: "Repository", hidden: true });

    await user.keyboard("{Escape}");

    expect(onOpenChange).toHaveBeenCalledExactlyOnceWith(false);
    expect(onSearchChange).toHaveBeenCalledExactlyOnceWith("");
    await waitFor(() => expect(document.activeElement).toBe(trigger));
    await user.click(trigger);
    expect((screen.getByRole("combobox", { name: "搜索Repository" }) as HTMLInputElement).value).toBe("");
    expect(screen.getAllByRole("option")).toHaveLength(options.length);
    expect(onSearchChange).toHaveBeenCalledTimes(1);
  });

  it("clears search once when a controlled combobox is closed externally", async () => {
    const onOpenChange = vi.fn();
    const onSearchChange = vi.fn();
    function Controlled({ open }: { open: boolean }) {
      const [search, setSearch] = useState("");
      return <ComboboxControl ariaLabel="Repository" value="" placeholder="选择 Repository" searchPlaceholder="搜索 Repository" emptyText="没有匹配" options={options} open={open} onOpenChange={onOpenChange} searchValue={search} onSearchChange={(value) => { setSearch(value); onSearchChange(value); }} onChange={vi.fn()} />;
    }
    const user = userEvent.setup();
    const { rerender } = render(<Controlled open />);
    await user.keyboard("polar");
    onSearchChange.mockClear();
    const trigger = screen.getByRole("combobox", { name: "Repository", hidden: true });

    rerender(<Controlled open={false} />);

    expect(onOpenChange).not.toHaveBeenCalled();
    expect(onSearchChange).toHaveBeenCalledExactlyOnceWith("");
    await waitFor(() => expect(document.activeElement).toBe(trigger));
    rerender(<Controlled open={false} />);
    rerender(<Controlled open />);
    expect((screen.getByRole("combobox", { name: "搜索Repository" }) as HTMLInputElement).value).toBe("");
    expect(screen.getAllByRole("option")).toHaveLength(options.length);
    expect(onSearchChange).toHaveBeenCalledTimes(1);
  });

  it("filters a long resource list and returns the selected value", async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<ComboboxControl ariaLabel="Repository" value="" placeholder="选择 Repository" searchPlaceholder="搜索 Repository" emptyText="没有匹配的 Repository" options={options} onChange={onChange} />);

    const trigger = screen.getByRole("combobox", { name: "Repository" });
    await user.click(trigger);
    expect(document.querySelector('[data-slot="combobox-content"]')?.classList.contains("z-[120]")).toBe(true);
    const search = screen.getByRole("combobox", { name: "搜索Repository" });
    expect(document.activeElement).toBe(search);
    await user.keyboard("polar");

    expect(screen.queryByText("SkyMythos-ai/fusion-harness · Private")).toBeNull();
    expect(screen.queryByText("TideMind/platform · Private")).toBeNull();
    await user.click(screen.getByText("polarismesh/polaris"));
    expect(onChange).toHaveBeenCalledWith("https://github.com/polarismesh/polaris.git");
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(trigger);
  });

  it("keeps its action visible outside the list when search has no matches", async () => {
    const user = userEvent.setup();
    render(<ComboboxControl ariaLabel="Repository" value="" placeholder="选择 Repository" searchPlaceholder="搜索 Repository" emptyText="没有匹配的 Repository" options={options} onChange={vi.fn()} action={{ label: "添加仓库", onSelect: vi.fn() }} />);

    await user.click(screen.getByRole("combobox", { name: "Repository" }));
    await user.type(screen.getByRole("combobox", { name: "搜索Repository" }), "missing");

    const action = screen.getByRole("button", { name: "添加仓库" });
    const list = screen.getByRole("listbox");
    expect(screen.getByText("没有匹配的 Repository")).toBeTruthy();
    expect(action).toBeTruthy();
    expect(list.contains(action)).toBe(false);
  });

  it("closes on action without changing the value or calling onChange", async () => {
    const onChange = vi.fn();
    const onSelect = vi.fn();
    const user = userEvent.setup();
    render(<ComboboxControl ariaLabel="Repository" value={options[0].value} placeholder="选择 Repository" searchPlaceholder="搜索 Repository" emptyText="没有匹配的 Repository" options={options} onChange={onChange} action={{ label: "添加仓库", onSelect }} />);

    const trigger = screen.getByRole("combobox", { name: "Repository" });
    await user.click(trigger);
    await user.click(screen.getByRole("button", { name: "添加仓库" }));

    expect(trigger.textContent).toContain(options[0].label);
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(onChange).not.toHaveBeenCalled();
    expect(onSelect).toHaveBeenCalledTimes(1);
  });

  it.each([
    { comboboxDisabled: false, actionDisabled: true },
    { comboboxDisabled: true, actionDisabled: false },
  ])("disables the action when the combobox or action is disabled", async ({ comboboxDisabled, actionDisabled }) => {
    const onSelect = vi.fn();
    const user = userEvent.setup();
    function Controlled() {
      const [open, setOpen] = useState(true);
      return <ComboboxControl ariaLabel="Repository" value="" placeholder="选择 Repository" searchPlaceholder="搜索 Repository" emptyText="没有匹配的 Repository" options={options} disabled={comboboxDisabled} onChange={vi.fn()} open={open} onOpenChange={setOpen} action={{ label: "添加仓库", onSelect, disabled: actionDisabled }} />;
    }
    render(<Controlled />);

    const action = screen.getByRole("button", { name: "添加仓库" });
    expect(action.hasAttribute("disabled")).toBe(true);
    await user.click(action);
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("supports tabbing from search to action and activating it with Enter", async () => {
    const onChange = vi.fn();
    const onSelect = vi.fn();
    const user = userEvent.setup();
    render(<ComboboxControl ariaLabel="Repository" value="" placeholder="选择 Repository" searchPlaceholder="搜索 Repository" emptyText="没有匹配的 Repository" options={options} onChange={onChange} action={{ label: "添加仓库", onSelect }} />);

    const trigger = screen.getByRole("combobox", { name: "Repository" });
    await user.click(trigger);
    const search = screen.getByRole("combobox", { name: "搜索Repository" });
    expect(document.activeElement).toBe(search);
    await user.keyboard("{Tab}");

    const action = screen.getByRole("button", { name: "添加仓库" });
    expect(document.activeElement).toBe(action);
    await user.keyboard("{Enter}");

    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onChange).not.toHaveBeenCalled();
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
  });

  it("focuses search when opened inside a dialog and returns focus on Escape", async () => {
    const user = userEvent.setup();
    render(<Dialog open title="克隆仓库" onClose={vi.fn()}><ComboboxControl ariaLabel="Repository" value="" placeholder="选择 Repository" searchPlaceholder="搜索 Repository" emptyText="没有匹配" options={options} onChange={vi.fn()} action={{ label: "添加仓库", onSelect: vi.fn() }} /></Dialog>);
    const trigger = screen.getByRole("combobox", { name: "Repository" });
    await user.click(trigger);
    expect(document.activeElement).toBe(screen.getByRole("combobox", { name: "搜索Repository" }));
    await user.keyboard("polar");
    expect(screen.queryByText("SkyMythos-ai/fusion-harness · Private")).toBeNull();
    await user.keyboard("{Escape}");
    expect(document.activeElement).toBe(trigger);
    expect(screen.getByRole("dialog", { name: "克隆仓库" })).toBeTruthy();
  });

  it("supports keyboard selection and an explicit empty state", async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<ComboboxControl ariaLabel="Base branch" value="" placeholder="选择 Base branch" searchPlaceholder="搜索 Branch" emptyText="没有匹配的 Branch" options={options.map((option, index) => ({ value: index ? "develop" : "main", label: index ? "develop" : "main · Protected" }))} onChange={onChange} />);

    await user.click(screen.getByRole("combobox", { name: "Base branch" }));
    await user.type(screen.getByRole("combobox", { name: "搜索Base branch" }), "missing");
    expect(screen.getByText("没有匹配的 Branch")).toBeTruthy();
    await user.clear(screen.getByRole("combobox", { name: "搜索Base branch" }));
    await user.keyboard("{ArrowDown}{Enter}");
    expect(onChange).toHaveBeenCalled();
  });
});
