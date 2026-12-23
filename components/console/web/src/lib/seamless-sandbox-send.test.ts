// @vitest-environment jsdom
import { describe, expect, it, vi } from "vitest";
import { ApiClientError } from "../api/errors";
import {
  ensureCloudSandboxReadySharedWithTransport,
  withCloudSandboxAutoWakeCore,
  type SandboxWakeTransport,
} from "./cloud-sandbox-wake";
import type { DevelopmentEnvironment, SandboxRuntimeCatalog } from "./types";

function makeEnv(overrides: Partial<DevelopmentEnvironment> = {}): DevelopmentEnvironment {
  return {
    id: "env-1",
    ownerId: "u-1",
    name: "Personal Agent Sandbox",
    size: "small",
    imageTemplateId: "img-1",
    operatingSystem: "linux",
    cpuMillis: 2000,
    memoryMiB: 4096,
    storageGiB: 20,
    pvcName: "pvc-u-1",
    storageClassName: "standard",
    status: "running",
    desiredState: "running",
    ready: true,
    generation: 1,
    idleTimeoutMinutes: 60,
    managedServices: [
      {
        id: "workspace-api",
        displayName: "Workspace API",
        port: 8081,
        protocol: "http",
        exposure: "internal",
        userVisible: true,
        health: { state: "healthy", checkedAt: new Date().toISOString() },
      },
    ],
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt: "2026-12-01T00:00:00Z",
    lastActivityAt: "2026-12-01T00:00:00Z",
    backupStatus: "none",
    legacyMigrationStatus: "none",
    ...overrides,
  };
}

const catalog: SandboxRuntimeCatalog = {
  development: {
    defaultImageId: "img-default",
    defaultSizeId: "size-default",
    images: [{ id: "img-default", label: "Default" }],
    sizes: [{ id: "size-default", label: "2C4G", cpu: "2", memory: "4Gi", storage: "20Gi" }],
  },
} as unknown as SandboxRuntimeCatalog;

