import { describe, expect, it } from "vitest";
import { environmentVariableDrafts, newEnvironmentVariable, resolveVariableDraft, variableDraftIssues } from "./environment-variable-draft";
const literal = (key: string, value?: string) => ({ ...newEnvironmentVariable(key), binding: { kind: "literal" as const, value } });
const reference = (key: string, target: string) => ({
  ...newEnvironmentVariable(key),
  binding: { kind: "envRef" as const, key: target },
  secret: false,
});
describe("环境变量草稿", () => {
  it("环境变量只接受实际文本，不按引用外观进行插值", () => {
    const variables = [literal("TOKEN", "env.UNAVAILABLE")];
    expect(resolveVariableDraft("TOKEN", variables)).toEqual({ missing: [], secret: true });
    expect(variableDraftIssues(variables)).toEqual([]);
  });
  it("拒绝新增或修改引用，名称规则仍生效", () => {
    expect(variableDraftIssues([reference("ENTRY", "MISSING")])).toContainEqual({ key: "environment.bindings.actualValueRequired", values: { key: "ENTRY" } });
    expect(variableDraftIssues([literal("bad-key", "x")])).toContainEqual({ key: "environment.bindings.keyInvalid" });
    expect(variableDraftIssues([literal("TOKEN", "x"), literal("TOKEN", "y")])).toContainEqual({
      key: "environment.bindings.duplicate", values: { key: "TOKEN" },
    });
  });
  it("历史引用保持解析与敏感传递，保存只接受原样保留", () => {
    const current = [{ key: "ALIAS", binding: { kind: "envRef" as const, key: "TOKEN" }, secret: false, configured: true, revision: 2,
      resolution: { status: "resolved" as const, secret: true, missingKeys: [] } }];
    const drafts = [...environmentVariableDrafts(current), literal("TOKEN", "secret")];
    expect(resolveVariableDraft("ALIAS", drafts)).toEqual({ missing: [], secret: true });
    expect(variableDraftIssues(drafts, current)).toEqual([]);
    expect(variableDraftIssues([{ ...drafts[0], binding: { kind: "envRef", key: "OTHER" } }], current)).toContainEqual({
      key: "environment.bindings.actualValueRequired", values: { key: "ALIAS" },
    });
    expect(variableDraftIssues([{ ...drafts[0], secret: true }], current)).toContainEqual({
      key: "environment.bindings.actualValueRequired", values: { key: "ALIAS" },
    });
  });
  it("保留敏感literal时不把缺失的回显值当成空串，显式空串仍待补齐", () => {
    const saved = { ...literal("TOKEN"), revision: 3 };
    expect(resolveVariableDraft("TOKEN", [saved]).missing).toEqual([]);
    expect(resolveVariableDraft("TOKEN", [{ ...saved, binding: { kind: "literal", value: "" } }]).missing).toEqual(["TOKEN"]);
  });
  it("已保存的空敏感值仍显示待配置，不把安全投影省略值误认为已配置", () => {
    const variables = environmentVariableDrafts([
      {
        key: "TOKEN",
        binding: { kind: "literal" },
        secret: true,
        revision: 3,
        configured: true,
        resolution: { status: "missing", secret: true, missingKeys: ["TOKEN"] },
      },
    ]);
    expect(variables[0].binding).toEqual({ kind: "literal" });
    expect(resolveVariableDraft("TOKEN", variables).missing).toEqual(["TOKEN"]);
  });
});
