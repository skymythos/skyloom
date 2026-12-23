import { describe, expect, it } from "vitest";
import { ClientDraftScope } from "./client-draft-scope";
import { newEnvironmentVariable } from "./environment-variable-draft";
import { personalEnvironmentDraftStore } from "./personal-environment-drafts";

const draft = (value = "private-value") => ({ ...newEnvironmentVariable("TOKEN"), binding: { kind: "literal" as const, value } });
describe("个人环境内存草稿", () => {
  it("同一身份同一环境跨入口共享，用户和工作区隔离", () => {
    const scope = new ClientDraftScope("alice", "w1");
    const store = personalEnvironmentDraftStore(scope, "alice", "personal-alice");
    store.update("TOKEN", draft());
    expect(personalEnvironmentDraftStore(scope, "alice", "personal-alice").snapshot().TOKEN.binding).toEqual({ kind: "literal", value: "private-value" });
    expect(personalEnvironmentDraftStore(scope, "bob", "personal-bob").snapshot()).toEqual({});
    expect(personalEnvironmentDraftStore(new ClientDraftScope("alice", "w2"), "alice", "personal-alice").snapshot()).toEqual({});
  });
  it("退出或撤权清理所有输入，并拒绝失效后的更新", () => {
    const scope = new ClientDraftScope("alice", "w1");
    const store = personalEnvironmentDraftStore(scope, "alice", "personal-alice");
    store.update("TOKEN", draft());
    scope.clear();
    expect(store.snapshot()).toEqual({});
    store.update("TOKEN", draft("late-value"));
    expect(store.snapshot()).toEqual({});
    scope.activate();
    expect(personalEnvironmentDraftStore(scope, "alice", "personal-alice").snapshot()).toEqual({});
  });
  it("只清理原提交的草稿，晚到结果不覆盖新的输入", () => {
    const scope = new ClientDraftScope("alice", "w1");
    const store = personalEnvironmentDraftStore(scope, "alice", "personal-alice");
    const submitted = draft();
    store.update("TOKEN", submitted);
    store.update("TOKEN", draft("new-value"));
    store.submitted({ TOKEN: submitted });
    expect(store.snapshot().TOKEN.binding).toEqual({ kind: "literal", value: "new-value" });
    store.submitted(store.snapshot());
    expect(store.snapshot()).toEqual({});
  });
});
