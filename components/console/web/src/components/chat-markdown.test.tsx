// @vitest-environment jsdom
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ChatMarkdown } from "./chat-markdown";
import { ChatFileNavigation, ChatImagePreview } from "./chat-file-navigation";
import { clearSessionImagePreviewCache } from "../lib/session-image-preview";
import { LocalizedError } from "../lib/i18n-errors";

afterEach(() => { cleanup(); clearSessionImagePreviewCache(); vi.restoreAllMocks(); });
const fence = (language: string, text: string) => `\`\`\`${language}\n${text}\n\`\`\``;

describe("聊天文件引用", () => {
  it("行内代码、正文路径与具名文件链接使用同一个预览入口，键盘可打开", async () => {
    const user = userEvent.setup();
    const open = vi.fn().mockResolvedValue(undefined);
    render(<ChatFileNavigation.Provider value={open}><ChatMarkdown content={'报告已写入 `artifacts/report.md`。修改 src/main.ts:12。查看 [完整报告](artifacts/report.md#L2-L5)。'} /></ChatFileNavigation.Provider>);
    await user.click(screen.getByRole("link", { name: "artifacts/report.md" }));
    expect(open).toHaveBeenLastCalledWith({ path: "artifacts/report.md" });
    const source = screen.getByRole("link", { name: "src/main.ts:12" });
    source.focus();
    await user.keyboard("{Enter}");
    expect(open).toHaveBeenLastCalledWith({ path: "src/main.ts", startLine: 12, endLine: 12 });
    await user.click(screen.getByRole("link", { name: "完整报告" }));
    expect(open).toHaveBeenLastCalledWith({ path: "artifacts/report.md", startLine: 2, endLine: 5 });
  });

  it("支持反引号内含空格/括号的文件与中文紧贴裸路径并保留前置文本", async () => {
    const user = userEvent.setup();
    const open = vi.fn().mockResolvedValue(undefined);
    render(
      <ChatFileNavigation.Provider value={open}>
        <ChatMarkdown content={'请查看 `图片描述 (1).pdf` 与已生成artifacts/summary.md请查收。'} />
      </ChatFileNavigation.Provider>,
    );
    await user.click(screen.getByRole("link", { name: "图片描述 (1).pdf" }));
    expect(open).toHaveBeenLastCalledWith({ path: "图片描述 (1).pdf" });
    await user.click(screen.getByRole("link", { name: "artifacts/summary.md" }));
    expect(open).toHaveBeenLastCalledWith({ path: "artifacts/summary.md" });
    expect(screen.getByText(/已生成/)).toBeTruthy();
  });

  it("代码块、普通命令及外部链接保留原行为，无会话上下文时不添加文件链接", () => {
    const content = '正文 src/main.ts 与 `README.md`，`git status`、`1.2.3`、[`官网.md`](https://example.com/report.md)。\n\n' + fence("bash", "cat src/main.ts");
    const open = vi.fn();
    const view = render(<ChatFileNavigation.Provider value={open}><ChatMarkdown content={content} /></ChatFileNavigation.Provider>);
    expect(screen.getByRole("button", { name: "官网.md" })).toBeTruthy();
    expect(view.container.querySelector("a a")).toBeNull();
    expect(view.container.querySelector("pre a")).toBeNull();
    expect(screen.getByText("git status").tagName).toBe("CODE");
    expect(screen.getByText("1.2.3").tagName).toBe("CODE");
    expect(screen.getAllByRole("link")).toHaveLength(2);
    view.rerender(<ChatMarkdown content={content} />);
    expect(screen.queryAllByRole("link")).toHaveLength(0);
    expect(open).not.toHaveBeenCalled();
  });

  it("预览请求失败保留正文和可重试链接", async () => {
    const user = userEvent.setup();
    const open = vi.fn().mockRejectedValueOnce(new Error("unavailable")).mockResolvedValueOnce(undefined);
    render(<ChatFileNavigation.Provider value={open}><ChatMarkdown content="查看 `report.md`" /></ChatFileNavigation.Provider>);
    await user.click(screen.getByRole("link", { name: "report.md" }));
    expect(await screen.findByRole("alert")).toBeTruthy();
    await user.click(screen.getByRole("link", { name: "report.md" }));
    expect(screen.queryByRole("alert")).toBeNull();
    expect(open).toHaveBeenCalledTimes(2);
  });

  it("未在可见目录找到文件时显示对应定位提示而非通用读取失败", async () => {
    const user = userEvent.setup();
    const open = vi.fn().mockRejectedValueOnce(new LocalizedError("chat.sessionFilesPanel.fileNotFoundInSessionDirectories"));
    render(<ChatFileNavigation.Provider value={open}><ChatMarkdown content="查看 [outputs/q4-regression-summary.md](outputs/q4-regression-summary.md)" /></ChatFileNavigation.Provider>);
    await user.click(screen.getByRole("link", { name: "outputs/q4-regression-summary.md" }));
    expect((await screen.findByRole("alert")).textContent).toBe("未在当前会话的资料、代码或产物目录中找到该文件。");
  });

  it.each(["src/中文.tsx#L12-L20", "a.ts:L12", ".env", "Dockerfile"])("正文引用保留完整目标：%s", async value => {
    const user = userEvent.setup();
    const open = vi.fn().mockResolvedValue(undefined);
    render(<ChatFileNavigation.Provider value={open}><ChatMarkdown content={`查看 ${value}。`} /></ChatFileNavigation.Provider>);
    await user.click(screen.getByRole("link", { name: value }));
    expect(open).toHaveBeenCalledTimes(1);
    expect(open.mock.calls[0][0].path).toBe(value.split(/[:#]/)[0]);
  });
});

describe("聊天代码块", () => {
  it.each([
    ["python", '# 注释\ndef greet(name):\n    return "你好"'],
    ["js", 'const answer = "hello"; // comment'],
    ["go", 'package main\nfunc main() { println("hello") }'],
    ["json", '{"answer": true, "count": 42}'],
  ])("使用真实分词器高亮 %s，保留完整源码", async (language, text) => {
    const { container } = render(<ChatMarkdown content={fence(language, text)} />);
    await waitFor(() => expect(container.querySelectorAll('pre span[class^="text-syntax-"]').length).toBeGreaterThan(1));
    expect(container.querySelector("pre code")?.textContent).toBe(text);
    expect(container.querySelector("pre [style]")).toBeNull();
  });

  it("每块独立折叠，Enter/Space 可操作，收起与内容追加不影响完整复制", async () => {
    const user = userEvent.setup();
    const copy = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue();
    const initial = 'def greet():\n    return "你好"';
    const updated = `${initial}\n\nprint(greet())`;
    const second = fence("bash", "echo done");
    const { container, rerender } = render(<ChatMarkdown content={`${fence("python", initial)}\n\n${second}`} />);
    const block = container.querySelector('[data-slot="chat-code-block"]') as HTMLElement;
    const trigger = within(block).getByRole("button", { name: "折叠代码块" });
    trigger.focus();
    await user.keyboard("{Enter}");
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(trigger);
    expect(block.querySelector("pre")).toBeNull();
    expect(screen.getAllByRole("button", { name: "折叠代码块" })).toHaveLength(1);
    rerender(<ChatMarkdown content={`${fence("python", updated)}\n\n${second}`} />);
    await waitFor(() => expect(within(block).getByText("4 行")).toBeTruthy());
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    await user.click(within(block).getByRole("button", { name: "复制代码" }));
    expect(copy).toHaveBeenLastCalledWith(updated);
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
    trigger.focus();
    await user.keyboard(" ");
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    await waitFor(() => expect(block.querySelector("pre .text-syntax-keyword")).toBeTruthy());
    expect(block.querySelector("pre code")?.textContent).toBe(updated);
  });

  it("未知语言、未标注语言及 HTML 样式源码安全显示为文本，行内代码保持原样", () => {
    const text = '<script>alert("sample")</script>\n    <div>代码</div>';
    const { container } = render(<ChatMarkdown content={`行内 \`const x\`\n\n${fence("unknown-language", text)}\n\n${fence("", text)}`} />);
    expect(container.querySelector("script")).toBeNull();
    expect([...container.querySelectorAll("pre code")].map(code => code.textContent)).toEqual([text, text]);
    expect(container.querySelectorAll("pre")).toHaveLength(2);
    expect(screen.getByText("const x").tagName).toBe("CODE");
  });

  it("等长中段编辑与异步分词不会让旧代码覆盖新代码", async () => {
    const prefix = "#" + "p".repeat(105) + "\n";
    const suffix = "\n#" + "s".repeat(105);
    const first = `${prefix}print("first")${suffix}`;
    const second = `${prefix}print("other")${suffix}`;
    const { container, rerender } = render(<ChatMarkdown content={fence("python", first)} />);
    await waitFor(() => expect(container.querySelector("pre .text-syntax-string")).toBeTruthy());
    rerender(<ChatMarkdown content={fence("python", second)} />);
    await waitFor(() => expect(container.querySelector("pre code")?.textContent).toBe(second));
    rerender(<ChatMarkdown content={fence("python", 'print("latest")')} />);
    await waitFor(() => expect(container.querySelector("pre .text-syntax-string")).toBeTruthy());
    expect(container.querySelector("pre code")?.textContent).toBe('print("latest")');
  });
});

it("嵌入详情时标题从三级开始，普通聊天仍保留原层级", () => {
  const content = "# 总则\n\n## 流程\n\n### 验证\n\n#### 约束\n\n##### 边界\n\n###### 结果";
  const view = render(<ChatMarkdown content={content} headingOffset={2} />);
  expect(screen.getByRole("heading", { level: 3, name: "总则" })).toBeTruthy();
  expect(screen.getByRole("heading", { level: 4, name: "流程" })).toBeTruthy();
  expect(screen.getByRole("heading", { level: 5, name: "验证" })).toBeTruthy();
  expect(screen.getAllByRole("heading", { level: 6 })).toHaveLength(3);
  expect(screen.queryByRole("heading", { level: 1 })).toBeNull();
  view.rerender(<ChatMarkdown content={content} />);
  expect(screen.getByRole("heading", { level: 1, name: "总则" })).toBeTruthy();
  expect(screen.getByRole("heading", { level: 2, name: "流程" })).toBeTruthy();
});

it("diff 默认收起并显示增删统计，展开保留正文和完整代码", async () => {
  const user = userEvent.setup();
  const patch = "--- a/file\n+++ b/file\n-old\n+new";
  const { container } = render(<ChatMarkdown content={`普通正文\n\n${fence("diff", patch)}`} />);
  expect(screen.getByText("普通正文")).toBeTruthy();
  const block = container.querySelector('[data-slot="chat-code-block"]') as HTMLElement;
  expect(within(block).getByText("+1")).toBeTruthy();
  expect(within(block).getByText("-1")).toBeTruthy();
  expect(block.querySelector("pre")).toBeNull();
  await user.click(within(block).getByRole("button", { name: "展开代码块" }));
  expect(block.querySelector("pre code")?.textContent).toBe(patch);
});

it("流式模式下已完成块保留节点与折叠态，结束流式不重置已渲染代码块", async () => {
  const user = userEvent.setup();
  const initial = `第一段\n\n${fence("python", "print('ok')")}`;
  const { container, rerender } = render(<ChatMarkdown content={initial} streaming />);
  const block = await waitFor(() => container.querySelector('[data-slot="chat-code-block"]') as HTMLElement);
  const trigger = within(block).getByRole("button", { name: "折叠代码块" });
  await user.click(trigger);
  expect(trigger.getAttribute("aria-expanded")).toBe("false");

  rerender(<ChatMarkdown content={`${initial}\n\n第二段追加输出`} streaming />);
  expect(await screen.findByText("第二段追加输出")).toBeTruthy();
  expect(container.querySelector('[data-slot="chat-code-block"]')).toBe(block);
  expect(trigger.getAttribute("aria-expanded")).toBe("false");

  rerender(<ChatMarkdown content={`${initial}\n\n第二段追加输出`} streaming={false} />);
  expect(screen.getByText("第二段追加输出")).toBeTruthy();
  expect(container.querySelector('[data-slot="chat-code-block"]')).toBe(block);
  expect(trigger.getAttribute("aria-expanded")).toBe("false");
});

describe("聊天 Markdown 图片预览", () => {
  it("支持 Markdown 图片语法、行内代码与无前缀解析后的底部缩略图预览，代码块内忽略，缺失图片静默隐藏", async () => {
    const user = userEvent.setup();
    vi.spyOn(URL, "createObjectURL").mockReturnValue("blob:md-img");
    vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
    const readFile = vi.fn(async (_ws, _conv, scope, path) => {
      if (path === "missing.png") throw new Error("not found");
      return {
        file: { path, name: path.split("/").pop() || path, kind: "file" as const, size: 4, modifiedAt: "", mediaType: "image/png", text: false },
        contentBase64: btoa("PNG!"),
        nextOffset: 4,
        eof: true,
      };
    });
    const resolveTarget = vi.fn(async (target: { path: string }) => {
      if (target.path === "outputs/chart.png") return { scope: "artifacts" as const, path: "outputs/chart.png" };
      if (target.path === "missing.png") return { scope: "artifacts" as const, path: "missing.png" };
      return undefined;
    });
    const open = vi.fn().mockResolvedValue(undefined);
    const content = [
      "内联图片：![趋势图](artifacts/inline.png)",
      "",
      "请查看 `outputs/chart.png` 和缺失文件 `missing.png`。",
      "",
      "```bash",
      "cat inputs/code-only.png",
      "```",
    ].join("\n");

    const { rerender } = render(
      <ChatFileNavigation.Provider value={open}>
        <ChatImagePreview.Provider value={{ workspaceId: "w1", conversationId: "c1", enabled: true, readFile, resolveTarget }}>
          <ChatMarkdown content={content} streaming />
        </ChatImagePreview.Provider>
      </ChatFileNavigation.Provider>,
    );
    // 流式输出期间不触发底部汇总条预览请求
    expect(screen.queryByLabelText("图片预览")).toBeNull();

    rerender(
      <ChatFileNavigation.Provider value={open}>
        <ChatImagePreview.Provider value={{ workspaceId: "w1", conversationId: "c1", enabled: true, readFile, resolveTarget }}>
          <ChatMarkdown content={content} streaming={false} />
        </ChatImagePreview.Provider>
      </ChatFileNavigation.Provider>,
    );

    const inlineThumb = await screen.findByRole("button", { name: "预览图片 趋势图" });
    const refThumb = await screen.findByRole("button", { name: "预览图片 chart.png" });
    expect(inlineThumb).toBeTruthy();
    expect(refThumb).toBeTruthy();
    expect(screen.queryByRole("button", { name: /missing\.png/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /code-only\.png/ })).toBeNull();
    expect(readFile.mock.calls.some((call) => call[3] === "inputs/code-only.png")).toBe(false);

    // 点击缩略图弹出灯箱，并支持“在文件中打开”跳转右侧文件面板
    await user.click(refThumb);
    const dialog = await screen.findByRole("dialog", { name: "chart.png" });
    await user.click(within(dialog).getByRole("button", { name: "在文件中打开" }));
    expect(open).toHaveBeenCalledWith({ path: "outputs/chart.png" });
  });
});
