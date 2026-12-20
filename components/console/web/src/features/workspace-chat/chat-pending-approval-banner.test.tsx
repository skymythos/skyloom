// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ACPProjection } from "../../components/agent-acp-frames";
import { ChatPendingApprovalBanner, collectPendingApprovals } from "./chat-pending-approval-banner";

afterEach(cleanup);

describe("ChatPendingApprovalBanner", () => {
  it("仅收集活跃或因授权中断轮次中未决议的权限请求", () => {
    const perm = (id: string, title = "bash") => ({
      id, title, kind: "execute",
      options: [{ id: "once", name: "允许一次", kind: "allow_once" }, { id: "deny", name: "拒绝", kind: "reject_once" }],
    });
    const projections = new Map<string, ACPProjection>([
      ["turn-running", { turnId: "turn-running", message: "", thoughts: "", tools: [], items: [], completed: false, permissions: [perm("p1", "go test ./..."), perm("p-resolved")] }],
      ["turn-interrupted", { turnId: "turn-interrupted", message: "", thoughts: "", tools: [], items: [], completed: false, permissions: [perm("p2", "pnpm build")] }],
      ["turn-canceled", { turnId: "turn-canceled", message: "", thoughts: "", tools: [], items: [], completed: false, permissions: [perm("p3")] }],
    ]);
    const turns = [
      { id: "turn-running", messageId: "m1", status: "running" as const, createdAt: "", updatedAt: "" },
      { id: "turn-interrupted", messageId: "m2", status: "failed" as const, failureCode: "permission_interrupted", createdAt: "", updatedAt: "" },
      { id: "turn-canceled", messageId: "m3", status: "canceled" as const, createdAt: "", updatedAt: "" },
    ];
    const items = collectPendingApprovals(projections, turns, new Set(["p-resolved"]), new Set(["turn-interrupted"]));
    expect(items.map((item) => [item.turnId, item.permission.id])).toEqual([
      ["turn-running", "p1"],
    ]);
    const unSuperseded = collectPendingApprovals(projections, turns, new Set(["p-resolved"]));
    expect(unSuperseded.map((item) => [item.turnId, item.permission.id])).toEqual([
      ["turn-running", "p1"],
      ["turn-interrupted", "p2"],
    ]);
  });

  it("渲染粘性待审批提示条并支持直接批准、拒绝与定位", async () => {
    const user = userEvent.setup();
    const onPermission = vi.fn();
    const onLocate = vi.fn();
    const approvals = [
      {
        turnId: "turn-1",
        permission: {
          id: "perm-1", title: "运行 bash", reason: "执行单元测试命令",
          options: [{ id: "allow-1", name: "允许一次", kind: "allow_once" }, { id: "deny-1", name: "拒绝", kind: "reject_once" }],
        },
      },
      {
        turnId: "turn-1",
        permission: {
          id: "perm-2", title: "修改文件",
          options: [{ id: "allow-2", name: "允许一次", kind: "allow_once" }],
        },
      },
    ];
    render(<ChatPendingApprovalBanner approvals={approvals} onPermission={onPermission} onLocate={onLocate} />);
    expect(screen.getByRole("region", { name: "待审批快捷栏" })).toBeTruthy();
    expect(screen.getByText("等待你确认后继续执行")).toBeTruthy();
    expect(screen.getByText("待确认操作：运行 bash")).toBeTruthy();
    expect(screen.getByText("执行单元测试命令")).toBeTruthy();
    expect(screen.getByText("另有 1 项待审批")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "立即批准" }));
    expect(onPermission).toHaveBeenCalledWith({ turnId: "turn-1", requestId: "perm-1", optionId: "allow-1" });
    await user.click(screen.getByRole("button", { name: "立即拒绝" }));
    expect(onPermission).toHaveBeenCalledWith({ turnId: "turn-1", requestId: "perm-1", optionId: "deny-1" });
    await user.click(screen.getByRole("button", { name: "定位卡片" }));
    expect(onLocate).toHaveBeenCalledWith("turn-1", "perm-1");
  });
});
