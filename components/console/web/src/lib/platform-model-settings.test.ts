import { describe, expect, it } from "vitest";
import { platformModelSettingsSection, retainsMaaSSettingsDraft, retainsPlatformModelDraft } from "./platform-model-settings";

describe("MaaS 服务解析和保活", () => {
  it.each(["platform-embedding", "platform-knowledge-models", "knowledge-models", "platform-knowledge"])("从%s进入语言模型页跨越组件，不能绕过草稿保护", section => {
    expect(retainsMaaSSettingsDraft({ pathname: "/w/one/settings", search: `?section=${section}` }, { pathname: "/w/one/settings", search: "?section=platform-ai-gateway" })).toBe(false);
  });
  it("MaaS的URL页签与网关身份变化保留同作用域的连接和模型草稿", () => {
    expect(retainsMaaSSettingsDraft(
      { pathname: "/w/one/settings", search: "?section=platform-ai-gateway&gateway=llm&gatewayTab=models&gatewayId=first" },
      { pathname: "/w/one/settings", search: "?section=platform-ai-gateway&gateway=voice&gatewayTab=connections&gatewayId=second" },
    )).toBe(true);
  });
  it.each([
    ["/w/two/settings", "?section=platform-voice"], ["/w/one/settings", "?section=platform-chat-agent"],
    ["/w/one/settings", "?section=platform-voice&organization=other"], ["/w/one/settings", "?section=platform-voice&targetWorkspace=other"],
  ])("离开 MaaS 作用域到 %s%s 不能绕过草稿保护", (pathname, search) => {
    expect(retainsMaaSSettingsDraft({ pathname: "/w/one/settings", search: "?section=platform-ai-gateway" }, { pathname, search })).toBe(false);
  });
});

describe("平台模型设置的草稿作用域", () => {
  it.each([
    ["platform-ai-gateway", "gateway"], ["platform-llm", "gateway"], ["platform-chat-agent", "chat-agent"],
    ["platform-memory", "memory"], ["platform-agent-cli", "agent-cli"],
  ])("解析 %s 的独立设置视图", (slug, section) => {
    expect(platformModelSettingsSection(`?section=${slug}`)).toBe(section);
  });

  it("同一路径与作用域内的菜单切换保留草稿", () => {
    expect(retainsPlatformModelDraft({ pathname: "/w/one/settings", search: "?section=platform-chat-agent" }, { pathname: "/w/one/settings", search: "?section=platform-memory" })).toBe(true);
  });

  it.each(["?section=platform-embedding", "?section=platform-knowledge-models", "?section=knowledge-models", "?section=platform-knowledge&knowledgeTab=embedding", "?section=platform-ai-gateway&gateway=embedding"])("进入知识库配置%s不能当成语言模型内部保活", search => {
    expect(retainsPlatformModelDraft({ pathname: "/w/one/settings", search: "?section=platform-ai-gateway" }, { pathname: "/w/one/settings", search })).toBe(false);
  });
  it.each(["?section=platform-voice", "?section=platform-ai-gateway&gateway=voice"])("旧语言模型链接%s仍保留同组件草稿", search => {
    expect(retainsPlatformModelDraft({ pathname: "/w/one/settings", search: "?section=platform-ai-gateway" }, { pathname: "/w/one/settings", search })).toBe(true);
  });

  it.each([
    ["platform-ai-gateway", "platform-chat-agent"], ["platform-llm", "platform-agent-cli"],
    ["platform-knowledge-models", "platform-memory"], ["platform-chat-agent", "platform-ai-gateway"],
    ["platform-memory", "platform-llm"], ["platform-agent-cli", "knowledge-models"],
  ])("%s 到 %s 跨组件切换必须触发草稿保护", (current, next) => {
    expect(retainsPlatformModelDraft({ pathname: "/w/one/settings", search: `?section=${current}` }, { pathname: "/w/one/settings", search: `?section=${next}` })).toBe(false);
  });

  it.each([
    ["platform-chat-agent", "platform-memory"], ["platform-memory", "platform-agent-cli"],
    ["platform-agent-cli", "platform-chat-agent"],
  ])("%s 到 %s 同组件切换继续保留草稿", (current, next) => {
    expect(retainsPlatformModelDraft({ pathname: "/w/one/settings", search: `?section=${current}` }, { pathname: "/w/one/settings", search: `?section=${next}` })).toBe(true);
  });

  it("无 Memory 权限的身份不能以保活规则绕过离开保护", () => {
    const current = { pathname: "/w/one/settings", search: "?section=platform-chat-agent" };
    expect(retainsPlatformModelDraft(current, { ...current, search: "?section=platform-memory" }, false)).toBe(false);
    expect(retainsPlatformModelDraft(current, { ...current, search: "?section=platform-agent-cli" }, false)).toBe(true);
  });

  it.each([
    ["/w/two/settings", "?section=platform-memory"],
    ["/w/one/settings", "?section=platform-git"],
    ["/w/one/settings", "?section=platform-memory&organization=other"],
    ["/w/one/settings", "?section=platform-memory&targetWorkspace=other"],
  ])("离开草稿作用域到 %s%s 时不能绕过保护", (pathname, search) => {
    expect(retainsPlatformModelDraft({ pathname: "/w/one/settings", search: "?section=platform-chat-agent" }, { pathname, search })).toBe(false);
  });
});
