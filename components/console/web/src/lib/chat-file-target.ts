import type { ConversationFile, ConversationFileScope } from "./types";

export interface ChatFileTarget { path: string; startLine?: number; endLine?: number }
export interface ChatFileTargetContext {
  rootPath?: string;
  repositories: { path: string }[];
  files?: Partial<Record<ConversationFileScope, ConversationFile[]>>;
}
export type ResolvedChatFileTarget = ChatFileTarget & { scope: ConversationFileScope };
const scopes = ["inputs", "repositories", "artifacts", "project"] as const;
const plainFiles = /^(?:Dockerfile(?:\.[\w-]+)?|Makefile|GNUmakefile|Containerfile|README|LICENSE|COPYING|NOTICE|Procfile|Gemfile|Rakefile|Justfile|go\.mod|go\.sum)$/i;

const quotedExtensionFile = /^[\p{L}\p{N}_.()（）-]+(?:\s+[\p{L}\p{N}_.()（）-]+)*\.[\p{L}][\p{L}\p{N}_.-]*$/u;
const shellCommandPrefix = /^(?:cat|ls|ll|cd|cp|mv|rm|mkdir|rmdir|touch|head|tail|less|more|grep|rg|ag|fd|find|sed|awk|cut|sort|uniq|wc|diff|patch|git|gh|npm|npx|pnpm|yarn|bun|node|deno|python|python3|pip|uv|go|cargo|rustc|make|cmake|bash|sh|zsh|fish|curl|wget|chmod|chown|tar|zip|unzip|docker|kubectl|helm|ssh|scp|rsync|vim|vi|nvim|nano|code|open|echo|printf|export|source|env|sudo|which|whereis|file|stat|du|df|ps|kill|test|vitest|jest|pytest|tsc|eslint|prettier)\s+/i;
const containerRootPrefixes = ["/workspace/", "/app/", "/workdir/", "/root/workspace/", "/home/sandbox/"] as const;

function hasAllowedQuotedPath(path: string): boolean {
  if (/[\\\x00-\x1f<>"'`|;&$!?*{}[\]#:%=]/u.test(path) || path.startsWith("//") || path.startsWith("~")) return false;
  if (!path.includes(" ")) return true;
  if (path.startsWith("/") || scopes.some(scope => path.startsWith(`${scope}/`)) || !path.includes("/")) return true;
  return !shellCommandPrefix.test(path);
}

/** 只接受独立的文件引用，命令、URL 和越界路径继续作为普通正文显示。 */
export function parseChatFileTarget(value: string, options?: { quoted?: boolean }): ChatFileTarget | undefined {
  if (!value || value !== value.trim() || value.length > 4096) return;
  const match = value.match(/^(.*?)(?:#L([1-9]\d*)(?:-L?([1-9]\d*))?|:L?([1-9]\d*)(?::[1-9]\d*)?(?:-L?([1-9]\d*))?)?$/);
  if (!match) return;
  const path = match[1].replace(/^\.\//, "").trim();
  if (!path || path !== match[1].replace(/^\.\//, "")) return;
  if (options?.quoted ? !hasAllowedQuotedPath(path) : /[\s\\\x00-\x1f<>"'`|;&$!?*{}[\]#:%=]/u.test(path) || path.startsWith("//") || path.startsWith("~")) return;
  const segments = path.replace(/^\//, "").split("/");
  if (segments.some(part => !part || part !== part.trim() || part === "." || part === "..") || segments[0].startsWith("-")) return;
  const name = segments.at(-1)!;
  const nameValid = options?.quoted
    ? plainFiles.test(name) || /^\.[\p{L}\p{N}_-][\p{L}\p{N}_.-]*$/u.test(name) || quotedExtensionFile.test(name)
    : plainFiles.test(name) || /^\.[\p{L}\p{N}_-][\p{L}\p{N}_.-]*$/u.test(name) || /^[\p{L}\p{N}_.()（）-]+\.[\p{L}][\p{L}\p{N}_.-]*$/u.test(name);
  if (!nameValid) return;
  const startLine = Number(match[2] ?? match[4]) || undefined;
  const endLine = Number(match[3] ?? match[5]) || startLine;
  if (startLine && (!Number.isSafeInteger(startLine) || !Number.isSafeInteger(endLine) || endLine! < startLine)) return;
  return { path, ...(startLine ? { startLine, endLine } : {}) };
}

/** 使用当前会话的实际目录消除歧义；同名仓库文件不按数组顺序猜测。 */
export function resolveChatFileTarget(target: ChatFileTarget, context: ChatFileTargetContext): ResolvedChatFileTarget | undefined {
  let path = target.path;
  const absolute = path.startsWith("/");
  let matchedRoot = false;
  let matchedScopeSegment = false;
  if (absolute) {
    const root = context.rootPath?.replace(/\/+$/, "");
    if (root && path.startsWith(`${root}/`)) {
      path = path.slice(root.length + 1);
      matchedRoot = true;
    } else {
      const scopeMatch = path.match(/^\/(?:.+\/)?(artifacts|inputs|repositories)\/(.+)$/);
      if (scopeMatch) {
        path = `${scopeMatch[1]}/${scopeMatch[2]}`;
        matchedScopeSegment = true;
      } else {
        const containerPrefix = containerRootPrefixes.find(
          (prefix) => path.startsWith(prefix) && (!root || !`${root}/`.startsWith(prefix)),
        );
        if (!containerPrefix) return;
        path = path.slice(containerPrefix.length);
      }
    }
  }
  const explicitScope = scopes.find(scope => path.startsWith(`${scope}/`));
  const scopedPath = explicitScope ? path.slice(explicitScope.length + 1) : path;
  const result = (scope: ConversationFileScope, filePath: string): ResolvedChatFileTarget => ({ ...target, scope, path: filePath });
  const contains = (scope: ConversationFileScope, filePath: string) => context.files?.[scope]?.some(file => file.kind === "file" && file.path === filePath);
  const canonical = (scope: ConversationFileScope, filePath: string) => {
    const nested = scope === "project" ? scopes.find(item => item !== "project" && filePath.startsWith(`${item}/`)) : undefined;
    return nested ? result(nested, filePath.slice(nested.length + 1)) : result(scope, filePath);
  };
  // 绝对路径已携带根目录或显式目录身份时直接落位；仅通过容器根前缀剥离的路径继续按会话文件/仓库兜底定位。
  if (matchedRoot || matchedScopeSegment) return explicitScope ? result(explicitScope, scopedPath) : result("project", path);
  const repositoryPaths = context.repositories.map(repository => path.startsWith(`${repository.path}/`) ? path : `${repository.path}/${path}`);
  const repositoryMatches = explicitScope === "repositories" ? [] : [...new Set(repositoryPaths)].filter(filePath => contains("repositories", filePath) || contains("project", `repositories/${filePath}`));
  if (repositoryMatches.length > 1) return;
  if (repositoryMatches.length === 1) return result("repositories", repositoryMatches[0]);
  if (explicitScope) return result(explicitScope, scopedPath);
  const matches = new Map<string, ResolvedChatFileTarget>();
  for (const scope of scopes) {
    if (contains(scope, path)) {
      const file = canonical(scope, path);
      matches.set(`${file.scope}/${file.path}`, file);
    }
  }
  if (matches.size > 1) return;
  if (matches.size === 1) return [...matches.values()][0];
  if (context.repositories.length === 1) return result("repositories", repositoryPaths[0]);
  if (context.repositories.length === 0 && context.rootPath) return result("project", path);
}
