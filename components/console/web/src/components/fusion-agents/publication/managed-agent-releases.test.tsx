// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import * as autopilotApi from "../../../api/generated/autopilot/autopilot";
import type { AutopilotPublishedAgentSummary } from "../../../api/generated/models";
import { ManagedAgentRecentReleases, ManagedAgentReleases } from "./managed-agent-releases";

vi.mock("../../../api/generated/autopilot/autopilot", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../../api/generated/autopilot/autopilot")>(),
  autopilotPublishedAgentsList: vi.fn(),
  autopilotAgentUsageList: vi.fn(),
  autopilotAgentReleaseAvailabilitySet: vi.fn(),
}));

const release = (version: number, extra: Partial<AutopilotPublishedAgentSummary> = {}): AutopilotPublishedAgentSummary => ({
  agentId: "agent-1", name: "原始名称", version, executionDigest: `sha256:${version}`,
  compatibility: "available", ...extra,
});
const ok = <T,>(data: T) => ({ code: "ok", info: "", data });

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(autopilotApi.autopilotPublishedAgentsList).mockResolvedValue(ok([]));
  vi.mocked(autopilotApi.autopilotAgentUsageList).mockResolvedValue({ ...ok([]), total: 0 });
});

afterEach(cleanup);

function page(element: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(<QueryClientProvider client={client}>
    <MemoryRouter initialEntries={["/w/ws-1/agents/managed/agent-1"]}>
      <Routes><Route path="/w/:workspaceId/agents/*" element={element} /></Routes>
    </MemoryRouter>
  </QueryClientProvider>);
}

it("shows the two newest releases for this agent and opens the full history", async () => {
  vi.mocked(autopilotApi.autopilotPublishedAgentsList)
    .mockResolvedValueOnce({ ...ok([release(1), release(99, { agentId: "other" })]), nextCursor: "next" })
    .mockResolvedValueOnce(ok([release(2), release(4)]));
  const viewAll = vi.fn();
  const user = userEvent.setup();
  page(<ManagedAgentRecentReleases workspaceId="ws-1" agentId="agent-1" publishedVersion={2} onViewAll={viewAll} />);

  const section = (await screen.findByRole("heading", { name: "最近发布" })).closest("section")!;
  await waitFor(() => expect(within(section).getAllByRole("listitem")).toHaveLength(2));
  const rows = within(section).getAllByRole("listitem");
  expect(rows.map((row) => row.textContent)).toEqual(["v4可供 Automation 使用", "v2当前可供 Automation 使用"]);
  expect(within(section).queryByText("v99")).toBeNull();
  expect(within(section).queryByText(/sha256/)).toBeNull();
  await user.click(within(section).getByRole("button", { name: "查看全部" }));
  expect(viewAll).toHaveBeenCalledOnce();
  expect(autopilotApi.autopilotPublishedAgentsList).toHaveBeenCalledTimes(2);
});

