import { describe, expect, it } from "vitest";
import type { MarketplaceAsset } from "./types";
import { personalEnvironmentPath, personalMCPConnectorPath, personalMCPRequirement, personalMCPRequirements } from "./personal-environment-requirements";
const asset = (parameterBindings: unknown, overrides: Partial<MarketplaceAsset> = {}): MarketplaceAsset => ({ id: "weather", kind: "mcp", name: "weather", displayName: "Weather", status: "active", releases: [], draft: { content: { mcpServers: { weather: { url: "https://example.test", parameterBindings } } }, revision: 2, updatedBy: "u", updatedAt: "now" }, ...overrides } as MarketplaceAsset);
describe("个人环境 MCP 引用投影", () => {
  it("汇总结构化引用、消费位置和敏感性，同一键去重", () => {
    const result = personalMCPRequirement(asset({ query: { token: { kind: "envRef", key: "WEATHER_TOKEN", secret: false } }, headers: { Authorization: { kind: "envRef", key: "WEATHER_TOKEN", secret: true } }, args: [{ kind: "envRef", key: "WEATHER_REGION", secret: false }] }));
    expect(result).toEqual({ id: "weather", name: "Weather", variables: [{ key: "WEATHER_REGION", secret: false, locations: ["Arg · 1"] }, { key: "WEATHER_TOKEN", secret: true, locations: ["Header · Authorization", "Query · token"] }] });
  });
  it("固定值不因名称外观产生关联，也不把能力定义中的值投影到个人环境", () => {
    const result = personalMCPRequirements([asset({ query: { value: { kind: "literal", value: "{{env.WEATHER_TOKEN}}", secret: true } } })]);
    expect(result).toEqual([]);
    expect(JSON.stringify(result)).not.toContain("{{env.");
  });
  it("当前保存定义优先于旧发布版，删除引用后不再报告旧依赖", () => {
    const result = personalMCPRequirement(asset({ query: { region: { kind: "envRef", key: "WEATHER_REGION" } } }, { latestVersion: "1.0.0", releases: [{ version: "1.0.0", content: { mcpServers: { weather: { url: "https://example.test", parameterBindings: { query: { token: { kind: "envRef", key: "OLD_TOKEN" } } } } } } }] as MarketplaceAsset["releases"] }));
    expect(result?.variables.map(variable => variable.key)).toEqual(["WEATHER_REGION"]);
    expect(personalMCPRequirements([asset({}, { status: "unpublished" })])).toEqual([]);
  });
  it("跳转只携带已编码的工作区与 MCP 身份", () => {
    expect(personalEnvironmentPath("workspace/a", "weather?id=1")).toBe("/w/workspace%2Fa/personal-environment?mcp=weather%3Fid%3D1");
    expect(personalMCPConnectorPath("workspace/a", "weather?id=1")).toBe("/w/workspace%2Fa/connectors?connector=mcp%3Aweather%3Fid%3D1");
  });
});
