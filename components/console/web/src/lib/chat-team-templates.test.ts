import { expect, it } from "vitest";
import type { MarketplaceAsset, RoleAgentConversationState, RoleAgentRecommendation, RoleAgentSession } from "./types";
import {
  chatTeamCandidateKey,
  coalesceChatTeamMembers,
  createChatTeamStart,
  createChatTeamStartState,
  resolveChatTeamTemplate,
  type AvailableChatTeamMember,
} from "./chat-team-templates";

function asset(id: string, name: string, version = "1.0.0"): MarketplaceAsset {
  return {
    id, kind: "agent", name, displayName: name, scope: "workspace", status: "active", authorUserId: "u", maintainerUserIds: [], latestVersion: version, tagRevision: 1, revision: 1, createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z",
    releases: [{ id: `${id}@${version}`, assetId: id, version, scope: "workspace", content: { agentKind: "fusion_managed_role", schemaVersion: "v1", name, description: name, version, instructions: "work", capabilityRefs: [] }, digest: "sha256:asset", notes: "", publishedBy: "u", publishedAt: "2026-01-01T00:00:00Z" }],
  };
}

it("只从已发布且身份精确匹配的托管角色解析模板成员", () => {
  const result = resolveChatTeamTemplate("code-review", [
    asset("review", "reviewer"),
    asset("almost", "reviewer-helper"),
  ]);
  expect(result.members[0]).toMatchObject({ status: "available", assetId: "review", releaseVersion: "1.0.0" });
  const missing = resolveChatTeamTemplate("code-review", [asset("almost", "reviewer-helper")]);
  expect(missing.members[0]).toMatchObject({ status: "unavailable", reason: "no_matching_available_managed_role" });
});

function available(): AvailableChatTeamMember[] {
  return resolveChatTeamTemplate("code-review", [asset("review", "reviewer")]).members.filter((item): item is AvailableChatTeamMember => item.status === "available");
}

it("确认失败时不允许发送，已确认成员在重试中不重复请求", async () => {
  const selected = available();
  const state = createChatTeamStartState();
  const recommendation = { id: "r", revision: 1, status: "pending" } as RoleAgentRecommendation;
  const session = { id: "s", recommendationId: "r", status: "ready" } as RoleAgentSession;
  let decideCalls = 0;
  const api = {
    newIdempotencyKey: () => "stable-key",
    recommend: async () => recommendation,
    decide: async () => {
      decideCalls++;
      if (decideCalls === 1) throw new Error("network");
      return { recommendation: { ...recommendation, status: "confirmed" } as RoleAgentRecommendation, session };
    },
    getState: async () => ({ recommendations: [], sessions: [], events: [] }) as RoleAgentConversationState,
  };
  const first = await createChatTeamStart(selected, state, api);
  expect(first.canSend).toBe(false);
  expect(first.confirmed).toEqual([]);
  const second = await createChatTeamStart(selected, state, api);
  expect(second.canSend).toBe(true);
  expect(second.confirmed).toEqual([session]);
  expect(decideCalls).toBe(2);
});

it("不确定确认结果会读取权威状态，确认成功后允许发送", async () => {
  const selected = available();
  const state = createChatTeamStartState();
  const recommendation = { id: "r", revision: 1, status: "pending" } as RoleAgentRecommendation;
  const session = { id: "s", recommendationId: "r", status: "ready" } as RoleAgentSession;
  const result = await createChatTeamStart(selected, state, {
    newIdempotencyKey: () => "stable-key",
    recommend: async () => recommendation,
    decide: async () => { throw new Error("response lost"); },
    getState: async () => ({ recommendations: [{ ...recommendation, status: "confirmed" }], sessions: [session], events: [] }) as RoleAgentConversationState,
  });
  expect(result.canSend).toBe(true);
  expect(result.confirmed).toEqual([session]);
});

it("缓存成员已离开时阻止发送并重新走确认", async () => {
  const selected = available();
  const state = createChatTeamStartState();
  const recommendation = { id: "r", revision: 1, status: "pending" } as RoleAgentRecommendation;
  const joined = { id: "s", recommendationId: "r", status: "ready" } as RoleAgentSession;
  const left = { ...joined, status: "left" } as RoleAgentSession;
  let decideCalls = 0;
  const api = {
    newIdempotencyKey: () => "stable-key",
    recommend: async () => recommendation,
    decide: async () => {
      decideCalls++;
      if (decideCalls > 1) throw new Error("member left");
      return { recommendation: { ...recommendation, status: "confirmed" } as RoleAgentRecommendation, session: joined };
    },
    getState: async () => {
      return ({ recommendations: [{ ...recommendation, status: "confirmed" }], sessions: [left], events: [] }) as RoleAgentConversationState;
    },
  };
  expect((await createChatTeamStart(selected, state, api)).canSend).toBe(true);
  const result = await createChatTeamStart(selected, state, api);
  expect(result.canSend).toBe(false);
});

it("按稳定资产名称匹配已发布托管角色，不让中文内容名称覆盖身份", () => {
  const published = [
    ["fusion-architect", "Fusion 架构师"],
    ["fusion-developer", "Fusion 开发工程师"],
    ["fusion-code-reviewer", "Fusion 代码审查员（Code Review）"],
    ["fusion-qa-engineer", "Fusion 测试工程师"],
  ].map(([name, displayName]) => {
    const value = asset(name, name);
    value.displayName = displayName;
    value.releases[0].content = { ...(value.releases[0].content as object), name: displayName };
    return value;
  });
  expect(resolveChatTeamTemplate("feature-development", published).members.map(member => member.status)).toEqual([
    "available", "available", "available", "available",
  ]);
});

