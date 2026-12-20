import { describe, expect, it } from "vitest";
import { parseChatFileHref, remarkChatFiles } from "./remark-chat-files";

type MdNode = { type: string; value?: string; url?: string; children?: MdNode[] };

function transform(text: string): MdNode[] {
  const tree: MdNode = { type: "root", children: [{ type: "paragraph", children: [{ type: "text", value: text }] }] };
  remarkChatFiles()(tree);
  return tree.children![0]!.children!;
}

describe("remarkChatFiles", () => {
  it("links bare filenames containing English or Chinese parentheses", () => {
    const nodes = transform("请查看 artifacts/周报(最终版).md 和 docs/设计（v2）.pdf");
    const links = nodes.filter((node) => node.type === "link");
    expect(links.map((node) => parseChatFileHref(node.url ?? "")?.path)).toEqual([
      "artifacts/周报(最终版).md",
      "docs/设计（v2）.pdf",
    ]);
  });

  it("strips enclosing parentheses around bare file paths without breaking links", () => {
    const nodes = transform("详见 (src/a.ts) 以及（artifacts/report(1).md）");
    const links = nodes.filter((node) => node.type === "link");
    expect(links.map((node) => parseChatFileHref(node.url ?? "")?.path)).toEqual([
      "src/a.ts",
      "artifacts/report(1).md",
    ]);
  });
});
