// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  MemoryRouter,
  Route,
  Routes,
  useLocation,
  useNavigate,
} from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { RuntimeInstancesPage } from "./runtime-instances-page";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("RuntimeInstancesPage", () => {
  it("defaults to the personal cloud inventory and states its API scope", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(rpcResponse([])));
    renderPage();
    expect(
      await screen.findByRole("region", { name: "分类运行实例" }),
    ).toBeTruthy();
    expect(
      screen
        .getByRole("tab", { name: "SkyBot" })
        .getAttribute("aria-selected"),
    ).toBe("true");
    expect(screen.getByText(/仅显示当前登录用户可见的云电脑/)).toBeTruthy();
    expect(screen.getByRole("heading", { name: "运行实例" })).toBeTruthy();
  });

  it("keeps missing cloud storage and status explicitly unknown", async () => {
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockResolvedValue(
          rpcResponse([
            { id: "cloud-1", name: "我的开发机", ownerId: "user-1" },
          ]),
        ),
    );
    renderPage();
    expect(await screen.findByText("我的开发机")).toBeTruthy();
    expect(screen.getByText("规格未上报 · 持久卷容量未上报")).toBeTruthy();
    expect(screen.getByText("状态未上报")).toBeTruthy();
    expect(screen.queryByText(/undefined GiB/)).toBeNull();
  });

  it("keeps Task and resource states separate in the Workflow inventory", async () => {
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockResolvedValue(
          rpcResponse([
            runtime("runtime-running", "running"),
            runtime("runtime-retained", "retained"),
          ]),
        ),
    );
    renderPage("workflow");
    expect(
      (await screen.findAllByText("runtime-running")).length,
    ).toBeGreaterThan(0);
    expect(screen.getAllByText("runtime-retained").length).toBeGreaterThan(0);
    expect(
      screen.getByText(/Task completed · 集群 sandbox-retained · 保留至/),
    ).toBeTruthy();
    expect(screen.getByText(/Task 完成不代表 Sandbox 已回收/)).toBeTruthy();
    expect(
      screen.getAllByRole("link", { name: "查看 Task 运行详情" }),
    ).toHaveLength(2);
  });

  it("旧本机分类只显示云端清单，且不读取机器 API", async () => {
    const fetch = vi.fn().mockResolvedValue(rpcResponse([]));
    vi.stubGlobal("fetch", fetch);
    renderPage("local");
    await waitFor(() => expect(fetch).toHaveBeenCalled());
    expect(screen.getByRole("tab", { name: "SkyBot" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.queryByRole("tab", { name: "本地机器" })).toBeNull();
    expect(fetch.mock.calls.every(([input]) => !String(input).includes("machines"))).toBe(true);
  });

  it("resets a category filter after browser back navigation", async () => {
    const user = userEvent.setup();
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation(async (input: RequestInfo | URL) => {
        const path = new URL(String(input), "http://console.local").pathname;
        if (path.endsWith("machines-list"))
          return {
            ok: true,
            json: async () => ({
              machines: [{ id: "mac-1", displayName: "工作 Mac", revision: 1 }],
            }),
          };
        if (path.endsWith("machines/status"))
          return { ok: true, json: async () => ({ online: false }) };
        return rpcResponse([
          {
            id: "cloud-1",
            name: "我的开发机",
            ownerId: "user-1",
            status: "running",
            size: "small",
            storageGiB: 20,
          },
        ]);
      }),
    );
    renderPage(undefined, true);
    expect(await screen.findByText("我的开发机")).toBeTruthy();
    await user.click(screen.getByRole("combobox", { name: "资源状态筛选" }));
    await user.click(screen.getByRole("option", { name: "running" }));
    await user.click(screen.getByRole("tab", { name: "Task Flow" }));
    expect(screen.getByRole("tab", { name: "Task Flow" }).getAttribute("aria-selected")).toBe("true");
    await user.click(screen.getByRole("button", { name: "浏览器返回" }));
    expect(await screen.findByText("我的开发机")).toBeTruthy();
    expect(screen.getByText("1 / 1")).toBeTruthy();
  });

  it("does not infer a resource instance from a Fusion Agents Run", async () => {
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockResolvedValue(
          rpcResponse([
            {
              id: "run-1",
              workspaceId: "platform-engineering",
              definitionId: "daily-report",
              revision: 1,
              digest: "digest",
              status: "completed",
              inputs: {},
              nodes: [],
              createdBy: "user-1",
              createdAt: "2026-09-24T00:00:00Z",
              updatedAt: "2026-09-24T00:00:00Z",
            },
          ]),
        ),
    );
    renderPage("agents");
    expect(await screen.findByText("daily-report")).toBeTruthy();
    expect(screen.getByText(/资源实例未上报/)).toBeTruthy();
    expect(screen.getByText(/接口未提供实际资源实例及回收状态/)).toBeTruthy();
  });

  it("旧 Provider 入口跳转到平台目录，不再读取或写入 Workspace 运行策略", async () => {
    const fetch = vi.fn();
    vi.stubGlobal("fetch", fetch);
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter
          initialEntries={["/w/platform-engineering/runtimes?view=providers"]}
        >
          <Routes>
            <Route
              path="/w/:workspaceId/runtimes"
              element={<RuntimeInstancesPage />}
            />
            <Route
              path="/w/:workspaceId/settings"
              element={<RedirectTarget />}
            />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    expect(
      await screen.findByText("?section=platform-sandbox&runtimeTab=clusters"),
    ).toBeTruthy();
    expect(fetch).not.toHaveBeenCalled();
    expect(screen.queryByText("业务分配")).toBeNull();
  });

  it("uses the shared semantic table for Workflow resources", async () => {
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockResolvedValue(
          rpcResponse([runtime("runtime-running", "running")]),
        ),
    );
    renderPage("workflow");
    const table = await screen.findByRole("table", {
      name: "Task Flow列表",
    });
    expect(table.getAttribute("data-slot")).toBe("table");
    expect(table.querySelectorAll("thead th")).toHaveLength(6);
    expect(table.querySelectorAll("tbody td")).toHaveLength(6);
  });

  it("keeps the detail focused on the Sandbox instance and its recycle deadline", async () => {
    vi.stubGlobal(
      "fetch",
      runtimeFetch(runtime("sandbox-fcc23c7313afe320", "retained")),
    );
    renderDetail();

    expect(
      await screen.findByRole("heading", { name: "sandbox-fcc23c7313afe320" }),
    ).toBeTruthy();
    expect(screen.getByText("default-runner")).toBeTruthy();
    expect(screen.getByText("v1.4.2")).toBeTruthy();
    expect(screen.getAllByText("owner-7").length).toBeGreaterThan(0);
    expect(screen.getByText("冻结资源配置 · Revision 1")).toBeTruthy();
    expect(screen.getAllByText(/剩余 .*天/).length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "打开 Terminal" })).toBeTruthy();
    expect(screen.getByRole("button", { name: /打开 Task/ })).toBeTruthy();
    expect(screen.queryByRole("button", { name: /打开 Agent/ })).toBeNull();
    expect(screen.queryByText("执行状态")).toBeNull();
    expect(screen.queryByText("当前 WorkNode")).toBeNull();
    expect(screen.queryByText(/Attempt/)).toBeNull();
  });

  it("does not offer a Task action when the Sandbox has no Task association", async () => {
    vi.stubGlobal(
      "fetch",
      runtimeFetch({
        ...runtime("sandbox-orphan", "running"),
        taskId: "",
        taskTitle: "",
      }),
    );
    renderDetail("sandbox-orphan");

    expect(
      await screen.findByRole("heading", { name: "sandbox-orphan" }),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: /打开 Task/ })).toBeNull();
    expect(screen.queryByText("关联 Task")).toBeNull();
  });

  it("does not expose manual Sandbox reclamation for a failed Task", async () => {
    vi.stubGlobal(
      "fetch",
      runtimeFetch(
        { ...runtime("sandbox-failed", "retained"), taskStatus: "failed" },
        true,
      ),
    );
    renderDetail("task-failed");

    expect(
      await screen.findByRole("heading", { name: "sandbox-failed" }),
    ).toBeTruthy();
    expect(screen.queryByRole("button", { name: "回收实例" })).toBeNull();
  });
});