it("reveals real version fields and retries an availability change against the selected version", async () => {
  vi.mocked(autopilotApi.autopilotPublishedAgentsList).mockResolvedValue(ok([
    release(2, { compatibility: "unavailable", reason: "version_revoked" }),
    release(4, { environmentId: "env-prod" }),
  ]));
  vi.mocked(autopilotApi.autopilotAgentReleaseAvailabilitySet)
    .mockRejectedValueOnce(new Error("temporary failure"))
    .mockResolvedValueOnce(ok({ availability: "draining" }));
  const user = userEvent.setup();
  page(<ManagedAgentReleases workspaceId="ws-1" agentId="agent-1" publishedVersion={2} />);

  const detail = await screen.findByRole("button", { name: "查看 v4 详情" });
  expect(screen.queryByText("env-prod")).toBeNull();
  detail.focus();
  await user.keyboard("{Enter}");
  expect(detail.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText("env-prod")).toBeTruthy();
  expect(screen.getByText("sha256:4")).toBeTruthy();
  expect(screen.getByText("原始名称")).toBeTruthy();
  expect(screen.queryByText(/发布时间|发布快照/)).toBeNull();
  await user.click(screen.getByRole("button", { name: "关闭新绑定" }));
  const dialog = await screen.findByRole("dialog", { name: "关闭新绑定" });
  expect(within(dialog).getByText("原始名称 · v4")).toBeTruthy();
  await user.click(within(dialog).getByRole("button", { name: "确认更新" }));
  expect(await within(dialog).findByRole("alert")).toBeTruthy();
  await user.click(within(dialog).getByRole("button", { name: "确认更新" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(autopilotApi.autopilotAgentReleaseAvailabilitySet).toHaveBeenCalledTimes(2);
  expect(autopilotApi.autopilotAgentReleaseAvailabilitySet).toHaveBeenLastCalledWith("agent-1", 4, { workspaceId: "ws-1", availability: "draining" });

  await user.click(screen.getByRole("button", { name: "查看 v2 详情" }));
  expect(screen.getByRole("button", { name: "允许新绑定" })).toBeTruthy();
  expect(screen.queryByText("version_revoked")).toBeNull();
});

it("retries catalog and reference failures independently, then queries the chosen version with links", async () => {
  vi.mocked(autopilotApi.autopilotPublishedAgentsList)
    .mockRejectedValueOnce(new Error("catalog unavailable"))
    .mockResolvedValue(ok([release(1), release(3)]));
  vi.mocked(autopilotApi.autopilotAgentUsageList)
    .mockRejectedValueOnce(new Error("usage unavailable"))
    .mockImplementation(async (_agentId, params) => params.version === 3
      ? { ...ok([{ kind: "run", runId: "run/3", agentVersion: 3 }]), total: 1 }
      : { ...ok([{ kind: "published", definitionId: "flow-1", agentVersion: 1 }]), total: 1 });
  const user = userEvent.setup();
  page(<ManagedAgentReleases workspaceId="ws-1" agentId="agent-1" />);

  await waitFor(() => expect(screen.getAllByRole("alert")).toHaveLength(2));
  const catalogAlert = screen.getAllByRole("alert")[0];
  await user.click(within(catalogAlert).getByRole("button", { name: "重试" }));
  expect(await screen.findByRole("button", { name: "查看 v3 详情" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "查看引用影响" }));
  const usageAlert = await screen.findByRole("alert");
  await user.click(within(usageAlert).getByRole("button", { name: "重试" }));
  expect((await screen.findByRole("link", { name: "flow-1" })).getAttribute("href")).toBe("/w/ws-1/agents/flows/flow-1");
  await user.click(screen.getByRole("combobox", { name: "引用版本" }));
  await user.click(screen.getByRole("option", { name: "原始名称 · v3" }));
  expect((await screen.findByRole("link", { name: "run/3" })).getAttribute("href")).toBe("/w/ws-1/agents/runs/run%2F3");
  expect(autopilotApi.autopilotAgentUsageList).toHaveBeenLastCalledWith("agent-1", { workspaceId: "ws-1", version: 3 }, expect.anything());
  expect(screen.queryByRole("link", { name: "flow-1" })).toBeNull();
});

it("keeps dependency compatibility distinct from binding status and prevents changes on stale results", async () => {
  const item = release(3, { compatibility: "unavailable", reason: "execution_dependency_unavailable" });
  vi.mocked(autopilotApi.autopilotPublishedAgentsList)
    .mockResolvedValueOnce(ok([item]))
    .mockRejectedValueOnce(new Error("refresh failed"))
    .mockResolvedValue(ok([item]));
  vi.mocked(autopilotApi.autopilotAgentReleaseAvailabilitySet).mockResolvedValue(ok({ availability: "draining" }));
  const user = userEvent.setup();
  page(<ManagedAgentReleases workspaceId="ws-1" agentId="agent-1" />);

  await user.click(await screen.findByRole("button", { name: "查看 v3 详情" }));
  expect(screen.getByText("执行依赖不可用")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "关闭新绑定" }));
  const dialog = await screen.findByRole("dialog", { name: "关闭新绑定" });
  await user.click(within(dialog).getByRole("button", { name: "确认更新" }));
  expect(await screen.findByText("正在显示上次读取的结果。")).toBeTruthy();
  expect(screen.getByRole("button", { name: "关闭新绑定" })).toHaveProperty("disabled", true);
  await user.click(within(screen.getByRole("alert")).getByRole("button", { name: "重试" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "关闭新绑定" })).toHaveProperty("disabled", false));
});

it("shows loading, retry and an empty result, and discards an open action when the agent changes", async () => {
  let rejectCatalog: (error: Error) => void = () => {};
  vi.mocked(autopilotApi.autopilotPublishedAgentsList)
    .mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectCatalog = reject; }))
    .mockResolvedValueOnce(ok([]));
  const user = userEvent.setup();
  const viewAll = vi.fn();
  const { unmount } = page(<ManagedAgentRecentReleases workspaceId="ws-1" agentId="agent-1" onViewAll={viewAll} />);
  expect(screen.getByRole("status").textContent).toContain("加载");
  rejectCatalog(new Error("catalog unavailable"));
  const alert = await screen.findByRole("alert");
  await user.click(within(alert).getByRole("button", { name: "重试" }));
  expect(await screen.findByText("这个 Agent 尚未发布。")).toBeTruthy();
  unmount();

  vi.mocked(autopilotApi.autopilotPublishedAgentsList).mockResolvedValue(ok([release(1), release(2, { agentId: "agent-2" })]));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = (agentId: string) => <QueryClientProvider client={client}>
    <MemoryRouter initialEntries={["/w/ws-1/agents/managed/agent-1"]}><Routes>
      <Route path="/w/:workspaceId/agents/*" element={<ManagedAgentReleases workspaceId="ws-1" agentId={agentId} />} />
    </Routes></MemoryRouter>
  </QueryClientProvider>;
  const rendered = render(view("agent-1"));
  await user.click(await screen.findByRole("button", { name: "查看 v1 详情" }));
  await user.click(screen.getByRole("button", { name: "撤销执行授权" }));
  expect(await screen.findByRole("dialog")).toBeTruthy();
  rendered.rerender(view("agent-2"));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(await screen.findByRole("button", { name: "查看 v2 详情" })).toBeTruthy();
  expect(autopilotApi.autopilotAgentReleaseAvailabilitySet).not.toHaveBeenCalled();
});
