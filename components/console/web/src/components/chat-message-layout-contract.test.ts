// @vitest-environment node
/// <reference types="node" />
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

const root = join(process.cwd(), "src");
function sources(directory: string): string[] {
  return readdirSync(directory, { withFileTypes: true }).flatMap(entry => {
    const file = join(directory, entry.name);
    return entry.isDirectory() ? sources(file) : entry.name.endsWith(".tsx") && !entry.name.endsWith(".test.tsx") ? [file] : [];
  });
}

/** Guard message entry points, while leaving native execution logs and rich-content cards independent. */
function violations(source: string) {
  const result: string[] = [];
  for (const match of source.matchAll(/<([A-Za-z][\w.]*)\b([^>]*?)>/gs)) {
    const [, name, opening] = match;
    if (/\sdata-chat-message-id\s*=/.test(opening) && name !== "ChatReply" && name !== "ChatUserMessage") result.push(`${name}: custom message shell`);
    if (name === "ChatReply" && !/\slayout="slack"/.test(opening)) result.push("ChatReply: legacy or implicit layout");
    if (name === "ChatReply" && /headerClassName="[^"]*\btext-(?:xs|2xs|3xs)\b/.test(opening)) result.push("ChatReply: undersized author header");
  }
  return result;
}

describe("shared conversation message layout contract", () => {
  it("detects legacy report branches and implicit/bubble layouts", () => {
    expect(violations('<article data-chat-message-id="report" />')).toEqual(["article: custom message shell"]);
    expect(violations('<ChatReply layout="bubble" />')).toEqual(["ChatReply: legacy or implicit layout"]);
    expect(violations('<ChatReply />')).toEqual(["ChatReply: legacy or implicit layout"]);
    expect(violations('<ChatReply layout="slack" headerClassName="text-3xs" />')).toEqual(["ChatReply: undersized author header"]);
    expect(violations('<ChatReply layout="slack"><section className="tool-card" /></ChatReply>')).toEqual([]);
  });
  it("all message entry points use shared Slack replies and user bubbles", () => {
    for (const file of sources(root)) {
      if (file.endsWith("chat-message-presentation.tsx")) continue;
      expect(violations(readFileSync(file, "utf8")), relative(root, file)).toEqual([]);
    }
  });
});
