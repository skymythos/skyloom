import { expect, it } from "vitest";
import { currentTemplateDefinition } from "./template-definition";

it("keeps source workspaces and exact version/digest pairs when importing a Flow", () => {
  const source = { metadata: { name: "review-flow", version: "1.0.0" }, spec: { worknodes: [{ id: "review", template: { name: "review", workspaceId: "source-workspace", version: "1.0.0", digest: "a".repeat(64) }, inputs: { task: "input.task" } }] } };
  const saved = currentTemplateDefinition(source);
  expect(saved).toEqual({ metadata: { name: "review-flow" }, spec: { worknodes: [{ id: "review", template: { name: "review", workspaceId: "source-workspace", version: "1.0.0", digest: "a".repeat(64) }, inputs: { task: "input.task" } }] } });
  expect(source.metadata.version).toBe("1.0.0");
  expect(source.spec.worknodes[0].template.version).toBe("1.0.0");
});


it("preserves floating WorkNode references without inventing a version or digest", () => {
  const source = { metadata: { name: "floating", version: "1.0.0" }, spec: { worknodes: [{ id: "review", template: { name: "review", workspaceId: "source-workspace" } }] } };
  expect(currentTemplateDefinition(source)).toEqual({ metadata: { name: "floating" }, spec: source.spec });
  expect(source.metadata.version).toBe("1.0.0");
});
