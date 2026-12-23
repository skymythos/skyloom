// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { CapabilityPicker } from "./capabilities/capability-picker";
import { directCapabilityRefs, directCapabilityValues } from "./capability-multi-select";
import type { AgentCapabilityOption } from "../pages/agent-capability-data";
import type { FusionManagedCapabilityRef } from "../pages/fusion-managed-role";

afterEach(cleanup);
const skill: FusionManagedCapabilityRef = { kind: "skill", assetId: "s1", name: "review", version: "1", digest: "sha256:a" };
const mcp: FusionManagedCapabilityRef = { kind: "mcp", assetId: "m1", name: "jira", version: "1", digest: "sha256:b" };
const options: AgentCapabilityOption[] = [
  {
    key: "s1",
    kind: "skill",
    scope: "workspace",
    name: "review",
    displayName: "Review",
    description: "Code review",
    owner: "Team",
    reference: skill,
  },
  {
    key: "s2",
    kind: "skill",
    scope: "public",
    name: "review",
    displayName: "Other review",
    description: "",
    owner: "Public",
    reference: { ...skill, assetId: "s2" },
  },
  {
    key: "m1",
    kind: "mcp",
    scope: "public",
    name: "jira",
    displayName: "Jira",
    description: "Issues",
    owner: "Public",
    reference: mcp,
  },
];
function Fixture({ initial = [] }: { initial?: FusionManagedCapabilityRef[] }) {
  const [value, setValue] = useState(initial);
  return (
    <>
      <CapabilityPicker
        value={value}
        onChange={setValue}
        options={options}
        loading={false}
        failed={false}
        onRetry={vi.fn()}
        renderMcpTools={(ref, update) => (
          <button onClick={() => update({ ...ref, toolPolicies: { read: "deny" } })}>Deny read</button>
        )}
      />
      <output data-testid="refs">{JSON.stringify(value)}</output>
    </>
  );
}

it("草稿取消不写入，确认同时保留 MCP 权限及旧引用", async () => {
  const user = userEvent.setup();
  const old = { ...mcp, assetId: "old", name: "old" };
  render(<Fixture initial={[old]} />);
  await user.click(screen.getByRole("button", { name: /扩展能力/ }));
  await user.click(screen.getByRole("checkbox", { name: "Review" }));
  expect((screen.getByRole("checkbox", { name: "Other review" }) as HTMLButtonElement).disabled).toBe(true);
  await user.click(screen.getByRole("button", { name: "取消" }));
  expect(JSON.parse(screen.getByTestId("refs").textContent!)).toEqual([old]);
  await user.click(screen.getByRole("button", { name: /扩展能力/ }));
  await user.click(screen.getByRole("tab", { name: /MCP/ }));
  await user.click(screen.getByRole("checkbox", { name: "Jira" }));
  await user.click(screen.getAllByRole("button", { name: "Deny read" })[0]);
  await user.click(screen.getByRole("button", { name: "完成" }));
  expect(JSON.parse(screen.getByTestId("refs").textContent!)).toEqual([old, { ...mcp, toolPolicies: { read: "deny" } }]);
});

it("保留旧字符串与空白名单并在移除服务后清理", () => {
  const refs = directCapabilityRefs(["mcp/m1@1", "mcp/old@1"], "mcp", options, "automation", {
    "mcp/m1@1": [],
    "mcp/old@1": ["read"],
  });
  expect(directCapabilityValues(refs.slice(0, 1), "automation")).toEqual({ strings: ["mcp/m1@1"], allowed: { "mcp/m1@1": [] } });
  expect(directCapabilityValues([], "automation")).toEqual({ strings: [], allowed: undefined });
});

it("摘要缺失的旧引用匹配目录，取消后重新选择仍保留原有限制", async () => {
  const user = userEvent.setup();
  const old = { ...mcp, name: "legacy", digest: undefined, allowedTools: [] } as unknown as FusionManagedCapabilityRef;
  render(<Fixture initial={[old]} />);
  await user.click(screen.getByRole("button", { name: /扩展能力/ }));
  await user.click(screen.getByRole("tab", { name: /MCP/ }));
  const toggle = screen.getByRole("checkbox", { name: "Jira" });
  expect(toggle.getAttribute("aria-checked")).toBe("true");
  await user.click(toggle);
  await user.click(toggle);
  await user.click(screen.getByRole("button", { name: "完成" }));
  expect(JSON.parse(screen.getByTestId("refs").textContent!)).toEqual([old]);
});

it("全选只作用于当前筛选可选结果，并排除同名冲突", async () => {
  const user = userEvent.setup();
  render(<Fixture />);
  await user.click(screen.getByRole("button", { name: "扩展能力" }));
  await user.click(screen.getByRole("checkbox", { name: "全选当前可选项" }));
  expect(screen.getByRole("checkbox", { name: "Review" }).getAttribute("aria-checked")).toBe("true");
  expect((screen.getByRole("checkbox", { name: "Other review" }) as HTMLButtonElement).disabled).toBe(true);
  await user.click(screen.getByRole("checkbox", { name: "仅看已选" }));
  expect(screen.queryByRole("checkbox", { name: "Other review" })).toBeNull();
  await user.click(screen.getByRole("tab", { name: /MCP/ }));
  expect(screen.queryByRole("checkbox", { name: "Jira" })).toBeNull();
  await user.click(screen.getByRole("checkbox", { name: "仅看已选" }));
  await user.click(screen.getByRole("checkbox", { name: "全选当前可选项" }));
  await user.click(screen.getByRole("button", { name: "完成" }));
  expect(JSON.parse(screen.getByTestId("refs").textContent!)).toEqual([skill, mcp]);
});

it("全选反映半选状态并可撤销当前结果，空结果可清除筛选", async () => {
  const user = userEvent.setup();
  const other = { ...skill, assetId: "s3", name: "test" };
  const catalog = [
    ...options,
    {
      key: "s3",
      kind: "skill" as const,
      scope: "workspace" as const,
      name: "test",
      displayName: "Test",
      description: "",
      owner: "Team",
      reference: other,
    },
  ];
  render(
    <CapabilityPicker value={[skill]} onChange={vi.fn()} options={catalog} loading={false} failed={false} onRetry={vi.fn()} />,
  );
  await user.click(screen.getByRole("button", { name: "扩展能力" }));
  const all = screen.getByRole("checkbox", { name: "全选当前可选项" });
  expect(all.getAttribute("aria-checked")).toBe("mixed");
  await user.click(all);
  expect(all.getAttribute("aria-checked")).toBe("true");
  await user.click(all);
  expect(screen.getByRole("checkbox", { name: "Review" }).getAttribute("aria-checked")).toBe("false");
  expect(screen.getByRole("checkbox", { name: "Test" }).getAttribute("aria-checked")).toBe("false");
  await user.type(screen.getByRole("textbox", { name: "搜索 Skills" }), "no result");
  await user.click(screen.getByRole("button", { name: "清除筛选" }));
  expect(screen.getByRole("checkbox", { name: "Review" })).toBeTruthy();
});
