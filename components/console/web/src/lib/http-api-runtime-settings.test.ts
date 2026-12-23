// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { getSandboxRuntime, saveSandboxRuntime } from "./http-api";
import type { SandboxRuntimeCatalog } from "./types";

const image = `registry.test/runtime@sha256:${"a".repeat(64)}`;
const resource = { id: "standard", name: "Standard", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 4000, memoryLimitMiB: 8192 };
const catalog: SandboxRuntimeCatalog = {
  revision: 7, updatedAt: "2026-11-05T00:00:00Z",
  images: [{ id: "runtime", name: "Runtime", image, enabled: true, uses: ["development", "workflow", "agents"] }],
  development: { images: [{ id: "runtime", name: "Runtime", operatingSystem: "linux", image }], sizes: [resource], defaultImageId: "runtime", defaultSizeId: "standard", disks: [{ id: "disk-large", name: "Large disk", capacityGiB: 200 }], defaultDiskId: "disk-large" },
  workflow: { imageId: "runtime", image, resources: resource, maxRetentionSeconds: 3600 },
  agents: { imageId: "runtime", image, resources: resource, maxRetentionSeconds: 7200 },
  serverless: { image, sizes: [resource], defaultSizeId: "standard", maxRetentionSeconds: 3600 },
};
afterEach(() => vi.unstubAllGlobals());

it("运行配置走真实HTTP序列化，保留统一镜像、独立磁盘、场景引用与CAS版本", async () => {
  const fetchMock = vi.fn(async (_url: string, _init: RequestInit) => ({ ok: true, json: async () => ({ code: "ok", info: "", data: catalog }) }));
  vi.stubGlobal("fetch", fetchMock);
  await expect(getSandboxRuntime()).resolves.toEqual(catalog);
  await expect(saveSandboxRuntime({ catalog, expectedRevision: 7 })).resolves.toEqual(catalog);
  expect(fetchMock.mock.calls.map(([url]) => url)).toEqual(["/api/v1/sandbox-runtime/get", "/api/v1/sandbox-runtime/save"]);
  const command = fetchMock.mock.calls[1][1];
  expect(command.method).toBe("POST");
  expect(new Headers(command.headers).has("Idempotency-Key")).toBe(true);
  const payload = JSON.parse(command.body as string);
  expect(payload).toEqual({ expectedRevision: 7, catalog: { images: catalog.images, development: catalog.development, workflow: catalog.workflow, agents: catalog.agents, serverless: catalog.serverless } });
  expect(payload.catalog.development.disks).toEqual([{ id: "disk-large", name: "Large disk", capacityGiB: 200 }]);
  expect(payload.catalog.development.defaultDiskId).toBe("disk-large");
  expect(payload.catalog.workflow.imageId).toBe("runtime");
  expect(payload.catalog.agents.imageId).toBe("runtime");
  expect(payload.catalog).not.toHaveProperty("revision");
});

it("显式清空统一镜像目录也必须传递空数组，避免恢复历史镜像", async () => {
  const fetchMock = vi.fn(async (_url: string, _init: RequestInit) => ({ ok: true, json: async () => ({ code: "ok", data: { ...catalog, images: [], revision: 8 } }) }));
  vi.stubGlobal("fetch", fetchMock);
  await saveSandboxRuntime({ catalog: { ...catalog, images: [] }, expectedRevision: 7 });
  expect(JSON.parse(fetchMock.mock.calls[0][1].body as string).catalog.images).toEqual([]);
});