function BackControl() {
  const navigate = useNavigate();
  return <button onClick={() => navigate(-1)}>浏览器返回</button>;
}

function renderPage(
  category?: "workflow" | "agents" | "local",
  withBack = false,
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter
        initialEntries={[
          `/w/platform-engineering/runtimes${category ? `?category=${category}` : ""}`,
        ]}
      >
        {withBack && <BackControl />}
        <Routes>
          <Route
            path="/w/:workspaceId/runtimes"
            element={<RuntimeInstancesPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function renderDetail(taskId = "task-retained") {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <MemoryRouter
        initialEntries={[`/w/platform-engineering/runtimes/${taskId}`]}
      >
        <Routes>
          <Route
            path="/w/:workspaceId/runtimes/:taskId"
            element={<RuntimeInstancesPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function runtime(runtimeId: string, state: "running" | "retained") {
  return {
    runtimeId,
    taskId: `task-${state}`,
    workspaceId: "platform-engineering",
    taskTitle: `${state} task`,
    state,
    taskStatus: state === "running" ? "running" : "completed",
    ready: true,
    providerId: "agent-sandbox",
    providerInstanceId: `sandbox-${state}`,
    sandboxType: "default-runner",
    sandboxTypeVersion: "1.4.2",
    ownerUserId: "owner-7",
    runtimeGeneration: 1,
    executionGeneration: 1,
    runtime: {
      id: "default",
      revision: 1,
      runnerImage: "runner@sha256:test",
      cpuRequestMillis: 100,
      memoryRequestMiB: 128,
      cpuLimitMillis: 500,
      memoryLimitMiB: 512,
      maxRetentionSeconds: 3600,
      updatedAt: "2026-08-13T00:00:00Z",
    },
    createdAt: "2026-08-13T00:00:00Z",
    retainUntil: "2099-08-15T12:00:00Z",
  };
}

function runtimeFetch(value: ReturnType<typeof runtime>, isAdmin = false) {
  return vi.fn().mockImplementation(async (input: RequestInfo | URL) => {
    const path = new URL(String(input), "http://console.local").pathname;
    const result =
      path === "/api/v1/auth/me"
        ? { userId: "owner-7", displayName: "Owner", isAdmin }
        : value;
    return rpcResponse(result);
  });
}

function rpcResponse(result: unknown) {
  return {
    ok: true,
    json: async () => ({ code: "ok", info: "", data: result }),
  };
}

function RedirectTarget() {
  return <output>{useLocation().search}</output>;
}
