import { describe, expect, it } from "vitest";
import { collectPublishedThreadPullRequests, collectThreadPullRequests, mergeProjectPullRequests, parsePullRequestURL } from "./project-pull-requests";
import type { ChatConversationEvent, ChatConversationMessage } from "./types";

const message = (text: string, role: ChatConversationMessage["role"] = "assistant"): ChatConversationMessage => ({
  id: "message", conversationId: "thread", role, text, createdAt: "2026-10-29T00:00:00Z",
});

describe("会话 PR 关联", () => {
  const publication = (data = {}): ChatConversationEvent => ({ cursor: 1, sequence: 1, turnId: "turn", type: "thread.publication", occurredAt: "now", data: { threadId: "thread", title: "修复协议", provider: "github", number: 4, url: "https://github.com/a/b/pull/4", branch: "skybot/thread", baseBranch: "main", ...data } });
  it("正文未复述链接时仍从持久发布回执读取，不推断检查或合并状态", () => {
    const items = collectPublishedThreadPullRequests("thread", [publication(), publication()]);
    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({ title: "修复协议", sourceBranch: "skybot/thread", targetBranch: "main", status: "unknown", sourceThreadIds: ["thread"] });
    expect(mergeProjectPullRequests([items, collectThreadPullRequests("thread", [message("https://github.com/a/b/pull/4")])])).toEqual(items);
  });
  it.each([{ threadId: "foreign" }, { provider: "gitlab" }, { number: 5 }, { url: "javascript:alert(1)" }])("拒绝不匹配的发布证据 %j", data => {
    expect(collectPublishedThreadPullRequests("thread", [publication(data)])).toEqual([]);
  });
  it("规范化 GitHub 和嵌套 GitLab 地址，不把子页面当另一个 PR", () => {
    expect(parsePullRequestURL("https://github.com/Org/Repo/pull/123/files?diff=split#file")).toMatchObject({
      url: "https://github.com/org/repo/pull/123", repository: "org/repo", number: "123", status: "unknown",
    });
    expect(parsePullRequestURL("https://git.example.com/group/subgroup/repo/-/merge_requests/4/diffs")).toMatchObject({
      url: "https://git.example.com/group/subgroup/repo/-/merge_requests/4", provider: "gitlab",
    });
  });
  it.each(["javascript:alert(1)", "http://github.com/a/b/pull/1", "https://user:token@github.com/a/b/pull/1", "https://github.com/a/b/issues/1", "https://github.com/a/b/pull/0", "not a url", "https://github.com/a/b/pull/1/unknown"])("拒绝非 PR 资源和不安全地址 %s", value => {
    expect(parsePullRequestURL(value)).toBeNull();
  });
  it("保留 Markdown 逻辑标题，去重裸链接与带标点链接，不推断远端状态", () => {
    const items = collectThreadPullRequests("thread", [message("[修复协议转换](https://github.com/a/b/pull/4) 已完成检查。https://github.com/a/b/pull/4/files。"), message("系统提示 https://github.com/a/b/pull/5", "system")]);
    expect(items).toEqual([{ url: "https://github.com/a/b/pull/4", repository: "a/b", title: "修复协议转换", number: "4", provider: "github", status: "unknown", sourceThreadIds: ["thread"] }]);
  });
  it("同一链接保留所有来源且不修改输入", () => {
    const a = collectThreadPullRequests("active", [message("https://github.com/a/b/pull/4")]);
    const b = collectThreadPullRequests("archived", [message("https://github.com/a/b/pull/4#discussion")]);
    expect(mergeProjectPullRequests([a, b, a])[0].sourceThreadIds).toEqual(["active", "archived"]);
    expect(a[0].sourceThreadIds).toEqual(["active"]);
  });
});
