// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { autopilotAgentsPublish, autopilotAgentsPublishPreview, autopilotAgentsSave, autopilotPublishedAgentsList } from "../../api/generated/autopilot/autopilot";
import type { AutopilotPublishedAgentSummary } from "../../api/generated/models";
import { ClientDraftScope, ClientDraftScopeContext } from "../../lib/client-draft-scope";
import { asVersionedDraft } from "../../lib/fusion-agents/flow-rules";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { FusionAgentsRoutes } from "./routes";

vi.mock("../../api/generated/autopilot/autopilot", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../api/generated/autopilot/autopilot")>(),
  autopilotPublishedAgentsList: vi.fn(),
  autopilotAgentsSave: vi.fn(),
  autopilotAgentsPublishPreview: vi.fn(),
  autopilotAgentsPublish: vi.fn(),
}));

const review: AutopilotPublishedAgentSummary = {
  agentId: "ma-review", name: "审查员", version: 2, executionDigest: "sha256:review", compatibility: "available",
};
const summary = { agentId: "ma-summary", name: "摘要员", version: 5, executionDigest: "sha256:summary", compatibility: "unavailable", reason: "version_closed_to_new_bindings" } as const;
const ok = <T,>(data: T) => ({ code: "ok", info: "", data });

beforeAll(() => import("./flow-editor-page"), 30_000);

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(autopilotPublishedAgentsList).mockResolvedValue(ok([review, summary]));
});

afterEach(cleanup);

function page(api: MockFusionAgentsApi, flowPath: string) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <ClientDraftScopeContext.Provider value={new ClientDraftScope("u1", "core-platform")}>
      <QueryClientProvider client={client}>
        <MemoryRouter initialEntries={[`/w/core-platform/agents/flows/${flowPath}`]}>
          <Routes><Route path="/w/:workspaceId/agents/*" element={<FusionAgentsRoutes api={api} />} /></Routes>
        </MemoryRouter>
      </QueryClientProvider>
    </ClientDraftScopeContext.Provider>,
  );
}

it("keeps exact version assignment and task edits local until explicit save, then retries the same payload", async () => {
  const api = new MockFusionAgentsApi();
  await api.saveFlow(asVersionedDraft(await api.getFlow("weekly")), { draftOnly: true });
  const original = api.saveFlow.bind(api);
  const save = vi.spyOn(api, "saveFlow").mockRejectedValueOnce(new Error("temporarily unavailable")).mockImplementation(original);
  page(api, "weekly");
  const user = userEvent.setup();
  const task = await screen.findByLabelText("Prompt");
  await user.clear(task);
  await user.type(task, "检查本次发布");
  await user.click(screen.getByRole("button", { name: "选择发布版本" }));
  const dialog = await screen.findByRole("dialog", { name: "选择发布版本" });
  expect(within(dialog).getByRole("radio", { name: /摘要员/ })).toHaveProperty("disabled", true);
  await user.click(within(dialog).getByRole("radio", { name: "审查员 · v2" }));
  await user.click(within(dialog).getByRole("button", { name: "确认绑定" }));
  expect(screen.queryByRole("tab", { name: "直接配置" })).toBeNull();
  expect(screen.queryByRole("tab", { name: "雇佣员工" })).toBeNull();
  expect(save).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(() => expect(document.querySelector('[data-slot="save-status"]')?.getAttribute("data-status")).toBe("failed"));
  const retry = within(document.querySelector<HTMLElement>('[data-slot="save-status"]')!).getByRole("button", { name: "重试" });
  expect(save.mock.calls[0][0]).toMatchObject({
    authoringVersion: 2,
    steps: [{ task: "检查本次发布", managedAgentRef: { agentId: review.agentId, version: 2 } }],
  });
  await user.click(retry);
  await waitFor(async () => expect((await api.getFlow("weekly")).steps[0].managedAgentRef).toEqual({ agentId: review.agentId, version: 2 }));
  expect(save.mock.calls[1][0]).toEqual(save.mock.calls[0][0]);
});

it("publishes a new Managed Agent and returns the exact version to the unsaved Automation", async () => {
  const api = new MockFusionAgentsApi();
  const saveFlow = vi.spyOn(api, "saveFlow");
  vi.mocked(autopilotAgentsSave).mockImplementation(async ({ agent }) => ok({ ...agent, id: "ma-quick", revision: 1 }));
  vi.mocked(autopilotAgentsPublishPreview).mockResolvedValue(ok({
    draftRevision: 1, previewDigest: "preview", automationAvailable: true, interactionAvailable: true, blockers: [],
  }));
  vi.mocked(autopilotAgentsPublish).mockImplementation(async (_id, { workspaceId }) => {
    const draft = (await vi.mocked(autopilotAgentsSave).mock.results[0].value).data;
    return ok({ agentId: "ma-quick", workspaceId, snapshot: draft, version: 4, digest: "digest", publishedAt: "2026-12-13T00:00:00Z", publishedBy: "u1", automationAvailable: true });
  });
  page(api, "new?method=form");
  const user = userEvent.setup();
  await user.type(await screen.findByLabelText("名称"), "保留流程");
  await user.type(screen.getByLabelText("Prompt"), "保留任务");
  await user.click(screen.getByRole("button", { name: "选择发布版本" }));
  await user.click(await screen.findByRole("button", { name: "新建 Managed Agent" }));
  await user.type(await screen.findByLabelText("显示名称"), "新发布助手");
  await user.click(screen.getByRole("button", { name: "预览发布" }));
  const dialog = await screen.findByRole("dialog", { name: "预览发布" });
  await user.click(within(dialog).getByRole("button", { name: "发布版本" }));

  expect(await screen.findByDisplayValue("保留任务")).toBeTruthy();
  expect(screen.getByDisplayValue("保留流程")).toBeTruthy();
  expect(screen.getByText("新发布助手 · v4")).toBeTruthy();
  expect(saveFlow).not.toHaveBeenCalled();
  expect(autopilotAgentsSave).toHaveBeenCalledWith(expect.objectContaining({
    agent: expect.objectContaining({ channels: expect.objectContaining({ imEnabled: false, openApiEnabled: false }) }),
  }));
  expect(autopilotAgentsPublish).toHaveBeenCalledWith("ma-quick", {
    workspaceId: "core-platform", expectedDraftRevision: 1, previewDigest: "preview",
  }, { headers: { "Idempotency-Key": expect.any(String) } });
});

it("reads a historical flow and requires explicit conversion before editing new bindings", async () => {
  const api = new MockFusionAgentsApi();
  Object.defineProperty(api, "sample", { value: false });
  const before = await api.getFlow("weekly");
  page(api, "weekly");
  expect(await screen.findByText("旧版步骤配置")).toBeTruthy();
  expect(screen.getByRole("button", { name: "保存草稿" })).toHaveProperty("disabled", true);
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "预览转换" }));
  const dialog = await screen.findByRole("dialog", { name: "转换为已发布版本引用" });
  await user.click(within(dialog).getByRole("button", { name: "创建转换草稿" }));
  expect(await screen.findByRole("button", { name: "选择发布版本" })).toBeTruthy();
  expect(await api.getFlow("weekly")).toMatchObject({
    authoringVersion: 2,
    publishedRevision: before.publishedRevision,
    steps: before.steps.map(({ id, task, dependsOn }) => ({ id, task, dependsOn })),
  });
});
