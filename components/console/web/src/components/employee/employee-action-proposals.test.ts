import { expect, it } from "vitest";
import type { ChatActionProposal } from "../../lib/types";
import { visibleEmployeeActionProposals } from "./employee-action-proposals";

const proposal = (id: string, turnId = "turn-1", extra: Partial<ChatActionProposal> = {}): ChatActionProposal => ({ id, turnId, conversationId: "chat", workspaceId: "ws", userId: "owner", kind: "employee.create", summary: id, payload: {}, status: "pending", revision: 1, createdAt: "2026-11-09T01:00:00Z", updatedAt: "", ...extra });

it("同轮多次生成只保留最后的员工建议，避免出现两个应用和撤销卡片", () => {
  const first = proposal("first"), last = proposal("last");
  expect(visibleEmployeeActionProposals([first, last], () => undefined)).toEqual([last]);
});

it("同一创建草稿跨轮调整只显示最新建议，不因旧回执更新而回退", () => {
  const first = proposal("first", "turn-1", { status: "applied", result: { resourceKind: "employee_draft", resourceId: "first" }, updatedAt: "2026-11-09T03:00:00Z" });
  const last = proposal("last", "turn-2", { createdAt: "2026-11-09T02:00:00Z" });
  expect(visibleEmployeeActionProposals([last, first], () => "same-draft")).toEqual([last]);
});

it.each(["rejected", "created"] as const)("最新建议 %s 后旧建议继续隐藏，避免旧内容重新回填或重复创建", status => {
  const first = proposal("first"), last = proposal("last", "turn-1", status === "rejected" ? { status: "rejected" } : { status: "applied", result: { resourceKind: "employee_definition", resourceId: "asset" } });
  expect(visibleEmployeeActionProposals([first, last], () => "draft")).toEqual([last]);
});

it("时间戳的小数精度与时区差异不改变最新建议的选择", () => {
  const earlier = proposal("earlier", "turn-1", { createdAt: "2026-11-09T09:00:00+08:00" });
  const later = proposal("later", "turn-1", { createdAt: "2026-11-09T01:00:00.500Z" });
  expect(visibleEmployeeActionProposals([later, earlier], () => undefined)).toEqual([later]);
});

it("独立轮次、不同草稿、创建结果、拒绝记录和其他动作保留", () => {
  const items = [proposal("first"), proposal("second", "turn-2"), proposal("created", "turn-4", { status: "applied", result: { resourceKind: "employee_definition", resourceId: "asset" } }), proposal("rejected", "turn-3", { status: "rejected" }), proposal("publish", "turn-2", { kind: "asset.publish" })];
  expect(visibleEmployeeActionProposals(items, () => undefined)).toEqual(items);
  expect(visibleEmployeeActionProposals(items, turn => `draft-${turn}`)).toEqual(items);
});
