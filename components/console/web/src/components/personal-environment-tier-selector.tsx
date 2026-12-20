import { Cloud, Laptop } from "lucide-react";
import type { SandboxRuntimeCatalog } from "../lib/types";
import type { PersonalEnvironmentConfigValue } from "./personal-environment-config";
import { LocalConnectorSetupGuide } from "./local-connector-setup-guide";
import { RadioGroup, RadioGroupItem } from "./ui/radio-group";
import { useI18n } from "./use-i18n";

export type PersonalEnvironmentTier = "companion" | "workstation";

/** 从运行目录解析个人开发机默认磁盘容量（GiB）；未加载或显式目录缺默认项时不伪造固定容量。 */
export function defaultPersonalDiskCapacityGiB(catalog?: SandboxRuntimeCatalog): number | undefined {
  if (!catalog) return undefined;
  const { disks, defaultDiskId, sizes, defaultSizeId } = catalog.development;
  if (disks !== undefined) {
    const disk = disks.find((item) => item.id === defaultDiskId);
    return disk && Number.isFinite(disk.capacityGiB) && disk.capacityGiB > 0 ? disk.capacityGiB : undefined;
  }
  const defaultSize = sizes.find((item) => item.id === defaultSizeId);
  if (!defaultSize) return undefined;
  return defaultSize.diskGiB && defaultSize.diskGiB > 0 ? defaultSize.diskGiB : 50;
}

export function personalEnvironmentTierChoices(catalog?: SandboxRuntimeCatalog) {
  const sizes = catalog?.development.sizes ?? [];
  const companionSize = sizes.find((item) => item.tier === "companion");
  const workstationSize =
    sizes.find((item) => item.id === catalog?.development.defaultSizeId && item.tier !== "companion")
    ?? sizes.find((item) => item.tier !== "companion");
  return {
    companionSize,
    workstationSize,
    hasTierChoice: Boolean(companionSize && workstationSize),
  };
}

export function selectedPersonalEnvironmentDiskGiB(
  sizeId: string | undefined,
  catalog?: SandboxRuntimeCatalog,
  fallbackTier?: PersonalEnvironmentTier,
): number | undefined {
  const sizes = catalog?.development.sizes ?? [];
  const selected =
    sizes.find((item) => item.id === sizeId)
    ?? (fallbackTier === "companion" ? sizes.find((item) => item.tier === "companion") : undefined);
  if (selected?.tier === "companion" && selected.diskGiB && selected.diskGiB > 0) {
    return selected.diskGiB;
  }
  return defaultPersonalDiskCapacityGiB(catalog);
}

export function applyPersonalEnvironmentTier(
  config: PersonalEnvironmentConfigValue,
  tier: PersonalEnvironmentTier,
  catalog?: SandboxRuntimeCatalog,
): PersonalEnvironmentConfigValue {
  const { companionSize, workstationSize } = personalEnvironmentTierChoices(catalog);
  const target = tier === "companion" ? companionSize : workstationSize;
  const idleTimeoutMinutes =
    tier === "companion"
      ? (config.idleTimeoutMinutes === 60 ? 30 : config.idleTimeoutMinutes)
      : (config.idleTimeoutMinutes === 30 ? 60 : config.idleTimeoutMinutes);
  return {
    ...config,
    size: target?.id ?? "",
    tier,
    idleTimeoutMinutes,
  };
}

export function PersonalEnvironmentTierSelector({
  value,
  onChange,
  disabled = false,
  showGuide = true,
}: {
  value: PersonalEnvironmentTier;
  onChange: (tier: PersonalEnvironmentTier) => void;
  disabled?: boolean;
  showGuide?: boolean;
}) {
  const { t } = useI18n();
  return (
    <div className="grid gap-3">
      <RadioGroup
        value={value}
        disabled={disabled}
        onValueChange={(next) => onChange(next as PersonalEnvironmentTier)}
        aria-label={t("skybot.localConnector.chooseTierLabel")}
        className="grid grid-cols-2 gap-4"
      >
        <label className="flex cursor-pointer items-start gap-3 border-r border-border pr-4">
          <RadioGroupItem value="companion" className="mt-1" />
          <div className="min-w-0 text-sm leading-6">
            <span className="flex items-start gap-2 font-semibold">
              <Laptop size={15} className="mt-1 shrink-0" aria-hidden="true" />
              <span>{t("skybot.localConnector.tierCompanionTitle")}</span>
            </span>
            <p className="mt-1 mb-0 text-muted-foreground">{t("skybot.localConnector.tierCompanionDesc")}</p>
          </div>
        </label>
        <label className="flex cursor-pointer items-start gap-3">
          <RadioGroupItem value="workstation" className="mt-1" />
          <div className="min-w-0 text-sm leading-6">
            <span className="flex items-start gap-2 font-semibold">
              <Cloud size={15} className="mt-1 shrink-0" aria-hidden="true" />
              <span>{t("skybot.localConnector.tierWorkstationTitle")}</span>
            </span>
            <p className="mt-1 mb-0 text-muted-foreground">{t("skybot.localConnector.tierWorkstationDesc")}</p>
          </div>
        </label>
      </RadioGroup>
      {showGuide && value === "companion" && <LocalConnectorSetupGuide />}
    </div>
  );
}
