// @vitest-environment jsdom
import { useState } from "react";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { AgentCapabilitySelect, AgentCreateCapabilities } from "./agent-create-capabilities";
import type { AgentCapabilityOption } from "./agent-capability-data";
import type { FusionManagedCapabilityRef } from "./fusion-managed-role";

const catalogQuery = vi.hoisted(() => ({ data: [] as unknown[], isPending: false, isError: false, refetch: vi.fn() }));
vi.mock("./agent-capability-data", () => ({ useAgentCapabilityCatalog: () => catalogQuery }));
afterEach(() => { cleanup(); catalogQuery.data = []; catalogQuery.isPending = false; catalogQuery.isError = false; vi.clearAllMocks(); });
const ref = (name: string, kind: "skill" | "mcp" = "skill"): FusionManagedCapabilityRef => ({ kind, name, version: "1.0.0", digest: `sha256:${"a".repeat(64)}` });
const options: AgentCapabilityOption[] = [
  { key: "review", kind: "skill", scope: "workspace", name: "review", displayName: "Code review", description: "Check code", owner: "Me", reference: ref("review") },
  { key: "workspace", kind: "skill", scope: "workspace", name: "tests", displayName: "Team tests", description: "Test behavior", owner: "Team", reference: ref("tests") },
  { key: "public", kind: "skill", scope: "public", name: "research", displayName: "Public research", description: "Find sources", owner: "Fusion", reference: ref("research") },
  { key: "unsupported", kind: "skill", scope: "public", name: "legacy", displayName: "Unsupported skill", description: "", owner: "Fusion", unavailableReason: "unsupported" },
  { key: "mcp", kind: "mcp", scope: "public", name: "jira", displayName: "Jira", description: "Issue tracker", owner: "Fusion", reference: ref("jira", "mcp"), personalParametersRequired: true },
];
function Fixture({ initial = [], loading = false, failed = false, onRetry = vi.fn() }: { initial?: FusionManagedCapabilityRef[]; loading?: boolean; failed?: boolean; onRetry?: () => void }) {
  const [value, setValue] = useState(initial);
  return <><AgentCapabilitySelect kind="skill" options={options} value={value} onChange={setValue} loading={loading} failed={failed} onRetry={onRetry} /><output data-testid="refs">{JSON.stringify(value)}</output></>;
}

it("点击字段直接展开并聚焦搜索，跨范围选择即时保留，Escape仅关闭并恢复焦点", async () => {
  const user = userEvent.setup();
  render(<Fixture />);
  const trigger = screen.getByRole("button", { name: "选择 Skills" });
  await user.click(trigger);
  expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "搜索 Skills" }));
  expect(screen.getByRole("dialog").getAttribute("aria-modal")).not.toBe("true");
  expect(screen.getAllByRole("tab").map(tab => tab.textContent?.replace(/\d+$/, ""))).toEqual(["全部", "工作区", "公开"]);
  await user.click(screen.getByRole("switch", { name: "Code review" }));
  await user.click(screen.getByRole("tab", { name: /工作区/ }));
  await user.click(screen.getByRole("switch", { name: "Team tests" }));
  await user.click(screen.getByRole("textbox", { name: "搜索 Skills" }));
  await user.type(screen.getByRole("textbox", { name: "搜索 Skills" }), "research");
  expect(screen.getByText("没有匹配的能力，试试其他范围或关键词。")).toBeTruthy();
  await user.click(screen.getByRole("tab", { name: /公开/ }));
  await user.click(screen.getByRole("switch", { name: "Public research" }));
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await waitFor(() => expect(document.activeElement).toBe(trigger));
  expect(JSON.parse(screen.getByTestId("refs").textContent!)).toEqual([ref("review"), ref("tests"), ref("research")]);
  await user.click(screen.getByRole("button", { name: "移除 Skills Team tests" }));
  expect(JSON.parse(screen.getByTestId("refs").textContent!)).toEqual([ref("review"), ref("research")]);
});

