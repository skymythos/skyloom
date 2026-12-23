// @vitest-environment jsdom
// 覆盖单 Agent / 多 Agent 原位试运行工作台、上游 Pin/Mock、上游失效、下游接力、分级 Escape、AI 调优与页面组合契约。

import { QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { AssistantAuthoringProvider, useAssistantAuthoring } from "../../components/assistant-authoring-context";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { createQueryClient, type Notifier } from "../../lib/query-feedback";
import { expectValidPageComposition, inspectPageComposition } from "../../test/page-composition-contract";
import { FusionAgentsRoutes } from "./routes";

beforeAll(() => Promise.all([import("./flow-editor-page"), import("./step-sheet")]), 30_000);

const mockGetCurrentIdentity = vi.hoisted(() => vi.fn(async () => ({ userId: "member", displayName: "Member", isAdmin: false })));
vi.mock("../../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: mockGetCurrentIdentity,
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: mockGetCurrentIdentity, staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../../lib/http-api", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/http-api")>(),
  getCurrentIdentity: mockGetCurrentIdentity,
  listEnterpriseConnections: vi.fn(async () => []),
  listGitConnectors: vi.fn(async () => []),
  getUserGitCredentials: vi.fn(async () => []),
}));

function AuthoringProbe() {
  const ctx = useAssistantAuthoring();
  if (!ctx?.task) return null;
  return (
    <div data-testid="authoring-probe">
      <span data-testid="authoring-status">{ctx.task.trialContext?.status}</span>
      <span data-testid="authoring-feedback">{ctx.task.trialContext?.feedback}</span>
      <span data-testid="authoring-output">{ctx.task.trialContext?.output}</span>
      <button
        type="button"
        onClick={() => ctx.task?.apply("优化后的巡检指令：{{text}}")}
      >
        应用 AI 改写
      </button>
    </div>
  );
}

function setup(flowId: string, api = new MockFusionAgentsApi({ stepMs: 0, populateSteps: true })) {
  const notify: Notifier = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client = createQueryClient({ notify });
  client.setDefaultOptions({ queries: { retry: false } });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[`/w/w1/agents/flows/${flowId}`]}>
        <AssistantAuthoringProvider>
          <Routes>
            <Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} />
          </Routes>
          <AuthoringProbe />
        </AssistantAuthoringProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return { api, client, notify };
}

afterEach(cleanup);

