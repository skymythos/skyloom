// @vitest-environment jsdom

import { QueryClientProvider } from "@tanstack/react-query";
import { createQueryClient } from "../lib/query-feedback";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as rpc from "../lib/http-api";
import { SandboxRuntimeSettingsPage } from "./sandbox-runtime-settings-page";

const { catalog, image } = vi.hoisted(() => {
  const image = "ghcr.io/skymythos-ai/fusion@sha256:" + "a".repeat(64);
  return {
    image,
    catalog: {
      revision: 3,
      development: {
        images: [{ id: "ubuntu", name: "Ubuntu", operatingSystem: "ubuntu", image }],
        sizes: [{ id: "standard", name: "标准型", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 2000, memoryLimitMiB: 4096 }],
        defaultImageId: "ubuntu",
        defaultSizeId: "standard",
      },
      workflow: { image, resources: { id: "workflow", name: "固定规格", cpuRequestMillis: 250, memoryRequestMiB: 512, cpuLimitMillis: 2000, memoryLimitMiB: 2048 }, maxRetentionSeconds: 604800 },
      serverless: { image, sizes: [{ id: "standard", name: "标准型", cpuRequestMillis: 500, memoryRequestMiB: 1024, cpuLimitMillis: 2000, memoryLimitMiB: 2048 }], defaultSizeId: "standard", maxRetentionSeconds: 604800 },
      updatedAt: "2026-08-11T00:00:00Z",
    },
  };
});

vi.mock("../lib/auth-api", async importOriginal => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  const { useQuery } = await import("@tanstack/react-query");
  return {
    ...actual,
    AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
    getCurrentIdentity: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()),
    useCurrentIdentity: (options?: Record<string, unknown>) =>
      useQuery({ queryKey: ["auth", "me"], queryFn: () => import("../lib/http-api").then((m) => m.getCurrentIdentity()), staleTime: 60_000, retry: false, ...options }),
  };
});
vi.mock("../lib/http-api", () => ({
  getCurrentIdentity: vi.fn(),
  getSandboxRuntime: vi.fn(),
  saveSandboxRuntime: vi.fn(),
  listAgentRuntimes: vi.fn(),
  listServerlessInvocations: vi.fn(),
}));

beforeEach(() => {
  vi.mocked(rpc.getCurrentIdentity).mockResolvedValue({ userId: "admin", displayName: "Admin", isAdmin: true, workspaceMemberships: [] });
  vi.mocked(rpc.getSandboxRuntime).mockResolvedValue(catalog);
  vi.mocked(rpc.listAgentRuntimes).mockResolvedValue([{ runtimeId: "runtime-1", taskId: "task-1", workspaceId: "workspace-a", taskTitle: "Build release", state: "running", ready: true, providerId: "agent-sandbox", providerInstanceId: "orbstack-local", sandboxType: "default-runner", ownerUserId: "owner-b", runtimeGeneration: 1, executionGeneration: 1, runtime: { revision: 3, runnerImage: image, cpuRequestMillis: 250, memoryRequestMiB: 512, cpuLimitMillis: 2000, memoryLimitMiB: 2048, maxRetentionSeconds: 604800, updatedAt: "2026-08-24T08:00:00Z" }, createdAt: "2026-08-24T08:00:00Z" }]);
  vi.mocked(rpc.listServerlessInvocations).mockResolvedValue([{ id: "invoke-1", workspaceId: "workspace-a", functionId: "image-resize", taskId: "task-2", status: "failed", inputs: {}, failure: "timeout", createdBy: "owner-c", createdAt: "2026-08-24T08:00:00Z", updatedAt: "2026-08-24T08:02:00Z" }]);
});

afterEach(() => { cleanup(); vi.clearAllMocks(); });

