import type { GitConnector } from "../lib/types";

export type GitRepositoryError = "required" | "invalid" | "host" | "path";
export type NormalizedGitRepository = { repositoryUrl: string; fullName: string; key: string };

/** 仅验证可解释的地址结构；权限、存在性和最终规范仓库名由服务端验证。 */
export function gitRepositoryValidation(connector: GitConnector, value: string): GitRepositoryError | undefined {
  return parseGitRepository(connector, value).error;
}

export function normalizeGitRepository(connector: GitConnector, value: string): NormalizedGitRepository | undefined {
  return parseGitRepository(connector, value).repository;
}

function parseGitRepository(connector: GitConnector, input: string): { error?: GitRepositoryError; repository?: NormalizedGitRepository } {
  const value = input.trim();
  if (!value) return { error: "required" };
  try {
    const base = new URL(connector.baseUrl);
    const parsed = parseReference(value);
    if (!parsed.url) return { error: parsed.error };
    if (!matchesAuthority(base, parsed.url)) return { error: "host" };
    const fullName = repositoryFullName(connector, base, parsed.url);
    if (!fullName) return { error: "path" };
    const basePath = decodeURIComponent(base.pathname).replace(/^\/+|\/+$/g, "");
    return { repository: { repositoryUrl: value, fullName, key: `${base.host.toLowerCase()}/${basePath}/${fullName.toLowerCase()}` } };
  } catch { return { error: "invalid" }; }
}

function parseReference(value: string): { url?: URL; error?: GitRepositoryError } {
  if (value.length > 4096 || /[\s\u0000-\u001f\\]/.test(value)) return { error: "invalid" };
  const reference = value.startsWith("git@") && !value.includes("://") ? value.replace(/^git@([^:]+):(.+)$/, "ssh://git@$1/$2") : value;
  const rawSegments = decodeURIComponent(reference.replace(/^[^:]+:\/\/[^/]+/, "")).split("/");
  if (rawSegments.some(part => part === "." || part === "..")) return { error: "path" };
  const url = new URL(reference);
  if (url.search || url.hash || value.includes("?") || value.includes("#") || url.password || !allowedProtocol(url)) return { error: "invalid" };
  return { url };
}

function allowedProtocol(url: URL) {
  if (url.protocol === "ssh:") return url.username === "git" && (!url.port || url.port === "22");
  return ["https:", "http:"].includes(url.protocol) && !url.username;
}

function matchesAuthority(base: URL, url: URL) {
  const ssh = url.protocol === "ssh:";
  const scheme = ssh ? "https:" : url.protocol;
  const authority = ssh ? url.hostname.toLowerCase() : url.host.toLowerCase();
  return scheme === base.protocol && authority === base.host.toLowerCase();
}

function repositoryFullName(connector: GitConnector, base: URL, url: URL) {
  const rawPath = decodeURIComponent(url.pathname).replace(/^\/+|\/+$/g, "").replace(/\.git$/, "");
  const basePath = decodeURIComponent(base.pathname).replace(/^\/+|\/+$/g, "");
  if (basePath && !rawPath.startsWith(`${basePath}/`)) return undefined;
  const fullName = basePath ? rawPath.slice(basePath.length + 1) : rawPath;
  const segments = fullName.split("/");
  if (fullName.length > 512 || segments.length < 2 || connector.provider === "github" && segments.length !== 2) return undefined;
  if (segments.some(part => !part || part === "." || part === ".." || /[\\?#\u0000]/.test(part))) return undefined;
  return fullName;
}
