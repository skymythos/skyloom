import type { MCPAssetContent } from "../lib/mcp-assets-api";

/** 用来源字段名标识个人凭据，存储键仍保持稳定。 */
export function mcpPersonalParameterLabels(content: MCPAssetContent): Record<string, string> {
  const labels: Record<string, string> = {};
  for (const source of Object.values(content.mcpServers)) {
    const fields = { ...source.headers, ...source.query, ...source.env, ...(source.auth?.oauth?.clientId ? { "OAuth Client ID": source.auth.oauth.clientId } : {}), ...(source.auth?.oauth?.clientSecret ? { "OAuth Client Secret": source.auth.oauth.clientSecret } : {}) };
    for (const [name, value] of Object.entries(fields)) {
      for (const match of value.matchAll(/\{\{artifact\.([A-Z][A-Z0-9_]{0,127})\}\}/g)) labels[match[1]] = labels[match[1]] ? `${labels[match[1]]} / ${name}` : name;
    }
  }
  return labels;
}