describe("SandboxRuntimeSettingsPage", () => {
  it("不聚合个人开发机，并展示 Workflow 与 Serverless 真实实例来源", async () => {
    const user = userEvent.setup();
    renderPage();

    expect(await screen.findByRole("heading", { name: "个人云电脑" })).toBeTruthy();
    expect(screen.getByText(/个人云电脑不属于平台 Sandbox 实例聚合/)).toBeTruthy();

    await user.click(screen.getByRole("tab", { name: /工作流/ }));
    expect(await screen.findByRole("heading", { name: "工作流实例" })).toBeTruthy();
    expect(screen.getByText("runtime-1")).toBeTruthy();

    await user.click(screen.getByRole("tab", { name: /Agent 会话 Pod.*1 个实例/ }));
    expect(await screen.findByRole("heading", { name: "Agent 会话 Pod实例" })).toBeTruthy();
    expect(screen.getByText("invoke-1")).toBeTruthy();
    expect(screen.getAllByText("执行异常").length).toBeGreaterThan(0);
  });

  it("keeps instances and configuration as separate pages and guards dirty navigation", async () => {
    const user = userEvent.setup();
    renderPage();

    await user.click(await screen.findByRole("tab", { name: "配置" }));
    expect(screen.getByRole("heading", { name: "云电脑配置" })).toBeTruthy();
    expect(screen.getByRole("group", { name: "CPU · 毫核" })).toBeTruthy();
    expect(screen.getByRole("group", { name: "内存 · MiB" })).toBeTruthy();
    expect(document.querySelector('[data-slot="sandbox-resource-row"] [data-slot="resource-identity"]')).toBeTruthy();
    await user.clear(screen.getByLabelText("固定镜像"));
    await user.type(screen.getByLabelText("固定镜像"), "ghcr.io/tidemind/dev@sha256:" + "b".repeat(64));
    await user.click(screen.getByRole("tab", { name: /工作流.*1 个实例/ }));

    expect(screen.getByRole("alert").textContent).toMatch(/未保存修改/);
    expect(screen.getByRole("heading", { name: "云电脑配置" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "放弃并离开" }));
    expect(screen.getByRole("heading", { name: "工作流配置" })).toBeTruthy();
  });

  it("键盘移动类型焦点不会直接放弃草稿，确认离开后仍可继续编辑", async () => {
    const user = userEvent.setup();
    renderPage();

    await user.click(await screen.findByRole("tab", { name: "配置" }));
    await user.clear(screen.getByLabelText("固定镜像"));
    await user.type(screen.getByLabelText("固定镜像"), "ghcr.io/tidemind/dev@sha256:" + "b".repeat(64));
    const developmentTab = screen.getByRole("tab", { name: /云电脑/ });
    const workflowTab = screen.getByRole("tab", { name: /工作流.*1 个实例/ });
    developmentTab.focus();
    await user.keyboard("{ArrowRight}");
    expect(document.activeElement).toBe(workflowTab);
    expect(screen.queryByRole("alert")).toBeNull();
    await user.click(workflowTab);
    expect(screen.getByRole("alert").textContent).toMatch(/未保存修改/);
    await user.click(screen.getByRole("button", { name: "继续编辑" }));
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByRole("heading", { name: "云电脑配置" })).toBeTruthy();
    expect((screen.getByLabelText("固定镜像") as HTMLInputElement).value).toContain("sha256:");
  });

  it("saves only after the current type changes and preserves catalog CAS", async () => {
    const savedImage = "ghcr.io/tidemind/workflow@sha256:" + "c".repeat(64);
    vi.mocked(rpc.saveSandboxRuntime).mockResolvedValue({ ...catalog, revision: 4, workflow: { ...catalog.workflow, image: savedImage } });
    const user = userEvent.setup();
    const { notify } = renderPage();

    await user.click(await screen.findByRole("tab", { name: /工作流.*1 个实例/ }));
    await user.click(screen.getByRole("tab", { name: "配置" }));
    const runnerImage = screen.getByLabelText("Runner 镜像");
    await user.clear(runnerImage);
    await user.type(runnerImage, savedImage);
    await user.click(screen.getByRole("button", { name: "保存工作流配置" }));

    expect(rpc.saveSandboxRuntime).toHaveBeenCalledWith(expect.objectContaining({ expectedRevision: 3, catalog: expect.objectContaining({ development: catalog.development, workflow: expect.objectContaining({ image: savedImage }), serverless: catalog.serverless }) }));
    await waitFor(() => expect(notify.success).toHaveBeenCalledExactlyOnceWith("配置已保存"));
    expect(screen.getByText("CAS 修订 4")).toBeTruthy();
  });

  it("CAS 保存失败后只有读取最新配置才会替换草稿 revision", async () => {
    const latestImage = "ghcr.io/tidemind/workflow@sha256:" + "d".repeat(64);
    vi.mocked(rpc.getSandboxRuntime).mockResolvedValueOnce(catalog).mockResolvedValueOnce({ ...catalog, revision: 4, workflow: { ...catalog.workflow, image: latestImage } });
    vi.mocked(rpc.saveSandboxRuntime).mockRejectedValue(Object.assign(new Error("revision conflict"), {status: 409, code: "revision_conflict"}));
    const user = userEvent.setup();
    renderPage();

    await user.click(await screen.findByRole("tab", { name: /工作流.*1 个实例/ }));
    await user.click(screen.getByRole("tab", { name: "配置" }));
    await user.clear(screen.getByLabelText("Runner 镜像"));
    await user.type(screen.getByLabelText("Runner 镜像"), "ghcr.io/tidemind/workflow:stale");
    await user.click(screen.getByRole("button", { name: "保存工作流配置" }));
    expect((await screen.findByRole("alert")).textContent).toContain("资源已更新");
    expect((screen.getByLabelText("Runner 镜像") as HTMLInputElement).value).toBe("ghcr.io/tidemind/workflow:stale");
    await user.click(screen.getByRole("button", { name: "读取最新配置并放弃草稿" }));
    expect(await screen.findByText("CAS 修订 4")).toBeTruthy();
    expect((screen.getByLabelText("Runner 镜像") as HTMLInputElement).value).toBe(latestImage);
  });
});

function renderPage() {
  const notify = { success: vi.fn(), error: vi.fn(), warning: vi.fn() };
  const client = createQueryClient({ notify });
  client.setDefaultOptions({ queries: { retry: false }, mutations: { retry: false } });
  return { ...render(<QueryClientProvider client={client}><SandboxRuntimeSettingsPage workspaceId="workspace-a" /></QueryClientProvider>), notify };
}
