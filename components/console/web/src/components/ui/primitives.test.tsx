// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ArrowRight } from "lucide-react";
import { createRef } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Switch } from "./switch";
import { Badge } from "./badge";
import { Button } from "./button";
import { Checkbox } from "./checkbox";
import { Dialog } from "./dialog";
import { Disclosure, DisclosureRoot, DisclosureTrigger, DisclosureContent } from "./disclosure";
import { FileUpload } from "./file-upload";
import { Input } from "./input";
import { Textarea } from "./textarea";
import { ComboboxControl } from "./combobox";
import { SelectControl } from "./select";

afterEach(cleanup);

describe("Tailwind shared primitives", () => {
  it("Button asChild 保留链接语义并由共享组件持有样式", async () => {
    const user = userEvent.setup();
    render(<><Button asChild size="sm"><a href="#session">开始会话</a></Button><Button disabled>不可用</Button></>);
    const link = screen.getByRole("link", { name: "开始会话" });
    expect(link.getAttribute("data-slot")).toBe("button");
    expect(link.getAttribute("href")).toBe("#session");
    expect(link.querySelector("button")).toBeNull();
    expect(screen.queryByRole("button", { name: "开始会话" })).toBeNull();
    await user.tab();
    expect(document.activeElement).toBe(link);
    const disabledBtn = screen.getByRole("button", { name: "不可用" });
    expect(disabledBtn.hasAttribute("disabled")).toBe(true);
    expect(disabledBtn.className).toContain("t-is-disabled");
    expect(disabledBtn.className).toContain("[&.t-is-disabled]:bg-muted");
    expect(disabledBtn.className).toContain("[&.t-is-disabled]:text-muted-foreground");
    expect(disabledBtn.className).toContain("disabled:[&.t-is-disabled]:opacity-100");
  });

  it("Button 的 inline 尺寸去掉按钮高度和内边距，用于文字中的链接", () => {
    render(<><Button variant="link" size="inline">重试</Button><Button variant="link">普通</Button></>);
    const inline = screen.getByRole("button", { name: "重试" });
    expect(inline.getAttribute("data-size")).toBe("inline");
    expect(inline.className.split(" ")).toEqual(expect.arrayContaining(["h-auto", "min-h-0", "p-0"]));
    expect(inline.className).not.toMatch(/\bh-9\b|\bmin-h-9\b/);
    // 默认尺寸沿用 TDesign 的 36px 控件高度（t-size-m → --td-comp-size-m），不使用行内链接的 h-auto。
    expect(inline.className).not.toContain("t-size-m");
    const ordinary = screen.getByRole("button", { name: "普通" });
    expect(ordinary.className).toContain("t-size-m");
    expect(ordinary.className).not.toMatch(/\bh-auto\b/);
  });

  it("Button 为未指定尺寸的直接 Lucide 图标提供主题尺寸，保留显式尺寸和其他 SVG", () => {
    render(<Button asChild><a href="#definition">查看定义
      <ArrowRight data-testid="default-icon" />
      <ArrowRight className="size-5" />
      <ArrowRight className="h-5 w-5" />
      <svg aria-label="自定义头像" />
      <span><ArrowRight /></span>
    </a></Button>);
    const link = screen.getByRole("link", { name: /查看定义/ });
    const sizing = link.className.split(" ").find(token => token.startsWith("[&>") && token.endsWith("]:size-4"));
    expect(sizing).toBeDefined();
    // 验证选择器实际命中对象，防止把 arrow-right 名称中的 w- 当成显式宽度。
    const selector = `:scope${sizing!.slice(2, sizing!.lastIndexOf("]:")).replaceAll("_", " ")}`;
    expect(Array.from(link.querySelectorAll(selector))).toEqual([screen.getByTestId("default-icon")]);
  });

  it("Switch 提供官方尺寸合同，受控状态等待业务更新，禁用后不触发", async () => {
    const user = userEvent.setup();
    const onCheckedChange = vi.fn();
    const ref = createRef<HTMLButtonElement>();
    const { rerender } = render(<Switch ref={ref} aria-label="暴露连接器" checked={false} onCheckedChange={onCheckedChange} />);
    const control = screen.getByRole("switch", { name: "暴露连接器" });
    expect(control.className).toContain("data-[state=checked]:bg-console-action-fill");
    expect(control.getAttribute("data-size")).toBe("default");
    ref.current?.focus();
    await user.keyboard(" ");
    expect(onCheckedChange).toHaveBeenCalledWith(true);
    expect(control.getAttribute("aria-checked")).toBe("false");
    rerender(<Switch aria-label="暴露连接器" checked size="sm" onCheckedChange={onCheckedChange} disabled />);
    expect(control.getAttribute("aria-checked")).toBe("true");
    expect(control.getAttribute("data-size")).toBe("sm");
    await user.click(control);
    expect(onCheckedChange).toHaveBeenCalledTimes(1);
  });

  it("forwards refs to the native Button and Textarea controls", () => {
    const buttonRef = createRef<HTMLButtonElement>();
    const textareaRef = createRef<HTMLTextAreaElement>();
    const inputRef = createRef<HTMLInputElement>();
    render(<><Button ref={buttonRef}>保存</Button><Textarea ref={textareaRef} aria-label="说明" /><Input ref={inputRef} aria-label="搜索" /></>);

    expect(buttonRef.current?.tagName).toBe("BUTTON");
    expect(textareaRef.current?.tagName).toBe("TEXTAREA");
    inputRef.current?.focus();
    expect(document.activeElement).toBe(screen.getByLabelText("搜索"));
  });

  it("renders controls with Tailwind classes and stable data slots instead of legacy visual classes", () => {
    render(<><Button>保存</Button><Button variant="secondary">取消</Button><Input aria-label="名称" /><Textarea aria-label="说明" /><Checkbox aria-label="启用" /><FileUpload ariaLabel="上传 Markdown" title="选择文件" onFiles={() => undefined} /><Badge>Ready</Badge></>);

    expect(screen.getByRole("button", { name: "保存" }).getAttribute("data-slot")).toBe("button");
    expect(screen.getByLabelText("名称").getAttribute("data-slot")).toBe("input");
    expect(screen.getByLabelText("说明").getAttribute("data-slot")).toBe("textarea");
    expect(screen.getByLabelText("启用").getAttribute("data-slot")).toBe("checkbox");
    expect(screen.getByLabelText("上传 Markdown").closest('[data-slot="file-upload"]')).toBeTruthy();
    expect(screen.getByText("Ready").getAttribute("data-slot")).toBe("badge");
    expect(screen.getByRole("button", { name: "保存" }).className).not.toMatch(/shadcn-|primary-button/);
    // 控件视觉改由 TDesign 1.18.5 类名配方承担（主题/变体由 TDesign 主题 token 驱动）。
    const primary = screen.getByRole("button", { name: "保存" });
    expect(primary.className.split(" ")).toEqual(expect.arrayContaining(["t-button", "t-button--theme-primary", "t-button--variant-base"]));
    expect(screen.getByRole("button", { name: "取消" }).className).toContain("t-button--variant-outline");
    expect(screen.getByLabelText("名称").className).toContain("t-input");
    expect(screen.getByLabelText("说明").className).toContain("t-textarea__inner");
  });

  it("Input/Textarea 保留原生受控事件、键盘事件与表单属性合同", () => {
    const inputChanges: Array<{ value: string; name: string }> = [];
    const textareaChanges: string[] = [];
    const textareaKeys: string[] = [];
    render(
      <form>
        <label htmlFor="account-name">账号</label>
        <Input id="account-name" name="account" aria-describedby="account-help" maxLength={12} inputMode="email" placeholder="账号占位" value="" onChange={(event) => inputChanges.push({ value: event.target.value, name: event.target.name })} />
        <span id="account-help">用于登录</span>
        <Input aria-label="只读字段" readOnly value="locked" onChange={() => undefined} />
        <Input aria-label="禁用字段" disabled value="" onChange={() => undefined} />
        <Textarea aria-label="备注" name="note" maxLength={40} rows={2} value="" onChange={(event) => textareaChanges.push(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") textareaKeys.push(event.currentTarget.form ? "in-form" : "detached"); }} />
      </form>,
    );

    // id 落在真实 input 上，label 关联与 aria 描述仍指向控件本身。
    const account = screen.getByLabelText("账号");
    expect(account.tagName).toBe("INPUT");
    expect(account.getAttribute("aria-describedby")).toBe("account-help");
    expect((account as HTMLInputElement).maxLength).toBe(12);
    expect((account as HTMLInputElement).inputMode).toBe("email");
    expect(account.getAttribute("placeholder")).toBe("账号占位");

    fireEvent.change(account, { target: { value: "alice" } });
    expect(inputChanges).toEqual([{ value: "alice", name: "account" }]);

    const readOnly = screen.getByLabelText("只读字段");
    expect((readOnly as HTMLInputElement).readOnly).toBe(true);
    expect(screen.getByLabelText("禁用字段").hasAttribute("disabled")).toBe(true);

    const note = screen.getByLabelText("备注");
    expect(note.tagName).toBe("TEXTAREA");
    expect(note.className.split(" ")).toEqual(expect.arrayContaining(["t-textarea__inner", "h-auto", "min-h-22"]));
    fireEvent.change(note, { target: { value: "第一行" } });
    expect(textareaChanges).toEqual(["第一行"]);
    fireEvent.keyDown(note, { key: "Enter" });
    expect(textareaKeys).toEqual(["in-form"]);
    expect(note.getAttribute("rows")).toBe("2");
  });

  it("preserves dialog focus and Escape-close behavior while owning its layout utilities", async () => {
    const onClose = vi.fn();
    const onAncestorEscape = vi.fn();
    document.addEventListener("keydown", onAncestorEscape);
    render(<Dialog footer={<Button>保存</Button>} onClose={onClose} open title="编辑资源"><Input aria-label="资源名称" /></Dialog>);

    const dialog = screen.getByRole("dialog", { name: "编辑资源" });
    expect(dialog.getAttribute("data-slot")).toBe("dialog-content");
    expect(dialog.className).toContain("rounded-2xl");
    expect(dialog.className).toContain("flex-col");
    expect(dialog.querySelector('[data-slot="dialog-header"]')?.className).toContain("shrink-0");
    expect(dialog.querySelector('[data-slot="dialog-body"]')?.className).toContain("flex-1");
    expect(dialog.querySelector('[data-slot="dialog-footer"]')?.className).toContain("shrink-0");
    expect(document.querySelector('[data-slot="dialog-overlay"]')?.className).toContain("z-[110]");
    await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText("资源名称")));
    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onAncestorEscape).not.toHaveBeenCalled();
    document.removeEventListener("keydown", onAncestorEscape);
  });

  it("skips hidden uploads and disabled fields when choosing dialog initial focus", async () => {
    render(<Dialog onClose={() => undefined} open title="编辑工作区"><input type="file" hidden /><Input aria-label="不可编辑名称" disabled /><Input aria-label="可编辑名称" /></Dialog>);
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "可编辑名称" })));
  });

  it("默认把初始焦点放到第一个选择器触发器，而不是关闭按钮", async () => {
    const options = [{ value: "main", label: "main" }];
    render(<Dialog onClose={() => undefined} open title="选择 Branch"><p>先选分支</p><SelectControl ariaLabel="Branch" onChange={() => undefined} options={options} placeholder="选择 Branch" value="" /></Dialog>);
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("combobox", { name: "Branch" })));
  });

  it("removes horizontal header/footer dividers on Dialog, focuses safe cancel in danger dialogs, and keeps p-0 body override", async () => {
    const view = render(
      <Dialog
        footer={<><Button data-dialog-cancel="" variant="outline">取消</Button><Button variant="destructive">确认删除</Button></>}
        onClose={() => undefined}
        open
        title="删除资源"
        tone="danger"
      >
        <p>删除后无法恢复</p>
      </Dialog>,
    );
    const header = document.querySelector('[data-slot="dialog-header"]');
    const body = document.querySelector('[data-slot="dialog-body"]');
    const footer = document.querySelector('[data-slot="dialog-footer"]');
    expect(header?.className).not.toContain("border-b");
    expect(footer?.className).not.toContain("border-t");
    expect(header?.className).toContain("px-6");
    expect(body?.className).toContain("px-6");
    expect(footer?.className).toContain("px-6");
    expect(header?.className).not.toContain("px-8");
    expect(body?.className).not.toContain("px-8");
    expect(footer?.className).not.toContain("px-8");
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "取消" })));

    view.rerender(
      <Dialog bodyClassName="p-0" onClose={() => undefined} open title="全出血弹窗">
        <div>content</div>
      </Dialog>,
    );
    expect(document.querySelector('[data-slot="dialog-body"]')?.className.split(" ")).toContain("p-0");
  });

  it("raises a nested Dialog and only its portal descendants above an active Drawer", async () => {
    const user = userEvent.setup();
    const options = [{ value: "main", label: "main" }];
    render(
      <Dialog layer="nested" onClose={() => undefined} open title="克隆仓库">
        <SelectControl ariaLabel="Branch" onChange={() => undefined} options={options} placeholder="选择 Branch" value="" />
        <ComboboxControl ariaLabel="Repository" onChange={() => undefined} options={options} placeholder="选择 Repository" searchPlaceholder="搜索仓库" emptyText="没有匹配的仓库" value="" />
      </Dialog>,
    );

    expect(document.querySelector('[data-slot="dialog-overlay"]')?.classList.contains("z-[129]")).toBe(true);
    expect(document.querySelector('[data-slot="dialog-positioner"]')?.classList.contains("z-[130]")).toBe(true);

    await user.click(screen.getByRole("combobox", { name: "Branch" }));
    expect(screen.getByRole("listbox").closest('[data-slot="select-content"]')?.classList.contains("z-[140]")).toBe(true);

    await user.keyboard("{Escape}");
    await user.click(screen.getByRole("combobox", { name: "Repository" }));
    expect(document.querySelector('[data-slot="combobox-content"]')?.classList.contains("z-[140]")).toBe(true);
  });

  it("keeps Disclosure semantic and expandable without stylesheet selectors", () => {
    render(<Disclosure title="高级选项" meta="1 项"><p>内容</p></Disclosure>);

    const disclosure = screen.getByText("高级选项").closest('[data-slot="disclosure"]');
    expect(disclosure?.getAttribute("data-slot")).toBe("disclosure");
    expect(disclosure?.className).not.toContain("shadcn-disclosure");
    const trigger = screen.getByRole("button", { name: /高级选项/ });
    fireEvent.click(trigger);
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
  });

  it("组合式 Disclosure 保持受控展开、键盘触发和触发器焦点", async () => {
    const user = userEvent.setup();
    const onOpenChange = vi.fn();
    const view = (open: boolean) => <DisclosureRoot open={open} onOpenChange={onOpenChange}>
      <DisclosureTrigger asChild><Button aria-label="编辑模型">编辑</Button></DisclosureTrigger>
      <DisclosureContent><Input aria-label="协议配置" /></DisclosureContent>
    </DisclosureRoot>;
    const { rerender } = render(view(false));
    const trigger = screen.getByRole("button", { name: "编辑模型" });
    trigger.focus();
    await user.keyboard("{Enter}");
    expect(onOpenChange).toHaveBeenLastCalledWith(true);
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    rerender(view(true));
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByLabelText("协议配置")).toBeTruthy();
    await user.keyboard(" ");
    expect(onOpenChange).toHaveBeenLastCalledWith(false);
    rerender(view(false));
    expect(screen.queryByLabelText("协议配置")).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });

  it("supports an independently collapsible default-open Disclosure", () => {
    render(<Disclosure defaultOpen title="常用详情"><p>内容</p></Disclosure>);

    const trigger = screen.getByRole("button", { name: /常用详情/ });
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    fireEvent.click(trigger);
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
  });
});
