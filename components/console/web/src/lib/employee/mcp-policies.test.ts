import { expect, it } from "vitest";
import { readToolPolicies, splitToolPolicies, withToolPolicies } from "./mcp-policies";

const mcp = { kind: "mcp", assetId: "repo", name: "git", version: "2", digest: "sha256:a" } as const;
const skill = { ...mcp, kind: "skill" } as const;
const rules = { "mcp/repo@2": { merge: "ask", delete: "deny" } } as const;

it("round trips only the exact MCP binding and keeps the wire references clean", () => {
  const refs = [mcp, skill, { ...mcp, version: "1" }];
  const draft = withToolPolicies(refs, readToolPolicies(rules));
  expect(draft.map((ref) => ref.toolPolicies)).toEqual([rules["mcp/repo@2"], undefined, undefined]);
  expect(splitToolPolicies(draft)).toEqual({ capabilities: refs, mcpToolPolicies: rules });
});

it("distinguishes removal from a legacy update and supports references without asset IDs", () => {
  const legacy = { ...mcp, assetId: undefined };
  expect(withToolPolicies([legacy], { "mcp/git@2": { merge: "ask" } })[0].toolPolicies).toEqual({ merge: "ask" });
  expect(splitToolPolicies([mcp], rules)).toEqual({ capabilities: [mcp], mcpToolPolicies: {} });
  expect(splitToolPolicies([mcp])).not.toHaveProperty("mcpToolPolicies");
});