describe("Inline trial workbench in flow editor", () => {
  it("supports single-agent inline setup, three tabs, prompt change staleness, collapse pill and AI tune bar", async () => {
    const user = userEvent.setup();
    setup("daily-release");

    expect(await screen.findByLabelText("名称")).toBeTruthy();
    expect(screen.queryByRole("region", { name: "原位试运行工作台" })).toBeNull();

    const headerTrialBtn = screen.getByRole("button", { name: "试运行" });
    expect(headerTrialBtn.getAttribute("aria-pressed")).toBe("false");
    expect(screen.getAllByRole("button", { name: "试运行" })).toHaveLength(1);
    expect(screen.queryByRole("button", { name: "试跑" })).toBeNull();
    expect(
      inspectPageComposition(document.body).issues.filter(
        (i) => i.rule === "missing-control-accessible-name" || i.rule === "multiple-h1",
      ),
    ).toEqual([]);

    await user.click(headerTrialBtn);
    expect(headerTrialBtn.getAttribute("aria-pressed")).toBe("true");
    const workbench = await screen.findByRole("region", { name: "原位试运行工作台" });
    expect(within(workbench).getByText("首次试运行")).toBeTruthy();
    expectValidPageComposition(workbench);

    const inputField = within(workbench).getByRole("textbox");
    fireEvent.change(inputField, { target: { value: "production-api" } });
    await user.click(within(workbench).getByRole("button", { name: "开始执行" }));

    await waitFor(() => {
      expect(within(workbench).getByRole("tab", { name: "结果" })).toBeTruthy();
      expect(within(workbench).getByRole("tab", { name: "节点过程" })).toBeTruthy();
      expect(within(workbench).getByRole("tab", { name: "实际发送指令" })).toBeTruthy();
    });
    expectValidPageComposition(workbench);

    await user.click(within(workbench).getByRole("tab", { name: "节点过程" }));
    expect(await within(workbench).findByText("巡检")).toBeTruthy();

    await user.click(within(workbench).getByRole("tab", { name: "实际发送指令" }));
    expect(within(workbench).getByText("production-api")).toBeTruthy();

    await user.click(within(workbench).getByRole("tab", { name: "结果" }));
    await user.click(within(workbench).getByRole("button", { name: "让 AI 基于本次结果改写指令" }));
    fireEvent.change(within(workbench).getByPlaceholderText("描述你想怎么调整输出效果…"), {
      target: { value: "更精简一点" },
    });
    await user.click(within(workbench).getByRole("button", { name: "发送给助手改写" }));

    const probe = await screen.findByTestId("authoring-probe");
    expect(within(probe).getByTestId("authoring-status").textContent).toBe("succeeded");
    expect(within(probe).getByTestId("authoring-feedback").textContent).toBe("更精简一点");
    expect(within(probe).getByTestId("authoring-output").textContent?.length).toBeGreaterThan(0);

    await user.click(within(probe).getByRole("button", { name: "应用 AI 改写" }));
    await waitFor(() => {
      expect((screen.getByLabelText("Prompt") as HTMLTextAreaElement).value).toBe("优化后的巡检指令：{{text}}");
    });
    expect(within(workbench).getByText("指令已变更（当前为旧结果）")).toBeTruthy();

    await user.click(within(workbench).getByRole("button", { name: "收起" }));
    expect(screen.queryByRole("region", { name: "原位试运行工作台" })).toBeNull();
    const reopenPill = await screen.findByRole("button", { name: "上次试运行已通过 · 查看" });
    await user.click(reopenPill);
    expect(await screen.findByRole("region", { name: "原位试运行工作台" })).toBeTruthy();
  }, 15_000);

  it("supports multi-agent step scope, upstream run/mock/stale, downstream relay and layered Escape", async () => {
    const user = userEvent.setup();
    const api = new MockFusionAgentsApi({ stepMs: 0, populateSteps: true });
    const runSpy = vi.spyOn(api, "requestRun");
    setup("issue-triage", api);

    expect(await screen.findByRole("button", { name: "试运行全流程" })).toBeTruthy();

    fireEvent.click(screen.getByText("修复", { exact: true }));
    const drawer = await screen.findByRole("dialog", { name: "步骤：修复" });
    const stepTrialBtn = within(drawer).getByRole("button", { name: "试运行此步" });
    await user.click(stepTrialBtn);

    const workbench = await within(drawer).findByRole("region", { name: "原位试运行工作台" });
    expectValidPageComposition(workbench);
    expect(within(workbench).getByText("上游输入：分诊")).toBeTruthy();
    expect(within(workbench).getByText("上游尚无试运行输出")).toBeTruthy();

    await user.click(within(workbench).getByRole("button", { name: "填入示例 Mock 数据" }));
    expect(within(workbench).getByText("已启用自定义 Mock")).toBeTruthy();
    await user.click(within(workbench).getByRole("button", { name: "恢复上游真实结果" }));
    expect(within(workbench).getByText("上游尚无试运行输出")).toBeTruthy();

    const inputField = within(workbench).getByRole("textbox");
    fireEvent.change(inputField, { target: { value: "Issue #42 panic" } });

    await user.click(within(workbench).getByRole("button", { name: "连带前置步骤一起试运行" }));
    await waitFor(() => {
      expect(runSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          flowId: "issue-triage",
          trial: true,
          scope: expect.objectContaining({ targetNodeId: "fix", includeUpstream: true }),
        }),
      );
    });

    await waitFor(() => {
      expect(within(workbench).getByRole("button", { name: /用此结果继续试运行下一步：回复/ })).toBeTruthy();
    });

    await user.click(within(workbench).getByRole("tab", { name: "实际发送指令" }));
    expect(within(workbench).queryByText(/未填写/)).toBeNull();
    await user.click(within(workbench).getByRole("tab", { name: "结果" }));

    await user.click(within(workbench).getByRole("button", { name: /用此结果继续试运行下一步：回复/ }));
    const nextDrawer = await screen.findByRole("dialog", { name: "步骤：回复" });

    const nextWorkbench = within(nextDrawer).getByRole("region", { name: "原位试运行工作台" });
    await waitFor(() => {
      expect(within(nextWorkbench).getByText(/已自动带入「分诊」试运行结果/)).toBeTruthy();
      expect(within(nextWorkbench).getByText(/已自动带入「修复」试运行结果/)).toBeTruthy();
    });

    const collapseBtn = within(nextWorkbench).getByRole("button", { name: "收起" });
    collapseBtn.focus();
    fireEvent.keyDown(collapseBtn, { key: "Escape" });
    await waitFor(() => {
      expect(within(nextDrawer).queryByRole("region", { name: "原位试运行工作台" })).toBeNull();
    });
    expect(screen.getByRole("dialog", { name: "步骤：回复" })).toBeTruthy();
    await waitFor(() => {
      expect(document.activeElement).toBe(within(nextDrawer).getByRole("button", { name: "试运行此步" }));
    });

    fireEvent.keyDown(nextDrawer, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    fireEvent.click(screen.getByText("分诊", { exact: true }));
    const step1Drawer = await screen.findByRole("dialog", { name: "步骤：分诊" });
    fireEvent.change(within(step1Drawer).getByLabelText("Prompt"), { target: { value: "调整分诊步骤的 Prompt" } });
    fireEvent.keyDown(step1Drawer, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    fireEvent.click(screen.getByText("修复", { exact: true }));
    const step2Drawer = await screen.findByRole("dialog", { name: "步骤：修复" });
    await user.click(within(step2Drawer).getByRole("button", { name: "试运行此步" }));
    const step2Workbench = await within(step2Drawer).findByRole("region", { name: "原位试运行工作台" });
    expect(within(step2Workbench).getByText("上游配置已修改（当前为旧结果）")).toBeTruthy();
  }, 15_000);
});
