// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { ChatActionProposal } from "../lib/types";
import { ConsolePreferencesProvider } from "./console-preferences";
import { AssetPublishConfirmation } from "./chat-asset-publish-confirmation";

afterEach(cleanup);
const proposal: ChatActionProposal = { id: "publish", conversationId: "chat", turnId: "turn", workspaceId: "ws", userId: "owner", kind: "asset.publish", summary: "发布员工 v1.0.0", payload: { operationId: "marketplaceAssetPublish", body: { assetId: "employee", scope: "workspace", version: "1.0.0", expectedRevision: 3 } }, status: "pending", revision: 1, createdAt: "", updatedAt: "" };
function setup(value = proposal, options = {}) {
  const callbacks = { onApprove: vi.fn(), onReject: vi.fn(), onRefresh: vi.fn() };
  const view = render(<ConsolePreferencesProvider><AssetPublishConfirmation proposal={value} deciding={false} failed={false} {...callbacks} {...options} /></ConsolePreferencesProvider>);
  return { ...view, ...callbacks };
}

it("保留冻结参数，键盘确认和取消都不自动执行", async () => {
  const user = userEvent.setup();
  const callbacks = setup();
  expect(callbacks.onApprove).not.toHaveBeenCalled();
  await user.click(screen.getByText("确认参数"));
  expect(screen.getByText(/"expectedRevision": 3/)).toBeTruthy();
  screen.getByRole("button", { name: "确认发布" }).focus();
  await user.keyboard("{Enter}");
  expect(callbacks.onApprove).toHaveBeenCalledOnce();
  await user.click(screen.getByRole("button", { name: "取消" }));
  expect(callbacks.onReject).toHaveBeenCalledOnce();
});

it.each([
  ["completed", 200, "发布操作已完成"],
  ["completed", 202, "已受理，尚不能确认发布完成"],
  ["rejected", 403, "发布未完成"],
  ["unknown", 500, "发布结果尚未确认"],
  ["conflict", 409, "发布未完成"],
])("真实回执 %s/%s 不被 applied 状态掩盖", (status, httpStatus, message) => {
  setup({ ...proposal, status: "applied", result: { resourceKind: "asset_publish_receipt", resourceId: "publish", receipt: { status, httpStatus } } });
  expect(screen.getByRole("status").textContent).toContain(message);
  expect(screen.queryByRole("button", { name: "确认发布" })).toBeNull();
});

it("请求中禁用重复操作，失败保留确认参数", () => {
  setup(proposal, { deciding: true, failed: true });
  expect((screen.getByRole("button", { name: "确认发布" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.getByRole("alert").textContent).toContain("未取得执行回执");
});

it("没有回执的已批准操作仅恢复同一操作，不伪报成功", () => {
  setup({ ...proposal, status: "approved" });
  expect(screen.getByRole("status").textContent).toContain("尚未确认");
  expect(screen.getByRole("button", { name: "恢复原操作回执" })).toBeTruthy();
});
