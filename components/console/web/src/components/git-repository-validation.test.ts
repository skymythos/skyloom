import { expect, it } from "vitest";
import { gitRepositoryValidation, normalizeGitRepository } from "./git-repository-validation";
import type { GitConnector } from "../lib/types";
const connector = { id: "git", name: "Git", provider: "gitlab", baseUrl: "https://git.test/platform", enabled: true } as GitConnector;
it.each(["https://git.test/platform/group/sub/repo.git", "git@git.test:platform/group/sub/repo", "ssh://git@git.test:22/platform/group/sub/repo.git"])("支持真实host/安装路径及GitLab多级组并统一去重 %s", url => {
  expect(gitRepositoryValidation(connector, url)).toBeUndefined();
  expect(normalizeGitRepository(connector, url)?.key).toBe("git.test/platform/group/sub/repo");
});
it.each(["https://evil.test/platform/group/repo", "https://git.test:8443/platform/group/repo", "http://git.test/platform/group/repo", "https://git.test.evil/platform/group/repo"])("拒绝主机端口或协议不一致 %s", url => expect(gitRepositoryValidation(connector, url)).toBe("host"));
it.each(["https://git.test/group/repo", "https://git.test/platform/team/../repo", "https://git.test/platform/team/%2e%2e/repo", "https://git.test/platform/only", "https://git.test/platform/group//repo"])("拒绝安装路径不匹配或无效仓库路径 %s", url => expect(gitRepositoryValidation(connector, url)).toBe("path"));
it.each(["frontend", "https://user@git.test/platform/group/repo", "ssh://root@git.test/platform/group/repo", "ssh://git:secret@git.test/platform/group/repo", "ssh://git@git.test:2222/platform/group/repo", "https://git.test/platform/group/repo?ref=main", "https://git.test/platform/group/repo#main", "file:///repo"])("拒绝非完整地址或凭据查询参数 %s", url => expect(gitRepositoryValidation(connector, url)).toBe("invalid"));
it("GitHub只允许owner/repo，显式http自托管可用且https不能降级", () => {
  expect(gitRepositoryValidation({ ...connector, provider: "github" }, "https://git.test/platform/group/sub/repo")).toBe("path");
  expect(gitRepositoryValidation({ ...connector, baseUrl: "http://git.test:8080/platform" }, "http://git.test:8080/platform/group/repo")).toBeUndefined();
  expect(gitRepositoryValidation(connector, "")).toBe("required");
});
