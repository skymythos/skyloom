import { expect, it } from "vitest";
import { clearSubmittedValue, connectorDraftDirty, connectorDraftKey } from "./connector-drafts";

it("草稿绑定区分类型、资源、发布版本和环境", () => {
  const keys = [connectorDraftKey("git", "a"), connectorDraftKey("mcp", "a", "1.0.0", "default"), connectorDraftKey("mcp", "a", "1.0.0", "staging"), connectorDraftKey("mcp", "a", "2.0.0", "default")];
  expect(new Set(keys).size).toBe(4);
});

it("工具集合恢复原选项后不产生未保存提示，清空全部工具仍是修改", () => {
  expect(connectorDraftDirty({ values: {}, tools: { selected: ["b", "a"], baseline: ["a", "b"] } })).toBe(false);
  expect(connectorDraftDirty({ values: {}, tools: { selected: [], baseline: ["a"] } })).toBe(true);
});

it("成功仅清提交值，保留晚到响应之前产生的新草稿", () => {
  const draft = { values: { token: "newer", other: "draft" } };
  expect(clearSubmittedValue(draft, "token", "submitted")).toBe(draft);
  expect(clearSubmittedValue(draft, "token", "newer").values).toEqual({ token: "", other: "draft" });
});
