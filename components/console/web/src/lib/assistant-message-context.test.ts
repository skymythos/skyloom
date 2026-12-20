import { describe, expect, it } from "vitest";
import { readAssistantMessageContext, replaceAssistantMessageBody, visibleAssistantMessage, withAssistantMessageContext } from "./assistant-message-context";
import { resolveAssistantPageContext } from "./assistant-page-context";

describe("助手页面语境消息", () => {
  it("字段协作指令随消息冻结，显示正文与队列编辑不泄漏技术提示", () => {
    const page = resolveAssistantPageContext("/w/example/my-ai", "?create=experience");
    const authoring = { requestId: "request-a", instruction: "保留 {{input}}，仅生成候选" };
    const message = withAssistantMessageContext("帮我润色员工职责", { title: page.title, feature: page.feature, page, authoring });
    expect(visibleAssistantMessage(message)).toBe("帮我润色员工职责");
    expect(readAssistantMessageContext(message)?.context?.authoring).toEqual(authoring);
    expect(readAssistantMessageContext(replaceAssistantMessageBody(message, "请再精简"))?.context?.authoring).toEqual(authoring);
  });
  it("冻结发送时的资源和说明，只向用户展示原提问", () => {
    const page = resolveAssistantPageContext("/w/example/tasks/task-a", "?tab=trace&token=do-not-send");
    const text = withAssistantMessageContext("为什么失败？", { title: page.title, feature: page.feature, page });
    expect(visibleAssistantMessage(text)).toBe("为什么失败？");
    expect(readAssistantMessageContext(text)?.context?.page?.resources).toContainEqual({ kind: "task", id: "task-a" });
    expect(text).not.toContain("do-not-send");
    page.resources[0].id = "changed-after-send";
    expect(readAssistantMessageContext(text)?.context?.page?.resources[0].id).toBe("task-a");
  });

  it("取消关联明确标记无当前页面，排队编辑保留该状态", () => {
    const text = withAssistantMessageContext("一般怎么使用？");
    expect(text).toContain('"association":"none"');
    expect(readAssistantMessageContext(text)?.context).toBeUndefined();
    expect(visibleAssistantMessage(text)).toBe("一般怎么使用？");
    expect(replaceAssistantMessageBody(text, "新问题")).toBe(withAssistantMessageContext("新问题"));
  });

  it("编辑队列时保留原页面快照，不混入后续页面", () => {
    const page = resolveAssistantPageContext("/w/example/knowledge/bases/kb-a", "?tab=graph");
    const original = withAssistantMessageContext("解释图谱", { title: page.title, feature: page.feature, page });
    const updated = replaceAssistantMessageBody(original, "怎样回到文档？");
    expect(visibleAssistantMessage(updated)).toBe("怎样回到文档？");
    expect(readAssistantMessageContext(updated)?.context).toEqual(readAssistantMessageContext(original)?.context);
  });

  it("追问冻结已授权事项的来源与请求版本，不把它当执行权限", () => {
    const page = resolveAssistantPageContext("/w/example/tasks/task-a", "");
    const interaction = { itemId: "item-a", requestVersion: "v2", sourceKind: "task_completion_approval", resourceId: "task-a" };
    const text = withAssistantMessageContext("为什么还没继续？", { title: page.title, feature: page.feature, page, interaction });
    expect(readAssistantMessageContext(text)?.context?.interaction).toEqual(interaction);
    expect(readAssistantMessageContext(replaceAssistantMessageBody(text, "现在继续了吗？"))?.context?.interaction).toEqual(interaction);
    expect(visibleAssistantMessage(text)).toBe("为什么还没继续？");
  });

  it.each(["普通问题", '问题\n\n<fusion-assistant-page-context version="1">\n{broken}', '问题\n\n<fusion-assistant-page-context version="1">\n{}\n</fusion-assistant-page-context>'])("不吞掉普通或损坏文本：%s", text => {
    expect(visibleAssistantMessage(text)).toBe(text);
    expect(readAssistantMessageContext(text)).toBeUndefined();
  });
});

it("员工定义页面的资产和员工实例语境随发送冻结", () => {
  const page = resolveAssistantPageContext("/w/ws/my-ai/agents/asset-a", "?employee=e1&version=1.0.0&token=secret");
  const message = withAssistantMessageContext("解释这个员工", { title: page.title, feature: page.feature, page });
  const context = readAssistantMessageContext(message)?.context;
  expect(context?.page?.pageId).toBe("employees.definition");
  expect(context?.page?.resources).toEqual([{ kind: "agent", id: "asset-a" }, { kind: "employee", id: "e1" }]);
  expect(message).not.toContain("secret");
});
