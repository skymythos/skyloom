import { expect, it } from "vitest";
import { translate } from "../lib/i18n";
import { repositoryDirectory, repositoryDirectoryError, repositoryDirectoryIssue } from "./repository-directory";

it.each([
  ["https://github.com/Owner/.github.git", ".github"],
  ["git@github.com:Owner/_Repo.git", "_Repo"],
  ["ssh://git@github.com/Owner/-Repo.git", "-Repo"],
  ["https://git.example.com/team/MaaS-SSO.git/", "MaaS-SSO"],
  ["https://git.example.com/team/repo.git.git", "repo.git"],
  ["https://git.example.com/team/%2Egithub.git", ".github"],
  ["https://git.example.com/team/%FF.git", ""],
])("默认目录与后端 URL 解析一致：%s", (url, name) => expect(repositoryDirectory(url)).toBe(name));

it.each([".github", "_Repo", "-Repo", "MaaS-SSO", ".GIT", "a".repeat(128)])("允许合法原名 %s", name => expect(repositoryDirectoryIssue(name)).toBeUndefined());
it.each(["", ".", "..", ".git", ".fusion", " a", "a ", "a b", "a\\b", "../escape", "a/b", "a\n", "a\0", "中文", "a".repeat(129)])("拒绝非法自定义名 %s", name => expect(repositoryDirectoryIssue(name)).toBeTruthy());
it("历史路径仅允许安全的系统父段，叶名称仍须校验", () => {
  expect(repositoryDirectoryIssue("repo-0123456789abcdef/.github", true)).toBeUndefined();
  for (const name of ["repo-0123456789abcdef/.git", "repo-0123456789abcdef/", "repo-0123456789abcdef/a/b", "other/repo", "repo-0123/repo"]) expect(repositoryDirectoryIssue(name, true)).toBeTruthy();
  expect(repositoryDirectoryIssue("repo-0123456789abcdef/MyRepo")).toBeTruthy();
  expect(repositoryDirectoryError(".git", (key, values) => translate("en", key, values))).toContain("cannot be");
  expect(repositoryDirectoryError(".github", (key, values) => translate("zh-CN", key, values))).toBe("");
});
