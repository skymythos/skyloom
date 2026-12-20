import { expect, it } from "vitest";
import { projectResourceSpec } from "./platform-resource-spec";

it("Flow 对账按服务端模板与空输出规则投影，保留有语义差异", () => {
  const submitted = { title: " Example ", description: "  ", worknodes: [{ id: "review", title: "Review", template: { name: "review" }, model: "ignored", outputs: [] }] };
  const saved = { title: "Example", worknodes: [{ id: "review", title: "Review", kind: "template", template: { name: "review", version: "latest" }, model: "", outputs: null }] };
  expect(projectResourceSpec("flow", submitted)).toEqual(projectResourceSpec("flow", saved));
  expect(projectResourceSpec("flow", { ...submitted, title: "Different" })).not.toEqual(projectResourceSpec("flow", saved));
});
it("WorkNode 对账只忽略正式 API 的空字段，不忽略员工或超时", () => {
  const spec = { title: "Example", employee: { id: "e1" }, agentRuntime: "", timeout: "45 min", skills: [], mcp: [] };
  expect(projectResourceSpec("worknode", spec)).toEqual(projectResourceSpec("worknode", { title: "Example", employee: { id: "e1" }, timeout: "45 min", skills: [], mcp: [] }));
  expect(projectResourceSpec("worknode", spec)).not.toEqual(projectResourceSpec("worknode", { ...spec, employee: { id: "e2" } }));
});
