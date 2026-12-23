import { describe, expect, it } from "vitest";
import type { SandboxRuntimeCatalog } from "../lib/types";
import { validRuntimeCatalog } from "./runtime-environment-model";
import { availableRuntimeImage, defaultDiskId, editableRuntimeCatalog, replaceRuntimeImages, runtimeDisks, runtimeImages, selectedRuntimeImage, validImageEntry, type RuntimeSettingsCatalog } from "./runtime-settings-model";

const resource = { id: "standard", name: "Standard", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 4000, memoryLimitMiB: 8192 };
const pinned = `registry.test/runtime@sha256:${"a".repeat(64)}`;
const legacy: SandboxRuntimeCatalog = {
  revision: 12, updatedAt: "2026-11-05T00:00:00Z",
  development: { images: [{ id: "ubuntu", name: "Ubuntu", operatingSystem: "ubuntu", image: pinned }], sizes: [resource, { ...resource, id: "large", name: "Large", diskGiB: 200 }], defaultImageId: "ubuntu", defaultSizeId: "large" },
  workflow: { image: pinned, resources: resource, maxRetentionSeconds: 3600 },
  agents: { image: pinned, resources: resource, maxRetentionSeconds: 3600 },
  serverless: { image: "registry.test/legacy:v1", sizes: [resource], defaultSizeId: resource.id, maxRetentionSeconds: 3600 },
};

describe("正式运行配置的无损兼容", () => {
  it("旧磁盘容量分离为独立目录，默认沿用原计算规格容量", () => {
    expect(runtimeDisks(legacy).map(item => item.capacityGiB)).toEqual([50, 200]);
    expect(defaultDiskId(legacy)).toBe("disk-200");
    const draft = editableRuntimeCatalog(legacy);
    expect(draft.revision).toBe(12);
    expect(draft.development.defaultSizeId).toBe("large");
    expect(draft.development.defaultDiskId).toBe("disk-200");
    expect(draft.serverless).toEqual(legacy.serverless);
    expect(legacy.development).not.toHaveProperty("disks");
  });
  it("已经保存的空镜像和磁盘目录不被历史投影重新填充", () => {
    const value: RuntimeSettingsCatalog = { ...legacy, images: [], development: { ...legacy.development, disks: [], defaultDiskId: "deleted" } };
    expect(runtimeImages(value)).toEqual([]); expect(runtimeDisks(value)).toEqual([]);
    expect(defaultDiskId(value)).toBe("deleted");
    expect(availableRuntimeImage(value, "development")).toBe(false);
    expect(validRuntimeCatalog(value, legacy, "development")).toBe(false);
  });
  it("镜像默认以ID为权威，删除后不能按相同引用偷偷替换", () => {
    const value: RuntimeSettingsCatalog = {
      ...legacy,
      images: [{ id: "replacement", name: "Replacement", image: pinned, enabled: true, uses: ["workflow"] }],
      workflow: { ...legacy.workflow, imageId: "deleted" },
    };
    expect(selectedRuntimeImage(value, "workflow")).toBeUndefined();
    expect(availableRuntimeImage(value, "workflow")).toBe(false);
    expect(value.workflow.imageId).toBe("deleted"); expect(value.workflow.image).toBe(pinned);
  });
  it("禁用或移除用途只改目录，原各场景默认和值完全保留", () => {
    const projected = editableRuntimeCatalog(legacy);
    const disabled = replaceRuntimeImages(projected, runtimeImages(projected).map(image => ({ ...image, enabled: false })));
    expect(disabled.development).toEqual(projected.development);
    expect(disabled.workflow).toEqual(projected.workflow);
    expect(disabled.agents).toEqual(projected.agents);
    expect(availableRuntimeImage(disabled, "development")).toBe(false);
    const removedUse = replaceRuntimeImages(projected, runtimeImages(projected).map(image => ({ ...image, uses: ["workflow"] })));
    expect(availableRuntimeImage(removedUse, "development")).toBe(false);
    expect(validRuntimeCatalog(removedUse, projected, "development")).toBe(false);
  });
  it("只更新预留量，旧上限保持待修正，不影响其他场景", () => {
    const old = structuredClone(legacy);
    old.development.sizes = [{ ...resource, cpuRequestMillis: 250, memoryRequestMiB: 512, cpuLimitMillis: 1000, memoryLimitMiB: 2048 }];
    old.development.defaultSizeId = "standard";
    const draft = editableRuntimeCatalog(old, "development");
    expect(draft.development.sizes[0]).toMatchObject({ cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 1000, memoryLimitMiB: 2048 });
    expect(validRuntimeCatalog(draft, old, "development")).toBe(false);
    expect(editableRuntimeCatalog(old, "workflow").development.sizes).toEqual(old.development.sizes);
    expect(old.development.sizes[0].cpuRequestMillis).toBe(250);
  });
  it("新增镜像需要Digest、唯一引用和至少一个用途，历史tag允许编辑元信息", () => {
    const image = { id: "new", name: "New", image: pinned, enabled: true, uses: ["development" as const] };
    expect(validImageEntry(image, [])).toBe(true);
    expect(validImageEntry({ ...image, uses: [] }, [])).toBe(false);
    expect(validImageEntry({ ...image, image: "registry.test/new:v1" }, [])).toBe(false);
    expect(validImageEntry(image, [{ ...image, id: "existing" }])).toBe(false);
    const old = { ...image, image: "registry.test/old:v1" };
    expect(validImageEntry({ ...old, name: "Renamed" }, [old], old)).toBe(true);
  });
  it("轻量云电脑规格保留自身资源下限并通过开发机运行目录校验", () => {
    const withCompanion: SandboxRuntimeCatalog = {
      ...legacy,
      development: {
        ...legacy.development,
        sizes: [
          { id: "companion-slim", name: "轻量协调型", tier: "companion", diskGiB: 10, cpuRequestMillis: 250, memoryRequestMiB: 768, cpuLimitMillis: 1000, memoryLimitMiB: 2048 },
          ...legacy.development.sizes,
        ],
      },
    };
    const draft = editableRuntimeCatalog(withCompanion, "development");
    expect(draft.development.sizes[0]).toMatchObject({ id: "companion-slim", tier: "companion", cpuRequestMillis: 250, memoryRequestMiB: 768 });
    expect(draft.development.disks?.some(disk => disk.capacityGiB === 10)).toBe(false);
    expect(validRuntimeCatalog(draft, withCompanion, "development")).toBe(true);
  });
});
