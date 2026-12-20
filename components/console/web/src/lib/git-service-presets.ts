import type { GitConnector } from "./types";

// API 地址只作为预设；管理员的显式覆盖在修改站点地址时保留。
export function gitServiceAPIURL(provider: GitConnector["provider"], baseUrl: string): string {
  let base = baseUrl.trim().replace(/\/+$/, "");
  try { base = new URL(base).toString().replace(/\/+$/, ""); } catch { /* 输入未完成时保留草稿，提交由表单和服务器校验。 */ }
  if (provider === "github" && base === "https://github.com") return "https://api.github.com";
  return `${base}${provider === "github" ? "/api/v3" : "/api/v4"}`;
}

export function updateGitServiceURL(connector: GitConnector, baseUrl: string): GitConnector {
  const usesPreset = connector.apiBaseUrl === gitServiceAPIURL(connector.provider, connector.baseUrl);
  return { ...connector, baseUrl, apiBaseUrl: usesPreset ? gitServiceAPIURL(connector.provider, baseUrl) : connector.apiBaseUrl };
}

export function updateGitServiceProvider(connector: GitConnector, provider: GitConnector["provider"]): GitConnector {
  const publicSite = ["https://github.com", "https://gitlab.com"].includes(connector.baseUrl);
  const baseUrl = publicSite ? provider === "github" ? "https://github.com" : "https://gitlab.com" : connector.baseUrl;
  const defaultName = ["", "GitHub", "GitLab.com"].includes(connector.name);
  return { ...connector, provider, baseUrl, name: defaultName ? provider === "github" ? "GitHub" : "GitLab.com" : connector.name, apiBaseUrl: gitServiceAPIURL(provider, baseUrl) };
}