describe("云电脑写操作自动唤醒核心逻辑", () => {
  it("休眠时遇到 chat.agent_server_unavailable 自动拉起并持同一幂等键重试成功", async () => {
    const stopped = makeEnv({ ready: false, status: "stopped", desiredState: "stopped", managedServices: [] });
    const starting = makeEnv({ ready: false, status: "starting", desiredState: "running", managedServices: [] });
    const ready = makeEnv();
    let current: DevelopmentEnvironment = stopped;
    let listCalls = 0;

    const transport: SandboxWakeTransport = {
      listDevelopmentEnvironments: vi.fn(async () => {
        listCalls += 1;
        if (listCalls >= 2) current = ready;
        return [current];
      }),
      createDevelopmentEnvironment: vi.fn(),
      startDevelopmentEnvironment: vi.fn(async () => {
        current = starting;
        return starting;
      }),
      getSandboxRuntimeOptions: vi.fn(async () => catalog),
    };

    const keys: string[] = [];
    const fixedKey = "fixed-archive-key";
    let attempts = 0;
    const result = await withCloudSandboxAutoWakeCore(async () => {
      keys.push(fixedKey);
      attempts += 1;
      if (attempts === 1) {
        throw new ApiClientError(503, "chat.agent_server_unavailable", "unavailable", null);
      }
      return { archived: true };
    }, transport, { environment: { kind: "cloud" }, workspaceId: "ws-1" });

    expect(result).toEqual({ archived: true });
    expect(keys).toEqual([fixedKey, fixedKey]);
    expect(transport.startDevelopmentEnvironment).toHaveBeenCalledTimes(1);
    expect(transport.startDevelopmentEnvironment).toHaveBeenCalledWith("env-1");
    expect(transport.createDevelopmentEnvironment).not.toHaveBeenCalled();
  });

  it("未创建个人沙箱时自动创建并传入 configurationWorkspaceId", async () => {
    const ready = makeEnv();
    let envs: DevelopmentEnvironment[] = [];

    const transport: SandboxWakeTransport = {
      listDevelopmentEnvironments: vi.fn(async () => envs),
      createDevelopmentEnvironment: vi.fn(async () => {
        envs = [ready];
        return ready;
      }),
      startDevelopmentEnvironment: vi.fn(),
      getSandboxRuntimeOptions: vi.fn(async () => catalog),
    };

    let attempts = 0;
    const result = await withCloudSandboxAutoWakeCore(async () => {
      attempts += 1;
      if (attempts === 1) {
        throw new ApiClientError(503, "chat.agent_server_unavailable", "unavailable", null);
      }
      return "created-ok";
    }, transport, { environment: { kind: "cloud" }, workspaceId: "ws-create" });

    expect(result).toBe("created-ok");
    expect(transport.getSandboxRuntimeOptions).toHaveBeenCalledTimes(1);
    expect(transport.createDevelopmentEnvironment).toHaveBeenCalledWith({
      name: "Personal Agent Sandbox",
      size: "size-default",
      imageTemplateId: "img-default",
      idleTimeoutMinutes: 60,
      configurationWorkspaceId: "ws-create",
    });
    expect(transport.startDevelopmentEnvironment).not.toHaveBeenCalled();
  });

  it("并发写请求共享单次 startDevelopmentEnvironment 调用", async () => {
    const stopped = makeEnv({ ready: false, status: "stopped", desiredState: "stopped", managedServices: [] });
    const starting = makeEnv({ ready: false, status: "starting", desiredState: "running", managedServices: [] });
    const ready = makeEnv();
    let current = stopped;
    let pollCount = 0;

    const transport: SandboxWakeTransport = {
      listDevelopmentEnvironments: vi.fn(async () => {
        pollCount += 1;
        if (pollCount >= 3) current = ready;
        return [current];
      }),
      createDevelopmentEnvironment: vi.fn(),
      startDevelopmentEnvironment: vi.fn(async () => {
        current = starting;
        await new Promise((resolve) => setTimeout(resolve, 20));
        return starting;
      }),
      getSandboxRuntimeOptions: vi.fn(async () => catalog),
    };

    const runOp = (id: string) => {
      let n = 0;
      return withCloudSandboxAutoWakeCore(async () => {
        n += 1;
        if (n === 1) throw new ApiClientError(503, "chat.agent_server_unavailable", "unavailable", null);
        return id;
      }, transport, { environment: { kind: "cloud" }, workspaceId: "ws-1" });
    };

    const results = await Promise.all([runOp("op-1"), runOp("op-2")]);
    expect(results).toEqual(["op-1", "op-2"]);
    expect(transport.startDevelopmentEnvironment).toHaveBeenCalledTimes(1);
  });

  it.each(["deleted", "recovery_failed", "legacy_unrecoverable"] as const)(
    "封闭恢复态 (%s) 快速失败不新建或启动沙箱并保留原错误",
    async (status) => {
      const blocked = makeEnv({ ready: false, status, desiredState: "stopped" });
      const transport: SandboxWakeTransport = {
        listDevelopmentEnvironments: vi.fn(async () => [blocked]),
        createDevelopmentEnvironment: vi.fn(),
        startDevelopmentEnvironment: vi.fn(),
        getSandboxRuntimeOptions: vi.fn(),
      };
      const originErr = new ApiClientError(503, "chat.agent_server_unavailable", "agent unavailable", null);

      await expect(
        withCloudSandboxAutoWakeCore(async () => {
          throw originErr;
        }, transport, { environment: { kind: "cloud" }, workspaceId: "ws-1" }),
      ).rejects.toBe(originErr);

      expect(transport.createDevelopmentEnvironment).not.toHaveBeenCalled();
      expect(transport.startDevelopmentEnvironment).not.toHaveBeenCalled();
    },
  );

  it("machine 环境不触发云端沙箱唤醒", async () => {
    const transport: SandboxWakeTransport = {
      listDevelopmentEnvironments: vi.fn(),
      createDevelopmentEnvironment: vi.fn(),
      startDevelopmentEnvironment: vi.fn(),
      getSandboxRuntimeOptions: vi.fn(),
    };
    const originErr = new ApiClientError(503, "chat.agent_server_unavailable", "machine offline", null);

    await expect(
      withCloudSandboxAutoWakeCore(async () => {
        throw originErr;
      }, transport, { environment: { kind: "machine", machineId: "mac-1" }, workspaceId: "ws-1" }),
    ).rejects.toBe(originErr);

    expect(transport.listDevelopmentEnvironments).not.toHaveBeenCalled();
    expect(transport.startDevelopmentEnvironment).not.toHaveBeenCalled();
  });

  it("刚 ready 后瞬时 503 执行短退避重试并成功", async () => {
    const ready = makeEnv();
    const transport: SandboxWakeTransport = {
      listDevelopmentEnvironments: vi.fn(async () => [ready]),
      createDevelopmentEnvironment: vi.fn(),
      startDevelopmentEnvironment: vi.fn(),
      getSandboxRuntimeOptions: vi.fn(),
    };

    let attempts = 0;
    const result = await withCloudSandboxAutoWakeCore(async () => {
      attempts += 1;
      if (attempts <= 2) {
        throw new ApiClientError(503, "chat.sandbox_waking", "waking", null);
      }
      return "ok-after-backoff";
    }, transport, { environment: { kind: "cloud" }, workspaceId: "ws-1" });

    expect(result).toBe("ok-after-backoff");
    expect(attempts).toBe(3);
  });

  it("chat.session_files_unavailable 触发自动唤醒并重试成功", async () => {
    const stopped = makeEnv({ ready: false, status: "stopped", desiredState: "stopped", managedServices: [] });
    const starting = makeEnv({ ready: false, status: "starting", desiredState: "running", managedServices: [] });
    const ready = makeEnv();
    let current = stopped;
    let polls = 0;
    const transport: SandboxWakeTransport = {
      listDevelopmentEnvironments: vi.fn(async () => {
        polls += 1;
        if (polls >= 2) current = ready;
        return [current];
      }),
      createDevelopmentEnvironment: vi.fn(),
      startDevelopmentEnvironment: vi.fn(async () => {
        current = starting;
        return starting;
      }),
      getSandboxRuntimeOptions: vi.fn(async () => catalog),
    };

    let attempts = 0;
    const result = await withCloudSandboxAutoWakeCore(async () => {
      attempts += 1;
      if (attempts === 1) {
        throw new ApiClientError(503, "chat.session_files_unavailable", "files unavailable", null);
      }
      return "files-ok";
    }, transport, { environment: { kind: "cloud" }, workspaceId: "ws-files" });

    expect(result).toBe("files-ok");
    expect(transport.startDevelopmentEnvironment).toHaveBeenCalledTimes(1);
  });

  it("并发调用 ensureCloudSandboxReadySharedWithTransport 共享单次启动且支持封闭恢复态拦截", async () => {
    const stopped = makeEnv({ ready: false, status: "stopped", desiredState: "stopped", managedServices: [] });
    const starting = makeEnv({ ready: false, status: "starting", desiredState: "running", managedServices: [] });
    const ready = makeEnv();
    let current = stopped;
    let polls = 0;
    const transport: SandboxWakeTransport = {
      listDevelopmentEnvironments: vi.fn(async () => {
        polls += 1;
        if (polls >= 2) current = ready;
        return [current];
      }),
      createDevelopmentEnvironment: vi.fn(),
      startDevelopmentEnvironment: vi.fn(async () => {
        current = starting;
        await new Promise((resolve) => setTimeout(resolve, 20));
        return starting;
      }),
      getSandboxRuntimeOptions: vi.fn(async () => catalog),
    };

    const onUpdated = vi.fn();
    const [first, second] = await Promise.all([
      ensureCloudSandboxReadySharedWithTransport(transport, { current: stopped, hasCurrent: true, onUpdated, workspaceId: "ws-shared" }),
      ensureCloudSandboxReadySharedWithTransport(transport, { current: stopped, hasCurrent: true, onUpdated, workspaceId: "ws-shared" }),
    ]);
    expect(first?.status).toBe("running");
    expect(second?.status).toBe("running");
    expect(transport.startDevelopmentEnvironment).toHaveBeenCalledTimes(1);
    expect(onUpdated).toHaveBeenCalledTimes(2);

    const blocked = makeEnv({ ready: false, status: "recovery_failed", desiredState: "stopped" });
    await expect(
      ensureCloudSandboxReadySharedWithTransport(transport, { current: blocked, hasCurrent: true }),
    ).rejects.toThrow("Personal sandbox requires recovery");
    expect(transport.startDevelopmentEnvironment).toHaveBeenCalledTimes(1);
  });
});