it("完成只关闭列表，失效引用保留可移除，目录不支持项不可选择", async () => {
  const user = userEvent.setup();
  render(<Fixture initial={[ref("missing")]} />);
  expect(screen.getByRole("button", { name: "移除 Skills missing" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "选择 Skills" }));
  expect((screen.getByRole("switch", { name: "Unsupported skill" }) as HTMLButtonElement).disabled).toBe(true);
  await user.click(screen.getByRole("switch", { name: "Code review" }));
  await user.click(screen.getByRole("button", { name: "完成" }));
  expect(JSON.parse(screen.getByTestId("refs").textContent!)).toEqual([ref("missing"), ref("review")]);
  await user.click(screen.getByRole("button", { name: "移除 Skills missing" }));
  expect(JSON.parse(screen.getByTestId("refs").textContent!)).toEqual([ref("review")]);
});

it("加载与失败状态可辨认，重试不会清空已选引用", async () => {
  const user = userEvent.setup();
  const retry = vi.fn();
  const { rerender } = render(<Fixture initial={[ref("review")]} loading onRetry={retry} />);
  await user.click(screen.getByRole("button", { name: "选择 Skills" }));
  expect(screen.getByText("正在读取能力…")).toBeTruthy();
  rerender(<Fixture initial={[ref("review")]} failed onRetry={retry} />);
  expect(screen.getByRole("alert").textContent).toContain("无法读取能力目录");
  await user.click(screen.getByRole("button", { name: "重试" }));
  expect(retry).toHaveBeenCalledTimes(1);
  expect(JSON.parse(screen.getByTestId("refs").textContent!)).toEqual([ref("review")]);
});

it("Skills与MCP纵向布局，个人参数未配置时提示，能力权限说明始终可见", () => {
  catalogQuery.data = options;
  const { container } = render(<AgentCreateCapabilities workspaceId="ws" value={[ref("jira", "mcp")]} onChange={vi.fn()} />);
  const grid = container.querySelector('[data-slot="page-form-grid"]');
  expect(grid?.className).not.toContain("grid-cols-2");
  expect(within(grid as HTMLElement).getAllByText(/需配置个人参数/)).toHaveLength(1);
  expect(screen.getByText("选择能力不会改变它的可见范围，使用者仍需具备相应权限。")).toBeTruthy();
});

it("同名不同资产引用不会误匹配或移除其他来源", async () => {
  const user = userEvent.setup();
  const foreign = { ...ref("review"), assetId: "foreign-asset" };
  render(<Fixture initial={[ref("review"), foreign]} />);
  await user.click(screen.getByRole("button", { name: "移除 Skills Code review" }));
  expect(JSON.parse(screen.getByTestId("refs").textContent!)).toEqual([foreign]);
});

it("页签支持方向键，Switch可用空格即时选择", async () => {
  const user = userEvent.setup();
  render(<Fixture />);
  await user.click(screen.getByRole("button", { name: "选择 Skills" }));
  await user.click(screen.getByRole("tab", { name: /全部/ }));
  await user.keyboard("{ArrowRight}");
  expect(screen.getByRole("tab", { name: /工作区/ }).getAttribute("aria-selected")).toBe("true");
  screen.getByRole("switch", { name: "Team tests" }).focus();
  await user.keyboard(" ");
  expect(JSON.parse(screen.getByTestId("refs").textContent!)).toEqual([ref("tests")]);
});

it("已选同名Skill时保留原引用并明确阻止跨资产重复选择", async () => {
  const user = userEvent.setup();
  const value = [{ ...ref("review"), assetId: "other" }];
  render(<AgentCapabilitySelect kind="skill" options={options} value={value} onChange={vi.fn()} loading={false} failed={false} onRetry={vi.fn()} />);
  await user.click(screen.getByRole("button", { name: "选择 Skills" }));
  expect((screen.getByRole("switch", { name: "Code review" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByText("同名 Skill 已选，请先移除后再切换。")).toBeTruthy();
});
