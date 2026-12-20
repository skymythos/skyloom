import { describe, expect, it } from "vitest";
import { authoringDraftText } from "./assistant-authoring";
import { projectAutomationCreationMessage } from "./assistant-creation-message";
import { resolveAssistantPageContext } from "./assistant-page-context";
import type { ChatConversationDetail } from "./types";

const page = { ...resolveAssistantPageContext("/w/ws/agents/flows/flow", "?create=1"), view: { operation: "create", type: "automation" } };
const reason = "单员工已能完成目标；有明确分工时再增加第二名员工。";
const empty = "请在左侧确认候选。";
const source = (stage = "automation") => JSON.stringify({ stage, source: '{"name":"方案","mode":"single"}' });
const message = (text: string): ChatConversationDetail["messages"][number] => ({ id: "a1", conversationId: "chat", turnId: "turn", role: "assistant", text, createdAt: "" });

describe("Automation 创建候选的聊天展示", () => {
  it.each(["automation", "employee", "skill"])("%s 候选只显示理由，原文仍可被原协议提取", stage => {
    const original = message(`${reason}\n\n\`\`\`fusion-field-draft\n${source(stage)}\n\`\`\``);
    const projected = projectAutomationCreationMessage(original, page, empty);
    expect(projected.text).toBe(reason);
    expect(projected.text).not.toContain("fusion-field-draft");
    expect(authoringDraftText(original.text, { allowPreamble: true })).toBe(source(stage));
    expect(original.text).toContain(source(stage));
  });

  it("没有理由时显示确认提示，并移除分段正文中的候选而保留结构化内容", () => {
    const original = message(`\`\`\`fusion-field-draft\n${source()}\n\`\`\``);
    original.content = [{ type: "text", text: "```fusion-field-draft\n" }, { type: "ui", id: "card", format: "custom", candidate: { safe: true } }, { type: "text", text: `${source()}\n\`\`\`` }];
    const projected = projectAutomationCreationMessage(original, page, empty);
    expect(projected.text).toBe(empty);
    expect(projected.content).toEqual([{ type: "text", text: empty }, original.content[1]]);
    expect(original.content).toHaveLength(3);
  });

  it.each(["flow", "worknode", "employee"])("不改变 %s 创建与普通字段的展示合同", type => {
    const original = message(`${reason}\n\n\`\`\`fusion-field-draft\n${source()}\n\`\`\``);
    expect(projectAutomationCreationMessage(original, { ...page, view: { operation: "create", type } }, empty)).toBe(original);
    expect(projectAutomationCreationMessage(original, { ...page, view: { operation: "edit", type: "automation" } }, empty)).toBe(original);
  });

  it.each(["普通建议", "```text\n普通代码\n```", "```text\n```fusion-field-draft\n这里是代码示例\n```", "~~~text\n```fusion-field-draft\n这里是代码示例\n~~~"])("不吞掉普通代码及代码块内的协议示例：%s", text => {
    const original = message(text);
    expect(projectAutomationCreationMessage(original, page, empty)).toBe(original);
  });

  it.each(["```fusion-field-draft", "```fusion-field-draft\n", '```fusion-field-draft\n{"stage":"automation","source":"尚未完成'])("无前言的流式围栏到达后不显示技术正文：%s", text => {
    const original = message(text);
    expect(projectAutomationCreationMessage(original, page, empty).text).toBe(empty);
    expect(authoringDraftText(original.text, { allowPreamble: true })).toBeUndefined();
    expect(original.text).toBe(text);
  });

  it("流式生成仅隐藏候选数据，完整消息仍保留理由并由原合同提取", () => {
    const partial = message(`${reason}\n\n\`\`\`fusion-field-draft\n${source()}`);
    expect(projectAutomationCreationMessage(partial, page, empty).text).toBe(reason);
    expect(authoringDraftText(partial.text, { allowPreamble: true })).toBeUndefined();
    const complete = { ...partial, text: `${partial.text}\n\`\`\`` };
    expect(projectAutomationCreationMessage(complete, page, empty).text).toBe(reason);
    expect(authoringDraftText(complete.text, { allowPreamble: true })).toBe(source());
  });
});
