// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";

const captured = vi.hoisted(() => ({ editor: [] as Array<Record<string, unknown>> }));
vi.mock("@monaco-editor/react", () => ({
  default: (props: Record<string, unknown>) => { captured.editor.push(props); return <div data-testid="editor" />; },
  loader: { config: vi.fn() },
}));

import { MonacoFileViewer } from "./monaco-file-viewer";

afterEach(() => { cleanup(); captured.editor.length = 0; });

it("keeps existing file viewers read-only and unwrapped by default", () => {
  render(<MonacoFileViewer path="notes.md" language="markdown" value={"# 原文\n"} theme="light" />);
  expect(screen.getByTestId("editor")).toBeTruthy();
  expect(captured.editor.at(-1)).toMatchObject({ value: "# 原文\n", path: "stage-file://notes.md", options: { ariaLabel: "notes.md 只读文件内容", wordWrap: "off", readOnly: true, domReadOnly: true } });
});

it("lets source inspectors wrap content and name the editor without enabling writes", () => {
  render(<MonacoFileViewer path="run/result.json" language="json" value={'{\n "ready": false\n}'} theme="dark" ariaLabel="运行结果原文" wordWrap="on" />);
  expect(captured.editor.at(-1)).toMatchObject({ language: "json", theme: "vs-dark", options: { ariaLabel: "运行结果原文", wordWrap: "on", readOnly: true, domReadOnly: true } });
});

it("preserves the existing editable file contract", () => {
  const changed = vi.fn();
  render(<MonacoFileViewer path="script.ts" language="typescript" value="before" theme="light" onChange={changed} />);
  const props = captured.editor.at(-1)!;
  expect(props.options).toMatchObject({ readOnly: false, domReadOnly: false, wordWrap: "off", automaticLayout: true });
  const layout = vi.fn();
  (props.onMount as (instance: { layout: () => void }) => void)({ layout });
  expect(layout).toHaveBeenCalled();
  (props.onChange as (value: string) => void)("after");
  expect(changed).toHaveBeenCalledWith("after");
});