it("不使用发布内容名称冒充另一个资产身份，且排除未发布和停用资产", () => {
  const other = asset("other", "reviewer-helper");
  other.releases[0].content = { ...(other.releases[0].content as object), name: "reviewer" };
  const unpublished = asset("draft", "reviewer", "");
  const inactive: MarketplaceAsset = { ...asset("inactive", "reviewer"), status: "unpublished" };
  for (const candidate of [other, unpublished, inactive]) {
    expect(resolveChatTeamTemplate("code-review", [candidate]).members[0].status).toBe("unavailable");
  }
});

function tagged(id: string, declaredRoles: unknown): MarketplaceAsset {
  const value = asset(id, id);
  value.releases[0].content = { ...(value.releases[0].content as object), roles: declaredRoles };
  return value;
}

it("按发布角色匹配自定义名称，显式角色覆盖名称兼容", () => {
  expect(resolveChatTeamTemplate("code-review", [tagged("自定义研发助手", ["reviewer", "developer"])]).members[0].status).toBe("available");
  for (const roles of [[], ["developer"], null, "reviewer", ["unknown"], ["reviewer", "reviewer"]]) {
    expect(resolveChatTeamTemplate("code-review", [tagged("reviewer", roles)]).members[0].status).toBe("unavailable");
  }
});

it("多个候选显式选择资源身份，同一资源再次保存后使用当前快照，身份消失须重选", () => {
  const first = tagged("a", ["reviewer"]), second = tagged("b", ["reviewer"]);
  expect(resolveChatTeamTemplate("code-review", [first, second]).members[0]).toMatchObject({ status: "choice_required" });
  expect(resolveChatTeamTemplate("code-review", [first, second], { reviewer: "b" }).members[0]).toMatchObject({ status: "available", assetId: "b" });
  const newer = { ...second, latestVersion: "2.0.0", releases: [{ ...second.releases[0], version: "2.0.0" }] };
  for (const choice of ["b", "b@1.0.0"]) {
    expect(resolveChatTeamTemplate("code-review", [first], { reviewer: choice }).members[0].status).toBe("choice_required");
    const current = resolveChatTeamTemplate("code-review", [first, newer], { reviewer: choice }).members[0];
    expect(current).toMatchObject({ status: "available", assetId: "b", releaseVersion: "2.0.0" });
    if (current.status === "available") expect(chatTeamCandidateKey(current)).toBe("b");
  }
});

it("公共资源和工作区资源均可匹配，外部 Agent 不能借名称冒充托管角色", () => {
  const shared = { ...tagged("shared", ["reviewer"]), scope: "public" as const };
  expect(resolveChatTeamTemplate("code-review", [shared]).members[0]).toMatchObject({ status: "available", assetId: "shared" });
  const external = asset("external", "reviewer");
  external.releases[0].content = { agentKind: "external_a2a", url: "https://example.com/agent" };
  expect(resolveChatTeamTemplate("code-review", [external]).members[0].status).toBe("unavailable");
});

it("团队去重保留同一资源的不同运行快照", () => {
  const member = available()[0];
  expect(coalesceChatTeamMembers([member, { ...member, releaseVersion: "2.0.0" }])).toHaveLength(2);
});

it("只读取最新已发布内容，缺少发布详情不根据名称猜测", () => {
  const value = tagged("other", ["developer"]);
  value.draft = { content: { ...(value.releases[0].content as object), roles: ["reviewer"] } } as MarketplaceAsset["draft"];
  value.releases.push({ ...value.releases[0], version: "0.9.0", content: { ...(value.releases[0].content as object), roles: ["reviewer"] } });
  expect(resolveChatTeamTemplate("code-review", [value]).members[0].status).toBe("unavailable");
  expect(resolveChatTeamTemplate("code-review", [{ ...asset("r", "reviewer"), releases: [] }]).members[0].status).toBe("unavailable");
});

it("一个 Agent 承担两个角色时仅确认一次并合并分工", async () => {
  const members = resolveChatTeamTemplate("feature-development", [tagged("generalist", ["developer", "reviewer"])]).members.filter((m): m is AvailableChatTeamMember => m.status === "available");
  const calls: string[] = [];
  const recommendation = { id: "r", status: "pending" } as RoleAgentRecommendation;
  const result = await createChatTeamStart(members, createChatTeamStartState(), {
    newIdempotencyKey: () => "key",
    recommend: async (_id, _version, reason) => { calls.push(reason); return recommendation; },
    decide: async () => ({ recommendation: { ...recommendation, status: "confirmed" }, session: { id: "s", recommendationId: "r", status: "ready" } as RoleAgentSession }),
    getState: async () => ({ recommendations: [], sessions: [], events: [] }) as RoleAgentConversationState,
  });
  expect(calls).toHaveLength(1);
  expect(calls[0]).toContain("实现变更");
  expect(calls[0]).toContain("独立审查");
  expect(result.confirmed).toHaveLength(1);
  expect(result.canSend).toBe(true);
});
