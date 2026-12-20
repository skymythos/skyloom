import { describe, expect, it } from "vitest";
import type { ComposerSelection } from "./composer-types";
import {
  formatPromptReference,
  parsePromptReferences,
  promptReferenceKey,
  promptSelections,
  type PromptCapabilityReference,
} from "./prompt-capability-reference";

const skill: PromptCapabilityReference = { kind: "skill", id: "skill-1", version: "1.2.0", label: "知识维护" };
const mcpReference: PromptCapabilityReference = { kind: "mcp", id: "mcp-1", version: "2.0.0", label: "资料检索" };

describe("prompt capability reference", () => {
  it.each([
    skill,
    { ...skill, label: "中文 [方括号] 和 \\ 路径" },
    { ...skill, id: "团队/技能 %?#:@[]\\", version: "版本/1.0+预览", label: "同名能力" },
    { ...mcpReference, id: "resource(with-parentheses)", version: "release(1)", label: "MCP 引用" },
  ])("稳定编码并往返还原身份、固定版本与名称：%j", reference => {
    const formatted = formatPromptReference(reference);
    expect(parsePromptReferences(formatted)).toEqual([{ reference, source: formatted, start: 0, end: formatted.length }]);
  });

  it("名称换行归一为空格，不改变身份或版本", () => {
    const reference = { ...skill, label: "第一行\r\n第二行" };
    expect(parsePromptReferences(formatPromptReference(reference))[0].reference).toEqual({ ...reference, label: "第一行  第二行" });
  });

  it.each([
    "[损坏](fusion-capability://skill/%ZZ/1.0.0)",
    "[损坏](fusion-capability://mcp/id/%E0%A4%A)",
    "[未知类型](fusion-capability://agent/id/1.0.0)",
    "[缺版本](fusion-capability://skill/id/)",
    "[普通链接](https://example.com/skill/id/1.0.0)",
  ])("无效编码和非引用保留为普通正文：%s", text => {
    expect(parsePromptReferences(text)).toEqual([]);
    expect(promptSelections(text, [{ capabilityId: "id", releaseVersion: "1.0.0" }], undefined).skills).toEqual([]);
  });

  it("同名异 id 不合并，多重出现保留顺序和正文偏移", () => {
    const other = { ...skill, id: "skill-2" };
    const first = formatPromptReference(skill);
    const second = formatPromptReference(other);
    const text = `使用 ${first}，再用 ${second}\n最后 ${first}`;
    const tokens = parsePromptReferences(text);
    expect(tokens.map(token => token.reference)).toEqual([skill, other, skill]);
    expect(new Set(tokens.map(token => promptReferenceKey(token.reference))).size).toBe(2);
    for (const token of tokens) expect(text.slice(token.start, token.end)).toBe(token.source);
    expect(tokens[0].start).toBe(3);
    expect(tokens[2].end).toBe(text.length);
  });

  it("发送只使用正文和结构化快照的交集，重复出现只发送一次且不升级固定版本", () => {
    const chosen = { capabilityId: skill.id, releaseVersion: skill.version };
    const absent = { capabilityId: "absent", releaseVersion: "1.0.0" };
    const newer = { capabilityId: skill.id, releaseVersion: "9.0.0" };
    const text = `${formatPromptReference(skill)} ${formatPromptReference(skill)} ${formatPromptReference({ ...skill, id: "unselected" })}`;
    expect(promptSelections(text, [chosen, absent, newer], undefined)).toEqual({ skills: [chosen], mcp: undefined });
  });

  it("MCP 过滤失效引用但保留环境、固定版本和 templateVersion，不修改原快照", () => {
    const mcp: NonNullable<ComposerSelection["mcpSelection"]> = {
      environmentId: "environment-original",
      artifacts: [
        { kind: "mcp", id: "mcp-1", version: "2.0.0", templateVersion: "template-2026-10" },
        { kind: "mcp", id: "mcp-1", version: "3.0.0", templateVersion: "template-new" },
        { kind: "mcp", id: "other", version: "2.0.0", templateVersion: "template-other" },
      ],
    };
    const before = structuredClone(mcp);
    expect(promptSelections(formatPromptReference(mcpReference), [], mcp)).toEqual({
      skills: [],
      mcp: { environmentId: "environment-original", artifacts: [mcp.artifacts[0]] },
    });
    expect(mcp).toEqual(before);
    expect(promptSelections("普通文字", [], mcp).mcp).toEqual({ environmentId: "environment-original", artifacts: [] });
  });

  it("未知或仅粘贴的 token 不生成真实授权，也不跨 Skill/MCP 类型授权", () => {
    const text = `${formatPromptReference(skill)} ${formatPromptReference(mcpReference)}`;
    expect(promptSelections(text, [], undefined)).toEqual({ skills: [], mcp: undefined });
    expect(promptSelections(formatPromptReference({ ...skill, kind: "mcp" }), [{ capabilityId: skill.id, releaseVersion: skill.version }], undefined).skills).toEqual([]);
  });

  it("身份分隔符出现在 id 或 version 中也不让未知 token 命中其他引用", () => {
    const selected = { ...skill, id: "skill@release", version: "1" };
    const unknown = { ...skill, id: "skill", version: "release@1" };
    expect(promptReferenceKey(selected)).not.toBe(promptReferenceKey(unknown));
    expect(promptSelections(formatPromptReference(unknown), [{ capabilityId: selected.id, releaseVersion: selected.version }], undefined).skills).toEqual([]);
  });
});
