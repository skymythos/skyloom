import { messageCatalogs, messages } from "./i18n/catalog-source";
import { describe, expect, it } from "vitest";
import { formatDateTime, formatNumber, translate, type MessageKey } from "./i18n";
import type { MessageTemplate } from "./i18n-types";

function templates(message: MessageTemplate): string[] {
  return typeof message === "string" ? [message] : [message.one, message.other];
}

function placeholders(value: string): string[] {
  return [...new Set([...value.matchAll(/\{\{(\w+)\}\}/g)].map(match => match[1]))].sort();
}

describe("Console i18n catalog", () => {
  it("keeps both locales on every typed message", () => {
    for (const message of Object.values(messages)) {
      for (const text of [...templates(message["zh-CN"]), ...templates(message.en)]) expect(text.trim()).not.toBe("");
    }
  });

  it("keeps retired personal ownership out of asset catalog and import messages", () => {
    const assetMessages = /^(?:marketplace\.|catalog\.marketplace|catalogLifecycle\.|agent\.agentAssetManagement\.|automation\.hub\.|mcp\.mcpConnectionCatalog\.|skill\.skillCreateDialog\.|skybot\.import\.|employee\.overview\.)/;
    const personalScope = /^(?:个人|Personal|Self|Visible only to you)$|仅自己可见|个人(?:资源|资产|定义|能力|草稿)|\bpersonal (?:resources?|assets?|definitions?|capabilit(?:y|ies)|drafts?)\b/i;
    const personalImport = /(?:创建|导入|保存)为个人\s*(?:MCP|Skill)|(?:created?|import(?:ed)?|saved?) as (?:a |an )?personal (?:MCP|skill)/i;
    for (const [key, message] of Object.entries(messages)) {
      if (!assetMessages.test(key)) continue;
      for (const value of [...templates(message["zh-CN"]), ...templates(message.en)]) {
        expect.soft(value, key).not.toMatch(personalScope);
        expect.soft(value, key).not.toMatch(personalImport);
      }
    }
  });

  // 助手（assistant）是当前的产品叫法；AgentBot / Agent Bot 是改名前的旧词，
  // 留在文案里会让同一个东西在界面上有两个名字。
  it("keeps the legacy AgentBot spelling out of the catalog", () => {
    for (const [key, message] of Object.entries(messages)) {
      for (const text of [...templates(message["zh-CN"]), ...templates(message.en)]) {
        expect(text, key).not.toMatch(/Agent ?Bot/i);
      }
    }
  });

  it("interpolates values and formats using the selected locale", () => {
    expect(translate("en", "shell.contextNavigation", { name: "Knowledge" })).toBe("Knowledge context navigation");
    expect(translate("zh-CN", "shell.contextNavigation", { name: "Knowledge" })).toBe("Knowledge 上下文导航");
    expect(formatNumber("en", 1234)).toBe("1,234");
  });

  it("uses unique catalog keys with matching interpolation fields in every locale and plural form", () => {
    const keys = messageCatalogs.flatMap(catalog => Object.keys(catalog));
    expect(new Set(keys).size).toBe(keys.length);
    for (const [key, message] of Object.entries(messages)) {
      const forms = [...templates(message["zh-CN"]), ...templates(message.en)];
      for (const form of forms) expect(placeholders(form), key).toEqual(placeholders(forms[0]));
      for (const form of templates(message.en)) expect(form, key).not.toMatch(/\p{Script=Han}/u);
    }
  });

  it("uses CLDR plural forms and treats interpolation values as opaque content", () => {
    expect(translate("en", "common.selectionCount", { count: 0 })).toBe("0 items selected");
    expect(translate("en", "common.selectionCount", { count: 1 })).toBe("1 item selected");
    expect(translate("en", "common.selectionCount", { count: 2 })).toBe("2 items selected");
    expect(translate("en", "common.selectionCount", { count: 1000 })).toBe("1,000 items selected");
    expect(translate("en", "knowledge.count", { count: 1 })).toBe("1 knowledge base");
    expect(translate("zh-CN", "common.selectionCount", { count: 1 })).toBe("已选择 1 项");
    expect(translate("en", "common.closeNamed", { name: "用户内容 {{count}} <script>" })).toBe("Close 用户内容 {{count}} <script>");
    expect(() => translate("en", "missing.key" as MessageKey)).toThrow("Unknown translation key");
  });

  it("formats dates and compact quantities with the selected locale and handles unavailable values", () => {
    const date = new Date("2026-10-08T08:00:00Z");
    const options = { timeZone: "UTC", month: "long", day: "numeric" } as const;
    expect(formatDateTime("en", date, options)).toBe("October 8");
    expect(formatDateTime("zh-CN", date, options)).toBe("10月8日");
    expect(formatNumber("en", 10000, { notation: "compact" })).toBe("10K");
    expect(formatNumber("zh-CN", 10000, { notation: "compact" })).toBe("1万");
    expect(formatDateTime("en", "invalid")).toBe("—");
    expect(formatNumber("en", NaN)).toBe("—");
  });
});
