import { translate, type Translator } from "../lib/i18n";
import { availableRuntimeImage, runtimeImages, validDiskCatalog, validImageEntry } from "./runtime-settings-model";
import type {
  SandboxClusterBinding,
  SandboxProviderInstance,
  SandboxResourceTemplate,
  SandboxRuntimeCatalog,
} from "../lib/types";

export type RuntimeKind = "development" | "workflow" | "agents";
export type RuntimeTab = "clusters" | "images" | RuntimeKind;
export function runtimeKindLabel(
  kind: RuntimeKind,
  t: Translator = (key, values) => translate("zh-CN", key, values),
) {
  if (kind === "development") return t("product.skybot");
  if (kind === "workflow") return t("settings.console.taskFlow");
  return t("product.automations");
}
export const runtimeKinds: RuntimeKind[] = [
  "development",
  "workflow",
  "agents",
];
export function allocationLabels(t: Translator = (key, values) => translate("zh-CN", key, values)) { return {
  enabled: t("runtime.runtimeEnvironmentModel.acceptNewInstances"),
  draining: t("runtime.runtimeEnvironmentModel.draining"),
  disabled: t("cowork.agentCoworkEventsPage.disabled"),
}; }

export function runtimeTab(value: string | null): RuntimeTab {
  if (value === "defaults") return "development";
  if (value === "images") return "images";
  return value === "development" || value === "workflow" || value === "agents"
    ? value
    : "clusters";
}
export function clusterName(cluster: SandboxProviderInstance) {
  return cluster.name?.trim() || cluster.id;
}
export function binding(
  catalog: SandboxRuntimeCatalog,
  kind: RuntimeKind,
): Required<SandboxClusterBinding> {
  return {
    clusterIds: catalog[kind]?.clusterIds ?? [],
    clusterId: catalog[kind]?.clusterId ?? "",
  };
}
/** 用途只从服务端已保存的成员列表反向投影，非默认成员也属于已绑定用途。 */
export function clusterUses(catalog: SandboxRuntimeCatalog, id: string) {
  return runtimeKinds.filter((kind) =>
    binding(catalog, kind).clusterIds.includes(id),
  );
}
export function setBinding(
  catalog: SandboxRuntimeCatalog,
  kind: RuntimeKind,
  next: Required<SandboxClusterBinding>,
): SandboxRuntimeCatalog {
  const current = catalog[kind];
  if (!current) return catalog;
  return { ...catalog, [kind]: { ...current, ...next } };
}
/** 持久能力读取服务端适配器事实，外部 v1 lifecycle 不代表停止/恢复能力。 */
export function capabilityReason(
  cluster: SandboxProviderInstance | undefined,
  kind: RuntimeKind, t: Translator = (key, values) => translate("zh-CN", key, values)
): string | null {
  if (!cluster) return t("runtime.runtimeEnvironmentModel.clusterIsNotInTheCurrentCatalog");
  if (kind === "development" && cluster.supportsPersistentWorkspace !== true)
    return cluster.supportsPersistentWorkspace === false
      ? t("runtime.runtimeEnvironmentModel.persistentWorkspacesAndStopRecoveryAreUnsupported")
      : t("runtime.runtimeEnvironmentModel.persistentWorkspaceCapabilityIsUnconfirmed");
  if (kind !== "development" && cluster.providerId !== "e2b")
    return t("runtime.runtimeEnvironmentModel.standardE2BClusterRequired");
  if (!cluster.protocolVersions.includes("fusion.provider/v1"))
    return t("runtime.runtimeEnvironmentModel.runtimeProtocolMismatch");
  if (!cluster.artifactKinds.includes("oci-image")) return t("runtime.runtimeEnvironmentModel.runtimeImagesAreUnsupported");
  const requiredFeatures =
    cluster.providerId === "e2b"
      ? ["bootstrap", "lifecycle", "runner-access"]
      : ["bootstrap", "lifecycle", "runner-access", "secret-lease"];
  if (
    !requiredFeatures.every((name) =>
      cluster.features.some(
        (feature) => feature.name === name && feature.version >= 1,
      ),
    )
  )
    return t("runtime.runtimeEnvironmentModel.requiredRuntimeCapabilitiesAreMissing");
  return null;
}
export function bindingReason(
  cluster: SandboxProviderInstance | undefined,
  kind: RuntimeKind, t: Translator = (key, values) => translate("zh-CN", key, values)
) {
  const reason = capabilityReason(cluster, kind, t);
  if (reason || !cluster) return reason;
  if (cluster.state !== "enabled") return allocationLabels(t)[cluster.state];
  if (cluster.capacity === "exhausted") return t("runtime.runtimeEnvironmentModel.capacityExhausted");
  return null;
}
export function connectionLabel(cluster: SandboxProviderInstance, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  return cluster.connectionStatus === "mounted"
    ? t("runtime.runtimeEnvironmentModel.assembled")
    : cluster.connectionStatus === "registered"
      ? t("runtime.runtimeEnvironmentModel.registeredOnly")
      : t("runtime.runtimeEnvironmentModel.assemblyStatusUnknown");
}
function validBinding(value: SandboxClusterBinding) {
  const ids = value.clusterIds ?? [];
  const id = value.clusterId ?? "";
  return ids.length === 0
    ? !id
    : Boolean(
        id &&
        ids.includes(id) &&
        new Set(ids).size === ids.length &&
        ids.every((item) =>
          /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(item),
        ),
      );
}
function validRuntimeImage(value: string) {
  const image = value.trim();
  return (
    !/\s/.test(image) &&
    (/@sha256:[a-f0-9]{64}$/.test(image) ||
      (/:[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/.test(image) &&
        !image.toLowerCase().endsWith(":latest")))
  );
}
export function digestPinnedImage(value: string) {
  return /^\S+@sha256:[a-f0-9]{64}$/.test(value.trim());
}
function validRuntimeResource(value: SandboxResourceTemplate) {
  return (
    /^[a-z0-9][a-z0-9-]{0,62}$/.test(value.id) &&
    Boolean(value.name.trim()) &&
    [
      value.cpuRequestMillis,
      value.cpuLimitMillis,
      value.memoryRequestMiB,
      value.memoryLimitMiB,
    ].every(Number.isSafeInteger) &&
    value.cpuRequestMillis >= 100 &&
    value.cpuRequestMillis <= 32000 &&
    value.cpuLimitMillis >= value.cpuRequestMillis &&
    value.cpuLimitMillis <= 32000 &&
    value.memoryRequestMiB >= 128 &&
    value.memoryRequestMiB <= 131072 &&
    value.memoryLimitMiB >= value.memoryRequestMiB &&
    value.memoryLimitMiB <= 131072
  );
}
export function validDevelopmentComputeSize(size: SandboxResourceTemplate) {
  if (!validRuntimeResource(size)) return false;
  if (size.tier === "companion") {
    return (
      size.cpuRequestMillis >= 150 &&
      size.memoryRequestMiB >= 512 &&
      size.cpuLimitMillis >= size.cpuRequestMillis &&
      size.memoryLimitMiB >= size.memoryRequestMiB
    );
  }
  return (
    size.cpuRequestMillis === 2000 &&
    size.memoryRequestMiB === 4096 &&
    size.cpuLimitMillis >= 2000 &&
    size.memoryLimitMiB >= 4096
  );
}
export function validRuntimeCatalog(
  catalog: SandboxRuntimeCatalog,
  previous?: SandboxRuntimeCatalog,
  kind?: RuntimeKind,
) {
  const bot = catalog.development;
  const images = runtimeImages(catalog);
  const previousImages = previous ? runtimeImages(previous) : [];
  return Boolean(
    catalog.agents &&
    runtimeKinds.every(runtime => catalog[runtime] && validBinding(catalog[runtime]!)) &&
    images.every(image => validImageEntry(image, images, previousImages.find(item => item.id === image.id))) &&
    new Set(images.map(image => image.id)).size === images.length &&
    (kind ? availableRuntimeImage(catalog, kind) : runtimeKinds.every(runtime => availableRuntimeImage(catalog, runtime))) &&
    bot.sizes.length && bot.sizes.every(validRuntimeResource) &&
    (kind !== "development" || bot.sizes.every(validDevelopmentComputeSize)) &&
    new Set(bot.sizes.map(size => size.id)).size === bot.sizes.length &&
    new Set(bot.sizes.map(size => size.name.trim())).size === bot.sizes.length &&
    bot.sizes.some(size => size.id === bot.defaultSizeId) && validDiskCatalog(catalog) &&
    (["workflow", "agents"] as const).every(runtimeKind => {
      const runtime = catalog[runtimeKind];
      return runtime && validRuntimeImage(runtime.image) &&
        (runtime.image.trim() === previous?.[runtimeKind]?.image.trim() || digestPinnedImage(runtime.image)) &&
        validRuntimeResource(runtime.resources) && Number.isSafeInteger(runtime.maxRetentionSeconds) &&
        runtime.maxRetentionSeconds >= 3600 && runtime.maxRetentionSeconds <= 2592000;
    }),
  );
}
export function resourceNumber(locale: string = "zh-CN") {
  return new Intl.NumberFormat(locale, { maximumFractionDigits: 3 });
}
