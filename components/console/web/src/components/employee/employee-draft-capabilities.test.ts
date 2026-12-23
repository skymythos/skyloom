import { expect, it } from "vitest";
import type { FusionManagedCapabilityRef } from "../../pages/fusion-managed-role";
import { mergeEmployeeCapabilities, proposalCapabilityRefs } from "./employee-draft-capabilities";

const ref = (kind: "skill" | "mcp", name: string, version = "1.0.0"): FusionManagedCapabilityRef => ({ kind, name, version, digest: `sha256:${"a".repeat(64)}` });

it("没有能力建议或格式不合法时忽略，空建议保留空数组", () => {
  for (const value of [undefined, null, {}, [null], [{ kind: "agent", name: "writer" }]]) expect(proposalCapabilityRefs(value)).toBeUndefined();
  expect(proposalCapabilityRefs([])).toEqual([]);
  expect(proposalCapabilityRefs([ref("skill", "writer")])).toEqual([ref("skill", "writer")]);
});

it("建议不替换手选版本、不重复加入，保留不同类型与其余能力", () => {
  const current = [ref("skill", "writer", "2.0.0"), ref("mcp", "docs")];
  const extra = ref("mcp", "writer");
  expect(mergeEmployeeCapabilities(current, [ref("skill", "writer"), ref("mcp", "docs"), extra, extra])).toEqual([...current, extra]);
  expect(current).toHaveLength(2);
});

it("同一资产改名时不重复加入，无匹配不改变手选能力", () => {
  const current = [{ ...ref("skill", "old-name"), assetId: "asset" }];
  expect(mergeEmployeeCapabilities(current, [{ ...ref("skill", "new-name"), assetId: "asset" }])).toEqual(current);
  expect(mergeEmployeeCapabilities(current, [])).toEqual(current);
});
