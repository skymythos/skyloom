// @vitest-environment jsdom

import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SelectControl } from "./select";

afterEach(cleanup);

function renderSelect(onChange = vi.fn()) {
  render(
    <SelectControl
      ariaLabel="Repository"
      onChange={onChange}
      options={[
        { value: "fusion", label: "SkyMythos-ai/fusion-harness · Private" },
        { value: "disabled", label: "Archived repository", disabled: true },
      ]}
      placeholder="选择 Repository"
      value=""
    />,
  );
  return onChange;
}

describe("shadcn SelectControl", () => {
  it.each(["", "old"])("retains a newly controlled value before its option arrives, starting from %s", async initialValue => {
    const onChange = vi.fn();
    const old = { value: "old", label: "已有目标" }, added = { value: "new", label: "新建目标" };
    const options = initialValue ? [old] : [];
    const control = (value: string, candidates: typeof options) => <form><SelectControl ariaLabel="目标" value={value} options={candidates} placeholder="选择目标" onChange={onChange} /></form>;
    const { rerender } = render(control(initialValue, options));
    rerender(control("new", options));
    rerender(control("new", [...options, added]));
    await waitFor(() => expect(screen.getByRole("combobox", { name: "目标" }).textContent).toBe("新建目标"));
    expect(onChange).not.toHaveBeenCalled();
  });

  it("keeps disabled warning descriptions readable without adding them to the trigger", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<SelectControl ariaLabel="来源" value="ready" placeholder="选择来源" onChange={onChange} options={[
      { value: "ready", label: "可用来源", description: "补充说明" },
      { value: "disabled", label: "停用来源", description: "请联系管理员启用", descriptionTone: "destructive", disabled: true },
    ]} />);
    const trigger = screen.getByRole("combobox", { name: "来源" });
    expect(trigger.textContent).toBe("可用来源");
    await user.click(trigger);
    const disabled = screen.getByRole("option", { name: "停用来源" });
    const warning = document.getElementById(disabled.getAttribute("aria-describedby")!);
    expect(warning?.textContent).toBe("请联系管理员启用");
    expect(warning?.classList.contains("text-destructive")).toBe(true);
    expect(disabled.classList.contains("data-[disabled]:opacity-50")).toBe(false);
    const ready = screen.getByRole("option", { name: "可用来源" });
    expect(document.getElementById(ready.getAttribute("aria-describedby")!)?.classList.contains("text-muted-foreground")).toBe(true);
    expect(disabled.getAttribute("aria-disabled")).toBe("true");
    await user.click(disabled);
    expect(onChange).not.toHaveBeenCalled();
    await user.keyboard("{Escape}");
    expect(document.activeElement).toBe(trigger);
    expect(trigger.textContent).toBe("可用来源");
  });

  it("shows the selected icon in the trigger and option without changing its accessible label", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<SelectControl ariaLabel="模型" value="claude" placeholder="选择模型" onChange={onChange} options={[
      { value: "claude", label: "Claude", icon: <span data-testid="claude-icon">C</span> },
      { value: "gpt", label: "GPT", icon: <span data-testid="gpt-icon">G</span> },
    ]} />);

    const trigger = screen.getByRole("combobox", { name: "模型" });
    expect(trigger.querySelector('[aria-hidden="true"] [data-testid="claude-icon"]')).toBeTruthy();
    await user.click(trigger);
    expect(screen.getByRole("option", { name: "Claude" }).querySelector('[aria-hidden="true"] [data-testid="claude-icon"]')).toBeTruthy();
    await user.keyboard("g");
    expect(document.activeElement).toBe(screen.getByRole("option", { name: "GPT" }));
    await user.keyboard("{Enter}");
    expect(onChange).toHaveBeenCalledExactlyOnceWith("gpt");
  });

  it("uses a Radix-rendered listbox instead of a native select", async () => {
    const user = userEvent.setup();
    renderSelect();

    expect(document.querySelector("select")).toBeNull();
    expect(screen.getByRole("combobox", { name: "Repository" }).getAttribute("data-slot")).toBe("select-trigger");
    await user.click(screen.getByRole("combobox", { name: "Repository" }));
    const content = screen.getByRole("listbox").closest('[data-slot="select-content"]');
    expect(content).toBeTruthy();
    expect(content?.classList.contains("z-[120]")).toBe(true);
    expect(screen.getByRole("option", { name: "Archived repository" }).getAttribute("aria-disabled")).toBe("true");
  });

  it("selects the active option with the keyboard and returns focus to the trigger", async () => {
    const user = userEvent.setup();
    const onChange = renderSelect();
    const trigger = screen.getByRole("combobox", { name: "Repository" });

    await user.click(trigger);
    await user.keyboard("{Enter}");

    expect(onChange).toHaveBeenCalledWith("fusion");
    expect(document.activeElement).toBe(trigger);
  });

  it("shows an option description on a second line and keeps it out of the trigger", async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<SelectControl ariaLabel="环境" onChange={onChange} placeholder="选择环境" value=""
      options={[{ value: "prod", label: "生产", description: "缺少 TOKEN" }, { value: "dev", label: "开发" }]} />);
    await user.click(screen.getByRole("combobox", { name: "环境" }));
    const prod = screen.getByRole("option", { name: "生产" });
    expect(document.getElementById(prod.getAttribute("aria-describedby")!)?.textContent).toBe("缺少 TOKEN");
    expect(screen.getByRole("option", { name: "开发" }).hasAttribute("aria-describedby")).toBe(false);
    await user.click(prod);
    expect(onChange).toHaveBeenCalledWith("prod");
  });

  it("supports intrinsic width and explicit allowTruncate opt-in on SelectControl", () => {
    render(
      <>
        <SelectControl ariaLabel="每页条数" width="auto" placeholder="请选择" value="10" onChange={vi.fn()} options={[{ value: "10", label: "10 条 / 页" }]} />
        <SelectControl ariaLabel="分类" width="auto" allowTruncate triggerClassName="min-w-32 max-w-56" placeholder="全部" value="all" onChange={vi.fn()} options={[{ value: "all", label: "全部分类" }]} />
      </>,
    );
    const perPage = screen.getByRole("combobox", { name: "每页条数" });
    expect(perPage.className).toContain("w-auto");
    expect(perPage.className).toContain("shrink-0");
    expect(perPage.hasAttribute("data-allow-truncate")).toBe(false);

    const category = screen.getByRole("combobox", { name: "分类" });
    expect(category.className).toContain("w-auto");
    expect(category.className).toContain("max-w-56");
    expect(category.hasAttribute("data-allow-truncate")).toBe(true);
  });
});
