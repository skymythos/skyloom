import { describe, expect, it } from "vitest";
import { isMCPParameterBindings, isMCPValueBinding, mcpEnvironmentKeys, mcpVariableKey, mcpVariablePrefix, mcpVariableSuffix, validMCPEnvironmentReference } from "./mcp-value-bindings";
import { mcpAssetEnvironmentVariables, mcpAssetVariables, readMCPAssetContent } from "./mcp-assets-api";

it("MCP稳定英文来源名决定只读namespace，suffix仅统一大小写不吞非法字符", () => {
  expect(mcpVariablePrefix("weather-mcp")).toBe("WEATHER_MCP_");
  expect(mcpVariableKey("weather-mcp", "api_key")).toBe("WEATHER_MCP_API_KEY");
  expect(mcpVariableSuffix("weather-mcp", "WEATHER_MCP_API_KEY")).toBe("API_KEY");
  expect(mcpVariableSuffix("weather-mcp", "GITHUB_MCP_TOKEN")).toBe("GITHUB_MCP_TOKEN");
  expect(mcpVariableKey("weather-mcp", "bad-key")).toBe("WEATHER_MCP_BAD-KEY");
  expect(mcpVariableKey("weather-mcp", " token ")).toBe("WEATHER_MCP_ TOKEN ");
  expect(mcpVariableKey("weather-mcp", "TOKEN")).not.toBe(mcpVariableKey("github-mcp", "TOKEN"));
  expect(mcpVariablePrefix("weather-mcp")).toBe(mcpVariablePrefix("weather_mcp"));
});

it.each(["", "WEATHER_MCP_", "GITHUB_MCP_TOKEN", "TOKEN", "WEATHER_MCP_bad", "WEATHER_MCP_BAD-KEY", "WEATHER_MCP_1TOKEN"])("拒绝非当前MCP的有效完整变量键：%s", key => {
  expect(validMCPEnvironmentReference(key, "weather-mcp")).toBe(false);
});

it("参数按显式kind读取，literal即便形似引用也不产生依赖", () => {
  const content = { mcpServers: { weather_mcp: { url: "https://weather.example.test", parameterBindings: { headers: { Tenant: { kind: "literal" as const, value: "{{env.UNTRUSTED}}" }, Authorization: { kind: "envRef" as const, key: "WEATHER_MCP_TOKEN" } }, query: { duplicate: { kind: "envRef" as const, key: "WEATHER_MCP_TOKEN" } }, args: [{ kind: "envRef" as const, key: "WEATHER_MCP_ARGUMENT" }] } } } };
  expect(readMCPAssetContent(content)).toBe(content);
  expect(mcpAssetEnvironmentVariables(content)).toEqual(["WEATHER_MCP_ARGUMENT", "WEATHER_MCP_TOKEN"]);
  expect(mcpAssetVariables(content)).toEqual([]);
  expect(mcpEnvironmentKeys()).toEqual([]);
});

it("只接受两种完整typed值来源，兼容读取旧string地图", () => {
  expect(isMCPValueBinding({ kind: "literal", value: "{{artifact.TOKEN}}", secret: true })).toBe(true);
  expect(isMCPValueBinding({ kind: "envRef", key: "DOCS_TOKEN" })).toBe(true);
  for (const value of [null, [], "{{env.KEY}}", { kind: "literal" }, { kind: "literal", value: 7 }, { kind: "envRef" }, { kind: "envRef", key: "DOCS_TOKEN", value: "smuggled" }, { kind: "literal", value: "fixed", secret: "false" }]) expect(isMCPValueBinding(value)).toBe(false);
  const legacy = { mcpServers: { docs: { url: "https://example.test", headers: { Authorization: "Bearer {{artifact.TOKEN}}" } } } };
  expect(readMCPAssetContent(legacy)).toBe(legacy);
  expect(mcpAssetVariables(legacy)).toEqual(["TOKEN"]);
  expect(mcpAssetEnvironmentVariables(legacy)).toEqual([]);
});

it.each([null, [], { headers: [] }, { unknown: {} }, { args: {} }, { env: { TOKEN: "{{env.TOKEN}}" } }])("拒绝非法parameterBindings：%s", parameterBindings => {
  expect(isMCPParameterBindings(parameterBindings)).toBe(false);
  expect(readMCPAssetContent({ mcpServers: { docs: { url: "https://example.test", parameterBindings } } })).toBeUndefined();
});
