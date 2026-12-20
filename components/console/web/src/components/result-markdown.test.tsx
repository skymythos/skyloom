// @vitest-environment jsdom

import { render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

vi.mock("streamdown", async importOriginal => ({
  ...await importOriginal<typeof import("streamdown")>(),
  Streamdown: ({ children, plugins }: { children: string; plugins?: Record<string, unknown> }) => <div data-testid="streamdown" data-plugins={plugins ? Object.keys(plugins).sort().join(",") : ""}>{children}</div>,
}));
vi.mock("./chat-code-highlight", () => ({ ChatCodeHighlight: ({ text }: { text: string }) => text }));
vi.mock("@streamdown/code", () => ({ code: { name: "code" } }));
vi.mock("@streamdown/math", () => ({ math: { name: "math" } }));
vi.mock("@streamdown/mermaid", () => ({ createMermaidPlugin: () => ({ name: "mermaid" }) }));

import { ResultMarkdown } from "./result-markdown";
import { KnowledgeRichMarkdown } from "./knowledge-rich-markdown";

describe("ResultMarkdown", () => {
  it("仅在知识文档阅读模式启用 Mermaid、数学与代码高亮插件", () => {
    const plain = render(<ResultMarkdown content="# plain" />);
    expect(screen.getByTestId("streamdown").dataset.plugins).toBe("");
    plain.unmount();

    render(<KnowledgeRichMarkdown content="```mermaid\nflowchart LR\n```" />);
    expect(screen.getByTestId("streamdown").dataset.plugins).toBe("code,math,mermaid");
  });
});

describe("KnowledgeRichMarkdown", () => {
  it("将有效 YAML frontmatter 从正文剥离，并在独立元数据区显示常用字段", () => {
    const view = render(<KnowledgeRichMarkdown content={"---\ntitle: Skill Marketplace\ntags:\n  - marketplace\n  - skills\nupdated: 2026-09-10\nowner: platform\n---\n\n# 正文标题\n\n这里是正文。"} />);
    const preview = within(view.container);

    expect(preview.getByText("Skill Marketplace")).toBeTruthy();
    expect(preview.getByText("marketplace")).toBeTruthy();
    expect(preview.getByText("skills")).toBeTruthy();
    expect(preview.getByText("更新于 2026-09-10")).toBeTruthy();
    expect(preview.getByText("其他元数据")).toBeTruthy();
    expect(preview.getByTestId("streamdown").textContent).toBe("# 正文标题\n\n这里是正文。");
  });

  it("保留未知元数据的原始 YAML，供阅读和源码模式追溯", () => {
    const view = render(<KnowledgeRichMarkdown content={"---\ntitle: 文档\ncustom_extension:\n  nested: value\n---\n正文"} />);
    const preview = within(view.container);

    expect(preview.getByText("其他元数据")).toBeTruthy();
    expect(preview.getByText(/custom_extension:/)).toBeTruthy();
  });

  it("遇到不合法 frontmatter 时原样交给 Markdown，避免静默丢失内容", () => {
    const source = "---\ntitle: [未闭合\n---\n\n# 原文";
    const view = render(<KnowledgeRichMarkdown content={source} />);
    const preview = within(view.container);

    expect(preview.queryByText("其他元数据")).toBeNull();
    expect(preview.getByTestId("streamdown").textContent).toBe(source);
  });

  it("将 alias 展开超过上限的 frontmatter 原样交给 Markdown", () => {
    const source = `---\nitems: &items [one]\ncopies: [${Array.from({ length: 51 }, () => "*items").join(", ")}]\n---\n# 原文`;
    const view = render(<KnowledgeRichMarkdown content={source} />);
    const preview = within(view.container);

    expect(preview.queryByText("其他元数据")).toBeNull();
    expect(preview.getByTestId("streamdown").textContent).toBe(source);
  });

  it("将超过元数据解析尺寸上限的 frontmatter 原样交给 Markdown", () => {
    const source = `---\nnotes: ${"x".repeat(64 * 1024)}\n---\n# 原文`;
    const view = render(<KnowledgeRichMarkdown content={source} />);
    const preview = within(view.container);

    expect(preview.queryByText("其他元数据")).toBeNull();
    expect(preview.getByTestId("streamdown").textContent).toBe(source);
  });

  it("在 featured 字段为复杂值时保留整个 frontmatter，而不是隐藏它", () => {
    const view = render(<KnowledgeRichMarkdown content={"---\ntitle:\n  zh: 文档\ntags:\n  primary: platform\nupdated:\n  at: 2026-09-10\n---\n正文"} />);
    const preview = within(view.container);

    expect(preview.getByText("其他元数据")).toBeTruthy();
    expect(preview.getByText(/primary: platform/)).toBeTruthy();
  });

  it("去重 tags，并保持 CRLF 正文不带 frontmatter", () => {
    const view = render(<KnowledgeRichMarkdown content={"---\r\ntags: [platform, platform]\r\n---\r\n\r\n# 正文\r\n"} />);
    const preview = within(view.container);

    expect(preview.getAllByText("platform")).toHaveLength(1);
    expect(preview.getByTestId("streamdown").textContent).toBe("# 正文\r\n");
  });

  it("将普通 Markdown 完整交给阅读渲染器", () => {
    const source = "# 普通正文\n\n没有元数据。";
    const view = render(<KnowledgeRichMarkdown content={source} />);
    const preview = within(view.container);

    expect(preview.queryByLabelText("文档元数据")).toBeNull();
    expect(preview.getByTestId("streamdown").textContent).toBe(source);
  });
});
