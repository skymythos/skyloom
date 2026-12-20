import type { MessageKey, Translator } from "../lib/i18n";

/** 与服务端一致，从 HTTPS / SSH / SCP 地址保留仓库原名及大小写。 */
export function repositoryDirectory(url: string): string {
  try { return decodeURIComponent(url.replace(/\/+$/, "").split(/[/:]/).pop() ?? "").replace(/\.git$/, ""); }
  catch { return ""; }
}

/** 新输入只接受单个名称；历史任务可保留系统生成的隔离父目录。 */
export function repositoryDirectoryIssue(value: string, allowNested = false): MessageKey | undefined {
  if (!value) return "gitRepositories.directory.error.required";
  const parts = value.split("/");
  if (parts.length > 1 && !(allowNested && parts.length === 2 && /^repo-[0-9a-f]{16}$/.test(parts[0]))) return "gitRepositories.directory.error.path";
  const name = parts.at(-1)!;
  if (name.length > 128) return "gitRepositories.directory.error.length";
  if ([".", "..", ".git", ".fusion"].includes(name)) return "gitRepositories.directory.error.reserved";
  if (!/^[a-zA-Z0-9._-]{1,128}$/.test(name)) return "gitRepositories.directory.error.characters";
  return undefined;
}

export function repositoryDirectoryError(value: string, t: Translator, allowNested = false): string {
  const issue = repositoryDirectoryIssue(value, allowNested);
  return issue ? t(issue) : "";
}
