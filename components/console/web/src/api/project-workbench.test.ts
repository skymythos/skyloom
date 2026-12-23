import { beforeEach, expect, it, vi } from "vitest";
import { httpClient } from "./client";
import { ApiClientError } from "./errors";
import { getProjectWorkbenchAnalytics, getProjectWorkbenchEvents, getProjectWorkbenchSnapshot, type WorkbenchSnapshot } from "./project-workbench";

vi.mock("./client", () => ({ httpClient: vi.fn() }));
const input = { workspaceId: "workspace", projectId: "project", parentConversationId: "main", environment: { kind: "machine" as const, machineId: "machine-a" } };
const scope = { key: "workspace:project:main:1:machine-a", workspaceId: "workspace", projectId: "project", parentConversationId: "main", runtimeGeneration: 1, machineId: "machine-a" };
const snapshot = { schemaVersion: 1, scope, watermark: 3, sourceCursor: 3, threads: [] } as unknown as WorkbenchSnapshot;
beforeEach(() => vi.resetAllMocks());

it("生成客户端请求 D 快照并验证线程与作用域", async () => {
  vi.mocked(httpClient).mockResolvedValue({ data: snapshot });
  await expect(getProjectWorkbenchSnapshot(input)).resolves.toBe(snapshot);
  expect(httpClient).toHaveBeenCalledWith(expect.stringContaining("/api/v1/chat/project-workbench-snapshot?workspaceId=workspace&projectId=project&parentConversationId=main"), expect.objectContaining({ method: "GET", headers: { "X-Fusion-Machine-ID": "machine-a" } }));
  vi.mocked(httpClient).mockResolvedValue({ data: { ...snapshot, threads: [{ workspaceId: "other", projectId: "project", parentConversationId: "main" }] } });
  await expect(getProjectWorkbenchSnapshot(input)).rejects.toBeInstanceOf(ApiClientError);
});

it("生成客户端按游标请求事件并拒绝串项目响应", async () => {
  const events = { schemaVersion: 1, scope, events: [], nextCursor: 3, watermark: 3, resetRequired: false };
  vi.mocked(httpClient).mockResolvedValue({ data: events });
  await expect(getProjectWorkbenchEvents(input, 3)).resolves.toBe(events);
  expect(httpClient).toHaveBeenCalledWith(expect.stringContaining("afterCursor=3&limit=100"), expect.objectContaining({
    method: "GET", headers: { "X-Fusion-Machine-ID": "machine-a", "X-Fusion-Workbench-View": "projection-v1" },
  }));
  vi.mocked(httpClient).mockResolvedValue({ data: { ...events, scope: { ...scope, projectId: "other" } } });
  await expect(getProjectWorkbenchEvents(input, 3)).rejects.toBeInstanceOf(ApiClientError);
});

it("生成客户端请求指定时间窗分析并带执行环境头", async () => {
  const analytics = { from: "2026-10-13T00:00:00Z", to: "2026-10-20T00:00:00Z" };
  vi.mocked(httpClient).mockResolvedValue({ data: analytics });
  await expect(getProjectWorkbenchAnalytics(input, analytics.from, analytics.to)).resolves.toBe(analytics);
  expect(httpClient).toHaveBeenCalledWith(expect.stringContaining("/api/v1/chat/project-workbench-analytics?workspaceId=workspace&projectId=project&parentConversationId=main&from=2026-10-13T00%3A00%3A00Z&to=2026-10-20T00%3A00%3A00Z"), expect.objectContaining({ method: "GET", headers: { "X-Fusion-Machine-ID": "machine-a" } }));
});
