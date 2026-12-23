import type { SandboxDiskTemplate, SandboxRuntimeCatalog, SandboxRuntimeImage } from "../lib/types";
import { digestPinnedImage, runtimeKinds, type RuntimeKind } from "./runtime-environment-model";

export type RuntimeImage = SandboxRuntimeImage;
export type RuntimeDisk = SandboxDiskTemplate;
export type RuntimeSettingsCatalog = SandboxRuntimeCatalog;

/** 旧目录仅做无损投影；正式目录为空时不能重新引入已删除的镜像。 */
export function runtimeImages(value: SandboxRuntimeCatalog): RuntimeImage[] {
  const current = (value as RuntimeSettingsCatalog).images;
  if (current !== undefined) return current;
  const images: RuntimeImage[] = value.development.images.map(item => ({ ...item, enabled: true, uses: ["development"] }));
  for (const kind of ["workflow", "agents"] as const) {
    const reference = value[kind]?.image;
    if (!reference) continue;
    const existing = images.find(item => item.image === reference);
    if (existing) existing.uses.push(kind);
    else images.push({ id: kind, name: kind === "workflow" ? "Task" : "Automations", image: reference, enabled: true, uses: [kind] });
  }
  return images;
}

export function runtimeDisks(value: SandboxRuntimeCatalog): RuntimeDisk[] {
  const saved = (value as RuntimeSettingsCatalog).development.disks;
  if (saved !== undefined) return saved;
  const diskSizes = value.development.sizes.filter(item => item.tier !== "companion");
  const source = diskSizes.length ? diskSizes : value.development.sizes;
  const capacities = [...new Set(source.map(item => item.diskGiB || 50))];
  return capacities.map(capacityGiB => ({ id: `disk-${capacityGiB}`, name: `${capacityGiB} GiB`, capacityGiB }));
}
export function defaultDiskId(value: SandboxRuntimeCatalog) {
  const diskSizes = value.development.sizes.filter(item => item.tier !== "companion");
  const source = diskSizes.length ? diskSizes : value.development.sizes;
  return (value as RuntimeSettingsCatalog).development.defaultDiskId ?? `disk-${source.find(item => item.id === value.development.defaultSizeId)?.diskGiB || 50}`;
}

/** 固定预留量只改变新配置草稿，旧上限原样保留以便管理员修正。 */
export function editableRuntimeCatalog(value: SandboxRuntimeCatalog, kind: RuntimeKind = "development"): RuntimeSettingsCatalog {
  const next: RuntimeSettingsCatalog = structuredClone(value);
  next.images = runtimeImages(next);
  next.development.disks = runtimeDisks(next);
  next.development.defaultDiskId = defaultDiskId(next);
  if (kind === "development") {
    next.development.sizes = next.development.sizes.map(item =>
      item.tier === "companion"
        ? item
        : { ...item, cpuRequestMillis: 2000, memoryRequestMiB: 4096 },
    );
  }
  return next;
}

export function selectedRuntimeImage(value: SandboxRuntimeCatalog, kind: RuntimeKind) {
  const images = runtimeImages(value);
  return kind === "development"
    ? images.find(item => item.id === value.development.defaultImageId)
    : value[kind]?.imageId ? images.find(item => item.id === value[kind]?.imageId) : images.find(item => item.image === value[kind]?.image);
}
export function availableRuntimeImage(value: SandboxRuntimeCatalog, kind: RuntimeKind) {
  const selected = selectedRuntimeImage(value, kind);
  return Boolean(selected?.enabled && selected.uses.includes(kind));
}
export function validImageEntry(image: RuntimeImage, images: RuntimeImage[], previous?: RuntimeImage) {
  return Boolean(image.id && image.name.trim() && (digestPinnedImage(image.image) || image.image === previous?.image) &&
    image.uses.length && image.uses.every(kind => runtimeKinds.includes(kind)) && new Set(image.uses).size === image.uses.length &&
    (image.image === previous?.image || !images.some(item => item.id !== image.id && item.image.trim() === image.image.trim())));
}
export function validDiskCatalog(value: SandboxRuntimeCatalog) {
  const disks = runtimeDisks(value);
  return disks.length > 0 && disks.some(item => item.id === defaultDiskId(value)) &&
    disks.every(item => /^[a-z0-9][a-z0-9-]{0,62}$/.test(item.id) && item.name.trim() && Number.isSafeInteger(item.capacityGiB) && item.capacityGiB >= 1 && item.capacityGiB <= 65536) &&
    new Set(disks.map(item => item.id)).size === disks.length && new Set(disks.map(item => item.name.trim())).size === disks.length;
}

/** 统一目录独立维护；不修改使用方的默认值或存量实例镜像。 */
export function replaceRuntimeImages(value: SandboxRuntimeCatalog, images: RuntimeImage[]): RuntimeSettingsCatalog {
  return { ...value, images };
}
