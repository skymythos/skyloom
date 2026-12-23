import { describe, expect, it } from "vitest";
import { parseAgentDefinition, stringifyAgentDefinition } from "./agent-definition-format";

describe("Agent 定义 YAML 格式", () => {
  it("解析 YAML 与兼容的旧 JSON，并以 YAML 格式输出", () => {
    expect(parseAgentDefinition("kind: agent\ncontent:\n  roles: []\n")).toEqual({ kind: "agent", content: { roles: [] } });
    expect(parseAgentDefinition('{"kind":"agent","content":{"roles":[]}}')).toEqual({ kind: "agent", content: { roles: [] } });
    expect(stringifyAgentDefinition({ kind: "agent", content: { roles: [] } })).toContain("kind: agent");
  });

  it("拒绝多文档、重复键、alias、非法根和非有限数", () => {
    expect(() => parseAgentDefinition("kind: agent\n---\nkind: agent\n")).toThrow("agent.agentDefinitionFormat.theAgentDefinitionMustBeASingleYamlOr");
    expect(() => parseAgentDefinition("kind: agent\nkind: other\n")).toThrow();
    expect(() => parseAgentDefinition("base: &role { name: reviewer }\ncontent: *role\n")).toThrow("agent.agentDefinitionFormat.yamlAliasesAreNotSupportedInAgentDefinitions");
    expect(parseAgentDefinition("kind: agent\ncontent: null\n")).toEqual({ kind: "agent", content: null });
    expect(() => parseAgentDefinition("[]\n")).toThrow("agent.agentDefinitionFormat.theAgentDefinitionMustBeAnObjectAndCannot");
    expect(() => parseAgentDefinition("kind: .nan\n")).toThrow("agent.agentDefinitionFormat.nanAndInfinityAreNotSupportedInAgentDefinitions");
  });
});

 it("批量输入同样严格解析，不以 JSON.parse 回退绕过重复键校验", () => {
  expect(parseAgentDefinition('[{"kind":"agent"}]', { allowArray: true })).toEqual([{ kind: "agent" }]);
  expect(parseAgentDefinition('- kind: agent\n', { allowArray: true })).toEqual([{ kind: "agent" }]);
  expect(() => parseAgentDefinition('[{"kind":"agent","kind":"other"}]', { allowArray: true })).toThrow();
});
