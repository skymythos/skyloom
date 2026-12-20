// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { HireEmployeeDialog } from "./hire-employee-dialog";
import type { ColleagueApi } from "../../store/colleague-store";
afterEach(cleanup);
describe("从固定角色雇用员工", () => {
  it("确认绑定开启时的角色版本，失败重试保留幂等键，不伪造就绪状态", async () => {
    const hire = vi
      .fn()
      .mockRejectedValueOnce(new Error("能力准备结果未知"))
      .mockResolvedValue({
        employee: { id: "new-employee", status: "preparing" },
      });
    const api = { hire } as unknown as ColleagueApi;
    const onHired = vi.fn();
    const client = new QueryClient();
    const props = {
      scope: { ownerId: "alice", workspaceId: "ws1" },
      api,
      role: { assetId: "role1",  displayName: "发布检查角色" },
      onClose: vi.fn(),
      onHired,
    };
    const view = render(
      <QueryClientProvider client={client}>
        <HireEmployeeDialog {...props} />
      </QueryClientProvider>,
    );
    view.rerender(
      <QueryClientProvider client={client}>
        <HireEmployeeDialog
          {...props}
          role={{
            assetId: "role2",
            displayName: "另一个角色",
          }}
        />
      </QueryClientProvider>,
    );
    const user = userEvent.setup();
    expect(screen.queryByText(/1\.0\.0|2\.0\.0/)).toBeNull();
    expect(screen.queryByRole("textbox", { name: "员工名称" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "确认雇用" }));
    expect(await screen.findByRole("alert")).toHaveProperty(
      "textContent",
      "读取失败，请重试。",
    );
    expect(onHired).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "确认雇用" }));
    await waitFor(() =>
      expect(onHired).toHaveBeenCalledWith({
        employee: { id: "new-employee", status: "preparing" },
      }),
    );
    expect(hire.mock.calls[0][0]).toMatchObject({
      templateId: "role1",
      workspaceId: "ws1",
    });
    expect(hire.mock.calls[0][0]).not.toHaveProperty("name");
    expect(hire.mock.calls[0][0].idempotencyKey).toBe(
      hire.mock.calls[1][0].idempotencyKey,
    );
  });
});
