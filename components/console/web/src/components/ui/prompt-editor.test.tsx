// @vitest-environment jsdom
import { createRef, useState } from "react";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { PromptEditor } from "./prompt-editor";
import { Dialog } from "./dialog";

afterEach(cleanup);

it("打开大弹窗直接编辑原草稿，关闭和 Escape 均不提交表单", async () => {
  const ref = createRef<HTMLTextAreaElement>();
  const submit = vi.fn(event => event.preventDefault());
  function Editor() {
    const [value, setValue] = useState("# 目标\n处理 {{主题}}\n".repeat(80));
    return <form onSubmit={submit}><label htmlFor="prompt">Prompt</label><PromptEditor id="prompt" ref={ref} value={value} onChange={event => setValue(event.target.value)} /><button type="submit">保存</button></form>;
  }
  render(<Editor />);
  const user = userEvent.setup();
  const input = screen.getByRole("textbox", { name: "Prompt" }) as HTMLTextAreaElement;
  const original = input.value;
  input.setSelectionRange(5, 12);
  const expand = screen.getByRole("button", { name: "展开编辑" });
  expect(expand.textContent).toBe("");
  expect(expand.getAttribute("aria-haspopup")).toBe("dialog");
  await user.click(expand);
  const dialog = screen.getByRole("dialog", { name: "编辑 Prompt" });
  const editor = within(dialog).getByRole("textbox", { name: "Prompt" }) as HTMLTextAreaElement;
  expect(ref.current).toBe(editor);
  expect(editor.value).toBe(original);
  expect([editor.selectionStart, editor.selectionEnd]).toEqual([5, 12]);
  expect(document.activeElement).toBe(editor);
  expect(dialog.className).toContain("w-[min(72rem,calc(100vw-3rem))]");
  expect(within(dialog).queryByRole("button", { name: /保存|采用/ })).toBeNull();
  fireEvent.change(editor, { target: { value: original + "保留 Markdown、代码和 {{参数}}" } });
  await user.click(within(dialog).getByRole("button", { name: "关闭编辑 Prompt" }));
  expect(input.value).toBe(original + "保留 Markdown、代码和 {{参数}}");
  expect(ref.current).toBe(input);
  await waitFor(() => expect(document.activeElement).toBe(expand));
  await user.keyboard("{Enter}");
  expect((screen.getByRole("textbox", { name: "Prompt" }) as HTMLTextAreaElement).value).toBe(input.value);
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(submit).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存" }));
  expect(submit).toHaveBeenCalledOnce();
});

it("只关闭嵌套编辑器，外部点击保留新草稿和父弹窗", async () => {
  function Editor() {
    const [value, setValue] = useState("abc");
    return <Dialog open title="父配置" onClose={vi.fn()}><PromptEditor aria-label="Prompt" value={value} onChange={event => setValue(event.target.value)} /></Dialog>;
  }
  render(<Editor />);
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "展开编辑" }));
  const dialog = screen.getByRole("dialog", { name: "编辑 Prompt" });
  await user.keyboard("新内容");
  await user.keyboard("{Escape}");
  expect(screen.getByRole("dialog", { name: "父配置" })).toBeTruthy();
  expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toContain("新内容");
  await user.click(screen.getByRole("button", { name: "展开编辑" }));
  expect(screen.getByRole("dialog", { name: "编辑 Prompt" })).not.toBe(dialog);
  const overlay = document.querySelectorAll('[data-slot="dialog-overlay"]')[1];
  await user.click(overlay);
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "编辑 Prompt" })).toBeNull());
  expect(screen.getByRole("dialog", { name: "父配置" })).toBeTruthy();
});

it("保留原生约束、只读语义及父 fieldset 的禁用状态", async () => {
  const field = (disabled = false, readOnly = false) => <fieldset disabled={disabled}><PromptEditor aria-label="Prompt" value="abc" maxLength={6} required readOnly={readOnly} onChange={vi.fn()} /></fieldset>;
  const view = render(field(true));
  expect(screen.getByRole("textbox").matches(":disabled")).toBe(true);
  expect(screen.getByRole("button").matches(":disabled")).toBe(true);
  view.rerender(field());
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "展开编辑" }));
  const editor = screen.getByRole("textbox") as HTMLTextAreaElement;
  expect(editor.maxLength).toBe(6);
  expect(editor.required).toBe(true);
  view.rerender(field(true));
  expect(editor.matches(":disabled")).toBe(true);
  await user.keyboard("{Escape}");
  view.rerender(field(false, true));
  await user.click(screen.getByRole("button", { name: "展开编辑" }));
  expect((screen.getByRole("textbox") as HTMLTextAreaElement).readOnly).toBe(true);
});
