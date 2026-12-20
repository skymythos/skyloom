import { describe, expect, it, vi } from "vitest";
import { authoringCandidate, authoringPrompt } from "./assistant-authoring";
import { translate, type Translator } from "./i18n";
import type { ChatConversationDetail, ChatConversationTurn } from "./types";

const t: Translator = (key, values) => translate("zh-CN", key, values);
function response(text: string, status: ChatConversationTurn["status"] = "succeeded"): ChatConversationDetail {
  return { conversation: { id: "chat", workspaceId: "ws", userId: "u", title: "润色", createdAt: "", updatedAt: "" },
    turns: [{ id: "turn", status } as ChatConversationTurn],
    messages: [{ id: "answer", conversationId: "chat", turnId: "turn", role: "assistant", text, createdAt: "" }] };
}
describe("助手字段候选合同", () => {
  it.each(["responsibility", "instructions", "requirements"] as const)("%s 请求带原文快照与领域用途，不附加写操作合同", purpose => {
    const prompt = authoringPrompt({ id: "r", origin: "page", purpose, label: "工作指令", value: "保留 {{input}}\n路径 /workspace/a", maxLength: 4000, apply: vi.fn() }, t);
    expect(prompt).toContain("工作指令"); expect(prompt).toContain("4,000");
    expect(prompt).toContain(JSON.stringify("保留 {{input}}\n路径 /workspace/a"));
    expect(prompt).toContain("不调用修改资源、发布或执行工具"); expect(prompt).toContain("fusion-field-draft");
    expect(prompt).not.toContain("undefined");
  });
  it("携带试运行上下文时附带入参、截断输出与调优要求", () => {
    const prompt = authoringPrompt({
      id: "r-trial",
      origin: "page",
      purpose: "instructions",
      label: "步骤指令",
      value: "分析 {{window}}",
      trialContext: {
        inputs: { window: "24h" },
        status: "succeeded",
        output: "旧输出正文",
        feedback: "改为 Markdown 表格",
      },
      apply: vi.fn(),
    }, t);
    expect(prompt).toContain("最近一次试运行快照");
    expect(prompt).toContain('"window":"24h"');
    expect(prompt).toContain("旧输出正文");
    expect(prompt).toContain("改为 Markdown 表格");
  });
  it("仅接受最新成功轮次的一个明确候选", () => {
    expect(authoringCandidate(response("```fusion-field-draft\n明确职责\n```"))).toBe("明确职责");
    expect(authoringCandidate(response("```fusion-field-draft\r\n完成检查\r\n```"))).toBe("完成检查");
    const value = response("```fusion-field-draft\n旧候选\n```");
    value.turns?.push({ id: "next", status: "succeeded" } as ChatConversationTurn);
    expect(authoringCandidate(value)).toBeUndefined();
  });
  it("Automation可保留方案说明并提取唯一候选，其他调用默认仍拒绝前言", () => {
    const source = '{"stage":"automation","source":"{}"}';
    const text = `建议单个员工完成，因为现有审查员的职责与任务吻合。\n\n\`\`\`fusion-field-draft\n${source}\n\`\`\``;
    expect(authoringCandidate(response(text))).toBeUndefined();
    expect(authoringCandidate(response(text), { allowPreamble: true })).toBe(source);
    expect(authoringCandidate(response(text + "\n```fusion-field-draft\n第二个候选\n```"), { allowPreamble: true })).toBeUndefined();
    expect(authoringCandidate(response("```text\n嵌套示例\n```\n" + text), { allowPreamble: true })).toBeUndefined();
    expect(authoringCandidate(response(text, "running"), { allowPreamble: true })).toBeUndefined();
  });
  it.each(["请说明员工目标", "```text\n普通代码\n```", "解释\n```fusion-field-draft\n候选\n```", "```fusion-field-draft\n  \n```", "```fusion-field-draft\n候选\n```\n解释"])("不将提问、普通代码和解释当作字段正文：%s", text => {
    expect(authoringCandidate(response(text))).toBeUndefined();
  });
  it.each([
    "```fusion-field-draft\n候选甲\n```\n```fusion-field-draft\n候选乙\n```",
    "```fusion-field-draft\n候选甲\n```\n中间解释\n```fusion-field-draft\n候选乙\n```",
  ])("拒绝多个候选块及块间解释：%s", text => {
    expect(authoringCandidate(response(text))).toBeUndefined();
  });
  it("四反引号外围允许正文包含三反引号代码和原始变量路径", () => {
    const body = ["使用 {{input}} 和 /workspace/a", "```js", "const path = '/workspace/a';", "console.log(path);", "```"].join("\n");
    expect(authoringCandidate(response(`\`\`\`\`fusion-field-draft\n${body}\n\`\`\`\``))).toBe(body);
  });
  it.each(["queued", "running", "failed", "canceled"] as const)("%s 不开放采用", status => {
    expect(authoringCandidate(response("```fusion-field-draft\n半成品\n```", status))).toBeUndefined();
  });
  it("无消息、无轮次或外来消息不开放采用", () => {
    expect(authoringCandidate()).toBeUndefined();
    const detail = response("```fusion-field-draft\n候选\n```");
    detail.messages[0].turnId = "foreign";
    expect(authoringCandidate(detail)).toBeUndefined();
    detail.turns = []; expect(authoringCandidate(detail)).toBeUndefined();
  });
});
