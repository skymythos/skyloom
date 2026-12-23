import { expect, it } from "vitest";
import { mcpPersonalParameterLabels } from "./mcp-personal-parameter-labels";
it("个人凭据使用Header、环境变量和OAuth字段名展示，稳定键不参与展示", () => {
  expect(mcpPersonalParameterLabels({ mcpServers: { tools: { url: "https://example.test", headers: { Authorization: "Bearer {{artifact.HEADER_ID}}", "X-Tenant": "{{artifact.TENANT}}" }, env: { TOKEN: "{{artifact.TOKEN}}" }, auth: { type: "oauth", oauth: { clientId: "{{artifact.CLIENT_ID}}", clientSecret: "{{artifact.SECRET}}" } } } } })).toEqual({ HEADER_ID: "Authorization", TENANT: "X-Tenant", TOKEN: "TOKEN", CLIENT_ID: "OAuth Client ID", SECRET: "OAuth Client Secret" });
});
it("共享参数引用显示全部来源字段，常量不生成个人参数", () => {
  expect(mcpPersonalParameterLabels({ mcpServers: { tools: { url: "https://example.test", headers: { First: "{{artifact.KEY}}", Second: "{{artifact.KEY}}", Constant: "public" } } } })).toEqual({ KEY: "First / Second" });
});
