import { describe, expect, it } from "vitest";
import type { PersonalMemoryRecallEvent } from "../../lib/types";
import { cleanRecallQuery, dedupePersonalRecallEvents } from "./recall-query-clean";

function recallEvent(overrides: Partial<PersonalMemoryRecallEvent> = {}): PersonalMemoryRecallEvent {
  return {
    id: "rec-1",
    query: "核对交付规则",
    scope: "personal" as never,
    selected: [{ id: "m1", revision: 1, layer: "semantic", title: "中文交付", reason: "匹配", content: "正文" }],
    createdAt: "2026-11-16T13:39:00Z",
    ...overrides,
  };
}

describe("cleanRecallQuery 与个人召回双路去重", () => {
  it("剥离合法 <fusion-assistant-page-context> 并提取页面标题", () => {
    const raw =
      '创建一个 skills 领域的员工\n\n<fusion-assistant-page-context version="1">\n' +
      JSON.stringify({
        title: "创建员工",
        feature: "agentbot",
        page: {
          pageId: "employees.create",
          title: "创建员工",
          description: "设置员工",
          feature: "agentbot",
          help: [],
          suggestions: [],
          resources: [],
          links: [],
          view: {},
        },
      }) +
      "\n</fusion-assistant-page-context>";
    const result = cleanRecallQuery(raw, "回退文本");
    expect(result).toEqual({
      text: "创建一个 skills 领域的员工",
      hasPageContext: true,
      pageTitle: "创建员工",
    });
  });

  it("截断的页面上下文标签同样剥离且不暴露原始 JSON", () => {
    const raw = '帮我检查构建状态\n\n<fusion-assistant-page-context version="1">\n{"title":"工作区设置","partial":';
    const result = cleanRecallQuery(raw, "回退文本");
    expect(result.text).toBe("帮我检查构建状态");
    expect(result.hasPageContext).toBe(true);
    expect(result.pageTitle).toBe("工作区设置");
  });

  it("association=none 时移除包裹标签且不显示页面上下文徽标", () => {
    const raw = '只问通用问题\n\n<fusion-assistant-page-context version="1">\n{"association":"none"}\n</fusion-assistant-page-context>';
    expect(cleanRecallQuery(raw, "回退文本")).toEqual({
      text: "只问通用问题",
      hasPageContext: false,
      pageTitle: undefined,
    });
  });

  it("90 秒窗口内同提问同命中的双路日志合并为 1 条，跨时间窗不误合并", () => {
    const rawWithCtx =
      '创建 Skill 员工\n\n<fusion-assistant-page-context version="1">\n{"title":"创建员工","partial":1}\n</fusion-assistant-page-context>';
    const merged = dedupePersonalRecallEvents(
      [
        recallEvent({ id: "rec-convo", query: rawWithCtx, scope: "conversation", scopeId: "chat-123", createdAt: "2026-11-16T13:39:00Z" }),
        recallEvent({ id: "rec-personal", query: rawWithCtx, scope: undefined, scopeId: undefined, createdAt: "2026-11-16T13:39:12Z" }),
        recallEvent({ id: "rec-later", query: rawWithCtx, scope: "task", scopeId: "task-9", createdAt: "2026-11-16T13:45:00Z" }),
      ],
      "上下文召回",
    );
    expect(merged).toHaveLength(2);
    expect(merged[0].cleanQuery).toBe("创建 Skill 员工");
    expect(merged[0].scope).toBe("conversation");
    expect(merged[0].scopeId).toBe("chat-123");
    expect(merged[0].scopeEntries).toEqual([
      { scope: "conversation", scopeId: "chat-123" },
      { scope: "personal", scopeId: undefined },
    ]);
    expect(merged[1].id).toBe("rec-later");
  });

  it("清洗无版本段的 fusion-capability:// 协议引用并提取能力标签", () => {
    const raw = "[E2E Echo API](fusion-capability://mcp/e2e-r6-openapi-mcp) Reply only OK";
    expect(cleanRecallQuery(raw, "回退文本")).toEqual({
      text: "[E2E Echo API] Reply only OK",
      hasPageContext: false,
      pageTitle: undefined,
      capabilities: [{ kind: "mcp", label: "E2E Echo API" }],
      promptText: "Reply only OK",
    });
  });

  it("支持带版本段的多能力混合、仅能力引用无正文、正文中段引用与转义方括号", () => {
    const mixed = "[Skill \\[A\\]](fusion-capability://skill/skill-a/1.0.0) [Echo](fusion-capability://mcp/echo/2.0.0) 请调用 [Echo](fusion-capability://mcp/echo/2.0.0) 检查";
    expect(cleanRecallQuery(mixed, "回退文本")).toEqual({
      text: "[Skill [A]] [Echo] 请调用 [Echo] 检查",
      hasPageContext: false,
      pageTitle: undefined,
      capabilities: [
        { kind: "skill", label: "Skill [A]" },
        { kind: "mcp", label: "Echo" },
      ],
      promptText: "请调用 [Echo] 检查",
    });

    const onlyLink = "[E2E Echo API](fusion-capability://mcp/e2e-r6-openapi-mcp)";
    expect(cleanRecallQuery(onlyLink, "回退文本")).toEqual({
      text: "[E2E Echo API]",
      hasPageContext: false,
      pageTitle: undefined,
      capabilities: [{ kind: "mcp", label: "E2E Echo API" }],
      promptText: "",
    });
  });
});
