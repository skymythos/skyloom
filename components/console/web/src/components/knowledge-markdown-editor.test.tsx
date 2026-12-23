// @vitest-environment jsdom
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { KnowledgeMarkdownEditor } from "./knowledge-markdown-editor";

vi.mock("@monaco-editor/react", () => ({
  default: ({ value }: { value: string }) => <textarea aria-label="Monaco" value={value} readOnly />,
  loader: { config: vi.fn() },
}));
afterEach(cleanup);

it("知识文档仍默认分栏，并支持切换到单一源码或预览", async () => {
  render(<KnowledgeMarkdownEditor value="知识正文" onChange={() => {}} onSave={() => {}} />);
  const tabs = screen.getByRole("tablist", { name: "Markdown 显示方式" });
  expect(within(tabs).getAllByRole("tab")).toHaveLength(3);
  expect(within(tabs).getByRole("tab", { name: "分栏" }).getAttribute("aria-selected")).toBe("true");
  const editor = screen.getByRole("textbox", { name: "Monaco" });
  expect(screen.getByRole("region", { name: "Markdown 源码区域" })).toBeTruthy();
  expect(screen.getByRole("region", { name: "Markdown 实时预览" })).toBeTruthy();
  await userEvent.click(within(tabs).getByRole("tab", { name: "预览" }));
  expect(editor.closest("section")?.classList.contains("hidden")).toBe(true);
  await userEvent.click(within(tabs).getByRole("tab", { name: "编辑" }));
  expect(screen.getByRole("textbox", { name: "Monaco" })).toBe(editor);
});
